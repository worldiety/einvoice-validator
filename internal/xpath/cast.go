package xpath

import (
	"encoding/base64"
	"encoding/hex"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

var (
	reInteger = regexp.MustCompile(`^[+-]?[0-9]+$`)
	reDouble  = regexp.MustCompile(`^(?:[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?|[+-]?INF|NaN)$`)
	reLang    = regexp.MustCompile(`^[a-zA-Z]{1,8}(-[a-zA-Z0-9]{1,8})*$`)
)

func base64Encode(b []byte) string { return base64.StdEncoding.EncodeToString(b) }

func collapse(s string) string {
	return strings.Join(strings.FieldsFunc(s, func(r rune) bool {
		return r == ' ' || r == '\t' || r == '\n' || r == '\r'
	}), " ")
}

func replaceWS(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' {
			return ' '
		}
		return r
	}, s)
}

func castErr(v Atomic, t Type) *Error {
	s := v.String()
	if utf8.RuneCountInString(s) > 30 {
		s = string([]rune(s)[:30]) + "..."
	}
	return errorf("FORG0001", "cannot convert %s %q to %s", v.Type(), s, t)
}

// ParseDouble parses the lexical form of xs:double.
func ParseDouble(s string) (float64, bool) {
	s = trimXMLSpace(s)
	if !reDouble.MatchString(s) {
		return 0, false
	}
	switch s {
	case "INF", "+INF":
		return math.Inf(1), true
	case "-INF":
		return math.Inf(-1), true
	case "NaN":
		return math.NaN(), true
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		var ne *strconv.NumError
		if ok := asNumErr(err, &ne); ok && ne.Err == strconv.ErrRange {
			return f, true
		}
		return 0, false
	}
	return f, true
}

func asNumErr(err error, target **strconv.NumError) bool {
	ne, ok := err.(*strconv.NumError)
	if ok {
		*target = ne
	}
	return ok
}

var intRanges = map[Type][2]*big.Int{}

func init() {
	rng := func(t Type, lo, hi string) {
		var l, h *big.Int
		if lo != "" {
			l, _ = new(big.Int).SetString(lo, 10)
		}
		if hi != "" {
			h, _ = new(big.Int).SetString(hi, 10)
		}
		intRanges[t] = [2]*big.Int{l, h}
	}
	rng(TNonPositiveInteger, "", "0")
	rng(TNegativeInteger, "", "-1")
	rng(TLong, "-9223372036854775808", "9223372036854775807")
	rng(TInt, "-2147483648", "2147483647")
	rng(TShort, "-32768", "32767")
	rng(TByte, "-128", "127")
	rng(TNonNegativeInteger, "0", "")
	rng(TUnsignedLong, "0", "18446744073709551615")
	rng(TUnsignedInt, "0", "4294967295")
	rng(TUnsignedShort, "0", "65535")
	rng(TUnsignedByte, "0", "255")
	rng(TPositiveInteger, "1", "")
}

func checkIntRange(v *big.Int, t Type) bool {
	r, ok := intRanges[t]
	if !ok {
		return true
	}
	if r[0] != nil && v.Cmp(r[0]) < 0 {
		return false
	}
	if r[1] != nil && v.Cmp(r[1]) > 0 {
		return false
	}
	return true
}

// Castable reports whether v can be cast to t.
func Castable(v Atomic, t Type) bool {
	_, err := Cast(v, t)
	return err == nil
}

