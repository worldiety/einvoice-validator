package xsd

import (
	"strings"
)

// primitive identifies the primitive type a value belongs to.
type primitive uint8

const (
	pAnySimple primitive = iota
	pString
	pBoolean
	pDecimal
	pFloat
	pDouble
	pDuration
	pDateTime
	pTime
	pDate
	pGYearMonth
	pGYear
	pGMonthDay
	pGDay
	pGMonth
	pHexBinary
	pBase64Binary
	pAnyURI
	pQName
	pNOTATION
	pList // a list value; not a primitive type
)

var primitiveNames = [...]string{
	pAnySimple: "anySimpleType", pString: "string", pBoolean: "boolean", pDecimal: "decimal",
	pFloat: "float", pDouble: "double", pDuration: "duration", pDateTime: "dateTime", pTime: "time",
	pDate: "date", pGYearMonth: "gYearMonth", pGYear: "gYear", pGMonthDay: "gMonthDay", pGDay: "gDay",
	pGMonth: "gMonth", pHexBinary: "hexBinary", pBase64Binary: "base64Binary", pAnyURI: "anyURI",
	pQName: "QName", pNOTATION: "NOTATION",
}

func (p primitive) dtKind() dtKind {
	switch p {
	case pTime:
		return kTime
	case pDate:
		return kDate
	case pGYearMonth:
		return kGYearMonth
	case pGYear:
		return kGYear
	case pGMonthDay:
		return kGMonthDay
	case pGDay:
		return kGDay
	case pGMonth:
		return kGMonth
	}
	return kDateTime
}

// ordered reports whether values of the primitive have an order relation
// that the bound facets use.
func (p primitive) ordered() bool {
	switch p {
	case pDecimal, pFloat, pDouble, pDuration, pDateTime, pTime, pDate, pGYearMonth, pGYear, pGMonthDay, pGDay, pGMonth:
		return true
	}
	return false
}

// value is a value of a simple type: an atomic value of a primitive type,
// or a list of atomic values.
type value struct {
	prim  primitive
	str   string // string, anyURI, anySimpleType: the normalized value; hex/base64: canonical upper/lower-case insensitive form
	dec   decimal
	flt   floatValue
	b     bool
	dt    dateTime
	dur   duration
	octs  int // binary length in octets
	qn    qname
	items []value
}

// parsePrimitive parses the normalized lexical form s of primitive p.
func parsePrimitive(p primitive, s string, ns nsResolver) (value, bool) {
	v := value{prim: p}
	ok := true
	switch p {
	case pAnySimple, pString:
		v.str = s
	case pBoolean:
		v.b, ok = parseBoolean(s)
	case pDecimal:
		v.dec, ok = parseDecimal(s)
	case pFloat:
		v.flt, ok = parseFloat(s, 32)
	case pDouble:
		v.flt, ok = parseFloat(s, 64)
	case pDuration:
		v.dur, ok = parseDuration(s)
	case pDateTime, pTime, pDate, pGYearMonth, pGYear, pGMonthDay, pGDay, pGMonth:
		v.dt, ok = parseDateTime(s, p.dtKind())
	case pHexBinary:
		v.octs, ok = decodeHex(s)
		v.str = strings.ToUpper(s)
	case pBase64Binary:
		v.octs, ok = decodeBase64(s)
		v.str = strings.ReplaceAll(s, " ", "")
	case pAnyURI:
		v.str = s
		ok = isAnyURI(s)
	case pQName, pNOTATION:
		prefix, local, valid := splitQName(s)
		if !valid {
			return v, false
		}
		if ns == nil {
			return v, false
		}
		uri, found := ns.LookupNamespace(prefix)
		if !found {
			return v, false
		}
		v.qn = qname{uri, local}
		v.str = s
	}
	return v, ok
}

// equal is the equality of XML Schema 1.0 values, used by the enumeration
// facet and by fixed value constraints.
func (a value) equal(b value) bool {
	if a.prim != b.prim {
		return false
	}
	switch a.prim {
	case pList:
		if len(a.items) != len(b.items) {
			return false
		}
		for i := range a.items {
			if !a.items[i].equal(b.items[i]) {
				return false
			}
		}
		return true
	case pAnySimple, pString, pAnyURI, pHexBinary, pBase64Binary:
		return a.str == b.str
	case pBoolean:
		return a.b == b.b
	case pDecimal:
		return a.dec.cmp(b.dec) == 0
	case pFloat, pDouble:
		if a.flt.nan || b.flt.nan {
			return a.flt.nan && b.flt.nan
		}
		return a.flt.f == b.flt.f
	case pDuration:
		c, ok := a.dur.compare(b.dur)
		return ok && c == 0
	case pQName, pNOTATION:
		return a.qn == b.qn
	default:
		c, ok := a.dt.compare(b.dt)
		return ok && c == 0
	}
}

// compare orders two values of the same ordered primitive. ok is false if
// they are incomparable.
func (a value) compare(b value) (int, bool) {
	if a.prim != b.prim {
		return 0, false
	}
	switch a.prim {
	case pDecimal:
		return a.dec.cmp(b.dec), true
	case pFloat, pDouble:
		if a.flt.nan || b.flt.nan {
			return 0, false
		}
		switch {
		case a.flt.f < b.flt.f:
			return -1, true
		case a.flt.f > b.flt.f:
			return 1, true
		}
		return 0, true
	case pDuration:
		return a.dur.compare(b.dur)
	case pDateTime, pTime, pDate, pGYearMonth, pGYear, pGMonthDay, pGDay, pGMonth:
		return a.dt.compare(b.dt)
	}
	return 0, false
}

// length returns the length the length facets measure.
func (a value) length() int {
	switch a.prim {
	case pList:
		return len(a.items)
	case pHexBinary, pBase64Binary:
		return a.octs
	}
	return len([]rune(a.str))
}
