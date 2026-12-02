package xpath

import (
	"math/big"
	"slices"
	"time"

	"github.com/worldiety/einvoice-validator/internal/dom"
)

// Dynamic is the part of the dynamic context shared by all evaluations of
// one transformation.
type Dynamic struct {
	// Global resolves variables that are not bound locally.
	Global func(key string) (Sequence, error)
	// Now is the current dateTime; the zero value means time.Now() at first use.
	Now time.Time
	// ImplicitTimezone in minutes east of UTC.
	ImplicitTimezone int
	// Document loads a document for fn:doc and XSLT document().
	Document func(uri, base string) (*dom.Node, error)
	// Extra carries host specific state (e.g. the XSLT executor).
	Extra any

	paths     map[sharedKey]Sequence
	indexes   map[indexKey]*keyIndex
	indexSeen map[indexKey]bool
	// patternPreds keeps the results of cacheable pattern predicates.
	patternPreds map[patternPredKey]bool
}

type sharedKey struct {
	p    *pathExpr
	root *dom.Node
}

// sharedPath returns the value of an absolute path that depends on the
// document only, evaluating it at the first use. Schematron rules test
// such paths (like //ram:ApplicableTradeTax) once per context node, which
// would otherwise make validation quadratic in the number of invoice lines.
func (d *Dynamic) sharedPath(p *pathExpr, root *dom.Node, eval func() (Sequence, error)) (Sequence, error) {
	k := sharedKey{p, root}
	if v, ok := d.paths[k]; ok {
		return v, nil
	}
	v, err := eval()
	if err != nil {
		return nil, err
	}
	v = slices.Clip(v)
	if d.paths == nil {
		d.paths = map[sharedKey]Sequence{}
	}
	d.paths[k] = v
	return v, nil
}

// Context is the focus and variable bindings of an evaluation.
type Context struct {
	Item Item
	Pos  int
	Size int
	// Current is the XSLT current item.
	Current Item
	vars    *binding
	Dyn     *Dynamic
}

type binding struct {
	key  string
	val  Sequence
	next *binding
}

// NewContext returns a context with the given item as focus.
func NewContext(item Item, dyn *Dynamic) *Context {
	if dyn == nil {
		dyn = &Dynamic{}
	}
	return &Context{Item: item, Pos: 1, Size: 1, Current: item, Dyn: dyn}
}

// Bind returns a copy of c with a variable bound.
func (c *Context) Bind(key string, val Sequence) *Context {
	n := *c
	n.vars = &binding{key: key, val: val, next: c.vars}
	return &n
}

// WithFocus returns a copy of c with another focus.
func (c *Context) WithFocus(item Item, pos, size int) *Context {
	n := *c
	n.Item, n.Pos, n.Size = item, pos, size
	return &n
}

// ClearVars returns a copy of c without local variables (for function
// bodies and templates).
func (c *Context) ClearVars() *Context {
	n := *c
	n.vars = nil
	return &n
}

func (c *Context) lookup(key string) (Sequence, error) {
	for b := c.vars; b != nil; b = b.next {
		if b.key == key {
			return b.val, nil
		}
	}
	if c.Dyn.Global != nil {
		return c.Dyn.Global(key)
	}
	return nil, errorf("XPST0008", "variable $%s is not declared", key)
}

// Eval evaluates the expression.
func (e *Expr) Eval(c *Context) (Sequence, error) { return e.root.eval(c) }

// EvalBool evaluates the expression to its effective boolean value.
func (e *Expr) EvalBool(c *Context) (bool, error) {
	s, err := e.root.eval(c)
	if err != nil {
		return false, err
	}
	return EBV(s)
}

type expr interface {
	eval(c *Context) (Sequence, error)
}

type literal struct{ v Sequence }

func (l *literal) eval(*Context) (Sequence, error) { return l.v, nil }

type varRef struct{ key string }

func (v *varRef) eval(c *Context) (Sequence, error) { return c.lookup(v.key) }

type contextItem struct{}

func (contextItem) eval(c *Context) (Sequence, error) {
	if c.Item == nil {
		return nil, errorf("XPDY0002", "the context item is absent")
	}
	return single(c.Item), nil
}

type parenExpr struct{ e expr }

func (p *parenExpr) eval(c *Context) (Sequence, error) { return p.e.eval(c) }

type seqExpr struct{ items []expr }

