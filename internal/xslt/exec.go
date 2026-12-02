package xslt

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/worldiety/einvoice-validator/internal/dom"
	"github.com/worldiety/einvoice-validator/internal/xpath"
)

// maxDepth limits nested template and function invocations.
const maxDepth = 4000

// Options control a transformation.
type Options struct {
	// Now is the value of fn:current-dateTime(); zero means the time of the
	// first call.
	Now time.Time
	// Params sets global stylesheet parameters by variable key
	// (xpath.VarKey).
	Params map[string]xpath.Sequence
}

// Transform applies the stylesheet to the source document and returns the
// document node of the result tree.
func (s *Stylesheet) Transform(source *dom.Node, opts Options) (*dom.Node, error) {
	x := &executor{s: s, source: source, globals: map[string]*globalState{}, params: opts.Params}
	x.dyn = &xpath.Dynamic{
		Global:   x.global,
		Now:      opts.Now,
		Document: s.document,
		Extra:    x,
	}
	out := newTreeSink()
	out.b.StartDocument()
	m := s.modes[""]
	if m == nil {
		m = &mode{}
	}
	c := xpath.NewContext(source, x.dyn)
	if err := x.applyTemplates(c, xpath.Sequence{source}, m, nil, out); err != nil {
		return nil, err
	}
	out.b.EndDocument()
	tree, err := out.b.Finish()
	if err != nil {
		return nil, err
	}
	return tree.Root(), nil
}

type globalState struct {
	busy, done bool
	val        xpath.Sequence
	err        error
}

type executor struct {
	s       *Stylesheet
	dyn     *xpath.Dynamic
	source  *dom.Node
	globals map[string]*globalState
	params  map[string]xpath.Sequence
	depth   int
	// the current template rule and mode, for xsl:next-match and #current
	rule *rule
	mode *mode
	// subtrees describes the trees for pruning (see prune.go).
	subtrees map[*dom.Tree]*subtreeIndex
}

func (x *executor) global(key string) (xpath.Sequence, error) {
	st, ok := x.globals[key]
	if ok {
		if st.busy {
			return nil, &xpath.Error{Code: "XTDE0640", Msg: "circular definition of global variable $" + key}
		}
		return st.val, st.err
	}
	g, ok := x.s.globals[key]
	if !ok {
		return nil, &xpath.Error{Code: "XPST0008", Msg: "variable $" + key + " is not declared"}
	}
	st = &globalState{busy: true}
	x.globals[key] = st
	if v, supplied := x.params[key]; supplied && g.isParam {
		st.val = v
	} else {
		c := xpath.NewContext(x.source, x.dyn)
		saveRule, saveMode := x.rule, x.mode
		x.rule, x.mode = nil, nil
		st.val, st.err = x.value(c, g.sel, g.body, g.as)
		x.rule, x.mode = saveRule, saveMode
		if st.err != nil {
			st.err = &Error{File: x.s.file, Line: g.line, Msg: st.err.Error(), Err: st.err}
		}
	}
	st.busy, st.done = false, true
	return st.val, st.err
}

// value computes the value of a variable, parameter or with-param.
func (x *executor) value(c *xpath.Context, sel *xpath.Expr, body []instr, as *xpath.SequenceType) (xpath.Sequence, error) {
	var v xpath.Sequence
	switch {
	case sel != nil:
		var err error
		if v, err = sel.Eval(c); err != nil {
			return nil, err
		}
	case len(body) > 0 && as != nil:
		out := &seqSink{}
		if err := x.run(body, c, out); err != nil {
			return nil, err
		}
		v = out.items
	case len(body) > 0:
		out := newTreeSink()
		out.b.StartDocument()
		if err := x.run(body, c, out); err != nil {
			return nil, err
		}
		out.b.EndDocument()
		tree, err := out.b.Finish()
		if err != nil {
			return nil, err
		}
		return xpath.Sequence{tree.Root()}, nil
	case as != nil:
		v = nil
	default:
		return xpath.Sequence{xpath.NewString("")}, nil
	}
	if as != nil {
		return as.Convert(v)
	}
	return v, nil
}

