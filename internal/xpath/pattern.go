package xpath

import (
	"github.com/worldiety/einvoice-validator/internal/dom"
)

// Matches reports whether a sequence matches the sequence type.
func (st *SequenceType) Matches(s Sequence) bool {
	if st.empty {
		return len(s) == 0
	}
	switch st.occ {
	case 0:
		if len(s) != 1 {
			return false
		}
	case '?':
		if len(s) > 1 {
			return false
		}
	case '+':
		if len(s) == 0 {
			return false
		}
	}
	for _, it := range s {
		if !st.matchesItem(it) {
			return false
		}
	}
	return true
}

func (st *SequenceType) matchesItem(it Item) bool {
	switch {
	case st.isAtm:
		a, ok := it.(Atomic)
		return ok && a.Type().DerivesFrom(st.atom)
	case st.node != nil:
		n, ok := it.(*dom.Node)
		if !ok {
			return false
		}
		principal := dom.ElementNode
		if st.node.kind == testAttribute {
			principal = dom.AttributeNode
		}
		return st.node.matches(n, principal)
	}
	return true // item()
}

// Occurrence returns the occurrence indicator (0, '?', '*' or '+').
func (st *SequenceType) Occurrence() byte { return st.occ }

// AtomicType returns the atomic item type, if the type is atomic.
func (st *SequenceType) AtomicType() (Type, bool) { return st.atom, st.isAtm }

// IsEmpty reports whether the type is empty-sequence().
func (st *SequenceType) IsEmpty() bool { return st.empty }

// Convert applies the function conversion rules of XPath 2.0 to a value
// passed as a parameter or returned from a function of this type.
func (st *SequenceType) Convert(s Sequence) (Sequence, error) {
	if st.isAtm {
		res := make(Sequence, 0, len(s))
		for _, it := range s {
			a := Atomize(it)
			t := a.Type()
			switch {
			case t.DerivesFrom(st.atom):
			case t == TUntypedAtomic:
				c, err := Cast(a, st.atom)
				if err != nil {
					return nil, err
				}
				a = c
			case st.atom == TDouble && (t.DerivesFrom(TDecimal) || t == TFloat):
				c, _ := Cast(a, TDouble)
				a = c
			case st.atom == TFloat && t.DerivesFrom(TDecimal):
				c, _ := Cast(a, TFloat)
				a = c
			case st.atom == TString && t == TAnyURI:
				a = NewString(a.String())
			default:
				return nil, errorf("XPTY0004", "required item type is %s, supplied value has type %s", st.atom, t)
			}
			res = append(res, a)
		}
		s = res
	}
	if !st.Matches(s) {
		return nil, errorf("XPTY0004", "supplied value of %d item(s) does not match the required type", len(s))
	}
	return s, nil
}

// Pattern is a compiled XSLT match pattern: a union of path patterns.
type Pattern struct {
	src  string
	alts []*pathPattern
}

// String returns the source of the pattern.
func (p *Pattern) String() string { return p.src }

// Alternatives returns the number of union alternatives.
func (p *Pattern) Alternatives() int { return len(p.alts) }

// Alternative returns a pattern consisting of the i-th alternative only.
func (p *Pattern) Alternative(i int) *Pattern {
	return &Pattern{src: p.src, alts: []*pathPattern{p.alts[i]}}
}

// DefaultPriority returns the default priority of a pattern with a single
// alternative, as defined by XSLT 2.0.
func (p *Pattern) DefaultPriority() float64 {
	if len(p.alts) != 1 {
		return 0.5
	}
	pp := p.alts[0]
	if pp.root || pp.rootFunc || pp.head != nil || len(pp.steps) != 1 {
		return 0.5
	}
	s := pp.steps[0]
	if len(s.preds) > 0 {
		return 0.5
	}
	t := s.test
	switch t.kind {
	case testName:
		switch {
		case t.anyNS && t.anyLocal:
			return -0.5
		case t.anyNS || t.anyLocal:
			return -0.25
		}
		return 0
	case testPI:
		if t.hasName {
			return 0
		}
		return -0.5
	case testElement, testAttribute:
		if t.anyNS && t.anyLocal {
			return -0.5
		}
		return 0
	case testDocument:
		if t.inner != nil {
			return 0
		}
		return -0.5
	}
	return -0.5
}

