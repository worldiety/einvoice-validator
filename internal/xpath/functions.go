package xpath

import (
	"math"
	"math/big"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/worldiety/einvoice-validator/internal/dom"
	"github.com/worldiety/einvoice-validator/internal/xmlregex"
)

type fnDef struct {
	min, max int
	call     func(c *Context, args []Sequence) (Sequence, error)
}

var builtins map[string]fnDef

// builtin returns the function in the fn namespace with the given arity.
func builtin(local string, arity int) *Function {
	d, ok := builtins[local]
	if !ok || arity < d.min || (d.max >= 0 && arity > d.max) {
		return nil
	}
	return &Function{Name: local, MinArgs: d.min, MaxArgs: d.max, Call: d.call}
}

// Builtin returns the built-in function with the local name in the fn
// namespace, if any, for the given arity.
func Builtin(local string, arity int) *Function { return builtin(local, arity) }

func optAtomic(s Sequence, fn string) (Atomic, error) {
	switch len(s) {
	case 0:
		return nil, nil
	case 1:
		return Atomize(s[0]), nil
	}
	return nil, errorf("XPTY0004", "%s: a sequence of %d items where at most one is allowed", fn, len(s))
}

func optString(s Sequence, fn string) (string, error) {
	a, err := optAtomic(s, fn)
	if err != nil || a == nil {
		return "", err
	}
	return a.String(), nil
}

func optNode(s Sequence, fn string) (*dom.Node, error) {
	switch len(s) {
	case 0:
		return nil, nil
	case 1:
		if n, ok := s[0].(*dom.Node); ok {
			return n, nil
		}
		return nil, errorf("XPTY0004", "%s: argument is not a node", fn)
	}
	return nil, errorf("XPTY0004", "%s: a sequence of %d items where at most one node is allowed", fn, len(s))
}

func contextNode(c *Context, fn string) (*dom.Node, error) {
	if c.Item == nil {
		return nil, errorf("XPDY0002", "%s: the context item is absent", fn)
	}
	n, ok := c.Item.(*dom.Node)
	if !ok {
		return nil, errorf("XPTY0004", "%s: the context item is not a node", fn)
	}
	return n, nil
}

func argOrContextNode(c *Context, args []Sequence, fn string) (*dom.Node, error) {
	if len(args) == 0 {
		return contextNode(c, fn)
	}
	return optNode(args[0], fn)
}

// numericArg converts an optional argument to a numeric atomic value
// (untyped becomes xs:double).
func numericArg(s Sequence, fn string) (Atomic, error) {
	a, err := optAtomic(s, fn)
	if err != nil || a == nil {
		return nil, err
	}
	if a.Type() == TUntypedAtomic {
		f, ok := ParseDouble(a.String())
		if !ok {
			return nil, castErr(a, TDouble)
		}
		return Double(f), nil
	}
	if _, ok := numKind(a); !ok {
		return nil, errorf("XPTY0004", "%s: %s is not numeric", fn, a.Type())
	}
	return a, nil
}

func doubleArg(s Sequence, fn string) (float64, error) {
	a, err := numericArg(s, fn)
	if err != nil {
		return 0, err
	}
	if a == nil {
		return 0, errorf("XPTY0004", "%s: empty sequence where a number is required", fn)
	}
	return numberOf(a), nil
}

func strSeq(s string) Sequence { return single(NewString(s)) }

func intSeq(i int) Sequence { return single(NewInteger(int64(i))) }

// xpathRound rounds half towards positive infinity.
func xpathRound(f float64) float64 {
	if math.IsNaN(f) || math.IsInf(f, 0) || f == 0 {
		return f
	}
	if f >= -0.5 && f < 0 {
		return math.Copysign(0, -1)
	}
	r := math.Floor(f)
	if f-r >= 0.5 {
		r++
	}
	return r
}

func isWS(r rune) bool { return r == ' ' || r == '\t' || r == '\n' || r == '\r' }

func normalizeSpace(s string) string {
	return strings.Join(strings.FieldsFunc(s, isWS), " ")
}

func upperCase(s string) string {
	return strings.ReplaceAll(strings.ToUpper(s), "ß", "SS")
}

func compileRegex(pattern, flags string) (*regexp.Regexp, error) {
	re, err := xmlregex.CompileXPath(pattern, flags)
	if err != nil {
		return nil, errorf("FORX0002", "%v", err)
	}
	return re, nil
}

