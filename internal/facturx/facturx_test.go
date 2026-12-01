package facturx

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/worldiety/einvoice-validator/internal/pdf"
	"github.com/worldiety/einvoice-validator/internal/pdf/pdftest"
	"github.com/worldiety/einvoice-validator/internal/report"
)

// The typst fixtures were created with typst 0.15.1:
//
//	typst compile --ignore-system-fonts --pdf-standard a-3b --creation-timestamp 1764590400 typst-facturx.typ typst-facturx-a3b.pdf
//
// typst cannot write custom XMP properties, so typst-facturx-xmp.pdf adds
// the Factur-X XMP properties and their extension schema in an
// incremental update written by withFacturXMP. Run the tests with
// UPDATE_TESTDATA=1 to rewrite it.

const fxSchema = `<rdf:li rdf:parseType="Resource"><pdfaSchema:schema>Factur-X PDFA Extension Schema</pdfaSchema:schema><pdfaSchema:namespaceURI>urn:factur-x:pdfa:CrossIndustryDocument:invoice:1p0#</pdfaSchema:namespaceURI><pdfaSchema:prefix>fx</pdfaSchema:prefix><pdfaSchema:property><rdf:Seq>` +
	`<rdf:li rdf:parseType="Resource"><pdfaProperty:name>DocumentFileName</pdfaProperty:name><pdfaProperty:valueType>Text</pdfaProperty:valueType><pdfaProperty:category>external</pdfaProperty:category><pdfaProperty:description>The name of the embedded XML document</pdfaProperty:description></rdf:li>` +
	`<rdf:li rdf:parseType="Resource"><pdfaProperty:name>DocumentType</pdfaProperty:name><pdfaProperty:valueType>Text</pdfaProperty:valueType><pdfaProperty:category>external</pdfaProperty:category><pdfaProperty:description>The type of the hybrid document in capital letters, e.g. INVOICE or ORDER</pdfaProperty:description></rdf:li>` +
	`<rdf:li rdf:parseType="Resource"><pdfaProperty:name>Version</pdfaProperty:name><pdfaProperty:valueType>Text</pdfaProperty:valueType><pdfaProperty:category>external</pdfaProperty:category><pdfaProperty:description>The actual version of the standard applying to the embedded XML document</pdfaProperty:description></rdf:li>` +
	`<rdf:li rdf:parseType="Resource"><pdfaProperty:name>ConformanceLevel</pdfaProperty:name><pdfaProperty:valueType>Text</pdfaProperty:valueType><pdfaProperty:category>external</pdfaProperty:category><pdfaProperty:description>The conformance level of the embedded XML document</pdfaProperty:description></rdf:li>` +
	`</rdf:Seq></pdfaSchema:property></rdf:li>`

// fxProps are the Factur-X properties of the fixture.
func fxProps(docType, fileName, version, level string) string {
	var b strings.Builder
	b.WriteString(`<rdf:Description rdf:about="" xmlns:fx="urn:factur-x:pdfa:CrossIndustryDocument:invoice:1p0#">`)
	for _, p := range [][2]string{{"DocumentType", docType}, {"DocumentFileName", fileName}, {"Version", version}, {"ConformanceLevel", level}} {
		if p[1] != "" {
			fmt.Fprintf(&b, "<fx:%s>%s</fx:%s>", p[0], p[1], p[0])
		}
	}
	b.WriteString(`</rdf:Description>`)
	return b.String()
}

var metadataRefRE = regexp.MustCompile(`/Metadata\s*\d+\s+\d+\s+R`)

