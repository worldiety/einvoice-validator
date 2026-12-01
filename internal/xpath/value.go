package xpath

import (
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"

	"github.com/worldiety/einvoice-validator/internal/dom"
)

// An Item is a node (*dom.Node) or an atomic value (Atomic).
type Item any

// Sequence is an XPath sequence. Nested sequences do not exist.
type Sequence []Item

// XSNamespace is the namespace of XML Schema built-in types.
const XSNamespace = "http://www.w3.org/2001/XMLSchema"

// FnNamespace is the namespace of the XPath functions.
const FnNamespace = "http://www.w3.org/2005/xpath-functions"

// Type is an atomic type.
type Type int

const (
	TAnyAtomic Type = iota
	TUntypedAtomic
	TString
	TNormalizedString
	TToken
	TLanguage
	TNMTOKEN
	TName
	TNCName
	TID
	TIDREF
	TENTITY
	TBoolean
	TDecimal
	TInteger
	TNonPositiveInteger
	TNegativeInteger
	TLong
	TInt
	TShort
	TByte
	TNonNegativeInteger
	TUnsignedLong
	TUnsignedInt
	TUnsignedShort
	TUnsignedByte
	TPositiveInteger
	TDouble
	TFloat
	TDuration
	TYearMonthDuration
	TDayTimeDuration
	TDateTime
	TDate
	TTime
	TGYearMonth
	TGYear
	TGMonthDay
	TGDay
	TGMonth
	THexBinary
	TBase64Binary
	TAnyURI
	TQName
	TNOTATION
	typeCount
)

var typeInfo = [typeCount]struct {
	name   string
	parent Type
}{
	TAnyAtomic:          {"anyAtomicType", TAnyAtomic},
	TUntypedAtomic:      {"untypedAtomic", TAnyAtomic},
	TString:             {"string", TAnyAtomic},
	TNormalizedString:   {"normalizedString", TString},
	TToken:              {"token", TNormalizedString},
	TLanguage:           {"language", TToken},
	TNMTOKEN:            {"NMTOKEN", TToken},
	TName:               {"Name", TToken},
	TNCName:             {"NCName", TName},
	TID:                 {"ID", TNCName},
	TIDREF:              {"IDREF", TNCName},
	TENTITY:             {"ENTITY", TNCName},
	TBoolean:            {"boolean", TAnyAtomic},
	TDecimal:            {"decimal", TAnyAtomic},
	TInteger:            {"integer", TDecimal},
	TNonPositiveInteger: {"nonPositiveInteger", TInteger},
	TNegativeInteger:    {"negativeInteger", TNonPositiveInteger},
	TLong:               {"long", TInteger},
	TInt:                {"int", TLong},
	TShort:              {"short", TInt},
	TByte:               {"byte", TShort},
	TNonNegativeInteger: {"nonNegativeInteger", TInteger},
	TUnsignedLong:       {"unsignedLong", TNonNegativeInteger},
	TUnsignedInt:        {"unsignedInt", TUnsignedLong},
	TUnsignedShort:      {"unsignedShort", TUnsignedInt},
	TUnsignedByte:       {"unsignedByte", TUnsignedShort},
	TPositiveInteger:    {"positiveInteger", TNonNegativeInteger},
	TDouble:             {"double", TAnyAtomic},
	TFloat:              {"float", TAnyAtomic},
	TDuration:           {"duration", TAnyAtomic},
	TYearMonthDuration:  {"yearMonthDuration", TDuration},
	TDayTimeDuration:    {"dayTimeDuration", TDuration},
	TDateTime:           {"dateTime", TAnyAtomic},
	TDate:               {"date", TAnyAtomic},
	TTime:               {"time", TAnyAtomic},
	TGYearMonth:         {"gYearMonth", TAnyAtomic},
	TGYear:              {"gYear", TAnyAtomic},
	TGMonthDay:          {"gMonthDay", TAnyAtomic},
	TGDay:               {"gDay", TAnyAtomic},
	TGMonth:             {"gMonth", TAnyAtomic},
	THexBinary:          {"hexBinary", TAnyAtomic},
	TBase64Binary:       {"base64Binary", TAnyAtomic},
	TAnyURI:             {"anyURI", TAnyAtomic},
	TQName:              {"QName", TAnyAtomic},
	TNOTATION:           {"NOTATION", TAnyAtomic},
}

// Name returns the local name of the type in the XML Schema namespace.
func (t Type) Name() string { return typeInfo[t].name }

func (t Type) String() string { return "xs:" + typeInfo[t].name }

// DerivesFrom reports whether t is base or derived from it.
func (t Type) DerivesFrom(base Type) bool {
	for {
		if t == base {
			return true
		}
		if t == TAnyAtomic {
			return false
		}
		t = typeInfo[t].parent
	}
}

func (t Type) isInteger() bool { return t.DerivesFrom(TInteger) }
func (t Type) isNumeric() bool {
	return t == TDouble || t == TFloat || t.DerivesFrom(TDecimal)
}
func (t Type) isStringLike() bool {
	return t.DerivesFrom(TString) || t == TUntypedAtomic || t == TAnyURI
}

// primitive returns the primitive type of t (integers stay integers).
func (t Type) primitive() Type {
	switch {
	case t.DerivesFrom(TInteger):
		return TInteger
	case t.DerivesFrom(TString):
		return TString
	case t == TYearMonthDuration || t == TDayTimeDuration:
		return TDuration
	}
	return t
}

// TypeByName returns the built-in atomic type with the local name in the
// XML Schema namespace.
func TypeByName(local string) (Type, bool) {
	for t := range typeCount {
		if typeInfo[t].name == local {
			return t, true
		}
	}
	return 0, false
}

