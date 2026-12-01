package xsd

import (
	"bytes"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/worldiety/einvoice-validator/internal/dom"
	"github.com/worldiety/einvoice-validator/internal/report"
)

// xmllintPath returns the path of xmllint, or "" if it is not installed.
func xmllintPath() string {
	if p := os.Getenv("XMLLINT"); p != "" {
		return p
	}
	p, err := exec.LookPath("xmllint")
	if err != nil {
		return ""
	}
	return p
}

// rulesDir returns the directory of the embedded rules on disk.
func rulesDir(t testing.TB) string {
	dir, err := filepath.Abs("../../rules")
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// runXmllint validates data with xmllint against the schema file and
// returns whether it is valid and the error lines.
func runXmllint(t testing.TB, xmllint, schemaFile string, data []byte) (bool, []string) {
	cmd := exec.Command(xmllint, "--noout", "--nonet", "--schema", schemaFile, "-")
	cmd.Stdin = bytes.NewReader(data)
	out, err := cmd.CombinedOutput()
	var lines []string
	for _, l := range strings.Split(string(out), "\n") {
		if strings.Contains(l, "validity error") || strings.Contains(l, "parser error") {
			lines = append(lines, l)
		}
	}
	if err != nil {
		if _, ok := err.(*exec.ExitError); !ok {
			t.Fatalf("xmllint: %v", err)
		}
		return false, lines
	}
	return true, lines
}

// schemaFor selects the embedded schema by the document element.
func schemaFor(doc *dom.Node) (*Schema, string, error) {
	root := doc.DocumentElement()
	switch root.LocalName() {
	case "Invoice":
		s, err := UBLInvoice()
		return s, UBLInvoicePath, err
	case "CreditNote":
		s, err := UBLCreditNote()
		return s, UBLCreditNotePath, err
	}
	s, err := CII()
	return s, CIIPath, err
}

func findingsText(fs []report.Finding) string {
	var sb strings.Builder
	for _, f := range fs {
		sb.WriteString("    " + f.String() + "\n")
	}
	return sb.String()
}

// TestCorpusDirs validates every XML file below the directories in
// $XSD_CORPUS_DIRS (separated by the path list separator) and, if xmllint
// is installed, compares the verdicts with it. It is a development aid.
func TestCorpusDirs(t *testing.T) {
	dirs := os.Getenv("XSD_CORPUS_DIRS")
	if dirs == "" {
		t.Skip("XSD_CORPUS_DIRS not set")
	}
	xmllint := xmllintPath()
	agree, total := 0, 0
	for _, dir := range filepath.SplitList(dirs) {
		filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(strings.ToLower(p), ".xml") {
				return err
			}
			data, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			doc, err := dom.Parse(data, dom.ParseOptions{})
			if err != nil {
				t.Logf("%s: not parsed: %v", p, err)
				return nil
			}
			s, schemaPath, err := schemaFor(doc)
			if err != nil {
				t.Fatal(err)
			}
			got := s.Validate(doc)
			total++
			if xmllint == "" {
				if len(got) > 0 {
					t.Errorf("%s: invalid:\n%s", p, findingsText(got))
				}
				return nil
			}
			valid, lines := runXmllint(t, xmllint, filepath.Join(rulesDir(t), schemaPath), data)
			if valid == (len(got) == 0) {
				agree++
				return nil
			}
			t.Errorf("%s: xmllint valid=%v, we found %d:\n%s  xmllint:\n    %s", p, valid, len(got), findingsText(got), strings.Join(lines, "\n    "))
			return nil
		})
	}
	t.Logf("%d of %d documents agree with xmllint", agree, total)
}
