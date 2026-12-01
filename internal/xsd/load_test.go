package xsd

import (
	"errors"
	"strings"
	"testing"
	"testing/fstest"
)

const schemaHead = `<?xml version="1.0"?>
<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns="urn:t" targetNamespace="urn:t" elementFormDefault="qualified">
`

// loadString loads a schema document given as text (main.xsd), with
// further files.
func loadString(main string, files ...string) (*Schema, error) {
	fsys := fstest.MapFS{"dir/main.xsd": {Data: []byte(main)}}
	for i := 0; i+1 < len(files); i += 2 {
		fsys["dir/"+files[i]] = &fstest.MapFile{Data: []byte(files[i+1])}
	}
	return Load(fsys, "dir/main.xsd")
}

func TestLoadRefuses(t *testing.T) {
	cases := []struct {
		name, body  string
		unsupported bool
		line        int
		msg         string
	}{
		{"redefine", `<xs:redefine schemaLocation="x.xsd"/>`, true, 3, "xs:redefine"},
		{"notation", `<xs:notation name="n" public="p"/>`, true, 3, "xs:notation"},
		{"key", "<xs:element name=\"e\">\n<xs:key name=\"k\"><xs:selector xpath=\".\"/><xs:field xpath=\"@a\"/></xs:key></xs:element>", true, 4, "identity constraints (xs:key)"},
		{"unique", `<xs:element name="e"><xs:unique name="u"><xs:selector xpath="."/><xs:field xpath="@a"/></xs:unique></xs:element>`, true, 3, "xs:unique"},
		{"substitution group", `<xs:element name="h"/><xs:element name="m" substitutionGroup="h"/>`, true, 3, "substitution groups"},
		{"NOTATION type", `<xs:element name="e" type="xs:NOTATION"/>`, true, 3, "xs:NOTATION"},
		{"assert (XSD 1.1)", `<xs:complexType name="c"><xs:assert test="true()"/></xs:complexType>`, true, 3, "xs:assert"},
		{"openContent (XSD 1.1)", `<xs:complexType name="c"><xs:openContent/></xs:complexType>`, true, 3, "xs:openContent"},
		{"unknown attribute", `<xs:element name="e" foo="bar"/>`, true, 3, "attribute foo of xs:element"},
		{"XSD 1.1 attribute", `<xs:element name="e" targetNamespace="urn:x"/>`, true, 3, "attribute targetNamespace"},
		{"unknown top-level", `<xs:defaultOpenContent/>`, true, 3, "xs:defaultOpenContent"},
		{"undefined type", `<xs:element name="e" type="Nope"/>`, false, 3, "type {urn:t}Nope is not defined"},
		{"undefined element", `<xs:complexType name="c"><xs:sequence><xs:element ref="nope"/></xs:sequence></xs:complexType>`, false, 3, "element {urn:t}nope is not declared"},
		{"undefined group", `<xs:complexType name="c"><xs:group ref="g"/></xs:complexType>`, false, 3, "model group {urn:t}g is not defined"},
		{"undefined prefix", `<xs:element name="e" type="x:T"/>`, false, 3, "undeclared namespace prefix"},
		{"circular simple type", `<xs:simpleType name="a"><xs:restriction base="b"/></xs:simpleType><xs:simpleType name="b"><xs:restriction base="a"/></xs:simpleType>`, false, 3, "circular definition"},
		{"circular complex type", `<xs:complexType name="a"><xs:complexContent><xs:extension base="a"/></xs:complexContent></xs:complexType>`, false, 3, "circular derivation"},
		{"duplicate", `<xs:element name="e"/><xs:element name="e"/>`, false, 3, "duplicate global element"},
		{"UPA", `<xs:complexType name="c"><xs:sequence><xs:element name="a" minOccurs="0"/><xs:element name="a"/></xs:sequence></xs:complexType>`, false, 3, "Unique Particle Attribution"},
		{"EDC", `<xs:complexType name="c"><xs:sequence><xs:element name="a" type="xs:int"/><xs:element name="b"/><xs:element name="a" type="xs:string"/></xs:sequence></xs:complexType>`, false, 3, "declared twice with different types"},
		{"facet not applicable", `<xs:simpleType name="s"><xs:restriction base="xs:decimal"><xs:length value="2"/></xs:restriction></xs:simpleType>`, false, 3, "facet length does not apply"},
		{"bad pattern", `<xs:simpleType name="s"><xs:restriction base="xs:string"><xs:pattern value="(a"/></xs:restriction></xs:simpleType>`, false, 3, "invalid pattern"},
		{"untranslatable pattern", `<xs:simpleType name="s"><xs:restriction base="xs:string"><xs:pattern value="a{1,2000}"/></xs:restriction></xs:simpleType>`, true, 3, "quantifier above 1000"},
		{"bad enumeration", `<xs:simpleType name="s"><xs:restriction base="xs:int"><xs:enumeration value="x"/></xs:restriction></xs:simpleType>`, false, 3, "enumeration value"},
		{"bad default", `<xs:element name="e" type="xs:int" default="x"/>`, false, 3, "value constraint"},
		{"default and fixed", `<xs:attribute name="a" default="1" fixed="1"/>`, false, 3, "mutually exclusive"},
		{"min greater max", `<xs:complexType name="c"><xs:sequence><xs:element name="a" minOccurs="2" maxOccurs="1"/></xs:sequence></xs:complexType>`, false, 3, "minOccurs greater than maxOccurs"},
		{"weaker whitespace", `<xs:simpleType name="s"><xs:restriction base="xs:token"><xs:whiteSpace value="preserve"/></xs:restriction></xs:simpleType>`, false, 3, "weaker"},
		{"list of list", `<xs:simpleType name="s"><xs:list itemType="xs:NMTOKENS"/></xs:simpleType>`, false, 3, "must not be a list"},
		{"restriction loses required", `<xs:complexType name="b"><xs:attribute name="a" use="required"/></xs:complexType><xs:complexType name="c"><xs:complexContent><xs:restriction base="b"><xs:attribute name="a"/></xs:restriction></xs:complexContent></xs:complexType>`, false, 3, "makes the required attribute"},
		{"final extension", `<xs:complexType name="b" final="extension"/><xs:complexType name="c"><xs:complexContent><xs:extension base="b"/></xs:complexContent></xs:complexType>`, false, 3, "final for extension"},
		{"all not top", `<xs:complexType name="c"><xs:sequence><xs:all/></xs:sequence></xs:complexType>`, false, 3, "xs:all"},
		{"text in schema element", `<xs:element name="e">text</xs:element>`, false, 3, "text content"},
		{"foreign element", `<foo xmlns="urn:x"/>`, false, 3, "unexpected element {urn:x}foo"},
	}
	for _, c := range cases {
		_, err := loadString(schemaHead + c.body + "\n</xs:schema>\n")
		var le *LoadError
		if !errors.As(err, &le) {
			t.Errorf("%s: got %v", c.name, err)
			continue
		}
		if errors.Is(err, ErrUnsupported) != c.unsupported {
			t.Errorf("%s: unsupported=%v: %v", c.name, errors.Is(err, ErrUnsupported), err)
		}
		if le.File != "dir/main.xsd" || le.Line != c.line || !strings.Contains(le.Msg, c.msg) {
			t.Errorf("%s: got %v (file %s, line %d)", c.name, err, le.File, le.Line)
		}
	}
}