func (s *seqExpr) eval(c *Context) (Sequence, error) {
	var res Sequence
	for _, e := range s.items {
		v, err := e.eval(c)
		if err != nil {
			return nil, err
		}
		res = append(res, v...)
	}
	return res, nil
}

type rangeExpr struct{ a, b expr }

func (r *rangeExpr) eval(c *Context) (Sequence, error) {
	lo, err := evalOptionalInteger(c, r.a)
	if err != nil || lo == nil {
		return nil, err
	}
	hi, err := evalOptionalInteger(c, r.b)
	if err != nil || hi == nil {
		return nil, err
	}
	if lo.Cmp(hi) > 0 {
		return nil, nil
	}
	n := new(big.Int).Sub(hi, lo).Int64() + 1
	if n > 10_000_000 {
		return nil, errorf("XPDY0130", "range of %d items is too large", n)
	}
	res := make(Sequence, 0, n)
	l := lo.Int64()
	for i := range n {
		res = append(res, NewInteger(l+i))
	}
	return res, nil
}

func evalOptionalInteger(c *Context, e expr) (*big.Int, error) {
	s, err := e.eval(c)
	if err != nil {
		return nil, err
	}
	if len(s) == 0 {
		return nil, nil
	}
	if len(s) > 1 {
		return nil, errorf("XPTY0004", "a sequence of %d items is not an integer", len(s))
	}
	a := Atomize(s[0])
	if a.Type() == TUntypedAtomic {
		ca, err := Cast(a, TInteger)
		if err != nil {
			return nil, err
		}
		a = ca
	}
	i, ok := a.(Integer)
	if !ok {
		return nil, errorf("XPTY0004", "%s is not an integer", a.Type())
	}
	return i.V, nil
}

type forBinding struct {
	key string
	in  expr
}

type forExpr struct {
	bindings []forBinding
	ret      expr
}

func (f *forExpr) eval(c *Context) (Sequence, error) {
	var res Sequence
	var rec func(c *Context, i int) error
	rec = func(c *Context, i int) error {
		if i == len(f.bindings) {
			v, err := f.ret.eval(c)
			if err != nil {
				return err
			}
			res = append(res, v...)
			return nil
		}
		in, err := f.bindings[i].in.eval(c)
		if err != nil {
			return err
		}
		for _, it := range in {
			if err := rec(c.Bind(f.bindings[i].key, single(it)), i+1); err != nil {
				return err
			}
		}
		return nil
	}
	if err := rec(c, 0); err != nil {
		return nil, err
	}
	return res, nil
}

type quantExpr struct {
	every    bool
	bindings []forBinding
	sat      expr
}

func (q *quantExpr) eval(c *Context) (Sequence, error) {
	var rec func(c *Context, i int) (bool, error)
	rec = func(c *Context, i int) (bool, error) {
		if i == len(q.bindings) {
			v, err := q.sat.eval(c)
			if err != nil {
				return false, err
			}
			return EBV(v)
		}
		in, err := q.bindings[i].in.eval(c)
		if err != nil {
			return false, err
		}
		for _, it := range in {
			ok, err := rec(c.Bind(q.bindings[i].key, single(it)), i+1)
			if err != nil {
				return false, err
			}
			if q.every && !ok {
				return false, nil
			}
			if !q.every && ok {
				return true, nil
			}
		}
		return q.every, nil
	}
	ok, err := rec(c, 0)
	if err != nil {
		return nil, err
	}
	return boolSeq(ok), nil
}

type ifExpr struct{ cond, then, els expr }

func (i *ifExpr) eval(c *Context) (Sequence, error) {
	v, err := i.cond.eval(c)
	if err != nil {
		return nil, err
	}
	b, err := EBV(v)
	if err != nil {
		return nil, err
	}
	if b {
		return i.then.eval(c)
	}
	return i.els.eval(c)
}

type orExpr struct{ a, b expr }

func (o *orExpr) eval(c *Context) (Sequence, error) {
	ok, err := andOr(c, o.a, o.b, true)
	return boolSeq(ok), err
}

// andOr evaluates "a and b" (decisive false) or "a or b" (decisive true)
// as Saxon-HE does: the first operand first; if it raises a dynamic error,
// the second is evaluated all the same and the error is raised only if the
// second does not decide the result.
func andOr(c *Context, a, b expr, decisive bool) (bool, error) {
	v, err := evalBool(c, a)
	if err == nil {
		if v == decisive {
			return decisive, nil
		}
		return evalBool(c, b)
	}
	if _, ok := err.(*Error); !ok {
		return false, err
	}
	w, err2 := evalBool(c, b)
	if err2 != nil {
		return false, err2
	}
	if w == decisive {
		return decisive, nil
	}
	return false, err
}