// withFacturXMP appends an incremental update to a typst PDF that
// replaces the XMP metadata: schema is inserted into the extension schema
// container and props after the existing description.
func withFacturXMP(t testing.TB, base []byte, schema, props string) []byte {
	t.Helper()
	doc, err := pdf.Open(base, pdf.Options{})
	if err != nil {
		t.Fatal(err)
	}
	rootRef := doc.Trailer().Get("Root").(pdf.Ref)
	root, _ := doc.Indirect(rootRef.Num)
	raw := base[root.Offset:]
	start := bytes.Index(raw, []byte("obj")) + 3
	end := bytes.Index(raw, []byte("endobj"))
	catalog := strings.TrimSpace(string(raw[start:end]))
	md := doc.Resolve(doc.Catalog().Get("Metadata")).(*pdf.Stream)
	xmp, err := doc.Decode(md)
	if err != nil {
		t.Fatal(err)
	}
	x := strings.Replace(string(xmp), "</rdf:Bag></pdfaExtension:schemas>", schema+"</rdf:Bag></pdfaExtension:schemas>", 1)
	x = strings.Replace(x, "</rdf:Description></rdf:RDF>", "</rdf:Description>"+props+"</rdf:RDF>", 1)
	newMD := len(doc.ObjectNumbers()) + 1
	catalog = metadataRefRE.ReplaceAllString(catalog, fmt.Sprintf("/Metadata %d 0 R", newMD))
	id, _ := doc.Trailer().Get("ID").(pdf.Array)
	var ids []string
	for _, s := range id {
		ids = append(ids, fmt.Sprintf("<%x>", s.(pdf.String).Value))
	}
	trailer := fmt.Sprintf("/Root %s /Info %s /ID [%s]", rootRef, doc.Trailer().Get("Info").(pdf.Ref), strings.Join(ids, " "))
	return pdftest.AppendUpdate(base, []*pdftest.Object{
		{Num: rootRef.Num, Body: catalog},
		{Num: newMD, Body: "<</Type /Metadata /Subtype /XML>>", Stream: []byte(x)},
	}, trailer)
}

