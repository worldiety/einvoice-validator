// Package xslt executes the XSLT 2.0 subset used by compiled Schematron
// rule sets (ISO Schematron skeleton and SchXslt output): templates with
// modes and priorities, xsl:next-match, named templates, stylesheet
// functions, variables and parameters, literal result elements, temporary
// trees and the common instructions. Constructs outside this subset are
// refused when a stylesheet is loaded.
package xslt

import (
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/worldiety/einvoice-validator/internal/dom"
	"github.com/worldiety/einvoice-validator/internal/xpath"
)

// Namespace is the XSLT namespace.
const Namespace = "http://www.w3.org/1999/XSL/Transform"

// Error is a static or dynamic error with the stylesheet position.
type Error struct {
	File string
	Line int
	Code string
	Msg  string
	Err  error
}

func (e *Error) Error() string {
	s := fmt.Sprintf("%s:%d: ", e.File, e.Line)
	if e.Code != "" {
		s += e.Code + ": "
	}
	return s + e.Msg
}

func (e *Error) Unwrap() error { return e.Err }

// Stylesheet is a compiled stylesheet. It is immutable and safe for
// concurrent use.
type Stylesheet struct {
	file      string
	fsys      fs.FS
	globals   map[string]*global
	globalSeq []*global
	templates []*template
	named     map[string]*template
	modes     map[string]*mode
	functions map[string]*function
	// pruneKeys numbers the target keys of the prunable modes.
	pruneKeys map[string]int

	docs sync.Map // uri -> *docEntry
}

type docEntry struct {
	once sync.Once
	node *dom.Node
	err  error
}

type global struct {
	key     string
	isParam bool
	sel     *xpath.Expr
	body    []instr
	as      *xpath.SequenceType
	line    int
}

type param struct {
	key      string
	sel      *xpath.Expr
	body     []instr
	hasBody  bool
	as       *xpath.SequenceType
	required bool
}

type template struct {
	name   string
	match  *xpath.Pattern
	params []*param
	body   []instr
	line   int
}

type rule struct {
	t     *template
	pat   *xpath.Pattern
	prio  float64
	pos   int
	local string // local name of the last step, "" if generic
}

type mode struct {
	rules   []*rule
	byLocal map[string][]int // indexes into rules
	generic []int
	prune   *pruning // nil if the mode is not prunable
}

type function struct {
	ns, local string
	params    []*param
	as        *xpath.SequenceType
	body      []instr
	line      int
}

// Load compiles the stylesheet at file within fsys. Resources read with
// document() are resolved relative to it within fsys.
func Load(fsys fs.FS, file string) (*Stylesheet, error) {
	data, err := fs.ReadFile(fsys, file)
	if err != nil {
		return nil, err
	}
	doc, err := dom.Parse(data, dom.ParseOptions{BaseURI: file, MaxDepth: 512})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	root := doc.DocumentElement()
	if root == nil || root.NamespaceURI() != Namespace || (root.LocalName() != "stylesheet" && root.LocalName() != "transform") {
		return nil, fmt.Errorf("%s: not an XSLT stylesheet", file)
	}
	s := &Stylesheet{
		file:      file,
		fsys:      fsys,
		globals:   map[string]*global{},
		named:     map[string]*template{},
		modes:     map[string]*mode{},
		functions: map[string]*function{},
	}
	l := &loader{s: s}
	if err := l.load(root); err != nil {
		return nil, err
	}
	return s, nil
}

type loader struct {
	s *Stylesheet
}

func (l *loader) errAt(n *dom.Node, format string, args ...any) error {
	return &Error{File: l.s.file, Line: n.Line(), Code: "XTSE0010", Msg: fmt.Sprintf(format, args...)}
}

func (l *loader) wrap(n *dom.Node, err error) error {
	if err == nil {
		return nil
	}
	if _, ok := err.(*Error); ok {
		return err
	}
	code := ""
	if xe, ok := err.(*xpath.Error); ok {
		code = xe.Code
	}
	return &Error{File: l.s.file, Line: n.Line(), Code: code, Msg: err.Error(), Err: err}
}

// staticContext returns the XPath static context of an element.
func (l *loader) staticContext(n *dom.Node) *xpath.StaticContext {
	ns := map[string]string{}
	for _, d := range n.InScopeNamespaces() {
		if d.Prefix != "" {
			ns[d.Prefix] = d.URI
		}
	}
	def := ""
	for e := n; e != nil; e = e.Parent() {
		if e.Kind() != dom.ElementNode {
			continue
		}
		attr := "xpath-default-namespace"
		space := ""
		if e.NamespaceURI() != Namespace {
			space = Namespace
		}
		if a, ok := e.Attr(space, attr); ok {
			def = a.Value()
			break
		}
	}
	return &xpath.StaticContext{Namespaces: ns, DefaultElementNamespace: def, Functions: l.s}
}

