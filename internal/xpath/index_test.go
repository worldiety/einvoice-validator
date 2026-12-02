package xpath

import (
	"fmt"
	"strings"
	"testing"

	"github.com/worldiety/einvoice-validator/internal/dom"
)

// codeDoc returns a code list with 40 entries in two lists, some codes
// twice, and entries with the code in a child element.
func codeDoc(t *testing.T) *dom.Node {
	t.Helper()
	var sb strings.Builder
	sb.WriteString(`<codedb xmlns:x="urn:x">`)
	for id := 1; id <= 2; id++ {
		fmt.Fprintf(&sb, `<cl id="%d">`, id)
		for i := range 20 {
			fmt.Fprintf(&sb, `<e v="c%d" n="%d"><k>k%d</k><k>k%d</k></e>`, i%15, i, i%7, i%5)
		}
		sb.WriteString(`<x:e v="c1"/><e/></cl>`)
	}
	sb.WriteString(`</codedb>`)
	doc, err := dom.Parse([]byte(sb.String()), dom.ParseOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// TestKeyPredicates compares steps with key predicates, which are
// answered by a scan or an index, with the same predicates in a form
// without key ("and true()").
func TestKeyPredicates(t *testing.T) {
	doc := codeDoc(t)
	sc := &StaticContext{Namespaces: map[string]string{"x": "urn:x"}, Functions: currentLib{}}
	values := map[string]Sequence{
		"one":     {NewString("c3")},
		"untyped": {Untyped("c4")},
		"many":    {NewString("c9"), NewString("c2"), NewString("c9")},
		"none":    {NewString("nope")},
		"empty":   nil,
		"number":  {NewInteger(3)},
		"node":    {doc.DocumentElement().FirstChildElement().FirstChildElement().Attributes()[0]},
		"key":     {NewString("k3")},
	}
	exprs := []string{
		"/codedb/cl[@id = 2]/e[@v = $x]/@n",
		"/codedb/cl/e[$x = @v]/@n",
		"/codedb/cl[1]/e[@v = $x][2]/@n",
		"/codedb/cl[1]/e[@v = $x][@n > 3]/@n",
		"/codedb/cl[1]/*[@v = $x]/@n",
		"/codedb/cl[1]/x:e[@v = $x]",
		"/codedb/cl[1]/e[k = $x]/@n",
		"//e[@v = $x]/@n",
		"//e[k = $x]/@n",
		"count(/codedb/cl[2]/e[@v = ($x, 'c1')])",
		"/codedb/cl[1]/e[@v = current()/@v]/@n",
	}
	result := func(e *Expr, c *Context) string {
		v, err := e.Eval(c)
		if err != nil {
			return "error " + err.Error()
		}
		parts := make([]string, len(v))
		for i, it := range v {
			parts[i] = ItemString(it)
		}
		return strings.Join(parts, " ")
	}
	cur := doc.DocumentElement().FirstChildElement().FirstChildElement()
	for _, src := range exprs {
		e, err := Compile(src, sc)
		if err != nil {
			t.Fatalf("%s: %v", src, err)
		}
		plain := strings.NewReplacer("@v = $x]", "(@v = $x) and true()]", "$x = @v]", "($x = @v) and true()]",
			"k = $x]", "(k = $x) and true()]", "@v = ($x, 'c1')]", "(@v = ($x, 'c1')) and true()]",
			"@v = current()/@v]", "(@v = current()/@v) and true()]").Replace(src)
		ref, err := Compile(plain, sc)
		if err != nil {
			t.Fatalf("%s: %v", plain, err)
		}
		dyn := &Dynamic{}
		// three rounds: scan, index built, index used
		for round := range 3 {
			for name, v := range values {
				c := NewContext(doc, dyn).Bind("x", v)
				c.Current = cur
				got := result(e, c)
				want := result(ref, NewContext(doc, nil).Bind("x", v))
				if strings.Contains(src, "current()") {
					rc := NewContext(doc, nil)
					rc.Current = cur
					want = result(ref, rc.Bind("x", v))
				}
				if got != want {
					t.Errorf("%s with $x %s (round %d) = %q, want %q", src, name, round, got, want)
				}
			}
		}
	}
}

// TestFixedDocumentPaths checks that the leading steps of a path into a
// document loaded with a literal URI are evaluated once.
func TestFixedDocumentPaths(t *testing.T) {
	doc := codeDoc(t)
	loads := 0
	dyn := &Dynamic{Document: func(uri, base string) (*dom.Node, error) {
		loads++
		return doc, nil
	}}
	cases := []struct {
		src    string
		shared int
		head   bool
	}{
		{"doc('codes.xml')/codedb/cl[@id = 2]/e[@v = $x]", 2, true},
		{"doc('codes.xml')/codedb/cl[@id = $id]/e", 1, true},
		{"doc($uri)/codedb/cl", 0, false},
		{"/codedb/cl[@id = 2]/e[@v = $x]", 2, false},
	}
	for _, c := range cases {
		e, err := Compile(c.src, analyzeSC)
		if err != nil {
			t.Fatal(err)
		}
		p := firstPath(e.root)
		if p.sharedSteps != c.shared || p.sharedHead != c.head {
			t.Errorf("%s: shared steps %d, head %v; want %d, %v", c.src, p.sharedSteps, p.sharedHead, c.shared, c.head)
		}
	}
	e, err := Compile("count(doc('codes.xml')/codedb/cl[@id = 2]/e[@v = $x])", analyzeSC)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []string{"c1", "c3", "c14", "c15"} {
		v, err := e.Eval(NewContext(doc, dyn).Bind("x", Sequence{NewString(x)}))
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]string{"c1": "2", "c3": "2", "c14": "1", "c15": "0"}[x]
		if got := ItemString(v[0]); got != want {
			t.Errorf("count for %s = %s, want %s", x, got, want)
		}
	}
	if loads != 1 {
		t.Errorf("document loaded %d times, want 1", loads)
	}
}

// TestDescendantSteps checks the rewrite of //x[p] to descendant::x[p] for
// non-positional predicates and the element index for large subtrees.
func TestDescendantSteps(t *testing.T) {
	doc := codeDoc(t)
	cl2 := doc.DocumentElement().ChildElements()
	var second *dom.Node
	for c := range cl2 {
		second = c
	}
	cases := map[string]string{
		"count(//e[@v = 'c1'])":              "4",
		"count(//e[1])":                      "2",
		"count(//k[1])":                      "40",
		"count(//k[last()])":                 "40",
		"count(//e[k = 'k2'][2])":            "2",
		"count(//e[position() < 3])":         "4",
		"count(//e[@n])":                     "40",
		"count(//x:e)":                       "2",
		"count(//*:e)":                       "44",
		"string-join(//e[@n = '7']/@v, ',')": "c7,c7",
	}
	sc := &StaticContext{Namespaces: map[string]string{"x": "urn:x"}}
	for src, want := range cases {
		e, err := Compile(src, sc)
		if err != nil {
			t.Fatalf("%s: %v", src, err)
		}
		v, err := e.Eval(NewContext(doc, nil))
		if err != nil {
			t.Fatalf("%s: %v", src, err)
		}
		if got := ItemString(v[0]); got != want {
			t.Errorf("%s = %s, want %s", src, got, want)
		}
	}
	// the index (large subtree) and the walk (small subtree) agree
	for _, n := range []*dom.Node{doc, second, second.FirstChildElement()} {
		for _, src := range []string{"descendant::k", "descendant-or-self::e", "descendant::e/descendant::k"} {
			e, err := Compile(src, sc)
			if err != nil {
				t.Fatal(err)
			}
			star, err := Compile(strings.ReplaceAll(strings.ReplaceAll(src, "::k", "::*[local-name() = 'k']"), "::e", "::*[local-name() = 'e' and namespace-uri() = '']"), sc)
			if err != nil {
				t.Fatal(err)
			}
			got, err1 := e.Eval(NewContext(n, nil))
			want, err2 := star.Eval(NewContext(n, nil))
			if err1 != nil || err2 != nil || len(got) != len(want) {
				t.Fatalf("%s from %s: %d nodes, want %d (%v %v)", src, n.Name(), len(got), len(want), err1, err2)
			}
			for i := range got {
				if got[i] != want[i] {
					t.Fatalf("%s from %s: node %d differs", src, n.Name(), i)
				}
			}
		}
	}
}

// TestPatternAncestorPredicates checks that the predicates of ancestor
// steps are kept only where they cannot depend on the matched node.
func TestPatternAncestorPredicates(t *testing.T) {
	_, lines := testLines(t)
	cases := []struct {
		pat       string
		cacheable bool
	}{
		{"rsm:Invoice[ram:ID]/ram:Line/ram:Qty", true},
		{"rsm:Invoice[ram:ID = $id]/ram:Line/ram:Qty", true},
		{"rsm:Invoice[ram:Line[ram:Qty = current()]]/ram:Line/ram:Qty", false},
	}
	for _, c := range cases {
		p, err := CompilePattern(c.pat, analyzeSC)
		if err != nil {
			t.Fatal(err)
		}
		if got := p.alts[0].steps[0].cacheable; got != c.cacheable {
			t.Errorf("%s: cacheable = %v, want %v", c.pat, got, c.cacheable)
		}
		dyn := &Dynamic{Global: func(key string) (Sequence, error) { return Sequence{NewString("DE123456789")}, nil }}
		for range 2 {
			for _, l := range lines {
				var q *dom.Node
				for c := range l.ChildElements() {
					q = c // ram:Qty
				}
				ok, err := p.Matches(NewContext(q, dyn), q)
				if err != nil {
					t.Fatal(err)
				}
				fresh := &Dynamic{Global: dyn.Global}
				want, _ := p.Matches(NewContext(q, fresh), q)
				if ok != want {
					t.Errorf("%s on %s: %v, want %v", c.pat, ItemString(q), ok, want)
				}
			}
		}
	}
}
