package pdf

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"strconv"
)

// SyntaxError reports malformed PDF syntax.
type SyntaxError struct {
	Offset int64
	Msg    string
}

func (e *SyntaxError) Error() string {
	if e.Offset >= 0 {
		return fmt.Sprintf("offset %d: %s", e.Offset, e.Msg)
	}
	return e.Msg
}

// LimitError reports input exceeding a configured limit.
type LimitError struct {
	Msg string
}

func (e *LimitError) Error() string { return "limit exceeded: " + e.Msg }

// errKeyword is returned by parseObject for a keyword that is not a value;
// the keyword itself is available in parser.keyword.
var errKeyword = errors.New("keyword")

func isWhite(c byte) bool {
	return c == 0 || c == '\t' || c == '\n' || c == '\f' || c == '\r' || c == ' '
}

func isDelim(c byte) bool {
	switch c {
	case '(', ')', '<', '>', '[', ']', '{', '}', '/', '%':
		return true
	}
	return false
}

func isRegular(c byte) bool { return !isWhite(c) && !isDelim(c) }

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func hexVal(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}

// parser reads PDF objects from a byte slice.
type parser struct {
	data     []byte
	pos      int
	depth    int
	maxDepth int
	// refs enables the recognition of "n g R" references; it is off for
	// content streams.
	refs bool
	// keyword holds the last keyword that stopped parseObject with
	// errKeyword.
	keyword []byte
	// maxStringLen bounds a single string or name; 0 means unbounded.
	maxStringLen int
}

func newParser(data []byte, pos int, maxDepth int) *parser {
	if maxDepth <= 0 {
		maxDepth = DefaultLimits.MaxDepth
	}
	return &parser{data: data, pos: pos, maxDepth: maxDepth, refs: true}
}

func (p *parser) errorf(format string, args ...any) error {
	return &SyntaxError{Offset: int64(p.pos), Msg: fmt.Sprintf(format, args...)}
}

// skipWS skips white space and comments.
func (p *parser) skipWS() {
	for p.pos < len(p.data) {
		c := p.data[p.pos]
		switch {
		case isWhite(c):
			p.pos++
		case c == '%':
			for p.pos < len(p.data) && p.data[p.pos] != '\r' && p.data[p.pos] != '\n' {
				p.pos++
			}
		default:
			return
		}
	}
}

// regular returns the run of regular characters at the current position.
func (p *parser) regular() []byte {
	start := p.pos
	for p.pos < len(p.data) && isRegular(p.data[p.pos]) {
		p.pos++
	}
	return p.data[start:p.pos]
}

// peekKeyword reports whether the keyword kw follows (after white space)
// and is delimited; the position is not changed.
func (p *parser) peekKeyword(kw string) bool {
	save := p.pos
	p.skipWS()
	tok := p.regular()
	p.pos = save
	return string(tok) == kw
}

// parseObject parses one direct object. A keyword other than true, false
// and null stops parsing with errKeyword.
func (p *parser) parseObject() (Object, error) {
	p.skipWS()
	if p.pos >= len(p.data) {
		return nil, p.errorf("unexpected end of data")
	}
	c := p.data[p.pos]
	switch c {
	case '/':
		p.pos++
		return p.parseName()
	case '(':
		p.pos++
		return p.parseLiteralString()
	case '<':
		if p.pos+1 < len(p.data) && p.data[p.pos+1] == '<' {
			p.pos += 2
			return p.parseDict()
		}
		p.pos++
		return p.parseHexString()
	case '[':
		p.pos++
		return p.parseArray()
	case ']', '>', ')', '{', '}':
		p.keyword = p.data[p.pos : p.pos+1]
		p.pos++
		return nil, errKeyword
	}
	start := p.pos
	tok := p.regular()
	if len(tok) == 0 {
		// lone delimiter we do not handle; skip it
		p.pos++
		return nil, &SyntaxError{Offset: int64(start), Msg: fmt.Sprintf("unexpected character %q", c)}
	}
	if c >= '0' && c <= '9' || c == '+' || c == '-' || c == '.' {
		num, ok := parseNumber(tok)
		if !ok {
			p.pos = start
			p.pos += len(tok)
			p.keyword = tok
			return nil, errKeyword
		}
		if i, isInt := num.(Integer); isInt && p.refs && i >= 0 && isAllDigits(tok) {
			if ref, ok := p.tryRef(int64(i)); ok {
				return ref, nil
			}
		}
		return num, nil
	}
	switch string(tok) {
	case "true":
		return Bool(true), nil
	case "false":
		return Bool(false), nil
	case "null":
		return Null{}, nil
	}
	p.keyword = tok
	return nil, errKeyword
}