type andExpr struct{ a, b expr }

func (o *andExpr) eval(c *Context) (Sequence, error) {
	ok, err := andOr(c, o.a, o.b, false)
	return boolSeq(ok), err
}

func evalBool(c *Context, e expr) (bool, error) {
	v, err := e.eval(c)
	if err != nil {
		return false, err
	}
	return EBV(v)
}

type generalCmp struct {
	op   string
	a, b expr
}

func (g *generalCmp) eval(c *Context) (Sequence, error) {
	l, err := g.a.eval(c)
	if err != nil {
		return nil, err
	}
	r, err := g.b.eval(c)
	if err != nil {
		return nil, err
	}
	if len(l) == 0 || len(r) == 0 {
		return falseSeq, nil
	}
	ra := AtomizeSeq(r)
	for _, li := range l {
		la := Atomize(li)
		for _, x := range ra {
			ok, err := generalPair(g.op, la, x, c.Dyn.ImplicitTimezone)
			if err != nil {
				return nil, err
			}
			if ok {
				return trueSeq, nil
			}
		}
	}
	return falseSeq, nil
}

type valueCmp struct {
	op   string
	a, b expr
}

func evalOptionalAtomic(c *Context, e expr) (Atomic, error) {
	s, err := e.eval(c)
	if err != nil {
		return nil, err
	}
	switch len(s) {
	case 0:
		return nil, nil
	case 1:
		return Atomize(s[0]), nil
	}
	return nil, errorf("XPTY0004", "a sequence of %d items where at most one is allowed", len(s))
}

func (v *valueCmp) eval(c *Context) (Sequence, error) {
	a, err := evalOptionalAtomic(c, v.a)
	if err != nil || a == nil {
		return nil, err
	}
	b, err := evalOptionalAtomic(c, v.b)
	if err != nil || b == nil {
		return nil, err
	}
	r, err := compareAtomic(a, b, v.op != "eq" && v.op != "ne", c.Dyn.ImplicitTimezone)
	if err != nil {
		return nil, err
	}
	return boolSeq(cmpResult(v.op, r)), nil
}

type nodeCmp struct {
	op   string
	a, b expr
}

func evalOptionalNode(c *Context, e expr) (*dom.Node, error) {
	s, err := e.eval(c)
	if err != nil {
		return nil, err
	}
	switch len(s) {
	case 0:
		return nil, nil
	case 1:
		if n, ok := s[0].(*dom.Node); ok {
			return n, nil
		}
		return nil, errorf("XPTY0004", "node comparison operand is not a node")
	}
	return nil, errorf("XPTY0004", "a sequence of %d items where at most one node is allowed", len(s))
}

func (n *nodeCmp) eval(c *Context) (Sequence, error) {
	a, err := evalOptionalNode(c, n.a)
	if err != nil || a == nil {
		return nil, err
	}
	b, err := evalOptionalNode(c, n.b)
	if err != nil || b == nil {
		return nil, err
	}
	cmp := dom.Compare(a, b)
	switch n.op {
	case "is":
		return boolSeq(a == b), nil
	case "<<":
		return boolSeq(cmp < 0), nil
	default:
		return boolSeq(cmp > 0), nil
	}
}

type arithExpr struct {
	op   string
	a, b expr
}

func (a *arithExpr) eval(c *Context) (Sequence, error) {
	x, err := evalOptionalAtomic(c, a.a)
	if err != nil || x == nil {
		return nil, err
	}
	y, err := evalOptionalAtomic(c, a.b)
	if err != nil || y == nil {
		return nil, err
	}
	r, err := arithmetic(a.op, x, y)
	if err != nil {
		return nil, err
	}
	return single(r), nil
}

type unaryExpr struct {
	neg bool
	e   expr
}

func (u *unaryExpr) eval(c *Context) (Sequence, error) {
	x, err := evalOptionalAtomic(c, u.e)
	if err != nil || x == nil {
		return nil, err
	}
	if x.Type() == TUntypedAtomic {
		f, ok := ParseDouble(x.String())
		if !ok {
			return nil, castErr(x, TDouble)
		}
		x = Double(f)
	}
	if _, ok := numKind(x); !ok {
		return nil, errorf("XPTY0004", "unary operator on %s", x.Type())
	}
	if !u.neg {
		return single(x), nil
	}
	r, err := negate(x)
	if err != nil {
		return nil, err
	}
	return single(r), nil
}

