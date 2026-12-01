package pdfa

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/worldiety/einvoice-validator/internal/pdf/pdftest"
)

// ruleCase is a pair of synthetic documents for one rule: fail must
// report the rule, pass must not.
type ruleCase struct {
	rule       string
	fail, pass func() []byte
	// setup, if set, runs before validating the failing document and
	// returns a function restoring the previous state.
	setup func() func()
}

func content(c string) func(*pdftest.Doc) { return func(d *pdftest.Doc) { d.Content = c } }

func resources(r string) func(*pdftest.Doc) { return func(d *pdftest.Doc) { d.Resources = r } }

func catalog(extra string) func(*pdftest.Doc) {
	return func(d *pdftest.Doc) { d.CatalogExtra += " " + extra }
}

func page(extra string) func(*pdftest.Doc) {
	return func(d *pdftest.Doc) { d.PageExtra += " " + extra }
}

// object adds an object and calls use with its number.
func object(body string, use func(d *pdftest.Doc, n int)) func(*pdftest.Doc) {
	return func(d *pdftest.Doc) { use(d, d.Add(body)) }
}

func stream(dict string, data []byte, use func(d *pdftest.Doc, n int)) func(*pdftest.Doc) {
	return func(d *pdftest.Doc) { use(d, d.AddStream(dict, data)) }
}

func xmp(props string) func(*pdftest.Doc) {
	return func(d *pdftest.Doc) { d.XMPProperties += props }
}

// simple returns a test case where the documents differ by one
// modification.
func simple(rule string, fail, pass func(*pdftest.Doc)) ruleCase {
	return ruleCase{rule: rule, fail: func() []byte { return doc(fail) }, pass: func() []byte { return doc(pass) }}
}

func none(*pdftest.Doc) {}

// form adds an empty form XObject and returns its number.
func form(d *pdftest.Doc, extra string, data string) int {
	return d.AddStream("<</Type /XObject /Subtype /Form /BBox [0 0 10 10] "+extra+">>", []byte(data))
}

// ttFont describes a TrueType font for the font tests.
type ttFont struct {
	symbolic    bool
	encoding    string
	notEmbedded bool
	cmaps       []pdftest.CmapSubtable
	advances    []uint16
	widths      string
	first, last int
	extra       string
	descExtra   string
	subtype     string
}

func defaultTT() ttFont {
	return ttFont{
		encoding: "/WinAnsiEncoding",
		cmaps:    []pdftest.CmapSubtable{{Platform: 3, Encoding: 1, Map: map[uint32]uint16{'A': 1, 'B': 2}}},
		advances: []uint16{500, 600, 700},
		widths:   "600 700",
		first:    65, last: 66,
	}
}

func (f ttFont) add(d *pdftest.Doc) int {
	flags := 32
	if f.symbolic {
		flags = 4
	}
	file := ""
	if !f.notEmbedded {
		prog := pdftest.TrueType(f.advances, f.cmaps...)
		file = fmt.Sprintf("/FontFile2 %d 0 R", d.AddStream(fmt.Sprintf("<</Length1 %d>>", len(prog)), prog))
	}
	desc := d.Add(fmt.Sprintf("<</Type /FontDescriptor /FontName /ABCDEF+Test /Flags %d /FontBBox [0 0 1000 1000] /ItalicAngle 0 /Ascent 800 /Descent -200 /CapHeight 700 /StemV 80 %s %s>>", flags, file, f.descExtra))
	enc := ""
	if f.encoding != "" {
		enc = "/Encoding " + f.encoding
	}
	sub := f.subtype
	if sub == "" {
		sub = "/TrueType"
	}
	return d.Add(fmt.Sprintf("<</Type /Font /Subtype %s /BaseFont /ABCDEF+Test %s /FirstChar %d /LastChar %d /Widths [%s] /FontDescriptor %d 0 R %s>>",
		sub, enc, f.first, f.last, f.widths, desc, f.extra))
}

// withTT uses a TrueType font for the text in content.
func withTT(f ttFont, text string) func(*pdftest.Doc) {
	return func(d *pdftest.Doc) {
		n := f.add(d)
		d.Resources = fmt.Sprintf("/Font <</F1 %d 0 R>>", n)
		d.Content = "BT /F1 12 Tf " + text + " Tj ET"
	}
}

// cidFont describes a Type 0 font with a CIDFontType2 descendant.
type cidFont struct {
	encoding   string // Encoding value of the Type 0 font, default /Identity-H
	cidExtra   string // extra entries of the CIDFont
	descExtra  string
	cidToGID   string
	cidSystem  string
	advances   []uint16
	noCIDToGID bool
}

func (f cidFont) add(d *pdftest.Doc) int {
	adv := f.advances
	if adv == nil {
		adv = []uint16{500, 600, 700}
	}
	prog := pdftest.TrueType(adv, pdftest.CmapSubtable{Platform: 3, Encoding: 1, Map: map[uint32]uint16{'A': 1}})
	ff := d.AddStream(fmt.Sprintf("<</Length1 %d>>", len(prog)), prog)
	desc := d.Add(fmt.Sprintf("<</Type /FontDescriptor /FontName /ABCDEF+Test /Flags 32 /FontBBox [0 0 1000 1000] /ItalicAngle 0 /Ascent 800 /Descent -200 /CapHeight 700 /StemV 80 /FontFile2 %d 0 R %s>>", ff, f.descExtra))
	c2g := "/CIDToGIDMap /Identity"
	if f.cidToGID != "" {
		c2g = "/CIDToGIDMap " + f.cidToGID
	}
	if f.noCIDToGID {
		c2g = ""
	}
	si := f.cidSystem
	if si == "" {
		si = "<</Registry (Adobe) /Ordering (Identity) /Supplement 0>>"
	}
	cid := d.Add(fmt.Sprintf("<</Type /Font /Subtype /CIDFontType2 /BaseFont /ABCDEF+Test /CIDSystemInfo %s /FontDescriptor %d 0 R %s /W [1 [600 700]] %s>>", si, desc, c2g, f.cidExtra))
	enc := f.encoding
	if enc == "" {
		enc = "/Identity-H"
	}
	return d.Add(fmt.Sprintf("<</Type /Font /Subtype /Type0 /BaseFont /ABCDEF+Test /Encoding %s /DescendantFonts [%d 0 R]>>", enc, cid))
}

func withCID(f cidFont, text string) func(*pdftest.Doc) {
	return func(d *pdftest.Doc) {
		n := f.add(d)
		d.Resources = fmt.Sprintf("/Font <</F1 %d 0 R>>", n)
		d.Content = "BT /F1 12 Tf " + text + " Tj ET"
	}
}

// embeddedCMap returns a CMap stream adder for Type 0 encodings.
func embeddedCMap(dictExtra, body string) func(d *pdftest.Doc) string {
	return func(d *pdftest.Doc) string {
		data := "/CIDInit /ProcSet findresource begin 12 dict begin begincmap\n" +
			"/CMapName /Test-H def /CMapType 1 def\n1 begincodespacerange <0000> <FFFF> endcodespacerange\n" + body +
			"\nendcmap CMapName currentdict /CMap defineresource pop end end"
		n := d.AddStream("<</Type /CMap /CMapName /Test-H /CIDSystemInfo <</Registry (Adobe) /Ordering (Identity) /Supplement 0>> "+dictExtra+">>", []byte(data))
		return fmt.Sprintf("%d 0 R", n)
	}
}

func withCMap(dictExtra, body string) func(*pdftest.Doc) {
	return func(d *pdftest.Doc) {
		withCID(cidFont{encoding: embeddedCMap(dictExtra, body)(d)}, "<0001>")(d)
	}
}

