package xpath

import (
	"math/big"
	"strconv"
	"strings"

	"github.com/worldiety/einvoice-validator/internal/dom"
)

// StaticContext holds what the compilation of an expression needs.
type StaticContext struct {
	// Namespaces maps prefixes to namespace URIs.
	Namespaces map[string]string
	// DefaultElementNamespace applies to unprefixed element name tests.
	DefaultElementNamespace string
	// Functions resolves functions beyond the built-in library, e.g. XSLT
	// functions and stylesheet functions. May be nil.
	Functions FunctionLibrary
}

// FunctionLibrary resolves functions by expanded name and arity.
type FunctionLibrary interface {
	Lookup(ns, local string, arity int) *Function
}

// Function is a callable function.
type Function struct {
	Name    string
	MinArgs int
	MaxArgs int // -1 for unbounded
	// Call evaluates the function with evaluated arguments.
	Call func(c *Context, args []Sequence) (Sequence, error)
	// FocusDependent marks functions that use the context item when
	// called without arguments (only informative).
	FocusDependent bool
}

// Expr is a compiled XPath expression.
type Expr struct {
	src  string
	root expr
}

// String returns the source of the expression.
func (e *Expr) String() string { return e.src }

// Compile parses an XPath 2.0 expression.
func Compile(src string, sc *StaticContext) (*Expr, error) {
	p, err := newParser(src, sc)
	if err != nil {
		return nil, err
	}
	e, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	if p.peek().kind != tEOF {
		return nil, p.errUnexpected()
	}
	return &Expr{src: src, root: e}, nil
}

// CompilePattern parses an XSLT 2.0 match pattern.
func CompilePattern(src string, sc *StaticContext) (*Pattern, error) {
	p, err := newParser(src, sc)
	if err != nil {
		return nil, err
	}
	pat, err := p.parsePattern()
	if err != nil {
		return nil, err
	}
	if p.peek().kind != tEOF {
		return nil, p.errUnexpected()
	}
	pat.src = src
	return pat, nil
}

// CompileSequenceType parses a sequence type such as "xs:decimal?".
func CompileSequenceType(src string, sc *StaticContext) (*SequenceType, error) {
	p, err := newParser(src, sc)
	if err != nil {
		return nil, err
	}
	st, err := p.parseSequenceType()
	if err != nil {
		return nil, err
	}
	if p.peek().kind != tEOF {
		return nil, p.errUnexpected()
	}
	return st, nil
}

type parser struct {
	src  string
	toks []token
	pos  int
	sc   *StaticContext
}

func newParser(src string, sc *StaticContext) (*parser, error) {
	toks, err := lex(src)
	if err != nil {
		return nil, err
	}
	if sc == nil {
		sc = &StaticContext{}
	}
	return &parser{src: src, toks: toks, sc: sc}, nil
}

func (p *parser) peek() token { return p.toks[p.pos] }
func (p *parser) peekN(n int) token {
	if p.pos+n < len(p.toks) {
		return p.toks[p.pos+n]
	}
	return p.toks[len(p.toks)-1]
}
func (p *parser) advance() token { t := p.toks[p.pos]; p.pos++; return t }

func (p *parser) isSym(v string) bool {
	t := p.peek()
	return t.kind == tSym && t.val == v
}

func (p *parser) isName(v string) bool {
	t := p.peek()
	return t.kind == tName && t.val == v
}

func (p *parser) errUnexpected() error {
	t := p.peek()
	if t.kind == tEOF {
		return errorf("XPST0003", "unexpected end of expression %q", p.src)
	}
	return errorf("XPST0003", "unexpected %q at %d in %q", t.val, t.pos, p.src)
}

func (p *parser) expectSym(v string) error {
	if !p.isSym(v) {
		return p.errUnexpected()
	}
	p.pos++
	return nil
}

func (p *parser) expectName(v string) error {
	if !p.isName(v) {
		return p.errUnexpected()
	}
	p.pos++
	return nil
}

