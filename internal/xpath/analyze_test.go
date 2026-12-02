package xpath

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/worldiety/einvoice-validator/internal/dom"
)

// currentLib provides an XSLT like current() for the tests.
type currentLib struct{}

func (currentLib) Lookup(ns, local string, arity int) *Function {
	if ns == FnNamespace && local == "current" && arity == 0 {
		return &Function{Name: local, Call: func(c *Context, _ []Sequence) (Sequence, error) {
			return Sequence{c.Current}, nil
		}}
	}
	return nil
}

var analyzeSC = &StaticContext{
	Namespaces: map[string]string{"rsm": "urn:rsm", "ram": "urn:ram", "xs": XSNamespace},
	Functions:  currentLib{},
}

func testLines(t *testing.T) (*dom.Node, []*dom.Node) {
	t.Helper()
	doc, err := dom.Parse([]byte(testDoc), dom.ParseOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var lines []*dom.Node
	for e := range doc.DocumentElement().ChildElements() {
		if e.LocalName() == "Line" {
			lines = append(lines, e)
		}
	}
	return doc, lines
}

// TestPatternPredicatesAlone checks which pattern predicates are evaluated
// for the node alone and that matching gives the same result either way.
func TestPatternPredicatesAlone(t *testing.T) {
	_, lines := testLines(t)
	cases := []struct {
		pat   string
		alone bool
		want  []bool // per ram:Line
	}{
		{"ram:Line[ram:Qty = '3']", true, []bool{false, true, false}},
		{"ram:Line[normalize-space()]", true, []bool{true, true, true}},
		{"ram:Line[ram:Amount[last()] = '0.1']", true, []bool{false, true, false}},
		{"ram:Line[ram:Qty castable as xs:integer]", true, []bool{true, true, false}},
		{"ram:Line[some $q in ram:Qty satisfies $q = 'x']", true, []bool{false, false, true}},
		{"ram:Line[2]", false, []bool{false, true, false}},
		{"ram:Line[last()]", false, []bool{false, false, true}},
		{"ram:Line[position() > 1]", false, []bool{false, true, true}},
		{"ram:Line[ram:Amount][2]", false, []bool{false, true, false}},
		{"ram:Line[ram:Qty castable as xs:integer][last()]", false, []bool{false, true, false}},
		{"ram:Line[count(ram:*)]", false, []bool{false, true, false}},
		{"ram:Line[if (ram:Qty = 'x') then 3 else 0]", false, []bool{false, false, true}},
	}
	for _, c := range cases {
		p, err := CompilePattern(c.pat, analyzeSC)
		if err != nil {
			t.Errorf("%s: %v", c.pat, err)
			continue
		}
		steps := p.alts[0].steps
		if got := steps[len(steps)-1].alone; got != c.alone {
			t.Errorf("%s: alone = %v, want %v", c.pat, got, c.alone)
		}
		var got []bool
		for _, l := range lines {
			ok, err := p.Matches(NewContext(l, nil), l)
			if err != nil {
				t.Errorf("%s: %v", c.pat, err)
			}
			got = append(got, ok)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s matches %v, want %v", c.pat, got, c.want)
		}
	}
}

func firstPath(e expr) *pathExpr {
	switch e := e.(type) {
	case *pathExpr:
		return e
	case *funcCall:
		for _, a := range e.args {
			if p := firstPath(a); p != nil {
				return p
			}
		}
	}
	return nil
}

// TestSharedPaths checks which absolute paths are evaluated once per
// document.
func TestSharedPaths(t *testing.T) {
	cases := []struct {
		src    string
		shared bool
	}{
		{"//ram:Line", true},
		{"/rsm:Invoice/ram:Line[ram:Qty = '3']/ram:Amount", true},
		{"count(//ram:Line[some $a in ram:Amount satisfies $a > 1])", true},
		{"//ram:Line[for $q in ram:Qty return $q = 'x']", true},
		{"//ram:Line[ram:Qty = $q]", false},
		{"//ram:Line[. is current()]", false},
		{"//ram:Line[ram:Qty = (for $q in ram:Qty return $x)]", false},
		{"ram:Line", false},
		{"./ram:Line", false},
	}
	for _, c := range cases {
		e, err := Compile(c.src, analyzeSC)
		if err != nil {
			t.Errorf("%s: %v", c.src, err)
			continue
		}
		p := firstPath(e.root)
		if p == nil {
			t.Errorf("%s: no path", c.src)
			continue
		}
		if p.shared != c.shared {
			t.Errorf("%s: shared = %v, want %v", c.src, p.shared, c.shared)
		}
	}
}

// TestSharedPathEvaluation checks that shared paths are kept per document
// and that paths with variables are not shared.
func TestSharedPathEvaluation(t *testing.T) {
	doc, _ := testLines(t)
	other, err := dom.Parse([]byte(`<rsm:Invoice xmlns:rsm="urn:rsm" xmlns:ram="urn:ram"><ram:Line><ram:Qty>x</ram:Qty></ram:Line></rsm:Invoice>`), dom.ParseOptions{})
	if err != nil {
		t.Fatal(err)
	}
	dyn := &Dynamic{}
	count, err := Compile("count(//ram:Line)", analyzeSC)
	if err != nil {
		t.Fatal(err)
	}
	byQty, err := Compile("count(//ram:Line[ram:Qty = $q])", analyzeSC)
	if err != nil {
		t.Fatal(err)
	}
	evalString := func(e *Expr, c *Context) string {
		t.Helper()
		v, err := e.Eval(c)
		if err != nil || len(v) != 1 {
			t.Fatalf("%s: %v %v", e, v, err)
		}
		return ItemString(v[0])
	}
	for range 2 {
		if got := evalString(count, NewContext(doc, dyn)); got != "3" {
			t.Errorf("count in doc = %s, want 3", got)
		}
		if got := evalString(count, NewContext(other.DocumentElement(), dyn)); got != "1" {
			t.Errorf("count in other = %s, want 1", got)
		}
	}
	for q, want := range map[string]string{"2": "1", "x": "1", "y": "0"} {
		c := NewContext(doc, dyn).Bind("q", Sequence{NewString(q)})
		if got := evalString(byQty, c); got != want {
			t.Errorf("count for $q = %s is %s, want %s", q, got, want)
		}
	}
}

// FuzzPatternAlone compares matching with the predicates evaluated for
// the node alone with matching against all siblings. Evaluating only the
// node may avoid an error raised for a sibling, never the other way round.
func FuzzPatternAlone(f *testing.F) {
	for _, s := range []string{
		"ram:Line[ram:Qty = '3']", "ram:Line[2]", "ram:Line[ram:Amount][last()]",
		"//*[not(*) and not(normalize-space())]", "ram:Line[xs:integer(ram:Qty) > 2]",
		"ram:Line[ram:Amount[1] = '0.1']", "rsm:Invoice/ram:*[ends-with(name(), 'Line')]",
	} {
		f.Add(s)
	}
	doc, err := dom.Parse([]byte(testDoc), dom.ParseOptions{})
	if err != nil {
		f.Fatal(err)
	}
	var nodes []*dom.Node
	var walk func(n *dom.Node)
	walk = func(n *dom.Node) {
		nodes = append(nodes, n)
		nodes = append(nodes, n.Attributes()...)
		for _, c := range n.Children() {
			walk(c)
		}
	}
	walk(doc)
	f.Fuzz(func(t *testing.T, src string) {
		p, err := CompilePattern(src, analyzeSC)
		if err != nil {
			return
		}
		full := &Pattern{src: p.src}
		for _, a := range p.alts {
			c := *a
			c.steps = slices.Clone(a.steps)
			for i := range c.steps {
				c.steps[i].alone = false
			}
			full.alts = append(full.alts, &c)
		}
		for _, n := range nodes {
			got, gotErr := p.Matches(NewContext(n, nil), n)
			want, wantErr := full.Matches(NewContext(n, nil), n)
			switch {
			case gotErr != nil && wantErr == nil:
				t.Fatalf("%s on %s: error %v only when evaluated alone", src, n.Name(), gotErr)
			case gotErr == nil && wantErr == nil && got != want:
				t.Fatalf("%s on %s: %v alone, %v with siblings", src, n.Name(), got, want)
			}
		}
	})
}

// FuzzSharedPaths compares evaluations that reuse the shared paths of an
// earlier evaluation with fresh evaluations.
func FuzzSharedPaths(f *testing.F) {
	for _, s := range []string{
		"count(//ram:Line[ram:Qty = '3'])", "//ram:Line[1]/ram:Amount + 1",
		"(//ram:Amount)[last()]", "/rsm:Invoice/ram:Line[some $a in ram:Amount satisfies $a > 0.15]",
		"for $l in //ram:Line return $l/ram:Qty",
	} {
		f.Add(s)
	}
	doc, err := dom.Parse([]byte(testDoc), dom.ParseOptions{})
	if err != nil {
		f.Fatal(err)
	}
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	result := func(e *Expr, dyn *Dynamic, item Item) string {
		v, err := e.Eval(NewContext(item, dyn))
		if err != nil {
			return "error"
		}
		parts := make([]string, len(v))
		for i, it := range v {
			parts[i] = ItemString(it)
		}
		return strings.Join(parts, "|")
	}
	items := []Item{doc, doc.DocumentElement(), doc.DocumentElement().FirstChildElement()}
	f.Fuzz(func(t *testing.T, src string) {
		e, err := Compile(src, analyzeSC)
		if err != nil {
			return
		}
		shared := &Dynamic{Now: now}
		for range 2 {
			for _, it := range items {
				got, want := result(e, shared, it), result(e, &Dynamic{Now: now}, it)
				if got != want {
					t.Fatalf("%s: %q with shared paths, %q fresh", src, got, want)
				}
			}
		}
	})
}
