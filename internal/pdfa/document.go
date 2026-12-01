package pdfa

import (
	"github.com/worldiety/einvoice-validator/internal/pdf"
)

// checkDocument checks catalog level entries: permissions (6.1.12),
// interactive forms (6.4.1-3, 6.4.2), additional actions (6.5.2-1),
// alternate presentations (6.10-1), requirements (6.11) and optional
// content (6.9), and the actions reachable from the catalog and outlines
// (6.5.1).
func (c *checker) checkDocument() {
	cat := c.doc.Catalog()
	catLoc := loc(c.doc.Trailer().Get("Root"), "catalog")

	// 6.1.12 permissions
	perms := c.dict(cat.Get("Perms"))
	for _, k := range perms.Keys() {
		if k != "UR3" && k != "DocMDP" {
			c.fail("6.1.12-1", loc(cat.Get("Perms"), "Perms"), "key %s", k)
		}
	}
	if perms.Has("DocMDP") {
		for ind := range c.doc.Objects() {
			d := c.dict(ind.Object)
			if d == nil || !(c.name(d.Get("Type")) == "Sig" || d.Has("ByteRange")) {
				continue
			}
			for _, r := range c.array(d.Get("Reference")) {
				ref := c.dict(r)
				for _, k := range []pdf.Name{"DigestLocation", "DigestMethod", "DigestValue"} {
					if ref.Has(k) {
						c.fail("6.1.12-2", loc(r, ind.Ref.String()), "key %s", k)
					}
				}
			}
		}
	}

	// 6.4 interactive forms
	if af := c.dict(cat.Get("AcroForm")); af != nil {
		if b, _ := pdf.AsBool(c.resolve(af.Get("NeedAppearances"))); b {
			c.fail("6.4.1-3", loc(cat.Get("AcroForm"), "AcroForm"), "")
		}
		if af.Has("XFA") {
			c.fail("6.4.2-1", loc(cat.Get("AcroForm"), "AcroForm"), "")
		}
	}
	if b, _ := pdf.AsBool(c.resolve(cat.Get("NeedsRendering"))); b {
		c.fail("6.4.2-2", catLoc, "")
	}
	if cat.Has("AA") {
		c.fail("6.5.2-1", catLoc, "")
	}
	if names := c.dict(cat.Get("Names")); names.Has("AlternatePresentations") {
		c.fail("6.10-1", catLoc, "")
	}
	if cat.Has("Requirements") {
		c.fail("6.11-1", catLoc, "")
	}

	// actions
	if oa := cat.Get("OpenAction"); c.dict(oa) != nil {
		c.checkAction(oa, loc(oa, "OpenAction"))
	}
	c.checkOutlines(c.dict(cat.Get("Outlines")))

	c.checkOptionalContent(c.dict(cat.Get("OCProperties")))
}

func (c *checker) checkOutlines(root pdf.Dict) {
	if root == nil {
		return
	}
	visited := map[pdf.Ref]bool{}
	var walk func(item pdf.Object, depth int)
	walk = func(item pdf.Object, depth int) {
		for n := 0; item != nil && n < 100000 && depth < 64; n++ {
			r, isRef := item.(pdf.Ref)
			if isRef {
				if visited[r] {
					return
				}
				visited[r] = true
			}
			d := c.dict(item)
			if d == nil {
				return
			}
			if a := d.Get("A"); a != nil {
				c.checkAction(a, loc(a, loc(item, "outline item")))
			}
			if first := d.Get("First"); first != nil {
				walk(first, depth+1)
			}
			item = d.Get("Next")
		}
	}
	walk(root.Get("First"), 0)
}

var allowedActions = map[pdf.Name]bool{
	"GoTo": true, "GoToR": true, "GoToE": true, "Thread": true, "URI": true, "Named": true, "SubmitForm": true,
}

var allowedNamedActions = map[pdf.Name]bool{
	"NextPage": true, "PrevPage": true, "FirstPage": true, "LastPage": true,
}

// checkAction checks an action and the actions following it via Next
// (6.5.1).
func (c *checker) checkAction(a pdf.Object, l string) {
	visited := map[pdf.Ref]bool{}
	var walk func(a pdf.Object, l string, depth int)
	walk = func(a pdf.Object, l string, depth int) {
		if depth > 64 {
			return
		}
		if r, ok := a.(pdf.Ref); ok {
			if visited[r] {
				return
			}
			visited[r] = true
		}
		d := c.dict(a)
		if d == nil {
			return
		}
		s := c.name(d.Get("S"))
		if !allowedActions[s] {
			c.fail("6.5.1-1", loc(a, l), "action type %s", s)
		}
		if s == "Named" {
			if n := c.name(d.Get("N")); !allowedNamedActions[n] {
				c.fail("6.5.1-2", loc(a, l), "named action %s", n)
			}
		}
		switch next := c.resolve(d.Get("Next")).(type) {
		case pdf.Dict:
			walk(d.Get("Next"), l, depth+1)
		case pdf.Array:
			for _, e := range next {
				walk(e, l, depth+1)
			}
		}
	}
	walk(a, l, 0)
}

// checkOptionalContent checks the optional content configurations (6.9).
func (c *checker) checkOptionalContent(oc pdf.Dict) {
	if oc == nil {
		return
	}
	var configs []pdf.Object
	if d := oc.Get("D"); d != nil {
		configs = append(configs, d)
	}
	configs = append(configs, c.array(oc.Get("Configs"))...)
	ocgs := c.array(oc.Get("OCGs"))
	names := map[string]int{}
	for _, cfgObj := range configs {
		cfg := c.dict(cfgObj)
		if cfg == nil {
			continue
		}
		name, _ := c.resolve(cfg.Get("Name")).(pdf.String)
		if len(name.Value) > 0 {
			names[string(name.Value)]++
		}
	}
	for i, cfgObj := range configs {
		cfg := c.dict(cfgObj)
		if cfg == nil {
			continue
		}
		l := loc(cfgObj, "optional content configuration "+itoa(i))
		name, _ := c.resolve(cfg.Get("Name")).(pdf.String)
		if len(name.Value) == 0 {
			c.fail("6.9-1", l, "")
		} else if names[string(name.Value)] > 1 {
			c.fail("6.9-2", l, "name %q", name.Text())
		}
		if cfg.Has("Order") {
			inOrder := map[pdf.Ref]bool{}
			var collect func(o pdf.Object, depth int)
			collect = func(o pdf.Object, depth int) {
				if depth > 32 {
					return
				}
				if r, ok := o.(pdf.Ref); ok {
					if _, isArr := c.resolve(r).(pdf.Array); !isArr {
						inOrder[r] = true
						return
					}
				}
				if a, ok := c.resolve(o).(pdf.Array); ok {
					for _, e := range a {
						collect(e, depth+1)
					}
				}
			}
			collect(cfg.Get("Order"), 0)
			var missing []string
			for _, g := range ocgs {
				if r, ok := g.(pdf.Ref); ok && !inOrder[r] {
					missing = append(missing, r.String())
				}
			}
			if len(missing) > 0 {
				c.fail("6.9-3", l, "OCGs missing in Order: %v", missing)
			}
		}
		if cfg.Has("AS") {
			c.fail("6.9-4", l, "")
		}
	}
}