// jp2 builds JPEG 2000 data with an image header and colour
// specifications.
func jp2(nc uint16, bpc byte, bpcc bool, colrs ...[]byte) []byte {
	box := func(typ string, body []byte) []byte {
		b := make([]byte, 8, 8+len(body))
		binary.BigEndian.PutUint32(b, uint32(8+len(body)))
		copy(b[4:], typ)
		return append(b, body...)
	}
	ihdr := make([]byte, 14)
	binary.BigEndian.PutUint32(ihdr[0:], 1)
	binary.BigEndian.PutUint32(ihdr[4:], 1)
	binary.BigEndian.PutUint16(ihdr[8:], nc)
	ihdr[10] = bpc
	ihdr[11] = 7
	jp2h := box("ihdr", ihdr)
	if bpcc {
		jp2h = append(jp2h, box("bpcc", bytes.Repeat([]byte{7}, int(nc)))...)
	}
	for _, c := range colrs {
		jp2h = append(jp2h, box("colr", c)...)
	}
	var out []byte
	out = append(out, box("jP  ", []byte{0x0D, 0x0A, 0x87, 0x0A})...)
	out = append(out, box("ftyp", []byte("jp2 \x00\x00\x00\x00jp2 "))...)
	out = append(out, box("jp2h", jp2h)...)
	out = append(out, box("jp2c", []byte{0xFF, 0x4F, 0xFF, 0x51})...)
	return out
}

// colrEnum is a colr box body with an enumerated colour space.
func colrEnum(meth, approx byte, cs uint32) []byte {
	b := []byte{meth, 0, approx, 0, 0, 0, 0}
	binary.BigEndian.PutUint32(b[3:], cs)
	return b
}

func withJPX(data []byte, extra string) func(*pdftest.Doc) {
	return stream("<</Type /XObject /Subtype /Image /Width 1 /Height 1 /Filter /JPXDecode "+extra+">>", data, func(d *pdftest.Doc, n int) {
		d.Resources = fmt.Sprintf("/XObject <</Im1 %d 0 R>>", n)
		d.Content = "q 10 0 0 10 0 0 cm /Im1 Do Q"
	})
}

func withImage(extra string) func(*pdftest.Doc) {
	return stream("<</Type /XObject /Subtype /Image /Width 1 /Height 1 "+extra+">>", []byte{0, 0, 0}, func(d *pdftest.Doc, n int) {
		d.Resources = fmt.Sprintf("/XObject <</Im1 %d 0 R>>", n)
		d.Content = "q 10 0 0 10 0 0 cm /Im1 Do Q"
	})
}

func withGS(gs string, paint string) func(*pdftest.Doc) {
	return object("<<"+gs+">>", func(d *pdftest.Doc, n int) {
		d.Resources = fmt.Sprintf("/ExtGState <</G1 %d 0 R>>", n)
		d.Content = "/G1 gs " + paint
	})
}

// withAnnot adds an annotation; ap is the AP dictionary content or "".
func withAnnot(dict string, ap func(d *pdftest.Doc) string) func(*pdftest.Doc) {
	return func(d *pdftest.Doc) {
		a := ""
		if ap != nil {
			a = "/AP <<" + ap(d) + ">>"
		}
		n := d.Add("<</Type /Annot /Rect [0 0 10 10] " + dict + " " + a + ">>")
		d.PageExtra += fmt.Sprintf(" /Annots [%d 0 R]", n)
	}
}

func apN(d *pdftest.Doc) string { return fmt.Sprintf("/N %d 0 R", form(d, "", "")) }

func apNDict(d *pdftest.Doc) string {
	return fmt.Sprintf("/N <</On %d 0 R /Off %d 0 R>>", form(d, "", ""), form(d, "", ""))
}

// extensionSchema is a valid PDF/A extension schema with a text property
// ex:Foo and a structured property ex:Bar of a custom value type, plus
// values for both properties.
const extensionSchema = `<rdf:Description rdf:about="" xmlns:pdfaExtension="http://www.aiim.org/pdfa/ns/extension/" xmlns:pdfaSchema="http://www.aiim.org/pdfa/ns/schema#" xmlns:pdfaProperty="http://www.aiim.org/pdfa/ns/property#" xmlns:pdfaType="http://www.aiim.org/pdfa/ns/type#" xmlns:pdfaField="http://www.aiim.org/pdfa/ns/field#" xmlns:xs="http://www.aiim.org/pdfa/ns/schema#" xmlns:xp="http://www.aiim.org/pdfa/ns/property#" xmlns:xt="http://www.aiim.org/pdfa/ns/type#" xmlns:xf="http://www.aiim.org/pdfa/ns/field#" xmlns:xe="http://www.aiim.org/pdfa/ns/extension/">
<pdfaExtension:schemas><rdf:Bag>
<rdf:li rdf:parseType="Resource">
<pdfaSchema:schema>Example schema</pdfaSchema:schema>
<pdfaSchema:namespaceURI>http://example.com/ns/</pdfaSchema:namespaceURI>
<pdfaSchema:prefix>ex</pdfaSchema:prefix>
<pdfaSchema:property><rdf:Seq>
<rdf:li rdf:parseType="Resource"><pdfaProperty:name>Foo</pdfaProperty:name><pdfaProperty:valueType>Text</pdfaProperty:valueType><pdfaProperty:category>external</pdfaProperty:category><pdfaProperty:description>A text</pdfaProperty:description></rdf:li>
<rdf:li rdf:parseType="Resource"><pdfaProperty:name>Bar</pdfaProperty:name><pdfaProperty:valueType>MyType</pdfaProperty:valueType><pdfaProperty:category>internal</pdfaProperty:category><pdfaProperty:description>A struct</pdfaProperty:description></rdf:li>
</rdf:Seq></pdfaSchema:property>
<pdfaSchema:valueType><rdf:Seq>
<rdf:li rdf:parseType="Resource"><pdfaType:type>MyType</pdfaType:type><pdfaType:namespaceURI>http://example.com/type/</pdfaType:namespaceURI><pdfaType:prefix>et</pdfaType:prefix><pdfaType:description>A type</pdfaType:description>
<pdfaType:field><rdf:Seq><rdf:li rdf:parseType="Resource"><pdfaField:name>baz</pdfaField:name><pdfaField:valueType>Integer</pdfaField:valueType><pdfaField:description>A field</pdfaField:description></rdf:li></rdf:Seq></pdfaType:field>
</rdf:li>
</rdf:Seq></pdfaSchema:valueType>
</rdf:li>
</rdf:Bag></pdfaExtension:schemas>
</rdf:Description>
<rdf:Description rdf:about="" xmlns:ex="http://example.com/ns/" xmlns:et="http://example.com/type/">
<ex:Foo>hello</ex:Foo>
<ex:Bar rdf:parseType="Resource"><et:baz>42</et:baz></ex:Bar>
</rdf:Description>`

// extCase is a test case for an extension schema rule: the failing
// document applies the replacements to the valid schema.
func extCase(rule string, oldNew ...string) ruleCase {
	return simple(rule, xmp(strings.NewReplacer(oldNew...).Replace(extensionSchema)), xmp(extensionSchema))
}

