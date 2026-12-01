package dom

import "testing"

func FuzzParse(f *testing.F) {
	for _, s := range []string{
		`<a/>`,
		`<?xml version="1.0" encoding="ISO-8859-1"?><a x="1"><b>t</b><!--c--><?p d?></a>`,
		`<p:a xmlns:p="u" xmlns="d"><b p:x="1"/></p:a>`,
		"\xff\xfe<\x00a\x00/\x00>\x00",
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		doc, err := Parse(data, ParseOptions{MaxDepth: 64})
		if err != nil {
			return
		}
		for n := range doc.Descendants() {
			_ = n.StringValue()
			if n.Kind() == ElementNode {
				_ = n.InScopeNamespaces()
			}
		}
	})
}