func readFile(t testing.TB, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func check(t testing.TB, data []byte, opts Options) *Result {
	t.Helper()
	res, err := Check(data, opts)
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	return res
}

func ids(fs []report.Finding) []string {
	var res []string
	for _, f := range fs {
		res = append(res, f.RuleID)
	}
	slices.Sort(res)
	return slices.Compact(res)
}

func TestTypstFacturX(t *testing.T) {
	base := readFile(t, "testdata/typst-facturx-a3b.pdf")
	data := withFacturXMP(t, base, fxSchema, fxProps("INVOICE", "factur-x.xml", "1.0", "EN 16931"))
	const fixture = "testdata/typst-facturx-xmp.pdf"
	if os.Getenv("UPDATE_TESTDATA") != "" {
		if err := os.WriteFile(fixture, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Equal(data, readFile(t, fixture)) {
		t.Fatalf("%s is outdated, run with UPDATE_TESTDATA=1", fixture)
	}
	res := check(t, data, Options{PDFA: true})
	if len(res.Findings) != 0 {
		t.Errorf("unexpected findings: %v", res.Findings)
	}
	want := Metadata{DocumentType: "INVOICE", DocumentFileName: "factur-x.xml", Version: "1.0", ConformanceLevel: "EN 16931",
		Namespace: NamespaceFacturX, PDFAPart: 3, PDFAConformance: "B"}
	if res.Metadata != want {
		t.Errorf("metadata %+v", res.Metadata)
	}
	inv := res.Invoice
	if inv == nil || inv.FileName != "factur-x.xml" || inv.MIME != "text/xml" || inv.AFRelationship != "Alternative" ||
		!bytes.Equal(inv.XML, readFile(t, "testdata/factur-x.xml")) {
		t.Errorf("invoice %+v", inv)
	}

	// the plain typst output has the attachment but no Factur-X metadata
	res = check(t, base, Options{PDFA: true})
	if got := ids(res.Findings); !slices.Equal(got, []string{"FX-XMP-02"}) {
		t.Errorf("plain typst file: %v", res.Findings)
	}
	if res.Invoice == nil || len(res.Invoice.XML) == 0 {
		t.Error("invoice not found in the plain typst file")
	}
}

func TestXMPRules(t *testing.T) {
	base := readFile(t, "testdata/typst-facturx-a3b.pdf")
	missingProp := strings.Replace(fxSchema, `<rdf:li rdf:parseType="Resource"><pdfaProperty:name>Version</pdfaProperty:name><pdfaProperty:valueType>Text</pdfaProperty:valueType><pdfaProperty:category>external</pdfaProperty:category><pdfaProperty:description>The actual version of the standard applying to the embedded XML document</pdfaProperty:description></rdf:li>`, "", 1)
	cases := []struct {
		rule          string
		schema, props string
	}{
		{"FX-XMP-03", fxSchema, fxProps("", "factur-x.xml", "1.0", "EN 16931")},
		{"FX-XMP-03", fxSchema, fxProps("RECEIPT", "factur-x.xml", "1.0", "EN 16931")},
		{"FX-XMP-04", fxSchema, fxProps("INVOICE", "", "1.0", "EN 16931")},
		{"FX-XMP-04", fxSchema, fxProps("INVOICE", "invoice.xml", "1.0", "EN 16931")},
		{"FX-XMP-08", fxSchema, fxProps("INVOICE", "factur-x.xml", "1.0", "XRECHNUNG")},
		{"FX-XMP-05", fxSchema, fxProps("INVOICE", "xrechnung.xml", "9.9", "XRECHNUNG")},
		{"FX-XMP-05", fxSchema, fxProps("INVOICE", "factur-x.xml", "", "EN 16931")},
		{"FX-XMP-05", fxSchema, fxProps("INVOICE", "factur-x.xml", "2.0", "EN 16931")},
		{"FX-XMP-06", fxSchema, fxProps("INVOICE", "factur-x.xml", "1.0", "")},
		{"FX-XMP-06", fxSchema, fxProps("INVOICE", "factur-x.xml", "1.0", "COMFORT")},
		{"FX-XMP-07", "", fxProps("INVOICE", "factur-x.xml", "1.0", "EN 16931")},
		{"FX-XMP-07", missingProp, fxProps("INVOICE", "factur-x.xml", "1.0", "EN 16931")},
		{"FX-PROFILE-01", fxSchema, fxProps("INVOICE", "factur-x.xml", "1.0", "EXTENDED")},
	}
	for _, c := range cases {
		res := check(t, withFacturXMP(t, base, c.schema, c.props), Options{})
		if !slices.Contains(ids(res.Findings), c.rule) {
			t.Errorf("%s not reported for %s: %v", c.rule, c.props, res.Findings)
		}
	}
	// without the extension schema PDF/A rule 6.6.2.3.1-1 fails as well
	res := check(t, withFacturXMP(t, base, "", fxProps("INVOICE", "factur-x.xml", "1.0", "EN 16931")), Options{PDFA: true})
	if !slices.Contains(ids(res.Findings), "6.6.2.3.1-1") {
		t.Errorf("PDF/A rule 6.6.2.3.1-1 not reported: %v", res.Findings)
	}
}

// fxDoc builds a synthetic Factur-X document.
type fxDoc struct {
	name, spec, efDict string
	xml                string
	inAF, inNames      bool
	xmp                string
	part, conformance  string
}

func defaultFX() fxDoc {
	return fxDoc{
		name:    "factur-x.xml",
		spec:    "/AFRelationship /Alternative",
		efDict:  "/Subtype /text#2Fxml /Params <</ModDate (D:20261201120000+01'00')>>",
		xml:     string(mustRead("testdata/factur-x.xml")),
		inAF:    true,
		inNames: true,
		xmp:     fxProps("INVOICE", "factur-x.xml", "1.0", "EN 16931"),
		part:    "3",
	}
}

func mustRead(name string) []byte {
	data, err := os.ReadFile(name)
	if err != nil {
		panic(err)
	}
	return data
}

func (f fxDoc) bytes() []byte {
	d := pdftest.NewDoc()
	d.Part = f.part
	if f.conformance != "" {
		d.Conformance = f.conformance
	}
	ext := `<rdf:Description rdf:about="" xmlns:pdfaExtension="http://www.aiim.org/pdfa/ns/extension/" xmlns:pdfaSchema="http://www.aiim.org/pdfa/ns/schema#" xmlns:pdfaProperty="http://www.aiim.org/pdfa/ns/property#"><pdfaExtension:schemas><rdf:Bag>` + fxSchema + `</rdf:Bag></pdfaExtension:schemas></rdf:Description>`
	d.XMPProperties = ext + f.xmp
	ef := d.AddStream("<</Type /EmbeddedFile "+f.efDict+">>", []byte(f.xml))
	fs := d.Add(fmt.Sprintf("<</Type /Filespec /F (%s) /UF (%s) /EF <</F %d 0 R /UF %d 0 R>> %s>>", f.name, f.name, ef, ef, f.spec))
	if f.inAF {
		d.CatalogExtra += fmt.Sprintf(" /AF [%d 0 R]", fs)
	}
	if f.inNames {
		d.CatalogExtra += fmt.Sprintf(" /Names <</EmbeddedFiles <</Names [(%s) %d 0 R]>>>>", f.name, fs)
	}
	return d.Bytes()
}

func TestAttachmentRules(t *testing.T) {
	good := check(t, defaultFX().bytes(), Options{PDFA: true})
	if len(good.Findings) != 0 {
		t.Fatalf("synthetic Factur-X document: %v", good.Findings)
	}
	mod := func(f func(*fxDoc)) []byte {
		d := defaultFX()
		f(&d)
		return d.bytes()
	}
	cases := []struct {
		rule string
		data []byte
	}{
		{"FX-PDF-01", mod(func(d *fxDoc) { d.part = "2" })},
		{"FX-ATTACHMENT-01", mod(func(d *fxDoc) { d.name = "invoice.xml" })},
		{"FX-ATTACHMENT-02", mod(func(d *fxDoc) { d.inAF = false })},
		{"FX-ATTACHMENT-03", mod(func(d *fxDoc) { d.spec = "" })},
		{"FX-ATTACHMENT-03", mod(func(d *fxDoc) { d.spec = "/AFRelationship /Supplement" })},
		{"FX-ATTACHMENT-04", mod(func(d *fxDoc) { d.efDict = "/Subtype /application#2Fpdf /Params <</ModDate (D:20261201)>>" })},
		{"FX-ATTACHMENT-04", mod(func(d *fxDoc) { d.efDict = "/Params <</ModDate (D:20261201)>>" })},
		{"FX-ATTACHMENT-05", mod(func(d *fxDoc) { d.efDict = "/Subtype /text#2Fxml" })},
		{"FX-ATTACHMENT-05", mod(func(d *fxDoc) { d.efDict = "/Subtype /text#2Fxml /Params <</ModDate (yesterday)>>" })},
		{"FX-ATTACHMENT-06", mod(func(d *fxDoc) { d.efDict = "/Subtype /text#2Fxml /Filter /FlateDecode" })},
		{"FX-ATTACHMENT-08", mod(func(d *fxDoc) { d.name = "Factur-X.xml" })},
		{"FX-XMP-09", mod(func(d *fxDoc) { d.name = "xrechnung.xml" })},
		{"FX-ATTACHMENT-09", mod(func(d *fxDoc) { d.inNames = false })},
		{"FX-XML-01", mod(func(d *fxDoc) { d.xml = "<rsm:CrossIndustryInvoice" })},
		{"FX-XML-02", mod(func(d *fxDoc) { d.xml = "<Invoice xmlns=\"urn:oasis:names:specification:ubl:schema:xsd:Invoice-2\"/>" })},
		{"FX-XMP-01", func() []byte {
			d := pdftest.NewDoc()
			d.NoMetadata = true
			return d.Bytes()
		}()},
		{"FX-XMP-02", mod(func(d *fxDoc) { d.xmp = "" })},
	}
	for _, c := range cases {
		res := check(t, c.data, Options{})
		if !slices.Contains(ids(res.Findings), c.rule) {
			t.Errorf("%s not reported: %v", c.rule, res.Findings)
		}
		for _, f := range res.Findings {
			if f.Source != report.SourceFacturX && f.Source != report.SourcePDF {
				t.Errorf("%s: unexpected source %v", c.rule, f)
			}
		}
	}
	// two invoices
	two := func() []byte {
		d := pdftest.NewDoc()
		ef := d.AddStream("<</Type /EmbeddedFile /Subtype /text#2Fxml>>", mustRead("testdata/factur-x.xml"))
		a := d.Add(fmt.Sprintf("<</Type /Filespec /F (factur-x.xml) /UF (factur-x.xml) /AFRelationship /Data /EF <</F %d 0 R>>>>", ef))
		b := d.Add(fmt.Sprintf("<</Type /Filespec /F (xrechnung.xml) /UF (xrechnung.xml) /AFRelationship /Data /EF <</F %d 0 R>>>>", ef))
		d.CatalogExtra = fmt.Sprintf("/AF [%d 0 R %d 0 R]", a, b)
		return d.Bytes()
	}()
	if res := check(t, two, Options{}); !slices.Contains(ids(res.Findings), "FX-ATTACHMENT-07") {
		t.Errorf("two invoices not reported: %v", res.Findings)
	}
}

func TestOtherFlavours(t *testing.T) {
	// ZUGFeRD 1.0 with its own namespace, file name and root element
	d := defaultFX()
	d.name = "ZUGFeRD-invoice.xml"
	d.xml = `<rsm:CrossIndustryDocument xmlns:rsm="urn:ferd:CrossIndustryDocument:invoice:1p0" xmlns:ram="urn:un:unece:uncefact:data:standard:ReusableAggregateBusinessInformationEntity:12"><rsm:SpecifiedExchangedDocumentContext><ram:GuidelineSpecifiedDocumentContextParameter><ram:ID>urn:ferd:CrossIndustryDocument:invoice:1p0:comfort</ram:ID></ram:GuidelineSpecifiedDocumentContextParameter></rsm:SpecifiedExchangedDocumentContext></rsm:CrossIndustryDocument>`
	d.xmp = strings.ReplaceAll(fxProps("INVOICE", "ZUGFeRD-invoice.xml", "1.0", "COMFORT"), NamespaceFacturX, NamespaceZUGFeRD1)
	data := d.bytes()
	res := check(t, data, Options{})
	// the extension schema of the fixture describes the Factur-X namespace
	if got := ids(res.Findings); !slices.Equal(got, []string{"FX-XMP-07"}) {
		t.Errorf("ZUGFeRD 1.0: %v", res.Findings)
	}
	if res.Metadata.Namespace != NamespaceZUGFeRD1 || res.Metadata.ConformanceLevel != "COMFORT" || res.Invoice == nil {
		t.Errorf("ZUGFeRD 1.0 metadata %+v", res.Metadata)
	}
	// XRechnung in a Factur-X container
	d = defaultFX()
	d.name = "xrechnung.xml"
	d.xml = strings.Replace(d.xml, "urn:cen.eu:en16931:2017<", "urn:cen.eu:en16931:2017#compliant#urn:xeinkauf.de:kosit:xrechnung_3.0<", 1)
	d.xmp = fxProps("INVOICE", "xrechnung.xml", "1.0", "XRECHNUNG")
	if res := check(t, d.bytes(), Options{PDFA: true}); len(res.Findings) != 0 {
		t.Errorf("XRechnung: %v", res.Findings)
	}
}

func TestErrors(t *testing.T) {
	if _, err := Check([]byte("not a pdf"), Options{}); !errors.Is(err, pdf.ErrNotPDF) {
		t.Errorf("not a PDF: %v", err)
	}
	d := pdftest.NewDoc()
	d.Trailer = "/Encrypt <</Filter /Standard /V 1 /R 2>>"
	if _, err := Check(d.Bytes(), Options{}); !errors.Is(err, ErrEncrypted) {
		t.Errorf("encrypted: %v", err)
	}
}

func FuzzCheck(f *testing.F) {
	f.Add(defaultFX().bytes())
	f.Add(mustRead("testdata/typst-facturx-xmp.pdf"))
	f.Fuzz(func(t *testing.T, data []byte) {
		res, err := Check(data, Options{PDFA: true, Limits: pdf.Limits{MaxStreamSize: 1 << 20, MaxObjects: 10000}})
		if err != nil {
			return
		}
		for _, fd := range res.Findings {
			if fd.RuleID == "PDFA-INTERNAL" {
				t.Fatalf("internal error: %v", fd)
			}
		}
	})
}
