package pdfa

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/worldiety/einvoice-validator/internal/pdf/pdftest"
)

// packet wraps rdf:Description content in an XMP packet.
func packet(desc string) string {
	return `<?xpacket begin="` + "\uFEFF" + `" id="W5M0MpCehiHzreSzNTczkc9d"?>
<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"
 xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:xmp="http://ns.adobe.com/xap/1.0/" xmlns:ex="http://example.com/ns/">
<rdf:Description rdf:about="">` + desc + `</rdf:Description></rdf:RDF></x:xmpmeta><?xpacket end="w"?>`
}

// xmpSerializationCases are packets that veraPDF's XMP toolkit
// (XMPMetaParser, ParseRDF) parses or rejects (6.6.2.1-4).
var xmpSerializationCases = []struct {
	name  string
	data  string
	valid bool
}{
	{"base", packet(`<dc:format>application/pdf</dc:format>`), true},
	// names: Xerces checks XML 1.0 documents with the character classes
	// of XML 1.0 (4th edition), XML 1.1 documents with the wider ones
	{"Latin name", packet(`<ex:Größe>1</ex:Größe>`), true},
	{"name outside the XML 1.0 classes", packet(`<ex:Ꮳ>1</ex:Ꮳ>`), false},
	{"name in XML 1.1", `<?xml version="1.1"?>` + packet(`<ex:Ꮳ>1</ex:Ꮳ>`), true},
	{"supplementary name", packet(`<ex:𝒜>1</ex:𝒜>`), false},
	{"supplementary prefix in XML 1.1", `<?xml version="1.1"?>` + packet(`<𝒜:a xmlns:𝒜="http://example.com/a/">1</𝒜:a>`), false},
	{"unsupported XML version", `<?xml version="2.0"?>` + packet(""), false},
	// XML layer: Xerces with disallow-doctype-decl
	{"doctype", `<!DOCTYPE x:xmpmeta>` + packet(""), false},
	{"undeclared entity", packet(`<dc:format>a&nbsp;b</dc:format>`), false},
	{"unbound prefix", packet(`<zz:format>a</zz:format>`), false},
	{"mismatched end tag", packet(`<dc:format>a</dc:formatx>`), false},
	{"comment in a literal", packet(`<dc:format>appli<!-- c -->cation/pdf</dc:format>`), true},
	// fallback of XMPMetaParser: Latin-1 repair and control characters
	{"Latin-1 byte", packet("<dc:format>caf\xE9</dc:format>"), true},
	{"control character", packet("<dc:format>a\x01b</dc:format>"), true},
	{"reference to a control character", packet(`<dc:format>a&#1;b</dc:format>`), true},
	{"reference to a control character as hex", packet(`<dc:format>a&#x1F;b</dc:format>`), true},
	{"reference to NUL", packet(`<dc:format>a&#0;b</dc:format>`), true},
	{"unknown declared encoding", `<?xml version="1.0" encoding="x-unknown"?>` + packet(""), true},
	// the fallback reads characters: a UTF-8 byte order mark is content
	{"BOM and control character", "\uFEFF" + packet("<dc:format>a\x01b</dc:format>"), false},
	{"BOM", "\uFEFF" + packet(""), true},
	// CDATA sections are nodes of their own, not text
	{"CDATA value", packet(`<dc:format><![CDATA[application/pdf]]></dc:format>`), false},
	{"processing instruction in a property", packet(`<dc:format><?pi x?></dc:format>`), false},
	{"processing instruction in rdf:RDF", strings.Replace(packet(""), "<rdf:Description", "<?pi x?><rdf:Description", 1), false},
	{"text in rdf:RDF", strings.Replace(packet(""), "<rdf:Description", "text<rdf:Description", 1), false},
	{"Unicode white space in rdf:RDF", strings.Replace(packet(""), "<rdf:Description", "\u3000<rdf:Description", 1), true},
	// RDF layer
	{"no rdf:RDF", `<x:xmpmeta xmlns:x="adobe:ns:meta/"/>`, true},
	{"top level typed node", strings.Replace(packet(""), "<rdf:Description rdf:about=\"\">", "<ex:T rdf:about=\"\">", 1) + "", false},
	{"duplicate property", packet(`<dc:format>a</dc:format><dc:format>b</dc:format>`), false},
	{"duplicate property in the deprecated DC namespace", packet(`<dc:format>a</dc:format><o:format xmlns:o="http://purl.org/dc/1.1/">b</o:format>`), false},
	{"rdf:li in a struct", packet(`<ex:s rdf:parseType="Resource"><rdf:li>a</rdf:li></ex:s>`), false},
	{"other element in an array", packet(`<dc:subject><rdf:Bag><ex:x>a</ex:x></rdf:Bag></dc:subject>`), true},
	{"two rdf:value", packet(`<ex:s rdf:parseType="Resource"><rdf:value>a</rdf:value><rdf:value>b</rdf:value></ex:s>`), false},
	{"qualified value", packet(`<ex:s rdf:parseType="Resource"><rdf:value>a</rdf:value><ex:q>b</ex:q></ex:s>`), true},
	{"redundant xml:lang", packet(`<ex:s xml:lang="en" rdf:parseType="Resource"><rdf:value xml:lang="de">a</rdf:value></ex:s>`), false},
	{"parseType Literal", packet(`<ex:s rdf:parseType="Literal">a</ex:s>`), false},
	{"parseType Collection", packet(`<ex:s rdf:parseType="Collection"/>`), false},
	{"resource with content", packet(`<ex:s rdf:resource="http://x"> </ex:s>`), false},
	{"resource", packet(`<ex:s rdf:resource="http://x"/>`), true},
	{"value and resource", packet(`<ex:s rdf:value="a" rdf:resource="http://x"/>`), false},
	// the form of a property element is chosen by its first attribute
	// other than xml:lang in the sorted attribute order of Xerces
	{"rdf:ID before content", packet(`<dc:subject rdf:ID="s"><rdf:Bag><rdf:li>a</rdf:li></rdf:Bag></dc:subject>`), false},
	{"more than three attributes", packet(`<ex:s ex:a="1" ex:b="2" ex:c="3" ex:d="4">x</ex:s>`), false},
	{"struct of attributes", packet(`<ex:s ex:a="1" ex:b="2" ex:c="3" ex:d="4"/>`), true},
	{"top level rdf:value", packet(`<rdf:value>a</rdf:value>`), false},
	{"element without namespace", packet(`<ex:s><T xmlns="">a</T></ex:s>`), false},
	{"typed node", packet(`<ex:s><ex:T><ex:f>1</ex:f></ex:T></ex:s>`), true},
	{"two children of a resource property", packet(`<ex:s><rdf:Bag/><rdf:Bag/></ex:s>`), false},
	{"iX:changes is skipped", packet(`<iX:changes xmlns:iX="http://ns.adobe.com/iX/1.0/"><rdf:RDF/></iX:changes>`), true},
	{"invalid nodeElement attribute", packet(`<ex:s><rdf:Description rdf:li="x"/></ex:s>`), false},
	{"exclusive about and ID", packet(`<ex:s><rdf:Description rdf:about="a" rdf:ID="b"/></ex:s>`), false},
	{"mismatched top level rdf:about", strings.Replace(strings.Replace(packet(""), `rdf:about=""`, `rdf:about="a"`, 1),
		"</rdf:RDF>", `<rdf:Description rdf:about="b"/></rdf:RDF>`, 1), false},
	// an empty rdf:about does not fix the subject
	{"rdf:about after an empty one", strings.Replace(packet(""), "</rdf:RDF>", `<rdf:Description rdf:about="other"/></rdf:RDF>`, 1), true},
	{"deep structs", packet(strings.Repeat(`<ex:s rdf:parseType="Resource">`, 1000) + strings.Repeat(`</ex:s>`, 1000)), true},
	{"too deep", packet(strings.Repeat(`<ex:s>`, maxXMLDepth) + strings.Repeat(`</ex:s>`, maxXMLDepth)), false},
}

