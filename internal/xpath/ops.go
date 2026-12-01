package xpath

import (
	"math"
	"math/big"
	"strconv"
	"strings"
)

// numeric kinds in promotion order
const (
	nkInteger = iota
	nkDecimal
	nkFloat
	nkDouble
)

func numKind(a Atomic) (int, bool) {
	switch a.(type) {
	case Integer:
		return nkInteger, true
	case DecimalValue:
		return nkDecimal, true
	case Float:
		return nkFloat, true
	case Double:
		return nkDouble, true
	}
	return 0, false
}

func toDecimal(a Atomic) Decimal {
	switch x := a.(type) {
	case Integer:
		return decimalFromInt(x.V)
	case DecimalValue:
		return x.D
	}
	return Decimal{bigZero, 0}
}

func toFloat(a Atomic) float64 { return numberOf(a) }

// compareAtomic compares two atomic values for a value comparison and
// returns -1, 0, +1, or 2 for unordered (NaN). Untyped values are compared
// as strings. orderable restricts types to ordered ones (lt, le, gt, ge).
func compareAtomic(a, b Atomic, orderable bool, implicitTZ int) (int, error) {
	if a.Type() == TUntypedAtomic {
		a = NewString(a.String())
	}
	if b.Type() == TUntypedAtomic {
		b = NewString(b.String())
	}
	ka, na := numKind(a)
	kb, nb := numKind(b)
	if na && nb {
		k := max(ka, kb)
		switch k {
		case nkInteger:
			return a.(Integer).V.Cmp(b.(Integer).V), nil
		case nkDecimal:
			return toDecimal(a).Cmp(toDecimal(b)), nil
		default:
			fa, fb := toFloat(a), toFloat(b)
			if k == nkFloat {
				fa, fb = float64(float32(fa)), float64(float32(fb))
			}
			switch {
			case math.IsNaN(fa) || math.IsNaN(fb):
				return 2, nil
			case fa < fb:
				return -1, nil
			case fa > fb:
				return 1, nil
			}
			return 0, nil
		}
	}
	ta, tb := a.Type(), b.Type()
	if ta.isStringLike() && tb.isStringLike() {
		return strings.Compare(a.String(), b.String()), nil
	}
	switch x := a.(type) {
	case Boolean:
		if y, ok := b.(Boolean); ok {
			switch {
			case x == y:
				return 0, nil
			case !bool(x):
				return -1, nil
			}
			return 1, nil
		}
	case DateTime:
		if y, ok := b.(DateTime); ok && x.T == y.T {
			if orderable && (x.T == TGYearMonth || x.T == TGYear || x.T == TGMonthDay || x.T == TGDay || x.T == TGMonth) {
				break
			}
			return compareDateTime(x, y, implicitTZ), nil
		}
	case Duration:
		if y, ok := b.(Duration); ok {
			if orderable {
				if x.T != y.T || x.T == TDuration {
					break
				}
				if x.T == TYearMonthDuration {
					return cmpInt64(x.Months, y.Months), nil
				}
				return x.Seconds.Cmp(y.Seconds), nil
			}
			if x.Months == y.Months && x.Seconds.Cmp(y.Seconds) == 0 {
				return 0, nil
			}
			return 1, nil
		}
	case QName:
		if y, ok := b.(QName); ok && !orderable {
			if x.NS == y.NS && x.Local == y.Local {
				return 0, nil
			}
			return 1, nil
		}
	case Binary:
		if y, ok := b.(Binary); ok && x.T == y.T && !orderable {
			if string(x.B) == string(y.B) {
				return 0, nil
			}
			return 1, nil
		}
	}
	return 0, errorf("XPTY0004", "cannot compare %s with %s", ta, tb)
}

