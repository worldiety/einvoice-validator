package pdf

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Object is a PDF object. Its dynamic type is one of [Null], [Bool],
// [Integer], [Real], [String], [Name], [Array], [Dict], *[Stream] or [Ref].
// A nil Object is treated like [Null].
type Object any

// Null is the PDF null object.
type Null struct{}

// Bool is a PDF boolean.
type Bool bool

// Integer is a PDF integer. Literals that do not fit into 64 bits are
// clamped to the int64 range.
type Integer int64

// Real is a PDF real number.
type Real float64

// Name is a PDF name, without the leading slash and with #xx escapes
// expanded.
type Name string

// String is a PDF string object together with the syntax facts PDF/A
// needs.
type String struct {
	// Value holds the bytes of the string after escape processing.
	Value []byte
	// Hex reports a string written as <hexadecimal> string.
	Hex bool
	// HexDigits is the number of non-white-space characters between the
	// angle brackets of a hexadecimal string.
	HexDigits int
	// HexInvalid reports a hexadecimal string containing characters other
	// than hexadecimal digits and white space.
	HexInvalid bool
}

// Text decodes a PDF text string (UTF-16BE with byte order mark, UTF-8 with
// byte order mark or PDFDocEncoding) into a Go string.
func (s String) Text() string { return DecodeText(s.Value) }

// Array is a PDF array.
type Array []Object

// Dict is a PDF dictionary.
type Dict map[Name]Object

// Ref is an indirect reference.
type Ref struct {
	Num, Gen int
}

func (r Ref) String() string { return fmt.Sprintf("%d %d R", r.Num, r.Gen) }

// IsZero reports the zero reference, which never denotes an object.
func (r Ref) IsZero() bool { return r.Num == 0 && r.Gen == 0 }

// Stream is a PDF stream: a dictionary followed by encoded data. Streams
// are always indirect objects.
type Stream struct {
	Dict Dict
	// Ref is the indirect object that holds the stream.
	Ref Ref
	// Raw holds the encoded stream data as stored in the file.
	Raw []byte

	// Offset is the file offset of the first data byte.
	Offset int64
	// Length is the value of the Length entry, or -1 if it is missing or
	// not an integer.
	Length int64
	// RealLength is the number of bytes between the end-of-line marker
	// after the stream keyword and the end-of-line marker before the
	// endstream keyword.
	RealLength int64
	// KeywordEOL reports that the stream keyword is followed by CR LF or a
	// single LF.
	KeywordEOL bool
	// EndKeywordEOL reports that the endstream keyword is preceded by an
	// end-of-line marker.
	EndKeywordEOL bool
}

// Get returns the value of key in d, or nil.
func (d Dict) Get(key Name) Object {
	if d == nil {
		return nil
	}
	return d[key]
}

// Has reports whether key is present in d with a value other than null.
func (d Dict) Has(key Name) bool {
	v, ok := d[key]
	if !ok {
		return false
	}
	_, isNull := v.(Null)
	return !isNull && v != nil
}

