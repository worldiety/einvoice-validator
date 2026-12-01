package xpath

import (
	"strings"
	"testing"

	"github.com/worldiety/einvoice-validator/internal/dom"
)

const testDoc = `<?xml version="1.0"?>
<rsm:Invoice xmlns:rsm="urn:rsm" xmlns:ram="urn:ram">
  <ram:ID schemeID="VAT">DE123456789</ram:ID>
  <ram:Line><ram:Amount>10.50</ram:Amount><ram:Qty>2</ram:Qty></ram:Line>
  <ram:Line><ram:Amount>0.1</ram:Amount><ram:Qty>3</ram:Qty></ram:Line>
  <ram:Line><ram:Amount>0.2</ram:Amount><ram:Qty>x</ram:Qty></ram:Line>
  <ram:Note>  a   b  </ram:Note>
</rsm:Invoice>`

func eval(t *testing.T, doc *dom.Node, src string) (string, error) {
	t.Helper()
	sc := &StaticContext{Namespaces: map[string]string{"rsm": "urn:rsm", "ram": "urn:ram", "xs": XSNamespace}}
	e, err := Compile(src, sc)
	if err != nil {
		return "", err
	}
	v, err := e.Eval(NewContext(doc, nil))
	if err != nil {
		return "", err
	}
	parts := make([]string, len(v))
	for i, it := range v {
		parts[i] = ItemString(it)
	}
	return strings.Join(parts, "|"), nil
}

func TestEval(t *testing.T) {
	doc, err := dom.Parse([]byte(testDoc), dom.ParseOptions{})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct{ expr, want string }{
		{`1 + 2`, "3"},
		{`7 div 2`, "3.5"},
		{`10 div 3`, "3.333333333333333333"},
		{`1.50 * 2`, "3"},
		{`0.1 + 0.2`, "0.3"},
		{`0.1e0 + 0.2e0`, "0.30000000000000004"},
		{`7 idiv 2`, "3"},
		{`-7 mod 2`, "-1"},
		{`round(2.5)`, "3"},
		{`round(-2.5)`, "-2"},
		{`round(2.5e0)`, "3"},
		{`round(0.49999999999999994e0)`, "0"},
		{`round-half-to-even(2.5)`, "2"},
		{`round-half-to-even(1.2345, 2)`, "1.23"},
		{`1e7`, "1.0E7"},
		{`123456.0e0`, "123456"},
		{`0.000001e0`, "0.000001"},
		{`1 div 0e0`, "INF"},
		{`count(//ram:Line)`, "3"},
		{`string(/rsm:Invoice/ram:ID/@schemeID)`, "VAT"},
		{`/rsm:Invoice/ram:ID/substring(., 1, 2)`, "DE"},
		{`sum(//ram:Line[ram:Qty castable as xs:integer]/ram:Amount)`, "10.6"},
		{`sum(//ram:Amount)`, "10.799999999999999"},
		{`sum(for $a in //ram:Amount return xs:decimal($a))`, "10.8"},
		{`normalize-space(//ram:Note)`, "a b"},
		{`string-length('Grüße')`, "5"},
		{`substring('12345', 1.5, 2.6)`, "234"},
		{`substring('12345', 0, 3)`, "12"},
		{`substring('12345', 0e0 div 0e0, 3)`, ""},
		{`upper-case('straße')`, "STRASSE"},
		{`translate('bar','abc','ABC')`, "BAr"},
		{`concat('a', 1, true())`, "a1true"},
		{`string-join(('a','b','c'), '-')`, "a-b-c"},
		{`if (exists(//ram:Foo)) then 'y' else 'n'`, "n"},
		{`every $l in //ram:Line satisfies $l/ram:Amount > 0`, "true"},
		{`some $l in //ram:Line satisfies $l/ram:Qty = 'x'`, "true"},
		{`for $i in 1 to 3 return $i * 2`, "2|4|6"},
		{`reverse(1 to 3)`, "3|2|1"},
		{`//ram:Line[2]/ram:Amount`, "0.1"},
		{`(//ram:Amount)[last()]`, "0.2"},
		{`//ram:Line[last()]/ram:Qty`, "x"},
		{`//ram:Amount[. > 0.15]`, "10.50|0.2"},
		{`name(/*)`, "rsm:Invoice"},
		{`local-name(/*)`, "Invoice"},
		{`namespace-uri(/*/*[1])`, "urn:ram"},
		{`count(/*/ram:Line[1]/following-sibling::*)`, "3"},
		{`count(/*/ram:Line[3]/preceding-sibling::ram:Line)`, "2"},
		{`count(//ram:Amount[1]/ancestor::*)`, "4"},
		{`name((//ram:Qty)[1]/preceding::*[1])`, "ram:Amount"},
		{`count((//ram:Qty)[1]/following::*)`, "7"},
		{`xs:decimal('1.50') = 1.5`, "true"},
		{`'abc' castable as xs:decimal`, "false"},
		{`'2024-02-29' castable as xs:date`, "true"},
		{`'2023-02-29' castable as xs:date`, "false"},
		{`xs:date('2024-03-01') - xs:date('2024-02-28')`, "P2D"},
		{`xs:date('2024-01-31') + xs:yearMonthDuration('P1M')`, "2024-02-29"},
		{`matches('DE89370400440532013000', '^[A-Z]{2}[0-9]{2}[a-zA-Z0-9]{0,30}$')`, "true"},
		{`replace('a1b22', '([0-9]+)', '[$1]')`, "a[1]b[22]"},
		{`tokenize('a, b,c', ',\s*')`, "a|b|c"},
		{`string-to-codepoints('AB')`, "65|66"},
		{`codepoints-to-string((72, 105))`, "Hi"},
		{`distinct-values((1, 1.0, '1', 2))`, "1|1|2"},
		{`index-of(('a','b','a'), 'a')`, "1|3"},
		{`(1, 2, 3)[. ge 2]`, "2|3"},
		{`5 instance of xs:decimal`, "true"},
		{`//ram:Line instance of element()+`, "true"},
		{`max((1, 3.5, 2))`, "3.5"},
		{`min(('b', 'a'))`, "a"},
		{`avg((1, 2))`, "1.5"},
		{`abs(-1.5)`, "1.5"},
		{`floor(-1.5)`, "-2"},
		{`ceiling(1.2)`, "2"},
		{`number('abc')`, "NaN"},
		{`number(' 12 ')`, "12"},
		{`boolean('')`, "false"},
		{`not(())`, "true"},
		{`//ram:ID = 'DE123456789'`, "true"},
		{`//ram:Qty = 3`, "true"},
		{`(//ram:Line)[1] is (//ram:Line)[1]`, "true"},
		{`count(//ram:Line | //ram:Line[1])`, "3"},
		{`count(//ram:Line except //ram:Line[1])`, "2"},
		{`count(//ram:Line intersect //ram:Line[1])`, "1"},
		{`xs:integer('007')`, "7"},
		{`string(xs:double('1.0'))`, "1"},
		{`xs:decimal(12.0e0)`, "12"},
		{`'a' < 'b'`, "true"},
		{`2 < 10`, "true"},
		{`(: comment :) 1`, "1"},
		{`-(1)`, "-1"},
		{`- - 1`, "1"},
		{`count(/*/node())`, "11"},
		{`count(/*/text())`, "6"},
	}
	for _, c := range cases {
		got, err := eval(t, doc, c.expr)
		if err != nil {
			t.Errorf("%s: %v", c.expr, err)
			continue
		}
		if got != c.want {
			t.Errorf("%s = %q, want %q", c.expr, got, c.want)
		}
	}
}