type setExpr struct {
	op   string
	a, b expr
}

func nodesOf(s Sequence) ([]*dom.Node, error) {
	res := make([]*dom.Node, len(s))
	for i, it := range s {
		n, ok := it.(*dom.Node)
		if !ok {
			return nil, errorf("XPTY0004", "operand of a set operation is not a node")
		}
		res[i] = n
	}
	return res, nil
}

func nodeSeq(nodes []*dom.Node) Sequence {
	res := make(Sequence, len(nodes))
	for i, n := range nodes {
		res[i] = n
	}
	return res
}

func (s *setExpr) eval(c *Context) (Sequence, error) {
	l, err := s.a.eval(c)
	if err != nil {
		return nil, err
	}
	r, err := s.b.eval(c)
	if err != nil {
		return nil, err
	}
	ln, err := nodesOf(l)
	if err != nil {
		return nil, err
	}
	rn, err := nodesOf(r)
	if err != nil {
		return nil, err
	}
	switch s.op {
	case "union":
		return nodeSeq(sortNodes(append(ln, rn...))), nil
	}
	set := make(map[*dom.Node]bool, len(rn))
	for _, n := range rn {
		set[n] = true
	}
	var res []*dom.Node
	for _, n := range ln {
		if set[n] == (s.op == "intersect") {
			res = append(res, n)
		}
	}
	return nodeSeq(sortNodes(res)), nil
}

type instanceOfExpr struct {
	e  expr
	st *SequenceType
}

func (i *instanceOfExpr) eval(c *Context) (Sequence, error) {
	v, err := i.e.eval(c)
	if err != nil {
		return nil, err
	}
	return boolSeq(i.st.Matches(v)), nil
}

type treatExpr struct {
	e  expr
	st *SequenceType
}

func (t *treatExpr) eval(c *Context) (Sequence, error) {
	v, err := t.e.eval(c)
	if err != nil {
		return nil, err
	}
	if !t.st.Matches(v) {
		return nil, errorf("XPDY0050", "treat as failed")
	}
	return v, nil
}

type castableExpr struct {
	e        expr
	t        Type
	optional bool
}

func (x *castableExpr) eval(c *Context) (Sequence, error) {
	v, err := x.e.eval(c)
	if err != nil {
		return nil, err
	}
	switch len(v) {
	case 0:
		return boolSeq(x.optional), nil
	case 1:
		return boolSeq(Castable(Atomize(v[0]), x.t)), nil
	}
	return falseSeq, nil
}

type castExpr struct {
	e        expr
	t        Type
	optional bool
}

func (x *castExpr) eval(c *Context) (Sequence, error) {
	v, err := x.e.eval(c)
	if err != nil {
		return nil, err
	}
	switch len(v) {
	case 0:
		if x.optional {
			return nil, nil
		}
		return nil, errorf("XPTY0004", "empty sequence cast to %s", x.t)
	case 1:
		r, err := Cast(Atomize(v[0]), x.t)
		if err != nil {
			return nil, err
		}
		return single(r), nil
	}
	return nil, errorf("XPTY0004", "a sequence of %d items cannot be cast to %s", len(v), x.t)
}

type funcCall struct {
	name      string
	ns, local string // the resolved name
	fn        *Function
	args      []expr
}

func (f *funcCall) eval(c *Context) (Sequence, error) {
	args := make([]Sequence, len(f.args))
	for i, a := range f.args {
		v, err := a.eval(c)
		if err != nil {
			return nil, err
		}
		args[i] = v
	}
	return f.fn.Call(c, args)
}

// step is an axis step or a filter step of a path.
type step interface {
	expr
}

type axisStep struct {
	axis  axis
	test  *nodeTest
	preds []expr
	// key is set if the first predicate is a key predicate (see keyPred).
	key *keyPred
}

// eval evaluates the step for the context node of c.
func (s *axisStep) eval(c *Context) (Sequence, error) {
	n, ok := c.Item.(*dom.Node)
	if !ok {
		if c.Item == nil {
			return nil, errorf("XPDY0002", "the context item for an axis step is absent")
		}
		return nil, errorf("XPTY0020", "the context item for an axis step is not a node")
	}
	nodes, err := s.apply(c, n, nil)
	if err != nil {
		return nil, err
	}
	if s.axis.reverse() {
		slices_reverse(nodes)
	}
	return nodeSeq(nodes), nil
}