func (l *loader) expr(n *dom.Node, src string) (*xpath.Expr, error) {
	e, err := xpath.Compile(src, l.staticContext(n))
	return e, l.wrap(n, err)
}

func (l *loader) attrExpr(n *dom.Node, name string) (*xpath.Expr, error) {
	a, ok := n.Attr("", name)
	if !ok {
		return nil, nil
	}
	return l.expr(n, a.Value())
}

func (l *loader) seqType(n *dom.Node) (*xpath.SequenceType, error) {
	a, ok := n.Attr("", "as")
	if !ok {
		return nil, nil
	}
	st, err := xpath.CompileSequenceType(a.Value(), l.staticContext(n))
	return st, l.wrap(n, err)
}

// qname resolves a lexical QName attribute value to a variable key.
func (l *loader) qnameKey(n *dom.Node, lex string) (string, string, string, error) {
	prefix, local, ok := strings.Cut(strings.TrimSpace(lex), ":")
	if !ok {
		return xpath.VarKey("", prefix), "", prefix, nil
	}
	uri, found := n.LookupNamespace(prefix)
	if !found {
		return "", "", "", l.errAt(n, "undeclared prefix %s", prefix)
	}
	return xpath.VarKey(uri, local), uri, local, nil
}

func isXSL(n *dom.Node, local string) bool {
	return n.Kind() == dom.ElementNode && n.NamespaceURI() == Namespace && n.LocalName() == local
}

func (l *loader) load(root *dom.Node) error {
	// functions first, so that expressions may call functions declared later
	for c := range root.ChildElements() {
		if isXSL(c, "function") {
			if err := l.declareFunction(c); err != nil {
				return err
			}
		}
	}
	pos := 0
	for c := range root.ChildElements() {
		if c.NamespaceURI() != Namespace {
			continue // user-defined data elements
		}
		var err error
		switch c.LocalName() {
		case "output", "strip-space", "preserve-space", "decimal-format":
		case "function":
			err = l.compileFunction(c)
		case "variable", "param":
			err = l.global(c)
		case "template":
			pos++
			err = l.template(c, pos)
		default:
			err = l.errAt(c, "unsupported declaration xsl:%s", c.LocalName())
		}
		if err != nil {
			return err
		}
	}
	for _, m := range l.s.modes {
		slices.SortStableFunc(m.rules, func(a, b *rule) int {
			if a.prio != b.prio {
				if a.prio > b.prio {
					return -1
				}
				return 1
			}
			return b.pos - a.pos // later declarations win
		})
		m.byLocal = map[string][]int{}
		for i, r := range m.rules {
			if r.local == "" {
				m.generic = append(m.generic, i)
			} else {
				m.byLocal[r.local] = append(m.byLocal[r.local], i)
			}
		}
	}
	l.s.analyzePruning()
	return nil
}

func (l *loader) global(n *dom.Node) error {
	nameAttr, ok := n.Attr("", "name")
	if !ok {
		return l.errAt(n, "xsl:%s without name", n.LocalName())
	}
	key, _, _, err := l.qnameKey(n, nameAttr.Value())
	if err != nil {
		return err
	}
	g := &global{key: key, isParam: n.LocalName() == "param", line: n.Line()}
	if g.sel, err = l.attrExpr(n, "select"); err != nil {
		return err
	}
	if g.as, err = l.seqType(n); err != nil {
		return err
	}
	if g.body, err = l.body(n); err != nil {
		return err
	}
	if _, dup := l.s.globals[key]; dup {
		return l.errAt(n, "duplicate global variable %s", nameAttr.Value())
	}
	l.s.globals[key] = g
	l.s.globalSeq = append(l.s.globalSeq, g)
	return nil
}

func (l *loader) params(n *dom.Node) ([]*param, []*dom.Node, error) {
	var ps []*param
	var rest []*dom.Node
	for _, c := range n.Children() {
		if isXSL(c, "param") {
			p, err := l.param(c)
			if err != nil {
				return nil, nil, err
			}
			ps = append(ps, p)
			continue
		}
		rest = append(rest, c)
	}
	return ps, rest, nil
}

