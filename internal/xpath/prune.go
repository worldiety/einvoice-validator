package xpath

import "github.com/worldiety/einvoice-validator/internal/dom"

// The functions in this file describe patterns and expressions statically,
// so that an XSLT processor can tell which subtrees a mode's template rules
// cannot match.

// Target describes nodes a pattern can match: the document node, or
// elements or attributes with a local name and, if Parent is not empty, a
// parent element with that local name. Namespaces are not considered.
type Target struct {
	Kind   dom.Kind // DocumentNode, ElementNode or AttributeNode
	Local  string
	Parent string
}

// Targets returns targets that together cover every node the pattern can
// match; ok is false if the pattern can match nodes of other kinds or of
// any name.
func (p *Pattern) Targets() (ts []Target, ok bool) {
	for _, pp := range p.alts {
		if pp.head != nil || pp.rootFunc {
			return nil, false
		}
		if len(pp.steps) == 0 {
			if !pp.root {
				return nil, false
			}
			ts = append(ts, Target{Kind: dom.DocumentNode})
			continue
		}
		last := pp.steps[len(pp.steps)-1]
		t := Target{Kind: dom.ElementNode}
		switch {
		case last.test.kind == testDocument:
			ts = append(ts, Target{Kind: dom.DocumentNode})
			continue
		case last.test.kind == testName, last.test.kind == testElement && last.axis == axChild, last.test.kind == testAttribute:
			if last.test.anyLocal {
				return nil, false
			}
			t.Local = last.test.local
		default:
			return nil, false
		}
		if last.axis == axAttribute {
			t.Kind = dom.AttributeNode
		}
		// the parent of a node is tested after the predicates of the last
		// step, which may raise errors
		if len(pp.steps) > 1 && !last.descendant && len(last.preds) == 0 {
			prev := pp.steps[len(pp.steps)-2]
			if prev.axis == axChild && (prev.test.kind == testName || prev.test.kind == testElement) && !prev.test.anyLocal {
				t.Parent = prev.test.local
			}
		}
		ts = append(ts, t)
	}
	return ts, true
}

// HasPredicates reports whether a step of the pattern has predicates.
func (p *Pattern) HasPredicates() bool {
	for _, pp := range p.alts {
		if pp.head != nil || len(pp.headPreds) > 0 {
			return true
		}
		for _, s := range pp.steps {
			if len(s.preds) > 0 {
				return true
			}
		}
	}
	return false
}

// MatchesAll reports whether the pattern matches every node of kind k,
// which is dom.TextNode or dom.AttributeNode, without evaluating
// predicates.
func (p *Pattern) MatchesAll(k dom.Kind) bool {
	for _, pp := range p.alts {
		if pp.head != nil || pp.rootFunc || pp.root || len(pp.steps) != 1 {
			continue
		}
		s := pp.steps[0]
		if len(s.preds) > 0 {
			continue
		}
		t := s.test
		switch k {
		case dom.TextNode:
			if s.axis == axChild && (t.kind == testText || t.kind == testAnyNode) {
				return true
			}
		case dom.AttributeNode:
			if s.axis != axAttribute {
				continue
			}
			switch t.kind {
			case testAnyNode:
				return true
			case testName, testAttribute:
				if t.anyNS && t.anyLocal {
					return true
				}
			}
		}
	}
	return false
}

// Downward reports whether the expression selects only nodes below the
// context node, as a union of single child, descendant or attribute steps
// without predicates; attrs tells whether attributes may be selected.
func (e *Expr) Downward() (attrs, ok bool) {
	return downward(e.root)
}

func downward(e expr) (attrs, ok bool) {
	switch e := e.(type) {
	case *parenExpr:
		return downward(e.e)
	case *setExpr:
		if e.op != "union" {
			return false, false
		}
		a1, ok1 := downward(e.a)
		a2, ok2 := downward(e.b)
		return a1 || a2, ok1 && ok2
	case *pathExpr:
		if e.abs != 0 || e.head != nil || len(e.steps) != 1 {
			return false, false
		}
		return downward(e.steps[0])
	case *axisStep:
		if len(e.preds) > 0 {
			return false, false
		}
		switch e.axis {
		case axAttribute:
			return true, true
		case axChild, axDescendant:
			return false, true
		}
	}
	return false, false
}
