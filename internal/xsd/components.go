package xsd

import (
	"strings"
)

// typeDef is a *simpleType or a *complexType.
type typeDef interface {
	typeName() qname
}

func (t *simpleType) typeName() qname  { return t.name }
func (t *complexType) typeName() qname { return t.name }

// contentType is the {content type} variety of a complex type.
type contentType uint8

const (
	ctEmpty contentType = iota
	ctSimple
	ctElementOnly
	ctMixed
)

func (c contentType) String() string {
	switch c {
	case ctSimple:
		return "simple"
	case ctElementOnly:
		return "element-only"
	case ctMixed:
		return "mixed"
	}
	return "empty"
}

// complexType is a complex type definition.
type complexType struct {
	name     qname
	base     typeDef
	method   derivSet // derivExtension or derivRestriction
	abstract bool
	block    derivSet
	final    derivSet
	content  contentType
	simple   *simpleType // the simple type of simple content
	particle *particle   // nil for empty content (and text-only mixed content)
	attrs    []*attrUse
	attrMap  map[qname]*attrUse
	attrWild *wildcard
	model    *contentModel

	decl  *schemaElem
	state resolveState
	// mixedSet records an explicit mixed attribute of the definition.
	mixed bool
}

// displayName names the type in messages.
func (t *complexType) displayName() string {
	if t.name.local == "" {
		return "local complex type"
	}
	return t.name.String()
}

// vcKind is the kind of a value constraint.
type vcKind uint8

const (
	vcNone vcKind = iota
	vcDefault
	vcFixed
)

// valueConstraint is a default or fixed value.
type valueConstraint struct {
	kind vcKind
	lex  string
	val  value
}

// elementDecl is an element declaration.
type elementDecl struct {
	name     qname
	typ      typeDef
	nillable bool
	abstract bool
	vc       valueConstraint
	block    derivSet
	global   bool

	decl  *schemaElem
	state resolveState
}

// attributeDecl is an attribute declaration.
type attributeDecl struct {
	name   qname
	typ    *simpleType
	vc     valueConstraint
	global bool

	decl  *schemaElem
	state resolveState
}

// attrUse is an attribute use of a complex type.
type attrUse struct {
	decl     *attributeDecl
	required bool
	vc       valueConstraint // the use's own constraint, else the declaration's
}

func (u *attrUse) constraint() valueConstraint {
	if u.vc.kind != vcNone {
		return u.vc
	}
	return u.decl.vc
}

// processMode is the processContents of a wildcard.
type processMode uint8

const (
	pcStrict processMode = iota
	pcLax
	pcSkip
)

// nsMode is the kind of namespace constraint of a wildcard.
type nsMode uint8

const (
	nsAny   nsMode = iota // ##any
	nsNot                 // not(ns) and not absent: ##other
	nsSet                 // an explicit set; "" stands for absent (##local)
	nsEmpty               // no namespace at all (empty intersection)
)

// wildcard is an element or attribute wildcard.
type wildcard struct {
	mode    nsMode
	ns      []string // nsSet: the namespaces; nsNot: the one excluded namespace
	process processMode
}

func (w *wildcard) allows(ns string) bool {
	switch w.mode {
	case nsAny:
		return true
	case nsNot:
		return ns != "" && ns != w.ns[0]
	case nsSet:
		for _, n := range w.ns {
			if n == ns {
				return true
			}
		}
	}
	return false
}

func (w *wildcard) String() string {
	switch w.mode {
	case nsAny:
		return "##any"
	case nsNot:
		return "##other{" + w.ns[0] + "}*"
	case nsSet:
		parts := make([]string, len(w.ns))
		for i, n := range w.ns {
			if n == "" {
				parts[i] = "##local"
			} else {
				parts[i] = "{" + n + "}*"
			}
		}
		return strings.Join(parts, " | ")
	}
	return "##none"
}

// intersect returns the intersection of two attribute wildcards (XML
// Schema 1.0 Part 1 3.10.6, Attribute Wildcard Intersection). The process
// contents of w is kept.
func (w *wildcard) intersect(o *wildcard) *wildcard {
	res := &wildcard{process: w.process}
	switch {
	case w.mode == nsAny:
		res.mode, res.ns = o.mode, o.ns
	case o.mode == nsAny:
		res.mode, res.ns = w.mode, w.ns
	case w.mode == nsNot && o.mode == nsNot:
		if w.ns[0] == o.ns[0] {
			res.mode, res.ns = nsNot, w.ns
		} else {
			res.mode, res.ns = nsSet, nil
			// not(a) ∩ not(b) is not expressible in 1.0; libxml2 and the
			// spec treat it as an error; keep the stricter of both.
			res.mode, res.ns = nsNot, w.ns
		}
	default:
		var set []string
		cand := w
		other := o
		if w.mode != nsSet {
			cand, other = o, w
		}
		for _, n := range cand.ns {
			if other.allows(n) {
				set = append(set, n)
			}
		}
		res.mode, res.ns = nsSet, set
		if len(set) == 0 {
			res.mode = nsEmpty
		}
	}
	return res
}