func (l *loader) param(c *dom.Node) (*param, error) {
	nameAttr, ok := c.Attr("", "name")
	if !ok {
		return nil, l.errAt(c, "xsl:param without name")
	}
	key, _, _, err := l.qnameKey(c, nameAttr.Value())
	if err != nil {
		return nil, err
	}
	p := &param{key: key, required: c.AttrValue("", "required") == "yes"}
	if p.sel, err = l.attrExpr(c, "select"); err != nil {
		return nil, err
	}
	if p.as, err = l.seqType(c); err != nil {
		return nil, err
	}
	if p.body, err = l.body(c); err != nil {
		return nil, err
	}
	p.hasBody = len(p.body) > 0
	return p, nil
}

func (l *loader) template(n *dom.Node, pos int) error {
	t := &template{line: n.Line()}
	if a, ok := n.Attr("", "name"); ok {
		key, _, _, err := l.qnameKey(n, a.Value())
		if err != nil {
			return err
		}
		t.name = key
		if _, dup := l.s.named[key]; dup {
			return l.errAt(n, "duplicate named template %s", a.Value())
		}
		l.s.named[key] = t
	}
	params, rest, err := l.params(n)
	if err != nil {
		return err
	}
	t.params = params
	if t.body, err = l.instrs(rest); err != nil {
		return err
	}
	l.s.templates = append(l.s.templates, t)
	m, ok := n.Attr("", "match")
	if !ok {
		if t.name == "" {
			return l.errAt(n, "template without match and name")
		}
		return nil
	}
	pat, err := xpath.CompilePattern(m.Value(), l.staticContext(n))
	if err != nil {
		return l.wrap(n, err)
	}
	t.match = pat
	var explicit *float64
	if a, ok := n.Attr("", "priority"); ok {
		f, err := strconv.ParseFloat(strings.TrimSpace(a.Value()), 64)
		if err != nil {
			return l.errAt(n, "invalid priority %q", a.Value())
		}
		explicit = &f
	}
	modes := []string{""}
	if a, ok := n.Attr("", "mode"); ok {
		modes = nil
		for _, tok := range strings.Fields(a.Value()) {
			switch tok {
			case "#default":
				modes = append(modes, "")
			case "#all":
				modes = append(modes, "#all")
			default:
				key, _, _, err := l.qnameKey(n, tok)
				if err != nil {
					return err
				}
				modes = append(modes, key)
			}
		}
	}
	for i := range pat.Alternatives() {
		alt := pat.Alternative(i)
		prio := alt.DefaultPriority()
		if explicit != nil {
			prio = *explicit
		}
		r := &rule{t: t, pat: alt, prio: prio, pos: pos, local: lastStepLocal(alt)}
		for _, md := range modes {
			l.addRule(md, r)
		}
	}
	return nil
}

// lastStepLocal returns the local name an element or attribute must have
// to match the pattern alternative, or "".
func lastStepLocal(p *xpath.Pattern) string {
	return p.RequiredLocalName()
}

func (l *loader) mode(key string) *mode {
	m, ok := l.s.modes[key]
	if !ok {
		m = &mode{}
		l.s.modes[key] = m
		// #all templates apply to modes created later too
		if all, ok := l.s.modes["#all"]; ok && key != "#all" {
			m.rules = append(m.rules, all.rules...)
		}
	}
	return m
}

func (l *loader) addRule(md string, r *rule) {
	if md == "#all" {
		for k, m := range l.s.modes {
			if k != "#all" {
				m.rules = append(m.rules, r)
			}
		}
		l.mode("#all").rules = append(l.mode("#all").rules, r)
		l.mode("") // the default mode always exists
		return
	}
	m := l.mode(md)
	m.rules = append(m.rules, r)
}

func (l *loader) declareFunction(n *dom.Node) error {
	nameAttr, ok := n.Attr("", "name")
	if !ok {
		return l.errAt(n, "xsl:function without name")
	}
	_, uri, local, err := l.qnameKey(n, nameAttr.Value())
	if err != nil {
		return err
	}
	if uri == "" {
		return l.errAt(n, "stylesheet function %s must be in a namespace", nameAttr.Value())
	}
	arity := 0
	for c := range n.ChildElements() {
		if isXSL(c, "param") {
			arity++
		}
	}
	f := &function{ns: uri, local: local, line: n.Line()}
	f.params = make([]*param, arity)
	k := funcKey(uri, local, arity)
	if _, dup := l.s.functions[k]; dup {
		return l.errAt(n, "duplicate function %s#%d", nameAttr.Value(), arity)
	}
	l.s.functions[k] = f
	return nil
}

