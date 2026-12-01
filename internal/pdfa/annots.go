package pdfa

import (
	"fmt"
	"slices"
	"strings"

	"github.com/worldiety/einvoice-validator/internal/pdf"
)

var allowedAnnotations = map[pdf.Name]bool{
	"Text": true, "Link": true, "FreeText": true, "Line": true, "Square": true, "Circle": true, "Polygon": true,
	"PolyLine": true, "Highlight": true, "Underline": true, "Squiggly": true, "StrikeOut": true, "Stamp": true,
	"Caret": true, "Ink": true, "Popup": true, "FileAttachment": true, "Widget": true, "PrinterMark": true,
	"TrapNet": true, "Watermark": true, "Redact": true,
}

// checkAnnotations checks the annotations of a page (6.3, 6.4.1-1,
// 6.5.1) and scans their appearance streams.
func (c *checker) checkAnnotations(p *pdf.Page, s *contentScan) {
	for i, a := range c.array(p.Dict.Get("Annots")) {
		d := c.dict(a)
		if d == nil {
			continue
		}
		l := loc(a, fmt.Sprintf("%s, annotation %d", p.Location(), i+1))
		sub := c.name(d.Get("Subtype"))
		if !allowedAnnotations[sub] {
			c.fail("6.3.1-1", l, "annotation type %s", pdf.Format(d.Get("Subtype")))
		}
		flagsObj := c.resolve(d.Get("F"))
		if pdf.IsNull(flagsObj) {
			if sub != "Popup" {
				c.fail("6.3.2-1", l, "")
			}
		} else {
			f, _ := pdf.AsInt(flagsObj)
			if f&1 != 0 || f&2 != 0 || f&4 == 0 || f&32 != 0 || f&256 != 0 {
				c.fail("6.3.2-2", l, "flags %d", f)
			}
		}
		ap := c.dict(d.Get("AP"))
		if ap == nil {
			rect := c.array(d.Get("Rect"))
			zero := false
			if len(rect) == 4 {
				var v [4]float64
				for j := range 4 {
					v[j], _ = pdf.AsNumber(c.resolve(rect[j]))
				}
				zero = v[0] == v[2] && v[1] == v[3]
			}
			if !zero && sub != "Popup" && sub != "Link" {
				c.fail("6.3.3-1", l, "")
			}
		} else {
			keys := ap.Keys()
			if !slices.Equal(keys, []pdf.Name{"N"}) {
				names := make([]string, len(keys))
				for j, k := range keys {
					names[j] = string(k)
				}
				c.fail("6.3.3-2", l, "appearance keys %s", strings.Join(names, ", "))
			}
			if n, ok := ap["N"]; ok && slices.Equal(keys, []pdf.Name{"N"}) {
				btn := sub == "Widget" && c.fieldType(d) == "Btn"
				switch nv := c.resolve(n).(type) {
				case *pdf.Stream:
					if btn {
						c.fail("6.3.3-3", l, "the normal appearance is a stream")
					}
				case pdf.Dict:
					if !btn {
						c.fail("6.3.3-4", l, "the normal appearance is a dictionary")
					} else {
						hasStream := false
						for _, v := range nv {
							if c.stream(v) != nil {
								hasStream = true
							}
						}
						if !hasStream {
							c.fail("6.3.3-3", l, "the appearance subdictionary has no appearance streams")
						}
					}
				default:
					if btn {
						c.fail("6.3.3-3", l, "")
					} else {
						c.fail("6.3.3-4", l, "")
					}
				}
			}
		}
		if sub == "Widget" && (d.Has("A") || d.Has("AA")) {
			c.fail("6.4.1-1", l, "")
		}
		if act := d.Get("A"); act != nil {
			c.checkAction(act, l)
		}
		if aa := c.dict(d.Get("AA")); aa != nil && sub != "Widget" {
			for _, k := range aa.Keys() {
				c.checkAction(aa[k], l)
			}
		}
		// appearance streams; their transparency counts for the page
		// (GFPDAnnot.isContainsTransparency)
		for _, k := range ap.Keys() {
			switch av := c.resolve(ap[k]).(type) {
			case *pdf.Stream:
				if s.useForm(ap[k], av, loc(ap[k], l), 0) {
					s.transparent = true
				}
			case pdf.Dict:
				for _, sk := range av.Keys() {
					if st := c.stream(av[sk]); st != nil && s.useForm(av[sk], st, loc(av[sk], l), 0) {
						s.transparent = true
					}
				}
			}
		}
	}
}

// fieldType returns the field type of a widget, inherited through Parent.
func (c *checker) fieldType(d pdf.Dict) pdf.Name {
	for range 32 {
		if d == nil {
			return ""
		}
		if ft := c.name(d.Get("FT")); ft != "" {
			return ft
		}
		d = c.dict(d.Get("Parent"))
	}
	return ""
}

// checkFields checks the interactive form fields (6.4.1-2).
func (c *checker) checkFields() {
	af := c.dict(c.doc.Catalog().Get("AcroForm"))
	if af == nil {
		return
	}
	visited := map[pdf.Ref]bool{}
	var walk func(f pdf.Object, depth int)
	walk = func(f pdf.Object, depth int) {
		if depth > 32 {
			return
		}
		if r, ok := f.(pdf.Ref); ok {
			if visited[r] {
				return
			}
			visited[r] = true
		}
		d := c.dict(f)
		if d == nil {
			return
		}
		if d.Has("AA") {
			c.fail("6.4.1-2", loc(f, "form field"), "")
		}
		if a := d.Get("A"); a != nil {
			c.checkAction(a, loc(f, "form field"))
		}
		for _, k := range c.array(d.Get("Kids")) {
			walk(k, depth+1)
		}
	}
	for _, f := range c.array(af.Get("Fields")) {
		walk(f, 0)
	}
}