func init() {
	builtins = map[string]fnDef{
		"true":  {0, 0, func(*Context, []Sequence) (Sequence, error) { return trueSeq, nil }},
		"false": {0, 0, func(*Context, []Sequence) (Sequence, error) { return falseSeq, nil }},
		"not": {1, 1, func(_ *Context, a []Sequence) (Sequence, error) {
			b, err := EBV(a[0])
			return boolSeq(!b), err
		}},
		"boolean": {1, 1, func(_ *Context, a []Sequence) (Sequence, error) {
			b, err := EBV(a[0])
			return boolSeq(b), err
		}},
		"position": {0, 0, func(c *Context, _ []Sequence) (Sequence, error) {
			if c.Item == nil {
				return nil, errorf("XPDY0002", "position(): the context item is absent")
			}
			return intSeq(c.Pos), nil
		}},
		"last": {0, 0, func(c *Context, _ []Sequence) (Sequence, error) {
			if c.Item == nil {
				return nil, errorf("XPDY0002", "last(): the context item is absent")
			}
			return intSeq(c.Size), nil
		}},
		"count":  {1, 1, func(_ *Context, a []Sequence) (Sequence, error) { return intSeq(len(a[0])), nil }},
		"empty":  {1, 1, func(_ *Context, a []Sequence) (Sequence, error) { return boolSeq(len(a[0]) == 0), nil }},
		"exists": {1, 1, func(_ *Context, a []Sequence) (Sequence, error) { return boolSeq(len(a[0]) > 0), nil }},
		"string": {0, 1, func(c *Context, a []Sequence) (Sequence, error) {
			if len(a) == 0 {
				if c.Item == nil {
					return nil, errorf("XPDY0002", "string(): the context item is absent")
				}
				return strSeq(ItemString(c.Item)), nil
			}
			if len(a[0]) > 1 {
				return nil, errorf("XPTY0004", "string(): a sequence of %d items", len(a[0]))
			}
			if len(a[0]) == 0 {
				return strSeq(""), nil
			}
			return strSeq(ItemString(a[0][0])), nil
		}},
		"data": {1, 1, func(_ *Context, a []Sequence) (Sequence, error) {
			res := make(Sequence, len(a[0]))
			for i, it := range a[0] {
				res[i] = Atomize(it)
			}
			return res, nil
		}},
		"number": {0, 1, func(c *Context, a []Sequence) (Sequence, error) {
			var s Sequence
			if len(a) == 0 {
				if c.Item == nil {
					return nil, errorf("XPDY0002", "number(): the context item is absent")
				}
				s = single(c.Item)
			} else {
				s = a[0]
			}
			at, err := optAtomic(s, "number")
			if err != nil {
				return nil, err
			}
			return single(Double(numberOf(at))), nil
		}},
		"name": {0, 1, func(c *Context, a []Sequence) (Sequence, error) {
			n, err := argOrContextNode(c, a, "name")
			if err != nil || n == nil {
				return strSeq(""), err
			}
			return strSeq(n.Name()), nil
		}},
		"local-name": {0, 1, func(c *Context, a []Sequence) (Sequence, error) {
			n, err := argOrContextNode(c, a, "local-name")
			if err != nil || n == nil {
				return strSeq(""), err
			}
			return strSeq(n.LocalName()), nil
		}},
		"namespace-uri": {0, 1, func(c *Context, a []Sequence) (Sequence, error) {
			n, err := argOrContextNode(c, a, "namespace-uri")
			if err != nil {
				return nil, err
			}
			uri := ""
			if n != nil {
				uri = n.NamespaceURI()
			}
			return single(String{TAnyURI, uri}), nil
		}},
		"node-name": {1, 1, func(_ *Context, a []Sequence) (Sequence, error) {
			n, err := optNode(a[0], "node-name")
			if err != nil || n == nil {
				return nil, err
			}
			switch n.Kind() {
			case dom.ElementNode, dom.AttributeNode, dom.ProcessingInstructionNode:
				return single(QName{NS: n.NamespaceURI(), Prefix: n.Prefix(), Local: n.LocalName()}), nil
			}
			return nil, nil
		}},
		"root": {0, 1, func(c *Context, a []Sequence) (Sequence, error) {
			n, err := argOrContextNode(c, a, "root")
			if err != nil || n == nil {
				return nil, err
			}
			return single(n.Root()), nil
		}},
		"base-uri": {0, 1, func(c *Context, a []Sequence) (Sequence, error) {
			n, err := argOrContextNode(c, a, "base-uri")
			if err != nil || n == nil {
				return nil, err
			}
			if u := n.Tree().BaseURI(); u != "" {
				return single(String{TAnyURI, u}), nil
			}
			return nil, nil
		}},
		"document-uri": {0, 1, func(c *Context, a []Sequence) (Sequence, error) {
			n, err := argOrContextNode(c, a, "document-uri")
			if err != nil || n == nil {
				return nil, err
			}
			if n.Kind() == dom.DocumentNode {
				if u := n.Tree().BaseURI(); u != "" {
					return single(String{TAnyURI, u}), nil
				}
			}
			return nil, nil
		}},
		"abs":     {1, 1, numericUnary("abs")},
		"floor":   {1, 1, numericUnary("floor")},
		"ceiling": {1, 1, numericUnary("ceiling")},
		"round":   {1, 1, numericUnary("round")},
		"round-half-to-even": {1, 2, func(_ *Context, a []Sequence) (Sequence, error) {
			x, err := numericArg(a[0], "round-half-to-even")
			if err != nil || x == nil {
				return nil, err
			}
			prec := 0
			if len(a) == 2 {
				p, err := optAtomic(a[1], "round-half-to-even")
				if err != nil {
					return nil, err
				}
				i, ok := p.(Integer)
				if !ok {
					return nil, errorf("XPTY0004", "round-half-to-even: precision is not an integer")
				}
				prec = int(i.V.Int64())
			}
			switch v := x.(type) {
			case Integer:
				if prec >= 0 {
					return single(v), nil
				}
				d := decimalFromInt(v.V).RoundHalfToEven(prec)
				return single(Integer{TInteger, d.Int()}), nil
			case DecimalValue:
				return single(DecimalValue{v.D.RoundHalfToEven(prec)}), nil
			default:
				f := numberOf(v)
				if math.IsNaN(f) || math.IsInf(f, 0) || f == 0 {
					return single(v), nil
				}
				d, _ := decimalFromFloat(f, 64)
				r := d.RoundHalfToEven(prec).Float64()
				if _, ok := v.(Float); ok {
					return single(Float(float32(r))), nil
				}
				return single(Double(r)), nil
			}
		}},
		"sum": {1, 2, fnSum},
		"avg": {1, 1, func(c *Context, a []Sequence) (Sequence, error) {
			if len(a[0]) == 0 {
				return nil, nil
			}
			s, err := fnSum(c, a[:1])
			if err != nil {
				return nil, err
			}
			r, err := arithmetic("div", s[0].(Atomic), NewInteger(int64(len(a[0]))))
			if err != nil {
				return nil, err
			}
			return single(r), nil
		}},
		"min": {1, 2, func(c *Context, a []Sequence) (Sequence, error) { return minMax(c, a[0], -1) }},
		"max": {1, 2, func(c *Context, a []Sequence) (Sequence, error) { return minMax(c, a[0], 1) }},
		"concat": {2, -1, func(_ *Context, a []Sequence) (Sequence, error) {
			var sb strings.Builder
			for _, s := range a {
				v, err := optString(s, "concat")
				if err != nil {
					return nil, err
				}
				sb.WriteString(v)
			}
			return strSeq(sb.String()), nil
		}},
		"string-join": {2, 2, func(_ *Context, a []Sequence) (Sequence, error) {
			sep, err := optString(a[1], "string-join")
			if err != nil {
				return nil, err
			}
			parts := make([]string, len(a[0]))
			for i, it := range a[0] {
				parts[i] = Atomize(it).String()
			}
			return strSeq(strings.Join(parts, sep)), nil
		}},
		"string-length": {0, 1, func(c *Context, a []Sequence) (Sequence, error) {
			var s string
			if len(a) == 0 {
				if c.Item == nil {
					return nil, errorf("XPDY0002", "string-length(): the context item is absent")
				}
				s = ItemString(c.Item)
			} else {
				var err error
				if s, err = optString(a[0], "string-length"); err != nil {
					return nil, err
				}
			}
			return intSeq(utf8.RuneCountInString(s)), nil
		}},
		"normalize-space": {0, 1, func(c *Context, a []Sequence) (Sequence, error) {
			var s string
			if len(a) == 0 {
				if c.Item == nil {
					return nil, errorf("XPDY0002", "normalize-space(): the context item is absent")
				}
				s = ItemString(c.Item)
			} else {
				var err error
				if s, err = optString(a[0], "normalize-space"); err != nil {
					return nil, err
				}
			}
			return strSeq(normalizeSpace(s)), nil
		}},
		"upper-case": {1, 1, stringUnary("upper-case", upperCase)},
		"lower-case": {1, 1, stringUnary("lower-case", strings.ToLower)},
		"translate": {3, 3, func(_ *Context, a []Sequence) (Sequence, error) {
			s, err := optString(a[0], "translate")
			if err != nil {
				return nil, err
			}
			from, err := optString(a[1], "translate")
			if err != nil {
				return nil, err
			}
			to, err := optString(a[2], "translate")
			if err != nil {
				return nil, err
			}
			fr, tr := []rune(from), []rune(to)
			m := map[rune]int{}
			for i, r := range fr {
				if _, ok := m[r]; !ok {
					m[r] = i
				}
			}
			var sb strings.Builder
			for _, r := range s {
				if i, ok := m[r]; ok {
					if i < len(tr) {
						sb.WriteRune(tr[i])
					}
					continue
				}
				sb.WriteRune(r)
			}
			return strSeq(sb.String()), nil
		}},
		"substring":   {2, 3, fnSubstring},
		"contains":    {2, 3, stringBinary("contains", func(a, b string) Sequence { return boolSeq(strings.Contains(a, b)) })},
		"starts-with": {2, 3, stringBinary("starts-with", func(a, b string) Sequence { return boolSeq(strings.HasPrefix(a, b)) })},
		"ends-with":   {2, 3, stringBinary("ends-with", func(a, b string) Sequence { return boolSeq(strings.HasSuffix(a, b)) })},
		"substring-before": {2, 3, stringBinary("substring-before", func(a, b string) Sequence {
			if i := strings.Index(a, b); i >= 0 {
				return strSeq(a[:i])
			}
			return strSeq("")
		})},
		"substring-after": {2, 3, stringBinary("substring-after", func(a, b string) Sequence {
			if i := strings.Index(a, b); i >= 0 {
				return strSeq(a[i+len(b):])
			}
			return strSeq("")
		})},
		"compare": {2, 3, func(_ *Context, a []Sequence) (Sequence, error) {
			x, err := optAtomic(a[0], "compare")
			if err != nil || x == nil {
				return nil, err
			}
			y, err := optAtomic(a[1], "compare")
			if err != nil || y == nil {
				return nil, err
			}
			return intSeq(strings.Compare(x.String(), y.String())), nil
		}},
		"string-to-codepoints": {1, 1, func(_ *Context, a []Sequence) (Sequence, error) {
			s, err := optString(a[0], "string-to-codepoints")
			if err != nil {
				return nil, err
			}
			var res Sequence
			for _, r := range s {
				res = append(res, NewInteger(int64(r)))
			}
			return res, nil
		}},
		"codepoints-to-string": {1, 1, func(_ *Context, a []Sequence) (Sequence, error) {
			var sb strings.Builder
			for _, it := range a[0] {
				i, ok := Atomize(it).(Integer)
				if !ok {
					return nil, errorf("XPTY0004", "codepoints-to-string: not an integer")
				}
				r := rune(i.V.Int64())
				if !i.V.IsInt64() || !isXMLChar(r) {
					return nil, errorf("FOCH0001", "codepoint %s is not a valid XML character", i.V)
				}
				sb.WriteRune(r)
			}
			return strSeq(sb.String()), nil
		}},
		"matches": {2, 3, func(_ *Context, a []Sequence) (Sequence, error) {
			s, pat, flags, err := regexArgs(a, "matches")
			if err != nil {
				return nil, err
			}
			re, err := compileRegex(pat, flags)
			if err != nil {
				return nil, err
			}
			return boolSeq(re.MatchString(s)), nil
		}},
		"replace": {3, 4, fnReplace},
		"tokenize": {2, 3, func(_ *Context, a []Sequence) (Sequence, error) {
			s, pat, flags, err := regexArgs(a, "tokenize")
			if err != nil {
				return nil, err
			}
			re, err := compileRegex(pat, flags)
			if err != nil {
				return nil, err
			}
			if re.MatchString("") {
				return nil, errorf("FORX0003", "tokenize: the pattern matches a zero-length string")
			}
			if s == "" {
				return nil, nil
			}
			var res Sequence
			for _, part := range re.Split(s, -1) {
				res = append(res, NewString(part))
			}
			return res, nil
		}},
		"encode-for-uri": {1, 1, stringUnary("encode-for-uri", func(s string) string {
			return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
		})},
		"reverse": {1, 1, func(_ *Context, a []Sequence) (Sequence, error) {
			res := slices.Clone(a[0])
			slices.Reverse(res)
			return res, nil
		}},
		"distinct-values": {1, 2, func(c *Context, a []Sequence) (Sequence, error) {
			var res Sequence
			var seen []Atomic
		outer:
			for _, it := range a[0] {
				x := Atomize(it)
				if x.Type() == TUntypedAtomic {
					x = NewString(x.String())
				}
				for _, y := range seen {
					if atomicEqual(x, y, c.Dyn.ImplicitTimezone) {
						continue outer
					}
				}
				seen = append(seen, x)
				res = append(res, x)
			}
			return res, nil
		}},
		"index-of": {2, 3, func(c *Context, a []Sequence) (Sequence, error) {
			search, err := optAtomic(a[1], "index-of")
			if err != nil {
				return nil, err
			}
			if search.Type() == TUntypedAtomic {
				search = NewString(search.String())
			}
			var res Sequence
			for i, it := range a[0] {
				x := Atomize(it)
				if x.Type() == TUntypedAtomic {
					x = NewString(x.String())
				}
				if atomicEqual(x, search, c.Dyn.ImplicitTimezone) {
					res = append(res, NewInteger(int64(i+1)))
				}
			}
			return res, nil
		}},
		"insert-before": {3, 3, func(_ *Context, a []Sequence) (Sequence, error) {
			p, err := optAtomic(a[1], "insert-before")
			if err != nil {
				return nil, err
			}
			i, ok := p.(Integer)
			if !ok {
				return nil, errorf("XPTY0004", "insert-before: position is not an integer")
			}
			pos := max(1, min(int(i.V.Int64()), len(a[0])+1))
			return slices.Concat(a[0][:pos-1], a[2], a[0][pos-1:]), nil
		}},
		"remove": {2, 2, func(_ *Context, a []Sequence) (Sequence, error) {
			p, err := optAtomic(a[1], "remove")
			if err != nil {
				return nil, err
			}
			i, ok := p.(Integer)
			if !ok {
				return nil, errorf("XPTY0004", "remove: position is not an integer")
			}
			pos := int(i.V.Int64())
			if pos < 1 || pos > len(a[0]) {
				return a[0], nil
			}
			return slices.Concat(a[0][:pos-1], a[0][pos:]), nil
		}},
		"subsequence": {2, 3, func(_ *Context, a []Sequence) (Sequence, error) {
			start, err := doubleArg(a[1], "subsequence")
			if err != nil {
				return nil, err
			}
			length := math.Inf(1)
			if len(a) == 3 {
				if length, err = doubleArg(a[2], "subsequence"); err != nil {
					return nil, err
				}
			}
			rs := xpathRound(start)
			end := rs + xpathRound(length)
			var res Sequence
			for i, it := range a[0] {
				p := float64(i + 1)
				if p >= rs && p < end {
					res = append(res, it)
				}
			}
			return res, nil
		}},
		"unordered": {1, 1, func(_ *Context, a []Sequence) (Sequence, error) { return a[0], nil }},
		"zero-or-one": {1, 1, func(_ *Context, a []Sequence) (Sequence, error) {
			if len(a[0]) > 1 {
				return nil, errorf("FORG0003", "zero-or-one called with a sequence of %d items", len(a[0]))
			}
			return a[0], nil
		}},
		"one-or-more": {1, 1, func(_ *Context, a []Sequence) (Sequence, error) {
			if len(a[0]) == 0 {
				return nil, errorf("FORG0004", "one-or-more called with an empty sequence")
			}
			return a[0], nil
		}},
		"exactly-one": {1, 1, func(_ *Context, a []Sequence) (Sequence, error) {
			if len(a[0]) != 1 {
				return nil, errorf("FORG0005", "exactly-one called with a sequence of %d items", len(a[0]))
			}
			return a[0], nil
		}},
		"deep-equal": {2, 3, func(c *Context, a []Sequence) (Sequence, error) {
			return boolSeq(deepEqual(a[0], a[1], c.Dyn.ImplicitTimezone)), nil
		}},
		"current-dateTime": {0, 0, func(c *Context, _ []Sequence) (Sequence, error) {
			return single(nowDateTime(now(c))), nil
		}},
		"current-date": {0, 0, func(c *Context, _ []Sequence) (Sequence, error) {
			d := nowDateTime(now(c))
			d.T, d.Hour, d.Minute, d.Second, d.Nano = TDate, 0, 0, 0, 0
			return single(d), nil
		}},
		"current-time": {0, 0, func(c *Context, _ []Sequence) (Sequence, error) {
			d := nowDateTime(now(c))
			d.T, d.Year, d.Month, d.Day = TTime, 1972, 12, 31
			return single(d), nil
		}},
		"implicit-timezone": {0, 0, func(c *Context, _ []Sequence) (Sequence, error) {
			return single(Duration{TDayTimeDuration, 0, DecimalFromInt64(int64(c.Dyn.ImplicitTimezone * 60))}), nil
		}},
		"year-from-date":      {1, 1, dateComponent(func(d DateTime) Atomic { return NewInteger(d.Year) })},
		"month-from-date":     {1, 1, dateComponent(func(d DateTime) Atomic { return NewInteger(int64(d.Month)) })},
		"day-from-date":       {1, 1, dateComponent(func(d DateTime) Atomic { return NewInteger(int64(d.Day)) })},
		"year-from-dateTime":  {1, 1, dateComponent(func(d DateTime) Atomic { return NewInteger(d.Year) })},
		"month-from-dateTime": {1, 1, dateComponent(func(d DateTime) Atomic { return NewInteger(int64(d.Month)) })},
		"day-from-dateTime":   {1, 1, dateComponent(func(d DateTime) Atomic { return NewInteger(int64(d.Day)) })},
		"hours-from-dateTime": {1, 1, dateComponent(func(d DateTime) Atomic { return NewInteger(int64(d.Hour)) })},
		"minutes-from-dateTime": {1, 1, dateComponent(func(d DateTime) Atomic {
			return NewInteger(int64(d.Minute))
		})},
		"hours-from-time":   {1, 1, dateComponent(func(d DateTime) Atomic { return NewInteger(int64(d.Hour)) })},
		"minutes-from-time": {1, 1, dateComponent(func(d DateTime) Atomic { return NewInteger(int64(d.Minute)) })},
		"error": {0, 3, func(_ *Context, a []Sequence) (Sequence, error) {
			code, msg := "FOER0000", "error() called"
			if len(a) > 0 && len(a[0]) == 1 {
				if q, ok := a[0][0].(QName); ok {
					code = q.Local
				}
			}
			if len(a) > 1 {
				msg, _ = optString(a[1], "error")
			}
			return nil, &Error{Code: code, Msg: msg}
		}},
		"trace": {2, 2, func(_ *Context, a []Sequence) (Sequence, error) { return a[0], nil }},
		"doc": {1, 1, func(c *Context, a []Sequence) (Sequence, error) {
			uri, err := optString(a[0], "doc")
			if err != nil || len(a[0]) == 0 {
				return nil, err
			}
			if c.Dyn.Document == nil {
				return nil, errorf("FODC0002", "cannot retrieve document %q", uri)
			}
			d, err := c.Dyn.Document(uri, "")
			if err != nil {
				return nil, errorf("FODC0002", "cannot retrieve document %q: %v", uri, err)
			}
			return single(d), nil
		}},
		"QName": {2, 2, func(_ *Context, a []Sequence) (Sequence, error) {
			ns, err := optString(a[0], "QName")
			if err != nil {
				return nil, err
			}
			lex, err := optString(a[1], "QName")
			if err != nil {
				return nil, err
			}
			prefix, local, ok := strings.Cut(lex, ":")
			if !ok {
				prefix, local = "", lex
			}
			return single(QName{NS: ns, Prefix: prefix, Local: local}), nil
		}},
		"local-name-from-QName": {1, 1, func(_ *Context, a []Sequence) (Sequence, error) {
			q, err := optAtomic(a[0], "local-name-from-QName")
			if err != nil || q == nil {
				return nil, err
			}
			if qn, ok := q.(QName); ok {
				return single(String{TNCName, qn.Local}), nil
			}
			return nil, errorf("XPTY0004", "local-name-from-QName: not a QName")
		}},
		"lang": {1, 2, func(c *Context, a []Sequence) (Sequence, error) {
			test, err := optString(a[0], "lang")
			if err != nil {
				return nil, err
			}
			n, err := contextNode(c, "lang")
			if len(a) == 2 {
				n, err = optNode(a[1], "lang")
			}
			if err != nil || n == nil {
				return falseSeq, err
			}
			for e := n; e != nil; e = e.Parent() {
				if e.Kind() != dom.ElementNode {
					continue
				}
				if at, ok := e.Attr(dom.XMLNamespace, "lang"); ok {
					l := strings.ToLower(at.Value())
					t := strings.ToLower(test)
					return boolSeq(l == t || strings.HasPrefix(l, t+"-")), nil
				}
			}
			return falseSeq, nil
		}},
	}
}

