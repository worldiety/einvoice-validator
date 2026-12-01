package xsd

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

type variety uint8

const (
	atomic variety = iota
	list
	union
)

// simpleType is a simple type definition.
type simpleType struct {
	name    qname // zero for anonymous types
	variety variety
	base    *simpleType // nil for anySimpleType
	prim    primitive   // the primitive type of an atomic type
	item    *simpleType // list item type
	members []*simpleType
	ws      wsMode
	// lexical is the lexical check of the nearest built-in derived type,
	// such as integer or NCName, inherited by types derived from it.
	lexical func(string) bool
	// builtin is the nearest built-in ancestor (or the type itself).
	builtin *simpleType
	facets  facets
	final   derivSet

	idKind idKind // ID, IDREF or IDREFS semantics inherited from built-ins

	// loading
	decl   *schemaElem
	state  resolveState
	srcRef string
}

type idKind uint8

const (
	idNone idKind = iota
	idID
	idIDREF
	idIDREFS
)

// facets holds the effective constraining facets of a simple type,
// including those inherited from its base types.
type facets struct {
	length, minLength, maxLength int // -1 if absent
	totalDigits, fractionDigits  int // -1 if absent
	// patterns: the value must match one pattern of every step.
	patterns                           [][]*pattern
	enum                               []value
	enumLex                            []string
	minIncl, maxIncl, minExcl, maxExcl *bound
}

type pattern struct {
	src string
	re  *regexp.Regexp
}

type bound struct {
	v   value
	lex string
}

func noFacets() facets {
	return facets{length: -1, minLength: -1, maxLength: -1, totalDigits: -1, fractionDigits: -1}
}

// valueError describes why a value is invalid.
type valueError struct {
	rule string
	msg  string
}

func (t *simpleType) isBuiltin() bool { return t.name.ns == xsdNS && t.builtin == t }

// displayName returns the name libxml2 style messages use for the type.
func (t *simpleType) displayName() string {
	if t.name.local == "" {
		return ""
	}
	if t.name.ns == xsdNS {
		return "xs:" + t.name.local
	}
	return t.name.String()
}

func (t *simpleType) kindWord() string {
	switch t.variety {
	case list:
		return "list"
	case union:
		return "union"
	}
	return "atomic"
}

func (t *simpleType) typeRef() string {
	if n := t.displayName(); n != "" {
		return fmt.Sprintf("the %s type '%s'", t.kindWord(), n)
	}
	return fmt.Sprintf("the local %s type", t.kindWord())
}

// derivesFrom reports whether t is base or derived from it by restriction
// (list and union types derive from anySimpleType).
func (t *simpleType) derivesFrom(base *simpleType) bool {
	for x := t; x != nil; x = x.base {
		if x == base {
			return true
		}
	}
	return false
}

// validate checks the lexical form s against the type and returns its
// value. ns resolves namespace prefixes of QName values.
func (t *simpleType) validate(s string, ns nsResolver) (value, *valueError) {
	norm := normalizeSpace(s, t.ws)
	var v value
	switch t.variety {
	case atomic:
		var ok bool
		v, ok = parsePrimitive(t.prim, norm, ns)
		if !ok || (t.lexical != nil && !t.lexical(norm)) {
			return v, &valueError{"cvc-datatype-valid.1.2.1", fmt.Sprintf("'%s' is not a valid value of %s.", norm, t.typeRef())}
		}
	case list:
		v.prim = pList
		if norm != "" {
			for item := range strings.SplitSeq(norm, " ") {
				iv, err := t.item.validate(item, ns)
				if err != nil {
					return v, &valueError{"cvc-datatype-valid.1.2.2", fmt.Sprintf("'%s' is not a valid value of %s: item: %s", norm, t.typeRef(), err.msg)}
				}
				v.items = append(v.items, iv)
			}
		}
	case union:
		found := false
		for _, m := range t.members {
			mv, err := m.validate(s, ns)
			if err == nil {
				v, found = mv, true
				break
			}
		}
		if !found {
			return v, &valueError{"cvc-datatype-valid.1.2.3", fmt.Sprintf("'%s' is not a valid value of %s.", norm, t.typeRef())}
		}
	}
	if err := t.facets.check(norm, v); err != nil {
		return v, err
	}
	return v, nil
}