// signed adds a signature field and patches ByteRange to cover the file
// minus delta bytes.
func signed(certs, signers int, delta int) func() []byte {
	return func() []byte {
		d := pdftest.NewDoc()
		contents := hex.EncodeToString(pkcs7(certs, signers))
		contents += strings.Repeat("0", 4096-len(contents))
		sig := d.Add("<</Type /Sig /Filter /Adobe.PPKLite /SubFilter /adbe.pkcs7.detached /ByteRange [0 0000000000 0000000000 0000000000] /Contents <" + contents + ">>>")
		field := d.Add(fmt.Sprintf("<</FT /Sig /T (Signature) /V %d 0 R>>", sig))
		d.CatalogExtra = fmt.Sprintf("/AcroForm <</Fields [%d 0 R] /SigFlags 3>>", field)
		data := d.Bytes()
		a := bytes.Index(data, []byte("/Contents <")) + len("/Contents ")
		b := bytes.IndexByte(data[a:], '>') + a + 1
		br := fmt.Sprintf("[0 %010d %010d %010d]", a, b, len(data)-b-delta)
		return bytes.Replace(data, []byte("[0 0000000000 0000000000 0000000000]"), []byte(br), 1)
	}
}

// embeddedFile adds an embedded file; spec are extra entries of the file
// specification, efSubtype the Subtype of the embedded file stream and
// inAF adds the file specification to the AF array of the catalog.
func embeddedFile(spec, efSubtype string, inAF bool) func(*pdftest.Doc) {
	return func(d *pdftest.Doc) {
		ef := d.AddStream("<</Type /EmbeddedFile "+efSubtype+">>", []byte("<x/>"))
		fs := d.Add(fmt.Sprintf("<</Type /Filespec /EF <</F %d 0 R /UF %d 0 R>> %s>>", ef, ef, spec))
		d.CatalogExtra += fmt.Sprintf(" /Names <</EmbeddedFiles <</Names [(a.xml) %d 0 R]>>>>", fs)
		if inAF {
			d.CatalogExtra += fmt.Sprintf(" /AF [%d 0 R]", fs)
		}
	}
}

const goodSpec = "/F (a.xml) /UF (a.xml) /AFRelationship /Data"