func cmpInt64(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func cmpResult(op string, c int) bool {
	if c == 2 { // NaN
		return op == "ne"
	}
	switch op {
	case "eq":
		return c == 0
	case "ne":
		return c != 0
	case "lt":
		return c < 0
	case "le":
		return c <= 0
	case "gt":
		return c > 0
	case "ge":
		return c >= 0
	}
	return false
}

var generalToValue = map[string]string{"=": "eq", "!=": "ne", "<": "lt", "<=": "le", ">": "gt", ">=": "ge"}

// generalPair compares two atomized items of a general comparison, with
// the conversions of Saxon-HE 12.10 for untyped operands.
func generalPair(op string, a, b Atomic, implicitTZ int) (bool, error) {
	vop := generalToValue[op]
	ua, ub := a.Type() == TUntypedAtomic, b.Type() == TUntypedAtomic
	switch {
	case ua && ub:
		return cmpResult(vop, strings.Compare(a.String(), b.String())), nil
	case ua:
		return untypedAgainst(a.String(), vop, b, implicitTZ, false)
	case ub:
		return untypedAgainst(b.String(), vop, a, implicitTZ, true)
	}
	c, err := compareAtomic(a, b, vop != "eq" && vop != "ne", implicitTZ)
	if err != nil {
		return false, err
	}
	return cmpResult(vop, c), nil
}

func inverseOp(op string) string {
	switch op {
	case "lt":
		return "gt"
	case "le":
		return "ge"
	case "gt":
		return "lt"
	case "ge":
		return "le"
	}
	return op
}

func isNaNAtomic(a Atomic) bool {
	switch x := a.(type) {
	case Double:
		return math.IsNaN(float64(x))
	case Float:
		return math.IsNaN(float64(x))
	}
	return false
}

func untypedAgainst(u, op string, other Atomic, tz int, untypedRight bool) (bool, error) {
	opLeft := op
	if untypedRight {
		opLeft = inverseOp(op)
	}
	if _, numeric := numKind(other); numeric {
		if isNaNAtomic(other) {
			return op == "ne", nil
		}
		ord, err := untypedNumericCompare(u, other)
		if err != nil {
			return false, err
		}
		return cmpResult(opLeft, ord), nil
	}
	if other.Type().isStringLike() {
		return cmpResult(opLeft, strings.Compare(u, other.String())), nil
	}
	conv, err := Cast(Untyped(u), other.Type().primitive())
	if err != nil {
		return false, err
	}
	c, err := compareAtomic(conv, other, op != "eq" && op != "ne", tz)
	if err != nil {
		return false, err
	}
	return cmpResult(opLeft, c), nil
}

// untypedNumericCompare compares an untyped value with a number as Saxon's
// UntypedNumericComparer does: quick decisions from the integer part, 64-bit
// integer comparison for plain integers, and Java's Double.compare (in which
// -0 is less than 0 and NaN is above everything) otherwise.
func untypedNumericCompare(untyped string, number Atomic) (int, error) {
	d1 := numberOf(number)
	text := trimXMLSpace(untyped)
	simple := true
	whole := 0
	firstDigit := -1
	points := 0
	negative := false
	for _, c := range text {
		switch {
		case c >= '0' && c <= '9':
			if firstDigit < 0 {
				firstDigit = int(c - '0')
			}
			if points == 0 {
				whole++
			}
		case c == '-':
			if negative || whole > 0 || points > 0 {
				simple = false
			}
			negative = true
		case c == '.':
			if points > 0 {
				simple = false
			}
			points = 1
		default:
			simple = false
		}
		if !simple {
			break
		}
	}
	simple = simple && firstDigit >= 0
	if simple && whole >= 1 && whole <= 10 {
		scale := math.Pow(10, float64(whole-1))
		lower, upper := float64(firstDigit)*scale, float64(firstDigit+1)*scale
		if negative {
			lower, upper = -upper, -lower
		}
		if upper < d1 {
			return -1, nil
		}
		if lower > d1 {
			return 1, nil
		}
	}
	if i, ok := number.(Integer); ok && simple && points == 0 && whole <= 15 && i.V.IsInt64() {
		l0, err := strconv.ParseInt(text, 10, 64)
		if err == nil {
			return cmpInt64(l0, i.V.Int64()), nil
		}
	}
	d0, ok := ParseDouble(untyped)
	if !ok {
		return 0, castErr(Untyped(untyped), TDouble)
	}
	return javaDoubleCompare(d0, d1), nil
}

func javaDoubleCompare(a, b float64) int {
	an, bn := math.IsNaN(a), math.IsNaN(b)
	switch {
	case an && bn:
		return 0
	case an:
		return 1
	case bn:
		return -1
	case a < b:
		return -1
	case a > b:
		return 1
	}
	sa, sb := math.Signbit(a), math.Signbit(b)
	switch {
	case sa && !sb:
		return -1
	case !sa && sb:
		return 1
	}
	return 0
}

// arithmetic applies a binary arithmetic operator.
func arithmetic(op string, a, b Atomic) (Atomic, error) {
	if a.Type() == TUntypedAtomic {
		f, ok := ParseDouble(a.String())
		if !ok {
			return nil, castErr(a, TDouble)
		}
		a = Double(f)
	}
	if b.Type() == TUntypedAtomic {
		f, ok := ParseDouble(b.String())
		if !ok {
			return nil, castErr(b, TDouble)
		}
		b = Double(f)
	}
	ka, na := numKind(a)
	kb, nb := numKind(b)
	if !na || !nb {
		return dateArithmetic(op, a, b)
	}
	k := max(ka, kb)
	switch k {
	case nkInteger:
		x, y := a.(Integer).V, b.(Integer).V
		switch op {
		case "+":
			return Integer{TInteger, new(big.Int).Add(x, y)}, nil
		case "-":
			return Integer{TInteger, new(big.Int).Sub(x, y)}, nil
		case "*":
			return Integer{TInteger, new(big.Int).Mul(x, y)}, nil
		case "idiv":
			if y.Sign() == 0 {
				return nil, errorf("FOAR0001", "integer division by zero")
			}
			return Integer{TInteger, new(big.Int).Quo(x, y)}, nil
		case "mod":
			if y.Sign() == 0 {
				return nil, errorf("FOAR0001", "integer modulo zero")
			}
			return Integer{TInteger, new(big.Int).Rem(x, y)}, nil
		case "div":
			q, ok := decimalFromInt(x).Div(decimalFromInt(y))
			if !ok {
				return nil, errorf("FOAR0001", "decimal divide by zero")
			}
			return DecimalValue{q}, nil
		}
	case nkDecimal:
		x, y := toDecimal(a), toDecimal(b)
		switch op {
		case "+":
			return DecimalValue{x.Add(y)}, nil
		case "-":
			return DecimalValue{x.Sub(y)}, nil
		case "*":
			return DecimalValue{x.Mul(y)}, nil
		case "div":
			q, ok := x.Div(y)
			if !ok {
				return nil, errorf("FOAR0001", "decimal divide by zero")
			}
			return DecimalValue{q}, nil
		case "idiv":
			q, ok := x.IDiv(y)
			if !ok {
				return nil, errorf("FOAR0001", "integer division by zero")
			}
			return Integer{TInteger, q}, nil
		case "mod":
			r, ok := x.Rem(y)
			if !ok {
				return nil, errorf("FOAR0001", "decimal modulo zero")
			}
			return DecimalValue{r}, nil
		}
	default:
		x, y := toFloat(a), toFloat(b)
		var r float64
		switch op {
		case "+":
			r = x + y
		case "-":
			r = x - y
		case "*":
			r = x * y
		case "div":
			r = x / y
		case "mod":
			r = math.Mod(x, y)
		case "idiv":
			if y == 0 {
				return nil, errorf("FOAR0001", "integer division by zero")
			}
			if math.IsNaN(x) || math.IsNaN(y) || math.IsInf(x, 0) {
				return nil, errorf("FOAR0002", "integer division of %v by %v", x, y)
			}
			q := math.Trunc(x / y)
			i, _ := new(big.Float).SetFloat64(q).Int(nil)
			return Integer{TInteger, i}, nil
		}
		if k == nkFloat {
			return Float(float32(r)), nil
		}
		return Double(r), nil
	}
	return nil, errorf("XPST0003", "unknown operator %s", op)
}

func dateArithmetic(op string, a, b Atomic) (Atomic, error) {
	switch x := a.(type) {
	case DateTime:
		switch y := b.(type) {
		case DateTime:
			if op == "-" && x.T == y.T && (x.T == TDate || x.T == TDateTime || x.T == TTime) {
				sa, sb := x.seconds(0), y.seconds(0)
				d := newDecimal(new(big.Int).Sub(sa, sb), 0)
				nano := int64(x.Nano - y.Nano)
				if nano != 0 {
					d = d.Add(newDecimal(big.NewInt(nano), 9))
				}
				return Duration{TDayTimeDuration, 0, d}, nil
			}
		case Duration:
			if op == "+" || op == "-" {
				return addDuration(x, y, op == "-")
			}
		}
	case Duration:
		switch y := b.(type) {
		case DateTime:
			if op == "+" {
				return addDuration(y, x, false)
			}
		case Duration:
			if x.T == y.T && x.T != TDuration && (op == "+" || op == "-") {
				if op == "-" {
					y = Duration{y.T, -y.Months, y.Seconds.Neg()}
				}
				return Duration{x.T, x.Months + y.Months, x.Seconds.Add(y.Seconds)}, nil
			}
		}
	}
	return nil, errorf("XPTY0004", "arithmetic operator %s not defined for %s and %s", op, a.Type(), b.Type())
}

func addDuration(d DateTime, dur Duration, negate bool) (Atomic, error) {
	months, secs := dur.Months, dur.Seconds
	if negate {
		months, secs = -months, secs.Neg()
	}
	if months != 0 {
		total := d.Year*12 + int64(d.Month-1) + months
		d.Year = total / 12
		m := total % 12
		if m < 0 {
			m += 12
			d.Year--
		}
		d.Month = int(m) + 1
		d.Day = min(d.Day, daysIn(d.Year, d.Month))
	}
	if secs.Sign() != 0 {
		whole := secs.Int().Int64()
		d = d.addSeconds(whole)
	}
	return d, nil
}

// negate implements unary minus.
func negate(a Atomic) (Atomic, error) {
	if a.Type() == TUntypedAtomic {
		f, ok := ParseDouble(a.String())
		if !ok {
			return nil, castErr(a, TDouble)
		}
		return Double(-f), nil
	}
	switch x := a.(type) {
	case Integer:
		return Integer{TInteger, new(big.Int).Neg(x.V)}, nil
	case DecimalValue:
		return DecimalValue{x.D.Neg()}, nil
	case Double:
		return -x, nil
	case Float:
		return -x, nil
	}
	return nil, errorf("XPTY0004", "unary minus not defined for %s", a.Type())
}