func now(c *Context) time.Time {
	if c.Dyn.Now.IsZero() {
		c.Dyn.Now = time.Now()
	}
	return c.Dyn.Now
}

func isXMLChar(r rune) bool {
	return r == 0x9 || r == 0xA || r == 0xD || (r >= 0x20 && r <= 0xD7FF) || (r >= 0xE000 && r <= 0xFFFD) || (r >= 0x10000 && r <= 0x10FFFF)
}

func regexArgs(a []Sequence, fn string) (s, pat, flags string, err error) {
	if s, err = optString(a[0], fn); err != nil {
		return
	}
	if pat, err = optString(a[1], fn); err != nil {
		return
	}
	if len(a) > 2 {
		flags, err = optString(a[len(a)-1], fn)
	}
	return
}

func fnReplace(_ *Context, a []Sequence) (Sequence, error) {
	s, err := optString(a[0], "replace")
	if err != nil {
		return nil, err
	}
	pat, err := optString(a[1], "replace")
	if err != nil {
		return nil, err
	}
	rep, err := optString(a[2], "replace")
	if err != nil {
		return nil, err
	}
	flags := ""
	if len(a) == 4 {
		if flags, err = optString(a[3], "replace"); err != nil {
			return nil, err
		}
	}
	re, err := compileRegex(pat, flags)
	if err != nil {
		return nil, err
	}
	if re.MatchString("") {
		return nil, errorf("FORX0003", "replace: the pattern matches a zero-length string")
	}
	groups := re.NumSubexp()
	var sb strings.Builder
	last := 0
	for _, m := range re.FindAllStringSubmatchIndex(s, -1) {
		sb.WriteString(s[last:m[0]])
		rr := []rune(rep)
		for i := 0; i < len(rr); i++ {
			switch rr[i] {
			case '\\':
				if i+1 < len(rr) && (rr[i+1] == '\\' || rr[i+1] == '$') {
					sb.WriteRune(rr[i+1])
					i++
					continue
				}
				return nil, errorf("FORX0004", "replace: invalid replacement string %q", rep)
			case '$':
				j := i + 1
				if j >= len(rr) || rr[j] < '0' || rr[j] > '9' {
					return nil, errorf("FORX0004", "replace: invalid replacement string %q", rep)
				}
				n := int(rr[j] - '0')
				j++
				for j < len(rr) && rr[j] >= '0' && rr[j] <= '9' && n*10+int(rr[j]-'0') <= groups {
					n = n*10 + int(rr[j]-'0')
					j++
				}
				if n <= groups && m[2*n] >= 0 {
					sb.WriteString(s[m[2*n]:m[2*n+1]])
				}
				i = j - 1
			default:
				sb.WriteRune(rr[i])
			}
		}
		last = m[1]
	}
	sb.WriteString(s[last:])
	return strSeq(sb.String()), nil
}

