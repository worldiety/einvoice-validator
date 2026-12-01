package pdfa

import (
	"regexp"

	"github.com/worldiety/einvoice-validator/internal/pdf"
)

var mimeRE = regexp.MustCompile(`^[-\w+\.]+/[-\w+\.]+$`)

// checkEmbeddedFiles checks file specifications and embedded files
// (6.8). File specifications are all dictionaries of type Filespec and
// the values of the EmbeddedFiles name tree.
func (c *checker) checkEmbeddedFiles() {
	type spec struct {
		obj pdf.Object
		d   pdf.Dict
	}
	var specs []spec
	seen := map[pdf.Ref]bool{}
	af := map[pdf.Ref]bool{}
	var walk func(o pdf.Object, depth int)
	walk = func(o pdf.Object, depth int) {
		if depth > 64 {
			return
		}
		switch v := o.(type) {
		case pdf.Dict:
			if a, ok := c.resolve(v.Get("AF")).(pdf.Array); ok {
				for _, e := range a {
					if r, ok := e.(pdf.Ref); ok {
						af[r] = true
					}
				}
			}
			if depth > 0 && c.name(v.Get("Type")) == "Filespec" {
				specs = append(specs, spec{obj: v, d: v})
			}
			for _, k := range v.Keys() {
				if _, isRef := v[k].(pdf.Ref); !isRef {
					walk(v[k], depth+1)
				}
			}
		case *pdf.Stream:
			walk(v.Dict, depth)
		case pdf.Array:
			for _, e := range v {
				if _, isRef := e.(pdf.Ref); !isRef {
					walk(e, depth+1)
				}
			}
		}
	}
	for ind := range c.doc.Objects() {
		d := c.dict(ind.Object)
		if d != nil && c.name(d.Get("Type")) == "Filespec" {
			if !seen[ind.Ref] {
				seen[ind.Ref] = true
				specs = append(specs, spec{obj: ind.Ref, d: d})
			}
		}
		walk(ind.Object, 0)
	}
	if names := c.dict(c.doc.Catalog().Get("Names")); names != nil {
		for _, v := range c.doc.NameTree(names.Get("EmbeddedFiles")) {
			if r, ok := v.(pdf.Ref); ok {
				if seen[r] {
					continue
				}
				seen[r] = true
			}
			if d := c.dict(v); d != nil {
				specs = append(specs, spec{obj: v, d: d})
			}
		}
	}
	for i, sp := range specs {
		l := loc(sp.obj, "file specification "+itoa(i+1))
		d := sp.d
		ef := c.dict(d.Get("EF"))
		if d.Has("EF") {
			_, hasF := c.resolve(d.Get("F")).(pdf.String)
			_, hasUF := c.resolve(d.Get("UF")).(pdf.String)
			if !hasF || !hasUF {
				c.fail("6.8-2", l, "")
			}
		}
		if _, ok := c.resolve(d.Get("AFRelationship")).(pdf.Name); !ok {
			c.fail("6.8-3", l, "")
		}
		r, isRef := sp.obj.(pdf.Ref)
		if !isRef || !af[r] {
			c.fail("6.8-4", l, "the file specification is not referenced from an AF array")
		}
		for _, k := range ef.Keys() {
			st := c.stream(ef[k])
			if st == nil {
				continue
			}
			sub, ok := c.resolve(st.Dict.Get("Subtype")).(pdf.Name)
			if !ok || !mimeRE.MatchString(string(sub)) {
				c.fail("6.8-1", loc(ef[k], l), "Subtype %s", pdf.Format(st.Dict.Get("Subtype")))
			}
		}
	}
}
