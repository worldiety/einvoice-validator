package pdfa

import (
	"fmt"
	"slices"
	"testing"

	"github.com/worldiety/einvoice-validator/internal/pdf/pdftest"
)

// TestTransparency pins veraPDF's TransparencyBehaviour, which decides
// whether a page contains transparency (6.2.10-2): the transparency state
// is checked when painting, with the fill alpha for fills and the stroke
// alpha for strokes.
func TestTransparency(t *testing.T) {
	gsDoc := func(gs, content string) func(*pdftest.Doc) {
		return func(d *pdftest.Doc) {
			d.NoOutputIntent = true
			withGS(gs, content)(d)
		}
	}
	type3 := func(proc string, shown string) func(*pdftest.Doc) {
		return func(d *pdftest.Doc) {
			d.NoOutputIntent = true
			g := d.Add("<</ca 0.5>>")
			a := d.AddStream("<<>>", []byte("1000 0 d0 "+proc))
			b := d.AddStream("<<>>", []byte("1000 0 d0 0 0 10 10 re f"))
			f := d.Add(fmt.Sprintf("<</Type /Font /Subtype /Type3 /FontBBox [0 0 1000 1000] /FontMatrix [0.001 0 0 0.001 0 0] /CharProcs <</a %d 0 R /b %d 0 R>> /Encoding <</Differences [97 /a /b]>> /FirstChar 97 /LastChar 98 /Widths [1000 1000] /Resources <</ExtGState <</G1 %d 0 R>>>>>>", a, b, g))
			d.Resources = fmt.Sprintf("/Font <</F1 %d 0 R>>", f)
			d.Content = "BT /F1 12 Tf (" + shown + ") Tj ET"
		}
	}
	twoUses := func(d *pdftest.Doc) {
		d.NoOutputIntent = true
		g := d.Add("<</ca 0.5>>")
		x := form(d, fmt.Sprintf("/Resources <</ExtGState <</G1 %d 0 R>>>>", g), "/G1 gs 0 0 5 5 re f")
		y := form(d, fmt.Sprintf("/Resources <</XObject <</X1 %d 0 R>>>>", x), "/X1 Do")
		d.Resources = fmt.Sprintf("/XObject <</X1 %d 0 R /Y1 %d 0 R>>", x, y)
		// the second use of X1 (through Y1) must count as well
		d.Content = "q /Y1 Do Q"
	}
	for _, c := range []struct {
		name string
		mod  func(*pdftest.Doc)
		fail bool
	}{
		{"fill alpha when filling", gsDoc("/ca 0.5", "0 0 10 10 re f"), true},
		{"fill alpha when stroking", gsDoc("/ca 0.5", "0 0 10 10 re S"), false},
		{"stroke alpha when stroking", gsDoc("/CA 0.5", "0 0 10 10 re S"), true},
		{"alpha without painting", gsDoc("/ca 0.5", "0 0 10 10 re n"), false},
		{"Compatible blend mode", gsDoc("/BM /Compatible", "0 0 10 10 re f"), true},
		{"Normal blend mode array", gsDoc("/BM [/Normal]", "0 0 10 10 re f"), false},
		{"blend mode array of two", gsDoc("/BM [/Normal /Normal]", "0 0 10 10 re f"), true},
		{"soft mask None", gsDoc("/SMask /None", "0 0 10 10 re f"), false},
		{"invisible text", gsDoc("/ca 0.5", "BT 3 Tr ET"), false},
		{"alpha restored by Q", func(d *pdftest.Doc) {
			gsDoc("/ca 0.5", "")(d)
			d.Content = "q /G1 gs Q 0 0 10 10 re f"
		}, false},
		{"shown Type 3 glyph", type3("/G1 gs 0 0 10 10 re f", "a"), true},
		{"Type 3 glyph not shown", type3("/G1 gs 0 0 10 10 re f", "b"), false},
		{"Type 3 glyph without painting", type3("/G1 gs 0 0 10 10 re", "a"), false},
		{"form used twice", twoUses, true},
		{"image soft mask", func(d *pdftest.Doc) {
			d.NoOutputIntent = true
			sm := d.AddStream("<</Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8>>", []byte{0})
			im := d.AddStream(fmt.Sprintf("<</Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8 /SMask %d 0 R>>", sm), []byte{0})
			d.Resources = fmt.Sprintf("/XObject <</I1 %d 0 R>>", im)
			d.Content = "/I1 Do"
		}, true},
		{"unknown group colour space", func(d *pdftest.Doc) {
			gsDoc("/ca 0.5", "0 0 10 10 re f")(d)
			d.PageExtra = "/Group <</S /Transparency /CS /Unknown>>"
		}, true},
		{"group colour space", func(d *pdftest.Doc) {
			gsDoc("/ca 0.5", "0 0 10 10 re f")(d)
			d.PageExtra = "/Group <</S /Transparency /CS /DeviceRGB>>"
		}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := slices.Contains(errorRules(validate(t, doc(c.mod))), "6.2.10-2")
			if got != c.fail {
				t.Errorf("6.2.10-2 reported = %v, want %v", got, c.fail)
			}
		})
	}
}

// TestInheritedResources pins veraPDF's PDResourcesHandler (6.2.2-2):
// nested content streams look names up in their own resources and then
// in the page resources, which counts as inheritance; resources of an
// enclosing form are not consulted.
func TestInheritedResources(t *testing.T) {
	for _, c := range []struct {
		name string
		mod  func(*pdftest.Doc)
		fail bool
	}{
		{"form with own resources missing the font", func(d *pdftest.Doc) {
			f := defaultTT().add(d)
			x := form(d, "/Resources <</ProcSet [/PDF]>>", "BT /F1 12 Tf (A) Tj ET")
			d.Resources = fmt.Sprintf("/Font <</F1 %d 0 R>> /XObject <</X1 %d 0 R>>", f, x)
			d.Content = "/X1 Do"
		}, true},
		{"nested form using the enclosing form's font", func(d *pdftest.Doc) {
			f := defaultTT().add(d)
			inner := form(d, "", "BT /F1 12 Tf (A) Tj ET")
			outer := form(d, fmt.Sprintf("/Resources <</Font <</F1 %d 0 R>> /XObject <</X2 %d 0 R>>>>", f, inner), "/X2 Do")
			d.Resources = fmt.Sprintf("/XObject <</X1 %d 0 R>>", outer)
			d.Content = "/X1 Do"
		}, false},
		{"marked content properties from the page", func(d *pdftest.Doc) {
			x := form(d, "/Resources <<>>", "/OC /MC0 BDC EMC")
			d.Resources = fmt.Sprintf("/Properties <</MC0 <</Type /OCG /Name (L)>>>> /XObject <</X1 %d 0 R>>", x)
			d.Content = "/X1 Do"
		}, true},
		{"own marked content properties", func(d *pdftest.Doc) {
			x := form(d, "/Resources <</Properties <</MC0 <</Type /OCG /Name (L)>>>>>>", "/OC /MC0 BDC EMC")
			d.Resources = fmt.Sprintf("/XObject <</X1 %d 0 R>>", x)
			d.Content = "/X1 Do"
		}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := slices.Contains(errorRules(validate(t, doc(c.mod))), "6.2.2-2")
			if got != c.fail {
				t.Errorf("6.2.2-2 reported = %v, want %v", got, c.fail)
			}
		})
	}
}