type patternStep struct {
	axis  axis // axChild or axAttribute
	test  *nodeTest
	preds []expr
	// alone tells that the predicates use neither the context position
	// nor the size, so that they can be evaluated for the node alone
	// instead of for all its siblings that pass the node test.
	alone bool
	// descendant: the previous step may be any ancestor ("//")
	descendant bool
	// cacheable tells that the predicates depend on the node, its siblings
	// and variables only (no current(), no stylesheet functions), so that
	// their result for an ancestor of the matched node can be kept.
	cacheable bool
}

type pathPattern struct {
	root     bool // starts with "/"
	rootFunc bool // root()
	// head is a parenthesized pattern with predicates the path starts with
	// (XSLT 3.0), as in "(/a | /b)[$p]/c".
	head      *Pattern
	headPreds []expr
	steps     []patternStep
}

func (pp *pathPattern) matchHead(c *Context, n *dom.Node) (bool, error) {
	ok, err := pp.head.Matches(c, n)
	if err != nil || !ok {
		return false, err
	}
	if len(pp.headPreds) == 0 {
		return true, nil
	}
	return evalPatternPreds(c, []*dom.Node{n}, n, pp.headPreds)
}

// Matches reports whether the node matches the pattern.
func (p *Pattern) Matches(c *Context, n *dom.Node) (bool, error) {
	for _, a := range p.alts {
		ok, err := a.matches(c, n)
		if err != nil || ok {
			return ok, err
		}
	}
	return false, nil
}

func (pp *pathPattern) matches(c *Context, n *dom.Node) (bool, error) {
	if len(pp.steps) == 0 {
		if pp.head != nil {
			return pp.matchHead(c, n)
		}
		if pp.rootFunc {
			return n.Parent() == nil, nil
		}
		return pp.root && n.Kind() == dom.DocumentNode, nil
	}
	return pp.matchFrom(c, n, len(pp.steps)-1)
}

type patternPredKey struct {
	step *patternStep
	node *dom.Node
}

func (pp *pathPattern) matchFrom(c *Context, n *dom.Node, i int) (bool, error) {
	s := &pp.steps[i]
	principal := dom.ElementNode
	if s.axis == axAttribute {
		principal = dom.AttributeNode
		if n.Kind() != dom.AttributeNode {
			return false, nil
		}
	} else if n.Kind() == dom.AttributeNode || n.Kind() == dom.NamespaceNode {
		return false, nil
	} else if n.Kind() == dom.DocumentNode && s.test.kind != testDocument {
		return false, nil
	}
	if !s.test.matches(n, principal) {
		return false, nil
	}
	parent := n.Parent()
	if len(s.preds) > 0 {
		// Patterns like a[b]/c/d test the predicates of an ancestor step
		// for every matched node; for a with many children, evaluating
		// them each time would make matching quadratic.
		// (without local variables, which xsl:number and grouping patterns
		// may use, variable references are global and constant)
		cache := s.cacheable && i < len(pp.steps)-1 && c.vars == nil
		key := patternPredKey{s, n}
		ok, hit := c.Dyn.patternPreds[key]
		if !cache || !hit {
			var err error
			if parent == nil || s.alone {
				// a parentless node or predicates that do not depend on the
				// position: evaluate the predicates as a singleton
				ok, err = evalPatternPreds(c, []*dom.Node{n}, n, s.preds)
			} else {
				cands := axisNodes(parent, s.axis, s.test, nil)
				ok, err = evalPatternPreds(c, cands, n, s.preds)
			}
			if err != nil {
				return false, err
			}
			if cache {
				if c.Dyn.patternPreds == nil {
					c.Dyn.patternPreds = map[patternPredKey]bool{}
				}
				c.Dyn.patternPreds[key] = ok
			}
		}
		if !ok {
			return false, nil
		}
	}
	if i == 0 {
		switch {
		case pp.head != nil:
			if !s.descendant {
				if parent == nil {
					return false, nil
				}
				return pp.matchHead(c, parent)
			}
			for a := parent; a != nil; a = a.Parent() {
				ok, err := pp.matchHead(c, a)
				if err != nil || ok {
					return ok, err
				}
			}
			return false, nil
		case pp.root:
			if s.descendant {
				for a := parent; a != nil; a = a.Parent() {
					if a.Kind() == dom.DocumentNode {
						return true, nil
					}
				}
				return false, nil
			}
			return parent != nil && parent.Kind() == dom.DocumentNode, nil
		case pp.rootFunc:
			if s.descendant {
				return parent != nil, nil
			}
			return parent != nil && parent.Parent() == nil, nil
		}
		return true, nil
	}
	if parent == nil {
		return false, nil
	}
	if !s.descendant {
		return pp.matchFrom(c, parent, i-1)
	}
	for a := parent; a != nil; a = a.Parent() {
		ok, err := pp.matchFrom(c, a, i-1)
		if err != nil || ok {
			return ok, err
		}
	}
	return false, nil
}