func (x *executor) run(body []instr, c *xpath.Context, out sink) error {
	for _, in := range body {
		nc, err := in.exec(x, c, out)
		if err != nil {
			return err
		}
		c = nc
	}
	return nil
}

func focus(c *xpath.Context, it xpath.Item, pos, size int) *xpath.Context {
	n := c.WithFocus(it, pos, size)
	n.Current = it
	return n
}

type withParam struct {
	key  string
	sel  *xpath.Expr
	body []instr
	as   *xpath.SequenceType
}

func (x *executor) evalParams(c *xpath.Context, wps []*withParam) (map[string]xpath.Sequence, error) {
	if len(wps) == 0 {
		return nil, nil
	}
	res := make(map[string]xpath.Sequence, len(wps))
	for _, wp := range wps {
		v, err := x.value(c, wp.sel, wp.body, wp.as)
		if err != nil {
			return nil, err
		}
		res[wp.key] = v
	}
	return res, nil
}

// invoke executes a template with the given focus and parameters.
func (x *executor) invoke(t *template, r *rule, m *mode, caller *xpath.Context, it xpath.Item, pos, size int, params map[string]xpath.Sequence, out sink) error {
	x.depth++
	if x.depth > maxDepth {
		x.depth--
		return &Error{File: x.s.file, Line: t.line, Code: "XTDE0000", Msg: "template recursion too deep"}
	}
	saveRule, saveMode := x.rule, x.mode
	x.rule, x.mode = r, m
	defer func() {
		x.depth--
		x.rule, x.mode = saveRule, saveMode
	}()
	c := focus(caller.ClearVars(), it, pos, size)
	for _, p := range t.params {
		v, supplied := params[p.key]
		var err error
		switch {
		case supplied:
			if p.as != nil {
				v, err = p.as.Convert(v)
			}
		case p.required:
			err = &xpath.Error{Code: "XTDE0700", Msg: "required parameter $" + p.key + " not supplied"}
		default:
			v, err = x.value(c, p.sel, p.body, p.as)
		}
		if err != nil {
			return x.wrap(t.line, err)
		}
		c = c.Bind(p.key, v)
	}
	if err := x.run(t.body, c, out); err != nil {
		return x.wrap(t.line, err)
	}
	return nil
}

func (x *executor) wrap(line int, err error) error {
	if _, ok := err.(*Error); ok {
		return err
	}
	code := ""
	if xe, ok := err.(*xpath.Error); ok {
		code = xe.Code
	}
	return &Error{File: x.s.file, Line: line, Code: code, Msg: err.Error(), Err: err}
}

func (x *executor) applyTemplates(c *xpath.Context, items xpath.Sequence, m *mode, params map[string]xpath.Sequence, out sink) error {
	for i, it := range items {
		n, ok := it.(*dom.Node)
		if !ok {
			return &xpath.Error{Code: "XTTE0520", Msg: "xsl:apply-templates selects an atomic value"}
		}
		if m.prune != nil && x.skip(m.prune, n) {
			continue
		}
		r, err := x.findRule(c, m, n, -1, nil)
		if err != nil {
			return err
		}
		if r == nil {
			if err := x.builtin(c, m, n, i+1, len(items), params, out); err != nil {
				return err
			}
			continue
		}
		if err := x.invoke(r.t, r, m, c, n, i+1, len(items), params, out); err != nil {
			return err
		}
	}
	return nil
}

// findRule returns the first rule of m after index after that matches n,
// skipping rules of the template exclude.
func (x *executor) findRule(c *xpath.Context, m *mode, n *dom.Node, after int, exclude *template) (*rule, error) {
	var named []int
	if k := n.Kind(); k == dom.ElementNode || k == dom.AttributeNode {
		named = m.byLocal[n.LocalName()]
	}
	generic := m.generic
	mc := focus(c.ClearVars(), n, 1, 1)
	for len(named) > 0 || len(generic) > 0 {
		var idx int
		switch {
		case len(named) == 0:
			idx, generic = generic[0], generic[1:]
		case len(generic) == 0:
			idx, named = named[0], named[1:]
		case named[0] < generic[0]:
			idx, named = named[0], named[1:]
		default:
			idx, generic = generic[0], generic[1:]
		}
		if idx <= after {
			continue
		}
		r := m.rules[idx]
		if r.t == exclude {
			continue
		}
		ok, err := r.pat.Matches(mc, n)
		if err != nil {
			return nil, x.wrap(r.t.line, err)
		}
		if ok {
			return r, nil
		}
	}
	return nil, nil
}