// check validates a value against the facets.
func (f *facets) check(norm string, v value) *valueError {
	for _, step := range f.patterns {
		matched := false
		for _, p := range step {
			if p.re.MatchString(norm) {
				matched = true
				break
			}
		}
		if !matched {
			return &valueError{"cvc-pattern-valid", fmt.Sprintf("[facet 'pattern'] The value '%s' is not accepted by the pattern '%s'.", norm, step[0].src)}
		}
	}
	if f.enum != nil {
		found := false
		for _, e := range f.enum {
			if v.equal(e) {
				found = true
				break
			}
		}
		if !found {
			return &valueError{"cvc-enumeration-valid", fmt.Sprintf("[facet 'enumeration'] The value '%s' is not an element of the set {%s}.", norm, quoteList(f.enumLex))}
		}
	}
	if f.length >= 0 || f.minLength >= 0 || f.maxLength >= 0 {
		if v.prim != pQName && v.prim != pNOTATION {
			n := v.length()
			if f.length >= 0 && n != f.length {
				return &valueError{"cvc-length-valid", fmt.Sprintf("[facet 'length'] The value '%s' has a length of '%d'; this differs from the allowed length of '%d'.", norm, n, f.length)}
			}
			if f.minLength >= 0 && n < f.minLength {
				return &valueError{"cvc-minLength-valid", fmt.Sprintf("[facet 'minLength'] The value '%s' has a length of '%d'; this underruns the allowed minimum length of '%d'.", norm, n, f.minLength)}
			}
			if f.maxLength >= 0 && n > f.maxLength {
				return &valueError{"cvc-maxLength-valid", fmt.Sprintf("[facet 'maxLength'] The value '%s' has a length of '%d'; this exceeds the allowed maximum length of '%d'.", norm, n, f.maxLength)}
			}
		}
	}
	if v.prim == pDecimal {
		if f.totalDigits >= 0 && v.dec.totalDigits() > f.totalDigits {
			return &valueError{"cvc-totalDigits-valid", fmt.Sprintf("[facet 'totalDigits'] The value '%s' has more digits than are allowed ('%d').", norm, f.totalDigits)}
		}
		if f.fractionDigits >= 0 && v.dec.fractionDigits() > f.fractionDigits {
			return &valueError{"cvc-fractionDigits-valid", fmt.Sprintf("[facet 'fractionDigits'] The value '%s' has more fractional digits than are allowed ('%d').", norm, f.fractionDigits)}
		}
	}
	if b := f.minIncl; b != nil {
		if c, ok := v.compare(b.v); !ok || c < 0 {
			return &valueError{"cvc-minInclusive-valid", fmt.Sprintf("[facet 'minInclusive'] The value '%s' is less than the minimum value allowed ('%s').", norm, b.lex)}
		}
	}
	if b := f.minExcl; b != nil {
		if c, ok := v.compare(b.v); !ok || c <= 0 {
			return &valueError{"cvc-minExclusive-valid", fmt.Sprintf("[facet 'minExclusive'] The value '%s' must be greater than '%s'.", norm, b.lex)}
		}
	}
	if b := f.maxIncl; b != nil {
		if c, ok := v.compare(b.v); !ok || c > 0 {
			return &valueError{"cvc-maxInclusive-valid", fmt.Sprintf("[facet 'maxInclusive'] The value '%s' is greater than the maximum value allowed ('%s').", norm, b.lex)}
		}
	}
	if b := f.maxExcl; b != nil {
		if c, ok := v.compare(b.v); !ok || c >= 0 {
			return &valueError{"cvc-maxExclusive-valid", fmt.Sprintf("[facet 'maxExclusive'] The value '%s' must be less than '%s'.", norm, b.lex)}
		}
	}
	return nil
}

func quoteList(ss []string) string {
	var sb strings.Builder
	for i, s := range ss {
		if i > 0 {
			sb.WriteString(", ")
		}
		sb.WriteString("'" + s + "'")
	}
	return sb.String()
}

// builtin simple types, indexed by local name.
var builtinSimple = map[string]*simpleType{}

func newBuiltin(name string, base *simpleType, prim primitive, ws wsMode, lexical func(string) bool) *simpleType {
	t := &simpleType{name: qname{xsdNS, name}, base: base, prim: prim, ws: ws, facets: noFacets(), state: resolved}
	if base != nil {
		t.facets = base.facets
		if lexical == nil {
			lexical = base.lexical
		}
		t.idKind = base.idKind
	}
	t.lexical = lexical
	t.builtin = t
	builtinSimple[name] = t
	return t
}

func newBuiltinList(name string, item *simpleType) *simpleType {
	t := &simpleType{name: qname{xsdNS, name}, base: builtinSimple["anySimpleType"], variety: list, item: item, ws: wsCollapse, facets: noFacets(), state: resolved}
	t.facets.minLength = 1
	t.builtin = t
	builtinSimple[name] = t
	return t
}