// evalPatternPreds applies the predicates to the candidate list and reports
// whether n survives.
func evalPatternPreds(c *Context, cands []*dom.Node, n *dom.Node, preds []expr) (bool, error) {
	for _, p := range preds {
		var err error
		cands, err = filterNodes(c, cands, p)
		if err != nil {
			return false, err
		}
	}
	for _, x := range cands {
		if x == n {
			return true, nil
		}
	}
	return false, nil
}

// parsePattern parses Pattern ::= PathPattern ("|" PathPattern)*.
func (p *parser) parsePattern() (*Pattern, error) {
	pat := &Pattern{}
	for {
		pp, err := p.parsePathPattern()
		if err != nil {
			return nil, err
		}
		pat.alts = append(pat.alts, pp)
		if !p.isSym("|") && !p.isName("union") {
			break
		}
		p.pos++
	}
	return pat, nil
}

func (p *parser) parsePathPattern() (*pathPattern, error) {
	pp := &pathPattern{}
	descendant := false
	switch {
	case p.isSym("/"):
		p.pos++
		pp.root = true
		if !p.startsStep() {
			return pp, nil
		}
	case p.isSym("//"):
		p.pos++
		pp.root = true
		descendant = true
	case p.isSym("("):
		p.pos++
		inner, err := p.parsePattern()
		if err != nil {
			return nil, err
		}
		if err := p.expectSym(")"); err != nil {
			return nil, err
		}
		pp.head = inner
		for p.isSym("[") {
			pred, err := p.parsePredicate()
			if err != nil {
				return nil, err
			}
			pp.headPreds = append(pp.headPreds, pred)
		}
		switch {
		case p.isSym("/"):
			p.pos++
		case p.isSym("//"):
			p.pos++
			descendant = true
		default:
			return pp, nil
		}
	case p.isName("root") && p.peekN(1).kind == tSym && p.peekN(1).val == "(" && p.peekN(2).kind == tSym && p.peekN(2).val == ")":
		p.pos += 3
		pp.rootFunc = true
		switch {
		case p.isSym("/"):
			p.pos++
		case p.isSym("//"):
			p.pos++
			descendant = true
		default:
			return pp, nil
		}
	}
	for {
		s, err := p.parsePatternStep()
		if err != nil {
			return nil, err
		}
		s.descendant = descendant
		pp.steps = append(pp.steps, s)
		switch {
		case p.isSym("/"):
			p.pos++
			descendant = false
		case p.isSym("//"):
			p.pos++
			descendant = true
		default:
			return pp, nil
		}
	}
}

func (p *parser) parsePatternStep() (patternStep, error) {
	ax := axChild
	t := p.peek()
	switch {
	case t.kind == tSym && t.val == "@":
		p.pos++
		ax = axAttribute
	case t.kind == tName && p.peekN(1).kind == tSym && p.peekN(1).val == "::":
		switch t.val {
		case "child":
		case "attribute":
			ax = axAttribute
		default:
			return patternStep{}, errorf("XTSE0340", "axis %s is not allowed in a pattern %q", t.val, p.src)
		}
		p.pos += 2
	}
	test, err := p.parseNodeTest(ax)
	if err != nil {
		return patternStep{}, err
	}
	if ax == axChild && test.kind == testAttribute {
		ax = axAttribute
	}
	s := patternStep{axis: ax, test: test}
	for p.isSym("[") {
		pred, err := p.parsePredicate()
		if err != nil {
			return patternStep{}, err
		}
		s.preds = append(s.preds, pred)
	}
	s.alone = true
	s.cacheable = true
	for _, pred := range s.preds {
		if !positionFree(pred) || mayBeNumeric(pred) {
			s.alone = false
		}
		if !patternFree(pred) {
			s.cacheable = false
		}
	}
	return s, nil
}

// RequiredLocalName returns the local name a node must have to match a
// pattern with a single alternative, or "" if the pattern does not
// constrain it. It allows indexing template rules by name.
func (p *Pattern) RequiredLocalName() string {
	if len(p.alts) != 1 {
		return ""
	}
	pp := p.alts[0]
	if len(pp.steps) == 0 {
		return ""
	}
	t := pp.steps[len(pp.steps)-1].test
	switch t.kind {
	case testName, testElement, testAttribute:
		if !t.anyLocal {
			return t.local
		}
	}
	return ""
}