func fnSubstring(_ *Context, a []Sequence) (Sequence, error) {
	s, err := optString(a[0], "substring")
	if err != nil {
		return nil, err
	}
	start, err := doubleArg(a[1], "substring")
	if err != nil {
		return nil, err
	}
	rs := xpathRound(start)
	end := math.Inf(1)
	if len(a) == 3 {
		l, err := doubleArg(a[2], "substring")
		if err != nil {
			return nil, err
		}
		end = rs + xpathRound(l)
	}
	if math.IsNaN(rs) || math.IsNaN(end) {
		return strSeq(""), nil
	}
	var sb strings.Builder
	p := 0
	for _, r := range s {
		p++
		fp := float64(p)
		if fp >= rs && fp < end {
			sb.WriteRune(r)
		}
	}
	return strSeq(sb.String()), nil
}

func stringUnary(name string, f func(string) string) func(*Context, []Sequence) (Sequence, error) {
	return func(_ *Context, a []Sequence) (Sequence, error) {
		s, err := optString(a[0], name)
		if err != nil {
			return nil, err
		}
		return strSeq(f(s)), nil
	}
}

func stringBinary(name string, f func(a, b string) Sequence) func(*Context, []Sequence) (Sequence, error) {
	return func(_ *Context, a []Sequence) (Sequence, error) {
		x, err := optString(a[0], name)
		if err != nil {
			return nil, err
		}
		y, err := optString(a[1], name)
		if err != nil {
			return nil, err
		}
		return f(x, y), nil
	}
}