func slices_reverse(n []*dom.Node) {
	for i, j := 0, len(n)-1; i < j; i, j = i+1, j-1 {
		n[i], n[j] = n[j], n[i]
	}
}

// apply returns the nodes of the step from n, in axis order.
func (s *axisStep) apply(c *Context, n *dom.Node, buf []*dom.Node) ([]*dom.Node, error) {
	preds := s.preds
	var nodes []*dom.Node
	if s.key != nil {
		res, ok, err := s.key.filter(c, s, n, buf)
		if err != nil {
			return nil, err
		}
		if ok {
			nodes, preds = res, preds[1:]
		}
	}
	if len(preds) == len(s.preds) {
		nodes = axisNodes(n, s.axis, s.test, buf)
	}
	for _, p := range preds {
		var err error
		nodes, err = filterNodes(c, nodes, p)
		if err != nil {
			return nil, err
		}
	}
	return nodes, nil
}

func filterNodes(c *Context, nodes []*dom.Node, pred expr) ([]*dom.Node, error) {
	if lit, ok := pred.(*literal); ok && len(lit.v) == 1 {
		if i, ok := lit.v[0].(Integer); ok {
			k := i.V.Int64()
			if i.V.IsInt64() && k >= 1 && k <= int64(len(nodes)) {
				return nodes[k-1 : k], nil
			}
			return nil, nil
		}
	}
	res := nodes[:0:0]
	sub := *c
	for i, n := range nodes {
		sub.Item, sub.Pos, sub.Size = n, i+1, len(nodes)
		v, err := pred.eval(&sub)
		if err != nil {
			return nil, err
		}
		ok, err := predicateTruth(v, i+1)
		if err != nil {
			return nil, err
		}
		if ok {
			res = append(res, n)
		}
	}
	return res, nil
}

func predicateTruth(v Sequence, pos int) (bool, error) {
	if len(v) == 1 {
		switch x := v[0].(type) {
		case Integer:
			return x.V.IsInt64() && x.V.Int64() == int64(pos), nil
		case DecimalValue:
			return x.D.Cmp(DecimalFromInt64(int64(pos))) == 0, nil
		case Double:
			return float64(x) == float64(pos), nil
		case Float:
			return float64(x) == float64(pos), nil
		}
	}
	return EBV(v)
}

// filterStep is a primary expression with predicates.
type filterStep struct {
	primary expr
	preds   []expr
}

func (f *filterStep) eval(c *Context) (Sequence, error) {
	v, err := f.primary.eval(c)
	if err != nil {
		return nil, err
	}
	for _, p := range f.preds {
		if lit, ok := p.(*literal); ok && len(lit.v) == 1 {
			if i, ok := lit.v[0].(Integer); ok {
				k := i.V.Int64()
				if i.V.IsInt64() && k >= 1 && k <= int64(len(v)) {
					v = v[k-1 : k]
				} else {
					v = nil
				}
				continue
			}
		}
		res := v[:0:0]
		sub := *c
		for i, it := range v {
			sub.Item, sub.Pos, sub.Size = it, i+1, len(v)
			pv, err := p.eval(&sub)
			if err != nil {
				return nil, err
			}
			ok, err := predicateTruth(pv, i+1)
			if err != nil {
				return nil, err
			}
			if ok {
				res = append(res, it)
			}
		}
		v = res
	}
	return v, nil
}

type pathExpr struct {
	abs   int         // 1 for a path starting with "/"
	head  *filterStep // evaluated once in the outer focus
	steps []step
	// shared marks an absolute path whose value depends on the document
	// only; it is evaluated once per document and transformation.
	shared bool
	// sharedSteps is the number of leading steps of an absolute path, or
	// of a path whose head loads a fixed document (document('codes.xml')),
	// whose value depends on the document only; the path up to them is
	// evaluated once per document and transformation.
	sharedSteps int
	// sharedHead marks a head that loads a fixed document.
	sharedHead bool
}