// Atomic is an atomic value.
type Atomic interface {
	// Type returns the type annotation.
	Type() Type
	// String returns the canonical lexical form, as cast to xs:string.
	String() string
}

// String is a value of xs:string, a type derived from it,
// xs:untypedAtomic or xs:anyURI.
type String struct {
	T Type
	S string
}

func (s String) Type() Type     { return s.T }
func (s String) String() string { return s.S }

// NewString returns an xs:string.
func NewString(s string) String { return String{TString, s} }

// Untyped returns an xs:untypedAtomic.
func Untyped(s string) String { return String{TUntypedAtomic, s} }

// Boolean is an xs:boolean.
type Boolean bool

func (Boolean) Type() Type { return TBoolean }
func (b Boolean) String() string {
	if b {
		return "true"
	}
	return "false"
}

// DecimalValue is an xs:decimal.
type DecimalValue struct{ D Decimal }

func (DecimalValue) Type() Type       { return TDecimal }
func (d DecimalValue) String() string { return d.D.String() }

// Integer is an xs:integer or a type derived from it.
type Integer struct {
	T Type
	V *big.Int
}

func (i Integer) Type() Type     { return i.T }
func (i Integer) String() string { return i.V.String() }

// NewInteger returns an xs:integer.
func NewInteger(v int64) Integer { return Integer{TInteger, big.NewInt(v)} }

// Double is an xs:double.
type Double float64

func (Double) Type() Type       { return TDouble }
func (d Double) String() string { return formatDouble(float64(d), 64) }

// Float is an xs:float.
type Float float32

func (Float) Type() Type       { return TFloat }
func (f Float) String() string { return formatDouble(float64(f), 32) }

// QName is an xs:QName.
type QName struct {
	NS, Prefix, Local string
}

func (QName) Type() Type { return TQName }
func (q QName) String() string {
	if q.Prefix != "" {
		return q.Prefix + ":" + q.Local
	}
	return q.Local
}

// Binary is an xs:hexBinary or xs:base64Binary.
type Binary struct {
	T Type
	B []byte
}

func (b Binary) Type() Type { return b.T }
func (b Binary) String() string {
	if b.T == THexBinary {
		return strings.ToUpper(fmt.Sprintf("%x", b.B))
	}
	return base64Encode(b.B)
}

// formatDouble formats like XPath 2.0 casts xs:double/xs:float to string.
func formatDouble(f float64, bits int) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "INF"
	case math.IsInf(f, -1):
		return "-INF"
	case f == 0:
		if math.Signbit(f) {
			return "-0"
		}
		return "0"
	}
	a := math.Abs(f)
	if a >= 1e-6 && a < 1e6 {
		d, _ := decimalFromFloat(f, bits)
		return d.String()
	}
	// scientific: mantissa with at least one fractional digit
	s := strconv.FormatFloat(f, 'E', -1, bits)
	mant, exp, _ := strings.Cut(s, "E")
	if !strings.Contains(mant, ".") {
		mant += ".0"
	}
	e, _ := strconv.Atoi(exp)
	return mant + "E" + strconv.Itoa(e)
}

// Error is a dynamic or static XPath error with its error code.
type Error struct {
	Code string
	Msg  string
}

func (e *Error) Error() string { return e.Code + ": " + e.Msg }

func errorf(code, format string, args ...any) *Error {
	return &Error{Code: code, Msg: fmt.Sprintf(format, args...)}
}

// ItemString returns the string value of an item.
func ItemString(it Item) string {
	switch v := it.(type) {
	case *dom.Node:
		return v.StringValue()
	case Atomic:
		return v.String()
	}
	return ""
}

// Atomize returns the typed value of an item: xs:untypedAtomic for
// element, attribute, text and document nodes, xs:string for comments and
// processing instructions (the data model without schema types).
func Atomize(it Item) Atomic {
	switch v := it.(type) {
	case *dom.Node:
		switch v.Kind() {
		case dom.CommentNode, dom.ProcessingInstructionNode, dom.NamespaceNode:
			return NewString(v.StringValue())
		}
		return Untyped(v.StringValue())
	case Atomic:
		return v
	}
	return nil
}

// AtomizeSeq atomizes every item of a sequence.
func AtomizeSeq(s Sequence) []Atomic {
	res := make([]Atomic, len(s))
	for i, it := range s {
		res[i] = Atomize(it)
	}
	return res
}

// EBV computes the effective boolean value of a sequence.
func EBV(s Sequence) (bool, error) {
	if len(s) == 0 {
		return false, nil
	}
	if _, ok := s[0].(*dom.Node); ok {
		return true, nil
	}
	if len(s) > 1 {
		return false, errorf("FORG0006", "effective boolean value of a sequence of %d atomic values", len(s))
	}
	switch v := s[0].(type) {
	case Boolean:
		return bool(v), nil
	case String:
		if v.T.isStringLike() {
			return v.S != "", nil
		}
	case DecimalValue:
		return v.D.Sign() != 0, nil
	case Integer:
		return v.V.Sign() != 0, nil
	case Double:
		return v != 0 && !math.IsNaN(float64(v)), nil
	case Float:
		return v != 0 && !math.IsNaN(float64(v)), nil
	}
	return false, errorf("FORG0006", "effective boolean value of %s", s[0].(Atomic).Type())
}

func single(it Item) Sequence { return Sequence{it} }

var (
	trueSeq  = Sequence{Boolean(true)}
	falseSeq = Sequence{Boolean(false)}
)

func boolSeq(b bool) Sequence {
	if b {
		return trueSeq
	}
	return falseSeq
}
