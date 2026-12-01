package xpath

import (
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// DateTime is a value of xs:dateTime, xs:date, xs:time or one of the
// Gregorian types. Fields not present in the type are zero.
type DateTime struct {
	T            Type
	Year         int64
	Month, Day   int
	Hour, Minute int
	Second       int
	Nano         int // fractional seconds in nanoseconds
	HasTZ        bool
	TZ           int // offset in minutes
	endOfDay     bool
}

func (d DateTime) Type() Type { return d.T }

func pad(n int64, width int) string {
	neg := n < 0
	if neg {
		n = -n
	}
	s := strconv.FormatInt(n, 10)
	for len(s) < width {
		s = "0" + s
	}
	if neg {
		s = "-" + s
	}
	return s
}

func (d DateTime) tzString() string {
	if !d.HasTZ {
		return ""
	}
	if d.TZ == 0 {
		return "Z"
	}
	sign := "+"
	tz := d.TZ
	if tz < 0 {
		sign = "-"
		tz = -tz
	}
	return sign + pad(int64(tz/60), 2) + ":" + pad(int64(tz%60), 2)
}

func (d DateTime) timeString() string {
	s := pad(int64(d.Hour), 2) + ":" + pad(int64(d.Minute), 2) + ":" + pad(int64(d.Second), 2)
	if d.Nano > 0 {
		frac := strings.TrimRight(fmt.Sprintf("%09d", d.Nano), "0")
		s += "." + frac
	}
	return s
}

func (d DateTime) String() string {
	ys := pad(d.Year, 4)
	switch d.T {
	case TDateTime:
		return ys + "-" + pad(int64(d.Month), 2) + "-" + pad(int64(d.Day), 2) + "T" + d.timeString() + d.tzString()
	case TDate:
		return ys + "-" + pad(int64(d.Month), 2) + "-" + pad(int64(d.Day), 2) + d.tzString()
	case TTime:
		return d.timeString() + d.tzString()
	case TGYearMonth:
		return ys + "-" + pad(int64(d.Month), 2) + d.tzString()
	case TGYear:
		return ys + d.tzString()
	case TGMonthDay:
		return "--" + pad(int64(d.Month), 2) + "-" + pad(int64(d.Day), 2) + d.tzString()
	case TGDay:
		return "---" + pad(int64(d.Day), 2) + d.tzString()
	case TGMonth:
		return "--" + pad(int64(d.Month), 2) + d.tzString()
	}
	return ""
}

var (
	reDateTime = regexp.MustCompile(`^(-?[0-9]{4,})-([0-9]{2})-([0-9]{2})T([0-9]{2}):([0-9]{2}):([0-9]{2})(\.[0-9]+)?(Z|[+-][0-9]{2}:[0-9]{2})?$`)
	reDate     = regexp.MustCompile(`^(-?[0-9]{4,})-([0-9]{2})-([0-9]{2})(Z|[+-][0-9]{2}:[0-9]{2})?$`)
	reTime     = regexp.MustCompile(`^([0-9]{2}):([0-9]{2}):([0-9]{2})(\.[0-9]+)?(Z|[+-][0-9]{2}:[0-9]{2})?$`)
	reGYM      = regexp.MustCompile(`^(-?[0-9]{4,})-([0-9]{2})(Z|[+-][0-9]{2}:[0-9]{2})?$`)
	reGY       = regexp.MustCompile(`^(-?[0-9]{4,})(Z|[+-][0-9]{2}:[0-9]{2})?$`)
	reGMD      = regexp.MustCompile(`^--([0-9]{2})-([0-9]{2})(Z|[+-][0-9]{2}:[0-9]{2})?$`)
	reGD       = regexp.MustCompile(`^---([0-9]{2})(Z|[+-][0-9]{2}:[0-9]{2})?$`)
	reGM       = regexp.MustCompile(`^--([0-9]{2})(Z|[+-][0-9]{2}:[0-9]{2})?$`)
)

func daysIn(year int64, month int) int {
	switch month {
	case 2:
		if (year%4 == 0 && year%100 != 0) || year%400 == 0 {
			return 29
		}
		return 28
	case 4, 6, 9, 11:
		return 30
	}
	return 31
}

func parseYear(s string) (int64, bool) {
	if strings.HasPrefix(s, "0") && len(s) > 4 || strings.HasPrefix(s, "-0") && len(s) > 5 {
		return 0, false
	}
	y, err := strconv.ParseInt(s, 10, 64)
	if err != nil || y == 0 {
		return 0, false
	}
	return y, true
}

func parseTZ(s string, d *DateTime) bool {
	if s == "" {
		return true
	}
	d.HasTZ = true
	if s == "Z" {
		return true
	}
	h, _ := strconv.Atoi(s[1:3])
	m, _ := strconv.Atoi(s[4:6])
	if h > 14 || m > 59 || (h == 14 && m != 0) {
		return false
	}
	d.TZ = h*60 + m
	if s[0] == '-' {
		d.TZ = -d.TZ
	}
	return true
}

func parseFrac(s string) int {
	if s == "" {
		return 0
	}
	s = s[1:]
	if len(s) > 9 {
		s = s[:9]
	}
	for len(s) < 9 {
		s += "0"
	}
	n, _ := strconv.Atoi(s)
	return n
}

// ParseDateTime parses the lexical form of a date/time type.
func ParseDateTime(t Type, s string) (DateTime, bool) {
	s = trimXMLSpace(s)
	d := DateTime{T: t, Month: 1, Day: 1, Year: 1972}
	atoi := func(x string) int { n, _ := strconv.Atoi(x); return n }
	var ok bool
	switch t {
	case TDateTime:
		m := reDateTime.FindStringSubmatch(s)
		if m == nil {
			return d, false
		}
		if d.Year, ok = parseYear(m[1]); !ok {
			return d, false
		}
		d.Month, d.Day, d.Hour, d.Minute, d.Second = atoi(m[2]), atoi(m[3]), atoi(m[4]), atoi(m[5]), atoi(m[6])
		d.Nano = parseFrac(m[7])
		if !parseTZ(m[8], &d) {
			return d, false
		}
	case TDate:
		m := reDate.FindStringSubmatch(s)
		if m == nil {
			return d, false
		}
		if d.Year, ok = parseYear(m[1]); !ok {
			return d, false
		}
		d.Month, d.Day = atoi(m[2]), atoi(m[3])
		if !parseTZ(m[4], &d) {
			return d, false
		}
	case TTime:
		m := reTime.FindStringSubmatch(s)
		if m == nil {
			return d, false
		}
		d.Hour, d.Minute, d.Second = atoi(m[1]), atoi(m[2]), atoi(m[3])
		d.Nano = parseFrac(m[4])
		if !parseTZ(m[5], &d) {
			return d, false
		}
	case TGYearMonth:
		m := reGYM.FindStringSubmatch(s)
		if m == nil {
			return d, false
		}
		if d.Year, ok = parseYear(m[1]); !ok {
			return d, false
		}
		d.Month = atoi(m[2])
		if !parseTZ(m[3], &d) {
			return d, false
		}
	case TGYear:
		m := reGY.FindStringSubmatch(s)
		if m == nil {
			return d, false
		}
		if d.Year, ok = parseYear(m[1]); !ok {
			return d, false
		}
		if !parseTZ(m[2], &d) {
			return d, false
		}
	case TGMonthDay:
		m := reGMD.FindStringSubmatch(s)
		if m == nil {
			return d, false
		}
		d.Month, d.Day = atoi(m[1]), atoi(m[2])
		if !parseTZ(m[3], &d) {
			return d, false
		}
	case TGDay:
		m := reGD.FindStringSubmatch(s)
		if m == nil {
			return d, false
		}
		d.Day = atoi(m[1])
		if !parseTZ(m[2], &d) {
			return d, false
		}
	case TGMonth:
		m := reGM.FindStringSubmatch(s)
		if m == nil {
			return d, false
		}
		d.Month = atoi(m[1])
		if !parseTZ(m[2], &d) {
			return d, false
		}
	default:
		return d, false
	}
	if d.Month < 1 || d.Month > 12 || d.Day < 1 || d.Day > daysIn(d.Year, d.Month) {
		return d, false
	}
	if d.Minute > 59 || d.Second > 59 {
		return d, false
	}
	if d.Hour == 24 {
		if d.Minute != 0 || d.Second != 0 || d.Nano != 0 {
			return d, false
		}
		// 24:00:00 is the start of the next day
		d.Hour = 0
		if t == TDateTime {
			d = d.addSeconds(86400)
		}
	} else if d.Hour > 23 {
		return d, false
	}
	return d, true
}

// julianDay returns the number of days since 0001-01-01 (proleptic
// Gregorian) for a date.
func julianDay(y int64, m, d int) int64 {
	// algorithm from "Calendrical Calculations", days from civil
	if m <= 2 {
		y--
	}
	era := y / 400
	if y < 0 && y%400 != 0 {
		era--
	}
	yoe := y - era*400
	mp := (m + 9) % 12
	doy := int64((153*mp+2)/5 + d - 1)
	doe := yoe*365 + yoe/4 - yoe/100 + doy
	return era*146097 + doe
}

func civilFromDays(z int64) (int64, int, int) {
	era := z / 146097
	if z < 0 && z%146097 != 0 {
		era--
	}
	doe := z - era*146097
	yoe := (doe - doe/1460 + doe/36524 - doe/146096) / 365
	y := yoe + era*400
	doy := doe - (365*yoe + yoe/4 - yoe/100)
	mp := (5*doy + 2) / 153
	d := int(doy - (153*mp+2)/5 + 1)
	m := int(mp + 3)
	if m > 12 {
		m -= 12
	}
	if m <= 2 {
		y++
	}
	return y, m, d
}

// seconds returns seconds since the epoch of julianDay, normalized to UTC
// using implicitTZ minutes for values without timezone.
func (d DateTime) seconds(implicitTZ int) *big.Int {
	days := julianDay(d.Year, d.Month, d.Day)
	secs := days*86400 + int64(d.Hour*3600+d.Minute*60+d.Second)
	tz := implicitTZ
	if d.HasTZ {
		tz = d.TZ
	}
	secs -= int64(tz * 60)
	return big.NewInt(secs)
}

func (d DateTime) addSeconds(delta int64) DateTime {
	days := julianDay(d.Year, d.Month, d.Day)
	secs := int64(d.Hour*3600+d.Minute*60+d.Second) + delta
	dd := secs / 86400
	secs %= 86400
	if secs < 0 {
		secs += 86400
		dd--
	}
	d.Year, d.Month, d.Day = civilFromDays(days + dd)
	d.Hour = int(secs / 3600)
	d.Minute = int(secs % 3600 / 60)
	d.Second = int(secs % 60)
	return d
}

// compareDateTime compares two values of the same type.
func compareDateTime(a, b DateTime, implicitTZ int) int {
	sa, sb := a.seconds(implicitTZ), b.seconds(implicitTZ)
	if c := sa.Cmp(sb); c != 0 {
		return c
	}
	switch {
	case a.Nano < b.Nano:
		return -1
	case a.Nano > b.Nano:
		return 1
	}
	return 0
}

// Duration is an xs:duration, xs:yearMonthDuration or xs:dayTimeDuration.
type Duration struct {
	T       Type
	Months  int64
	Seconds Decimal
}

func (d Duration) Type() Type { return d.T }

func (d Duration) String() string {
	months := d.Months
	secs := d.Seconds
	neg := months < 0 || secs.Sign() < 0
	if neg {
		months = -months
		secs = secs.Neg()
	}
	var sb strings.Builder
	if neg {
		sb.WriteByte('-')
	}
	sb.WriteByte('P')
	y, m := months/12, months%12
	if y != 0 {
		sb.WriteString(strconv.FormatInt(y, 10) + "Y")
	}
	if m != 0 {
		sb.WriteString(strconv.FormatInt(m, 10) + "M")
	}
	if secs.Sign() != 0 {
		whole := secs.Int()
		frac := secs.Sub(decimalFromInt(whole))
		w := whole.Int64()
		days, rest := w/86400, w%86400
		h, mi, s := rest/3600, rest%3600/60, rest%60
		if days != 0 {
			sb.WriteString(strconv.FormatInt(days, 10) + "D")
		}
		if h != 0 || mi != 0 || s != 0 || frac.Sign() != 0 {
			sb.WriteByte('T')
			if h != 0 {
				sb.WriteString(strconv.FormatInt(h, 10) + "H")
			}
			if mi != 0 {
				sb.WriteString(strconv.FormatInt(mi, 10) + "M")
			}
			if s != 0 || frac.Sign() != 0 {
				sb.WriteString(decimalFromInt(big.NewInt(s)).Add(frac).String() + "S")
			}
		}
	}
	if months == 0 && secs.Sign() == 0 {
		if d.T == TYearMonthDuration {
			return "P0M"
		}
		return "PT0S"
	}
	return sb.String()
}

var reDuration = regexp.MustCompile(`^(-)?P(?:([0-9]+)Y)?(?:([0-9]+)M)?(?:([0-9]+)D)?(?:T(?:([0-9]+)H)?(?:([0-9]+)M)?(?:([0-9]+(?:\.[0-9]+)?)S)?)?$`)

// ParseDuration parses a duration of type t.
func ParseDuration(t Type, s string) (Duration, bool) {
	s = trimXMLSpace(s)
	m := reDuration.FindStringSubmatch(s)
	if m == nil || s == "P" || s == "-P" || strings.HasSuffix(s, "T") {
		return Duration{}, false
	}
	n := func(x string) int64 { v, _ := strconv.ParseInt(x, 10, 64); return v }
	d := Duration{T: t}
	d.Months = n(m[2])*12 + n(m[3])
	secs := n(m[4])*86400 + n(m[5])*3600 + n(m[6])*60
	d.Seconds = DecimalFromInt64(secs)
	if m[7] != "" {
		f, _ := ParseDecimal(m[7])
		d.Seconds = d.Seconds.Add(f)
	}
	switch t {
	case TYearMonthDuration:
		if m[4] != "" || m[5] != "" || m[6] != "" || m[7] != "" {
			return d, false
		}
	case TDayTimeDuration:
		if m[2] != "" || m[3] != "" {
			return d, false
		}
	}
	if m[1] == "-" {
		d.Months = -d.Months
		d.Seconds = d.Seconds.Neg()
	}
	d.Seconds = newDecimal(d.Seconds.unscaled, d.Seconds.scale)
	return d, true
}

// nowDateTime converts a time to an xs:dateTime with timezone.
func nowDateTime(t time.Time) DateTime {
	_, off := t.Zone()
	return DateTime{T: TDateTime, Year: int64(t.Year()), Month: int(t.Month()), Day: t.Day(),
		Hour: t.Hour(), Minute: t.Minute(), Second: t.Second(), Nano: t.Nanosecond(), HasTZ: true, TZ: off / 60}
}