// Cast converts an atomic value to the target type following the XPath 2.0
// casting rules.
func Cast(v Atomic, t Type) (Atomic, error) {
	src := v.Type()
	if src == t {
		return v, nil
	}
	if t == TAnyAtomic || t == TNOTATION {
		return nil, errorf("XPST0080", "cannot cast to %s", t)
	}
	if t == TString {
		return NewString(v.String()), nil
	}
	if t == TUntypedAtomic {
		return Untyped(v.String()), nil
	}
	if src == TString || src.DerivesFrom(TString) || src == TUntypedAtomic {
		return castFromString(v, v.String(), t)
	}
	switch {
	case t.DerivesFrom(TString):
		return castFromString(v, v.String(), t)
	case t == TBoolean:
		switch x := v.(type) {
		case DecimalValue:
			return Boolean(x.D.Sign() != 0), nil
		case Integer:
			return Boolean(x.V.Sign() != 0), nil
		case Double:
			return Boolean(x != 0 && !math.IsNaN(float64(x))), nil
		case Float:
			return Boolean(x != 0 && !math.IsNaN(float64(x))), nil
		}
	case t == TDouble || t == TFloat:
		var f float64
		switch x := v.(type) {
		case DecimalValue:
			f = x.D.Float64()
		case Integer:
			f, _ = new(big.Float).SetInt(x.V).Float64()
		case Double:
			f = float64(x)
		case Float:
			f = float64(x)
		case Boolean:
			if x {
				f = 1
			}
		default:
			return nil, castErrType(v, t)
		}
		if t == TFloat {
			return Float(float32(f)), nil
		}
		return Double(f), nil
	case t == TDecimal:
		switch x := v.(type) {
		case Integer:
			return DecimalValue{decimalFromInt(x.V)}, nil
		case Double:
			d, ok := decimalFromFloat(float64(x), 64)
			if !ok {
				return nil, errorf("FOCA0002", "cannot convert %s to xs:decimal", x)
			}
			return DecimalValue{d}, nil
		case Float:
			d, ok := decimalFromFloat(float64(x), 32)
			if !ok {
				return nil, errorf("FOCA0002", "cannot convert %s to xs:decimal", x)
			}
			return DecimalValue{d}, nil
		case Boolean:
			if x {
				return DecimalValue{DecimalFromInt64(1)}, nil
			}
			return DecimalValue{DecimalFromInt64(0)}, nil
		}
	case t.isInteger():
		var i *big.Int
		switch x := v.(type) {
		case Integer:
			i = x.V
		case DecimalValue:
			i = x.D.Int()
		case Double:
			if math.IsNaN(float64(x)) || math.IsInf(float64(x), 0) {
				return nil, errorf("FOCA0002", "cannot convert %s to %s", x, t)
			}
			i, _ = new(big.Float).SetFloat64(math.Trunc(float64(x))).Int(nil)
		case Float:
			if math.IsNaN(float64(x)) || math.IsInf(float64(x), 0) {
				return nil, errorf("FOCA0002", "cannot convert %s to %s", x, t)
			}
			i, _ = new(big.Float).SetFloat64(math.Trunc(float64(x))).Int(nil)
		case Boolean:
			if x {
				i = big.NewInt(1)
			} else {
				i = big.NewInt(0)
			}
		default:
			return nil, castErrType(v, t)
		}
		if !checkIntRange(i, t) {
			return nil, castErr(v, t)
		}
		return Integer{t, i}, nil
	case t == TDuration || t == TYearMonthDuration || t == TDayTimeDuration:
		if x, ok := v.(Duration); ok {
			switch t {
			case TDuration:
				return Duration{TDuration, x.Months, x.Seconds}, nil
			case TYearMonthDuration:
				return Duration{TYearMonthDuration, x.Months, Decimal{bigZero, 0}}, nil
			case TDayTimeDuration:
				return Duration{TDayTimeDuration, 0, x.Seconds}, nil
			}
		}
	case t == TDateTime || t == TDate || t == TTime || t == TGYearMonth || t == TGYear || t == TGMonthDay || t == TGDay || t == TGMonth:
		x, ok := v.(DateTime)
		if !ok {
			break
		}
		switch {
		case x.T == TDateTime || (x.T == TDate && t != TTime && t != TDateTime) || (x.T == TDate && t == TDateTime):
			r := x
			r.T = t
			switch t {
			case TDate, TGYearMonth, TGYear, TGMonthDay, TGDay, TGMonth:
				r.Hour, r.Minute, r.Second, r.Nano = 0, 0, 0, 0
			case TTime:
				r.Year, r.Month, r.Day = 1972, 12, 31
			case TDateTime:
				r.Hour, r.Minute, r.Second, r.Nano = 0, 0, 0, 0
			}
			return r, nil
		}
	case t == TAnyURI:
	case t == THexBinary || t == TBase64Binary:
		if x, ok := v.(Binary); ok {
			return Binary{t, x.B}, nil
		}
	}
	return nil, castErrType(v, t)
}