func (x *executor) ruleIndex(m *mode, r *rule) int {
	for i, rr := range m.rules {
		if rr == r {
			return i
		}
	}
	return -1
}

// builtin applies the built-in template rule.
func (x *executor) builtin(c *xpath.Context, m *mode, n *dom.Node, pos, size int, params map[string]xpath.Sequence, out sink) error {
	switch n.Kind() {
	case dom.DocumentNode, dom.ElementNode:
		kids := make(xpath.Sequence, len(n.Children()))
		for i, k := range n.Children() {
			kids[i] = k
		}
		saveRule, saveMode := x.rule, x.mode
		x.rule, x.mode = nil, m
		err := x.applyTemplates(focus(c, n, pos, size), kids, m, params, out)
		x.rule, x.mode = saveRule, saveMode
		return err
	case dom.TextNode, dom.AttributeNode:
		out.text(n.StringValue())
	}
	return nil
}

type instr interface {
	exec(x *executor, c *xpath.Context, out sink) (*xpath.Context, error)
}

type textInstr struct{ text string }

func (t *textInstr) exec(_ *executor, c *xpath.Context, out sink) (*xpath.Context, error) {
	out.text(t.text)
	return c, nil
}

// joinStrings atomizes items and joins their string values.
func joinStrings(items xpath.Sequence, sep string) string {
	var sb strings.Builder
	for i, it := range items {
		if i > 0 {
			sb.WriteString(sep)
		}
		sb.WriteString(xpath.ItemString(it))
	}
	return sb.String()
}

// contentString evaluates select or a body to a string as xsl:value-of
// and xsl:attribute do.
func (x *executor) contentString(c *xpath.Context, sel *xpath.Expr, body []instr, sep *avt) (string, error) {
	var items xpath.Sequence
	defSep := ""
	if sel != nil {
		v, err := sel.Eval(c)
		if err != nil {
			return "", err
		}
		items = v
		defSep = " "
	} else {
		out := &seqSink{}
		if err := x.run(body, c, out); err != nil {
			return "", err
		}
		// adjacent text nodes are merged before atomization
		var merged xpath.Sequence
		var text strings.Builder
		inText := false
		for _, it := range out.items {
			if n, ok := it.(*dom.Node); ok && n.Kind() == dom.TextNode {
				text.WriteString(n.Value())
				inText = true
				continue
			}
			if inText {
				merged = append(merged, xpath.NewString(text.String()))
				text.Reset()
				inText = false
			}
			merged = append(merged, it)
		}
		if inText {
			merged = append(merged, xpath.NewString(text.String()))
		}
		items = merged
	}
	s := defSep
	if sep != nil {
		var err error
		if s, err = sep.eval(c); err != nil {
			return "", err
		}
	}
	return joinStrings(items, s), nil
}

type valueOfInstr struct {
	sel  *xpath.Expr
	body []instr
	sep  *avt
}

func (v *valueOfInstr) exec(x *executor, c *xpath.Context, out sink) (*xpath.Context, error) {
	s, err := x.contentString(c, v.sel, v.body, v.sep)
	if err != nil {
		return nil, err
	}
	out.text(s)
	return c, nil
}

type ifInstr struct {
	test *xpath.Expr
	body []instr
}

func (i *ifInstr) exec(x *executor, c *xpath.Context, out sink) (*xpath.Context, error) {
	ok, err := i.test.EvalBool(c)
	if err != nil {
		return nil, fmt.Errorf("xsl:if test=%q: %w", i.test, err)
	}
	if ok {
		if err := x.run(i.body, c, out); err != nil {
			return nil, err
		}
	}
	return c, nil
}

type whenClause struct {
	test *xpath.Expr
	body []instr
}

type chooseInstr struct {
	whens        []*whenClause
	otherwise    []instr
	hasOtherwise bool
}