func TestXMPSerialization(t *testing.T) {
	for _, c := range xmpSerializationCases {
		t.Run(c.name, func(t *testing.T) {
			p := parseXMP([]byte(c.data))
			if (p.err == nil) != c.valid {
				t.Errorf("valid = %v, want %v (err %v)", p.err == nil, c.valid, p.err)
			}
		})
	}
}

// TestXMPActualEncoding pins the encoding veraPDF reports (6.6.2.1-5).
func TestXMPActualEncoding(t *testing.T) {
	utf16 := func(s string) string {
		var b strings.Builder
		b.WriteString("\xFE\xFF")
		for _, r := range s {
			b.WriteByte(byte(r >> 8))
			b.WriteByte(byte(r))
		}
		return b.String()
	}
	for _, c := range []struct {
		name, data, enc string
	}{
		{"UTF-8", packet(""), "UTF-8"},
		{"UTF-8 with Latin-1 repair", packet("<dc:format>\xE9</dc:format>"), "UTF-8"},
		{"declared Latin-1", `<?xml version="1.0" encoding="ISO-8859-1"?>` + packet("<dc:format>\xE9</dc:format>"), "UTF-8"},
		{"UTF-16", utf16(packet("")), "UTF-16BE"},
		{"no rdf:RDF", `<x:xmpmeta xmlns:x="adobe:ns:meta/"/>`, ""},
	} {
		p := parseXMP([]byte(c.data))
		if p.err != nil || p.encoding != c.enc {
			t.Errorf("%s: encoding %q, err %v; want %q", c.name, p.encoding, p.err, c.enc)
		}
	}
}

