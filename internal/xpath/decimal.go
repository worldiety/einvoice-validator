package xpath

import (
	"math"
	"math/big"
	"strconv"
	"strings"
)

// divideMinScale is the minimum number of fractional digits of a decimal
// division (Saxon's BigDecimalValue.DIVIDE_PRECISION).
const divideMinScale = 18

// Decimal is an exact xs:decimal: unscaled × 10^-scale, like Java's
// BigDecimal. Values are immutable.
type Decimal struct {
	unscaled *big.Int
	scale    int
}

var (
	bigZero = big.NewInt(0)
	bigOne  = big.NewInt(1)
	bigTen  = big.NewInt(10)
)

func pow10(n int) *big.Int {
	if n < len(pow10Cache) {
		return pow10Cache[n]
	}
	return new(big.Int).Exp(bigTen, big.NewInt(int64(n)), nil)
}

var pow10Cache = func() []*big.Int {
	c := make([]*big.Int, 40)
	c[0] = big.NewInt(1)
	for i := 1; i < len(c); i++ {
		c[i] = new(big.Int).Mul(c[i-1], bigTen)
	}
	return c
}()

// newDecimal returns unscaled × 10^-scale with trailing zeros removed.
func newDecimal(unscaled *big.Int, scale int) Decimal {
	if unscaled.Sign() == 0 {
		return Decimal{unscaled: bigZero, scale: 0}
	}
	u := new(big.Int).Set(unscaled)
	r := new(big.Int)
	q := new(big.Int)
	for {
		q.QuoRem(u, bigTen, r)
		if r.Sign() != 0 {
			break
		}
		u, q = q, u
		scale--
	}
	return Decimal{unscaled: u, scale: scale}
}

// decimalFromInt returns an integer as a decimal with scale 0, as Saxon
// promotes an xs:integer operand of decimal arithmetic.
func decimalFromInt(i *big.Int) Decimal { return Decimal{unscaled: i, scale: 0} }

// DecimalFromInt64 returns i as a decimal.
func DecimalFromInt64(i int64) Decimal { return decimalFromInt(big.NewInt(i)) }

// ParseDecimal parses the lexical form of xs:decimal (no exponent).
func ParseDecimal(s string) (Decimal, bool) {
	s = trimXMLSpace(s)
	if s == "" {
		return Decimal{}, false
	}
	neg := false
	switch s[0] {
	case '+':
		s = s[1:]
	case '-':
		neg = true
		s = s[1:]
	}
	intPart, frac, hasDot := strings.Cut(s, ".")
	if intPart == "" && frac == "" {
		return Decimal{}, false
	}
	if hasDot && intPart == "" && frac == "" {
		return Decimal{}, false
	}
	for _, c := range intPart {
		if c < '0' || c > '9' {
			return Decimal{}, false
		}
	}
	for _, c := range frac {
		if c < '0' || c > '9' {
			return Decimal{}, false
		}
	}
	u, ok := new(big.Int).SetString(intPart+frac, 10)
	if !ok {
		if intPart+frac == "" {
			return Decimal{}, false
		}
		return Decimal{}, false
	}
	if neg {
		u.Neg(u)
	}
	return newDecimal(u, len(frac)), true
}

// decimalFromFloat converts a finite double exactly to the decimal of its
// shortest round-trip representation, as Saxon does.
func decimalFromFloat(f float64, bits int) (Decimal, bool) {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return Decimal{}, false
	}
	s := strconv.FormatFloat(f, 'f', -1, bits)
	d, ok := ParseDecimal(s)
	return d, ok
}

// Sign returns -1, 0 or +1.
func (d Decimal) Sign() int { return d.unscaled.Sign() }

func (d Decimal) aligned(o Decimal) (*big.Int, *big.Int, int) {
	switch {
	case d.scale == o.scale:
		return d.unscaled, o.unscaled, d.scale
	case d.scale > o.scale:
		return d.unscaled, new(big.Int).Mul(o.unscaled, pow10(d.scale-o.scale)), d.scale
	default:
		return new(big.Int).Mul(d.unscaled, pow10(o.scale-d.scale)), o.unscaled, o.scale
	}
}

// Cmp compares numerically.
func (d Decimal) Cmp(o Decimal) int {
	a, b, _ := d.aligned(o)
	return a.Cmp(b)
}

// Add returns d + o.
func (d Decimal) Add(o Decimal) Decimal {
	a, b, s := d.aligned(o)
	return newDecimal(new(big.Int).Add(a, b), s)
}

// Sub returns d - o.
func (d Decimal) Sub(o Decimal) Decimal {
	a, b, s := d.aligned(o)
	return newDecimal(new(big.Int).Sub(a, b), s)
}

// Mul returns d × o.
func (d Decimal) Mul(o Decimal) Decimal {
	return newDecimal(new(big.Int).Mul(d.unscaled, o.unscaled), d.scale+o.scale)
}

// Neg returns -d.
func (d Decimal) Neg() Decimal { return newDecimal(new(big.Int).Neg(d.unscaled), d.scale) }