func TestLoadDocuments(t *testing.T) {
	// a missing included file names the including document
	_, err := loadString(schemaHead + `<xs:include schemaLocation="missing.xsd"/></xs:schema>`)
	var le *LoadError
	if !errors.As(err, &le) || le.File != "dir/main.xsd" || le.Line != 3 || !strings.Contains(le.Msg, "dir/missing.xsd") {
		t.Errorf("missing include: %v", err)
	}
	// chameleon include
	_, err = loadString(schemaHead+`<xs:include schemaLocation="c.xsd"/></xs:schema>`,
		"c.xsd", `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"/>`)
	if !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), "chameleon") {
		t.Errorf("chameleon: %v", err)
	}
	// wrong target namespace of an import
	_, err = loadString(schemaHead+`<xs:import namespace="urn:x" schemaLocation="sub/x.xsd"/></xs:schema>`,
		"sub/x.xsd", `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" targetNamespace="urn:y"/>`)
	if err == nil || !strings.Contains(err.Error(), `expected "urn:x"`) {
		t.Errorf("import namespace: %v", err)
	}
	// not a schema
	_, err = loadString(`<schema/>`)
	if err == nil || !strings.Contains(err.Error(), "not xs:schema") {
		t.Errorf("not a schema: %v", err)
	}
	// malformed XML: the position of the parser
	_, err = loadString(schemaHead + "<xs:element name='e'>\n</xs:schema>")
	if !errors.As(err, &le) || le.Line == 0 {
		t.Errorf("malformed: %v", err)
	}
	// relative locations, mutual imports and a document type declaration
	// with unused entities and a satisfied attribute default
	s, err := loadString(schemaHead+`<xs:import namespace="urn:x" schemaLocation="sub/x.xsd"/>
<xs:element name="e" xmlns:x="urn:x" type="x:T"/></xs:schema>`,
		"sub/x.xsd", `<?xml version="1.0"?>
<!DOCTYPE schema [
  <!ATTLIST schema xmlns:x CDATA #FIXED "urn:x">
  <!ENTITY e 'urn:x'>
  <!-- a comment ] > -->
  <!ENTITY % p ''>
]>
<schema xmlns="http://www.w3.org/2001/XMLSchema" xmlns:x="urn:x" targetNamespace="urn:x">
  <import namespace="urn:t" schemaLocation="../main.xsd"/>
  <simpleType name="T"><restriction base="int"/></simpleType>
</schema>`)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.elements[qname{"urn:t", "e"}]; !ok {
		t.Error("element e missing")
	}
	// an attribute default of the internal subset that the document lacks
	_, err = loadString(`<!DOCTYPE schema [<!ATTLIST schema xmlns:x CDATA #FIXED "urn:x">]>` + schemaHead[len(`<?xml version="1.0"?>`)+1:] + `</xs:schema>`)
	if !errors.Is(err, ErrUnsupported) {
		t.Errorf("attribute default: %v", err)
	}
	// an element declaration in the internal subset
	_, err = loadString(`<!DOCTYPE schema [<!ELEMENT schema ANY>]>` + schemaHead[len(`<?xml version="1.0"?>`)+1:] + `</xs:schema>`)
	if !errors.Is(err, ErrUnsupported) {
		t.Errorf("element declaration: %v", err)
	}
}

