package xsd

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/worldiety/einvoice-validator/internal/dom"
	"github.com/worldiety/einvoice-validator/internal/report"
)

// validator holds the state of one validation run.
type validator struct {
	s        *Schema
	findings []report.Finding
	ids      map[string]bool
	idrefs   []idref
	free     []*matcher // matchers for reuse
}

type idref struct {
	n     *dom.Node // element or attribute holding the reference
	value string
}

func (v *validator) report(n *dom.Node, rule, msg string) {
	v.findings = append(v.findings, report.Finding{
		Source:   report.SourceSchema,
		Severity: report.Error,
		RuleID:   rule,
		Message:  msg,
		Location: Location(n),
		Line:     n.Line(),
		Column:   n.Column(),
	})
}

// elemPrefix returns the "Element '{ns}local'" prefix of libxml2 messages.
func elemPrefix(n *dom.Node) string {
	return "Element '" + qname{n.NamespaceURI(), n.LocalName()}.String() + "'"
}

func (v *validator) elemError(n *dom.Node, rule, format string, args ...any) {
	v.report(n, rule, elemPrefix(n)+": "+fmt.Sprintf(format, args...))
}

func (v *validator) attrError(a *dom.Node, rule, format string, args ...any) {
	name := qname{a.NamespaceURI(), a.LocalName()}.String()
	v.report(a, rule, elemPrefix(a.Parent())+", attribute '"+name+"': "+fmt.Sprintf(format, args...))
}

// root validates the document element.
func (v *validator) root(n *dom.Node) {
	d := v.s.elements[qname{n.NamespaceURI(), n.LocalName()}]
	if d == nil {
		v.elemError(n, "cvc-elt.1.a", "No matching global declaration available for the validation root.")
		return
	}
	v.element(n, d)
}

// element validates an element against its declaration (Element Locally
// Valid (Element), cvc-elt).
func (v *validator) element(n *dom.Node, d *elementDecl) {
	if d.abstract {
		v.elemError(n, "cvc-elt.2", "The element declaration is abstract.")
	}
	t := v.xsiType(n, d.typ, d.block)
	nilled := false
	if a, ok := n.Attr(xsiNS, "nil"); ok {
		if !d.nillable {
			v.elemError(n, "cvc-elt.3.1", "The element is not 'nillable'.")
		} else if b, valid := parseBoolean(collapse(a.Value())); !valid {
			v.attrError(a, "cvc-datatype-valid.1.2.1", "'%s' is not a valid value of the atomic type 'xs:boolean'.", collapse(a.Value()))
		} else if b {
			nilled = true
			if d.vc.kind == vcFixed {
				v.elemError(n, "cvc-elt.3.2.2", "The element cannot be nil, because it has a fixed value constraint.")
			}
		}
	}
	v.typed(n, t, d, nilled)
}

// xsiType returns the type an element is validated against: the type
// named by xsi:type if valid (cvc-elt.4), else the declared type.
func (v *validator) xsiType(n *dom.Node, declared typeDef, block derivSet) typeDef {
	a, ok := n.Attr(xsiNS, "type")
	if !ok {
		return declared
	}
	lex := collapse(a.Value())
	prefix, local, valid := splitQName(lex)
	ns, found := "", false
	if valid {
		ns, found = n.LookupNamespace(prefix)
	}
	if !valid || !found {
		v.attrError(a, "cvc-elt.4.1", "The value '%s' of the xsi:type attribute is not a valid QName.", lex)
		return declared
	}
	q := qname{ns, local}
	t := v.s.lookupType(q)
	if t == nil {
		v.attrError(a, "cvc-elt.4.2", "The QName value '%s' of the xsi:type attribute does not resolve to a type definition.", q)
		return declared
	}
	if declared != nil {
		if ct, ok := declared.(*complexType); ok {
			block |= ct.block
		}
		if !derivedFrom(t, declared, block&(derivExtension|derivRestriction)) {
			v.attrError(a, "cvc-elt.4.3", "The type definition '%s', specified by xsi:type, is blocked or not validly derived from the type definition of the element declaration.", q)
			return declared
		}
	}
	return t
}