func (ch *chooseInstr) exec(x *executor, c *xpath.Context, out sink) (*xpath.Context, error) {
	for _, w := range ch.whens {
		ok, err := w.test.EvalBool(c)
		if err != nil {
			return nil, fmt.Errorf("xsl:when test=%q: %w", w.test, err)
		}
		if ok {
			return c, x.run(w.body, c, out)
		}
	}
	return c, x.run(ch.otherwise, c, out)
}

type variableInstr struct {
	key  string
	sel  *xpath.Expr
	body []instr
	as   *xpath.SequenceType
}

func (v *variableInstr) exec(x *executor, c *xpath.Context, _ sink) (*xpath.Context, error) {
	val, err := x.value(c, v.sel, v.body, v.as)
	if err != nil {
		return nil, fmt.Errorf("variable $%s: %w", v.key, err)
	}
	return c.Bind(v.key, val), nil
}

type forEachInstr struct {
	sel  *xpath.Expr
	body []instr
	line int
}

func (f *forEachInstr) exec(x *executor, c *xpath.Context, out sink) (*xpath.Context, error) {
	items, err := f.sel.Eval(c)
	if err != nil {
		return nil, fmt.Errorf("xsl:for-each select=%q: %w", f.sel, err)
	}
	saveRule := x.rule
	x.rule = nil
	defer func() { x.rule = saveRule }()
	for i, it := range items {
		if err := x.run(f.body, focus(c, it, i+1, len(items)), out); err != nil {
			return nil, err
		}
	}
	return c, nil
}

type applyTemplatesInstr struct {
	sel     *xpath.Expr
	mode    string
	current bool
	params  []*withParam
	line    int
}

func (a *applyTemplatesInstr) exec(x *executor, c *xpath.Context, out sink) (*xpath.Context, error) {
	var items xpath.Sequence
	if a.sel == nil {
		n, ok := c.Item.(*dom.Node)
		if !ok {
			return nil, &xpath.Error{Code: "XTTE0510", Msg: "xsl:apply-templates without select needs a context node"}
		}
		for _, k := range n.Children() {
			items = append(items, k)
		}
	} else {
		v, err := a.sel.Eval(c)
		if err != nil {
			return nil, fmt.Errorf("xsl:apply-templates select=%q: %w", a.sel, err)
		}
		items = v
	}
	var m *mode
	if a.current {
		m = x.mode
	} else {
		m = x.s.modes[a.mode]
	}
	if m == nil {
		m = &mode{}
	}
	params, err := x.evalParams(c, a.params)
	if err != nil {
		return nil, err
	}
	return c, x.applyTemplates(c, items, m, params, out)
}

type callTemplateInstr struct {
	name   string
	params []*withParam
	line   int
}

func (ct *callTemplateInstr) exec(x *executor, c *xpath.Context, out sink) (*xpath.Context, error) {
	t, ok := x.s.named[ct.name]
	if !ok {
		return nil, &Error{File: x.s.file, Line: ct.line, Code: "XTSE0650", Msg: "no template named " + ct.name}
	}
	params, err := x.evalParams(c, ct.params)
	if err != nil {
		return nil, err
	}
	return c, x.invoke(t, x.rule, x.mode, c, c.Item, c.Pos, c.Size, params, out)
}

type nextMatchInstr struct {
	params []*withParam
	line   int
}

func (nm *nextMatchInstr) exec(x *executor, c *xpath.Context, out sink) (*xpath.Context, error) {
	if x.rule == nil || x.mode == nil {
		return nil, &Error{File: x.s.file, Line: nm.line, Code: "XTDE0560", Msg: "xsl:next-match without a current template rule"}
	}
	n, ok := c.Item.(*dom.Node)
	if !ok {
		return nil, &Error{File: x.s.file, Line: nm.line, Code: "XTDE0560", Msg: "xsl:next-match: the context item is not a node"}
	}
	params, err := x.evalParams(c, nm.params)
	if err != nil {
		return nil, err
	}
	m := x.mode
	idx := x.ruleIndex(m, x.rule)
	r, err := x.findRule(c, m, n, idx, x.rule.t)
	if err != nil {
		return nil, err
	}
	if r == nil {
		return c, x.builtin(c, m, n, c.Pos, c.Size, params, out)
	}
	return c, x.invoke(r.t, r, m, c, n, c.Pos, c.Size, params, out)
}