// Div divides as Saxon does: the quotient is rounded half down to
// max(18, d.scale - o.scale + 18) fractional digits.
func (d Decimal) Div(o Decimal) (Decimal, bool) {
	if o.Sign() == 0 {
		return Decimal{}, false
	}
	scale := max(divideMinScale, d.scale-o.scale+divideMinScale)
	exp := scale - d.scale + o.scale
	num, den := d.unscaled, o.unscaled
	if exp >= 0 {
		num = new(big.Int).Mul(num, pow10(exp))
	} else {
		den = new(big.Int).Mul(den, pow10(-exp))
	}
	return newDecimal(roundQuotient(num, den, halfDown), scale), true
}

// Rem returns the remainder of the truncating division; its sign is the
// sign of d.
func (d Decimal) Rem(o Decimal) (Decimal, bool) {
	if o.Sign() == 0 {
		return Decimal{}, false
	}
	a, b, s := d.aligned(o)
	return newDecimal(new(big.Int).Rem(a, b), s), true
}

// IDiv returns the quotient truncated towards zero.
func (d Decimal) IDiv(o Decimal) (*big.Int, bool) {
	if o.Sign() == 0 {
		return nil, false
	}
	a, b, _ := d.aligned(o)
	return new(big.Int).Quo(a, b), true
}

type rounding int

const (
	halfUp rounding = iota
	halfDown
	halfEven
	floorMode
	ceilingMode
)

func roundQuotient(num, den *big.Int, mode rounding) *big.Int {
	q, r := new(big.Int).QuoRem(num, den, new(big.Int))
	if r.Sign() == 0 {
		return q
	}
	negative := (num.Sign() < 0) != (den.Sign() < 0)
	twice := new(big.Int).Abs(r)
	twice.Lsh(twice, 1)
	half := twice.Cmp(new(big.Int).Abs(den))
	var away bool
	switch mode {
	case halfUp:
		away = half >= 0
	case halfDown:
		away = half > 0
	case halfEven:
		away = half > 0 || (half == 0 && q.Bit(0) == 1)
	case floorMode:
		away = negative
	case ceilingMode:
		away = !negative
	}
	if !away {
		return q
	}
	if negative {
		return q.Sub(q, bigOne)
	}
	return q.Add(q, bigOne)
}

// setScale rounds to the given number of fractional digits.
func (d Decimal) setScale(scale int, mode rounding) Decimal {
	if scale >= d.scale {
		return newDecimal(new(big.Int).Mul(d.unscaled, pow10(scale-d.scale)), scale)
	}
	return newDecimal(roundQuotient(d.unscaled, pow10(d.scale-scale), mode), scale)
}

// Floor implements fn:floor.
func (d Decimal) Floor() Decimal { return d.setScale(0, floorMode) }

// Ceiling implements fn:ceiling.
func (d Decimal) Ceiling() Decimal { return d.setScale(0, ceilingMode) }

// Round implements fn:round: ties towards positive infinity.
func (d Decimal) Round() Decimal {
	if d.scale <= 0 {
		return d
	}
	switch d.Sign() {
	case -1:
		return d.setScale(0, halfDown)
	case 1:
		return d.setScale(0, halfUp)
	}
	return d
}

// RoundHalfToEven implements fn:round-half-to-even with a precision.
func (d Decimal) RoundHalfToEven(precision int) Decimal {
	if precision >= d.scale {
		return d
	}
	return d.setScale(precision, halfEven)
}

// IsInteger reports whether d has no fractional part.
func (d Decimal) IsInteger() bool {
	if d.scale <= 0 {
		return true
	}
	return new(big.Int).Rem(d.unscaled, pow10(d.scale)).Sign() == 0
}

// Int returns the integer part (truncated).
func (d Decimal) Int() *big.Int {
	if d.scale <= 0 {
		return new(big.Int).Mul(d.unscaled, pow10(-d.scale))
	}
	return new(big.Int).Quo(d.unscaled, pow10(d.scale))
}

// Float64 returns the nearest double.
func (d Decimal) Float64() float64 {
	f, _ := strconv.ParseFloat(d.sciString(), 64)
	return f
}

func (d Decimal) sciString() string {
	return d.unscaled.String() + "e" + strconv.Itoa(-d.scale)
}

// String returns the XPath string value: no exponent, "0" for zero.
func (d Decimal) String() string {
	text := d.unscaled.String()
	neg := strings.HasPrefix(text, "-")
	digits := strings.TrimPrefix(text, "-")
	var sb strings.Builder
	if d.scale == 0 {
		return text
	}
	if digits == "0" {
		return "0"
	}
	if neg {
		sb.WriteByte('-')
	}
	if d.scale < 0 {
		sb.WriteString(digits)
		sb.WriteString(strings.Repeat("0", -d.scale))
		return sb.String()
	}
	if d.scale >= len(digits) {
		sb.WriteString("0.")
		sb.WriteString(strings.Repeat("0", d.scale-len(digits)))
		sb.WriteString(digits)
		return sb.String()
	}
	sb.WriteString(digits[:len(digits)-d.scale])
	sb.WriteByte('.')
	sb.WriteString(digits[len(digits)-d.scale:])
	return sb.String()
}

func trimXMLSpace(s string) string {
	return strings.Trim(s, " \t\r\n")
}