// TestXMPHeader pins that the header is the data of the xpacket
// processing instruction before rdf:RDF (6.6.2.1-2, 6.6.2.1-3).
func TestXMPHeader(t *testing.T) {
	p := parseXMP([]byte(strings.Replace(packet(""), `<?xpacket begin=`, `<?xpacket bytes="10" begin=`, 1)))
	if !xpacketBytesRE.MatchString(p.header) || xpacketEncodingRE.MatchString(p.header) {
		t.Errorf("header %q", p.header)
	}
	// the trailer is not the header
	p = parseXMP([]byte(strings.Replace(packet(""), `<?xpacket end="w"?>`, `<?xpacket end="w" encoding="UTF-8"?>`, 1)))
	if xpacketEncodingRE.MatchString(p.header) {
		t.Errorf("trailer used as header: %q", p.header)
	}
}

// TestXMPDate pins veraPDF's DateTypeValidator, which uses the XMP
// toolkit's ISO8601Converter: values out of range are clamped, not
// rejected.
func TestXMPDate(t *testing.T) {
	for _, s := range []string{"", "2020", "2020-01", "2020-13-45", "1-2-3", "-0500", "2020-01-01T10", "2020-01-01T10:20",
		"2020-01-01T10Z", "2020-01-01T10:20:30.123456789012+01:00", "2020-01-01T99:99:99-14", "2020-01-01T10:20Z", "2020-01-01T10:20+0100"} {
		if !isXMPDate(s) {
			t.Errorf("%q should be a date", s)
		}
	}
	for _, s := range []string{" 2020", "2020 ", "20x0", "2020/01/01", "2020-", "2020-01-01T", "2020-01-01T10:", "2020-01-01 10:00",
		"2020-01-01T10:20:30.Z", "2020-01-01T10:20+01:", "2020-01-01T10:20Zx", "yesterday"} {
		if isXMPDate(s) {
			t.Errorf("%q should not be a date", s)
		}
	}
}