type avtPart struct {
	lit  string
	expr *xpath.Expr
}

type avt struct{ parts []avtPart }

func (a *avt) eval(c *xpath.Context) (string, error) {
	if len(a.parts) == 1 && a.parts[0].expr == nil {
		return a.parts[0].lit, nil
	}
	var sb strings.Builder
	for _, p := range a.parts {
		if p.expr == nil {
			sb.WriteString(p.lit)
			continue
		}
		v, err := p.expr.Eval(c)
		if err != nil {
			return "", err
		}
		for i, it := range v {
			if i > 0 {
				sb.WriteByte(' ')
			}
			sb.WriteString(xpath.Atomize(it).String())
		}
	}
	return sb.String(), nil
}

type litAttr struct {
	space, prefix, local string
	value                *avt
}

type literalInstr struct {
	space, prefix, local string
	attrs                []litAttr
	body                 []instr
}

func (l *literalInstr) exec(x *executor, c *xpath.Context, out sink) (*xpath.Context, error) {
	out.startElement(l.space, l.prefix, l.local)
	for _, a := range l.attrs {
		v, err := a.value.eval(c)
		if err != nil {
			return nil, err
		}
		if err := out.attribute(a.space, a.prefix, a.local, v); err != nil {
			return nil, err
		}
	}
	if err := x.run(l.body, c, out); err != nil {
		return nil, err
	}
	out.endElement()
	return c, nil
}

func resolveName(c *xpath.Context, nsCtx *dom.Node, name, namespace *avt, isAttr bool) (space, prefix, local string, err error) {
	lex, err := name.eval(c)
	if err != nil {
		return "", "", "", err
	}
	lex = strings.TrimSpace(lex)
	prefix, local, ok := strings.Cut(lex, ":")
	if !ok {
		prefix, local = "", lex
	}
	if namespace != nil {
		space, err = namespace.eval(c)
		return space, prefix, local, err
	}
	if prefix == "" && isAttr {
		return "", "", local, nil
	}
	uri, found := nsCtx.LookupNamespace(prefix)
	if !found {
		return "", "", "", &xpath.Error{Code: "XTDE0830", Msg: "undeclared prefix " + prefix}
	}
	return uri, prefix, local, nil
}

type attributeInstr struct {
	name, namespace *avt
	nsCtx           *dom.Node
	sel             *xpath.Expr
	body            []instr
	sep             *avt
}

func (a *attributeInstr) exec(x *executor, c *xpath.Context, out sink) (*xpath.Context, error) {
	space, prefix, local, err := resolveName(c, a.nsCtx, a.name, a.namespace, true)
	if err != nil {
		return nil, err
	}
	v, err := x.contentString(c, a.sel, a.body, a.sep)
	if err != nil {
		return nil, err
	}
	return c, out.attribute(space, prefix, local, v)
}

type elementInstr struct {
	name, namespace *avt
	nsCtx           *dom.Node
	body            []instr
}

func (e *elementInstr) exec(x *executor, c *xpath.Context, out sink) (*xpath.Context, error) {
	space, prefix, local, err := resolveName(c, e.nsCtx, e.name, e.namespace, false)
	if err != nil {
		return nil, err
	}
	out.startElement(space, prefix, local)
	if err := x.run(e.body, c, out); err != nil {
		return nil, err
	}
	out.endElement()
	return c, nil
}

type commentInstr struct {
	sel  *xpath.Expr
	body []instr
}

func (ci *commentInstr) exec(x *executor, c *xpath.Context, out sink) (*xpath.Context, error) {
	s, err := x.contentString(c, ci.sel, ci.body, nil)
	if err != nil {
		return nil, err
	}
	out.comment(s)
	return c, nil
}

type piInstr struct {
	name *avt
	sel  *xpath.Expr
	body []instr
}

func (p *piInstr) exec(x *executor, c *xpath.Context, out sink) (*xpath.Context, error) {
	name, err := p.name.eval(c)
	if err != nil {
		return nil, err
	}
	s, err := x.contentString(c, p.sel, p.body, nil)
	if err != nil {
		return nil, err
	}
	out.pi(strings.TrimSpace(name), strings.TrimLeft(s, " \t\r\n"))
	return c, nil
}