func (l *loader) compileFunction(n *dom.Node) error {
	_, uri, local, _ := l.qnameKey(n, n.AttrValue("", "name"))
	params, rest, err := l.params(n)
	if err != nil {
		return err
	}
	f := l.s.functions[funcKey(uri, local, len(params))]
	f.params = params
	if f.as, err = l.seqType(n); err != nil {
		return err
	}
	f.body, err = l.instrs(rest)
	return err
}

func funcKey(ns, local string, arity int) string {
	return "{" + ns + "}" + local + "#" + strconv.Itoa(arity)
}

// body compiles the sequence constructor (children) of n.
func (l *loader) body(n *dom.Node) ([]instr, error) {
	return l.instrs(n.Children())
}

func (l *loader) instrs(nodes []*dom.Node) ([]instr, error) {
	var res []instr
	for _, c := range nodes {
		switch c.Kind() {
		case dom.TextNode:
			if strings.TrimLeft(c.Value(), " \t\r\n") == "" && !preserveSpace(c) {
				continue
			}
			res = append(res, &textInstr{text: c.Value()})
		case dom.ElementNode:
			in, err := l.instr(c)
			if err != nil {
				return nil, err
			}
			if in != nil {
				res = append(res, in)
			}
		}
	}
	return res, nil
}

func preserveSpace(n *dom.Node) bool {
	for e := n.Parent(); e != nil; e = e.Parent() {
		if e.Kind() != dom.ElementNode {
			continue
		}
		if a, ok := e.Attr(dom.XMLNamespace, "space"); ok {
			return a.Value() == "preserve"
		}
	}
	return false
}

func (l *loader) withParams(n *dom.Node) ([]*withParam, error) {
	var res []*withParam
	for c := range n.ChildElements() {
		switch {
		case isXSL(c, "with-param"):
			key, _, _, err := l.qnameKey(c, c.AttrValue("", "name"))
			if err != nil {
				return nil, err
			}
			wp := &withParam{key: key}
			if wp.sel, err = l.attrExpr(c, "select"); err != nil {
				return nil, err
			}
			if wp.as, err = l.seqType(c); err != nil {
				return nil, err
			}
			if wp.body, err = l.body(c); err != nil {
				return nil, err
			}
			if c.AttrValue("", "tunnel") == "yes" {
				return nil, l.errAt(c, "tunnel parameters are not supported")
			}
			res = append(res, wp)
		case isXSL(c, "sort"):
			return nil, l.errAt(c, "xsl:sort is not supported")
		case isXSL(c, "fallback"):
		default:
			return nil, l.errAt(c, "unexpected %s in xsl:%s", c.Name(), n.LocalName())
		}
	}
	return res, nil
}

