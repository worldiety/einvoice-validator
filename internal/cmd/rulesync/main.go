// Command rulesync refreshes the vendored rule artefacts in rules/ from
// their upstream releases. Every download is checked against the SHA-256
// given on the command line before anything is written.
//
//	go run ./internal/cmd/rulesync \
//	  -kosit https://github.com/itplr-kosit/validator-configuration-xrechnung/releases/download/v2026-08-31/xrechnung-3.0.2-validator-configuration-2026-08-31.zip \
//	  -kosit-sha256 2530cd107c414511c5d0462ec10f886910395abfca820db82e83d70bf01221a8 \
//	  -mustang https://repo1.maven.org/maven2/org/mustangproject/validator/2.26.0/validator-2.26.0.jar \
//	  -mustang-sha256 5eb01741d59ed942812bc338ca0b2a4803c9a61469976e53264054611a49a250
//
// Afterwards update the versions in rules/rules.go and rules/README.md and
// run the tests.
package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func main() {
	kosit := flag.String("kosit", "", "URL of the KoSIT XRechnung validator configuration zip")
	kositSum := flag.String("kosit-sha256", "", "expected SHA-256 of the configuration zip")
	mustang := flag.String("mustang", "", "URL of the Mustang validator jar (Factur-X rules)")
	mustangSum := flag.String("mustang-sha256", "", "expected SHA-256 of the Mustang validator jar")
	dir := flag.String("rules", "rules", "rules directory")
	flag.Parse()
	if *kosit == "" && *mustang == "" {
		flag.Usage()
		os.Exit(2)
	}
	if *kosit != "" {
		if err := sync(*kosit, *kositSum, filepath.Join(*dir, "kosit"), kositFile); err != nil {
			fmt.Fprintln(os.Stderr, "rulesync:", err)
			os.Exit(1)
		}
	}
	if *mustang != "" {
		if err := sync(*mustang, *mustangSum, filepath.Join(*dir, "facturx"), mustangFile); err != nil {
			fmt.Fprintln(os.Stderr, "rulesync:", err)
			os.Exit(1)
		}
	}
}

// kositFile maps a path of the configuration archive to the vendored path,
// or "" to skip it.
func kositFile(name string) string {
	switch {
	case name == "scenarios.xml", name == "README.md", name == "CHANGELOG.md":
		return name
	case strings.HasPrefix(name, "resources/cii/"),
		strings.HasPrefix(name, "resources/ubl/2.1/xsl/"),
		strings.HasPrefix(name, "resources/ubl/2.1/xsd/common/"),
		strings.HasPrefix(name, "resources/xrechnung/"),
		name == "resources/ubl/2.1/xsd/maindoc/UBL-Invoice-2.1.xsd",
		name == "resources/ubl/2.1/xsd/maindoc/UBL-CreditNote-2.1.xsd":
		return name
	}
	return ""
}

// mustangFile maps a path of the Mustang validator jar to the vendored
// path, or "" to skip it.
func mustangFile(name string) string {
	switch {
	case strings.HasPrefix(name, "xslt/ZF_"), strings.HasPrefix(name, "schema/ZF_"):
		if strings.HasPrefix(name, "xslt/ZF_1") || strings.HasPrefix(name, "schema/ZF_1") {
			return "" // ZUGFeRD 1.0
		}
		return name
	case name == "META-INF/maven/org.mustangproject/validator/pom.properties":
		return "pom.properties"
	}
	return ""
}

func sync(url, sum, dest string, mapping func(string) string) error {
	if sum == "" {
		return fmt.Errorf("%s: the expected SHA-256 is missing", url)
	}
	client := &http.Client{Timeout: 5 * time.Minute}
	resp, err := client.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", url, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 256<<20))
	if err != nil {
		return err
	}
	got := sha256.Sum256(data)
	if hex.EncodeToString(got[:]) != strings.ToLower(sum) {
		return fmt.Errorf("%s: SHA-256 %x, expected %s", url, got, sum)
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return err
	}
	// keep the licence and notice files, replace everything else
	keep := map[string][]byte{}
	for _, l := range []string{"LICENSE", "LICENSE-EUPL-1.2.txt", "NOTICE"} {
		if b, err := os.ReadFile(filepath.Join(dest, l)); err == nil {
			keep[l] = b
		}
	}
	if err := os.RemoveAll(dest); err != nil {
		return err
	}
	n := 0
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		target := mapping(f.Name)
		if target == "" {
			continue
		}
		if strings.Contains(target, "..") {
			return fmt.Errorf("%s: unsafe path %q", url, f.Name)
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		b, err := io.ReadAll(io.LimitReader(rc, 64<<20))
		rc.Close()
		if err != nil {
			return err
		}
		p := filepath.Join(dest, filepath.FromSlash(target))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, b, 0o644); err != nil {
			return err
		}
		n++
	}
	for l, b := range keep {
		if err := os.WriteFile(filepath.Join(dest, l), b, 0o644); err != nil {
			return err
		}
	}
	fmt.Printf("%s: %d files written to %s\n", url, n, dest)
	return nil
}
