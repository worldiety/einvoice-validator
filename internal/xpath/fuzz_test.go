package xpath

import (
	"testing"

	"github.com/worldiety/einvoice-validator/internal/dom"
)

func FuzzCompileEval(f *testing.F) {
	for _, s := range []string{
		`count(//ram:Line[ram:Qty castable as xs:integer]) > 1`,
		`for $i in 1 to 3 return $i * 2.5`,
		`if (a) then substring('abc', 0, 2) else round(1.5e0)`,
		`(1, 'a', xs:date('2024-01-01'))[2]`,
		`string-join(tokenize('a,b', ','), '-')`,
	} {
		f.Add(s)
	}
	doc, err := dom.Parse([]byte(testDoc), dom.ParseOptions{})
	if err != nil {
		f.Fatal(err)
	}
	sc := &StaticContext{Namespaces: map[string]string{"rsm": "urn:rsm", "ram": "urn:ram"}}
	f.Fuzz(func(t *testing.T, src string) {
		e, err := Compile(src, sc)
		if err != nil {
			return
		}
		_, _ = e.Eval(NewContext(doc, nil))
	})
}