func numericUnary(name string) func(*Context, []Sequence) (Sequence, error) {
	return func(_ *Context, a []Sequence) (Sequence, error) {
		x, err := numericArg(a[0], name)
		if err != nil || x == nil {
			return nil, err
		}
		switch v := x.(type) {
		case Integer:
			if name == "abs" && v.V.Sign() < 0 {
				return single(Integer{TInteger, new(big.Int).Neg(v.V)}), nil
			}
			return single(Integer{TInteger, v.V}), nil
		case DecimalValue:
			switch name {
			case "abs":
				if v.D.Sign() < 0 {
					return single(DecimalValue{v.D.Neg()}), nil
				}
				return single(v), nil
			case "floor":
				return single(DecimalValue{v.D.Floor()}), nil
			case "ceiling":
				return single(DecimalValue{v.D.Ceiling()}), nil
			default:
				return single(DecimalValue{v.D.Round()}), nil
			}
		default:
			f := numberOf(v)
			var r float64
			switch name {
			case "abs":
				r = math.Abs(f)
			case "floor":
				r = math.Floor(f)
			case "ceiling":
				r = math.Ceil(f)
			default:
				r = xpathRound(f)
			}
			if _, ok := v.(Float); ok {
				return single(Float(float32(r))), nil
			}
			return single(Double(r)), nil
		}
	}
}

