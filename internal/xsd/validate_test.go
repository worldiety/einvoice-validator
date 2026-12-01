package xsd

import (
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/worldiety/einvoice-validator/internal/dom"
	"github.com/worldiety/einvoice-validator/internal/report"
)

func parse(t testing.TB, s string) *dom.Node {
	t.Helper()
	doc, err := dom.Parse([]byte(s), dom.ParseOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

const testSchema = schemaHead + `
<xs:element name="r">
  <xs:complexType>
    <xs:sequence>
      <xs:element name="a" type="xs:int" maxOccurs="unbounded"/>
      <xs:element name="b" minOccurs="0">
        <xs:complexType>
          <xs:sequence><xs:element name="c" type="xs:date" maxOccurs="2"/></xs:sequence>
          <xs:attribute name="id" type="xs:ID"/>
          <xs:attribute name="code" use="required">
            <xs:simpleType><xs:restriction base="xs:token"><xs:enumeration value="X"/></xs:restriction></xs:simpleType>
          </xs:attribute>
        </xs:complexType>
      </xs:element>
      <xs:element name="d" type="xs:string" minOccurs="0"/>
    </xs:sequence>
  </xs:complexType>
</xs:element>
</xs:schema>`

func TestFindings(t *testing.T) {
	s, err := loadString(testSchema)
	if err != nil {
		t.Fatal(err)
	}
	doc := parse(t, `<r xmlns="urn:t">
  <a>1</a>
  <a>x</a>
  <b id="1" code="Y" extra="e">
    <c>2024-01-01</c>
    <c>2024-02-30</c>
    <c>2024-01-01</c>
  </b>
  <unknown/>
  <d>after the error</d>
</r>`)
	got := s.Validate(doc)
	want := []struct {
		rule, loc string
		line, col int
		msg       string
	}{
		{"cvc-datatype-valid.1.2.1", "/*:r[namespace-uri()='urn:t'][1]/*:a[namespace-uri()='urn:t'][2]", 3, 3,
			"Element '{urn:t}a': 'x' is not a valid value of the atomic type 'xs:int'."},
		{"cvc-datatype-valid.1.2.1", "/*:r[namespace-uri()='urn:t'][1]/*:b[namespace-uri()='urn:t'][1]/@id", 4, 3,
			"Element '{urn:t}b', attribute 'id': '1' is not a valid value of the atomic type 'xs:ID'."},
		{"cvc-enumeration-valid", "/*:r[namespace-uri()='urn:t'][1]/*:b[namespace-uri()='urn:t'][1]/@code", 4, 3,
			"Element '{urn:t}b', attribute 'code': [facet 'enumeration'] The value 'Y' is not an element of the set {'X'}."},
		{"cvc-complex-type.3.2.2", "/*:r[namespace-uri()='urn:t'][1]/*:b[namespace-uri()='urn:t'][1]/@extra", 4, 3,
			"Element '{urn:t}b', attribute 'extra': The attribute 'extra' is not allowed."},
		{"cvc-datatype-valid.1.2.1", "/*:r[namespace-uri()='urn:t'][1]/*:b[namespace-uri()='urn:t'][1]/*:c[namespace-uri()='urn:t'][2]", 6, 5,
			"Element '{urn:t}c': '2024-02-30' is not a valid value of the atomic type 'xs:date'."},
		{"cvc-complex-type.2.4.d", "/*:r[namespace-uri()='urn:t'][1]/*:b[namespace-uri()='urn:t'][1]/*:c[namespace-uri()='urn:t'][3]", 7, 5,
			"Element '{urn:t}c': This element is not expected."},
		{"cvc-complex-type.2.4.a", "/*:r[namespace-uri()='urn:t'][1]/*:unknown[namespace-uri()='urn:t'][1]", 9, 3,
			"Element '{urn:t}unknown': This element is not expected. Expected is ( {urn:t}d )."},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d findings:\n%s", len(got), findingsText(got))
	}
	for i, w := range want {
		g := got[i]
		if g.RuleID != w.rule || g.Location != w.loc || g.Line != w.line || g.Column != w.col || g.Message != w.msg ||
			g.Source != report.SourceSchema || g.Severity != report.Error {
			t.Errorf("finding %d:\n got  %+v\n want %+v", i, g, w)
		}
	}

	// missing children and required attributes
	got = s.Validate(parse(t, `<r xmlns="urn:t"><a>1</a><b/></r>`))
	if len(got) != 2 || got[0].RuleID != "cvc-complex-type.4" || got[1].RuleID != "cvc-complex-type.2.4.b" ||
		got[1].Message != "Element '{urn:t}b': Missing child element(s). Expected is ( {urn:t}c )." {
		t.Errorf("missing:\n%s", findingsText(got))
	}

	// the validation root
	got = s.Validate(parse(t, `<a xmlns="urn:x"/>`))
	if len(got) != 1 || got[0].RuleID != "cvc-elt.1.a" || got[0].Location != "/*:a[namespace-uri()='urn:x'][1]" {
		t.Errorf("root:\n%s", findingsText(got))
	}

	// an element as validation root
	doc = parse(t, `<x><r xmlns="urn:t"><a>1</a></r></x>`)
	if got := s.Validate(doc.DocumentElement().FirstChildElement()); len(got) != 0 {
		t.Errorf("element root:\n%s", findingsText(got))
	}
}

func TestLocation(t *testing.T) {
	doc := parse(t, `<a xmlns:p="urn:p"><b/><p:b/><b p:at="1" at="2"/></a>`)
	b := doc.DocumentElement().Children()[2]
	if got := Location(b); got != "/*:a[namespace-uri()=''][1]/*:b[namespace-uri()=''][2]" {
		t.Errorf("element: %s", got)
	}
	if got := Location(b.Attributes()[0]); got != "/*:a[namespace-uri()=''][1]/*:b[namespace-uri()=''][2]/@*:at[namespace-uri()='urn:p']" {
		t.Errorf("attribute: %s", got)
	}
	if got := Location(b.Attributes()[1]); got != "/*:a[namespace-uri()=''][1]/*:b[namespace-uri()=''][2]/@at" {
		t.Errorf("attribute: %s", got)
	}
}

// TestConcurrentValidate validates documents from several goroutines with
// one schema; run with -race.
func TestConcurrentValidate(t *testing.T) {
	s, err := UBLInvoice()
	if err != nil {
		t.Fatal(err)
	}
	valid, err := os.ReadFile("testdata/docs/ubl-signed.xml")
	if err != nil {
		t.Fatal(err)
	}
	invalid := strings.Replace(string(valid), "<cbc:IssueDate>2024-03-01</cbc:IssueDate>", "<cbc:IssueDate>x</cbc:IssueDate>", 1)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			text := string(valid)
			want := 0
			if i%2 == 1 {
				text, want = invalid, 1
			}
			doc := parse(t, text)
			for range 20 {
				if got := s.Validate(doc); len(got) != want {
					t.Errorf("goroutine %d: %d findings", i, len(got))
					return
				}
			}
		})
	}
	wg.Wait()
}
