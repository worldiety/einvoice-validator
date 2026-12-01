package facturx

import (
	"bytes"
	"slices"
	"strings"
	"testing"
)

// TestHybridRules covers the business rules for hybrid documents of the
// Factur-X specification (BR-HYBRID-*), see the package documentation.
func TestHybridRules(t *testing.T) {
	const (
		en16931 = "urn:cen.eu:en16931:2017"
		basicWL = "urn:factur-x.eu:1p0:basicwl"
		minimum = "urn:factur-x.eu:1p0:minimum"
		xr      = "urn:cen.eu:en16931:2017#compliant#urn:xeinkauf.de:kosit:xrechnung_3.0"
	)
	base := string(mustRead("testdata/factur-x.xml"))
	// invoice returns the fixture XML with another guideline, type code and
	// seller and buyer countries
	invoice := func(guideline, typeCode, seller, buyer string) string {
		x := strings.Replace(base, "<ram:ID>"+en16931+"</ram:ID>", "<ram:ID>"+guideline+"</ram:ID>", 1)
		x = strings.Replace(x, "<ram:TypeCode>380</ram:TypeCode>", "<ram:TypeCode>"+typeCode+"</ram:TypeCode>", 1)
		x = strings.Replace(x, "<ram:CountryID>DE</ram:CountryID>", "<ram:CountryID>"+seller+"</ram:CountryID>", 1)
		return strings.Replace(x, "<ram:CountryID>DE</ram:CountryID>", "<ram:CountryID>"+buyer+"</ram:CountryID>", 1)
	}
	doc := func(f func(*fxDoc)) []byte {
		d := defaultFX()
		f(&d)
		return d.bytes()
	}
	level := func(d *fxDoc, name, lvl string) {
		d.name = name
		d.xmp = fxProps("INVOICE", name, "1.0", lvl)
	}
	cases := []struct {
		name string
		data []byte
		want []string
	}{
		{"EN 16931 in Germany with Alternative", doc(func(*fxDoc) {}), nil},
		{"EN 16931 in Germany with Data", doc(func(d *fxDoc) { d.spec = "/AFRelationship /Data" }), []string{"FX-ATTACHMENT-10"}},
		{"EN 16931 from France with Data", doc(func(d *fxDoc) {
			d.spec = "/AFRelationship /Data"
			d.xml = invoice(en16931, "380", "FR", "DE")
		}), nil},
		{"BASIC WL invoice between German parties", doc(func(d *fxDoc) {
			level(d, "factur-x.xml", "BASIC WL")
			d.spec = "/AFRelationship /Data"
			d.xml = invoice(basicWL, "380", "DE", "DE")
		}), []string{"FX-PROFILE-02"}},
		{"BASIC WL accounting aid between German parties", doc(func(d *fxDoc) {
			level(d, "factur-x.xml", "BASIC WL")
			d.spec = "/AFRelationship /Data"
			d.xml = invoice(basicWL, "751", "DE", "DE")
		}), nil},
		{"MINIMUM to a buyer abroad, but with Alternative", doc(func(d *fxDoc) {
			level(d, "factur-x.xml", "MINIMUM")
			d.xml = invoice(minimum, "380", "DE", "AT")
		}), []string{"FX-ATTACHMENT-10"}},
		{"XRECHNUNG between French parties", doc(func(d *fxDoc) {
			level(d, "xrechnung.xml", "XRECHNUNG")
			d.xml = invoice(xr, "380", "FR", "FR")
		}), []string{"FX-PROFILE-02"}},
		{"PDF/A-4f", doc(func(d *fxDoc) { d.part, d.conformance = "4", "F" }), []string{"FX-PDF-02"}},
		{"PDF/A-4e", doc(func(d *fxDoc) { d.part, d.conformance = "4", "E" }), []string{"FX-PDF-01", "FX-PDF-02"}},
		{"PDF/A-2b", doc(func(d *fxDoc) { d.part = "2" }), []string{"FX-PDF-01"}},
		{"extension schema prefix", func() []byte {
			b := doc(func(*fxDoc) {})
			return bytes.Replace(b, []byte("<pdfaSchema:prefix>fx<"), []byte("<pdfaSchema:prefix>fz<"), 1)
		}(), []string{"FX-XMP-10"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := check(t, c.data, Options{PDFA: true})
			var got []string
			for _, f := range res.Findings {
				if strings.HasPrefix(f.RuleID, "FX-") {
					got = append(got, f.RuleID)
				}
			}
			slices.Sort(got)
			got = slices.Compact(got)
			if !slices.Equal(got, c.want) {
				t.Errorf("findings %v, want %v", res.Findings, c.want)
			}
		})
	}
}

func TestDuplicateInvoicesAndFileTypes(t *testing.T) {
	inv := att{name: "factur-x.xml", rel: "Alternative", sub: "text/xml", data: string(mustRead("testdata/factur-x.xml"))}
	copyOf := inv
	copyOf.name = "zugferd-invoice.xml"
	other := copyOf
	other.data = strings.Replace(inv.data, "RE-2026-0001", "RE-2026-0002", 1)
	exe := att{name: "tool.exe", rel: "Supplement", sub: "application/octet-stream", data: "MZ"}
	for _, c := range []struct {
		name string
		atts []att
		want map[string]string // rule -> severity
	}{
		{"identical copies", []att{inv, copyOf}, map[string]string{"FX-ATTACHMENT-07": "warning"}},
		{"different invoices", []att{inv, other}, map[string]string{"FX-ATTACHMENT-07": "error"}},
		{"unlisted file type", []att{inv, exe}, map[string]string{"FX-ATTACHMENT-11": "information"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			res := check(t, multiDoc(c.atts, false, false), Options{PDFA: true})
			got := map[string]string{}
			for _, f := range res.Findings {
				got[f.RuleID] = f.Severity.String()
			}
			for rule, sev := range c.want {
				if got[rule] != sev {
					t.Errorf("%s: %q, want %q (%v)", rule, got[rule], sev, res.Findings)
				}
			}
			if len(got) != len(c.want) {
				t.Errorf("findings %v", res.Findings)
			}
		})
	}
}
