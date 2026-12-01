package xsd

import (
	"strconv"
	"strings"
)

// dtKind selects one of the date and time primitive types.
type dtKind uint8

const (
	kDateTime dtKind = iota
	kTime
	kDate
	kGYearMonth
	kGYear
	kGMonthDay
	kGDay
	kGMonth
)

// dateTime is a value of one of the date and time types. Fields absent from
// the kind keep the reference values used for comparison (year 1972 is not
// needed: comparisons only happen between values of the same kind).
type dateTime struct {
	kind   dtKind
	year   int64
	bigYr  string // non-empty if the year does not fit into year: the digits with sign
	month  int
	day    int
	hour   int
	minute int
	second int
	frac   string // fractional second digits without trailing zeros
	hasTZ  bool
	tz     int // offset in minutes
}

const maxYearDigits = 15

// parseDateTime parses the lexical form of kind k (whitespace already
// collapsed).
func parseDateTime(s string, k dtKind) (dateTime, bool) {
	v := dateTime{kind: k, year: 2000, month: 1, day: 1}
	p := &dtParser{s: s}
	ok := false
	switch k {
	case kDateTime:
		ok = p.date(&v) && p.lit('T') && p.time(&v)
	case kTime:
		ok = p.time(&v)
	case kDate:
		ok = p.date(&v)
	case kGYearMonth:
		ok = p.year(&v) && p.lit('-') && p.two(&v.month, 1, 12)
	case kGYear:
		ok = p.year(&v)
	case kGMonthDay:
		ok = p.lit('-') && p.lit('-') && p.two(&v.month, 1, 12) && p.lit('-') && p.two(&v.day, 1, 31)
		if ok && v.day > daysInMonth(2000, v.month) { // February 29 is allowed
			ok = false
		}
	case kGDay:
		ok = p.lit('-') && p.lit('-') && p.lit('-') && p.two(&v.day, 1, 31)
	case kGMonth:
		ok = p.lit('-') && p.lit('-') && p.two(&v.month, 1, 12)
	}
	if !ok {
		return v, false
	}
	if !p.timezone(&v) || p.i != len(s) {
		return v, false
	}
	if v.hour == 24 {
		// 24:00:00 is the first instant of the next day
		if v.minute != 0 || v.second != 0 || v.frac != "" {
			return v, false
		}
		if k == kTime {
			v.hour = 0
		}
	}
	return v, true
}

type dtParser struct {
	s string
	i int
}

func (p *dtParser) lit(c byte) bool {
	if p.i < len(p.s) && p.s[p.i] == c {
		p.i++
		return true
	}
	return false
}

func (p *dtParser) two(dst *int, lo, hi int) bool {
	if p.i+2 > len(p.s) || !isDigit(p.s[p.i]) || !isDigit(p.s[p.i+1]) {
		return false
	}
	n := int(p.s[p.i]-'0')*10 + int(p.s[p.i+1]-'0')
	if n < lo || n > hi {
		return false
	}
	*dst = n
	p.i += 2
	return true
}

// year parses '-'? yyyy+ (more than four digits without a leading zero,
// year zero excluded).
func (p *dtParser) year(v *dateTime) bool {
	neg := p.lit('-')
	start := p.i
	for p.i < len(p.s) && isDigit(p.s[p.i]) {
		p.i++
	}
	digits := p.s[start:p.i]
	if len(digits) < 4 || (len(digits) > 4 && digits[0] == '0') {
		return false
	}
	if strings.Trim(digits, "0") == "" {
		return false
	}
	if len(digits) > maxYearDigits {
		v.bigYr = digits
		if neg {
			v.bigYr = "-" + digits
			v.year = -1
		} else {
			v.year = 1
		}
		return true
	}
	n, _ := strconv.ParseInt(digits, 10, 64)
	if neg {
		n = -n
	}
	v.year = n
	return true
}

func (p *dtParser) date(v *dateTime) bool {
	if !(p.year(v) && p.lit('-') && p.two(&v.month, 1, 12) && p.lit('-') && p.two(&v.day, 1, 31)) {
		return false
	}
	if v.bigYr == "" && v.day > daysInMonth(v.year, v.month) {
		return false
	}
	if v.bigYr != "" && v.day > daysInMonth(2000, v.month) {
		return false // leap years among huge years are not computed: allow Feb 29
	}
	return true
}