func dateComponent(f func(DateTime) Atomic) func(*Context, []Sequence) (Sequence, error) {
	return func(_ *Context, a []Sequence) (Sequence, error) {
		x, err := optAtomic(a[0], "date component")
		if err != nil || x == nil {
			return nil, err
		}
		d, ok := x.(DateTime)
		if !ok {
			if x.Type() == TUntypedAtomic {
				return nil, errorf("XPTY0004", "date component of an untyped value")
			}
			return nil, errorf("XPTY0004", "date component of %s", x.Type())
		}
		return single(f(d)), nil
	}
}

func fnSum(_ *Context, a []Sequence) (Sequence, error) {
	if len(a[0]) == 0 {
		if len(a) == 2 {
			return a[1], nil
		}
		return single(NewInteger(0)), nil
	}
	var acc Atomic
	for _, it := range a[0] {
		x := Atomize(it)
		if x.Type() == TUntypedAtomic {
			f, ok := ParseDouble(x.String())
			if !ok {
				return nil, castErr(x, TDouble)
			}
			x = Double(f)
		}
		if _, ok := numKind(x); !ok {
			if _, isDur := x.(Duration); !isDur {
				return nil, errorf("FORG0006", "sum: %s is not numeric", x.Type())
			}
		}
		if acc == nil {
			acc = x
			if i, ok := x.(Integer); ok {
				acc = Integer{TInteger, i.V}
			}
			continue
		}
		r, err := arithmetic("+", acc, x)
		if err != nil {
			return nil, err
		}
		acc = r
	}
	return single(acc), nil
}