func (p *parser) resolvePrefix(prefix string) (string, error) {
	switch prefix {
	case "xml":
		return dom.XMLNamespace, nil
	}
	if uri, ok := p.sc.Namespaces[prefix]; ok {
		return uri, nil
	}
	switch prefix {
	case "xs":
		return XSNamespace, nil
	case "fn":
		return FnNamespace, nil
	}
	return "", errorf("XPST0081", "undeclared namespace prefix %q in %q", prefix, p.src)
}

// qname resolves a lexical QName. Unprefixed names get defaultNS.
func (p *parser) qname(lex, defaultNS string) (ns, local string, err error) {
	prefix, local, ok := strings.Cut(lex, ":")
	if !ok {
		return defaultNS, lex, nil
	}
	ns, err = p.resolvePrefix(prefix)
	return ns, local, err
}

// Expr ::= ExprSingle ("," ExprSingle)*
func (p *parser) parseExpr() (expr, error) {
	e, err := p.parseExprSingle()
	if err != nil {
		return nil, err
	}
	if !p.isSym(",") {
		return e, nil
	}
	items := []expr{e}
	for p.isSym(",") {
		p.pos++
		e, err := p.parseExprSingle()
		if err != nil {
			return nil, err
		}
		items = append(items, e)
	}
	return &seqExpr{items: items}, nil
}

func (p *parser) parseExprSingle() (expr, error) {
	t := p.peek()
	if t.kind == tName && p.peekN(1).kind == tSym && p.peekN(1).val == "$" {
		switch t.val {
		case "for":
			return p.parseFor()
		case "some", "every":
			return p.parseQuantified()
		}
	}
	if t.kind == tName && t.val == "if" && p.peekN(1).kind == tSym && p.peekN(1).val == "(" {
		return p.parseIf()
	}
	return p.parseOr()
}

func (p *parser) parseVarName() (string, error) {
	if err := p.expectSym("$"); err != nil {
		return "", err
	}
	t := p.peek()
	if t.kind != tName || strings.Contains(t.val, "*") {
		return "", p.errUnexpected()
	}
	p.pos++
	ns, local, err := p.qname(t.val, "")
	if err != nil {
		return "", err
	}
	return varKey(ns, local), nil
}

// VarKey returns the key under which a variable is bound.
func VarKey(ns, local string) string { return varKey(ns, local) }

func varKey(ns, local string) string {
	if ns == "" {
		return local
	}
	return "{" + ns + "}" + local
}

func (p *parser) parseBindings(kw string) ([]forBinding, error) {
	var bs []forBinding
	for {
		name, err := p.parseVarName()
		if err != nil {
			return nil, err
		}
		if err := p.expectName("in"); err != nil {
			return nil, err
		}
		in, err := p.parseExprSingle()
		if err != nil {
			return nil, err
		}
		bs = append(bs, forBinding{key: name, in: in})
		if !p.isSym(",") {
			break
		}
		p.pos++
	}
	if err := p.expectName(kw); err != nil {
		return nil, err
	}
	return bs, nil
}

func (p *parser) parseFor() (expr, error) {
	p.pos++ // for
	bs, err := p.parseBindings("return")
	if err != nil {
		return nil, err
	}
	ret, err := p.parseExprSingle()
	if err != nil {
		return nil, err
	}
	return &forExpr{bindings: bs, ret: ret}, nil
}

func (p *parser) parseQuantified() (expr, error) {
	every := p.advance().val == "every"
	bs, err := p.parseBindings("satisfies")
	if err != nil {
		return nil, err
	}
	sat, err := p.parseExprSingle()
	if err != nil {
		return nil, err
	}
	return &quantExpr{every: every, bindings: bs, sat: sat}, nil
}

func (p *parser) parseIf() (expr, error) {
	p.pos++ // if
	if err := p.expectSym("("); err != nil {
		return nil, err
	}
	cond, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	if err := p.expectSym(")"); err != nil {
		return nil, err
	}
	if err := p.expectName("then"); err != nil {
		return nil, err
	}
	then, err := p.parseExprSingle()
	if err != nil {
		return nil, err
	}
	if err := p.expectName("else"); err != nil {
		return nil, err
	}
	els, err := p.parseExprSingle()
	if err != nil {
		return nil, err
	}
	return &ifExpr{cond: cond, then: then, els: els}, nil
}