// typed validates an element against a type (Element Locally Valid
// (Type), cvc-type). d is nil for elements validated by xsi:type alone.
func (v *validator) typed(n *dom.Node, t typeDef, d *elementDecl, nilled bool) {
	switch t := t.(type) {
	case *simpleType:
		for _, a := range n.Attributes() {
			if a.NamespaceURI() == xsiNS && isXSIAttr(a.LocalName()) {
				continue
			}
			v.attrError(a, "cvc-type.3.1.1", "The attribute '%s' is not allowed.", qname{a.NamespaceURI(), a.LocalName()})
		}
		if nilled {
			v.checkNilled(n)
			return
		}
		text, hasElem := v.textContent(n)
		if hasElem {
			v.elemError(n, "cvc-type.3.1.2", "Element content is not allowed, because the type definition is simple.")
			return
		}
		v.simpleValue(n, t, text, d)
	case *complexType:
		if t.abstract {
			v.elemError(n, "cvc-type.2", "The type definition is abstract.")
		}
		v.attributes(n, t)
		if nilled {
			v.checkNilled(n)
			return
		}
		v.content(n, t, d)
	}
}

func isXSIAttr(local string) bool {
	switch local {
	case "type", "nil", "schemaLocation", "noNamespaceSchemaLocation":
		return true
	}
	return false
}

func (v *validator) checkNilled(n *dom.Node) {
	for _, c := range n.Children() {
		if c.Kind() == dom.ElementNode || c.Kind() == dom.TextNode {
			v.elemError(n, "cvc-elt.3.2.1", "The element cannot have character or element children, because xsi:nil is 'true'.")
			return
		}
	}
}

// textContent concatenates the text children and reports whether there
// are element children.
func (v *validator) textContent(n *dom.Node) (string, bool) {
	kids := n.Children()
	if len(kids) == 1 && kids[0].Kind() == dom.TextNode {
		return kids[0].Value(), false
	}
	var sb strings.Builder
	hasElem := false
	for _, c := range kids {
		switch c.Kind() {
		case dom.TextNode:
			sb.WriteString(c.Value())
		case dom.ElementNode:
			hasElem = true
		}
	}
	return sb.String(), hasElem
}

// simpleValue validates the value of an element with simple content.
func (v *validator) simpleValue(n *dom.Node, t *simpleType, text string, d *elementDecl) {
	if d != nil && d.vc.kind != vcNone && text == "" {
		// no character children (comments aside): the default or fixed
		// value applies, and it was checked when the schema was loaded
		return
	}
	val, err := t.validate(text, n)
	if err != nil {
		v.elemError(n, err.rule, "%s", err.msg)
		return
	}
	if d != nil && d.vc.kind == vcFixed && !val.equal(d.vc.val) {
		v.elemError(n, "cvc-elt.5.2.2.2.2", "The value '%s' does not match the fixed value constraint '%s'.", normalizeSpace(text, t.ws), d.vc.lex)
	}
	v.registerIDs(n, t, val)
}

// registerIDs records ID values and IDREF references of a validated value.
func (v *validator) registerIDs(n *dom.Node, t *simpleType, val value) {
	switch t.idKind {
	case idID:
		if v.ids == nil {
			v.ids = map[string]bool{}
		}
		if v.ids[val.str] {
			if n.Kind() == dom.AttributeNode {
				v.attrError(n, "cvc-id.2", "'%s' is not a valid value of the atomic type 'xs:ID': the ID is not unique.", val.str)
			} else {
				v.elemError(n, "cvc-id.2", "'%s' is not a valid value of the atomic type 'xs:ID': the ID is not unique.", val.str)
			}
			return
		}
		v.ids[val.str] = true
	case idIDREF:
		v.idrefs = append(v.idrefs, idref{n, val.str})
	case idIDREFS:
		for _, it := range val.items {
			v.idrefs = append(v.idrefs, idref{n, it.str})
		}
	}
}