type copyOfInstr struct{ sel *xpath.Expr }

func (ci *copyOfInstr) exec(_ *executor, c *xpath.Context, out sink) (*xpath.Context, error) {
	v, err := ci.sel.Eval(c)
	if err != nil {
		return nil, err
	}
	for _, it := range v {
		if err := out.copyItem(it); err != nil {
			return nil, err
		}
	}
	return c, nil
}

type sequenceInstr struct{ sel *xpath.Expr }

func (si *sequenceInstr) exec(_ *executor, c *xpath.Context, out sink) (*xpath.Context, error) {
	v, err := si.sel.Eval(c)
	if err != nil {
		return nil, fmt.Errorf("xsl:sequence select=%q: %w", si.sel, err)
	}
	for _, it := range v {
		if err := out.item(it); err != nil {
			return nil, err
		}
	}
	return c, nil
}

type copyInstr struct{ body []instr }

func (ci *copyInstr) exec(x *executor, c *xpath.Context, out sink) (*xpath.Context, error) {
	switch it := c.Item.(type) {
	case *dom.Node:
		switch it.Kind() {
		case dom.ElementNode:
			out.startElement(it.NamespaceURI(), it.Prefix(), it.LocalName())
			if err := x.run(ci.body, c, out); err != nil {
				return nil, err
			}
			out.endElement()
		case dom.DocumentNode:
			if err := x.run(ci.body, c, out); err != nil {
				return nil, err
			}
		default:
			if err := out.copyItem(it); err != nil {
				return nil, err
			}
		}
	case xpath.Atomic:
		if err := out.item(it); err != nil {
			return nil, err
		}
	}
	return c, nil
}

type numberInstr struct {
	level string
	count *xpath.Pattern
}

func (ni *numberInstr) exec(x *executor, c *xpath.Context, out sink) (*xpath.Context, error) {
	n, ok := c.Item.(*dom.Node)
	if !ok {
		return nil, &xpath.Error{Code: "XTTE0990", Msg: "xsl:number needs a context node"}
	}
	matches := func(m *dom.Node) (bool, error) {
		if ni.count != nil {
			return ni.count.Matches(focus(c.ClearVars(), m, 1, 1), m)
		}
		if m.Kind() != n.Kind() {
			return false, nil
		}
		switch m.Kind() {
		case dom.ElementNode, dom.AttributeNode:
			return m.LocalName() == n.LocalName() && m.NamespaceURI() == n.NamespaceURI(), nil
		case dom.ProcessingInstructionNode:
			return m.LocalName() == n.LocalName(), nil
		}
		return true, nil
	}
	position := func(m *dom.Node) (int, error) {
		p := 1
		if parent := m.Parent(); parent != nil && m.Kind() != dom.AttributeNode {
			for _, s := range parent.Children()[:m.Index()] {
				ok, err := matches(s)
				if err != nil {
					return 0, err
				}
				if ok {
					p++
				}
			}
		}
		return p, nil
	}
	var nums []string
	for a := n; a != nil; a = a.Parent() {
		ok, err := matches(a)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		p, err := position(a)
		if err != nil {
			return nil, err
		}
		nums = append(nums, strconv.Itoa(p))
		if ni.level == "single" {
			break
		}
	}
	for i, j := 0, len(nums)-1; i < j; i, j = i+1, j-1 {
		nums[i], nums[j] = nums[j], nums[i]
	}
	out.text(strings.Join(nums, "."))
	return c, nil
}

type messageInstr struct {
	sel       *xpath.Expr
	body      []instr
	terminate bool
	line      int
}

func (mi *messageInstr) exec(x *executor, c *xpath.Context, _ sink) (*xpath.Context, error) {
	if !mi.terminate {
		return c, nil
	}
	s, err := x.contentString(c, mi.sel, mi.body, nil)
	if err != nil {
		return nil, err
	}
	return nil, &Error{File: x.s.file, Line: mi.line, Code: "XTMM9000", Msg: "xsl:message terminated the transformation: " + s}
}

