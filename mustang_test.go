package einvoice

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// TestMustangArithmetics compares the warnings of Mustang's own tests of
// its arithmetic check (XMLValidatorTest of Mustang 2.26.0) with ours, for
// the XML validated with the rules Mustang applies (as for the XML of a
// PDF). It needs a checkout of https://github.com/ZUGFeRD/mustangproject.
func TestMustangArithmetics(t *testing.T) {
	repo := os.Getenv("MUSTANG_REPO")
	if repo == "" {
		t.Skip("MUSTANG_REPO not set")
	}
	cases := []struct {
		file     string
		opts     Options
		warnings int    // the count Mustang's test expects
		rule     string // a calculation finding expected among them
	}{
		{"invalidArithmetics.xml", Options{}, 4, "CALC-PAYABLE"},                  // testArithmetics
		{"invalidArithmetics.xml", Options{SkipCalculation: true}, 3, ""},         // testDisableArithmeticCheck
		{"roundingDifferenceIsInTolerance.xml", Options{}, 1, "CALC-PAYABLE"},     // testRoundingDifferenceIsInTolerance
		{"XRechnung_internalRecalcBug.xml", Options{}, 2, "CALC-PAYABLE"},         // testRecalc
		{"invalidSubInvoiceLineHierarchy.xml", Options{}, 1, "CALC-GROUP"},        // testSubInvoiceLineHierarchy (at least one)
		{"X03_01_Abschlagsrechnung_SubInvoiceLine_u_LV_Nr.xml", Options{}, 0, ""}, // testSubInvoiceLineHierarchy
	}
	for _, c := range cases {
		t.Run(c.file, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join(repo, "validator/src/test/resources", c.file))
			if err != nil {
				t.Fatal(err)
			}
			r := &Report{Format: FormatXML}
			if err := New(c.opts).validateXML(t.Context(), data, r, true); err != nil {
				t.Fatal(err)
			}
			var ids []string
			for _, f := range r.Warnings() {
				ids = append(ids, f.RuleID)
			}
			if len(ids) != c.warnings || c.rule != "" && !slices.Contains(ids, c.rule) {
				t.Errorf("warnings %v, want %d with %q:\n%s", ids, c.warnings, c.rule, r)
			}
		})
	}
}