// attributes validates the attributes of an element against a complex type
// (cvc-complex-type 3 and 4).
func (v *validator) attributes(n *dom.Node, t *complexType) {
	var seen []bool
	if len(t.attrs) > 0 {
		seen = make([]bool, len(t.attrs))
	}
	for _, a := range n.Attributes() {
		q := qname{a.NamespaceURI(), a.LocalName()}
		if q.ns == xsiNS && isXSIAttr(q.local) {
			continue
		}
		if u := t.attrMap[q]; u != nil {
			for i, x := range t.attrs {
				if x == u {
					seen[i] = true
				}
			}
			v.attrValue(a, u.decl.typ, u.constraint())
			continue
		}
		if w := t.attrWild; w != nil && w.allows(q.ns) {
			switch w.process {
			case pcSkip:
			case pcLax:
				if d := v.s.attributes[q]; d != nil {
					v.attrValue(a, d.typ, d.vc)
				}
			case pcStrict:
				if d := v.s.attributes[q]; d != nil {
					v.attrValue(a, d.typ, d.vc)
				} else {
					v.attrError(a, "cvc-complex-type.3.2.2", "No matching global attribute declaration available, but demanded by the strict wildcard.")
				}
			}
			continue
		}
		v.attrError(a, "cvc-complex-type.3.2.2", "The attribute '%s' is not allowed.", q)
	}
	for i, u := range t.attrs {
		if u.required && !seen[i] {
			v.elemError(n, "cvc-complex-type.4", "The attribute '%s' is required but missing.", u.decl.name)
		}
	}
}

// attrValue validates an attribute value (cvc-attribute).
func (v *validator) attrValue(a *dom.Node, t *simpleType, vc valueConstraint) {
	val, err := t.validate(a.Value(), a.Parent())
	if err != nil {
		v.attrError(a, err.rule, "%s", err.msg)
		return
	}
	if vc.kind == vcFixed && !val.equal(vc.val) {
		v.attrError(a, "cvc-attribute.4", "The value '%s' does not match the fixed value constraint '%s'.", normalizeSpace(a.Value(), t.ws), vc.lex)
	}
	v.registerIDs(a, t, val)
}

// content validates the children of an element with a complex type
// (cvc-complex-type 2).
func (v *validator) content(n *dom.Node, t *complexType, d *elementDecl) {
	switch t.content {
	case ctEmpty:
		for _, c := range n.Children() {
			if c.Kind() == dom.ElementNode {
				v.elemError(n, "cvc-complex-type.2.1", "Element content is not allowed, because the content type is empty.")
				return
			}
			if c.Kind() == dom.TextNode {
				v.elemError(n, "cvc-complex-type.2.1", "Character content is not allowed, because the content type is empty.")
				return
			}
		}
	case ctSimple:
		text, hasElem := v.textContent(n)
		if hasElem {
			v.elemError(n, "cvc-complex-type.2.2", "Element content is not allowed, because the content type is a simple type definition.")
			return
		}
		v.simpleValue(n, t.simple, text, d)
	default:
		v.children(n, t)
		if t.content == ctMixed && d != nil && d.vc.kind == vcFixed {
			text, hasElem := v.textContent(n)
			if !hasElem && len(n.Children()) > 0 && text != d.vc.lex {
				v.elemError(n, "cvc-elt.5.2.2.2.1", "The value '%s' does not match the fixed value constraint '%s'.", text, d.vc.lex)
			}
		}
	}
}

// children matches the element children against the content model.
func (v *validator) children(n *dom.Node, t *complexType) {
	cm := t.model
	if t == anyType {
		cm = v.s.anyTypeModel
	}
	var m *matcher
	if cm != nil {
		// matchers are reused by depth: the children of an element are
		// matched before a sibling of the element starts
		if n := len(v.free); n > 0 {
			m, v.free = v.free[n-1], v.free[:n-1]
		} else {
			m = new(matcher)
		}
		m.reset(cm)
		defer func() { v.free = append(v.free, m) }()
	}
	failed := false
	textReported := false
	for _, c := range n.Children() {
		switch c.Kind() {
		case dom.TextNode:
			if t.content == ctElementOnly && !textReported && !isAllSpace(c.Value()) {
				textReported = true
				v.elemError(n, "cvc-complex-type.2.3", "Character content other than whitespace is not allowed because the content type is 'element-only'.")
			}
		case dom.ElementNode:
			q := qname{c.NamespaceURI(), c.LocalName()}
			if !failed {
				if m == nil {
					v.elemError(c, "cvc-complex-type.2.4.d", "This element is not expected.")
					failed = true
					continue
				}
				if pos, ok := m.step(q); ok {
					v.particle(c, cm.positions[pos])
					continue
				}
				v.unexpected(c, m)
				failed = true
			}
			// After the first content model error, the remaining children
			// (the unexpected one included) are validated against the first
			// particle of the model matching their name; elements the model
			// does not know are skipped, as their declaration would be a
			// guess.
			if cm != nil {
				if p, ok := cm.lookup(q); ok {
					v.particle(c, p)
				}
			}
		}
	}
	if !failed && m != nil && !m.accepting() {
		v.elemError(n, "cvc-complex-type.2.4.b", "Missing child element(s). Expected is %s.", v.expectedList(m))
	} else if !failed && m == nil {
		// no particle: nothing expected
	}
}