func TestXPath1(t *testing.T) {
	for _, s := range []string{"/", "/a/b[1]", "//x", "count(//x) > 1", "a/@b", "ex:a/ex:*", "@*", "../a", "text()",
		"processing-instruction('x')", "child::a[position() = last()]", "$v + 1", "-1 - -2", "a | b", "a div b mod 2",
		"ex:f(1, 'x')", "string(.)", "(a)[1]/b", "*", "a * b", "1.5", ".5", "concat('a', \"b\")"} {
		if !isXPath1(s) {
			t.Errorf("%q should be an XPath", s)
		}
	}
	for _, s := range []string{"", "foo(", "unknown()", "a b", "a[", "child:::a", "bogus::a", "1 +", "'x", "//", "a/",
		"text(1)", "@", "$", "a ==b"} {
		if isXPath1(s) {
			t.Errorf("%q should not be an XPath", s)
		}
	}
}

// TestXMPValueTypes pins veraPDF's value type checks of properties
// (6.6.2.3.1-2).
func TestXMPValueTypes(t *testing.T) {
	ext := func(ns, name, vt string) string {
		return `<pdfaExtension:schemas xmlns:pdfaExtension="http://www.aiim.org/pdfa/ns/extension/"
 xmlns:pdfaSchema="http://www.aiim.org/pdfa/ns/schema#" xmlns:pdfaProperty="http://www.aiim.org/pdfa/ns/property#"><rdf:Bag><rdf:li rdf:parseType="Resource">
<pdfaSchema:schema>s</pdfaSchema:schema><pdfaSchema:namespaceURI>` + ns + `</pdfaSchema:namespaceURI><pdfaSchema:prefix>ex</pdfaSchema:prefix>
<pdfaSchema:property><rdf:Seq><rdf:li rdf:parseType="Resource"><pdfaProperty:name>` + name + `</pdfaProperty:name>
<pdfaProperty:valueType>` + vt + `</pdfaProperty:valueType><pdfaProperty:category>external</pdfaProperty:category>
<pdfaProperty:description>d</pdfaProperty:description></rdf:li></rdf:Seq></pdfaSchema:property></rdf:li></rdf:Bag></pdfaExtension:schemas>`
	}
	for _, c := range []struct {
		name, desc string
		valid      bool
	}{
		{"date clamped", `<xmp:CreateDate>2020-13-45</xmp:CreateDate>`, true},
		{"empty date", `<xmp:CreateDate></xmp:CreateDate>`, true},
		{"invalid date", `<xmp:CreateDate>2020/01/01</xmp:CreateDate>`, false},
		// no closed choice checks in veraPDF's GF model
		{"closed choice", `<tiff:Orientation xmlns:tiff="http://ns.adobe.com/tiff/1.0/">9</tiff:Orientation>`, true},
		{"closed choice of an integer", `<tiff:Orientation xmlns:tiff="http://ns.adobe.com/tiff/1.0/">x</tiff:Orientation>`, false},
		{"closed seq choice", `<tiff:YCbCrSubSampling xmlns:tiff="http://ns.adobe.com/tiff/1.0/"><rdf:Seq><rdf:li>7</rdf:li></rdf:Seq></tiff:YCbCrSubSampling>`, true},
		{"lang alt", `<dc:title><rdf:Alt><rdf:li xml:lang="x-default">T</rdf:li></rdf:Alt></dc:title>`, true},
		{"empty lang alt", `<dc:title><rdf:Alt/></dc:title>`, true},
		{"alt without languages", `<dc:title><rdf:Alt><rdf:li>T</rdf:li></rdf:Alt></dc:title>`, false},
		{"seq for bag", `<dc:subject><rdf:Seq><rdf:li>a</rdf:li></rdf:Seq></dc:subject>`, false},
		{"other element in a bag", `<dc:subject><rdf:Bag><ex:x>a</ex:x></rdf:Bag></dc:subject>`, true},
		{"struct field in another namespace", `<xmpTPg:MaxPageSize xmlns:xmpTPg="http://ns.adobe.com/xap/1.0/t/pg/" rdf:parseType="Resource"><ex:w>1</ex:w></xmpTPg:MaxPageSize>`, false},
		{"struct", `<xmpTPg:MaxPageSize xmlns:xmpTPg="http://ns.adobe.com/xap/1.0/t/pg/" xmlns:stDim="http://ns.adobe.com/xap/1.0/sType/Dimensions#" rdf:parseType="Resource"><stDim:w>1</stDim:w><stDim:unit>mm</stDim:unit></xmpTPg:MaxPageSize>`, true},
		{"deprecated DC namespace", `<o:format xmlns:o="http://purl.org/dc/1.1/">application/pdf</o:format>`, true},
		{"qualified simple value", `<dc:format rdf:parseType="Resource"><rdf:value>application/pdf</rdf:value><ex:q>1</ex:q></dc:format>`, true},
		{"URI value", `<xmp:BaseURL rdf:resource="http://example.com/"/>`, true},
		{"XPath", `<ex:p>/a/b[1]</ex:p>` + ext("http://example.com/ns/", "p", "XPath"), true},
		{"invalid XPath", `<ex:p>unknown()</ex:p>` + ext("http://example.com/ns/", "p", "XPath"), false},
		{"closed choice in an extension", `<ex:p>anything</ex:p>` + ext("http://example.com/ns/", "p", "Closed Choice of Text"), true},
		{"bag of integers", `<ex:p><rdf:Bag><rdf:li>1</rdf:li><rdf:li>x</rdf:li></rdf:Bag></ex:p>` + ext("http://example.com/ns/", "p", "bag Integer"), false},
		{"unknown value type", `<ex:p>1</ex:p>` + ext("http://example.com/ns/", "p", "Unknown"), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			data := doc(xmp(`<rdf:Description rdf:about="" xmlns:xmp="http://ns.adobe.com/xap/1.0/" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:ex="http://example.com/ns/">` + c.desc + `</rdf:Description>`))
			fs := validate(t, data)
			for _, r := range []string{"6.6.2.1-4", "6.6.2.3.3-8"} {
				if strings.Contains(strings.Join(errorRules(fs), " "), r) && c.name != "unknown value type" {
					t.Fatalf("unexpected %s: %v", r, fs)
				}
			}
			got := !strings.Contains(strings.Join(errorRules(fs), " "), "6.6.2.3.1")
			if got != c.valid {
				t.Errorf("valid = %v, want %v: %v", got, c.valid, fs)
			}
		})
	}
}