func TestErrors(t *testing.T) {
	doc, _ := dom.Parse([]byte(testDoc), dom.ParseOptions{})
	cases := []struct{ expr, code string }{
		{`xs:decimal('1,5')`, "FORG0001"},
		{`1 div 0`, "FOAR0001"},
		{`(//ram:Qty)[3] + 1`, "FORG0001"},
		{`$undefined`, "XPST0008"},
		{`unknown()`, "XPST0017"},
		{`p:x`, "XPST0081"},
		{`(1, 2) eq 1`, "XPTY0004"},
		{`1 +`, "XPST0003"},
		{`boolean((1, 2))`, "FORG0006"},
	}
	for _, c := range cases {
		_, err := eval(t, doc, c.expr)
		xe, ok := err.(*Error)
		if !ok || xe.Code != c.code {
			t.Errorf("%s: got %v, want %s", c.expr, err, c.code)
		}
	}
}

func TestPattern(t *testing.T) {
	doc, _ := dom.Parse([]byte(testDoc), dom.ParseOptions{})
	sc := &StaticContext{Namespaces: map[string]string{"rsm": "urn:rsm", "ram": "urn:ram"}}
	root := doc.DocumentElement()
	lines := []*dom.Node{}
	for e := range root.ChildElements() {
		if e.LocalName() == "Line" {
			lines = append(lines, e)
		}
	}
	cases := []struct {
		pat  string
		node *dom.Node
		want bool
		prio float64
	}{
		{"/", doc, true, 0.5},
		{"root()", doc, true, 0.5},
		{"*", root, true, -0.5},
		{"*", doc, false, -0.5},
		{"node()", doc, false, -0.5},
		{"ram:Line", lines[0], true, 0},
		{"ram:Line[2]", lines[1], true, 0.5},
		{"ram:Line[2]", lines[0], false, 0.5},
		{"/rsm:Invoice/ram:Line", lines[0], true, 0.5},
		{"//ram:Line", lines[2], true, 0.5},
		{"rsm:Invoice//ram:Amount", lines[2].FirstChildElement(), true, 0.5},
		{"ram:*", lines[0], true, -0.25},
		{"@*", root.FirstChildElement().Attributes()[0], true, -0.5},
		{"text() | @*", root.FirstChildElement().Attributes()[0], true, 0.5},
		{"ram:Line[ram:Qty = 'x']", lines[2], true, 0.5},
	}
	for _, c := range cases {
		p, err := CompilePattern(c.pat, sc)
		if err != nil {
			t.Errorf("%s: %v", c.pat, err)
			continue
		}
		ok, err := p.Matches(NewContext(c.node, nil), c.node)
		if err != nil || ok != c.want {
			t.Errorf("%s matches %s = %v (%v), want %v", c.pat, c.node.Name(), ok, err, c.want)
		}
		if p.Alternatives() == 1 && p.DefaultPriority() != c.prio {
			t.Errorf("%s priority %v, want %v", c.pat, p.DefaultPriority(), c.prio)
		}
	}
}
