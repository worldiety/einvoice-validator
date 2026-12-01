package xpath

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

type tokKind int

const (
	tEOF  tokKind = iota
	tName         // QName, NCName or wildcard name test (*, p:*, *:l)
	tString
	tInteger
	tDecimal
	tDouble
	tSym // punctuation and symbolic operators
)

type token struct {
	kind tokKind
	val  string
	pos  int
}

func isNameStart(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || (r >= 0xC0 && r <= 0x2FF && r != 0xD7 && r != 0xF7) || (r >= 0x370 && r <= 0x1FFF && r != 0x37E)
}

func isNameChar(r rune) bool {
	return isNameStart(r) || r == '-' || r == '.' || unicode.IsDigit(r) || r == 0xB7 || (r >= 0x300 && r <= 0x36F) || r == 0x203F || r == 0x2040 || unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Mc, r)
}

type lexer struct {
	src  string
	pos  int
	toks []token
}

func lex(src string) ([]token, error) {
	l := &lexer{src: src}
	for {
		t, err := l.next()
		if err != nil {
			return nil, err
		}
		l.toks = append(l.toks, t)
		if t.kind == tEOF {
			return l.toks, nil
		}
	}
}

func (l *lexer) peekRune(off int) rune {
	if l.pos+off >= len(l.src) {
		return 0
	}
	r, _ := utf8.DecodeRuneInString(l.src[l.pos+off:])
	return r
}

func (l *lexer) skipSpace() error {
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			l.pos++
		case c == '(' && l.pos+1 < len(l.src) && l.src[l.pos+1] == ':':
			depth := 0
			for l.pos < len(l.src) {
				if strings.HasPrefix(l.src[l.pos:], "(:") {
					depth++
					l.pos += 2
				} else if strings.HasPrefix(l.src[l.pos:], ":)") {
					depth--
					l.pos += 2
					if depth == 0 {
						break
					}
				} else {
					l.pos++
				}
			}
			if depth != 0 {
				return errorf("XPST0003", "unterminated comment in %q", l.src)
			}
		default:
			return nil
		}
	}
	return nil
}

func (l *lexer) ncname() string {
	start := l.pos
	r, size := utf8.DecodeRuneInString(l.src[l.pos:])
	if !isNameStart(r) {
		return ""
	}
	l.pos += size
	for l.pos < len(l.src) {
		r, size = utf8.DecodeRuneInString(l.src[l.pos:])
		if !isNameChar(r) {
			break
		}
		l.pos += size
	}
	return l.src[start:l.pos]
}

func (l *lexer) next() (token, error) {
	if err := l.skipSpace(); err != nil {
		return token{}, err
	}
	start := l.pos
	if l.pos >= len(l.src) {
		return token{kind: tEOF, pos: start}, nil
	}
	c := l.src[l.pos]
	switch {
	case c == '"' || c == '\'':
		var sb strings.Builder
		l.pos++
		for {
			if l.pos >= len(l.src) {
				return token{}, errorf("XPST0003", "unterminated string literal in %q", l.src)
			}
			if l.src[l.pos] == c {
				if l.pos+1 < len(l.src) && l.src[l.pos+1] == c {
					sb.WriteByte(c)
					l.pos += 2
					continue
				}
				l.pos++
				break
			}
			sb.WriteByte(l.src[l.pos])
			l.pos++
		}
		return token{kind: tString, val: sb.String(), pos: start}, nil
	case c >= '0' && c <= '9' || (c == '.' && l.pos+1 < len(l.src) && l.src[l.pos+1] >= '0' && l.src[l.pos+1] <= '9'):
		kind := tInteger
		for l.pos < len(l.src) && l.src[l.pos] >= '0' && l.src[l.pos] <= '9' {
			l.pos++
		}
		if l.pos < len(l.src) && l.src[l.pos] == '.' {
			kind = tDecimal
			l.pos++
			for l.pos < len(l.src) && l.src[l.pos] >= '0' && l.src[l.pos] <= '9' {
				l.pos++
			}
		}
		if l.pos < len(l.src) && (l.src[l.pos] == 'e' || l.src[l.pos] == 'E') {
			save := l.pos
			l.pos++
			if l.pos < len(l.src) && (l.src[l.pos] == '+' || l.src[l.pos] == '-') {
				l.pos++
			}
			if l.pos < len(l.src) && l.src[l.pos] >= '0' && l.src[l.pos] <= '9' {
				for l.pos < len(l.src) && l.src[l.pos] >= '0' && l.src[l.pos] <= '9' {
					l.pos++
				}
				kind = tDouble
			} else {
				l.pos = save
			}
		}
		if r := l.peekRune(0); isNameStart(r) {
			return token{}, errorf("XPST0003", "invalid number at %d in %q", start, l.src)
		}
		return token{kind: kind, val: l.src[start:l.pos], pos: start}, nil
	case c == '*':
		l.pos++
		if l.pos+1 < len(l.src) && l.src[l.pos] == ':' && isNameStart(l.peekRune(1)) {
			l.pos++
			local := l.ncname()
			return token{kind: tName, val: "*:" + local, pos: start}, nil
		}
		return token{kind: tSym, val: "*", pos: start}, nil
	}
	if r := l.peekRune(0); isNameStart(r) {
		name := l.ncname()
		if l.pos+1 < len(l.src) && l.src[l.pos] == ':' {
			if l.src[l.pos+1] == '*' {
				l.pos += 2
				return token{kind: tName, val: name + ":*", pos: start}, nil
			}
			if isNameStart(l.peekRune(1)) {
				l.pos++
				local := l.ncname()
				return token{kind: tName, val: name + ":" + local, pos: start}, nil
			}
		}
		return token{kind: tName, val: name, pos: start}, nil
	}
	for _, sym := range []string{"::", "..", "//", "!=", "<=", ">=", "<<", ">>", ":="} {
		if strings.HasPrefix(l.src[l.pos:], sym) {
			l.pos += len(sym)
			return token{kind: tSym, val: sym, pos: start}, nil
		}
	}
	if strings.ContainsRune("()[]{},/@.$|+-=<>?:", rune(c)) {
		l.pos++
		return token{kind: tSym, val: string(c), pos: start}, nil
	}
	return token{}, errorf("XPST0003", "unexpected character %q at %d in %q", c, start, l.src)
}
