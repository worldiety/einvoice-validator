package einvoice

import (
	"testing"

	"github.com/worldiety/einvoice-validator/internal/dom"
)

func TestResolveLocation(t *testing.T) {
	doc, err := dom.Parse([]byte(`<rsm:R xmlns:rsm="urn:r" xmlns:ram="urn:a">
<ram:L/>
<ram:L x="1"><ram:ID schemeID="0088">1</ram:ID></ram:L>
</rsm:R>`), dom.ParseOptions{})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		loc  string
		line int
		attr bool
	}{
		{"/*:R[namespace-uri()='urn:r'][1]/*:L[namespace-uri()='urn:a'][2]", 3, false},
		{"/*:R[namespace-uri()='urn:r'][1]/*:L[namespace-uri()='urn:a'][2]/*:ID[namespace-uri()='urn:a'][1]/@schemeID", 3, true},
		{"/*:R[namespace-uri()='urn:r'][1]/*:L[namespace-uri()='urn:a'][2]/@*[local-name()='x' and namespace-uri()='']", 3, true},
		{"/Q{urn:r}R[1]/Q{urn:a}L[2]/Q{urn:a}ID[1]", 3, false},
		{"/Q{urn:r}R[1]/Q{urn:a}L[2]/@Q{}x", 3, true},
		{"/rsm:R[1]/ram:L[1]", 2, false},
	}
	for _, c := range cases {
		n := resolveLocation(doc, c.loc)
		if n == nil {
			t.Errorf("%s: not found", c.loc)
			continue
		}
		if n.Line() != c.line || (n.Kind() == dom.AttributeNode) != c.attr {
			t.Errorf("%s: line %d kind %s", c.loc, n.Line(), n.Kind())
		}
	}
	for _, bad := range []string{"", "x", "/*:R[namespace-uri()='urn:r'][2]", "/Q{urn:r}R[1]/Q{urn:a}L[3]"} {
		if n := resolveLocation(doc, bad); n != nil {
			t.Errorf("%q resolved to %s", bad, n.Name())
		}
	}
}
