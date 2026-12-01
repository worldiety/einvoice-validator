package xsd

import "strings"

// isAnyURI checks the lexical space of xs:anyURI (XML Schema 1.0 Part 2
// 3.2.17): after the escaping of XLink 1.0 section 5.4, the string must be
// a URI reference of RFC 2396 as amended by RFC 2732. The characters XLink
// escapes (non-ASCII, controls, space, <, >, ", {, }, |, \, ^ and `) are
// therefore accepted wherever RFC 2396 accepts an escaped octet.
func isAnyURI(s string) bool {
	if i := strings.IndexByte(s, '#'); i >= 0 {
		if !uriAll(s[i+1:], isUric) {
			return false
		}
		s = s[:i]
	}
	if s == "" {
		return true
	}
	if i := strings.IndexAny(s, ":/?"); i > 0 && s[i] == ':' && isScheme(s[:i]) {
		rest := s[i+1:]
		if strings.HasPrefix(rest, "/") {
			return uriHierPart(rest)
		}
		// opaque_part = uric_no_slash *uric
		return rest != "" && uriAll(rest, isUric)
	}
	// relativeURI = ( net_path | abs_path | rel_path ) [ "?" query ]
	path, query, hasQuery := strings.Cut(s, "?")
	if hasQuery && !uriAll(query, isUric) {
		return false
	}
	switch {
	case strings.HasPrefix(path, "//"):
		return uriNetPath(path)
	case strings.HasPrefix(path, "/"):
		return uriAll(path, isPathChar)
	}
	// rel_path = rel_segment [ abs_path ]
	seg, abs, _ := strings.Cut(path, "/")
	return seg != "" && uriAll(seg, isRelSegmentChar) && uriAll(abs, isPathChar)
}

func uriHierPart(s string) bool {
	path, query, hasQuery := strings.Cut(s, "?")
	if hasQuery && !uriAll(query, isUric) {
		return false
	}
	if strings.HasPrefix(path, "//") {
		return uriNetPath(path)
	}
	return uriAll(path, isPathChar)
}

// uriNetPath checks "//" authority [ abs_path ].
func uriNetPath(s string) bool {
	s = s[2:]
	auth, path := s, ""
	if i := strings.IndexByte(s, '/'); i >= 0 {
		auth, path = s[:i], s[i:]
	}
	return uriAuthority(auth) && uriAll(path, isPathChar)
}

// uriAuthority checks server | reg_name. Without brackets, every valid
// server is also a valid reg_name, so only IPv6 references need the server
// production.
func uriAuthority(a string) bool {
	if !strings.Contains(a, "[") {
		return uriAll(a, isRegNameChar)
	}
	// [ userinfo "@" ] "[" IPv6address "]" [ ":" port ]
	if i := strings.LastIndexByte(a, '@'); i >= 0 {
		if !uriAll(a[:i], isUserinfoChar) {
			return false
		}
		a = a[i+1:]
	}
	if !strings.HasPrefix(a, "[") {
		return false
	}
	end := strings.IndexByte(a, ']')
	if end < 0 || !isIPv6(a[1:end]) {
		return false
	}
	rest := a[end+1:]
	if rest == "" {
		return true
	}
	if rest[0] != ':' {
		return false
	}
	for i := 1; i < len(rest); i++ {
		if !isDigit(rest[i]) {
			return false
		}
	}
	return true
}

func isIPv6(s string) bool {
	groups := func(part string) (int, bool) {
		if part == "" {
			return 0, true
		}
		fields := strings.Split(part, ":")
		n := 0
		for i, f := range fields {
			if i == len(fields)-1 && strings.Contains(f, ".") {
				if !isIPv4(f) {
					return 0, false
				}
				n += 2
				continue
			}
			if len(f) < 1 || len(f) > 4 {
				return 0, false
			}
			for j := 0; j < len(f); j++ {
				if !isHex(f[j]) {
					return 0, false
				}
			}
			n++
		}
		return n, true
	}
	head, tail, compressed := strings.Cut(s, "::")
	if compressed {
		if strings.Contains(tail, "::") || strings.Contains(head, ".") {
			return false
		}
		h, ok1 := groups(head)
		t, ok2 := groups(tail)
		return ok1 && ok2 && h+t <= 7
	}
	n, ok := groups(s)
	return ok && n == 8
}

func isIPv4(s string) bool {
	parts := strings.Split(s, ".")
	if len(parts) != 4 {
		return false
	}
	for _, p := range parts {
		if len(p) < 1 || len(p) > 3 {
			return false
		}
		for i := 0; i < len(p); i++ {
			if !isDigit(p[i]) {
				return false
			}
		}
	}
	return true
}

func isScheme(s string) bool {
	if s == "" || !isAlpha(s[0]) {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !isAlpha(c) && !isDigit(c) && c != '+' && c != '-' && c != '.' {
			return false
		}
	}
	return true
}

func isAlpha(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }
func isHex(c byte) bool   { return isDigit(c) || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') }

// uriAll checks that s consists of escaped octets and characters accepted
// by ok.
func uriAll(s string, ok func(byte) bool) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '%':
			if i+2 >= len(s) || !isHex(s[i+1]) || !isHex(s[i+2]) {
				return false
			}
			i += 2
		case xlinkEscaped(c):
		case !ok(c):
			return false
		}
	}
	return true
}

// xlinkEscaped reports whether XLink 5.4 escapes the byte (non-ASCII bytes
// of UTF-8 sequences included).
func xlinkEscaped(c byte) bool {
	return c < 0x20 || c >= 0x7F || strings.IndexByte(" <>\"{}|\\^`", c) >= 0
}

func isUnreserved(c byte) bool {
	return isAlpha(c) || isDigit(c) || strings.IndexByte("-_.!~*'()", c) >= 0
}

// isUric: reserved | unreserved (RFC 2732 adds [ and ] to reserved).
func isUric(c byte) bool {
	return isUnreserved(c) || strings.IndexByte(";/?:@&=+$,[]", c) >= 0
}

// isPathChar: pchar, ";" (params) and "/" (segments).
func isPathChar(c byte) bool {
	return isUnreserved(c) || strings.IndexByte(":@&=+$,;/", c) >= 0
}

func isRelSegmentChar(c byte) bool {
	return isUnreserved(c) || strings.IndexByte(";@&=+$,", c) >= 0
}

func isRegNameChar(c byte) bool {
	return isUnreserved(c) || strings.IndexByte("$,;:@&=+", c) >= 0
}

func isUserinfoChar(c byte) bool {
	return isUnreserved(c) || strings.IndexByte(";:&=+$,", c) >= 0
}
