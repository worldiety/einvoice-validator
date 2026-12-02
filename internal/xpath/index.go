package xpath

import (
	"fmt"
	"slices"

	"github.com/worldiety/einvoice-validator/internal/dom"
)

// Schematron rules look up values in code lists with predicates like
// document('codedb.xml')/codedb/cl[@id=8]/enumeration[@value=$code]: one
// scan of a list with up to 2,000 entries per coded element of the invoice.
// An axis step whose first predicate compares a child or attribute of the
// candidate with a value that does not depend on the candidate ("key
// predicate") is therefore evaluated without a focus per candidate, and
// from an index when the same step is applied to the same node again.

// minIndexed is the number of candidates from which a key predicate is
// answered from an index (built when the step is applied a second time to
// the same node).
const minIndexed = 16

// keyPred is a predicate key = value of an axis step, where key is a child
// element or attribute of the candidate with a name test and value does
// not depend on the focus.
type keyPred struct {
	key   *axisStep
	value expr
	// sig identifies the step and the key independently of the expression,
	// so that equal steps of different expressions share their index.
	sig string
}

// newKeyPred returns the key predicate of an axis step, or nil if its
// first predicate is none.
func newKeyPred(s *axisStep) *keyPred {
	if len(s.preds) == 0 || s.test.inner != nil {
		return nil
	}
	g, ok := s.preds[0].(*generalCmp)
	if !ok || g.op != "=" {
		return nil
	}
	for _, sides := range [][2]expr{{g.a, g.b}, {g.b, g.a}} {
		key := keyStep(sides[0])
		if key != nil && focusFree(sides[1]) {
			return &keyPred{key: key, value: sides[1], sig: fmt.Sprintf("%d %#v %d %#v", s.axis, *s.test, key.axis, *key.test)}
		}
	}
	return nil
}

// keyStep returns the step of a relative path child::name or
// attribute::name without predicates.
func keyStep(e expr) *axisStep {
	p, ok := e.(*pathExpr)
	if !ok || p.abs != 0 || p.head != nil || len(p.steps) != 1 {
		return nil
	}
	s, ok := p.steps[0].(*axisStep)
	if !ok || len(s.preds) > 0 || s.test.kind != testName || s.test.anyNS || s.test.anyLocal {
		return nil
	}
	if s.axis != axChild && s.axis != axAttribute {
		return nil
	}
	return s
}

// focusFree reports whether e can be evaluated in any focus with the same
// result: it uses neither the context item nor its position or size.
func focusFree(e expr) bool {
	switch e := e.(type) {
	case *literal, *varRef:
		return true
	case *parenExpr:
		return focusFree(e.e)
	case *seqExpr:
		for _, it := range e.items {
			if !focusFree(it) {
				return false
			}
		}
		return true
	case *funcCall:
		// XSLT current() is the same in every focus
		return e.ns == FnNamespace && e.local == "current" && len(e.args) == 0
	case *filterStep:
		// the predicates have the items of the primary as focus
		return focusFree(e.primary)
	case *pathExpr:
		return e.abs == 0 && e.head != nil && focusFree(e.head)
	}
	return false
}

type indexKey struct {
	node *dom.Node
	sig  string
}

// keyIndex maps the key values of the candidates of a step to their
// positions.
type keyIndex struct {
	nodes []*dom.Node
	pos   map[string][]int
}

// keyValues returns the string values of the key nodes of a candidate.
func (k *keyPred) keyValues(n *dom.Node, buf []string) []string {
	src := n.Children()
	if k.key.axis == axAttribute {
		src = n.Attributes()
	}
	principal := dom.ElementNode
	if k.key.axis == axAttribute {
		principal = dom.AttributeNode
	}
	for _, c := range src {
		if k.key.test.matches(c, principal) {
			buf = append(buf, c.StringValue())
		}
	}
	return buf
}

// filter applies the axis and the key predicate of s to n; ok is false if
// the value is not a sequence of strings or untyped values, which the
// general predicate evaluation handles.
func (k *keyPred) filter(c *Context, s *axisStep, n *dom.Node, buf []*dom.Node) (res []*dom.Node, ok bool, err error) {
	ik := indexKey{n, k.sig}
	idx := c.Dyn.indexes[ik]
	var nodes []*dom.Node
	if idx != nil {
		nodes = idx.nodes
	} else {
		nodes = axisNodes(n, s.axis, s.test, buf)
	}
	if len(nodes) == 0 {
		return nodes, true, nil
	}
	v, err := k.value.eval(c)
	if err != nil {
		return nil, false, err
	}
	want := make([]string, 0, len(v))
	for _, it := range v {
		a := Atomize(it)
		if a == nil || !a.Type().isStringLike() {
			return nil, false, nil
		}
		want = append(want, a.String())
	}
	if len(want) == 0 {
		return nil, true, nil
	}
	if idx == nil && len(nodes) >= minIndexed {
		if c.Dyn.indexSeen[ik] {
			idx = &keyIndex{nodes: slices.Clone(nodes), pos: map[string][]int{}}
			var vals []string
			for i, cand := range idx.nodes {
				vals = k.keyValues(cand, vals[:0])
				for j, val := range vals {
					if !slices.Contains(vals[:j], val) {
						idx.pos[val] = append(idx.pos[val], i)
					}
				}
			}
			if c.Dyn.indexes == nil {
				c.Dyn.indexes = map[indexKey]*keyIndex{}
			}
			c.Dyn.indexes[ik] = idx
			nodes = idx.nodes
		} else {
			if c.Dyn.indexSeen == nil {
				c.Dyn.indexSeen = map[indexKey]bool{}
			}
			c.Dyn.indexSeen[ik] = true
		}
	}
	if idx != nil {
		var hits []int
		for i, w := range want {
			if slices.Contains(want[:i], w) {
				continue
			}
			hits = append(hits, idx.pos[w]...)
		}
		if len(want) > 1 {
			slices.Sort(hits)
			hits = slices.Compact(hits)
		}
		res = make([]*dom.Node, len(hits))
		for i, h := range hits {
			res[i] = nodes[h]
		}
		return res, true, nil
	}
	res = nodes[:0]
	var vals []string
	for _, cand := range nodes {
		vals = k.keyValues(cand, vals[:0])
		if slices.ContainsFunc(vals, func(s string) bool { return slices.Contains(want, s) }) {
			res = append(res, cand)
		}
	}
	return res, true, nil
}