func (p *pathExpr) eval(c *Context) (Sequence, error) {
	var cur Sequence
	switch {
	case p.abs == 1:
		n, ok := c.Item.(*dom.Node)
		if !ok {
			if c.Item == nil {
				return nil, errorf("XPDY0002", "the context item for / is absent")
			}
			return nil, errorf("XPTY0020", "the context item for / is not a node")
		}
		root := n.Root()
		if root.Kind() != dom.DocumentNode {
			return nil, errorf("XPDY0050", "the root of the context node is not a document node")
		}
		cur = single(root)
		if len(p.steps) == 0 {
			return cur, nil
		}
		if p.sharedSteps > 0 {
			v, err := c.Dyn.sharedPath(p, root, func() (Sequence, error) { return p.applySteps(c, cur, 0, p.sharedSteps) })
			if err != nil {
				return nil, err
			}
			return p.rest(c, v, p.sharedSteps)
		}
	case p.sharedHead:
		v, err := c.Dyn.sharedPath(p, nil, func() (Sequence, error) {
			v, err := p.head.eval(c)
			if err != nil {
				return nil, err
			}
			return p.applySteps(c, v, 0, p.sharedSteps)
		})
		if err != nil {
			return nil, err
		}
		return p.rest(c, v, p.sharedSteps)
	case p.head != nil:
		v, err := p.head.eval(c)
		if err != nil {
			return nil, err
		}
		cur = v
	default:
		if c.Item == nil {
			return nil, errorf("XPDY0002", "the context item is absent")
		}
		cur = single(c.Item)
		// the first step uses the outer focus
		v, err := p.steps[0].eval(c)
		if err != nil {
			return nil, err
		}
		return p.rest(c, v, 1)
	}
	return p.rest(c, cur, 0)
}

func (p *pathExpr) rest(c *Context, cur Sequence, from int) (Sequence, error) {
	return p.applySteps(c, cur, from, len(p.steps))
}

// applySteps applies the steps from index from up to index to.
func (p *pathExpr) applySteps(c *Context, cur Sequence, from, to int) (Sequence, error) {
	for _, s := range p.steps[from:to] {
		var err error
		cur, err = applyStep(c, cur, s)
		if err != nil {
			return nil, err
		}
	}
	return cur, nil
}

func applyStep(c *Context, cur Sequence, s step) (Sequence, error) {
	if as, ok := s.(*axisStep); ok {
		var out []*dom.Node
		for _, it := range cur {
			n, ok := it.(*dom.Node)
			if !ok {
				return nil, errorf("XPTY0019", "a path step is applied to an atomic value")
			}
			nodes, err := as.apply(c, n, nil)
			if err != nil {
				return nil, err
			}
			out = append(out, nodes...)
		}
		if len(cur) > 1 || as.axis.reverse() || as.axis == axFollowing || as.axis == axPreceding {
			out = sortNodes(out)
		}
		return nodeSeq(out), nil
	}
	var res Sequence
	sub := *c
	nodes, atoms := 0, 0
	for i, it := range cur {
		if _, ok := it.(*dom.Node); !ok {
			return nil, errorf("XPTY0019", "a path step is applied to an atomic value")
		}
		sub.Item, sub.Pos, sub.Size = it, i+1, len(cur)
		v, err := s.eval(&sub)
		if err != nil {
			return nil, err
		}
		for _, x := range v {
			if _, ok := x.(*dom.Node); ok {
				nodes++
			} else {
				atoms++
			}
		}
		res = append(res, v...)
	}
	if nodes > 0 && atoms > 0 {
		return nil, errorf("XPTY0018", "the last step of a path returns both nodes and atomic values")
	}
	if nodes > 1 {
		ns, _ := nodesOf(res)
		return nodeSeq(sortNodes(ns)), nil
	}
	return res, nil
}

// optimize rewrites descendant-or-self::node()/child::x[p] into
// descendant::x[p] where no positional predicate is involved.
func optimize(p *pathExpr) *pathExpr {
	var steps []step
	for i := 0; i < len(p.steps); i++ {
		s := p.steps[i]
		if as, ok := s.(*axisStep); ok && as.axis == axDescendantOrSelf && as.test.kind == testAnyNode && len(as.preds) == 0 && i+1 < len(p.steps) {
			if next, ok := p.steps[i+1].(*axisStep); ok && next.axis == axChild && !positional(next.preds) {
				d := &axisStep{axis: axDescendant, test: next.test, preds: next.preds}
				d.key = newKeyPred(d)
				steps = append(steps, d)
				i++
				continue
			}
		}
		steps = append(steps, s)
	}
	p.steps = steps
	return p
}

// positional reports whether a predicate may depend on the context
// position or size, or select by position.
func positional(preds []expr) bool {
	for _, p := range preds {
		if !positionFree(p) || mayBeNumeric(p) {
			return true
		}
	}
	return false
}
