package pdfa

import (
	"fmt"
	"slices"
	"testing"

	"github.com/worldiety/einvoice-validator/internal/pdf/pdftest"
)

// TestCIDSystemInfo pins veraPDF's GFPDType0Font comparison of the
// character collections (6.2.11.3.1-1).
func TestCIDSystemInfo(t *testing.T) {
	for _, c := range []struct {
		name, encoding, cidSystem string
		fail                      bool
	}{
		// veraPDF's CharacterCollections for ISO 32000-1 flavours
		{"UniJIS-UTF16 is Japan1-5", "/UniJIS-UTF16-H", "<</Registry (Adobe) /Ordering (Japan1) /Supplement 5>>", false},
		{"UniJIS-UTF16 is not Japan1-6", "/UniJIS-UTF16-H", "<</Registry (Adobe) /Ordering (Japan1) /Supplement 6>>", true},
		{"UniGB-UTF16 is GB1-4", "/UniGB-UTF16-H", "<</Registry (Adobe) /Ordering (GB1) /Supplement 5>>", true},
		{"missing Supplement counts as 0", "/UniJIS-UCS2-H", "<</Registry (Adobe) /Ordering (Japan1)>>", false},
		{"names as strings", "/UniJIS-UCS2-H", "<</Registry /Adobe /Ordering /Japan1 /Supplement 1>>", false},
		{"missing Ordering", "/UniJIS-UCS2-H", "<</Registry (Adobe) /Supplement 1>>", true},
		{"missing CIDSystemInfo", "/UniJIS-UCS2-H", "null", true},
		{"unknown CMap name", "/Unknown-H", "<</Registry (Adobe) /Ordering (Japan1) /Supplement 0>>", true},
		{"Identity", "/Identity-H", "<</Registry (X) /Ordering (Y) /Supplement 9>>", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := slices.Contains(errorRules(validate(t, doc(withCID(cidFont{encoding: c.encoding, cidSystem: c.cidSystem}, "<0041>")))), "6.2.11.3.1-1")
			if got != c.fail {
				t.Errorf("6.2.11.3.1-1 reported = %v, want %v", got, c.fail)
			}
		})
	}
	// an embedded CMap without Supplement counts as 0
	got := errorRules(validate(t, doc(func(d *pdftest.Doc) {
		cmap := d.AddStream("<</Type /CMap /CMapName /Test-H /CIDSystemInfo <</Registry (Adobe) /Ordering (Japan1)>>>>",
			[]byte("/CIDInit /ProcSet findresource begin 12 dict begin begincmap 1 begincodespacerange <0000> <FFFF> endcodespacerange 1 begincidrange <0000> <FFFF> 0 endcidrange endcmap end end"))
		withCID(cidFont{encoding: fmt.Sprintf("%d 0 R", cmap), cidSystem: "<</Registry (Adobe) /Ordering (Japan1) /Supplement 1>>"}, "<0041>")(d)
	})))
	if !slices.Contains(got, "6.2.11.3.1-1") {
		t.Errorf("CIDFont supplement 1 above an embedded CMap without supplement: %v", got)
	}
}