var ruleCases = []ruleCase{
	// 6.1 file structure
	simple("6.1.2-1", func(d *pdftest.Doc) { d.Header = "%PDF-1.8" }, none),
	simple("6.1.2-2", func(d *pdftest.Doc) { d.Comment = []byte("abcd") }, none),
	simple("6.1.3-1", func(d *pdftest.Doc) { d.NoID = true }, none),
	simple("6.1.3-2", func(d *pdftest.Doc) { d.Trailer = "/Encrypt <</Filter /Standard>>" }, none),
	simple("6.1.3-3", func(d *pdftest.Doc) { d.PostEOF = "trailing data" }, func(d *pdftest.Doc) { d.PostEOF = "" }),
	simple("6.1.4-2", func(d *pdftest.Doc) { d.XRefKeywordEOL = " \n" }, none),
	{rule: "6.1.13-7", fail: func() []byte { return doc() }, pass: func() []byte { return doc() },
		// a file with more than 8388607 objects is too large for a unit
		// test, the limit is lowered instead
		setup: func() func() {
			old := maxIndirectObjects
			maxIndirectObjects = 5
			return func() { maxIndirectObjects = old }
		}},
	simple("6.1.6-1", object("<</X <414>>>", func(*pdftest.Doc, int) {}), object("<</X <4142>>>", func(*pdftest.Doc, int) {})),
	simple("6.1.6-2", object("<</X <4G>>>", func(*pdftest.Doc, int) {}), object("<</X <41 42>>>", func(*pdftest.Doc, int) {})),
	simple("6.1.7.1-1", func(d *pdftest.Doc) {
		n := len(d.Objects) + 1
		d.Objects = append(d.Objects, &pdftest.Object{Num: n, Raw: fmt.Sprintf("%d 0 obj\n<</Length 9>>\nstream\nabc\nendstream\nendobj\n", n)})
	}, func(d *pdftest.Doc) { d.AddStream("<<>>", []byte("abc")) }),
	simple("6.1.7.1-2", func(d *pdftest.Doc) {
		n := len(d.Objects) + 1
		d.Objects = append(d.Objects, &pdftest.Object{Num: n, Raw: fmt.Sprintf("%d 0 obj\n<</Length 3>>\nstream abcendstream\nendobj\n", n)})
	}, func(d *pdftest.Doc) { d.AddStream("<<>>", []byte("abc")) }),
	simple("6.1.7.1-3", func(d *pdftest.Doc) { d.AddStream("<</F (file.bin)>>", []byte("abc")) }, func(d *pdftest.Doc) { d.AddStream("<<>>", []byte("abc")) }),
	simple("6.1.7.2-1", func(d *pdftest.Doc) {
		d.AddStream("<</Filter /LZWDecode>>", []byte{0x80, 0x0B, 0x60, 0x50, 0x22, 0x0C, 0x0C, 0x85, 0x01})
	},
		func(d *pdftest.Doc) { d.AddFlateStream("<<>>", []byte("abc")) }),
	simple("6.1.8-1", object("<</Type /Font /Subtype /Type1 /BaseFont /Ab#E9>>", func(*pdftest.Doc, int) {}),
		object("<</Type /Font /Subtype /Type1 /BaseFont /Ab#C3#A9>>", func(*pdftest.Doc, int) {})),
	simple("6.1.9-1", func(d *pdftest.Doc) {
		n := len(d.Objects) + 1
		d.Objects = append(d.Objects, &pdftest.Object{Num: n, Raw: fmt.Sprintf("%d  0 obj <</X 1>> endobj\n", n)})
	}, object("<</X 1>>", func(*pdftest.Doc, int) {})),
	simple("6.1.13-1", object("[2147483648]", func(*pdftest.Doc, int) {}), object("[2147483647 -2147483648]", func(*pdftest.Doc, int) {})),
	simple("6.1.13-2", object("[400000000000000000000000000000000000000.0]", func(*pdftest.Doc, int) {}), object("[3.0]", func(*pdftest.Doc, int) {})),
	simple("6.1.13-3", object("("+strings.Repeat("a", 32768)+")", func(*pdftest.Doc, int) {}), object("("+strings.Repeat("a", 32767)+")", func(*pdftest.Doc, int) {})),
	simple("6.1.13-4", object("/"+strings.Repeat("a", 128), func(*pdftest.Doc, int) {}), object("/"+strings.Repeat("a", 127), func(*pdftest.Doc, int) {})),
	simple("6.1.13-5", object("[0.000000000000000000000000000000000000000001]", func(*pdftest.Doc, int) {}), object("[0.0 0.5]", func(*pdftest.Doc, int) {})),
	simple("6.1.10-1", content("BI /W 1 /H 1 /CS /G /BPC 8 /F /LZW ID \x80 EI"), content("BI /W 1 /H 1 /CS /G /BPC 8 /F /AHx ID 00> EI")),
	simple("6.1.12-1", catalog("/Perms <</Foo 1>>"), catalog("/Perms <</UR3 <<>>>>")),
	simple("6.1.12-2", object("<</Type /Sig /Reference [<</Type /SigRef /TransformMethod /DocMDP /DigestMethod /MD5>>]>>", func(d *pdftest.Doc, n int) {
		d.CatalogExtra = fmt.Sprintf("/Perms <</DocMDP %d 0 R>>", n)
	}), object("<</Type /Sig /Reference [<</Type /SigRef /TransformMethod /DocMDP>>]>>", func(d *pdftest.Doc, n int) {
		d.CatalogExtra = fmt.Sprintf("/Perms <</DocMDP %d 0 R>>", n)
	})),
	simple("6.1.13-8", content(strings.Repeat("q ", 29)+strings.Repeat("Q ", 29)), content(strings.Repeat("q ", 28)+strings.Repeat("Q ", 28))),
	simple("6.1.13-9", func(d *pdftest.Doc) {
		var names []string
		for i := range 33 {
			names = append(names, fmt.Sprintf("/C%d", i))
		}
		d.Resources = "/ColorSpace <</CS1 [/DeviceN [" + strings.Join(names, " ") + "] /DeviceRGB <</FunctionType 2 /Domain [0 1] /C0 [1 1 1] /C1 [0 0 0] /N 1>>]>>"
		d.Content = "/CS1 cs 0 0 10 10 re f"
	}, func(d *pdftest.Doc) {
		d.Resources = "/ColorSpace <</CS1 [/DeviceN [/Cyan /Magenta] /DeviceRGB <</FunctionType 2 /Domain [0 1] /C0 [1 1 1] /C1 [0 0 0] /N 1>>]>>"
		d.Content = "/CS1 cs 0 0 10 10 re f"
	}),
	simple("6.1.13-10", withCMap("", "1 begincidrange <0000> <FFFF> 10 endcidrange"), withCMap("", "1 begincidrange <0000> <FFFF> 0 endcidrange")),
	simple("6.1.13-11", func(d *pdftest.Doc) { d.MediaBox = "[0 0 2 2]" }, func(d *pdftest.Doc) { d.MediaBox = "[0 0 14400 3]" }),

	// 6.2 graphics
	simple("6.2.2-1", content("0 0 10 10 re f foo"), content("0 0 10 10 re f")),
	simple("6.2.2-2", func(d *pdftest.Doc) {
		f := defaultTT().add(d)
		x := form(d, "", "BT /F1 12 Tf (A) Tj ET")
		d.Resources = fmt.Sprintf("/Font <</F1 %d 0 R>> /XObject <</X1 %d 0 R>>", f, x)
		d.Content = "/X1 Do"
	}, func(d *pdftest.Doc) {
		f := defaultTT().add(d)
		x := form(d, fmt.Sprintf("/Resources <</Font <</F1 %d 0 R>>>>", f), "BT /F1 12 Tf (A) Tj ET")
		d.Resources = fmt.Sprintf("/XObject <</X1 %d 0 R>>", x)
		d.Content = "/X1 Do"
	}),
	simple("6.2.3-1", func(d *pdftest.Doc) { d.ProfileClass = "scnr" }, func(d *pdftest.Doc) { d.ProfileClass = "prtr" }),
	simple("6.2.3-2", func(d *pdftest.Doc) {
		p := d.AddStream("<</N 3>>", pdftest.ICCProfile("mntr", "RGB ", 2))
		oi := d.Add(fmt.Sprintf("<</Type /OutputIntent /S /GTS_PDFX /OutputConditionIdentifier (x) /DestOutputProfile %d 0 R>>", p))
		d.CatalogExtra = fmt.Sprintf("/OutputIntents [%d 0 R %d 0 R]", d.OutputIntent, oi)
		d.NoOutputIntent = true
	}, func(d *pdftest.Doc) {
		oi := d.Add(fmt.Sprintf("<</Type /OutputIntent /S /GTS_PDFX /OutputConditionIdentifier (x) /DestOutputProfile %d 0 R>>", d.Profile))
		d.CatalogExtra = fmt.Sprintf("/OutputIntents [%d 0 R %d 0 R]", d.OutputIntent, oi)
		d.NoOutputIntent = true
	}),
	simple("6.2.3-3", func(d *pdftest.Doc) {
		oi := d.Add(fmt.Sprintf("<</Type /OutputIntent /S /GTS_PDFX /OutputConditionIdentifier (x) /DestOutputProfile %d 0 R /DestOutputProfileRef <<>>>>", d.Profile))
		d.CatalogExtra = fmt.Sprintf("/OutputIntents [%d 0 R %d 0 R]", d.OutputIntent, oi)
		d.NoOutputIntent = true
	}, func(d *pdftest.Doc) {
		oi := d.Add(fmt.Sprintf("<</Type /OutputIntent /S /GTS_PDFX /OutputConditionIdentifier (x) /DestOutputProfile %d 0 R>>", d.Profile))
		d.CatalogExtra = fmt.Sprintf("/OutputIntents [%d 0 R %d 0 R]", d.OutputIntent, oi)
		d.NoOutputIntent = true
	}),
	simple("6.2.4.2-1", stream("<</N 3>>", pdftest.ICCProfile("abst", "RGB ", 2), func(d *pdftest.Doc, n int) {
		d.Resources = fmt.Sprintf("/ColorSpace <</CS1 [/ICCBased %d 0 R]>>", n)
		d.Content = "/CS1 cs 1 0 0 sc 0 0 10 10 re f"
	}), stream("<</N 3>>", pdftest.ICCProfile("scnr", "RGB ", 4), func(d *pdftest.Doc, n int) {
		d.Resources = fmt.Sprintf("/ColorSpace <</CS1 [/ICCBased %d 0 R]>>", n)
		d.Content = "/CS1 cs 1 0 0 sc 0 0 10 10 re f"
	})),
	simple("6.2.4.2-2", func(d *pdftest.Doc) {
		p := d.AddStream("<</N 4>>", pdftest.ICCProfile("prtr", "CMYK", 2))
		gs := d.Add("<</OP true /op true /OPM 1>>")
		d.Resources = fmt.Sprintf("/ColorSpace <</CS1 [/ICCBased %d 0 R]>> /ExtGState <</G1 %d 0 R>>", p, gs)
		d.Content = "/G1 gs /CS1 cs 0 0 0 1 sc 0 0 10 10 re f"
	}, func(d *pdftest.Doc) {
		p := d.AddStream("<</N 4>>", pdftest.ICCProfile("prtr", "CMYK", 2))
		gs := d.Add("<</OP true /op true /OPM 0>>")
		d.Resources = fmt.Sprintf("/ColorSpace <</CS1 [/ICCBased %d 0 R]>> /ExtGState <</G1 %d 0 R>>", p, gs)
		d.Content = "/G1 gs /CS1 cs 0 0 0 1 sc 0 0 10 10 re f"
	}),
	simple("6.2.4.3-2", func(d *pdftest.Doc) {
		d.ProfileSpace = "CMYK"
		d.Content = "1 0 0 rg 0 0 10 10 re f"
	}, content("1 0 0 rg 0 0 10 10 re f")),
	simple("6.2.4.3-3", content("0 0 0 1 k 0 0 10 10 re f"), func(d *pdftest.Doc) {
		p := d.AddStream("<</N 4>>", pdftest.ICCProfile("prtr", "CMYK", 2))
		d.Resources = fmt.Sprintf("/ColorSpace <</DefaultCMYK [/ICCBased %d 0 R]>>", p)
		d.Content = "0 0 0 1 k 0 0 10 10 re f"
	}),
	simple("6.2.4.3-4", func(d *pdftest.Doc) {
		d.NoOutputIntent = true
		d.Content = "0.5 g 0 0 10 10 re f"
	}, content("0.5 g 0 0 10 10 re f")),
	simple("6.2.4.4-1", func(d *pdftest.Doc) {
		d.Resources = "/ColorSpace <</CS1 [/DeviceN [/Spot] /DeviceRGB <</FunctionType 2 /Domain [0 1] /C0 [1 1 1] /C1 [0 0 0] /N 1>>]>>"
		d.Content = "/CS1 cs 1 sc 0 0 10 10 re f"
	}, func(d *pdftest.Doc) {
		d.Resources = "/ColorSpace <</CS1 [/DeviceN [/Spot] /DeviceRGB <</FunctionType 2 /Domain [0 1] /C0 [1 1 1] /C1 [0 0 0] /N 1>> <</Colorants <</Spot [/Separation /Spot /DeviceRGB <</FunctionType 2 /Domain [0 1] /C0 [1 1 1] /C1 [0 0 0] /N 1>>]>>>>]>>"
		d.Content = "/CS1 cs 1 sc 0 0 10 10 re f"
	}),
	simple("6.2.4.4-2", func(d *pdftest.Doc) {
		d.Resources = "/ColorSpace <</S1 [/Separation /Spot /DeviceRGB <</FunctionType 2 /Domain [0 1] /C0 [1 1 1] /C1 [1 0 0] /N 1>>] /S2 [/Separation /Spot /DeviceRGB <</FunctionType 2 /Domain [0 1] /C0 [1 1 1] /C1 [0 1 0] /N 1>>]>>"
		d.Content = "/S1 cs 1 sc 0 0 10 10 re f /S2 cs 1 sc 0 0 10 10 re f"
	}, func(d *pdftest.Doc) {
		d.Resources = "/ColorSpace <</S1 [/Separation /Spot /DeviceRGB <</FunctionType 2 /Domain [0 1] /C0 [1 1 1] /C1 [1 0 0] /N 1>>] /S2 [/Separation /Spot /DeviceRGB <</FunctionType 2 /Domain [0 1] /C0 [1 1 1] /C1 [1 0 0] /N 1>>]>>"
		d.Content = "/S1 cs 1 sc 0 0 10 10 re f /S2 cs 1 sc 0 0 10 10 re f"
	}),
	simple("6.2.5-1", withGS("/TR /Identity", "0 0 10 10 re f"), withGS("/LW 1", "0 0 10 10 re f")),
	simple("6.2.5-2", withGS("/TR2 /Identity", "0 0 10 10 re f"), withGS("/TR2 /Default", "0 0 10 10 re f")),
	simple("6.2.5-3", withGS("/HTP [1 2]", "0 0 10 10 re f"), withGS("/LW 1", "0 0 10 10 re f")),
	simple("6.2.5-4", withGS("/HT <</Type /Halftone /HalftoneType 6 /Width 1 /Height 1>>", "0 0 10 10 re f"),
		withGS("/HT <</Type /Halftone /HalftoneType 1 /Frequency 60 /Angle 45 /SpotFunction /Round>>", "0 0 10 10 re f")),
	simple("6.2.5-5", withGS("/HT <</Type /Halftone /HalftoneType 1 /HalftoneName (x) /Frequency 60 /Angle 45 /SpotFunction /Round>>", "0 0 10 10 re f"),
		withGS("/HT <</Type /Halftone /HalftoneType 1 /Frequency 60 /Angle 45 /SpotFunction /Round>>", "0 0 10 10 re f")),
	simple("6.2.5-6", withGS("/HT <</Type /Halftone /HalftoneType 1 /Frequency 60 /Angle 45 /SpotFunction /Round /TransferFunction /Identity>>", "0 0 10 10 re f"),
		withGS("/HT <</Type /Halftone /HalftoneType 5 /Default <</HalftoneType 1 /Frequency 60 /Angle 45 /SpotFunction /Round /TransferFunction /Identity>> /Spot <</HalftoneType 1 /Frequency 60 /Angle 45 /SpotFunction /Round /TransferFunction /Identity>>>>", "0 0 10 10 re f")),
	simple("6.2.6-1", content("/Custom ri"), content("/Perceptual ri")),
	simple("6.2.8-1", withImage("/ColorSpace /DeviceRGB /BitsPerComponent 8 /Alternates []"), withImage("/ColorSpace /DeviceRGB /BitsPerComponent 8")),
	simple("6.2.8-2", withImage("/ColorSpace /DeviceRGB /BitsPerComponent 8 /OPI <<>>"), withImage("/ColorSpace /DeviceRGB /BitsPerComponent 8")),
	simple("6.2.8-3", withImage("/ColorSpace /DeviceRGB /BitsPerComponent 8 /Interpolate true"), withImage("/ColorSpace /DeviceRGB /BitsPerComponent 8 /Interpolate false")),
	simple("6.2.8-4", withImage("/ColorSpace /DeviceRGB /BitsPerComponent 3"), withImage("/ColorSpace /DeviceRGB /BitsPerComponent 16")),
	simple("6.2.8-5", withImage("/ImageMask true /BitsPerComponent 2"), withImage("/ImageMask true /BitsPerComponent 1")),
	simple("6.2.8.3-1", withJPX(jp2(2, 7, false, colrEnum(1, 1, 16)), ""), withJPX(jp2(3, 7, false, colrEnum(1, 1, 16)), "")),
	simple("6.2.8.3-2", withJPX(jp2(3, 7, false, colrEnum(1, 0, 16), colrEnum(1, 0, 17)), ""), withJPX(jp2(3, 7, false, colrEnum(1, 1, 16), colrEnum(1, 0, 17)), "")),
	simple("6.2.8.3-3", withJPX(jp2(3, 7, false, colrEnum(4, 1, 16)), ""), withJPX(jp2(3, 7, false, colrEnum(4, 1, 16)), "/ColorSpace /DeviceRGB")),
	simple("6.2.8.3-4", withJPX(jp2(3, 7, false, colrEnum(1, 1, 19)), ""), withJPX(jp2(3, 7, false, colrEnum(1, 1, 16)), "")),
	simple("6.2.8.3-5", withJPX(jp2(3, 0xFF, true, colrEnum(1, 1, 16)), ""), withJPX(jp2(3, 7, false, colrEnum(1, 1, 16)), "")),
	simple("6.2.9-1", func(d *pdftest.Doc) {
		d.Resources = fmt.Sprintf("/XObject <</X1 %d 0 R>>", form(d, "/OPI <<>>", ""))
		d.Content = "/X1 Do"
	}, func(d *pdftest.Doc) {
		d.Resources = fmt.Sprintf("/XObject <</X1 %d 0 R>>", form(d, "", ""))
		d.Content = "/X1 Do"
	}),
	simple("6.2.9-2", func(d *pdftest.Doc) {
		d.Resources = fmt.Sprintf("/XObject <</X1 %d 0 R>>", form(d, "/Ref <</F (other.pdf) /Page 0>>", ""))
		d.Content = "/X1 Do"
	}, func(d *pdftest.Doc) {
		d.Resources = fmt.Sprintf("/XObject <</X1 %d 0 R>>", form(d, "", ""))
		d.Content = "/X1 Do"
	}),
	simple("6.2.9-3", stream("<</Type /XObject /Subtype /PS>>", []byte("showpage"), func(d *pdftest.Doc, n int) {
		d.Resources = fmt.Sprintf("/XObject <</X1 %d 0 R>>", n)
		d.Content = "/X1 Do"
	}), func(d *pdftest.Doc) {
		d.Resources = fmt.Sprintf("/XObject <</X1 %d 0 R>>", form(d, "", ""))
		d.Content = "/X1 Do"
	}),
	simple("6.2.10-1", withGS("/BM /Fancy", "0 0 10 10 re f"), withGS("/BM [/Multiply /Normal]", "0 0 10 10 re f")),
	simple("6.2.10-2", func(d *pdftest.Doc) {
		d.NoOutputIntent = true
		withGS("/ca 0.5", "0 0 10 10 re f")(d)
	}, func(d *pdftest.Doc) {
		d.NoOutputIntent = true
		p := d.AddStream("<</N 3>>", pdftest.ICCProfile("mntr", "RGB ", 2))
		d.PageExtra = fmt.Sprintf("/Group <</S /Transparency /CS [/ICCBased %d 0 R]>>", p)
		withGS("/ca 0.5", "0 0 10 10 re f")(d)
	}),

	// 6.2.11 fonts
	simple("6.2.11.2-1", withTT(func() ttFont { f := defaultTT(); f.extra = "/Type /Fnt"; return f }(), "(A)"), withTT(defaultTT(), "(A)")),
	simple("6.2.11.2-2", withTT(func() ttFont { f := defaultTT(); f.subtype = "/OpenType"; return f }(), "(A)"), withTT(defaultTT(), "(A)")),
	simple("6.2.11.2-3", object("<</Type /Font /Subtype /Type1 /FirstChar 65 /LastChar 65 /Widths [500]>>", func(d *pdftest.Doc, n int) {
		d.Resources = fmt.Sprintf("/Font <</F1 %d 0 R>>", n)
		d.Content = "BT /F1 12 Tf 3 Tr (A) Tj ET"
	}), object("<</Type /Font /Subtype /Type1 /BaseFont /Helvetica>>", func(d *pdftest.Doc, n int) {
		d.Resources = fmt.Sprintf("/Font <</F1 %d 0 R>>", n)
		d.Content = "BT /F1 12 Tf 3 Tr (A) Tj ET"
	})),
	simple("6.2.11.2-4", withTT(func() ttFont { f := defaultTT(); f.extra = "/FirstChar null"; return f }(), "(A)"), withTT(defaultTT(), "(A)")),
	simple("6.2.11.2-5", withTT(func() ttFont { f := defaultTT(); f.extra = "/LastChar null"; return f }(), "(A)"), withTT(defaultTT(), "(A)")),
	simple("6.2.11.2-6", withTT(func() ttFont { f := defaultTT(); f.widths = "600"; return f }(), "(A)"), withTT(defaultTT(), "(A)")),
	simple("6.2.11.2-7", func(d *pdftest.Doc) {
		ff := d.AddStream("<</Subtype /Type1X>>", pdftest.CFF([]string{"A"}, []int{600}))
		desc := d.Add(fmt.Sprintf("<</Type /FontDescriptor /FontName /T /Flags 32 /FontFile3 %d 0 R>>", ff))
		f := d.Add(fmt.Sprintf("<</Type /Font /Subtype /Type1 /BaseFont /T /FirstChar 65 /LastChar 65 /Widths [600] /Encoding <</Differences [65 /A]>> /FontDescriptor %d 0 R>>", desc))
		d.Resources = fmt.Sprintf("/Font <</F1 %d 0 R>>", f)
		d.Content = "BT /F1 12 Tf (A) Tj ET"
	}, func(d *pdftest.Doc) {
		ff := d.AddStream("<</Subtype /Type1C>>", pdftest.CFF([]string{"A"}, []int{600}))
		desc := d.Add(fmt.Sprintf("<</Type /FontDescriptor /FontName /T /Flags 32 /FontFile3 %d 0 R>>", ff))
		f := d.Add(fmt.Sprintf("<</Type /Font /Subtype /Type1 /BaseFont /T /FirstChar 65 /LastChar 65 /Widths [600] /Encoding <</Differences [65 /A]>> /FontDescriptor %d 0 R>>", desc))
		d.Resources = fmt.Sprintf("/Font <</F1 %d 0 R>>", f)
		d.Content = "BT /F1 12 Tf (A) Tj ET"
	}),
	simple("6.2.11.3.1-1", withCID(cidFont{encoding: "/UniJIS-UCS2-H", cidSystem: "<</Registry (Adobe) /Ordering (GB1) /Supplement 0>>"}, "<0041>"),
		withCID(cidFont{encoding: "/UniJIS-UCS2-H", cidSystem: "<</Registry (Adobe) /Ordering (Japan1) /Supplement 2>>"}, "<0041>")),
	simple("6.2.11.3.2-1", withCID(cidFont{noCIDToGID: true}, "<0001>"), withCID(cidFont{}, "<0001>")),
	simple("6.2.11.3.3-1", withCID(cidFont{encoding: "/Unknown-H"}, "<0001>"), withCID(cidFont{encoding: "/Identity-V"}, "<0001>")),
	simple("6.2.11.3.3-2", withCMap("/WMode 1", "1 begincidrange <0000> <FFFF> 0 endcidrange"), withCMap("/WMode 1", "/WMode 1 def 1 begincidrange <0000> <FFFF> 0 endcidrange")),
	simple("6.2.11.3.3-3", withCMap("", "/Other-H usecmap 1 begincidrange <0000> <FFFF> 0 endcidrange"), withCMap("", "/Identity-H usecmap 1 begincidrange <0000> <FFFF> 0 endcidrange")),
	simple("6.2.11.4.1-1", withTT(func() ttFont { f := defaultTT(); f.notEmbedded = true; return f }(), "(A)"), withTT(func() ttFont { f := defaultTT(); f.notEmbedded = true; return f }(), "3 Tr (A)")),
	simple("6.2.11.4.1-2", withTT(defaultTT(), "(C)"), withTT(defaultTT(), "(AB)")),
	simple("6.2.11.4.2-1", func(d *pdftest.Doc) { type1C(d, "(/A)") }, func(d *pdftest.Doc) { type1C(d, "(/A/B)") }),
	simple("6.2.11.4.2-2", func(d *pdftest.Doc) {
		set := d.AddStream("<<>>", []byte{0x40})
		withCID(cidFont{descExtra: fmt.Sprintf("/CIDSet %d 0 R", set)}, "<0001>")(d)
	}, func(d *pdftest.Doc) {
		set := d.AddStream("<<>>", []byte{0x60})
		withCID(cidFont{descExtra: fmt.Sprintf("/CIDSet %d 0 R", set)}, "<0001>")(d)
	}),
	simple("6.2.11.5-1", withTT(func() ttFont { f := defaultTT(); f.widths = "650 700"; return f }(), "(A)"), withTT(defaultTT(), "(AB)")),
	simple("6.2.11.6-1", withTT(func() ttFont {
		f := defaultTT()
		f.cmaps = []pdftest.CmapSubtable{{Platform: 3, Encoding: 0, Map: map[uint32]uint16{0xF041: 1}}}
		return f
	}(), "3 Tr (A)"), withTT(defaultTT(), "(A)")),
	simple("6.2.11.6-2", withTT(func() ttFont { f := defaultTT(); f.encoding = "/StandardEncoding"; return f }(), "(A)"),
		withTT(func() ttFont {
			f := defaultTT()
			f.encoding = "<</BaseEncoding /MacRomanEncoding /Differences [65 /Adieresis]>>"
			return f
		}(), "3 Tr (A)")),
	simple("6.2.11.6-3", withTT(func() ttFont {
		f := defaultTT()
		f.symbolic = true
		f.cmaps = []pdftest.CmapSubtable{{Platform: 3, Encoding: 0, Map: map[uint32]uint16{0xF041: 1}}}
		return f
	}(), "(A)"), withTT(func() ttFont {
		f := defaultTT()
		f.symbolic, f.encoding = true, ""
		f.cmaps = []pdftest.CmapSubtable{{Platform: 3, Encoding: 0, Map: map[uint32]uint16{0xF041: 1}}}
		return f
	}(), "(A)")),
	simple("6.2.11.6-4", withTT(func() ttFont {
		f := defaultTT()
		f.symbolic, f.encoding = true, ""
		f.cmaps = []pdftest.CmapSubtable{{Platform: 3, Encoding: 1, Map: map[uint32]uint16{'A': 1}}, {Platform: 1, Encoding: 0, Map: map[uint32]uint16{'A': 1}}}
		return f
	}(), "(A)"), withTT(func() ttFont {
		f := defaultTT()
		f.symbolic, f.encoding = true, ""
		f.cmaps = []pdftest.CmapSubtable{{Platform: 3, Encoding: 0, Map: map[uint32]uint16{0xF041: 1}}, {Platform: 1, Encoding: 0, Map: map[uint32]uint16{'A': 1}}}
		return f
	}(), "(A)")),
	simple("6.2.11.8-1", withTT(defaultTT(), "<00>"), withTT(defaultTT(), "(A)")),

	// 6.3 annotations
	simple("6.3.1-1", withAnnot("/Subtype /3D /F 4", apN), withAnnot("/Subtype /Square /F 4", apN)),
	simple("6.3.2-1", withAnnot("/Subtype /Square", apN), withAnnot("/Subtype /Popup", nil)),
	simple("6.3.2-2", withAnnot("/Subtype /Square /F 6", apN), withAnnot("/Subtype /Square /F 4", apN)),
	simple("6.3.3-1", withAnnot("/Subtype /Square /F 4", nil), withAnnot("/Subtype /Link /F 4", nil)),
	simple("6.3.3-2", withAnnot("/Subtype /Square /F 4", func(d *pdftest.Doc) string { return apN(d) + fmt.Sprintf(" /D %d 0 R", form(d, "", "")) }), withAnnot("/Subtype /Square /F 4", apN)),
	simple("6.3.3-3", withAnnot("/Subtype /Widget /FT /Btn /F 4", apN), withAnnot("/Subtype /Widget /FT /Btn /F 4", apNDict)),
	simple("6.3.3-4", withAnnot("/Subtype /Square /F 4", apNDict), withAnnot("/Subtype /Widget /FT /Tx /F 4", apN)),

	// 6.4 interactive forms
	simple("6.4.1-1", withAnnot("/Subtype /Widget /FT /Tx /F 4 /A <</S /URI /URI (http://example.com)>>", apN), withAnnot("/Subtype /Widget /FT /Tx /F 4", apN)),
	simple("6.4.1-2", object("<</FT /Tx /T (name) /AA <<>>>>", func(d *pdftest.Doc, n int) {
		d.CatalogExtra = fmt.Sprintf("/AcroForm <</Fields [%d 0 R]>>", n)
	}), object("<</FT /Tx /T (name)>>", func(d *pdftest.Doc, n int) {
		d.CatalogExtra = fmt.Sprintf("/AcroForm <</Fields [%d 0 R]>>", n)
	})),
	simple("6.4.1-3", catalog("/AcroForm <</Fields [] /NeedAppearances true>>"), catalog("/AcroForm <</Fields [] /NeedAppearances false>>")),
	simple("6.4.2-1", catalog("/AcroForm <</Fields [] /XFA []>>"), catalog("/AcroForm <</Fields []>>")),
	simple("6.4.2-2", catalog("/NeedsRendering true"), catalog("/NeedsRendering false")),
	{rule: "6.4.3-1", fail: signed(1, 1, 5), pass: signed(1, 1, 0)},
	{rule: "6.4.3-2", fail: signed(0, 1, 0), pass: signed(1, 1, 0)},
	{rule: "6.4.3-3", fail: signed(1, 2, 0), pass: signed(1, 1, 0)},

	// 6.5 actions
	simple("6.5.1-1", catalog("/OpenAction <</S /JavaScript /JS (app.alert(1))>>"), catalog("/OpenAction <</S /URI /URI (https://example.com) /Next <</S /GoTo /D [3 0 R /Fit]>>>>")),
	simple("6.5.1-2", catalog("/OpenAction <</S /Named /N /Print>>"), catalog("/OpenAction <</S /Named /N /NextPage>>")),
	simple("6.5.2-1", catalog("/AA <<>>"), none),
	simple("6.5.2-2", page("/AA <<>>"), none),

	// 6.6 metadata
	simple("6.6.2.1-1", func(d *pdftest.Doc) { d.NoMetadata = true }, none),
	simple("6.6.2.1-2", func(d *pdftest.Doc) {
		d.XMP = strings.Replace(pdftest.XMPPacket("3", "B", ""), "<?xpacket begin", `<?xpacket bytes="100" begin`, 1)
	}, none),
	simple("6.6.2.1-3", func(d *pdftest.Doc) {
		d.XMP = strings.Replace(pdftest.XMPPacket("3", "B", ""), "<?xpacket begin", `<?xpacket encoding="UTF-8" begin`, 1)
	}, none),
	simple("6.6.2.1-4", func(d *pdftest.Doc) { d.XMP = strings.Replace(pdftest.XMPPacket("3", "B", ""), "</rdf:RDF>", "", 1) }, none),
	simple("6.6.2.1-5", func(d *pdftest.Doc) {
		s := pdftest.XMPPacket("3", "B", "")
		var u bytes.Buffer
		u.Write([]byte{0xFE, 0xFF})
		for _, r := range s {
			if r == '\uFEFF' {
				continue
			}
			u.Write([]byte{byte(r >> 8), byte(r)})
		}
		d.XMP = u.String()
	}, none),
	simple("6.6.2.3.1-1", xmp(`<rdf:Description rdf:about="" xmlns:ex="http://example.com/ns/"><ex:Foo>x</ex:Foo></rdf:Description>`), xmp(extensionSchema)),
	simple("6.6.2.3.1-2", xmp(`<rdf:Description rdf:about="" xmlns:xmp="http://ns.adobe.com/xap/1.0/"><xmp:CreateDate>yesterday</xmp:CreateDate></rdf:Description>`),
		xmp(`<rdf:Description rdf:about="" xmlns:xmp="http://ns.adobe.com/xap/1.0/" xmlns:dc="http://purl.org/dc/elements/1.1/"><xmp:CreateDate>2026-12-01T10:00:00+01:00</xmp:CreateDate><dc:title><rdf:Alt><rdf:li xml:lang="x-default">T</rdf:li></rdf:Alt></dc:title><dc:creator><rdf:Seq><rdf:li>A</rdf:li></rdf:Seq></dc:creator></rdf:Description>`)),
	extCase("6.6.2.3.2-1", "<pdfaSchema:prefix>ex</pdfaSchema:prefix>", "<pdfaSchema:prefix>ex</pdfaSchema:prefix><pdfaSchema:foo>x</pdfaSchema:foo>"),
	extCase("6.6.2.3.3-1", "<pdfaExtension:schemas><rdf:Bag>", "<pdfaExtension:schemas><rdf:Seq>", "</rdf:Bag></pdfaExtension:schemas>", "</rdf:Seq></pdfaExtension:schemas>"),
	extCase("6.6.2.3.3-2", "<pdfaSchema:schema>Example schema</pdfaSchema:schema>", ""),
	extCase("6.6.2.3.3-3", "pdfaSchema:namespaceURI>", "xs:namespaceURI>"),
	extCase("6.6.2.3.3-4", "<pdfaSchema:prefix>ex</pdfaSchema:prefix>", ""),
	extCase("6.6.2.3.3-5", "<pdfaSchema:property><rdf:Seq>", "<pdfaSchema:property><rdf:Bag>", "</rdf:Seq></pdfaSchema:property>", "</rdf:Bag></pdfaSchema:property>"),
	extCase("6.6.2.3.3-6", "pdfaSchema:valueType>", "xs:valueType>"),
	extCase("6.6.2.3.3-7", "<pdfaProperty:name>Foo</pdfaProperty:name>", ""),
	extCase("6.6.2.3.3-8", "<pdfaProperty:valueType>MyType</pdfaProperty:valueType>", "<pdfaProperty:valueType>Unknown</pdfaProperty:valueType>"),
	extCase("6.6.2.3.3-9", "<pdfaProperty:category>external</pdfaProperty:category>", "<pdfaProperty:category>other</pdfaProperty:category>"),
	extCase("6.6.2.3.3-10", "<pdfaProperty:description>A text</pdfaProperty:description>", "<xp:description>A text</xp:description>"),
	extCase("6.6.2.3.3-11", "pdfaType:type>", "xt:type>"),
	extCase("6.6.2.3.3-12", "<pdfaType:namespaceURI>http://example.com/type/</pdfaType:namespaceURI>", ""),
	extCase("6.6.2.3.3-13", "<pdfaType:prefix>et</pdfaType:prefix>", ""),
	extCase("6.6.2.3.3-14", "<pdfaType:description>A type</pdfaType:description>", ""),
	extCase("6.6.2.3.3-15", "<pdfaType:field><rdf:Seq>", "<pdfaType:field><rdf:Bag>", "</rdf:Seq></pdfaType:field>", "</rdf:Bag></pdfaType:field>"),
	extCase("6.6.2.3.3-16", "pdfaField:name>", "xf:name>"),
	extCase("6.6.2.3.3-17", "<pdfaField:valueType>Integer</pdfaField:valueType>", "<pdfaField:valueType>Number</pdfaField:valueType>"),
	extCase("6.6.2.3.3-18", "<pdfaField:description>A field</pdfaField:description>", ""),
	simple("6.6.4-1", func(d *pdftest.Doc) {
		d.XMP = `<?xpacket begin="" id="W5M0MpCehiHzreSzNTczkc9d"?><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"/></x:xmpmeta><?xpacket end="w"?>`
	}, none),
	simple("6.6.4-2", func(d *pdftest.Doc) { d.Part = "1" }, none),
	simple("6.6.4-3", func(d *pdftest.Doc) { d.Conformance = "X" }, func(d *pdftest.Doc) { d.Conformance = "U" }),
	simple("6.6.4-4", func(d *pdftest.Doc) {
		d.XMP = strings.ReplaceAll(pdftest.XMPPacket("3", "B", ""), "pdfaid:part", "id:part")
		d.XMP = strings.Replace(d.XMP, `xmlns:pdfaid=`, `xmlns:id="http://www.aiim.org/pdfa/ns/id/" xmlns:pdfaid=`, 1)
	}, none),
	simple("6.6.4-5", func(d *pdftest.Doc) {
		d.XMP = strings.ReplaceAll(pdftest.XMPPacket("3", "B", ""), "pdfaid:conformance", "id:conformance")
		d.XMP = strings.Replace(d.XMP, `xmlns:pdfaid=`, `xmlns:id="http://www.aiim.org/pdfa/ns/id/" xmlns:pdfaid=`, 1)
	}, none),
	simple("6.6.4-6", xmp(`<rdf:Description rdf:about="" xmlns:id="http://www.aiim.org/pdfa/ns/id/"><id:amd>2012</id:amd></rdf:Description>`),
		xmp(`<rdf:Description rdf:about="" xmlns:pdfaid="http://www.aiim.org/pdfa/ns/id/"><pdfaid:amd>2012</pdfaid:amd></rdf:Description>`)),
	simple("6.6.4-7", xmp(`<rdf:Description rdf:about="" xmlns:id="http://www.aiim.org/pdfa/ns/id/"><id:corr>1</id:corr></rdf:Description>`),
		xmp(`<rdf:Description rdf:about="" xmlns:pdfaid="http://www.aiim.org/pdfa/ns/id/"><pdfaid:corr>1</pdfaid:corr></rdf:Description>`)),

	// 6.8 embedded files
	simple("6.8-1", embeddedFile(goodSpec, "", true), embeddedFile(goodSpec, "/Subtype /text#2Fxml", true)),
	simple("6.8-2", embeddedFile("/F (a.xml) /AFRelationship /Data", "/Subtype /text#2Fxml", true), embeddedFile(goodSpec, "/Subtype /text#2Fxml", true)),
	simple("6.8-3", embeddedFile("/F (a.xml) /UF (a.xml)", "/Subtype /text#2Fxml", true), embeddedFile(goodSpec, "/Subtype /text#2Fxml", true)),
	simple("6.8-4", embeddedFile(goodSpec, "/Subtype /text#2Fxml", false), embeddedFile(goodSpec, "/Subtype /text#2Fxml", true)),

	// 6.9 optional content
	simple("6.9-1", catalog("/OCProperties <</OCGs [] /D <<>>>>"), catalog("/OCProperties <</OCGs [] /D <</Name (Default)>>>>")),
	simple("6.9-2", catalog("/OCProperties <</OCGs [] /D <</Name (a)>> /Configs [<</Name (a)>>]>>"), catalog("/OCProperties <</OCGs [] /D <</Name (a)>> /Configs [<</Name (b)>>]>>")),
	ocgCase("6.9-3", "[%[1]d 0 R]", "[%[1]d 0 R [(label) %[2]d 0 R]]", ""),
	ocgCase("6.9-4", "[%[1]d 0 R %[2]d 0 R]", "[%[1]d 0 R %[2]d 0 R]", "/AS [<</Event /View /Category [/View] /OCGs [%[1]d 0 R]>>]"),

	// 6.10, 6.11
	simple("6.10-1", catalog("/Names <</AlternatePresentations <<>>>>"), catalog("/Names <<>>")),
	simple("6.10-2", page("/PresSteps <<>>"), none),
	simple("6.11-1", catalog("/Requirements [<</Type /Requirement /S /EnableJavaScripts>>]"), none),
}