func (l *loader) instr(n *dom.Node) (instr, error) {
	if n.NamespaceURI() != Namespace {
		return l.literalElement(n)
	}
	var err error
	switch n.LocalName() {
	case "text":
		return &textInstr{text: n.StringValue()}, nil
	case "value-of":
		in := &valueOfInstr{}
		if in.sel, err = l.attrExpr(n, "select"); err != nil {
			return nil, err
		}
		if a, ok := n.Attr("", "separator"); ok {
			if in.sep, err = l.avt(n, a.Value()); err != nil {
				return nil, err
			}
		}
		if in.sel == nil {
			if in.body, err = l.body(n); err != nil {
				return nil, err
			}
		}
		return in, nil
	case "if":
		in := &ifInstr{}
		if in.test, err = l.attrExpr(n, "test"); err != nil {
			return nil, err
		}
		if in.test == nil {
			return nil, l.errAt(n, "xsl:if without test")
		}
		in.body, err = l.body(n)
		return in, err
	case "choose":
		in := &chooseInstr{}
		for c := range n.ChildElements() {
			switch {
			case isXSL(c, "when"):
				w := &whenClause{}
				if w.test, err = l.attrExpr(c, "test"); err != nil {
					return nil, err
				}
				if w.body, err = l.body(c); err != nil {
					return nil, err
				}
				in.whens = append(in.whens, w)
			case isXSL(c, "otherwise"):
				if in.otherwise, err = l.body(c); err != nil {
					return nil, err
				}
				in.hasOtherwise = true
			default:
				return nil, l.errAt(c, "unexpected %s in xsl:choose", c.Name())
			}
		}
		return in, nil
	case "variable":
		key, _, _, err := l.qnameKey(n, n.AttrValue("", "name"))
		if err != nil {
			return nil, err
		}
		in := &variableInstr{key: key}
		if in.sel, err = l.attrExpr(n, "select"); err != nil {
			return nil, err
		}
		if in.as, err = l.seqType(n); err != nil {
			return nil, err
		}
		in.body, err = l.body(n)
		return in, err
	case "for-each":
		in := &forEachInstr{line: n.Line()}
		if in.sel, err = l.attrExpr(n, "select"); err != nil {
			return nil, err
		}
		var rest []*dom.Node
		for _, c := range n.Children() {
			if isXSL(c, "sort") {
				return nil, l.errAt(c, "xsl:sort is not supported")
			}
			rest = append(rest, c)
		}
		in.body, err = l.instrs(rest)
		return in, err
	case "apply-templates":
		in := &applyTemplatesInstr{line: n.Line()}
		if in.sel, err = l.attrExpr(n, "select"); err != nil {
			return nil, err
		}
		if m, ok := n.Attr("", "mode"); ok {
			switch v := strings.TrimSpace(m.Value()); v {
			case "#current":
				in.current = true
			case "#default":
			default:
				if in.mode, _, _, err = l.qnameKey(n, v); err != nil {
					return nil, err
				}
			}
		}
		in.params, err = l.withParams(n)
		return in, err
	case "call-template":
		key, _, _, err := l.qnameKey(n, n.AttrValue("", "name"))
		if err != nil {
			return nil, err
		}
		in := &callTemplateInstr{name: key, line: n.Line()}
		in.params, err = l.withParams(n)
		return in, err
	case "next-match":
		in := &nextMatchInstr{line: n.Line()}
		in.params, err = l.withParams(n)
		return in, err
	case "attribute":
		in := &attributeInstr{}
		if in.name, err = l.avt(n, n.AttrValue("", "name")); err != nil {
			return nil, err
		}
		if a, ok := n.Attr("", "namespace"); ok {
			if in.namespace, err = l.avt(n, a.Value()); err != nil {
				return nil, err
			}
		}
		in.nsCtx = n
		if in.sel, err = l.attrExpr(n, "select"); err != nil {
			return nil, err
		}
		if a, ok := n.Attr("", "separator"); ok {
			if in.sep, err = l.avt(n, a.Value()); err != nil {
				return nil, err
			}
		}
		if in.sel == nil {
			if in.body, err = l.body(n); err != nil {
				return nil, err
			}
		}
		return in, nil
	case "element":
		in := &elementInstr{nsCtx: n}
		if in.name, err = l.avt(n, n.AttrValue("", "name")); err != nil {
			return nil, err
		}
		if a, ok := n.Attr("", "namespace"); ok {
			if in.namespace, err = l.avt(n, a.Value()); err != nil {
				return nil, err
			}
		}
		in.body, err = l.body(n)
		return in, err
	case "comment":
		in := &commentInstr{}
		if in.sel, err = l.attrExpr(n, "select"); err != nil {
			return nil, err
		}
		if in.sel == nil {
			if in.body, err = l.body(n); err != nil {
				return nil, err
			}
		}
		return in, nil
	case "processing-instruction":
		in := &piInstr{}
		if in.name, err = l.avt(n, n.AttrValue("", "name")); err != nil {
			return nil, err
		}
		if in.sel, err = l.attrExpr(n, "select"); err != nil {
			return nil, err
		}
		if in.sel == nil {
			if in.body, err = l.body(n); err != nil {
				return nil, err
			}
		}
		return in, nil
	case "copy-of":
		in := &copyOfInstr{}
		if in.sel, err = l.attrExpr(n, "select"); err != nil {
			return nil, err
		}
		return in, nil
	case "sequence":
		in := &sequenceInstr{}
		if in.sel, err = l.attrExpr(n, "select"); err != nil {
			return nil, err
		}
		if in.sel == nil {
			return nil, l.errAt(n, "xsl:sequence without select")
		}
		return in, nil
	case "copy":
		in := &copyInstr{}
		in.body, err = l.body(n)
		return in, err
	case "number":
		return l.number(n)
	case "message":
		in := &messageInstr{terminate: n.AttrValue("", "terminate") == "yes", line: n.Line()}
		if in.sel, err = l.attrExpr(n, "select"); err != nil {
			return nil, err
		}
		in.body, err = l.body(n)
		return in, err
	case "fallback":
		return nil, nil
	}
	return nil, l.errAt(n, "unsupported instruction xsl:%s", n.LocalName())
}

