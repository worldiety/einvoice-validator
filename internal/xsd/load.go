package xsd

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"

	"github.com/worldiety/einvoice-validator/internal/dom"
	"github.com/worldiety/einvoice-validator/internal/xmlregex"
)

// LoadError reports a schema document that cannot be read, is not a valid
// schema, or uses a construct this package does not implement.
type LoadError struct {
	File         string // path of the schema document in the file system
	Line, Column int
	Msg          string
	Err          error // underlying error, if any
}

func (e *LoadError) Error() string {
	if e.Line > 0 {
		return fmt.Sprintf("%s:%d:%d: %s", e.File, e.Line, e.Column, e.Msg)
	}
	return fmt.Sprintf("%s: %s", e.File, e.Msg)
}

func (e *LoadError) Unwrap() error { return e.Err }

// ErrUnsupported is wrapped by load errors for schema constructs outside the
// implemented subset of XML Schema 1.0.
var ErrUnsupported = errors.New("unsupported schema construct")

// schemaDoc is one schema document.
type schemaDoc struct {
	path          string
	tns           string
	elemQualified bool
	attrQualified bool
	blockDefault  derivSet
	finalDefault  derivSet
}

// schemaElem is an element of a schema document.
type schemaElem struct {
	n   *dom.Node
	doc *schemaDoc
}

func (se *schemaElem) attr(name string) (string, bool) {
	a, ok := se.n.Attr("", name)
	if !ok {
		return "", false
	}
	return a.Value(), true
}

type loader struct {
	fsys       fs.FS
	s          *Schema
	docs       map[string]*schemaDoc
	groups     map[qname]*schemaElem
	attrGroups map[qname]*schemaElem
	groupDefs  map[qname]*particle
	groupState map[qname]resolveState
	agDefs     map[qname]*attrGroupDef
	agState    map[qname]resolveState
	complexes  []*complexType // every complex type, anonymous ones included
	elements   []*elementDecl // every element declaration
	attributes []*attributeDecl
	simples    []*simpleType
}

type attrGroupDef struct {
	uses []*attrUse
	wild *wildcard
}

// loadPanic carries a *LoadError through the recursive descent.
type loadPanic struct{ err *LoadError }

func (l *loader) fail(se *schemaElem, format string, args ...any) {
	panic(loadPanic{&LoadError{File: se.doc.path, Line: se.n.Line(), Column: se.n.Column(), Msg: fmt.Sprintf(format, args...)}})
}

func (l *loader) unsupported(se *schemaElem, format string, args ...any) {
	panic(loadPanic{&LoadError{File: se.doc.path, Line: se.n.Line(), Column: se.n.Column(), Msg: fmt.Sprintf(format, args...), Err: ErrUnsupported}})
}

// Load reads the schema document at path from fsys, together with the
// documents it imports and includes (schemaLocation is resolved relative to
// the including document), and returns the compiled schema.
//
// Constructs outside the implemented subset of XML Schema 1.0 are refused
// with a *LoadError wrapping ErrUnsupported that names the construct and
// its position.
func Load(fsys fs.FS, path string) (s *Schema, err error) {
	l := &loader{
		fsys:       fsys,
		s:          newSchema(),
		docs:       map[string]*schemaDoc{},
		groups:     map[qname]*schemaElem{},
		attrGroups: map[qname]*schemaElem{},
		groupDefs:  map[qname]*particle{},
		groupState: map[qname]resolveState{},
		agDefs:     map[qname]*attrGroupDef{},
		agState:    map[qname]resolveState{},
	}
	defer func() {
		if r := recover(); r != nil {
			lp, ok := r.(loadPanic)
			if !ok {
				panic(r)
			}
			s, err = nil, lp.err
		}
	}()
	l.loadDoc(cleanPath(path), nil, "", false)
	l.resolveAll()
	return l.s, nil
}

func cleanPath(p string) string {
	return path.Clean(strings.TrimPrefix(p, "./"))
}

// readSchemaFile reads and parses a schema document. A document type
// declaration whose internal subset only declares entities and attribute
// defaults that the document does not need (as in the XML Signature schema)
// is removed before parsing.
func (l *loader) readSchemaFile(p string, from *schemaElem) *dom.Node {
	data, err := fs.ReadFile(l.fsys, p)
	if err != nil {
		le := &LoadError{File: p, Msg: err.Error(), Err: err}
		if from != nil {
			le = &LoadError{File: from.doc.path, Line: from.n.Line(), Column: from.n.Column(), Msg: fmt.Sprintf("cannot read %s: %v", p, err), Err: err}
		}
		panic(loadPanic{le})
	}
	data, attDefaults, derr := stripDoctype(data)
	if derr != "" {
		panic(loadPanic{&LoadError{File: p, Msg: derr, Err: ErrUnsupported}})
	}
	doc, err := dom.Parse(data, dom.ParseOptions{BaseURI: p})
	if err != nil {
		var se *dom.SyntaxError
		le := &LoadError{File: p, Msg: err.Error(), Err: err}
		if errors.As(err, &se) {
			le.Line, le.Column, le.Msg = se.Line, se.Column, se.Msg
		}
		panic(loadPanic{le})
	}
	root := doc.DocumentElement()
	// Attribute defaults of the internal subset must already be present.
	for _, d := range attDefaults {
		if root.LocalName() != d.elem && root.Name() != d.elem {
			continue
		}
		if prefix, ok := strings.CutPrefix(d.attr, "xmlns:"); ok {
			if uri, found := root.LookupNamespace(prefix); found && uri == d.value {
				continue
			}
		}
		panic(loadPanic{&LoadError{File: p, Msg: fmt.Sprintf("attribute default %s of the document type declaration is not supported", d.attr), Err: ErrUnsupported}})
	}
	return doc
}

type attDefault struct{ elem, attr, value string }

// stripDoctype blanks out a document type declaration, keeping line
// numbers. It returns the attribute defaults the internal subset declares.
// General entities may be declared but not referenced (the parser refuses
// undeclared references).
func stripDoctype(data []byte) ([]byte, []attDefault, string) {
	start := bytes.Index(data, []byte("<!DOCTYPE"))
	if start < 0 {
		return data, nil, ""
	}
	// find the end of the declaration, skipping the internal subset
	i := start + len("<!DOCTYPE")
	depth := 0
	var quote byte
	end := -1
	for ; i < len(data); i++ {
		c := data[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case bytes.HasPrefix(data[i:], []byte("<!--")):
			e := bytes.Index(data[i+4:], []byte("-->"))
			if e < 0 {
				return data, nil, "unterminated comment in the document type declaration"
			}
			i += 4 + e + 2
		case bytes.HasPrefix(data[i:], []byte("<?")):
			e := bytes.Index(data[i+2:], []byte("?>"))
			if e < 0 {
				return data, nil, "unterminated processing instruction in the document type declaration"
			}
			i += 2 + e + 1
		case c == '[':
			depth++
		case c == ']':
			depth--
		case c == '>' && depth == 0:
			end = i + 1
		}
		if end >= 0 {
			break
		}
	}
	if end < 0 {
		return data, nil, "unterminated document type declaration"
	}
	decl := string(data[start:end])
	var defaults []attDefault
	if open := strings.IndexByte(decl, '['); open >= 0 {
		subset := decl[open+1 : strings.LastIndexByte(decl, ']')]
		for subset = strings.TrimSpace(subset); subset != ""; subset = strings.TrimSpace(subset) {
			if strings.HasPrefix(subset, "<!--") {
				e := strings.Index(subset, "-->")
				if e < 0 {
					return data, nil, "unterminated comment in the document type declaration"
				}
				subset = subset[e+3:]
				continue
			}
			e := markupEnd(subset)
			if e < 0 {
				return data, nil, "malformed document type declaration"
			}
			m := subset[:e]
			subset = subset[e:]
			fields := strings.Fields(strings.TrimSuffix(strings.TrimPrefix(m, "<!"), ">"))
			switch {
			case len(fields) >= 1 && fields[0] == "ENTITY":
				// unused unless referenced; references fail to parse
			case len(fields) >= 5 && fields[0] == "ATTLIST" && len(fields) == 6 && fields[4] == "#FIXED":
				defaults = append(defaults, attDefault{fields[1], fields[2], strings.Trim(fields[5], `"'`)})
			default:
				return data, nil, "unsupported declaration in the document type declaration: " + m
			}
		}
	}
	out := bytes.Clone(data)
	for j := start; j < end; j++ {
		if out[j] != '\n' {
			out[j] = ' '
		}
	}
	return out, defaults, ""
}