// ocgCase builds optional content with two groups; the failing document
// uses failOrder and as, the passing one passOrder.
func ocgCase(rule, failOrder, passOrder, as string) ruleCase {
	build := func(order, as string) func(*pdftest.Doc) {
		return func(d *pdftest.Doc) {
			a := d.Add("<</Type /OCG /Name (A)>>")
			b := d.Add("<</Type /OCG /Name (B)>>")
			o := fmt.Sprintf(order, a, b)
			asEntry := ""
			if as != "" {
				asEntry = fmt.Sprintf(as, a, b)
			}
			d.CatalogExtra = fmt.Sprintf("/OCProperties <</OCGs [%d 0 R %d 0 R] /D <</Name (Default) /Order %s %s>>>>", a, b, o, asEntry)
		}
	}
	return simple(rule, build(failOrder, as), build(passOrder, ""))
}

// type1C adds a subset Type 1 font with a CFF program of the glyphs A and
// B and the given CharSet.
func type1C(d *pdftest.Doc, charSet string) {
	ff := d.AddStream("<</Subtype /Type1C>>", pdftest.CFF([]string{"A", "B"}, []int{600, 700}))
	desc := d.Add(fmt.Sprintf("<</Type /FontDescriptor /FontName /ABCDEF+T /Flags 32 /CharSet %s /FontFile3 %d 0 R>>", charSet, ff))
	f := d.Add(fmt.Sprintf("<</Type /Font /Subtype /Type1 /BaseFont /ABCDEF+T /FirstChar 65 /LastChar 66 /Widths [600 700] /Encoding <</Differences [65 /A /B]>> /FontDescriptor %d 0 R>>", desc))
	d.Resources = fmt.Sprintf("/Font <</F1 %d 0 R>>", f)
	d.Content = "BT /F1 12 Tf (AB) Tj ET"
}
