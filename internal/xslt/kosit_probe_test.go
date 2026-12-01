package xslt_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/worldiety/einvoice-validator/internal/dom"
	"github.com/worldiety/einvoice-validator/internal/svrl"
	"github.com/worldiety/einvoice-validator/internal/xslt"
	"github.com/worldiety/einvoice-validator/rules"
)

func TestKoSITProbe(t *testing.T) {
	dir := os.Getenv("XR_TESTSUITE")
	if dir == "" {
		t.Skip()
	}
	sheets := map[string][]string{
		"cii": {"kosit/resources/cii/16b/xsl/EN16931-CII-validation.xsl", "kosit/resources/xrechnung/3.0.2/xsl/XRechnung-CII-validation.xsl"},
		"ubl": {"kosit/resources/ubl/2.1/xsl/EN16931-UBL-validation.xsl", "kosit/resources/xrechnung/3.0.2/xsl/XRechnung-UBL-validation.xsl"},
	}
	loaded := map[string]*xslt.Stylesheet{}
	for _, list := range sheets {
		for _, p := range list {
			start := time.Now()
			s, err := xslt.Load(rules.FS, p)
			if err != nil {
				t.Fatalf("%s: %v", p, err)
			}
			t.Logf("loaded %s in %v", p, time.Since(start))
			loaded[p] = s
		}
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*", "*.xml"))
	more, _ := filepath.Glob(filepath.Join(dir, "*", "*", "*.xml"))
	files = append(files, more...)
	for _, f := range files {
		syntax := "ubl"
		if strings.HasSuffix(f, "_uncefact.xml") {
			syntax = "cii"
		}
		data, _ := os.ReadFile(f)
		doc, err := dom.Parse(data, dom.ParseOptions{})
		if err != nil {
			t.Errorf("%s: %v", f, err)
			continue
		}
		for _, p := range sheets[syntax] {
			start := time.Now()
			out, err := loaded[p].Transform(doc, xslt.Options{})
			if err != nil {
				t.Errorf("%s with %s: %v", filepath.Base(f), filepath.Base(p), err)
				continue
			}
			el := time.Since(start)
			for _, a := range svrl.Assertions(out) {
				if a.Flag == "fatal" || a.Flag == "" {
					t.Logf("%s %s: %s %s %s", filepath.Base(f), filepath.Base(p), a.Flag, a.ID, a.Text)
				}
			}
			_ = el
		}
	}
}
