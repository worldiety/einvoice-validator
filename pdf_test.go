package einvoice_test

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	einvoice "github.com/worldiety/einvoice-validator"
)

const facturXPDF = "internal/facturx/testdata/typst-facturx-xmp.pdf"

func ruleIDs(r *einvoice.Report) []string {
	var ids []string
	for _, f := range r.Findings {
		ids = append(ids, f.RuleID)
	}
	return ids
}

func TestValidatePDF(t *testing.T) {
	data, err := os.ReadFile(facturXPDF)
	if err != nil {
		t.Fatal(err)
	}
	r, err := einvoice.Validate(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Valid() {
		t.Fatalf("rejected:\n%s", r)
	}
	if r.Format != einvoice.FormatPDF || r.Profile != einvoice.ProfileEN16931 || r.RuleSet != "Factur-X 1.09.2 EN 16931" {
		t.Errorf("format %s profile %s rule set %s", r.Format, r.Profile, r.RuleSet)
	}
	p := r.PDF
	if p == nil || p.PDFAPart != 3 || p.PDFAConformance != "B" || p.AttachmentName != "factur-x.xml" ||
		p.ConformanceLevel != "EN 16931" || p.DocumentType != "INVOICE" || p.MIME != "text/xml" {
		t.Errorf("PDF info %+v", p)
	}
	if !bytes.Contains(r.XML, []byte("RE-2026-0001")) {
		t.Errorf("embedded XML not returned")
	}
}

func TestValidatePDFFindings(t *testing.T) {
	cases := []struct {
		name string
		data func(t *testing.T) []byte
		opts einvoice.Options
		want string
	}{
		{"without Factur-X XMP", func(t *testing.T) []byte { return read(t, "internal/facturx/testdata/typst-facturx-a3b.pdf") }, einvoice.Options{}, "FX-XMP-02"},
		{"not a PDF", func(*testing.T) []byte { return []byte("%PDF-1.7\nnothing else") }, einvoice.Options{}, "PDF-UNREADABLE"},
		{"invalid XMP version", func(t *testing.T) []byte {
			d := read(t, facturXPDF)
			if !bytes.Contains(d, []byte("<fx:Version>1.0</fx:Version>")) {
				t.Skip("fixture layout changed")
			}
			return bytes.Replace(d, []byte("<fx:Version>1.0</fx:Version>"), []byte("<fx:Version>9.9</fx:Version>"), 1)
		}, einvoice.Options{SkipPDFA: true}, "FX-XMP-05"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r, err := einvoice.New(c.opts).Validate(t.Context(), c.data(t))
			if err != nil {
				t.Fatal(err)
			}
			if r.Valid() {
				t.Fatalf("accepted:\n%s", r)
			}
			if !slices.Contains(ruleIDs(r), c.want) {
				t.Errorf("no %s:\n%s", c.want, r)
			}
		})
	}
}

func read(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// TestMustangResources checks the verdicts the Mustang validator's own
// tests expect, on its test resources and the official ZUGFeRD 2.5.2
// examples. Set MUSTANG_REPO to a checkout of
// https://github.com/ZUGFeRD/mustangproject.
func TestMustangResources(t *testing.T) {
	repo := os.Getenv("MUSTANG_REPO")
	if repo == "" {
		t.Skip("MUSTANG_REPO not set")
	}
	res := filepath.Join(repo, "validator/src/test/resources")
	ex := filepath.Join(repo, "library/src/test/resources/ZF252_Beispiele")
	cases := map[string]bool{
		filepath.Join(res, "validAvoir_FR_type380_BASICWL.pdf"):           true,
		filepath.Join(res, "Facture_F20180027.pdf"):                       true,
		filepath.Join(res, "zugferd_2p1_EXTENDED_PDFA-3A.pdf"):            true,
		filepath.Join(res, "invalidPDF.pdf"):                              false, // PDF/A errors
		filepath.Join(res, "invalidXRechnung.pdf"):                        false,
		filepath.Join(res, "corruptedV2PDF.pdf"):                          false,
		filepath.Join(res, "invalidXMP.pdf"):                              false,
		filepath.Join(res, "validXRV30.xml"):                              true,
		filepath.Join(res, "invalidXRV30.xml"):                            false,
		filepath.Join(res, "validV2.xml"):                                 true,
		filepath.Join(res, "validV2Basic.xml"):                            true,
		filepath.Join(res, "valid_with_VAT_O.xml"):                        false,
		filepath.Join(res, "validZREtestZugferd.xml"):                     false,
		filepath.Join(res, "valid_Avoir_FR_type380_minimum_factur-x.xml"): false,
		filepath.Join(res, "invalidArithmetics.xml"):                      true,
		filepath.Join(res, "FAIL_zugferd_2p1_MINIMUM_Rechnung_380.xml"):   false,
	}
	examples, _ := filepath.Glob(filepath.Join(ex, "*", "*", "*.xml"))
	for _, f := range examples {
		// the XRECHNUNG examples predate the KoSIT configuration 2026-08-31
		cases[f] = !strings.Contains(f, "XRECHNUNG")
	}
	for f, want := range cases {
		t.Run(filepath.Base(f), func(t *testing.T) {
			r, err := einvoice.Validate(t.Context(), read(t, f))
			if err != nil {
				t.Fatal(err)
			}
			if r.Valid() != want {
				t.Errorf("valid = %v, want %v:\n%s", r.Valid(), want, r)
			}
			noInternalErrors(t, r)
		})
	}
}

// TestGermanPDFAWarnings checks BR-FX-DE-03: between German parties a
// PDF/A violation is only a warning when the option is set.
func TestGermanPDFAWarnings(t *testing.T) {
	data := append(read(t, facturXPDF), "trailing garbage after the end of the file\n"...)
	for _, lenient := range []bool{false, true} {
		r, err := einvoice.New(einvoice.Options{GermanPDFAWarnings: lenient}).ValidatePDF(t.Context(), data)
		if err != nil {
			t.Fatal(err)
		}
		var pdfa []einvoice.Finding
		for _, f := range r.Findings {
			if f.Source == einvoice.SourcePDFA {
				pdfa = append(pdfa, f)
			}
		}
		if len(pdfa) == 0 {
			t.Fatalf("no PDF/A finding:\n%s", r)
		}
		want := einvoice.Error
		if lenient {
			want = einvoice.Warning
		}
		for _, f := range pdfa {
			if f.Severity > want {
				t.Errorf("lenient %v: %s", lenient, f)
			}
		}
		if r.Valid() != lenient {
			t.Errorf("lenient %v: valid %v:\n%s", lenient, r.Valid(), r)
		}
	}
}