func (p *dtParser) time(v *dateTime) bool {
	if !(p.two(&v.hour, 0, 24) && p.lit(':') && p.two(&v.minute, 0, 59) && p.lit(':') && p.two(&v.second, 0, 59)) {
		return false
	}
	if p.lit('.') {
		start := p.i
		for p.i < len(p.s) && isDigit(p.s[p.i]) {
			p.i++
		}
		if p.i == start {
			return false
		}
		v.frac = strings.TrimRight(p.s[start:p.i], "0")
	}
	return true
}

func (p *dtParser) timezone(v *dateTime) bool {
	if p.i == len(p.s) {
		return true
	}
	if p.lit('Z') {
		v.hasTZ = true
		return true
	}
	var sign int
	switch {
	case p.lit('+'):
		sign = 1
	case p.lit('-'):
		sign = -1
	default:
		return false
	}
	var h, m int
	if !(p.two(&h, 0, 14) && p.lit(':') && p.two(&m, 0, 59)) {
		return false
	}
	if h == 14 && m != 0 {
		return false
	}
	v.hasTZ = true
	v.tz = sign * (h*60 + m)
	return true
}

func isLeap(y int64) bool { return y%4 == 0 && (y%100 != 0 || y%400 == 0) }

func daysInMonth(y int64, m int) int {
	switch m {
	case 2:
		if isLeap(y) {
			return 29
		}
		return 28
	case 4, 6, 9, 11:
		return 30
	}
	return 31
}

// daysFromCivil returns the number of days since 1970-01-01 of a proleptic
// Gregorian date (year as written, no year zero handling needed for the
// relative order of valid values).
func daysFromCivil(y int64, m, d int) int64 {
	if m <= 2 {
		y--
	}
	era := y
	if era < 0 {
		era -= 399
	}
	era /= 400
	yoe := y - era*400
	mm := int64(m)
	if mm > 2 {
		mm -= 3
	} else {
		mm += 9
	}
	doy := (153*mm+2)/5 + int64(d) - 1
	doe := yoe*365 + yoe/4 - yoe/100 + doy
	return era*146097 + doe - 719468
}

// instant is a point on the time line in seconds (with a fraction).
type instant struct {
	big  string // set for huge years: compared lexically by magnitude only
	secs int64
	frac string
}

func (a instant) cmp(b instant) int {
	if a.big != "" || b.big != "" {
		return cmpBigYear(a.big, b.big, a.secs, b.secs)
	}
	switch {
	case a.secs < b.secs:
		return -1
	case a.secs > b.secs:
		return 1
	}
	return strings.Compare(a.frac, b.frac)
}

func cmpBigYear(a, b string, as, bs int64) int {
	sign := func(s string, secs int64) int {
		if s == "" {
			return 0
		}
		if s[0] == '-' {
			return -1
		}
		return 1
	}
	sa, sb := sign(a, as), sign(b, bs)
	if sa != sb {
		if sa < sb {
			return -1
		}
		return 1
	}
	// same sign, both huge: compare magnitudes
	ma, mb := strings.TrimPrefix(a, "-"), strings.TrimPrefix(b, "-")
	c := 0
	if len(ma) != len(mb) {
		c = -1
		if len(ma) > len(mb) {
			c = 1
		}
	} else {
		c = strings.Compare(ma, mb)
	}
	if sa < 0 {
		c = -c
	}
	return c
}

// at returns the instant of v, shifting it by -offset minutes (that is,
// normalized to UTC when offset is its timezone).
func (v dateTime) at(offset int) instant {
	if v.bigYr != "" {
		return instant{big: v.bigYr}
	}
	days := daysFromCivil(v.year, v.month, v.day)
	secs := days*86400 + int64(v.hour)*3600 + int64(v.minute)*60 + int64(v.second) - int64(offset)*60
	return instant{secs: secs, frac: v.frac}
}

// compare orders two values of the same kind as XML Schema 1.0 Part 2
// 3.2.7.4 defines it. ok is false if the order is indeterminate.
func (v dateTime) compare(o dateTime) (c int, ok bool) {
	if v.hasTZ == o.hasTZ {
		return v.at(v.tz).cmp(o.at(o.tz)), true
	}
	if v.hasTZ {
		c, ok := o.compare(v)
		return -c, ok
	}
	// v has no timezone, o has one
	p := o.at(o.tz)
	if v.at(14*60).cmp(p) > 0 { // v as early as possible is after o
		return 1, true
	}
	if v.at(-14*60).cmp(p) < 0 {
		return -1, true
	}
	return 0, false
}

// duration is an xs:duration value: a number of months and of seconds.
type duration struct {
	neg    bool
	months int64
	secs   int64
	frac   string
	huge   bool // a component exceeds the supported range; only equality of the lexical form is decidable
	lex    string
}

