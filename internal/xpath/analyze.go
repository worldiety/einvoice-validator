package xpath

// Static analyses of compiled expressions that allow cheaper evaluation.
// Each is conservative: an expression it does not know is treated as
// depending on everything.

// contextFree reports whether e depends on nothing but the documents and
// the variables in bound: no free variable references, no current() and
// no stylesheet functions. Its focus is not considered; callers apply it
// to expressions that do not use the outer focus (absolute paths).
func contextFree(e expr, bound map[string]bool) bool {
	switch e := e.(type) {
	case *literal, contextItem, *contextItem:
		return true
	case *varRef:
		return bound[e.key] || bound[anyVariable]
	case *funcCall:
		if e.ns != FnNamespace || e.local == "current" {
			return false
		}
		return allContextFree(e.args, bound)
	case *forExpr:
		return bindingsContextFree(e.bindings, e.ret, bound)
	case *quantExpr:
		return bindingsContextFree(e.bindings, e.sat, bound)
	case *axisStep:
		return allContextFree(e.preds, bound)
	case *filterStep:
		return contextFree(e.primary, bound) && allContextFree(e.preds, bound)
	case *pathExpr:
		if e.head != nil && !contextFree(e.head, bound) {
			return false
		}
		for _, s := range e.steps {
			if !contextFree(s, bound) {
				return false
			}
		}
		return true
	}
	sub, ok := operands(e)
	return ok && allContextFree(sub, bound)
}

func allContextFree(es []expr, bound map[string]bool) bool {
	for _, e := range es {
		if !contextFree(e, bound) {
			return false
		}
	}
	return true
}

func bindingsContextFree(bs []forBinding, body expr, bound map[string]bool) bool {
	inner := make(map[string]bool, len(bound)+len(bs))
	for k := range bound {
		inner[k] = true
	}
	for _, b := range bs {
		if !contextFree(b.in, inner) {
			return false
		}
		inner[b.key] = true
	}
	return contextFree(body, inner)
}

// patternFree reports whether a predicate of a pattern depends on its
// focus only: variables in patterns are global and constant during a
// transformation, but current() is the node being matched and stylesheet
// functions are not analyzed.
func patternFree(e expr) bool {
	return contextFree(e, map[string]bool{anyVariable: true})
}

// anyVariable in the bound variables of contextFree binds all variables.
const anyVariable = "*"

// fixedDocument reports whether f is document() or doc() with literal
// arguments, whose result is the same in every evaluation of a
// transformation.
func fixedDocument(f *filterStep) bool {
	if f == nil || !allContextFree(f.preds, nil) {
		return false
	}
	call, ok := f.primary.(*funcCall)
	if !ok || call.ns != FnNamespace || (call.local != "document" && call.local != "doc") {
		return false
	}
	for _, a := range call.args {
		if _, ok := a.(*literal); !ok {
			return false
		}
	}
	return true
}

// positionFree reports whether e, evaluated in some focus, does not use
// the context position or size of that focus (position() or last()
// outside of a nested focus).
func positionFree(e expr) bool {
	switch e := e.(type) {
	case *literal, *varRef, contextItem, *contextItem, *axisStep:
		// the predicates of an axis step have a focus of their own
		return true
	case *funcCall:
		if e.ns == FnNamespace && (e.local == "position" || e.local == "last") {
			return false
		}
		return allPositionFree(e.args)
	case *forExpr:
		for _, b := range e.bindings {
			if !positionFree(b.in) {
				return false
			}
		}
		return positionFree(e.ret)
	case *quantExpr:
		for _, b := range e.bindings {
			if !positionFree(b.in) {
				return false
			}
		}
		return positionFree(e.sat)
	case *filterStep:
		return positionFree(e.primary)
	case *pathExpr:
		switch {
		case e.abs == 1:
			return true
		case e.head != nil:
			return positionFree(e.head)
		case len(e.steps) > 0:
			// only the first step is evaluated in the outer focus
			return positionFree(e.steps[0])
		}
		return true
	}
	sub, ok := operands(e)
	return ok && allPositionFree(sub)
}

func allPositionFree(es []expr) bool {
	for _, e := range es {
		if !positionFree(e) {
			return false
		}
	}
	return true
}

// textFunctions are functions in the fn namespace whose result is never
// numeric.
var textFunctions = map[string]bool{
	"not": true, "exists": true, "empty": true, "boolean": true, "true": true, "false": true,
	"contains": true, "starts-with": true, "ends-with": true, "matches": true, "lang": true,
	"deep-equal": true, "string": true, "normalize-space": true, "concat": true, "name": true,
	"local-name": true, "namespace-uri": true, "upper-case": true, "lower-case": true,
	"substring": true, "substring-before": true, "substring-after": true, "translate": true,
	"string-join": true, "normalize-unicode": true,
}

// mayBeNumeric reports whether e may evaluate to a single numeric value,
// which makes a predicate positional.
func mayBeNumeric(e expr) bool {
	switch e := e.(type) {
	case *literal:
		for _, it := range e.v {
			if a, ok := it.(Atomic); ok && isNumericType(a.Type()) {
				return true
			}
		}
		return false
	case *generalCmp, *valueCmp, *nodeCmp, *orExpr, *andExpr, *instanceOfExpr, *castableExpr, *quantExpr, *axisStep:
		return false
	case *parenExpr:
		return mayBeNumeric(e.e)
	case *ifExpr:
		return mayBeNumeric(e.then) || mayBeNumeric(e.els)
	case *funcCall:
		return e.ns != FnNamespace || !textFunctions[e.local]
	case *pathExpr:
		if len(e.steps) == 0 {
			return e.head == nil || mayBeNumeric(e.head)
		}
		_, ok := e.steps[len(e.steps)-1].(*axisStep)
		return !ok
	}
	return true
}

func isNumericType(t Type) bool {
	return t.DerivesFrom(TDecimal) || t == TDouble || t == TFloat
}

// operands returns the subexpressions of the expressions that evaluate
// all of them in the focus of the expression itself; ok is false for
// expression kinds it does not know.
func operands(e expr) (sub []expr, ok bool) {
	switch e := e.(type) {
	case *parenExpr:
		return []expr{e.e}, true
	case *seqExpr:
		return e.items, true
	case *rangeExpr:
		return []expr{e.a, e.b}, true
	case *ifExpr:
		return []expr{e.cond, e.then, e.els}, true
	case *orExpr:
		return []expr{e.a, e.b}, true
	case *andExpr:
		return []expr{e.a, e.b}, true
	case *generalCmp:
		return []expr{e.a, e.b}, true
	case *valueCmp:
		return []expr{e.a, e.b}, true
	case *nodeCmp:
		return []expr{e.a, e.b}, true
	case *arithExpr:
		return []expr{e.a, e.b}, true
	case *unaryExpr:
		return []expr{e.e}, true
	case *setExpr:
		return []expr{e.a, e.b}, true
	case *instanceOfExpr:
		return []expr{e.e}, true
	case *treatExpr:
		return []expr{e.e}, true
	case *castableExpr:
		return []expr{e.e}, true
	case *castExpr:
		return []expr{e.e}, true
	}
	return nil, false
}
