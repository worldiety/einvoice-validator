package pdf

import (
	"github.com/worldiety/einvoice-validator/internal/report"
)

// Page is a page of the document with its inheritable attributes
// resolved.
type Page struct {
	// Number is the 1-based page number.
	Number int
	// Ref is the page object; it is the zero Ref for direct page
	// dictionaries.
	Ref  Ref
	Dict Dict
	// Resources, MediaBox, CropBox and Rotate are taken from the page or
	// inherited from its ancestors. Resources is nil if neither defines
	// it.
	Resources Dict
	MediaBox  Array
	CropBox   Array
	Rotate    int64
	// InheritedResources reports that the resources are inherited from
	// an ancestor of the page.
	InheritedResources bool
}

// Location returns a location string for findings, e.g. "page 3 (12 0 R)".
func (p *Page) Location() string {
	if p.Ref.IsZero() {
		return "page " + itoa(p.Number)
	}
	return "page " + itoa(p.Number) + " (" + p.Ref.String() + ")"
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

// Pages returns the pages of the document in order. Loops in the page tree
// are cut and reported as findings.
func (d *Document) Pages() []*Page {
	var pages []*Page
	visited := map[Ref]bool{}
	type inherited struct {
		resources Object
		mediaBox  Object
		cropBox   Object
		rotate    Object
		fromAnc   bool
	}
	var walk func(node Object, inh inherited, depth int)
	walk = func(node Object, inh inherited, depth int) {
		if len(pages) >= d.limits.MaxPages {
			d.problem(report.Warning, "PDF-LIMIT", -1, "more than %d pages", d.limits.MaxPages)
			return
		}
		if depth > d.limits.MaxTreeDepth {
			d.problem(report.Warning, "PDF-LIMIT", -1, "page tree deeper than %d levels", d.limits.MaxTreeDepth)
			return
		}
		ref, isRef := node.(Ref)
		if isRef {
			if visited[ref] {
				d.problem(report.Error, "PDF-PAGES", -1, "loop in the page tree at %s", ref)
				return
			}
			visited[ref] = true
		}
		dict, ok := d.Resolve(node).(Dict)
		if !ok {
			return
		}
		next := inh
		if v, ok := dict["Resources"]; ok {
			next.resources = v
			next.fromAnc = false
		}
		if v, ok := dict["MediaBox"]; ok {
			next.mediaBox = v
		}
		if v, ok := dict["CropBox"]; ok {
			next.cropBox = v
		}
		if v, ok := dict["Rotate"]; ok {
			next.rotate = v
		}
		typ, _ := d.Resolve(dict.Get("Type")).(Name)
		kids, hasKids := d.Resolve(dict.Get("Kids")).(Array)
		if typ == "Pages" || (typ != "Page" && hasKids) {
			anc := next
			if anc.resources != nil {
				anc.fromAnc = true
			}
			for _, k := range kids {
				walk(k, anc, depth+1)
			}
			return
		}
		p := &Page{Number: len(pages) + 1, Dict: dict, InheritedResources: next.fromAnc}
		if isRef {
			p.Ref = ref
		}
		p.Resources, _ = d.Resolve(next.resources).(Dict)
		p.MediaBox, _ = d.Resolve(next.mediaBox).(Array)
		p.CropBox, _ = d.Resolve(next.cropBox).(Array)
		if r, ok := AsInt(d.Resolve(next.rotate)); ok {
			p.Rotate = r
		}
		pages = append(pages, p)
	}
	cat := d.Catalog()
	walk(cat.Get("Pages"), inherited{}, 0)
	return pages
}