// union returns the union of two attribute wildcards (Attribute Wildcard
// Union), keeping the process contents of w.
func (w *wildcard) union(o *wildcard) *wildcard {
	res := &wildcard{process: w.process}
	switch {
	case w.mode == nsAny || o.mode == nsAny:
		res.mode = nsAny
	case w.mode == nsEmpty:
		res.mode, res.ns = o.mode, o.ns
	case o.mode == nsEmpty:
		res.mode, res.ns = w.mode, w.ns
	case w.mode == nsSet && o.mode == nsSet:
		set := append([]string(nil), w.ns...)
		for _, n := range o.ns {
			if !o.containsNS(set, n) {
				set = append(set, n)
			}
		}
		res.mode, res.ns = nsSet, set
	case w.mode == nsNot && o.mode == nsNot:
		if w.ns[0] == o.ns[0] {
			res.mode, res.ns = nsNot, w.ns
		} else {
			res.mode = nsAny // not(a) ∪ not(b) = not(absent), approximated
		}
	default:
		not, set := w, o
		if w.mode == nsSet {
			not, set = o, w
		}
		if o.containsNS(set.ns, not.ns[0]) {
			res.mode = nsAny
		} else {
			res.mode, res.ns = nsNot, not.ns
		}
	}
	return res
}

func (*wildcard) containsNS(set []string, ns string) bool {
	for _, n := range set {
		if n == ns {
			return true
		}
	}
	return false
}

// termKind is the kind of a particle's term.
type termKind uint8

const (
	termElement termKind = iota
	termWildcard
	termSequence
	termChoice
	termAll
)

// particle is a particle of a content model.
type particle struct {
	min, max int // max is unbounded for maxOccurs="unbounded"
	kind     termKind
	elem     *elementDecl
	wild     *wildcard
	children []*particle
}

// emptiable reports whether the particle can match no element.
func (p *particle) emptiable() bool {
	if p.min == 0 {
		return true
	}
	switch p.kind {
	case termSequence, termAll:
		for _, c := range p.children {
			if !c.emptiable() {
				return false
			}
		}
		return true
	case termChoice:
		for _, c := range p.children {
			if c.emptiable() {
				return true
			}
		}
		return len(p.children) == 0
	}
	return false
}

// anyType is the ur-type definition.
var anyType = func() *complexType {
	w := &wildcard{mode: nsAny, process: pcLax}
	return &complexType{
		name:     qname{xsdNS, "anyType"},
		content:  ctMixed,
		particle: &particle{min: 1, max: 1, kind: termSequence, children: []*particle{{min: 0, max: unbounded, kind: termWildcard, wild: w}}},
		attrWild: &wildcard{mode: nsAny, process: pcLax},
		attrMap:  map[qname]*attrUse{},
		state:    resolved,
	}
}()

// baseOf returns the base type definition of t and the derivation method.
func baseOf(t typeDef) (typeDef, derivSet) {
	switch t := t.(type) {
	case *simpleType:
		if t == anySimpleType {
			return anyType, derivRestriction
		}
		return t.base, derivRestriction
	case *complexType:
		if t == anyType {
			return nil, 0
		}
		return t.base, t.method
	}
	return nil, 0
}

// derivedFrom reports whether d is b or validly derived from it, without
// passing a derivation method in block (Type Derivation OK, XML Schema 1.0
// Part 1 3.4.6 and 3.14.6).
func derivedFrom(d, b typeDef, block derivSet) bool {
	if d == b {
		return true
	}
	if bs, ok := b.(*simpleType); ok && bs.variety == union {
		if ds, ok := d.(*simpleType); ok {
			for _, m := range bs.members {
				if derivedFrom(ds, m, block) {
					return true
				}
			}
		}
	}
	for t := d; t != nil; {
		base, method := baseOf(t)
		if base == nil {
			return false
		}
		if method&block != 0 {
			return false
		}
		if base == b {
			return true
		}
		t = base
	}
	return false
}