func isAllDigits(b []byte) bool {
	for _, c := range b {
		if !isDigit(c) {
			return false
		}
	}
	return len(b) > 0
}

// tryRef checks for "gen R" after an object number.
func (p *parser) tryRef(num int64) (Ref, bool) {
	save := p.pos
	p.skipWS()
	gen := p.regular()
	if !isAllDigits(gen) || len(gen) > 10 {
		p.pos = save
		return Ref{}, false
	}
	p.skipWS()
	if p.pos < len(p.data) && p.data[p.pos] == 'R' && (p.pos+1 == len(p.data) || !isRegular(p.data[p.pos+1])) {
		p.pos++
		g, _ := strconv.Atoi(string(gen))
		if num > math.MaxInt32 {
			num = math.MaxInt32
		}
		return Ref{Num: int(num), Gen: g}, true
	}
	p.pos = save
	return Ref{}, false
}

// parseNumber parses an integer or real token.
func parseNumber(tok []byte) (Object, bool) {
	isReal := bytes.IndexByte(tok, '.') >= 0
	if !isReal {
		s := tok
		neg := false
		if len(s) > 0 && (s[0] == '+' || s[0] == '-') {
			neg = s[0] == '-'
			s = s[1:]
		}
		if !isAllDigits(s) {
			return nil, false
		}
		v, err := strconv.ParseInt(string(tok), 10, 64)
		if err != nil {
			// out of range: clamp
			if neg {
				return Integer(math.MinInt64), true
			}
			return Integer(math.MaxInt64), true
		}
		return Integer(v), true
	}
	s := tok
	if len(s) > 0 && (s[0] == '+' || s[0] == '-') {
		s = s[1:]
	}
	dots := 0
	digits := 0
	for _, c := range s {
		switch {
		case c == '.':
			dots++
		case isDigit(c):
			digits++
		default:
			return nil, false
		}
	}
	if dots != 1 || digits == 0 {
		return nil, false
	}
	v, err := strconv.ParseFloat(string(tok), 64)
	if err != nil {
		var ne *strconv.NumError
		if errors.As(err, &ne) && errors.Is(ne.Err, strconv.ErrRange) {
			return Real(v), true
		}
		return nil, false
	}
	return Real(v), true
}

func (p *parser) parseName() (Object, error) {
	start := p.pos
	tok := p.regular()
	if p.maxStringLen > 0 && len(tok) > p.maxStringLen {
		return nil, &LimitError{Msg: fmt.Sprintf("name at offset %d longer than %d bytes", start, p.maxStringLen)}
	}
	if bytes.IndexByte(tok, '#') < 0 {
		return Name(tok), nil
	}
	out := make([]byte, 0, len(tok))
	for i := 0; i < len(tok); i++ {
		c := tok[i]
		if c == '#' && i+2 < len(tok) {
			h, ok1 := hexVal(tok[i+1])
			l, ok2 := hexVal(tok[i+2])
			if ok1 && ok2 {
				out = append(out, h<<4|l)
				i += 2
				continue
			}
		}
		out = append(out, c)
	}
	return Name(out), nil
}

func (p *parser) parseLiteralString() (Object, error) {
	start := p.pos
	var out []byte
	depth := 1
	for p.pos < len(p.data) {
		c := p.data[p.pos]
		p.pos++
		switch c {
		case '(':
			depth++
			out = append(out, c)
		case ')':
			depth--
			if depth == 0 {
				return String{Value: out}, nil
			}
			out = append(out, c)
		case '\\':
			if p.pos >= len(p.data) {
				break
			}
			e := p.data[p.pos]
			p.pos++
			switch e {
			case 'n':
				out = append(out, '\n')
			case 'r':
				out = append(out, '\r')
			case 't':
				out = append(out, '\t')
			case 'b':
				out = append(out, '\b')
			case 'f':
				out = append(out, '\f')
			case '(', ')', '\\':
				out = append(out, e)
			case '\r':
				if p.pos < len(p.data) && p.data[p.pos] == '\n' {
					p.pos++
				}
			case '\n':
			default:
				if e >= '0' && e <= '7' {
					v := int(e - '0')
					for range 2 {
						if p.pos < len(p.data) && p.data[p.pos] >= '0' && p.data[p.pos] <= '7' {
							v = v*8 + int(p.data[p.pos]-'0')
							p.pos++
						}
					}
					out = append(out, byte(v))
				} else {
					out = append(out, e)
				}
			}
		case '\r':
			out = append(out, '\n')
			if p.pos < len(p.data) && p.data[p.pos] == '\n' {
				p.pos++
			}
		default:
			out = append(out, c)
		}
		if p.maxStringLen > 0 && len(out) > p.maxStringLen {
			return nil, &LimitError{Msg: fmt.Sprintf("string at offset %d longer than %d bytes", start, p.maxStringLen)}
		}
	}
	return String{Value: out}, &SyntaxError{Offset: int64(start - 1), Msg: "unterminated string"}
}

