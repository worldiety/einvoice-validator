package xsd

import (
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// whiteSpace modes of the whiteSpace facet.
type wsMode uint8

const (
	wsPreserve wsMode = iota
	wsReplace
	wsCollapse
)

func (w wsMode) String() string {
	switch w {
	case wsReplace:
		return "replace"
	case wsCollapse:
		return "collapse"
	}
	return "preserve"
}

func isXMLSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

// normalizeSpace applies a whiteSpace facet value.
func normalizeSpace(s string, w wsMode) string {
	switch w {
	case wsReplace:
		if strings.ContainsAny(s, "\t\n\r") {
			return strings.Map(func(r rune) rune {
				if r == '\t' || r == '\n' || r == '\r' {
					return ' '
				}
				return r
			}, s)
		}
		return s
	case wsCollapse:
		return collapse(s)
	}
	return s
}

// collapse replaces runs of whitespace by single spaces and trims.
func collapse(s string) string {
	clean := true
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\t' || c == '\n' || c == '\r' || (c == ' ' && (i == 0 || i == len(s)-1 || s[i+1] == ' ')) {
			clean = false
			break
		}
	}
	if clean {
		return s
	}
	var sb strings.Builder
	sb.Grow(len(s))
	space := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if isXMLSpace(c) {
			space = sb.Len() > 0
			continue
		}
		if space {
			sb.WriteByte(' ')
			space = false
		}
		sb.WriteByte(c)
	}
	return sb.String()
}

func isAllSpace(s string) bool {
	for i := 0; i < len(s); i++ {
		if !isXMLSpace(s[i]) {
			return false
		}
	}
	return true
}

// parseBoolean parses true, false, 1 or 0.
func parseBoolean(s string) (bool, bool) {
	switch s {
	case "true", "1":
		return true, true
	case "false", "0":
		return false, true
	}
	return false, false
}

// floatValue is an xs:float or xs:double value.
type floatValue struct {
	f   float64
	nan bool
}

// parseFloat parses the XML Schema 1.0 lexical form of float and double:
// a decimal mantissa with an optional exponent, INF, -INF or NaN.
func parseFloat(s string, bits int) (floatValue, bool) {
	switch s {
	case "INF":
		return floatValue{f: math.Inf(1)}, true
	case "-INF":
		return floatValue{f: math.Inf(-1)}, true
	case "NaN":
		return floatValue{nan: true}, true
	}
	mant, exp, hasExp := s, "", false
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		mant, exp, hasExp = s[:i], s[i+1:], true
	}
	if _, ok := parseDecimal(mant); !ok {
		return floatValue{}, false
	}
	if hasExp && !isIntegerLexical(exp) {
		return floatValue{}, false
	}
	f, err := strconv.ParseFloat(s, bits)
	if err != nil {
		// out of range values round to infinity or zero
		if ne, ok := err.(*strconv.NumError); !ok || ne.Err != strconv.ErrRange {
			return floatValue{}, false
		}
	}
	return floatValue{f: f}, true
}

// decodeBase64 checks the lexical form of xs:base64Binary (whitespace
// already collapsed) and returns the number of octets.
func decodeBase64(s string) (int, bool) {
	// After collapsing, the grammar allows single spaces between the
	// characters, so they can simply be removed.
	var quad [4]byte
	q := 0
	length := 0
	pad := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == ' ' {
			continue
		}
		if pad > 0 && c != '=' {
			return 0, false
		}
		switch {
		case c == '=':
			pad++
			if q < 2 {
				return 0, false
			}
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '+', c == '/':
		default:
			return 0, false
		}
		quad[q] = c
		q++
		if q == 4 {
			switch pad {
			case 0:
				length += 3
			case 1:
				// the third character must have its two low bits zero
				if !strings.ContainsRune("AEIMQUYcgkosw048", rune(quad[2])) {
					return 0, false
				}
				length += 2
			case 2:
				if !strings.ContainsRune("AQgw", rune(quad[1])) {
					return 0, false
				}
				length++
			default:
				return 0, false
			}
			q = 0
			if pad > 0 {
				// padding ends the value
				for j := i + 1; j < len(s); j++ {
					if s[j] != ' ' {
						return 0, false
					}
				}
				return length, true
			}
		}
	}
	if q != 0 {
		return 0, false
	}
	return length, true
}

// decodeHex checks the lexical form of xs:hexBinary and returns the number
// of octets.
func decodeHex(s string) (int, bool) {
	if len(s)%2 != 0 {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(isDigit(c) || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return 0, false
		}
	}
	return len(s) / 2, true
}

// Name productions of XML 1.0 fifth edition.

func isNameStartChar(r rune) bool {
	switch {
	case r == ':' || r == '_' || (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z'):
		return true
	case r < 0xC0:
		return false
	case r <= 0xD6, r >= 0xD8 && r <= 0xF6, r >= 0xF8 && r <= 0x2FF, r >= 0x370 && r <= 0x37D,
		r >= 0x37F && r <= 0x1FFF, r >= 0x200C && r <= 0x200D, r >= 0x2070 && r <= 0x218F,
		r >= 0x2C00 && r <= 0x2FEF, r >= 0x3001 && r <= 0xD7FF, r >= 0xF900 && r <= 0xFDCF,
		r >= 0xFDF0 && r <= 0xFFFD, r >= 0x10000 && r <= 0xEFFFF:
		return true
	}
	return false
}

func isNameChar(r rune) bool {
	return isNameStartChar(r) || r == '-' || r == '.' || (r >= '0' && r <= '9') || r == 0xB7 ||
		(r >= 0x300 && r <= 0x36F) || (r >= 0x203F && r <= 0x2040)
}

func isName(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if r == utf8.RuneError {
			return false
		}
		if i == 0 {
			if !isNameStartChar(r) {
				return false
			}
		} else if !isNameChar(r) {
			return false
		}
	}
	return true
}

func isNCName(s string) bool { return isName(s) && !strings.Contains(s, ":") }

func isNMTOKEN(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !isNameChar(r) {
			return false
		}
	}
	return true
}

// isLanguage checks [a-zA-Z]{1,8}(-[a-zA-Z0-9]{1,8})*.
func isLanguage(s string) bool {
	for i, part := range strings.Split(s, "-") {
		if len(part) < 1 || len(part) > 8 {
			return false
		}
		for j := 0; j < len(part); j++ {
			c := part[j]
			alpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
			if !alpha && (i == 0 || !isDigit(c)) {
				return false
			}
		}
	}
	return true
}

// splitQName splits a lexical QName into prefix and local part.
func splitQName(s string) (prefix, local string, ok bool) {
	prefix, local, found := strings.Cut(s, ":")
	if !found {
		return "", s, isNCName(s)
	}
	return prefix, local, isNCName(prefix) && isNCName(local)
}
