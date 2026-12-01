package calc

import (
	"math/big"
	"strings"
)

// dec is a decimal number with the semantics of java.math.BigDecimal as far
// as Mustang's calculation uses it: exact addition, subtraction and
// multiplication, rounding HALF_UP to a given scale, and plain string
// formatting that keeps the scale.
type dec struct {
	u big.Int // unscaled value
	s int     // scale, never negative
}

var (
	ten     = big.NewInt(10)
	decZero = dec{}
	decOne  = intDec(1)
	dec100  = intDec(100)
)

func intDec(i int64) dec {
	var d dec
	d.u.SetInt64(i)
	return d
}

// maxScale bounds the scale of parsed numbers; xs:decimal values in
// invoices have a handful of fraction digits.
const maxScale = 1000

// parseDec parses a number as new BigDecimal(String) does: an optional
// sign, digits with an optional fraction and an optional exponent. A
// negative scale is normalized to 0, which changes no value.
func parseDec(s string) (dec, bool) {
	var d dec
	if s == "" {
		return d, false
	}
	mant, exp := s, 0
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		mant = s[:i]
		e, ok := parseExp(s[i+1:])
		if !ok {
			return d, false
		}
		exp = e
	}
	neg := false
	switch {
	case strings.HasPrefix(mant, "-"):
		neg, mant = true, mant[1:]
	case strings.HasPrefix(mant, "+"):
		mant = mant[1:]
	}
	intPart, frac, _ := strings.Cut(mant, ".")
	digits := intPart + frac
	if digits == "" || strings.Count(mant, ".") > 1 {
		return d, false
	}
	for _, c := range digits {
		if c < '0' || c > '9' {
			return d, false
		}
	}
	scale := len(frac) - exp
	if scale > maxScale || scale < -maxScale {
		return d, false
	}
	d.u.SetString(digits, 10)
	if scale < 0 {
		d.u.Mul(&d.u, pow10(-scale))
		scale = 0
	}
	d.s = scale
	if neg {
		d.u.Neg(&d.u)
	}
	return d, true
}

func parseExp(s string) (int, bool) {
	neg := false
	switch {
	case strings.HasPrefix(s, "-"):
		neg, s = true, s[1:]
	case strings.HasPrefix(s, "+"):
		s = s[1:]
	}
	if s == "" || len(s) > 6 {
		return 0, false
	}
	e := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, false
		}
		e = e*10 + int(c-'0')
	}
	if neg {
		e = -e
	}
	return e, true
}

func pow10(n int) *big.Int {
	return new(big.Int).Exp(ten, big.NewInt(int64(n)), nil)
}

// rescaled returns the unscaled value of d at scale s >= d.s.
func (d dec) rescaled(s int) *big.Int {
	if s == d.s {
		return new(big.Int).Set(&d.u)
	}
	return new(big.Int).Mul(&d.u, pow10(s-d.s))
}

func (d dec) add(e dec) dec {
	s := max(d.s, e.s)
	var r dec
	r.u.Add(d.rescaled(s), e.rescaled(s))
	r.s = s
	return r
}

func (d dec) sub(e dec) dec { return d.add(e.neg()) }

func (d dec) neg() dec {
	var r dec
	r.u.Neg(&d.u)
	r.s = d.s
	return r
}

func (d dec) mul(e dec) dec {
	var r dec
	r.u.Mul(&d.u, &e.u)
	r.s = d.s + e.s
	return r
}

// percent returns d / 100, which is exact.
func (d dec) percent() dec {
	var r dec
	r.u.Set(&d.u)
	r.s = d.s + 2
	return r
}

// setScale rounds d HALF_UP to scale s.
func (d dec) setScale(s int) dec {
	if s >= d.s {
		var r dec
		r.u.Set(d.rescaled(s))
		r.s = s
		return r
	}
	var r dec
	r.u.Set(roundHalfUp(&d.u, pow10(d.s-s)))
	r.s = s
	return r
}

// div returns d / e rounded HALF_UP to scale s, as
// BigDecimal.divide(e, s, RoundingMode.HALF_UP). e must not be zero.
func (d dec) div(e dec, s int) dec {
	num := new(big.Int).Mul(&d.u, pow10(e.s+s))
	den := new(big.Int).Mul(&e.u, pow10(d.s))
	var r dec
	r.u.Set(roundHalfUp(num, den))
	r.s = s
	return r
}

// roundHalfUp returns num / den rounded half away from zero.
func roundHalfUp(num, den *big.Int) *big.Int {
	neg := (num.Sign() < 0) != (den.Sign() < 0)
	n := new(big.Int).Abs(num)
	dd := new(big.Int).Abs(den)
	q, r := new(big.Int).QuoRem(n, dd, new(big.Int))
	if r.Lsh(r, 1).Cmp(dd) >= 0 {
		q.Add(q, big.NewInt(1))
	}
	if neg {
		q.Neg(q)
	}
	return q
}

func (d dec) cmp(e dec) int {
	s := max(d.s, e.s)
	return d.rescaled(s).Cmp(e.rescaled(s))
}

func (d dec) isZero() bool { return d.u.Sign() == 0 }

// normalized formats d without trailing fraction zeros, so that equal
// values have equal strings.
func (d dec) normalized() string {
	s := d.String()
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	if s == "-0" {
		s = "0"
	}
	return s
}

// String formats d as BigDecimal.toPlainString does.
func (d dec) String() string {
	digits := new(big.Int).Abs(&d.u).String()
	sign := ""
	if d.u.Sign() < 0 {
		sign = "-"
	}
	if d.s == 0 {
		return sign + digits
	}
	if len(digits) <= d.s {
		digits = strings.Repeat("0", d.s-len(digits)+1) + digits
	}
	return sign + digits[:len(digits)-d.s] + "." + digits[len(digits)-d.s:]
}