// markupEnd returns the index after the '>' closing the markup declaration
// at the start of s, honouring quotes.
func markupEnd(s string) int {
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '>':
			return i + 1
		}
	}
	return -1
}

// loadDoc loads a schema document once. expectNS is checked for imported
// (wantNS) and included documents.
func (l *loader) loadDoc(p string, from *schemaElem, expectNS string, checkNS bool) {
	if _, ok := l.docs[p]; ok {
		return
	}
	root := l.readSchemaFile(p, from).DocumentElement()
	doc := &schemaDoc{path: p}
	se := &schemaElem{n: root, doc: doc}
	if root.NamespaceURI() != xsdNS || root.LocalName() != "schema" {
		l.fail(se, "the document element is %s, not xs:schema", qname{root.NamespaceURI(), root.LocalName()})
	}
	l.docs[p] = doc
	l.checkAttrs(se, "targetNamespace", "elementFormDefault", "attributeFormDefault", "blockDefault", "finalDefault", "version", "id", "xml:lang")
	doc.tns, _ = se.attr("targetNamespace")
	if checkNS && doc.tns != expectNS {
		if from != nil && from.n.LocalName() == "include" && doc.tns == "" {
			l.unsupported(from, "chameleon include of %s (no target namespace) is not supported", p)
		}
		l.fail(from, "%s has the target namespace %q, expected %q", p, doc.tns, expectNS)
	}
	doc.elemQualified = l.formAttr(se, "elementFormDefault")
	doc.attrQualified = l.formAttr(se, "attributeFormDefault")
	if v, ok := se.attr("blockDefault"); ok {
		doc.blockDefault = l.derivAttr(se, v, derivExtension|derivRestriction|derivSubstitution)
	}
	if v, ok := se.attr("finalDefault"); ok {
		doc.finalDefault = l.derivAttr(se, v, derivExtension|derivRestriction|derivList|derivUnion)
	}
	for c := range root.ChildElements() {
		ce := &schemaElem{n: c, doc: doc}
		l.checkXSD(ce)
		switch c.LocalName() {
		case "annotation":
		case "include":
			l.checkAttrs(ce, "schemaLocation", "id")
			loc, ok := ce.attr("schemaLocation")
			if !ok {
				l.fail(ce, "xs:include without schemaLocation")
			}
			l.loadDoc(resolveLocation(p, loc), ce, doc.tns, true)
		case "import":
			l.checkAttrs(ce, "namespace", "schemaLocation", "id")
			ns, _ := ce.attr("namespace")
			if ns == doc.tns {
				l.fail(ce, "xs:import of the target namespace %q", ns)
			}
			if loc, ok := ce.attr("schemaLocation"); ok {
				l.loadDoc(resolveLocation(p, loc), ce, ns, true)
			}
		case "element":
			l.declareGlobal(ce, "element")
		case "attribute":
			l.declareGlobal(ce, "attribute")
		case "simpleType", "complexType":
			l.declareGlobal(ce, "type")
		case "group":
			l.declareGlobal(ce, "group")
		case "attributeGroup":
			l.declareGlobal(ce, "attributeGroup")
		case "redefine", "notation":
			l.unsupported(ce, "xs:%s is not supported", c.LocalName())
		default:
			l.unsupported(ce, "xs:%s is not supported as a child of xs:schema", c.LocalName())
		}
	}
}

func resolveLocation(base, loc string) string {
	if strings.Contains(loc, "://") || strings.HasPrefix(loc, "/") {
		return cleanPath(strings.TrimPrefix(loc, "/"))
	}
	return cleanPath(path.Join(path.Dir(base), loc))
}

func (l *loader) declareGlobal(se *schemaElem, kind string) {
	name, ok := se.attr("name")
	if !ok || !isNCName(name) {
		l.fail(se, "global xs:%s without a valid name", se.n.LocalName())
	}
	q := qname{se.doc.tns, name}
	dup := false
	switch kind {
	case "element":
		_, dup = l.s.elements[q]
		e := &elementDecl{name: q, global: true, decl: se}
		l.s.elements[q] = e
		l.elements = append(l.elements, e)
	case "attribute":
		_, dup = l.s.attributes[q]
		a := &attributeDecl{name: q, global: true, decl: se}
		l.s.attributes[q] = a
		l.attributes = append(l.attributes, a)
	case "type":
		_, dup = l.s.types[q]
		if se.n.LocalName() == "simpleType" {
			t := &simpleType{name: q, decl: se}
			l.s.types[q] = t
			l.simples = append(l.simples, t)
		} else {
			t := &complexType{name: q, decl: se}
			l.s.types[q] = t
			l.complexes = append(l.complexes, t)
		}
	case "group":
		_, dup = l.groups[q]
		l.groups[q] = se
	case "attributeGroup":
		_, dup = l.attrGroups[q]
		l.attrGroups[q] = se
	}
	if dup {
		l.fail(se, "duplicate global %s %s", se.n.LocalName(), q)
	}
}

// checkXSD refuses elements outside the XML Schema namespace.
func (l *loader) checkXSD(se *schemaElem) {
	if se.n.NamespaceURI() != xsdNS {
		l.fail(se, "unexpected element %s in a schema", qname{se.n.NamespaceURI(), se.n.LocalName()})
	}
}

// checkAttrs refuses unqualified attributes not in allowed.
func (l *loader) checkAttrs(se *schemaElem, allowed ...string) {
	for _, a := range se.n.Attributes() {
		if a.NamespaceURI() != "" {
			if a.NamespaceURI() == dom.XMLNamespace && containsStr(allowed, "xml:"+a.LocalName()) {
				continue
			}
			if a.NamespaceURI() == xsdNS {
				l.fail(se, "attribute %s in the XML Schema namespace", a.Name())
			}
			continue // foreign attributes are allowed
		}
		if !containsStr(allowed, a.LocalName()) {
			l.unsupported(se, "attribute %s of xs:%s is not supported", a.LocalName(), se.n.LocalName())
		}
	}
}