func TestLoadSupported(t *testing.T) {
	// constructs beyond those of the e-invoice schemas load
	_, err := loadString(schemaHead + `
<xs:attributeGroup name="ag"><xs:attribute name="a"/><xs:anyAttribute namespace="urn:y urn:x"/></xs:attributeGroup>
<xs:attributeGroup name="ag2"><xs:attributeGroup ref="ag"/><xs:anyAttribute namespace="urn:x"/></xs:attributeGroup>
<xs:group name="g"><xs:choice><xs:element name="x"/><xs:element name="y"/></xs:choice></xs:group>
<xs:complexType name="c" block="#all" final="restriction">
  <xs:sequence><xs:group ref="g" maxOccurs="7"/><xs:any namespace="##local" processContents="skip" minOccurs="0"/></xs:sequence>
  <xs:attributeGroup ref="ag2"/>
</xs:complexType>
<xs:complexType name="d"><xs:complexContent><xs:extension base="c"><xs:attribute name="b" type="xs:int"/><xs:anyAttribute/></xs:extension></xs:complexContent></xs:complexType>
<xs:simpleType name="u"><xs:union memberTypes="xs:int xs:date"><xs:simpleType><xs:list itemType="xs:token"/></xs:simpleType></xs:union></xs:simpleType>
<xs:element name="e" type="d" nillable="true" block="extension"/>
<xs:element name="f" abstract="true"/>
</xs:schema>`)
	if err != nil {
		t.Fatal(err)
	}
	// the intersection of two different negations is not expressible
	_, err = loadString(schemaHead+`<xs:import namespace="urn:x" schemaLocation="x.xsd"/>
<xs:attributeGroup name="ag"><xs:anyAttribute namespace="##other"/></xs:attributeGroup>
<xs:complexType name="c" xmlns:x="urn:x"><xs:attributeGroup ref="ag"/><xs:attributeGroup ref="x:ag"/></xs:complexType></xs:schema>`,
		"x.xsd", `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" targetNamespace="urn:x"><xs:attributeGroup name="ag"><xs:anyAttribute namespace="##other"/></xs:attributeGroup></xs:schema>`)
	if err == nil || !strings.Contains(err.Error(), "not expressible") {
		t.Errorf("wildcard intersection: %v", err)
	}
}
