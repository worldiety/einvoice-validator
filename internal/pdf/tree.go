package pdf

import (
	"iter"

	"github.com/worldiety/einvoice-validator/internal/report"
)

// NameTree iterates the entries of a name tree in tree order. Keys are the
// raw bytes of the string keys. Cycles, excessive depth and entry counts
// are cut off and reported as findings.
func (d *Document) NameTree(root Object) iter.Seq2[string, Object] {
	return func(yield func(string, Object) bool) {
		d.walkTree(root, "Names", func(k Object, v Object) bool {
			s, _ := d.Resolve(k).(String)
			return yield(string(s.Value), v)
		})
	}
}

// NumberTree iterates the entries of a number tree in tree order.
func (d *Document) NumberTree(root Object) iter.Seq2[int64, Object] {
	return func(yield func(int64, Object) bool) {
		d.walkTree(root, "Nums", func(k Object, v Object) bool {
			n, ok := AsInt(d.Resolve(k))
			if !ok {
				return true
			}
			return yield(n, v)
		})
	}
}

func (d *Document) walkTree(root Object, leafKey Name, fn func(k, v Object) bool) {
	visited := map[Ref]bool{}
	count := 0
	var walk func(node Object, depth int) bool
	walk = func(node Object, depth int) bool {
		if r, ok := node.(Ref); ok {
			if visited[r] {
				d.problem(report.Warning, "PDF-TREE", -1, "loop in a name or number tree at %s", r)
				return true
			}
			visited[r] = true
		}
		if depth > d.limits.MaxTreeDepth {
			d.problem(report.Warning, "PDF-LIMIT", -1, "name or number tree deeper than %d levels", d.limits.MaxTreeDepth)
			return true
		}
		dict, ok := d.Resolve(node).(Dict)
		if !ok {
			return true
		}
		if leaves, ok := d.Resolve(dict.Get(leafKey)).(Array); ok {
			for i := 0; i+1 < len(leaves); i += 2 {
				count++
				if count > d.limits.MaxTreeEntries {
					d.problem(report.Warning, "PDF-LIMIT", -1, "name or number tree with more than %d entries", d.limits.MaxTreeEntries)
					return false
				}
				if !fn(leaves[i], leaves[i+1]) {
					return false
				}
			}
		}
		if kids, ok := d.Resolve(dict.Get("Kids")).(Array); ok {
			for _, k := range kids {
				if !walk(k, depth+1) {
					return false
				}
			}
		}
		return true
	}
	walk(root, 0)
}
