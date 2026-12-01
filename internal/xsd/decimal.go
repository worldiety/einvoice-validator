package xsd

import "strings"

// decimal is an exact xs:decimal value. Its digits are kept as strings, so
// that values of any precision can be compared without rounding.
type decimal struct {
	neg  bool
	intp string // integer digits without leading zeros, "" for zero
	frac string // fraction digits without trailing zeros
}

// parseDecimal parses the lexical form (\+|-)?([0-9]+(\.[0-9]*)?|\.[0-9]+).
func parseDecimal(s string) (decimal, bool) {
	var d decimal
	i := 0
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		d.neg = s[i] == '-'
		i++
	}
	intStart := i
	for i < len(s) && isDigit(s[i]) {
		i++
	}
	intEnd := i
	fracStart, fracEnd := i, i
	if i < len(s) && s[i] == '.' {
		i++
		fracStart = i
		for i < len(s) && isDigit(s[i]) {
			i++
		}
		fracEnd = i
	}
	if i != len(s) || (intEnd == intStart && fracEnd == fracStart) {
		return decimal{}, false
	}
	d.intp = strings.TrimLeft(s[intStart:intEnd], "0")
	d.frac = strings.TrimRight(s[fracStart:fracEnd], "0")
	if d.isZero() {
		d.neg = false
	}
	return d, true
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func (d decimal) isZero() bool { return d.intp == "" && d.frac == "" }

// totalDigits returns the number of significant digits: the smallest t such
// that the value is i×10^-n with |i| < 10^t and n <= t.
func (d decimal) totalDigits() int { return len(d.intp) + len(d.frac) }

// fractionDigits returns the number of digits after the decimal point,
// trailing zeros excluded.
func (d decimal) fractionDigits() int { return len(d.frac) }

func (d decimal) cmp(o decimal) int {
	if d.neg != o.neg {
		if d.neg {
			return -1
		}
		return 1
	}
	c := cmpAbs(d, o)
	if d.neg {
		return -c
	}
	return c
}

func cmpAbs(a, b decimal) int {
	if len(a.intp) != len(b.intp) {
		if len(a.intp) < len(b.intp) {
			return -1
		}
		return 1
	}
	if c := strings.Compare(a.intp, b.intp); c != 0 {
		return c
	}
	return strings.Compare(a.frac, b.frac)
}

func (d decimal) String() string {
	var sb strings.Builder
	if d.neg {
		sb.WriteByte('-')
	}
	if d.intp == "" {
		sb.WriteByte('0')
	} else {
		sb.WriteString(d.intp)
	}
	if d.frac != "" {
		sb.WriteByte('.')
		sb.WriteString(d.frac)
	}
	return sb.String()
}

// isIntegerLexical reports whether s matches [\-+]?[0-9]+.
func isIntegerLexical(s string) bool {
	if s != "" && (s[0] == '+' || s[0] == '-') {
		s = s[1:]
	}
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isDigit(s[i]) {
			return false
		}
	}
	return true
}