func (v *validator) unexpected(c *dom.Node, m *matcher) {
	exp := m.expected()
	if len(exp) == 0 {
		v.elemError(c, "cvc-complex-type.2.4.d", "This element is not expected.")
		return
	}
	v.elemError(c, "cvc-complex-type.2.4.a", "This element is not expected. Expected is %s.", v.expectedList(m))
}

func (v *validator) expectedList(m *matcher) string {
	exp := m.expected()
	names := make([]string, len(exp))
	for i, p := range exp {
		names[i] = m.cm.positions[p].String()
	}
	if len(names) == 1 {
		return "( " + names[0] + " )"
	}
	return "one of ( " + strings.Join(names, ", ") + " )"
}

// particle validates a child matched by an element particle or wildcard.
func (v *validator) particle(c *dom.Node, p cmPos) {
	if p.elem != nil {
		v.element(c, p.elem)
		return
	}
	q := qname{c.NamespaceURI(), c.LocalName()}
	switch p.wild.process {
	case pcSkip:
	case pcStrict:
		if d := v.s.elements[q]; d != nil {
			v.element(c, d)
			return
		}
		v.elemError(c, "cvc-complex-type.2.4.c", "No matching global element declaration available, but demanded by the strict wildcard.")
	case pcLax:
		if d := v.s.elements[q]; d != nil {
			v.element(c, d)
			return
		}
		v.lax(c)
	}
}

// lax assesses an element without declaration: xsi:type is honoured,
// attributes and children with global declarations are validated.
func (v *validator) lax(n *dom.Node) {
	if _, ok := n.Attr(xsiNS, "type"); ok {
		if t := v.xsiType(n, nil, 0); t != nil {
			v.typed(n, t, nil, false)
		}
		return
	}
	for _, a := range n.Attributes() {
		q := qname{a.NamespaceURI(), a.LocalName()}
		if q.ns == xsiNS {
			continue
		}
		if d := v.s.attributes[q]; d != nil {
			v.attrValue(a, d.typ, d.vc)
		}
	}
	for c := range n.ChildElements() {
		if d := v.s.elements[qname{c.NamespaceURI(), c.LocalName()}]; d != nil {
			v.element(c, d)
		} else {
			v.lax(c)
		}
	}
}

// resolveIDREFs reports references to IDs that do not exist (cvc-id.1).
func (v *validator) resolveIDREFs() {
	for _, r := range v.idrefs {
		if !v.ids[r.value] {
			msg := fmt.Sprintf("There is no ID/IDREF binding for IDREF '%s'.", r.value)
			if r.n.Kind() == dom.AttributeNode {
				v.attrError(r.n, "cvc-id.1", "%s", msg)
			} else {
				v.elemError(r.n, "cvc-id.1", "%s", msg)
			}
		}
	}
}

// Location returns the XPath of an element or attribute node as
// /*:local[namespace-uri()='ns'][position] steps (attributes as
// @local or @*:local[namespace-uri()='ns']). The position counts the
// preceding siblings with the same expanded name.
func Location(n *dom.Node) string {
	var steps []string
	for x := n; x != nil; x = x.Parent() {
		switch x.Kind() {
		case dom.ElementNode:
			pos := 1
			if p := x.Parent(); p != nil {
				for _, s := range p.Children()[:x.Index()] {
					if s.Kind() == dom.ElementNode && s.LocalName() == x.LocalName() && s.NamespaceURI() == x.NamespaceURI() {
						pos++
					}
				}
			}
			steps = append(steps, "*:"+x.LocalName()+"[namespace-uri()='"+x.NamespaceURI()+"']["+strconv.Itoa(pos)+"]")
		case dom.AttributeNode:
			if x.NamespaceURI() == "" {
				steps = append(steps, "@"+x.LocalName())
			} else {
				steps = append(steps, "@*:"+x.LocalName()+"[namespace-uri()='"+x.NamespaceURI()+"']")
			}
		}
	}
	var sb strings.Builder
	for i := len(steps) - 1; i >= 0; i-- {
		sb.WriteByte('/')
		sb.WriteString(steps[i])
	}
	return sb.String()
}
