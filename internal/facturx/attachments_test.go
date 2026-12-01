package facturx

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/worldiety/einvoice-validator/internal/pdf/pdftest"
)

type att struct {
	name, rel, sub string
	data           string
	noUF, noAF     bool
	noNames        bool
}

// multiDoc builds a Factur-X document with the attachments in order; kids
// splits the name tree into one kid per attachment.
func multiDoc(atts []att, kids bool, afDup bool) []byte {
	d := pdftest.NewDoc()
	ext := `<rdf:Description rdf:about="" xmlns:pdfaExtension="http://www.aiim.org/pdfa/ns/extension/" xmlns:pdfaSchema="http://www.aiim.org/pdfa/ns/schema#" xmlns:pdfaProperty="http://www.aiim.org/pdfa/ns/property#"><pdfaExtension:schemas><rdf:Bag>` + fxSchema + `</rdf:Bag></pdfaExtension:schemas></rdf:Description>`
	d.XMPProperties = ext + fxProps("INVOICE", "factur-x.xml", "1.0", "EN 16931")
	var af, names, kidRefs []string
	for _, a := range atts {
		sub := ""
		if a.sub != "" {
			sub = "/Subtype /" + strings.ReplaceAll(a.sub, "/", "#2F")
		}
		ef := d.AddStream("<</Type /EmbeddedFile "+sub+" /Params <</ModDate (D:20261201120000+01'00')>>>>", []byte(a.data))
		uf := fmt.Sprintf("/UF (%s)", a.name)
		if a.noUF {
			uf = ""
		}
		rel := ""
		if a.rel != "" {
			rel = "/AFRelationship /" + a.rel
		}
		fs := d.Add(fmt.Sprintf("<</Type /Filespec /F (%s) %s /EF <</F %d 0 R>> %s>>", a.name, uf, ef, rel))
		if !a.noAF {
			af = append(af, fmt.Sprintf("%d 0 R", fs))
			if afDup {
				af = append(af, fmt.Sprintf("%d 0 R", fs))
			}
		}
		if !a.noNames {
			entry := fmt.Sprintf("(%s) %d 0 R", a.name, fs)
			if kids {
				k := d.Add(fmt.Sprintf("<</Names [%s] /Limits [(%s) (%s)]>>", entry, a.name, a.name))
				kidRefs = append(kidRefs, fmt.Sprintf("%d 0 R", k))
			} else {
				names = append(names, entry)
			}
		}
	}
	d.CatalogExtra += " /AF [" + strings.Join(af, " ") + "]"
	if kids {
		d.CatalogExtra += " /Names <</EmbeddedFiles <</Kids [" + strings.Join(kidRefs, " ") + "]>>>>"
	} else {
		d.CatalogExtra += " /Names <</EmbeddedFiles <</Names [" + strings.Join(names, " ") + "]>>>>"
	}
	return d.Bytes()
}

// TestMultipleAttachments checks documents with supporting documents
// besides the invoice: they are allowed and checked by the PDF/A rules of
// 6.8 only; the invoice is found in any position and name tree layout.
func TestMultipleAttachments(t *testing.T) {
	inv := att{name: "factur-x.xml", rel: "Alternative", sub: "text/xml", data: string(mustRead("testdata/factur-x.xml"))}
	pdfAtt := att{name: "Aufmass.pdf", rel: "Supplement", sub: "application/pdf", data: "%PDF-1.7 fake"}
	png := att{name: "foto.png", rel: "Unspecified", sub: "image/png", data: "\x89PNG"}
	other := att{name: "lieferschein.xml", rel: "Supplement", sub: "text/xml", data: "<x/>"}
	mod := func(a att, f func(*att)) att { f(&a); return a }
	cases := []struct {
		name      string
		atts      []att
		kids, dup bool
		want      []string // rule IDs
		invoice   int      // length of the chosen invoice, 0 for the fixture
	}{
		{name: "invoice, PDF and PNG", atts: []att{inv, pdfAtt, png}},
		{name: "supporting documents first", atts: []att{pdfAtt, png, inv}},
		{name: "name tree with kids", atts: []att{pdfAtt, inv, png}, kids: true},
		{name: "AF lists a file specification twice", atts: []att{inv, pdfAtt}, dup: true},
		{name: "another XML attachment", atts: []att{inv, other}},
		{name: "supporting document only in the AF array", atts: []att{inv, mod(pdfAtt, func(a *att) { a.noNames = true })}},
		{name: "supporting document without AFRelationship", atts: []att{inv, mod(pdfAtt, func(a *att) { a.rel = "" })}, want: []string{"6.8-3"}},
		{name: "supporting document not in the AF array", atts: []att{inv, mod(pdfAtt, func(a *att) { a.noAF = true })}, want: []string{"6.8-4"}},
		{name: "supporting document without MIME type", atts: []att{inv, mod(pdfAtt, func(a *att) { a.sub = "" })}, want: []string{"6.8-1"}},
		{name: "supporting document without UF", atts: []att{inv, mod(pdfAtt, func(a *att) { a.noUF = true })}, want: []string{"6.8-2"}},
		{name: "two invoice files", atts: []att{inv, mod(inv, func(a *att) { a.name = "xrechnung.xml" })}, want: []string{"FX-ATTACHMENT-07"}},
		{name: "the registered one of two factur-x.xml is used",
			atts: []att{mod(inv, func(a *att) { a.data = "<broken"; a.noNames = true }), inv},
			want: []string{"FX-ATTACHMENT-07"}},
		{name: "only a misnamed invoice", atts: []att{pdfAtt, mod(inv, func(a *att) { a.name = "rechnung.xml" })}, want: []string{"FX-ATTACHMENT-01"}, invoice: -1},
		{name: "invoice name in other letter case", atts: []att{mod(inv, func(a *att) { a.name = "Factur-X.xml" }), pdfAtt}, want: []string{"FX-ATTACHMENT-08", "FX-XMP-09"}},
		{name: "invoice only in the AF array", atts: []att{mod(inv, func(a *att) { a.noNames = true }), pdfAtt}, want: []string{"FX-ATTACHMENT-09"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := check(t, multiDoc(c.atts, c.kids, c.dup), Options{PDFA: true})
			if got := ids(res.Findings); !slices.Equal(got, c.want) {
				t.Errorf("findings %v, want %v", res.Findings, c.want)
			}
			switch {
			case c.invoice < 0:
				if res.Invoice != nil {
					t.Errorf("invoice %s found", res.Invoice.FileName)
				}
			case res.Invoice == nil || len(res.Invoice.XML) != len(inv.data):
				t.Errorf("wrong invoice chosen: %+v", res.Invoice)
			}
			for _, f := range res.Findings {
				if f.RuleID == "FX-ATTACHMENT-01" && !strings.Contains(f.Message, "rechnung.xml is probably misnamed") {
					t.Errorf("message %q", f.Message)
				}
			}
		})
	}
}
