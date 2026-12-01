package einvoice_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	einvoice "github.com/worldiety/einvoice-validator"
)

// TestXRechnungTestSuite validates every instance of the official XRechnung
// test suite 2026-08-31; the KoSIT validator accepts all of them.
func TestXRechnungTestSuite(t *testing.T) {
	var files []string
	err := filepath.WalkDir("testdata/xrechnung-testsuite/instances", func(p string, d fs.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(p, ".xml") {
			files = append(files, p)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 86 {
		t.Fatalf("found %d instances, want 86", len(files))
	}
	for _, f := range files {
		t.Run(filepath.Base(f), func(t *testing.T) {
			t.Parallel()
			data, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			r, err := einvoice.Validate(t.Context(), data)
			if err != nil {
				t.Fatal(err)
			}
			if !r.Valid() {
				t.Errorf("rejected:\n%s", r)
			}
			if !strings.Contains(r.RuleSet, "XRechnung") {
				t.Errorf("rule set %q", r.RuleSet)
			}
		})
	}
}

func TestMutations(t *testing.T) {
	base, err := os.ReadFile("testdata/xrechnung-testsuite/instances/standard/01.01a-INVOICE_uncefact.xml")
	if err != nil {
		t.Fatal(err)
	}
	const xr = "urn:cen.eu:en16931:2017#compliant#urn:xeinkauf.de:kosit:xrechnung_3.0"
	cases := []struct {
		name     string
		old, new string
		valid    bool
		ruleSet  string
		want     string // rule id expected among the findings
		severity einvoice.Severity
	}{
		{"unchanged", "", "", true, "EN16931 XRechnung (CII)", "", 0},
		{"missing buyer reference", "<ram:BuyerReference>04011000-12345-03</ram:BuyerReference>", "", false, "EN16931 XRechnung (CII)", "BR-DE-15", einvoice.Error},
		{"wrong grand total", "<ram:GrandTotalAmount>336.9</ram:GrandTotalAmount>", "<ram:GrandTotalAmount>336.91</ram:GrandTotalAmount>", false, "EN16931 XRechnung (CII)", "BR-CO-15", einvoice.Error},
		{"unknown unit code is a warning", `unitCode="XPP"`, `unitCode="XXX"`, true, "EN16931 XRechnung (CII)", "BR-CL-23", einvoice.Warning},
		{"not well-formed", "</rsm:CrossIndustryInvoice>", "", false, "", "XML-WELLFORMED", einvoice.Error},
		{"unknown specification", xr, "urn:example:unknown", false, "", "SCENARIO", einvoice.Error},
		{"plain EN 16931", xr, "urn:cen.eu:en16931:2017", true, "EN16931 (CII)", "", 0},
		{"Factur-X EXTENDED", xr, "urn:cen.eu:en16931:2017#conformant#urn:factur-x.eu:1p0:extended", true, "Factur-X 1.09.2 EXTENDED", "", 0},
		{"Factur-X BASIC rejects EN 16931 elements", xr, "urn:cen.eu:en16931:2017#compliant#urn:factur-x.eu:1p0:basic", false, "Factur-X 1.09.2 BASIC", "cvc-complex-type.2.4.a", einvoice.Error},
		{"schema violation", "<ram:BuyerReference>", "<ram:Unknown/><ram:BuyerReference>", false, "EN16931 XRechnung (CII)", "cvc-complex-type.2.4.a", einvoice.Error},
		{"price does not match the line total", "<ram:ChargeAmount>288.79</ram:ChargeAmount>", "<ram:ChargeAmount>288.70</ram:ChargeAmount>", true, "EN16931 XRechnung (CII)", "CALC-PAYABLE", einvoice.Warning},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			data := base
			if c.old != "" {
				if !strings.Contains(string(base), c.old) {
					t.Fatalf("mutation target %q not found", c.old)
				}
				data = []byte(strings.Replace(string(base), c.old, c.new, 1))
			}
			r, err := einvoice.Validate(t.Context(), data)
			if err != nil {
				t.Fatal(err)
			}
			if r.Valid() != c.valid {
				t.Errorf("valid = %v, want %v:\n%s", r.Valid(), c.valid, r)
			}
			if r.RuleSet != c.ruleSet {
				t.Errorf("rule set %q, want %q", r.RuleSet, c.ruleSet)
			}
			if c.want == "" {
				return
			}
			for _, f := range r.Findings {
				if f.RuleID == c.want {
					if f.Severity != c.severity {
						t.Errorf("%s has severity %s, want %s", c.want, f.Severity, c.severity)
					}
					return
				}
			}
			t.Errorf("no finding %s:\n%s", c.want, r)
		})
	}
}

func TestSkipCalculation(t *testing.T) {
	base, err := os.ReadFile("testdata/xrechnung-testsuite/instances/standard/01.01a-INVOICE_uncefact.xml")
	if err != nil {
		t.Fatal(err)
	}
	data := []byte(strings.Replace(string(base), "<ram:BilledQuantity unitCode=\"XPP\">1</ram:BilledQuantity>", "<ram:BilledQuantity unitCode=\"XPP\">2</ram:BilledQuantity>", 1))
	for _, skip := range []bool{false, true} {
		r, err := einvoice.New(einvoice.Options{SkipCalculation: skip}).Validate(t.Context(), data)
		if err != nil {
			t.Fatal(err)
		}
		var calc []einvoice.Finding
		for _, f := range r.Findings {
			if f.Source == einvoice.SourceCalculation {
				calc = append(calc, f)
			}
		}
		if skip && len(calc) != 0 || !skip && (len(calc) != 1 ||
			calc[0].Message != "Payable total in XML is 336.90, but calculated total is 645.91 with tax basis 603.65 and with positions 603.65 = 577.58 + 26.07") {
			t.Errorf("skip %v: calculation findings %v", skip, calc)
		}
	}
}

func BenchmarkValidateXRechnungCII(b *testing.B) {
	data, err := os.ReadFile("testdata/xrechnung-testsuite/instances/standard/01.01a-INVOICE_uncefact.xml")
	if err != nil {
		b.Fatal(err)
	}
	if _, err := einvoice.Validate(b.Context(), data); err != nil { // warm up the rule sets
		b.Fatal(err)
	}
	for b.Loop() {
		if _, err := einvoice.Validate(b.Context(), data); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkValidateXRechnungUBL(b *testing.B) {
	data, err := os.ReadFile("testdata/xrechnung-testsuite/instances/standard/01.01a-INVOICE_ubl.xml")
	if err != nil {
		b.Fatal(err)
	}
	if _, err := einvoice.Validate(b.Context(), data); err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		if _, err := einvoice.Validate(b.Context(), data); err != nil {
			b.Fatal(err)
		}
	}
}