func (p *parser) parseOr() (expr, error) {
	e, err := p.parseAnd()
	if err != nil {
		return nil, err
	}
	for p.isName("or") {
		p.pos++
		r, err := p.parseAnd()
		if err != nil {
			return nil, err
		}
		e = &orExpr{a: e, b: r}
	}
	return e, nil
}

func (p *parser) parseAnd() (expr, error) {
	e, err := p.parseComparison()
	if err != nil {
		return nil, err
	}
	for p.isName("and") {
		p.pos++
		r, err := p.parseComparison()
		if err != nil {
			return nil, err
		}
		e = &andExpr{a: e, b: r}
	}
	return e, nil
}

func (p *parser) parseComparison() (expr, error) {
	e, err := p.parseRange()
	if err != nil {
		return nil, err
	}
	t := p.peek()
	switch {
	case t.kind == tSym && (t.val == "=" || t.val == "!=" || t.val == "<" || t.val == "<=" || t.val == ">" || t.val == ">="):
		p.pos++
		r, err := p.parseRange()
		if err != nil {
			return nil, err
		}
		return &generalCmp{op: t.val, a: e, b: r}, nil
	case t.kind == tName && (t.val == "eq" || t.val == "ne" || t.val == "lt" || t.val == "le" || t.val == "gt" || t.val == "ge"):
		p.pos++
		r, err := p.parseRange()
		if err != nil {
			return nil, err
		}
		return &valueCmp{op: t.val, a: e, b: r}, nil
	case t.kind == tName && t.val == "is", t.kind == tSym && (t.val == "<<" || t.val == ">>"):
		p.pos++
		r, err := p.parseRange()
		if err != nil {
			return nil, err
		}
		return &nodeCmp{op: t.val, a: e, b: r}, nil
	}
	return e, nil
}

func (p *parser) parseRange() (expr, error) {
	e, err := p.parseAdditive()
	if err != nil {
		return nil, err
	}
	if p.isName("to") {
		p.pos++
		r, err := p.parseAdditive()
		if err != nil {
			return nil, err
		}
		return &rangeExpr{a: e, b: r}, nil
	}
	return e, nil
}

func (p *parser) parseAdditive() (expr, error) {
	e, err := p.parseMultiplicative()
	if err != nil {
		return nil, err
	}
	for p.isSym("+") || p.isSym("-") {
		op := p.advance().val
		r, err := p.parseMultiplicative()
		if err != nil {
			return nil, err
		}
		e = &arithExpr{op: op, a: e, b: r}
	}
	return e, nil
}

func (p *parser) parseMultiplicative() (expr, error) {
	e, err := p.parseUnion()
	if err != nil {
		return nil, err
	}
	for {
		var op string
		switch {
		case p.isSym("*"):
			op = "*"
		case p.isName("div"), p.isName("idiv"), p.isName("mod"):
			op = p.peek().val
		default:
			return e, nil
		}
		p.pos++
		r, err := p.parseUnion()
		if err != nil {
			return nil, err
		}
		e = &arithExpr{op: op, a: e, b: r}
	}
}

func (p *parser) parseUnion() (expr, error) {
	e, err := p.parseIntersect()
	if err != nil {
		return nil, err
	}
	for p.isName("union") || p.isSym("|") {
		p.pos++
		r, err := p.parseIntersect()
		if err != nil {
			return nil, err
		}
		e = &setExpr{op: "union", a: e, b: r}
	}
	return e, nil
}

func (p *parser) parseIntersect() (expr, error) {
	e, err := p.parseInstanceOf()
	if err != nil {
		return nil, err
	}
	for p.isName("intersect") || p.isName("except") {
		op := p.advance().val
		r, err := p.parseInstanceOf()
		if err != nil {
			return nil, err
		}
		e = &setExpr{op: op, a: e, b: r}
	}
	return e, nil
}