func TestJavaParseInt(t *testing.T) {
	for s, want := range map[string]int64{"3": 3, "+3": 3, "-3": -3, "003": 3, "٣": 3, "\U0001D7D1": 3, "2147483647": 2147483647, "-2147483648": -2147483648} {
		if v, ok := javaParseInt(s); !ok || v != want {
			t.Errorf("javaParseInt(%q) = %d, %v; want %d", s, v, ok, want)
		}
	}
	for _, s := range []string{"", "+", " 3", "3 ", "3.0", "2147483648", "-2147483649", "0x3"} {
		if _, ok := javaParseInt(s); ok {
			t.Errorf("javaParseInt(%q) accepted", s)
		}
	}
}

// TestMetadataPackets pins which metadata streams veraPDF checks and how
// a packet that cannot be parsed is reported.
func TestMetadataPackets(t *testing.T) {
	bad := strings.Replace(pdftest.XMPPacket("3", "B", ""), "</rdf:RDF>", "", 1)
	good := pdftest.XMPPacket("3", "B", "")
	pageMetadata := func(dict, xmp string) func(*pdftest.Doc) {
		return func(d *pdftest.Doc) {
			n := d.AddStream(dict, []byte(xmp))
			d.PageExtra += fmt.Sprintf(" /Metadata %d 0 R", n)
		}
	}
	for _, c := range []struct {
		name      string
		mod       func(*pdftest.Doc)
		want, not []string
	}{
		{"catalog metadata without Subtype", func(d *pdftest.Doc) { d.Set(d.Metadata, "<</Type /Metadata>>") },
			[]string{"6.6.2.1-1"}, []string{"6.6.4-1", "6.6.2.1-4"}},
		{"no catalog metadata", func(d *pdftest.Doc) { d.NoMetadata = true }, []string{"6.6.2.1-1"}, []string{"6.6.4-1"}},
		{"invalid main packet", func(d *pdftest.Doc) {
			d.XMP = strings.Replace(bad, "<?xpacket begin", `<?xpacket bytes="1" encoding="UTF-8" begin`, 1)
		}, []string{"6.6.2.1-4", "6.6.2.1-5", "6.6.4-1"}, []string{"6.6.2.1-2", "6.6.2.1-3"}},
		{"invalid page metadata", pageMetadata("<</Type /Metadata /Subtype /XML>>", bad), []string{"6.6.2.1-4"}, nil},
		{"page metadata without Subtype", pageMetadata("<</Type /Metadata>>", bad), nil, []string{"6.6.2.1-4"}},
		{"unreferenced metadata", func(d *pdftest.Doc) { d.AddStream("<</Type /Metadata /Subtype /XML>>", []byte(bad)) }, nil, []string{"6.6.2.1-4"}},
		{"valid page metadata with an invalid main packet", func(d *pdftest.Doc) {
			d.XMP = bad
			pageMetadata("<</Type /Metadata /Subtype /XML>>", good)(d)
		}, []string{"6.6.2.1-4"}, nil},
		{"pdfaid without prefix", func(d *pdftest.Doc) {
			d.XMP = strings.ReplaceAll(good, "pdfaid:", "")
			d.XMP = strings.Replace(d.XMP, `xmlns:pdfaid=`, `xmlns=`, 1)
		}, nil, []string{"6.6.4-1", "6.6.4-2", "6.6.4-4", "6.6.4-5"}},
		{"part with white space", func(d *pdftest.Doc) { d.Part = " 3" }, []string{"6.6.4-2"}, nil},
		{"part with sign", func(d *pdftest.Doc) { d.Part = "+3" }, nil, []string{"6.6.4-2"}},
		{"part as struct", func(d *pdftest.Doc) {
			d.XMP = strings.Replace(good, "<pdfaid:part>3</pdfaid:part>", `<pdfaid:part rdf:parseType="Resource"/>`, 1)
		}, []string{"6.6.4-2"}, nil},
		{"no rdf:RDF", func(d *pdftest.Doc) { d.XMP = `<x:xmpmeta xmlns:x="adobe:ns:meta/"/>` }, []string{"6.6.2.1-5", "6.6.4-1"}, []string{"6.6.2.1-4"}},
		{"property list without prefix", xmp(strings.NewReplacer("<pdfaSchema:property>", `<property xmlns="http://www.aiim.org/pdfa/ns/schema#">`,
			"</pdfaSchema:property>", "</property>").Replace(extensionSchema)),
			nil, []string{"6.6.2.1-4", "6.6.2.3.3-5", "6.6.2.3.1-1"}},
		{"property list with another prefix", xmp(strings.NewReplacer("<pdfaSchema:property>", `<xs:property>`,
			"</pdfaSchema:property>", "</xs:property>").Replace(extensionSchema)),
			[]string{"6.6.2.3.3-5"}, []string{"6.6.2.1-4"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := errorRules(validate(t, doc(c.mod)))
			for _, r := range c.want {
				if !slices.Contains(got, r) {
					t.Errorf("%s not reported: %v", r, got)
				}
			}
			for _, r := range c.not {
				if slices.Contains(got, r) {
					t.Errorf("%s reported: %v", r, got)
				}
			}
		})
	}
}