// call invokes a stylesheet function.
func (f *function) call(c *xpath.Context, args []xpath.Sequence) (xpath.Sequence, error) {
	x, ok := c.Dyn.Extra.(*executor)
	if !ok {
		return nil, &xpath.Error{Code: "XPDY0002", Msg: "stylesheet function called outside a transformation"}
	}
	x.depth++
	defer func() { x.depth-- }()
	if x.depth > maxDepth {
		return nil, &xpath.Error{Code: "XTDE0000", Msg: "function recursion too deep in " + f.local}
	}
	fc := &xpath.Context{Dyn: c.Dyn}
	for i, p := range f.params {
		v := args[i]
		if p.as != nil {
			var err error
			if v, err = p.as.Convert(v); err != nil {
				return nil, fmt.Errorf("function %s, parameter $%s: %w", f.local, p.key, err)
			}
		}
		fc = fc.Bind(p.key, v)
	}
	saveRule, saveMode := x.rule, x.mode
	x.rule, x.mode = nil, nil
	out := &seqSink{}
	err := x.run(f.body, fc, out)
	x.rule, x.mode = saveRule, saveMode
	if err != nil {
		return nil, err
	}
	res := out.items
	if f.as != nil {
		return f.as.Convert(res)
	}
	return res, nil
}

// xsltFunction returns the XSLT specific functions.
func (s *Stylesheet) xsltFunction(local string, arity int) *xpath.Function {
	switch {
	case local == "current" && arity == 0:
		return &xpath.Function{Name: local, Call: func(c *xpath.Context, _ []xpath.Sequence) (xpath.Sequence, error) {
			if c.Current == nil {
				return nil, &xpath.Error{Code: "XTDE1360", Msg: "current() is absent"}
			}
			return xpath.Sequence{c.Current}, nil
		}}
	case local == "document" && (arity == 1 || arity == 2):
		return &xpath.Function{Name: local, MinArgs: 1, MaxArgs: 2, Call: func(c *xpath.Context, args []xpath.Sequence) (xpath.Sequence, error) {
			var res []*dom.Node
			for _, it := range args[0] {
				base := s.file
				if n, ok := it.(*dom.Node); ok && n.Tree().BaseURI() != "" {
					base = n.Tree().BaseURI()
				}
				uri := xpath.Atomize(it).String()
				if uri == "" {
					return nil, &xpath.Error{Code: "XTDE1162", Msg: "document('') is not supported"}
				}
				d, err := s.document(uri, base)
				if err != nil {
					return nil, &xpath.Error{Code: "FODC0002", Msg: fmt.Sprintf("document(%q): %v", uri, err)}
				}
				res = append(res, d)
			}
			seq := make(xpath.Sequence, len(res))
			for i, n := range res {
				seq[i] = n
			}
			return seq, nil
		}}
	case local == "system-property" && arity == 1:
		return &xpath.Function{Name: local, Call: func(_ *xpath.Context, args []xpath.Sequence) (xpath.Sequence, error) {
			name := ""
			if len(args[0]) == 1 {
				name = xpath.Atomize(args[0][0]).String()
			}
			v := ""
			switch strings.TrimPrefix(name, "xsl:") {
			case "version":
				v = "2.0"
			case "vendor":
				v = "worldiety"
			case "vendor-url":
				v = "https://github.com/worldiety/einvoice-validator"
			case "product-name":
				v = "einvoice-validator"
			case "product-version":
				v = "1"
			case "is-schema-aware", "supports-serialization", "supports-backwards-compatibility":
				v = "no"
			}
			return xpath.Sequence{xpath.NewString(v)}, nil
		}}
	case local == "generate-id" && arity <= 1:
		return &xpath.Function{Name: local, Call: func(c *xpath.Context, args []xpath.Sequence) (xpath.Sequence, error) {
			var it xpath.Item = c.Item
			if len(args) == 1 {
				if len(args[0]) == 0 {
					return xpath.Sequence{xpath.NewString("")}, nil
				}
				it = args[0][0]
			}
			n, ok := it.(*dom.Node)
			if !ok {
				return nil, &xpath.Error{Code: "XPTY0004", Msg: "generate-id() needs a node"}
			}
			return xpath.Sequence{xpath.NewString(fmt.Sprintf("d%de%d", n.Tree().ID(), n.Order()))}, nil
		}}
	}
	return nil
}