func (p *parser) parseInstanceOf() (expr, error) {
	e, err := p.parseTreat()
	if err != nil {
		return nil, err
	}
	if p.isName("instance") && p.peekN(1).kind == tName && p.peekN(1).val == "of" {
		p.pos += 2
		st, err := p.parseSequenceType()
		if err != nil {
			return nil, err
		}
		return &instanceOfExpr{e: e, st: st}, nil
	}
	return e, nil
}

func (p *parser) parseTreat() (expr, error) {
	e, err := p.parseCastable()
	if err != nil {
		return nil, err
	}
	if p.isName("treat") && p.peekN(1).kind == tName && p.peekN(1).val == "as" {
		p.pos += 2
		st, err := p.parseSequenceType()
		if err != nil {
			return nil, err
		}
		return &treatExpr{e: e, st: st}, nil
	}
	return e, nil
}

func (p *parser) parseSingleType() (Type, bool, error) {
	t := p.peek()
	if t.kind != tName {
		return 0, false, p.errUnexpected()
	}
	p.pos++
	ns, local, err := p.qname(t.val, "")
	if err != nil {
		return 0, false, err
	}
	if ns != XSNamespace {
		return 0, false, errorf("XPST0051", "unknown atomic type %s", t.val)
	}
	typ, ok := TypeByName(local)
	if !ok {
		return 0, false, errorf("XPST0051", "unknown atomic type %s", t.val)
	}
	opt := false
	if p.isSym("?") {
		p.pos++
		opt = true
	}
	return typ, opt, nil
}

func (p *parser) parseCastable() (expr, error) {
	e, err := p.parseCast()
	if err != nil {
		return nil, err
	}
	if p.isName("castable") && p.peekN(1).kind == tName && p.peekN(1).val == "as" {
		p.pos += 2
		t, opt, err := p.parseSingleType()
		if err != nil {
			return nil, err
		}
		return &castableExpr{e: e, t: t, optional: opt}, nil
	}
	return e, nil
}

func (p *parser) parseCast() (expr, error) {
	e, err := p.parseUnary()
	if err != nil {
		return nil, err
	}
	if p.isName("cast") && p.peekN(1).kind == tName && p.peekN(1).val == "as" {
		p.pos += 2
		t, opt, err := p.parseSingleType()
		if err != nil {
			return nil, err
		}
		return &castExpr{e: e, t: t, optional: opt}, nil
	}
	return e, nil
}

func (p *parser) parseUnary() (expr, error) {
	neg := false
	any := false
	for p.isSym("-") || p.isSym("+") {
		any = true
		if p.advance().val == "-" {
			neg = !neg
		}
	}
	e, err := p.parsePath()
	if err != nil {
		return nil, err
	}
	if any {
		return &unaryExpr{neg: neg, e: e}, nil
	}
	return e, nil
}

// startsStep reports whether the next token can start a step expression.
func (p *parser) startsStep() bool {
	t := p.peek()
	switch t.kind {
	case tName, tString, tInteger, tDecimal, tDouble:
		return true
	case tSym:
		switch t.val {
		case "*", "@", ".", "..", "$", "(":
			return true
		}
	}
	return false
}

func (p *parser) parsePath() (expr, error) {
	path := &pathExpr{}
	switch {
	case p.isSym("/"):
		p.pos++
		path.abs = 1
		if !p.startsStep() {
			return path, nil
		}
	case p.isSym("//"):
		p.pos++
		path.abs = 1
		path.steps = append(path.steps, descendantOrSelfStep())
	}
	first, err := p.parseStep()
	if err != nil {
		return nil, err
	}
	if path.abs == 0 {
		if f, ok := first.(*filterStep); ok && !p.isSym("/") && !p.isSym("//") {
			// a primary expression alone
			if len(f.preds) == 0 {
				return f.primary, nil
			}
			return f, nil
		}
		if f, ok := first.(*filterStep); ok {
			path.head = f
		} else {
			path.steps = append(path.steps, first)
		}
	} else {
		path.steps = append(path.steps, first)
	}
	for p.isSym("/") || p.isSym("//") {
		if p.advance().val == "//" {
			path.steps = append(path.steps, descendantOrSelfStep())
		}
		s, err := p.parseStep()
		if err != nil {
			return nil, err
		}
		path.steps = append(path.steps, s)
	}
	path = optimize(path)
	path.shared = path.abs == 1 && contextFree(path, nil)
	if path.abs == 1 || fixedDocument(path.head) {
		for _, s := range path.steps {
			if !contextFree(s, nil) {
				break
			}
			path.sharedSteps++
		}
		path.sharedHead = path.head != nil
	}
	return path, nil
}