const maxDurationComponent = 1_000_000_000_000 // keeps all arithmetic within int64

// parseDuration parses -?P(nY)?(nM)?(nD)?(T(nH)?(nM)?(n(.n)?S)?)?.
func parseDuration(s string) (duration, bool) {
	d := duration{lex: s}
	i := 0
	if i < len(s) && s[i] == '-' {
		d.neg = true
		i++
	}
	if i >= len(s) || s[i] != 'P' {
		return d, false
	}
	i++
	any := false
	inTime := false
	order := "YMD"
	var y, mo, dd, h, mi, sec int64
	for i < len(s) {
		if s[i] == 'T' {
			if inTime {
				return d, false
			}
			inTime = true
			order = "HMS"
			i++
			if i == len(s) {
				return d, false // T without components
			}
			continue
		}
		start := i
		for i < len(s) && isDigit(s[i]) {
			i++
		}
		if i == start {
			return d, false
		}
		num := s[start:i]
		frac := ""
		if i < len(s) && s[i] == '.' {
			i++
			fs := i
			for i < len(s) && isDigit(s[i]) {
				i++
			}
			if i == fs {
				return d, false
			}
			frac = strings.TrimRight(s[fs:i], "0")
			if !inTime {
				return d, false
			}
			if frac == "" {
				frac = "0" // keeps the 'S' check below; normalized again later
			}
		}
		if i >= len(s) {
			return d, false
		}
		des := s[i]
		i++
		idx := strings.IndexByte(order, des)
		if idx < 0 {
			return d, false
		}
		if frac != "" && des != 'S' {
			return d, false
		}
		order = order[idx+1:]
		any = true
		n := int64(0)
		trimmed := strings.TrimLeft(num, "0")
		if len(trimmed) > 12 {
			d.huge = true
		} else if trimmed != "" {
			n, _ = strconv.ParseInt(trimmed, 10, 64)
		}
		if n > maxDurationComponent {
			d.huge = true
		}
		switch {
		case !inTime && des == 'Y':
			y = n
		case !inTime && des == 'M':
			mo = n
		case !inTime && des == 'D':
			dd = n
		case inTime && des == 'H':
			h = n
		case inTime && des == 'M':
			mi = n
		case inTime && des == 'S':
			sec = n
			d.frac = strings.TrimRight(frac, "0")
		}
	}
	if !any {
		return d, false
	}
	d.months = y*12 + mo
	d.secs = ((dd*24+h)*60+mi)*60 + sec
	if d.months == 0 && d.secs == 0 && d.frac == "" {
		d.neg = false
	}
	return d, true
}

// refDateTimes are the reference points of XML Schema 1.0 Part 2 3.2.6.2.
var refDateTimes = [4][2]int64{{1696, 9}, {1697, 2}, {1903, 3}, {1903, 7}}

// compare orders durations by adding them to the four reference points.
func (d duration) compare(o duration) (int, bool) {
	if d.huge || o.huge {
		if d.lex == o.lex {
			return 0, true
		}
		return 0, false
	}
	res := 0
	for i, ref := range refDateTimes {
		a, b := d.addTo(ref[0], ref[1]), o.addTo(ref[0], ref[1])
		c := a.cmp(b)
		if i == 0 {
			res = c
		} else if c != res {
			return 0, false
		}
	}
	return res, true
}

func (d duration) addTo(year, month int64) instant {
	months, secs := d.months, d.secs
	frac := d.frac
	if d.neg {
		months, secs = -months, -secs
	}
	m := month - 1 + months
	y := year + floorDiv(m, 12)
	m = m - floorDiv(m, 12)*12 + 1
	t := daysFromCivil(y, int(m), 1)*86400 + secs
	if frac != "" && d.neg {
		// -(s + 0.f) = -(s+1) + (1 - 0.f)
		t--
		frac = complementFrac(frac)
	}
	return instant{secs: t, frac: frac}
}

func floorDiv(a, b int64) int64 {
	q := a / b
	if (a%b != 0) && ((a < 0) != (b < 0)) {
		q--
	}
	return q
}

// complementFrac returns the digits of 1 - 0.f.
func complementFrac(f string) string {
	b := []byte(f)
	// 10^n - f digit by digit; the last digit of f is not zero, so no
	// borrow occurs.
	for i := range b {
		d := b[i] - '0'
		if i == len(b)-1 {
			b[i] = '0' + 10 - d
		} else {
			b[i] = '0' + 9 - d
		}
	}
	return strings.TrimRight(string(b), "0")
}