// Keys returns the keys of d in sorted order.
func (d Dict) Keys() []Name {
	keys := make([]Name, 0, len(d))
	for k := range d {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// AsName returns o as a name.
func AsName(o Object) (Name, bool) {
	n, ok := o.(Name)
	return n, ok
}

// AsInt returns o as an integer. Reals with an integral value are accepted.
func AsInt(o Object) (int64, bool) {
	switch v := o.(type) {
	case Integer:
		return int64(v), true
	case Real:
		if float64(v) == math.Trunc(float64(v)) && math.Abs(float64(v)) < 1<<53 {
			return int64(v), true
		}
	}
	return 0, false
}

// AsNumber returns o as a float64 if it is an integer or a real.
func AsNumber(o Object) (float64, bool) {
	switch v := o.(type) {
	case Integer:
		return float64(v), true
	case Real:
		return float64(v), true
	}
	return 0, false
}

// AsString returns o as a string object.
func AsString(o Object) (String, bool) {
	s, ok := o.(String)
	return s, ok
}

// AsBool returns o as a boolean.
func AsBool(o Object) (bool, bool) {
	b, ok := o.(Bool)
	return bool(b), ok
}

// IsNull reports whether o is nil or the null object.
func IsNull(o Object) bool {
	if o == nil {
		return true
	}
	_, ok := o.(Null)
	return ok
}

// TypeName returns a short name of the type of o for messages.
func TypeName(o Object) string {
	switch o.(type) {
	case nil, Null:
		return "null"
	case Bool:
		return "boolean"
	case Integer:
		return "integer"
	case Real:
		return "real"
	case String:
		return "string"
	case Name:
		return "name"
	case Array:
		return "array"
	case Dict:
		return "dictionary"
	case *Stream:
		return "stream"
	case Ref:
		return "reference"
	}
	return fmt.Sprintf("%T", o)
}

// Format renders an object in PDF syntax for messages. Long values are
// shortened.
func Format(o Object) string {
	var sb strings.Builder
	format(&sb, o, 0)
	s := sb.String()
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}

func format(sb *strings.Builder, o Object, depth int) {
	if depth > 8 || sb.Len() > 256 {
		sb.WriteString("…")
		return
	}
	switch v := o.(type) {
	case nil, Null:
		sb.WriteString("null")
	case Bool:
		sb.WriteString(strconv.FormatBool(bool(v)))
	case Integer:
		sb.WriteString(strconv.FormatInt(int64(v), 10))
	case Real:
		sb.WriteString(strconv.FormatFloat(float64(v), 'f', -1, 64))
	case String:
		if v.Hex {
			fmt.Fprintf(sb, "<%x>", v.Value)
		} else {
			sb.WriteString(strconv.Quote(v.Text()))
		}
	case Name:
		sb.WriteString("/" + string(v))
	case Array:
		sb.WriteString("[")
		for i, e := range v {
			if i > 0 {
				sb.WriteString(" ")
			}
			format(sb, e, depth+1)
		}
		sb.WriteString("]")
	case Dict:
		sb.WriteString("<<")
		for _, k := range v.Keys() {
			sb.WriteString("/" + string(k) + " ")
			format(sb, v[k], depth+1)
			sb.WriteString(" ")
		}
		sb.WriteString(">>")
	case *Stream:
		format(sb, v.Dict, depth)
		sb.WriteString(" stream")
	case Ref:
		sb.WriteString(v.String())
	default:
		fmt.Fprintf(sb, "%v", v)
	}
}

// pdfDocEncoding maps the bytes 0x18..0x1F and 0x80..0xAD of
// PDFDocEncoding to Unicode; all other bytes map to themselves (Latin-1).
var pdfDocEncoding = map[byte]rune{
	0x18: '˘', 0x19: 'ˇ', 0x1A: 'ˆ', 0x1B: '˙', 0x1C: '˝', 0x1D: '˛', 0x1E: '˚', 0x1F: '˜',
	0x80: '•', 0x81: '†', 0x82: '‡', 0x83: '…', 0x84: '—', 0x85: '–', 0x86: 'ƒ', 0x87: '⁄',
	0x88: '‹', 0x89: '›', 0x8A: '−', 0x8B: '‰', 0x8C: '„', 0x8D: '“', 0x8E: '”', 0x8F: '‘',
	0x90: '’', 0x91: '‚', 0x92: '™', 0x93: 'ﬁ', 0x94: 'ﬂ', 0x95: 'Ł', 0x96: 'Œ', 0x97: 'Š',
	0x98: 'Ÿ', 0x99: 'Ž', 0x9A: 'ı', 0x9B: 'ł', 0x9C: 'œ', 0x9D: 'š', 0x9E: 'ž', 0xA0: '€',
}

// DecodeText decodes a PDF text string: UTF-16BE if it starts with the
// byte order mark FE FF, UTF-8 if it starts with EF BB BF, PDFDocEncoding
// otherwise.
func DecodeText(b []byte) string {
	switch {
	case len(b) >= 2 && b[0] == 0xFE && b[1] == 0xFF:
		b = b[2:]
		u := make([]uint16, 0, len(b)/2)
		for i := 0; i+1 < len(b); i += 2 {
			u = append(u, uint16(b[i])<<8|uint16(b[i+1]))
		}
		return string(utf16.Decode(u))
	case len(b) >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF:
		return strings.ToValidUTF8(string(b[3:]), "�")
	}
	var sb strings.Builder
	for _, c := range b {
		if r, ok := pdfDocEncoding[c]; ok {
			sb.WriteRune(r)
		} else {
			sb.WriteRune(rune(c))
		}
	}
	return sb.String()
}

// ValidUTF8 reports whether a name is a valid UTF-8 sequence.
func (n Name) ValidUTF8() bool { return utf8.ValidString(string(n)) }