func descendantOrSelfStep() *axisStep {
	return &axisStep{axis: axDescendantOrSelf, test: &nodeTest{kind: testAnyNode}}
}

var axisNames = map[string]axis{
	"child": axChild, "descendant": axDescendant, "attribute": axAttribute, "self": axSelf,
	"descendant-or-self": axDescendantOrSelf, "following-sibling": axFollowingSibling,
	"following": axFollowing, "namespace": axNamespace, "parent": axParent, "ancestor": axAncestor,
	"preceding-sibling": axPrecedingSibling, "preceding": axPreceding, "ancestor-or-self": axAncestorOrSelf,
}

var kindTestNames = map[string]bool{
	"node": true, "text": true, "comment": true, "processing-instruction": true, "element": true,
	"attribute": true, "document-node": true, "schema-element": true, "schema-attribute": true,
	"item": true, "empty-sequence": true,
}

func (p *parser) parseStep() (step, error) {
	t := p.peek()
	switch {
	case t.kind == tSym && t.val == "..":
		p.pos++
		return p.withPreds(&axisStep{axis: axParent, test: &nodeTest{kind: testAnyNode}})
	case t.kind == tSym && t.val == "@":
		p.pos++
		test, err := p.parseNodeTest(axAttribute)
		if err != nil {
			return nil, err
		}
		return p.withPreds(&axisStep{axis: axAttribute, test: test})
	case t.kind == tName && p.peekN(1).kind == tSym && p.peekN(1).val == "::":
		ax, ok := axisNames[t.val]
		if !ok {
			return nil, errorf("XPST0003", "unknown axis %s in %q", t.val, p.src)
		}
		p.pos += 2
		test, err := p.parseNodeTest(ax)
		if err != nil {
			return nil, err
		}
		return p.withPreds(&axisStep{axis: ax, test: test})
	case t.kind == tSym && t.val == "*", t.kind == tName && !p.isFunctionCall():
		test, err := p.parseNodeTest(axChild)
		if err != nil {
			return nil, err
		}
		ax := axChild
		if test.kind == testAttribute {
			ax = axAttribute
		}
		return p.withPreds(&axisStep{axis: ax, test: test})
	}
	prim, err := p.parsePrimary()
	if err != nil {
		return nil, err
	}
	fs := &filterStep{primary: prim}
	for p.isSym("[") {
		pred, err := p.parsePredicate()
		if err != nil {
			return nil, err
		}
		fs.preds = append(fs.preds, pred)
	}
	return fs, nil
}

// isFunctionCall reports whether a name token starts a function call or
// another primary expression (not a name test or kind test).
func (p *parser) isFunctionCall() bool {
	t := p.peek()
	if t.kind != tName || !(p.peekN(1).kind == tSym && p.peekN(1).val == "(") {
		return false
	}
	return !kindTestNames[t.val] && t.val != "if" && t.val != "typeswitch"
}

func (p *parser) withPreds(s *axisStep) (step, error) {
	for p.isSym("[") {
		pred, err := p.parsePredicate()
		if err != nil {
			return nil, err
		}
		s.preds = append(s.preds, pred)
	}
	s.key = newKeyPred(s)
	return s, nil
}

func (p *parser) parsePredicate() (expr, error) {
	p.pos++ // [
	e, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	if err := p.expectSym("]"); err != nil {
		return nil, err
	}
	return e, nil
}

