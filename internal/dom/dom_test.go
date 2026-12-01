package dom

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestParseBasics(t *testing.T) {
	src := `<?xml version="1.0" encoding="UTF-8"?>
<!-- top -->
<rsm:Root xmlns:rsm="urn:a" xmlns="urn:d" a="1" rsm:b="2">
  <Child>text &amp; <![CDATA[<cdata>]]>more</Child>
  <rsm:Other xmlns="">x</rsm:Other>
  <?pi data?>
</rsm:Root>`
	doc, err := Parse([]byte(src), ParseOptions{BaseURI: "file:///x.xml"})
	if err != nil {
		t.Fatal(err)
	}
	if doc.Kind() != DocumentNode || len(doc.Children()) != 2 {
		t.Fatalf("document children: %d", len(doc.Children()))
	}
	root := doc.DocumentElement()
	if root.Name() != "rsm:Root" || root.NamespaceURI() != "urn:a" || root.Line() != 3 {
		t.Fatalf("root %q %q line %d", root.Name(), root.NamespaceURI(), root.Line())
	}
	if v := root.AttrValue("urn:a", "b"); v != "2" {
		t.Fatalf("rsm:b = %q", v)
	}
	if v := root.AttrValue("", "a"); v != "1" {
		t.Fatalf("a = %q", v)
	}
	var elems []*Node
	for e := range root.ChildElements() {
		elems = append(elems, e)
	}
	if len(elems) != 2 {
		t.Fatalf("child elements %d", len(elems))
	}
	if elems[0].NamespaceURI() != "urn:d" || elems[0].StringValue() != "text & <cdata>more" {
		t.Fatalf("child %q %q", elems[0].NamespaceURI(), elems[0].StringValue())
	}
	if elems[1].NamespaceURI() != "urn:a" {
		t.Fatalf("other ns %q", elems[1].NamespaceURI())
	}
	if u, _ := elems[1].LookupNamespace(""); u != "" {
		t.Fatalf("default ns undeclared: %q", u)
	}
	if Compare(root, elems[0]) >= 0 || Compare(elems[1], elems[0]) <= 0 || !root.Contains(elems[1]) || elems[0].Contains(elems[1]) {
		t.Fatal("document order")
	}
	attr, _ := root.Attr("", "a")
	if Compare(root, attr) >= 0 || Compare(attr, elems[0]) >= 0 {
		t.Fatal("attribute order")
	}
}

func TestParseErrors(t *testing.T) {
	for _, src := range []string{
		``,
		`<a>`,
		`<a></b>`,
		`<a/><b/>`,
		`<a/>text`,
		`<p:a/>`,
		`<a x="1" x="2"/>`,
		`<a xmlns:p="u" xmlns:q="u" p:x="1" q:x="2"/>`,
		`<a><!-- a -- b --></a>`,
		` <?xml version="1.0"?><a/>`,
		`<!DOCTYPE a [<!ENTITY e "x">]><a>&e;</a>`,
	} {
		if _, err := Parse([]byte(src), ParseOptions{}); err == nil {
			t.Errorf("%q: expected error", src)
		}
	}
}

func TestDepthLimit(t *testing.T) {
	src := strings.Repeat("<a>", 300) + strings.Repeat("</a>", 300)
	_, err := Parse([]byte(src), ParseOptions{})
	var le *LimitError
	if !errors.As(err, &le) {
		t.Fatalf("expected limit error, got %v", err)
	}
	if _, err := Parse([]byte(src), ParseOptions{MaxDepth: 300}); err != nil {
		t.Fatal(err)
	}
}

func TestEncodings(t *testing.T) {
	latin := append([]byte(`<?xml version="1.0" encoding="ISO-8859-1"?><a>`), 0xE4, 0xF6)
	latin = append(latin, []byte(`</a>`)...)
	doc, err := Parse(latin, ParseOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got := doc.StringValue(); got != "äö" {
		t.Fatalf("latin1: %q", got)
	}
	cp := append([]byte(`<?xml version="1.0" encoding="windows-1252"?><a>`), 0x80)
	cp = append(cp, []byte(`</a>`)...)
	if doc, err = Parse(cp, ParseOptions{}); err != nil || doc.StringValue() != "€" {
		t.Fatalf("cp1252: %v %q", err, doc.StringValue())
	}
	s := `<?xml version="1.0" encoding="UTF-16"?><a>Grüße 𝄞</a>`
	units := utf16.Encode([]rune(s))
	le := []byte{0xFF, 0xFE}
	for _, u := range units {
		le = append(le, byte(u), byte(u>>8))
	}
	if doc, err = Parse(le, ParseOptions{}); err != nil || doc.StringValue() != "Grüße 𝄞" {
		t.Fatalf("utf-16: %v", err)
	}
	if _, err := Parse([]byte(`<?xml version="1.0" encoding="EBCDIC"?><a/>`), ParseOptions{}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("expected unsupported, got %v", err)
	}
}

func TestBuilderMergesText(t *testing.T) {
	b := NewBuilder("")
	b.StartElement("u", "p", "e")
	b.Attribute("", "", "x", "1")
	b.Attribute("", "", "x", "2")
	b.Text("a")
	b.Text("")
	b.Text("b")
	b.EndElement()
	tree, err := b.Finish()
	if err != nil {
		t.Fatal(err)
	}
	e := tree.Root()
	if len(e.Children()) != 1 || e.StringValue() != "ab" || e.AttrValue("", "x") != "2" {
		t.Fatalf("children %d value %q", len(e.Children()), e.StringValue())
	}
}