func castErrType(v Atomic, t Type) *Error {
	return errorf("XPTY0004", "cannot cast %s to %s", v.Type(), t)
}

var (
	reNCName = regexp.MustCompile(`^[\pL_][\pL\pN_.\-\x{B7}\x{300}-\x{36F}\x{203F}-\x{2040}]*$`)
	reName   = regexp.MustCompile(`^[\pL_:][\pL\pN_.:\-\x{B7}\x{300}-\x{36F}\x{203F}-\x{2040}]*$`)
	reNMTok  = regexp.MustCompile(`^[\pL\pN_.:\-\x{B7}\x{300}-\x{36F}\x{203F}-\x{2040}]+$`)
)

func castFromString(orig Atomic, s string, t Type) (Atomic, error) {
	switch {
	case t.DerivesFrom(TString):
		var r string
		switch t {
		case TString:
			r = s
		case TNormalizedString:
			r = replaceWS(s)
		default:
			r = collapse(s)
		}
		var ok bool
		switch t {
		case TString, TNormalizedString, TToken:
			ok = true
		case TLanguage:
			ok = reLang.MatchString(r)
		case TNMTOKEN:
			ok = reNMTok.MatchString(r)
		case TName:
			ok = reName.MatchString(r)
		case TNCName, TID, TIDREF, TENTITY:
			ok = reNCName.MatchString(r)
		}
		if !ok {
			return nil, castErr(orig, t)
		}
		return String{t, r}, nil
	case t == TAnyURI:
		return String{TAnyURI, collapse(s)}, nil
	case t == TBoolean:
		switch trimXMLSpace(s) {
		case "true", "1":
			return Boolean(true), nil
		case "false", "0":
			return Boolean(false), nil
		}
	case t == TDecimal:
		if d, ok := ParseDecimal(s); ok {
			return DecimalValue{d}, nil
		}
	case t.isInteger():
		ts := trimXMLSpace(s)
		if reInteger.MatchString(ts) {
			i, _ := new(big.Int).SetString(strings.TrimPrefix(ts, "+"), 10)
			if checkIntRange(i, t) {
				return Integer{t, i}, nil
			}
		}
	case t == TDouble:
		if f, ok := ParseDouble(s); ok {
			return Double(f), nil
		}
	case t == TFloat:
		if f, ok := ParseDouble(s); ok {
			return Float(float32(f)), nil
		}
	case t == TDateTime, t == TDate, t == TTime, t == TGYearMonth, t == TGYear, t == TGMonthDay, t == TGDay, t == TGMonth:
		if d, ok := ParseDateTime(t, s); ok {
			return d, nil
		}
	case t == TDuration, t == TYearMonthDuration, t == TDayTimeDuration:
		if d, ok := ParseDuration(t, s); ok {
			return d, nil
		}
	case t == THexBinary:
		b, err := hex.DecodeString(trimXMLSpace(s))
		if err == nil {
			return Binary{THexBinary, b}, nil
		}
	case t == TBase64Binary:
		b, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(s), ""))
		if err == nil {
			return Binary{TBase64Binary, b}, nil
		}
	case t == TQName:
		return nil, errorf("XPTY0004", "cannot cast a string to xs:QName without a static context")
	}
	return nil, castErr(orig, t)
}

// numberOf implements fn:number on an atomic value.
func numberOf(a Atomic) float64 {
	if a == nil {
		return math.NaN()
	}
	switch x := a.(type) {
	case Double:
		return float64(x)
	case Float:
		return float64(x)
	case DecimalValue:
		return x.D.Float64()
	case Integer:
		f, _ := new(big.Float).SetInt(x.V).Float64()
		return f
	case Boolean:
		if x {
			return 1
		}
		return 0
	}
	if f, ok := ParseDouble(a.String()); ok {
		return f
	}
	return math.NaN()
}