func (p *parser) parseNodeTest(ax axis) (*nodeTest, error) {
	t := p.peek()
	if t.kind == tName && kindTestNames[t.val] && p.peekN(1).kind == tSym && p.peekN(1).val == "(" {
		return p.parseKindTest()
	}
	if t.kind == tSym && t.val == "*" {
		p.pos++
		return &nodeTest{kind: testName, anyNS: true, anyLocal: true}, nil
	}
	if t.kind != tName {
		return nil, p.errUnexpected()
	}
	p.pos++
	switch {
	case strings.HasPrefix(t.val, "*:"):
		return &nodeTest{kind: testName, anyNS: true, local: t.val[2:]}, nil
	case strings.HasSuffix(t.val, ":*"):
		ns, err := p.resolvePrefix(strings.TrimSuffix(t.val, ":*"))
		if err != nil {
			return nil, err
		}
		return &nodeTest{kind: testName, ns: ns, anyLocal: true}, nil
	}
	def := p.sc.DefaultElementNamespace
	if ax == axAttribute {
		def = ""
	}
	ns, local, err := p.qname(t.val, def)
	if err != nil {
		return nil, err
	}
	return &nodeTest{kind: testName, ns: ns, local: local}, nil
}

func (p *parser) parseKindTest() (*nodeTest, error) {
	name := p.advance().val
	p.pos++ // (
	nt := &nodeTest{}
	switch name {
	case "node":
		nt.kind = testAnyNode
	case "text":
		nt.kind = testText
	case "comment":
		nt.kind = testComment
	case "processing-instruction":
		nt.kind = testPI
		if t := p.peek(); t.kind == tName || t.kind == tString {
			p.pos++
			nt.local = strings.TrimSpace(t.val)
			nt.hasName = true
		}
	case "element", "attribute", "schema-element", "schema-attribute":
		nt.kind = testElement
		if name == "attribute" || name == "schema-attribute" {
			nt.kind = testAttribute
		}
		nt.anyNS, nt.anyLocal = true, true
		if t := p.peek(); t.kind == tName || (t.kind == tSym && t.val == "*") {
			p.pos++
			if t.val != "*" {
				def := p.sc.DefaultElementNamespace
				if nt.kind == testAttribute {
					def = ""
				}
				ns, local, err := p.qname(t.val, def)
				if err != nil {
					return nil, err
				}
				nt.ns, nt.local, nt.anyNS, nt.anyLocal = ns, local, false, false
			}
			if p.isSym(",") {
				// type annotation: accept only untyped/anyType variants
				p.pos++
				if p.peek().kind != tName {
					return nil, p.errUnexpected()
				}
				p.pos++
				if p.isSym("?") {
					p.pos++
				}
			}
		}
	case "document-node":
		nt.kind = testDocument
		if p.isName("element") || p.isName("schema-element") {
			inner, err := p.parseKindTest()
			if err != nil {
				return nil, err
			}
			nt.inner = inner
		}
	default:
		return nil, errorf("XPST0003", "%s() is not a node test in %q", name, p.src)
	}
	if err := p.expectSym(")"); err != nil {
		return nil, err
	}
	return nt, nil
}

func (p *parser) parsePrimary() (expr, error) {
	t := p.peek()
	switch t.kind {
	case tString:
		p.pos++
		return &literal{v: single(NewString(t.val))}, nil
	case tInteger:
		p.pos++
		i, ok := new(big.Int).SetString(t.val, 10)
		if !ok {
			return nil, errorf("XPST0003", "invalid integer %s", t.val)
		}
		return &literal{v: single(Integer{TInteger, i})}, nil
	case tDecimal:
		p.pos++
		d, ok := ParseDecimal(t.val)
		if !ok {
			return nil, errorf("XPST0003", "invalid decimal %s", t.val)
		}
		return &literal{v: single(DecimalValue{d})}, nil
	case tDouble:
		p.pos++
		f, err := strconv.ParseFloat(t.val, 64)
		if err != nil {
			return nil, errorf("XPST0003", "invalid double %s", t.val)
		}
		return &literal{v: single(Double(f))}, nil
	case tSym:
		switch t.val {
		case "$":
			key, err := p.parseVarName()
			if err != nil {
				return nil, err
			}
			return &varRef{key: key}, nil
		case "(":
			p.pos++
			if p.isSym(")") {
				p.pos++
				return &literal{v: nil}, nil
			}
			e, err := p.parseExpr()
			if err != nil {
				return nil, err
			}
			if err := p.expectSym(")"); err != nil {
				return nil, err
			}
			return &parenExpr{e: e}, nil
		case ".":
			p.pos++
			return &contextItem{}, nil
		}
	case tName:
		if p.isFunctionCall() {
			return p.parseFunctionCall()
		}
	}
	return nil, p.errUnexpected()
}