func intRange(t *simpleType, lo, hi string) {
	if lo != "" {
		d, _ := parseDecimal(lo)
		t.facets.minIncl = &bound{value{prim: pDecimal, dec: d}, lo}
	}
	if hi != "" {
		d, _ := parseDecimal(hi)
		t.facets.maxIncl = &bound{value{prim: pDecimal, dec: d}, hi}
	}
}

var anySimpleType *simpleType

func init() {
	anySimpleType = newBuiltin("anySimpleType", nil, pAnySimple, wsPreserve, nil)
	str := newBuiltin("string", anySimpleType, pString, wsPreserve, nil)
	for name, p := range map[string]primitive{
		"boolean": pBoolean, "decimal": pDecimal, "float": pFloat, "double": pDouble, "duration": pDuration,
		"dateTime": pDateTime, "time": pTime, "date": pDate, "gYearMonth": pGYearMonth, "gYear": pGYear,
		"gMonthDay": pGMonthDay, "gDay": pGDay, "gMonth": pGMonth, "hexBinary": pHexBinary,
		"base64Binary": pBase64Binary, "anyURI": pAnyURI, "QName": pQName, "NOTATION": pNOTATION,
	} {
		newBuiltin(name, anySimpleType, p, wsCollapse, nil)
	}
	norm := newBuiltin("normalizedString", str, pString, wsReplace, nil)
	token := newBuiltin("token", norm, pString, wsCollapse, nil)
	newBuiltin("language", token, pString, wsCollapse, isLanguage)
	nmtoken := newBuiltin("NMTOKEN", token, pString, wsCollapse, isNMTOKEN)
	name := newBuiltin("Name", token, pString, wsCollapse, isName)
	ncname := newBuiltin("NCName", name, pString, wsCollapse, isNCName)
	id := newBuiltin("ID", ncname, pString, wsCollapse, nil)
	id.idKind = idID
	idref := newBuiltin("IDREF", ncname, pString, wsCollapse, nil)
	idref.idKind = idIDREF
	entity := newBuiltin("ENTITY", ncname, pString, wsCollapse, func(string) bool {
		return false // no unparsed entities can be declared
	})
	newBuiltinList("NMTOKENS", nmtoken)
	idrefs := newBuiltinList("IDREFS", idref)
	idrefs.idKind = idIDREFS
	newBuiltinList("ENTITIES", entity)

	dec := builtinSimple["decimal"]
	integer := newBuiltin("integer", dec, pDecimal, wsCollapse, isIntegerLexical)
	integer.facets.fractionDigits = 0
	npi := newBuiltin("nonPositiveInteger", integer, pDecimal, wsCollapse, nil)
	intRange(npi, "", "0")
	ni := newBuiltin("negativeInteger", npi, pDecimal, wsCollapse, nil)
	intRange(ni, "", "-1")
	long := newBuiltin("long", integer, pDecimal, wsCollapse, nil)
	intRange(long, "-9223372036854775808", "9223372036854775807")
	intT := newBuiltin("int", long, pDecimal, wsCollapse, nil)
	intRange(intT, "-2147483648", "2147483647")
	short := newBuiltin("short", intT, pDecimal, wsCollapse, nil)
	intRange(short, "-32768", "32767")
	b := newBuiltin("byte", short, pDecimal, wsCollapse, nil)
	intRange(b, "-128", "127")
	nni := newBuiltin("nonNegativeInteger", integer, pDecimal, wsCollapse, nil)
	intRange(nni, "0", "")
	ul := newBuiltin("unsignedLong", nni, pDecimal, wsCollapse, nil)
	intRange(ul, "0", "18446744073709551615")
	ui := newBuiltin("unsignedInt", ul, pDecimal, wsCollapse, nil)
	intRange(ui, "0", "4294967295")
	us := newBuiltin("unsignedShort", ui, pDecimal, wsCollapse, nil)
	intRange(us, "0", "65535")
	ub := newBuiltin("unsignedByte", us, pDecimal, wsCollapse, nil)
	intRange(ub, "0", "255")
	pi := newBuiltin("positiveInteger", nni, pDecimal, wsCollapse, nil)
	intRange(pi, "1", "")
}

// parseNonNegative parses the value of a length or digits facet.
func parseNonNegative(s string) (int, bool) {
	s = collapse(s)
	if !isIntegerLexical(s) || strings.HasPrefix(s, "-") && strings.Trim(s[1:], "0") != "" {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimPrefix(s, "+"))
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}