func (l *loader) number(n *dom.Node) (instr, error) {
	for _, a := range n.Attributes() {
		switch a.LocalName() {
		case "level", "count":
		case "format":
			if a.Value() != "1" {
				return nil, l.errAt(n, "xsl:number format %q is not supported", a.Value())
			}
		default:
			return nil, l.errAt(n, "xsl:number/@%s is not supported", a.LocalName())
		}
	}
	in := &numberInstr{level: "single"}
	if a, ok := n.Attr("", "level"); ok {
		in.level = a.Value()
		if in.level != "single" && in.level != "multiple" {
			return nil, l.errAt(n, "xsl:number level %q is not supported", in.level)
		}
	}
	if a, ok := n.Attr("", "count"); ok {
		p, err := xpath.CompilePattern(a.Value(), l.staticContext(n))
		if err != nil {
			return nil, l.wrap(n, err)
		}
		in.count = p
	}
	return in, nil
}

func (l *loader) literalElement(n *dom.Node) (instr, error) {
	in := &literalInstr{space: n.NamespaceURI(), prefix: n.Prefix(), local: n.LocalName()}
	for _, a := range n.Attributes() {
		if a.NamespaceURI() == Namespace {
			switch a.LocalName() {
			case "exclude-result-prefixes", "extension-element-prefixes", "version", "xpath-default-namespace":
				continue
			}
			return nil, l.errAt(n, "unsupported attribute xsl:%s", a.LocalName())
		}
		v, err := l.avt(n, a.Value())
		if err != nil {
			return nil, err
		}
		in.attrs = append(in.attrs, litAttr{space: a.NamespaceURI(), prefix: a.Prefix(), local: a.LocalName(), value: v})
	}
	var err error
	in.body, err = l.body(n)
	return in, err
}

// avt compiles an attribute value template.
func (l *loader) avt(n *dom.Node, src string) (*avt, error) {
	a := &avt{}
	var lit strings.Builder
	for i := 0; i < len(src); i++ {
		c := src[i]
		switch c {
		case '{':
			if i+1 < len(src) && src[i+1] == '{' {
				lit.WriteByte('{')
				i++
				continue
			}
			end := avtEnd(src, i+1)
			if end < 0 {
				return nil, l.errAt(n, "unterminated attribute value template %q", src)
			}
			if lit.Len() > 0 {
				a.parts = append(a.parts, avtPart{lit: lit.String()})
				lit.Reset()
			}
			e, err := l.expr(n, src[i+1:end])
			if err != nil {
				return nil, err
			}
			a.parts = append(a.parts, avtPart{expr: e})
			i = end
		case '}':
			if i+1 < len(src) && src[i+1] == '}' {
				lit.WriteByte('}')
				i++
				continue
			}
			return nil, l.errAt(n, "unescaped } in attribute value template %q", src)
		default:
			lit.WriteByte(c)
		}
	}
	if lit.Len() > 0 || len(a.parts) == 0 {
		a.parts = append(a.parts, avtPart{lit: lit.String()})
	}
	return a, nil
}

func avtEnd(s string, i int) int {
	var quote byte
	for ; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		case c == '}':
			return i
		}
	}
	return -1
}

// Lookup implements xpath.FunctionLibrary for stylesheet functions and the
// XSLT functions.
func (s *Stylesheet) Lookup(ns, local string, arity int) *xpath.Function {
	if f, ok := s.functions[funcKey(ns, local, arity)]; ok {
		return &xpath.Function{Name: local, MinArgs: arity, MaxArgs: arity, Call: f.call}
	}
	if ns == xpath.FnNamespace {
		return s.xsltFunction(local, arity)
	}
	return nil
}

// resolve resolves a URI relative to the stylesheet within its file system.
func (s *Stylesheet) resolve(uri, base string) string {
	if base == "" {
		base = s.file
	}
	if path.IsAbs(uri) {
		return strings.TrimPrefix(uri, "/")
	}
	return path.Join(path.Dir(base), uri)
}

func (s *Stylesheet) document(uri, base string) (*dom.Node, error) {
	p := s.resolve(uri, base)
	e, _ := s.docs.LoadOrStore(p, &docEntry{})
	entry := e.(*docEntry)
	entry.once.Do(func() {
		data, err := fs.ReadFile(s.fsys, p)
		if err != nil {
			entry.err = err
			return
		}
		entry.node, entry.err = dom.Parse(data, dom.ParseOptions{BaseURI: p})
	})
	return entry.node, entry.err
}