func (p *parser) parseFunctionCall() (expr, error) {
	name := p.advance().val
	p.pos++ // (
	var args []expr
	if !p.isSym(")") {
		for {
			a, err := p.parseExprSingle()
			if err != nil {
				return nil, err
			}
			args = append(args, a)
			if !p.isSym(",") {
				break
			}
			p.pos++
		}
	}
	if err := p.expectSym(")"); err != nil {
		return nil, err
	}
	ns, local, err := p.qname(name, FnNamespace)
	if err != nil {
		return nil, err
	}
	// constructor functions
	if ns == XSNamespace {
		t, ok := TypeByName(local)
		if !ok || t == TAnyAtomic || t == TNOTATION {
			return nil, errorf("XPST0017", "unknown function %s#%d", name, len(args))
		}
		if len(args) != 1 {
			return nil, errorf("XPST0017", "constructor function %s takes one argument", name)
		}
		return &castExpr{e: args[0], t: t, optional: true}, nil
	}
	var fn *Function
	if p.sc.Functions != nil {
		fn = p.sc.Functions.Lookup(ns, local, len(args))
	}
	if fn == nil && ns == FnNamespace {
		fn = builtin(local, len(args))
	}
	if fn == nil {
		return nil, errorf("XPST0017", "unknown function %s#%d in %q", name, len(args), p.src)
	}
	return &funcCall{name: name, ns: ns, local: local, fn: fn, args: args}, nil
}

// SequenceType is a parsed sequence type.
type SequenceType struct {
	empty bool
	atom  Type
	isAtm bool
	node  *nodeTest // nil with !isAtm means item()
	occ   byte      // 0, '?', '*', '+'
}

func (p *parser) parseSequenceType() (*SequenceType, error) {
	st := &SequenceType{}
	t := p.peek()
	switch {
	case t.kind == tName && t.val == "empty-sequence" && p.peekN(1).kind == tSym && p.peekN(1).val == "(":
		p.pos += 2
		if err := p.expectSym(")"); err != nil {
			return nil, err
		}
		st.empty = true
		return st, nil
	case t.kind == tName && t.val == "item" && p.peekN(1).kind == tSym && p.peekN(1).val == "(":
		p.pos += 2
		if err := p.expectSym(")"); err != nil {
			return nil, err
		}
	case t.kind == tName && kindTestNames[t.val] && p.peekN(1).kind == tSym && p.peekN(1).val == "(":
		nt, err := p.parseKindTest()
		if err != nil {
			return nil, err
		}
		st.node = nt
	case t.kind == tName:
		typ, _, err := p.parseSingleTypeNoOpt()
		if err != nil {
			return nil, err
		}
		st.atom, st.isAtm = typ, true
	default:
		return nil, p.errUnexpected()
	}
	if t := p.peek(); t.kind == tSym && (t.val == "?" || t.val == "*" || t.val == "+") {
		p.pos++
		st.occ = t.val[0]
	}
	return st, nil
}

func (p *parser) parseSingleTypeNoOpt() (Type, bool, error) {
	t := p.advance()
	ns, local, err := p.qname(t.val, "")
	if err != nil {
		return 0, false, err
	}
	if ns != XSNamespace {
		return 0, false, errorf("XPST0051", "unknown type %s", t.val)
	}
	typ, ok := TypeByName(local)
	if !ok {
		if local == "anyAtomicType" {
			return TAnyAtomic, false, nil
		}
		return 0, false, errorf("XPST0051", "unknown type %s", t.val)
	}
	return typ, false, nil
}