func minMax(c *Context, s Sequence, dir int) (Sequence, error) {
	if len(s) == 0 {
		return nil, nil
	}
	var best Atomic
	for _, it := range s {
		x := Atomize(it)
		if x.Type() == TUntypedAtomic {
			f, ok := ParseDouble(x.String())
			if !ok {
				return nil, castErr(x, TDouble)
			}
			x = Double(f)
		}
		if f, ok := x.(Double); ok && math.IsNaN(float64(f)) {
			return single(x), nil
		}
		if best == nil {
			best = x
			continue
		}
		cmp, err := compareAtomic(x, best, true, c.Dyn.ImplicitTimezone)
		if err != nil {
			return nil, errorf("FORG0006", "%v", err)
		}
		if cmp == dir {
			best = x
		}
	}
	return single(best), nil
}

func atomicEqual(a, b Atomic, tz int) bool {
	ka, na := numKind(a)
	kb, nb := numKind(b)
	if na && nb && max(ka, kb) >= nkFloat {
		fa, fb := toFloat(a), toFloat(b)
		if math.IsNaN(fa) && math.IsNaN(fb) {
			return true
		}
	}
	c, err := compareAtomic(a, b, false, tz)
	return err == nil && c == 0
}

func deepEqual(a, b Sequence, tz int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		na, aIsNode := a[i].(*dom.Node)
		nb, bIsNode := b[i].(*dom.Node)
		if aIsNode != bIsNode {
			return false
		}
		if !aIsNode {
			if !atomicEqual(a[i].(Atomic), b[i].(Atomic), tz) {
				return false
			}
			continue
		}
		if !deepEqualNodes(na, nb) {
			return false
		}
	}
	return true
}

func deepEqualNodes(a, b *dom.Node) bool {
	if a.Kind() != b.Kind() || a.LocalName() != b.LocalName() || a.NamespaceURI() != b.NamespaceURI() {
		return false
	}
	switch a.Kind() {
	case dom.TextNode, dom.CommentNode, dom.ProcessingInstructionNode, dom.AttributeNode, dom.NamespaceNode:
		return a.Value() == b.Value()
	}
	if len(a.Attributes()) != len(b.Attributes()) {
		return false
	}
	for _, at := range a.Attributes() {
		if v, ok := b.Attr(at.NamespaceURI(), at.LocalName()); !ok || v.Value() != at.Value() {
			return false
		}
	}
	filter := func(n *dom.Node) []*dom.Node {
		var r []*dom.Node
		for _, c := range n.Children() {
			if c.Kind() == dom.ElementNode || c.Kind() == dom.TextNode {
				r = append(r, c)
			}
		}
		return r
	}
	ca, cb := filter(a), filter(b)
	if len(ca) != len(cb) {
		return false
	}
	for i := range ca {
		if !deepEqualNodes(ca[i], cb[i]) {
			return false
		}
	}
	return true
}