func (p *parser) parseHexString() (Object, error) {
	start := p.pos
	s := String{Hex: true}
	var hi byte
	half := false
	for p.pos < len(p.data) {
		c := p.data[p.pos]
		p.pos++
		if c == '>' {
			if half {
				s.Value = append(s.Value, hi<<4)
			}
			return s, nil
		}
		if isWhite(c) {
			continue
		}
		s.HexDigits++
		v, ok := hexVal(c)
		if !ok {
			s.HexInvalid = true
			continue
		}
		if half {
			s.Value = append(s.Value, hi<<4|v)
			half = false
		} else {
			hi = v
			half = true
		}
		if p.maxStringLen > 0 && len(s.Value) > p.maxStringLen {
			return nil, &LimitError{Msg: fmt.Sprintf("string at offset %d longer than %d bytes", start, p.maxStringLen)}
		}
	}
	return s, &SyntaxError{Offset: int64(start - 1), Msg: "unterminated hexadecimal string"}
}

func (p *parser) enter() error {
	p.depth++
	if p.depth > p.maxDepth {
		return &LimitError{Msg: fmt.Sprintf("objects nested deeper than %d levels at offset %d", p.maxDepth, p.pos)}
	}
	return nil
}

func (p *parser) parseArray() (Object, error) {
	if err := p.enter(); err != nil {
		return nil, err
	}
	defer func() { p.depth-- }()
	arr := Array{}
	for {
		p.skipWS()
		if p.pos >= len(p.data) {
			return arr, p.errorf("unterminated array")
		}
		if p.data[p.pos] == ']' {
			p.pos++
			return arr, nil
		}
		o, err := p.parseObject()
		if err == errKeyword {
			kw := string(p.keyword)
			if kw == "endobj" || kw == "stream" || kw == "endstream" || kw == "obj" {
				p.pos -= len(p.keyword)
				return arr, p.errorf("unterminated array")
			}
			// skip unknown keywords inside arrays (lenient)
			continue
		}
		if err != nil {
			if _, ok := err.(*LimitError); ok {
				return nil, err
			}
			if p.pos >= len(p.data) {
				return arr, err
			}
			continue
		}
		arr = append(arr, o)
	}
}

func (p *parser) parseDict() (Object, error) {
	if err := p.enter(); err != nil {
		return nil, err
	}
	defer func() { p.depth-- }()
	d := Dict{}
	for {
		p.skipWS()
		if p.pos >= len(p.data) {
			return d, p.errorf("unterminated dictionary")
		}
		c := p.data[p.pos]
		if c == '>' {
			if p.pos+1 < len(p.data) && p.data[p.pos+1] == '>' {
				p.pos += 2
				return d, nil
			}
			p.pos++
			continue
		}
		if c != '/' {
			// not a key: try to skip a value, stop at keywords
			o, err := p.parseObject()
			if err == errKeyword {
				kw := string(p.keyword)
				if kw == "endobj" || kw == "stream" || kw == "endstream" || kw == "obj" || kw == "ID" {
					p.pos -= len(p.keyword)
					return d, p.errorf("unterminated dictionary")
				}
				continue
			}
			if err != nil {
				if _, ok := err.(*LimitError); ok {
					return nil, err
				}
				if p.pos >= len(p.data) {
					return d, err
				}
			}
			_ = o
			continue
		}
		p.pos++
		key, err := p.parseName()
		if err != nil {
			return nil, err
		}
		p.skipWS()
		if p.pos < len(p.data) && p.data[p.pos] == '>' && p.pos+1 < len(p.data) && p.data[p.pos+1] == '>' {
			d[key.(Name)] = Null{}
			continue
		}
		val, err := p.parseObject()
		if err == errKeyword {
			kw := string(p.keyword)
			if kw == "endobj" || kw == "stream" || kw == "endstream" || kw == "obj" || kw == "ID" {
				p.pos -= len(p.keyword)
				d[key.(Name)] = Null{}
				return d, p.errorf("unterminated dictionary")
			}
			d[key.(Name)] = Null{}
			continue
		}
		if err != nil {
			if _, ok := err.(*LimitError); ok {
				return nil, err
			}
			if val != nil {
				d[key.(Name)] = val
			}
			if p.pos >= len(p.data) {
				return d, err
			}
			continue
		}
		d[key.(Name)] = val
	}
}