func containsStr(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

func (l *loader) formAttr(se *schemaElem, name string) bool {
	v, ok := se.attr(name)
	if !ok {
		return false
	}
	switch collapse(v) {
	case "qualified":
		return true
	case "unqualified":
		return false
	}
	l.fail(se, "invalid %s %q", name, v)
	return false
}

func (l *loader) boolAttr(se *schemaElem, name string) bool {
	v, ok := se.attr(name)
	if !ok {
		return false
	}
	b, valid := parseBoolean(collapse(v))
	if !valid {
		l.fail(se, "invalid boolean %s=%q", name, v)
	}
	return b
}

func (l *loader) derivAttr(se *schemaElem, v string, allowed derivSet) derivSet {
	v = collapse(v)
	if v == "#all" {
		return allowed
	}
	var res derivSet
	for _, f := range strings.Fields(v) {
		var d derivSet
		switch f {
		case "extension":
			d = derivExtension
		case "restriction":
			d = derivRestriction
		case "substitution":
			d = derivSubstitution
		case "list":
			d = derivList
		case "union":
			d = derivUnion
		}
		if d == 0 || d&allowed == 0 {
			l.fail(se, "invalid derivation set %q", v)
		}
		res |= d
	}
	return res
}

// qnameAttr resolves a QName valued attribute in the scope of se.
func (l *loader) qnameAttr(se *schemaElem, name string) (qname, bool) {
	v, ok := se.attr(name)
	if !ok {
		return qname{}, false
	}
	return l.resolveQName(se, collapse(v)), true
}

func (l *loader) resolveQName(se *schemaElem, v string) qname {
	prefix, local, ok := splitQName(v)
	if !ok {
		l.fail(se, "invalid QName %q", v)
	}
	ns, found := se.n.LookupNamespace(prefix)
	if !found {
		l.fail(se, "undeclared namespace prefix in %q", v)
	}
	return qname{ns, local}
}

// children returns the XML Schema child elements of se, skipping
// annotations.
func (l *loader) children(se *schemaElem) []*schemaElem {
	var res []*schemaElem
	for c := range se.n.ChildElements() {
		ce := &schemaElem{n: c, doc: se.doc}
		l.checkXSD(ce)
		if c.LocalName() == "annotation" {
			l.checkAnnotation(ce)
			continue
		}
		res = append(res, ce)
	}
	for _, c := range se.n.Children() {
		if c.Kind() == dom.TextNode && !isAllSpace(c.Value()) {
			l.fail(se, "text content in xs:%s", se.n.LocalName())
		}
	}
	return res
}

func (l *loader) checkAnnotation(se *schemaElem) {
	for c := range se.n.ChildElements() {
		ce := &schemaElem{n: c, doc: se.doc}
		l.checkXSD(ce)
		if c.LocalName() != "documentation" && c.LocalName() != "appinfo" {
			l.fail(ce, "xs:%s in xs:annotation", c.LocalName())
		}
	}
}

// lookupType returns a global or built-in type definition.
func (l *loader) lookupType(se *schemaElem, q qname) typeDef {
	if t := l.s.lookupType(q); t != nil {
		return t
	}
	l.fail(se, "type %s is not defined", q)
	return nil
}

// resolveAll resolves every component and compiles the content models.
func (l *loader) resolveAll() {
	for i := 0; i < len(l.simples); i++ {
		l.resolveSimple(l.simples[i])
	}
	for i := 0; i < len(l.attributes); i++ {
		l.resolveAttribute(l.attributes[i])
	}
	// complexes and elements grow while resolving anonymous definitions
	for i, j := 0, 0; i < len(l.complexes) || j < len(l.elements); {
		if i < len(l.complexes) {
			l.resolveComplex(l.complexes[i])
			i++
			continue
		}
		l.resolveElement(l.elements[j])
		j++
	}
	for i := 0; i < len(l.simples); i++ {
		l.resolveSimple(l.simples[i])
	}
	for _, a := range l.attributes {
		l.resolveAttribute(a)
	}
	for _, e := range l.elements {
		l.checkElementConstraint(e)
	}
	for _, t := range l.complexes {
		if t.particle != nil {
			cm, err := compileModel(t.particle)
			if err != nil {
				l.fail(t.decl, "content model of %s: %v", t.displayName(), err)
			}
			t.model = cm
		}
	}
	m, err := compileModel(anyType.particle)
	if err != nil {
		panic(err)
	}
	l.s.anyTypeModel = m
}

// ---- simple types ----

// resolveSimple completes a simple type definition from its xs:simpleType
// element.
func (l *loader) resolveSimple(t *simpleType) {
	switch t.state {
	case resolved:
		return
	case resolving:
		l.fail(t.decl, "circular definition of simple type %s", t.name)
	}
	t.state = resolving
	se := t.decl
	l.checkAttrs(se, "name", "final", "id")
	if v, ok := se.attr("final"); ok {
		t.final = l.derivAttr(se, v, derivRestriction|derivList|derivUnion)
	} else if t.name.local != "" {
		t.final = se.doc.finalDefault & (derivRestriction | derivList | derivUnion)
	}
	kids := l.children(se)
	if len(kids) != 1 {
		l.fail(se, "xs:simpleType needs exactly one of xs:restriction, xs:list, xs:union")
	}
	c := kids[0]
	switch c.n.LocalName() {
	case "restriction":
		l.simpleRestriction(t, c, nil)
	case "list":
		l.checkAttrs(c, "itemType", "id")
		var item *simpleType
		inner := l.children(c)
		if q, ok := l.qnameAttr(c, "itemType"); ok {
			item = l.simpleRef(c, q)
			if len(inner) > 0 {
				l.fail(c, "xs:list with itemType and an inline type")
			}
		} else {
			if len(inner) != 1 || inner[0].n.LocalName() != "simpleType" {
				l.fail(c, "xs:list needs an itemType or an inline xs:simpleType")
			}
			item = l.anonymousSimple(inner[0])
		}
		if item.variety == list {
			l.fail(c, "the item type of a list must not be a list type")
		}
		if item.final&derivList != 0 {
			l.fail(c, "the item type %s is final for list", item.name)
		}
		t.variety, t.item, t.base, t.ws = list, item, anySimpleType, wsCollapse
		t.facets, t.builtin = noFacets(), anySimpleType
	case "union":
		l.checkAttrs(c, "memberTypes", "id")
		var members []*simpleType
		if v, ok := c.attr("memberTypes"); ok {
			for f := range strings.FieldsSeq(v) {
				members = append(members, l.simpleRef(c, l.resolveQName(c, f)))
			}
		}
		for _, k := range l.children(c) {
			if k.n.LocalName() != "simpleType" {
				l.fail(k, "xs:%s in xs:union", k.n.LocalName())
			}
			members = append(members, l.anonymousSimple(k))
		}
		if len(members) == 0 {
			l.fail(c, "xs:union without member types")
		}
		for _, m := range members {
			if m.final&derivUnion != 0 {
				l.fail(c, "the member type %s is final for union", m.name)
			}
		}
		t.variety, t.members, t.base, t.ws = union, members, anySimpleType, wsCollapse
		t.facets, t.builtin = noFacets(), anySimpleType
	default:
		l.unsupported(c, "xs:%s is not supported in xs:simpleType", c.n.LocalName())
	}
	t.state = resolved
}

func (l *loader) anonymousSimple(se *schemaElem) *simpleType {
	if _, ok := se.attr("name"); ok {
		l.fail(se, "a local xs:simpleType must not have a name")
	}
	t := &simpleType{decl: se}
	l.simples = append(l.simples, t)
	l.resolveSimple(t)
	return t
}

// simpleRef resolves a reference to a simple type.
func (l *loader) simpleRef(se *schemaElem, q qname) *simpleType {
	td := l.lookupType(se, q)
	st, ok := td.(*simpleType)
	if !ok {
		l.fail(se, "%s is not a simple type", q)
	}
	if q == (qname{xsdNS, "NOTATION"}) {
		l.unsupported(se, "xs:NOTATION is not supported")
	}
	l.resolveSimple(st)
	return st
}

// simpleRestriction derives t by restriction from the xs:restriction r. If
// base is not nil, it is the base type (for simple content restrictions).
func (l *loader) simpleRestriction(t *simpleType, r *schemaElem, contentBase *simpleType) {
	l.checkAttrs(r, "base", "id")
	kids := l.children(r)
	var inline *simpleType
	if len(kids) > 0 && kids[0].n.LocalName() == "simpleType" {
		inline = l.anonymousSimple(kids[0])
		kids = kids[1:]
	}
	var base *simpleType
	switch {
	case contentBase != nil:
		// simple content restriction: the base attribute names the complex
		// type; an inline type must derive from its simple content.
		base = contentBase
		if inline != nil {
			if !inline.derivesFrom(contentBase) {
				l.fail(r, "the inline simple type is not derived from the simple content of the base type")
			}
			base = inline
		}
	default:
		q, hasBase := l.qnameAttr(r, "base")
		switch {
		case hasBase && inline != nil:
			l.fail(r, "xs:restriction with a base attribute and an inline type")
		case hasBase:
			base = l.simpleRef(r, q)
		default:
			base = inline
		}
	}
	if base == nil {
		l.fail(r, "xs:restriction without a base type")
	}
	if base.final&derivRestriction != 0 {
		l.fail(r, "the base type %s is final for restriction", base.name)
	}
	if base == anySimpleType {
		l.fail(r, "restriction of xs:anySimpleType is not allowed")
	}
	t.base = base
	t.variety, t.prim, t.item, t.members = base.variety, base.prim, base.item, base.members
	t.ws, t.lexical, t.builtin, t.idKind = base.ws, base.lexical, base.builtin, base.idKind
	t.facets = base.facets
	l.applyFacets(t, base, kids)
}

var facetNames = map[string]bool{
	"length": true, "minLength": true, "maxLength": true, "pattern": true, "enumeration": true,
	"whiteSpace": true, "maxInclusive": true, "maxExclusive": true, "minInclusive": true,
	"minExclusive": true, "totalDigits": true, "fractionDigits": true,
}

// applicable reports whether facet applies to simple types like t.
func applicable(t *simpleType, facet string) bool {
	switch facet {
	case "pattern", "enumeration":
		return true
	case "whiteSpace":
		return t.variety != union
	}
	if t.variety == union {
		return false
	}
	if t.variety == list {
		return facet == "length" || facet == "minLength" || facet == "maxLength"
	}
	switch t.prim {
	case pString, pAnyURI, pHexBinary, pBase64Binary, pQName, pNOTATION:
		return facet == "length" || facet == "minLength" || facet == "maxLength"
	case pBoolean:
		return false
	case pDecimal:
		return facet != "length" && facet != "minLength" && facet != "maxLength"
	}
	return strings.HasPrefix(facet, "min") && !strings.HasSuffix(facet, "Length") ||
		strings.HasPrefix(facet, "max") && !strings.HasSuffix(facet, "Length")
}

// applyFacets applies the facet elements to t, whose facets start as a copy
// of those of base.
func (l *loader) applyFacets(t, base *simpleType, kids []*schemaElem) {
	var patterns []*pattern
	var enum []value
	var enumLex []string
	seen := map[string]bool{}
	f := &t.facets
	for _, k := range kids {
		name := k.n.LocalName()
		if !facetNames[name] {
			if name == "attribute" || name == "attributeGroup" || name == "anyAttribute" {
				break // attributes of a simple content restriction follow
			}
			l.unsupported(k, "xs:%s is not supported in xs:restriction", name)
		}
		l.checkAttrs(k, "value", "fixed", "id")
		if !applicable(base, name) {
			l.fail(k, "the facet %s does not apply to the base type", name)
		}
		if seen[name] && name != "pattern" && name != "enumeration" {
			l.fail(k, "facet %s given twice", name)
		}
		seen[name] = true
		val, ok := k.attr("value")
		if !ok {
			l.fail(k, "facet %s without a value", name)
		}
		switch name {
		case "length", "minLength", "maxLength", "totalDigits", "fractionDigits":
			n, ok := parseNonNegative(val)
			if !ok || (name == "totalDigits" && n == 0) {
				l.fail(k, "invalid %s value %q", name, val)
			}
			switch name {
			case "length":
				f.length = n
			case "minLength":
				f.minLength = n
			case "maxLength":
				f.maxLength = n
			case "totalDigits":
				f.totalDigits = n
			case "fractionDigits":
				f.fractionDigits = n
			}
		case "pattern":
			re, err := xmlregex.CompileXSD(val)
			if err != nil {
				if strings.Contains(err.Error(), "not supported") || strings.Contains(err.Error(), "unsupported") {
					l.unsupported(k, "pattern: %v", err)
				}
				l.fail(k, "invalid pattern: %v", err)
			}
			patterns = append(patterns, &pattern{src: val, re: re})
		case "enumeration":
			v, verr := base.validate(val, k.n)
			if verr != nil {
				l.fail(k, "enumeration value %q is not valid for the base type: %s", val, verr.msg)
			}
			enum = append(enum, v)
			enumLex = append(enumLex, val)
		case "whiteSpace":
			var w wsMode
			switch collapse(val) {
			case "preserve":
				w = wsPreserve
			case "replace":
				w = wsReplace
			case "collapse":
				w = wsCollapse
			default:
				l.fail(k, "invalid whiteSpace value %q", val)
			}
			if w < base.ws {
				l.fail(k, "whiteSpace %s is weaker than the base type's %s", w, base.ws)
			}
			t.ws = w
		default: // bounds
			v, verr := base.validate(val, k.n)
			if verr != nil {
				l.fail(k, "%s value %q is not valid for the base type: %s", name, val, verr.msg)
			}
			b := &bound{v: v, lex: collapse(val)}
			switch name {
			case "minInclusive":
				f.minIncl = b
			case "maxInclusive":
				f.maxIncl = b
			case "minExclusive":
				f.minExcl = b
			case "maxExclusive":
				f.maxExcl = b
			}
		}
	}
	if seen["minInclusive"] && seen["minExclusive"] || seen["maxInclusive"] && seen["maxExclusive"] {
		l.fail(kids[0], "inclusive and exclusive bounds in the same restriction")
	}
	if patterns != nil {
		f.patterns = append(append([][]*pattern(nil), f.patterns...), patterns)
	}
	if enum != nil {
		f.enum, f.enumLex = enum, enumLex
	}
	if f.length >= 0 && (seen["minLength"] || seen["maxLength"]) && seen["length"] {
		l.fail(kids[0], "length together with minLength or maxLength")
	}
	if f.minLength >= 0 && f.maxLength >= 0 && f.minLength > f.maxLength {
		l.fail(kids[0], "minLength greater than maxLength")
	}
	if f.totalDigits >= 0 && f.fractionDigits > f.totalDigits {
		l.fail(kids[0], "fractionDigits greater than totalDigits")
	}
}

// ---- attributes ----

func (l *loader) resolveAttribute(a *attributeDecl) {
	switch a.state {
	case resolved:
		return
	case resolving:
		l.fail(a.decl, "circular attribute declaration %s", a.name)
	}
	a.state = resolving
	se := a.decl
	if a.global {
		l.checkAttrs(se, "name", "type", "default", "fixed", "id")
	} else {
		l.checkAttrs(se, "name", "type", "default", "fixed", "form", "use", "id")
	}
	kids := l.children(se)
	if q, ok := l.qnameAttr(se, "type"); ok {
		if len(kids) > 0 {
			l.fail(se, "xs:attribute with a type attribute and an inline type")
		}
		a.typ = l.simpleRef(se, q)
	} else if len(kids) == 1 && kids[0].n.LocalName() == "simpleType" {
		a.typ = l.anonymousSimple(kids[0])
	} else if len(kids) == 0 {
		a.typ = anySimpleType
	} else {
		l.unsupported(kids[0], "xs:%s is not supported in xs:attribute", kids[0].n.LocalName())
	}
	if a.typ.idKind == idID {
		if _, ok := se.attr("default"); ok {
			l.fail(se, "an attribute of type ID must not have a default value")
		}
		if _, ok := se.attr("fixed"); ok {
			l.fail(se, "an attribute of type ID must not have a fixed value")
		}
	}
	a.vc = l.valueConstraint(se, a.typ)
	a.state = resolved
}

// valueConstraint reads default and fixed of a declaration with simple type
// t (nil if the type is complex; then the value is checked later).
func (l *loader) valueConstraint(se *schemaElem, t *simpleType) valueConstraint {
	def, hasDef := se.attr("default")
	fix, hasFix := se.attr("fixed")
	var vc valueConstraint
	switch {
	case hasDef && hasFix:
		l.fail(se, "default and fixed are mutually exclusive")
	case hasDef:
		vc = valueConstraint{kind: vcDefault, lex: def}
	case hasFix:
		vc = valueConstraint{kind: vcFixed, lex: fix}
	default:
		return vc
	}
	if t != nil {
		v, err := t.validate(vc.lex, se.n)
		if err != nil {
			l.fail(se, "the value constraint %q is not valid: %s", vc.lex, err.msg)
		}
		vc.val = v
	}
	return vc
}

// localAttribute reads an xs:attribute in a complex type or attribute
// group and returns its use (nil for prohibited uses).
func (l *loader) localAttribute(se *schemaElem) (*attrUse, qname, bool) {
	use := "optional"
	if v, ok := se.attr("use"); ok {
		use = collapse(v)
		if use != "optional" && use != "required" && use != "prohibited" {
			l.fail(se, "invalid use %q", v)
		}
	}
	var decl *attributeDecl
	u := &attrUse{required: use == "required"}
	if q, ok := l.qnameAttr(se, "ref"); ok {
		l.checkAttrs(se, "ref", "use", "default", "fixed", "id")
		if len(l.children(se)) > 0 {
			l.fail(se, "an attribute reference must not have an inline type")
		}
		decl = l.s.attributes[q]
		if decl == nil {
			l.fail(se, "attribute %s is not declared", q)
		}
		l.resolveAttribute(decl)
		u.vc = l.valueConstraint(se, decl.typ)
		if decl.vc.kind == vcFixed && u.vc.kind != vcNone && (u.vc.kind != vcFixed || !u.vc.val.equal(decl.vc.val)) {
			l.fail(se, "the attribute use must keep the fixed value of %s", q)
		}
	} else {
		name, ok := se.attr("name")
		if !ok || !isNCName(name) {
			l.fail(se, "xs:attribute without a valid name or ref")
		}
		ns := ""
		qualified := se.doc.attrQualified
		if _, has := se.attr("form"); has {
			qualified = l.formAttr(se, "form")
		}
		if qualified {
			ns = se.doc.tns
		}
		if ns == xsiNS {
			l.fail(se, "attributes in the xsi namespace cannot be declared")
		}
		if name == "xmlns" && ns == "" {
			l.fail(se, "an attribute must not be named xmlns")
		}
		decl = &attributeDecl{name: qname{ns, name}, decl: se}
		l.attributes = append(l.attributes, decl)
		l.resolveAttribute(decl)
	}
	u.decl = decl
	if use == "required" && u.constraint().kind == vcDefault {
		l.fail(se, "a required attribute must not have a default value")
	}
	if _, ok := se.attr("default"); ok && use != "optional" {
		l.fail(se, "an attribute with a default value must be optional")
	}
	return u, decl.name, use == "prohibited"
}

// attrDecls reads the attribute declarations of a complex type, attribute
// group or extension/restriction from kids (any other element ends them).
// It returns the uses, the prohibited names and the complete wildcard.
func (l *loader) attrDecls(owner *schemaElem, kids []*schemaElem) ([]*attrUse, []qname, *wildcard) {
	var uses []*attrUse
	var prohibited []qname
	var groupWilds []*wildcard
	var local *wildcard
	seen := map[qname]bool{}
	add := func(se *schemaElem, u *attrUse, name qname) {
		if seen[name] {
			l.fail(se, "duplicate attribute %s", name)
		}
		seen[name] = true
		uses = append(uses, u)
	}
	for i, k := range kids {
		switch k.n.LocalName() {
		case "attribute":
			if local != nil {
				l.fail(k, "xs:attribute after xs:anyAttribute")
			}
			u, name, prohib := l.localAttribute(k)
			if prohib {
				prohibited = append(prohibited, name)
				continue
			}
			add(k, u, name)
		case "attributeGroup":
			if local != nil {
				l.fail(k, "xs:attributeGroup after xs:anyAttribute")
			}
			l.checkAttrs(k, "ref", "id")
			q, ok := l.qnameAttr(k, "ref")
			if !ok {
				l.fail(k, "xs:attributeGroup without ref")
			}
			g := l.attributeGroup(k, q)
			for _, u := range g.uses {
				add(k, u, u.decl.name)
			}
			if g.wild != nil {
				groupWilds = append(groupWilds, g.wild)
			}
		case "anyAttribute":
			if local != nil || i != len(kids)-1 {
				l.fail(k, "xs:anyAttribute must be the last attribute declaration")
			}
			local = l.wildcard(k, false)
		default:
			l.unsupported(k, "xs:%s is not supported here", k.n.LocalName())
		}
	}
	wild := local
	for _, g := range groupWilds {
		if wild == nil {
			wild = g
		} else {
			var ok bool
			if wild, ok = wild.intersect(g); !ok {
				l.fail(owner, "the intersection of the attribute wildcards is not expressible")
			}
		}
	}
	return uses, prohibited, wild
}

func (l *loader) attributeGroup(ref *schemaElem, q qname) *attrGroupDef {
	switch l.agState[q] {
	case resolved:
		return l.agDefs[q]
	case resolving:
		l.fail(ref, "circular attribute group %s", q)
	}
	se := l.attrGroups[q]
	if se == nil {
		l.fail(ref, "attribute group %s is not defined", q)
	}
	l.agState[q] = resolving
	l.checkAttrs(se, "name", "id")
	uses, prohibited, wild := l.attrDecls(se, l.children(se))
	if len(prohibited) > 0 {
		l.fail(se, "prohibited attribute uses in an attribute group are not supported")
	}
	g := &attrGroupDef{uses: uses, wild: wild}
	l.agDefs[q] = g
	l.agState[q] = resolved
	return g
}

// wildcard reads xs:any or xs:anyAttribute.
func (l *loader) wildcard(se *schemaElem, element bool) *wildcard {
	if element {
		l.checkAttrs(se, "namespace", "processContents", "minOccurs", "maxOccurs", "id")
	} else {
		l.checkAttrs(se, "namespace", "processContents", "id")
	}
	if len(l.children(se)) > 0 {
		l.fail(se, "xs:%s must be empty", se.n.LocalName())
	}
	w := &wildcard{}
	if v, ok := se.attr("processContents"); ok {
		switch collapse(v) {
		case "strict":
			w.process = pcStrict
		case "lax":
			w.process = pcLax
		case "skip":
			w.process = pcSkip
		default:
			l.fail(se, "invalid processContents %q", v)
		}
	}
	ns := "##any"
	if v, ok := se.attr("namespace"); ok {
		ns = collapse(v)
	}
	switch ns {
	case "##any":
		w.mode = nsAny
	case "##other":
		w.mode, w.ns = nsNot, []string{se.doc.tns}
		if se.doc.tns == "" {
			// not(absent): every namespace-qualified name
			w.mode, w.ns = nsNot, []string{""}
		}
	default:
		w.mode = nsSet
		w.ns = []string{}
		for f := range strings.FieldsSeq(ns) {
			switch f {
			case "##targetNamespace":
				w.ns = append(w.ns, se.doc.tns)
			case "##local":
				w.ns = append(w.ns, "")
			case "##any", "##other":
				l.fail(se, "%s in a namespace list", f)
			default:
				if strings.HasPrefix(f, "##") {
					l.fail(se, "invalid namespace constraint %q", f)
				}
				w.ns = append(w.ns, f)
			}
		}
	}
	return w
}

// ---- complex types ----

func (l *loader) anonymousComplex(se *schemaElem) *complexType {
	if _, ok := se.attr("name"); ok {
		l.fail(se, "a local xs:complexType must not have a name")
	}
	t := &complexType{decl: se}
	l.complexes = append(l.complexes, t)
	return t
}

func (l *loader) resolveComplex(t *complexType) {
	switch t.state {
	case resolved:
		return
	case resolving:
		l.fail(t.decl, "circular derivation of complex type %s", t.displayName())
	}
	t.state = resolving
	se := t.decl
	if t.name.local != "" {
		l.checkAttrs(se, "name", "mixed", "abstract", "block", "final", "id")
		t.abstract = l.boolAttr(se, "abstract")
		if v, ok := se.attr("block"); ok {
			t.block = l.derivAttr(se, v, derivExtension|derivRestriction)
		} else {
			t.block = se.doc.blockDefault & (derivExtension | derivRestriction)
		}
		if v, ok := se.attr("final"); ok {
			t.final = l.derivAttr(se, v, derivExtension|derivRestriction)
		} else {
			t.final = se.doc.finalDefault & (derivExtension | derivRestriction)
		}
	} else {
		l.checkAttrs(se, "mixed", "id")
	}
	t.mixed = l.boolAttr(se, "mixed")
	kids := l.children(se)
	if len(kids) > 0 && kids[0].n.LocalName() == "simpleContent" {
		if len(kids) > 1 {
			l.fail(kids[1], "xs:%s after xs:simpleContent", kids[1].n.LocalName())
		}
		l.simpleContent(t, kids[0])
	} else if len(kids) > 0 && kids[0].n.LocalName() == "complexContent" {
		if len(kids) > 1 {
			l.fail(kids[1], "xs:%s after xs:complexContent", kids[1].n.LocalName())
		}
		l.complexContent(t, kids[0])
	} else {
		// restriction of anyType
		t.base, t.method = anyType, derivRestriction
		var p *particle
		if len(kids) > 0 && isModelGroup(kids[0].n.LocalName()) {
			p = l.modelGroupParticle(kids[0], true)
			kids = kids[1:]
		}
		uses, _, wild := l.attrDecls(se, kids)
		t.attrs, t.attrWild = uses, wild
		l.setContent(t, p, t.mixed)
	}
	t.attrMap = make(map[qname]*attrUse, len(t.attrs))
	for _, u := range t.attrs {
		t.attrMap[u.decl.name] = u
	}
	t.state = resolved
}

func isModelGroup(name string) bool {
	return name == "sequence" || name == "choice" || name == "all" || name == "group"
}

// setContent sets the content type from the effective particle.
func (l *loader) setContent(t *complexType, p *particle, mixed bool) {
	if p != nil && isEmptyParticle(p) {
		p = nil
	}
	switch {
	case p == nil && !mixed:
		t.content, t.particle = ctEmpty, nil
	case mixed:
		t.content, t.particle = ctMixed, p
	default:
		t.content, t.particle = ctElementOnly, p
	}
}

// isEmptyParticle implements the empty cases of the effective content
// (XML Schema 1.0 Part 1 3.4.2, complex content 2.1).
func isEmptyParticle(p *particle) bool {
	if p.max == 0 {
		return true
	}
	switch p.kind {
	case termSequence, termAll:
		return len(p.children) == 0
	case termChoice:
		return len(p.children) == 0 && p.min == 0
	}
	return false
}

func (l *loader) simpleContent(t *complexType, sc *schemaElem) {
	l.checkAttrs(sc, "id")
	kids := l.children(sc)
	if len(kids) != 1 {
		l.fail(sc, "xs:simpleContent needs one xs:extension or xs:restriction")
	}
	d := kids[0]
	q, ok := l.qnameAttr(d, "base")
	if !ok {
		l.fail(d, "xs:%s without base", d.n.LocalName())
	}
	base := l.lookupType(d, q)
	t.base = base
	t.content = ctSimple
	if t.mixed {
		l.fail(sc, "mixed content with xs:simpleContent")
	}
	switch d.n.LocalName() {
	case "extension":
		l.checkAttrs(d, "base", "id")
		t.method = derivExtension
		switch b := base.(type) {
		case *simpleType:
			l.resolveSimple(b)
			if b.final&derivExtension != 0 {
				l.fail(d, "the base type %s is final for extension", b.name)
			}
			t.simple = b
		case *complexType:
			l.resolveComplex(b)
			if b.content != ctSimple {
				l.fail(d, "the base type %s of a simple content extension has no simple content", b.displayName())
			}
			if b.final&derivExtension != 0 {
				l.fail(d, "the base type %s is final for extension", b.displayName())
			}
			t.simple = b.simple
			t.attrs, t.attrWild = append([]*attrUse(nil), b.attrs...), b.attrWild
		}
		uses, _, wild := l.attrDecls(d, l.children(d))
		l.extendAttrs(t, d, uses, wild)
	case "restriction":
		t.method = derivRestriction
		b, ok := base.(*complexType)
		if !ok {
			l.fail(d, "the base type of a simple content restriction must be a complex type")
		}
		l.resolveComplex(b)
		if b.content != ctSimple {
			l.fail(d, "the base type %s of a simple content restriction has no simple content", b.displayName())
		}
		if b.final&derivRestriction != 0 {
			l.fail(d, "the base type %s is final for restriction", b.displayName())
		}
		st := &simpleType{decl: d, state: resolving}
		l.simpleRestriction(st, d, b.simple)
		st.state = resolved
		t.simple = st
		// attributes follow the facets
		var attrKids []*schemaElem
		for _, k := range l.children(d) {
			switch k.n.LocalName() {
			case "attribute", "attributeGroup", "anyAttribute":
				attrKids = append(attrKids, k)
			}
		}
		uses, prohibited, wild := l.attrDecls(d, attrKids)
		l.restrictAttrs(t, b, d, uses, prohibited, wild)
	default:
		l.unsupported(d, "xs:%s is not supported in xs:simpleContent", d.n.LocalName())
	}
}

func (l *loader) complexContent(t *complexType, cc *schemaElem) {
	l.checkAttrs(cc, "mixed", "id")
	mixed := t.mixed
	if _, ok := cc.attr("mixed"); ok {
		mixed = l.boolAttr(cc, "mixed")
	}
	kids := l.children(cc)
	if len(kids) != 1 {
		l.fail(cc, "xs:complexContent needs one xs:extension or xs:restriction")
	}
	d := kids[0]
	l.checkAttrs(d, "base", "id")
	q, ok := l.qnameAttr(d, "base")
	if !ok {
		l.fail(d, "xs:%s without base", d.n.LocalName())
	}
	b, ok := l.lookupType(d, q).(*complexType)
	if !ok {
		l.fail(d, "the base type %s of complex content must be a complex type", q)
	}
	l.resolveComplex(b)
	t.base = b
	inner := l.children(d)
	var p *particle
	if len(inner) > 0 && isModelGroup(inner[0].n.LocalName()) {
		p = l.modelGroupParticle(inner[0], true)
		inner = inner[1:]
	}
	if p != nil && isEmptyParticle(p) {
		p = nil
	}
	switch d.n.LocalName() {
	case "extension":
		t.method = derivExtension
		if b.final&derivExtension != 0 {
			l.fail(d, "the base type %s is final for extension", b.displayName())
		}
		if b.content == ctSimple {
			l.fail(d, "complex content extension of %s, which has simple content", b.displayName())
		}
		if b.content != ctEmpty && (b.content == ctMixed) != mixed && b != anyType {
			l.fail(d, "an extension must keep the mixed content of the base type")
		}
		if b.content == ctMixed {
			mixed = true
		}
		switch {
		case b.particle == nil:
		case p == nil:
			p = b.particle
		default:
			if p.kind == termAll || b.particle.kind == termAll {
				l.unsupported(d, "extension of or by an xs:all group is not supported")
			}
			p = &particle{min: 1, max: 1, kind: termSequence, children: []*particle{b.particle, p}}
		}
		t.attrs, t.attrWild = append([]*attrUse(nil), b.attrs...), b.attrWild
		uses, _, wild := l.attrDecls(d, inner)
		l.extendAttrs(t, d, uses, wild)
	case "restriction":
		t.method = derivRestriction
		if b.final&derivRestriction != 0 {
			l.fail(d, "the base type %s is final for restriction", b.displayName())
		}
		if b.content == ctSimple {
			l.fail(d, "complex content restriction of %s, which has simple content", b.displayName())
		}
		uses, prohibited, wild := l.attrDecls(d, inner)
		l.restrictAttrs(t, b, d, uses, prohibited, wild)
	default:
		l.unsupported(d, "xs:%s is not supported in xs:complexContent", d.n.LocalName())
	}
	l.setContent(t, p, mixed)
}

// extendAttrs adds the attribute uses and wildcard of an extension.
func (l *loader) extendAttrs(t *complexType, se *schemaElem, uses []*attrUse, wild *wildcard) {
	for _, u := range uses {
		for _, old := range t.attrs {
			if old.decl.name == u.decl.name {
				l.fail(se, "the extension redeclares the attribute %s", u.decl.name)
			}
		}
		t.attrs = append(t.attrs, u)
	}
	switch {
	case wild == nil:
	case t.attrWild == nil:
		t.attrWild = wild
	default:
		var ok bool
		if t.attrWild, ok = wild.union(t.attrWild); !ok {
			l.fail(se, "the union of the attribute wildcards is not expressible")
		}
	}
}

// restrictAttrs computes the attribute uses of a restriction of b.
func (l *loader) restrictAttrs(t *complexType, b *complexType, se *schemaElem, uses []*attrUse, prohibited []qname, wild *wildcard) {
	byName := map[qname]*attrUse{}
	for _, u := range uses {
		byName[u.decl.name] = u
	}
	var res []*attrUse
	for _, old := range b.attrs {
		if u, ok := byName[old.decl.name]; ok {
			if old.required && !u.required {
				l.fail(se, "the restriction makes the required attribute %s optional", old.decl.name)
			}
			res = append(res, u)
			delete(byName, old.decl.name)
			continue
		}
		if slicesContains(prohibited, old.decl.name) {
			if old.required {
				l.fail(se, "the restriction prohibits the required attribute %s", old.decl.name)
			}
			continue
		}
		res = append(res, old)
	}
	for _, u := range uses {
		if _, ok := byName[u.decl.name]; ok {
			if b.attrWild == nil || !b.attrWild.allows(u.decl.name.ns) {
				l.fail(se, "the restriction adds the attribute %s, which the base type does not allow", u.decl.name)
			}
			res = append(res, u)
		}
	}
	t.attrs = res
	t.attrWild = wild
}

func slicesContains(qs []qname, q qname) bool {
	for _, x := range qs {
		if x == q {
			return true
		}
	}
	return false
}

// ---- particles ----

func (l *loader) occurs(se *schemaElem) (int, int) {
	lo, hi := 1, 1
	if v, ok := se.attr("minOccurs"); ok {
		n, valid := parseNonNegative(v)
		if !valid {
			l.fail(se, "invalid minOccurs %q", v)
		}
		lo = n
	}
	if v, ok := se.attr("maxOccurs"); ok {
		if collapse(v) == "unbounded" {
			hi = unbounded
		} else {
			n, valid := parseNonNegative(v)
			if !valid {
				l.fail(se, "invalid maxOccurs %q", v)
			}
			hi = n
		}
	}
	if hi != unbounded && lo > hi {
		l.fail(se, "minOccurs greater than maxOccurs")
	}
	return lo, hi
}

// modelGroupParticle reads xs:sequence, xs:choice, xs:all or a group
// reference. top is true for the particle of a complex type.
func (l *loader) modelGroupParticle(se *schemaElem, top bool) *particle {
	name := se.n.LocalName()
	if name == "group" {
		l.checkAttrs(se, "ref", "minOccurs", "maxOccurs", "id")
		q, ok := l.qnameAttr(se, "ref")
		if !ok {
			l.fail(se, "a local xs:group needs ref")
		}
		if len(l.children(se)) > 0 {
			l.fail(se, "a group reference must be empty")
		}
		g := l.groupDef(se, q)
		lo, hi := l.occurs(se)
		if g.kind == termAll && (!top || hi != 1 || lo > 1) {
			l.fail(se, "an xs:all group must be the whole content model with maxOccurs 1")
		}
		return &particle{min: lo, max: hi, kind: g.kind, children: g.children}
	}
	l.checkAttrs(se, "minOccurs", "maxOccurs", "id")
	lo, hi := l.occurs(se)
	p := &particle{min: lo, max: hi}
	switch name {
	case "sequence":
		p.kind = termSequence
	case "choice":
		p.kind = termChoice
	case "all":
		p.kind = termAll
		if !top || hi != 1 || lo > 1 {
			l.fail(se, "xs:all must be the whole content model with minOccurs 0 or 1 and maxOccurs 1")
		}
	default:
		l.unsupported(se, "xs:%s is not supported here", name)
	}
	for _, k := range l.children(se) {
		var c *particle
		switch k.n.LocalName() {
		case "element":
			c = l.elementParticle(k)
			if p.kind == termAll && (c.max > 1 || c.max == unbounded) {
				l.fail(k, "an element in xs:all must have maxOccurs 0 or 1")
			}
		case "sequence", "choice", "group", "all":
			if p.kind == termAll {
				l.fail(k, "xs:%s in xs:all", k.n.LocalName())
			}
			if k.n.LocalName() == "all" {
				l.fail(k, "xs:all must be the whole content model")
			}
			c = l.modelGroupParticle(k, false)
		case "any":
			if p.kind == termAll {
				l.fail(k, "xs:any in xs:all")
			}
			lo, hi := l.occurs(k)
			c = &particle{min: lo, max: hi, kind: termWildcard, wild: l.wildcard(k, true)}
		default:
			l.unsupported(k, "xs:%s is not supported in xs:%s", k.n.LocalName(), name)
		}
		if c.max != 0 {
			p.children = append(p.children, c)
		}
	}
	return p
}

func (l *loader) groupDef(ref *schemaElem, q qname) *particle {
	switch l.groupState[q] {
	case resolved:
		return l.groupDefs[q]
	case resolving:
		l.fail(ref, "circular model group %s", q)
	}
	se := l.groups[q]
	if se == nil {
		l.fail(ref, "model group %s is not defined", q)
	}
	l.groupState[q] = resolving
	l.checkAttrs(se, "name", "id")
	kids := l.children(se)
	if len(kids) != 1 || (kids[0].n.LocalName() != "sequence" && kids[0].n.LocalName() != "choice" && kids[0].n.LocalName() != "all") {
		l.fail(se, "xs:group needs exactly one xs:sequence, xs:choice or xs:all")
	}
	if _, ok := kids[0].attr("minOccurs"); ok {
		l.fail(kids[0], "the model group of a group definition must not have minOccurs")
	}
	if _, ok := kids[0].attr("maxOccurs"); ok {
		l.fail(kids[0], "the model group of a group definition must not have maxOccurs")
	}
	p := l.modelGroupParticle(kids[0], true)
	l.groupDefs[q] = p
	l.groupState[q] = resolved
	return p
}

// elementParticle reads a local element declaration or reference.
func (l *loader) elementParticle(se *schemaElem) *particle {
	lo, hi := l.occurs(se)
	p := &particle{min: lo, max: hi, kind: termElement}
	if q, ok := l.qnameAttr(se, "ref"); ok {
		l.checkAttrs(se, "ref", "minOccurs", "maxOccurs", "id")
		if len(l.children(se)) > 0 {
			l.fail(se, "an element reference must not have children")
		}
		e := l.s.elements[q]
		if e == nil {
			l.fail(se, "element %s is not declared", q)
		}
		p.elem = e
		return p
	}
	name, ok := se.attr("name")
	if !ok || !isNCName(name) {
		l.fail(se, "xs:element without a valid name or ref")
	}
	ns := ""
	qualified := se.doc.elemQualified
	if _, has := se.attr("form"); has {
		qualified = l.formAttr(se, "form")
	}
	if qualified {
		ns = se.doc.tns
	}
	e := &elementDecl{name: qname{ns, name}, decl: se}
	l.elements = append(l.elements, e)
	p.elem = e
	return p
}

func (l *loader) resolveElement(e *elementDecl) {
	if e.state != unresolved {
		return
	}
	e.state = resolving
	se := e.decl
	if e.global {
		if _, ok := se.attr("substitutionGroup"); ok {
			l.unsupported(se, "substitution groups are not supported")
		}
		l.checkAttrs(se, "name", "type", "default", "fixed", "nillable", "abstract", "block", "final", "id")
		e.abstract = l.boolAttr(se, "abstract")
	} else {
		l.checkAttrs(se, "name", "type", "default", "fixed", "nillable", "block", "form", "minOccurs", "maxOccurs", "id")
	}
	e.nillable = l.boolAttr(se, "nillable")
	if v, ok := se.attr("block"); ok {
		e.block = l.derivAttr(se, v, derivExtension|derivRestriction|derivSubstitution)
	} else {
		e.block = se.doc.blockDefault & (derivExtension | derivRestriction | derivSubstitution)
	}
	kids := l.children(se)
	q, hasType := l.qnameAttr(se, "type")
	var inline *schemaElem
	for _, k := range kids {
		switch k.n.LocalName() {
		case "simpleType", "complexType":
			if inline != nil || hasType {
				l.fail(k, "an element declaration has more than one type definition")
			}
			inline = k
		case "unique", "key", "keyref":
			l.unsupported(k, "identity constraints (xs:%s) are not supported", k.n.LocalName())
		default:
			l.unsupported(k, "xs:%s is not supported in xs:element", k.n.LocalName())
		}
	}
	switch {
	case hasType:
		e.typ = l.lookupType(se, q)
		if st, ok := e.typ.(*simpleType); ok {
			if q == (qname{xsdNS, "NOTATION"}) {
				l.unsupported(se, "xs:NOTATION is not supported")
			}
			l.resolveSimple(st)
		}
	case inline != nil && inline.n.LocalName() == "simpleType":
		e.typ = l.anonymousSimple(inline)
	case inline != nil:
		e.typ = l.anonymousComplex(inline)
	default:
		e.typ = anyType
	}
	e.state = resolved
}

// checkElementConstraint reads and checks the value constraint of an
// element once its type is resolved.
func (l *loader) checkElementConstraint(e *elementDecl) {
	se := e.decl
	var st *simpleType
	switch t := e.typ.(type) {
	case *simpleType:
		st = t
	case *complexType:
		switch t.content {
		case ctSimple:
			st = t.simple
		case ctMixed:
			if t.particle != nil && !t.particle.emptiable() {
				if _, ok := se.attr("default"); ok {
					l.fail(se, "a default value needs simple or emptiable mixed content")
				}
				if _, ok := se.attr("fixed"); ok {
					l.fail(se, "a fixed value needs simple or emptiable mixed content")
				}
			}
			st = builtinSimple["string"]
		default:
			if _, ok := se.attr("default"); ok {
				l.fail(se, "a default value needs simple or mixed content")
			}
			if _, ok := se.attr("fixed"); ok {
				l.fail(se, "a fixed value needs simple or mixed content")
			}
			return
		}
	}
	if st.idKind == idID {
		if _, ok := se.attr("default"); ok {
			l.fail(se, "an element of type ID must not have a value constraint")
		}
		if _, ok := se.attr("fixed"); ok {
			l.fail(se, "an element of type ID must not have a value constraint")
		}
	}
	e.vc = l.valueConstraint(se, st)
}
