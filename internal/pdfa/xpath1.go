package pdfa

import (
	"strings"
	"unicode/utf8"
)

// isXPath1 reports whether s compiles as an XPath 1.0 expression with the
// JDK's javax.xml.xpath implementation (Xalan), which veraPDF's
// XPathTypeValidator uses: the expression must follow the XPath 1.0
// grammar, function names without prefix must be core functions known to
// Xalan, and axis names must exist. Prefixes are not resolved at compile
// time.
func isXPath1(s string) bool {
	toks, ok := xpathTokens(s)
	if !ok || len(toks) == 0 {
		return false
	}
	p := &xpathParser{toks: toks}
	if !p.expr() {
		return false
	}
	return p.i == len(p.toks)
}

type xpathTokKind uint8

const (
	xtName     xpathTokKind = iota // NCName or QName, may end in ":*"
	xtOperName                     // and, or, mod, div used as operators
	xtFunc                         // function name or node type before '('
	xtAxis                         // axis name before '::'
	xtLiteral
	xtNumber
	xtVar
	xtStar // '*' as name test
	xtMul  // '*' as operator
	xtPunct
)

type xpathTok struct {
	kind xpathTokKind
	s    string
}

var xpathAxes = map[string]bool{
	"ancestor": true, "ancestor-or-self": true, "attribute": true, "child": true, "descendant": true,
	"descendant-or-self": true, "following": true, "following-sibling": true, "namespace": true,
	"parent": true, "preceding": true, "preceding-sibling": true, "self": true,
}

var xpathNodeTypes = map[string]bool{"comment": true, "text": true, "processing-instruction": true, "node": true}

// xpathFunctions are the functions of Xalan's FunctionTable.
var xpathFunctions = map[string]bool{
	"current": true, "last": true, "position": true, "count": true, "id": true, "key": true, "local-name": true,
	"namespace-uri": true, "name": true, "generate-id": true, "not": true, "true": true, "false": true,
	"boolean": true, "lang": true, "number": true, "floor": true, "ceiling": true, "round": true, "sum": true,
	"string": true, "starts-with": true, "contains": true, "substring-before": true, "substring-after": true,
	"normalize-space": true, "translate": true, "concat": true, "system-property": true,
	"function-available": true, "element-available": true, "substring": true, "string-length": true,
	"unparsed-entity-uri": true, "document-location": true, "here": true,
}

func xpathNCName(s string, i int) int {
	start := i
	for i < len(s) {
		r, n := utf8.DecodeRuneInString(s[i:])
		if r == ':' || (i == start && !isNameStart(r)) || (i > start && !isNameChar(r)) {
			break
		}
		i += n
	}
	return i
}

// xpathTokens splits s into tokens with the disambiguation rules of XPath
// 1.0, 3.7.
func xpathTokens(s string) ([]xpathTok, bool) {
	var toks []xpathTok
	precedingAllowsOperator := func() bool {
		if len(toks) == 0 {
			return false
		}
		t := toks[len(toks)-1]
		switch t.kind {
		case xtOperName, xtMul, xtAxis, xtFunc:
			return false
		case xtPunct:
			switch t.s {
			case "@", "::", "(", "[", ",", "/", "//", "|", "+", "-", "=", "!=", "<", "<=", ">", ">=":
				return false
			}
		}
		return true
	}
	skip := func(i int) int {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
			i++
		}
		return i
	}
	for i := skip(0); i < len(s); i = skip(i) {
		c := s[i]
		switch {
		case c == '"' || c == '\'':
			end := strings.IndexByte(s[i+1:], c)
			if end < 0 {
				return nil, false
			}
			toks = append(toks, xpathTok{xtLiteral, s[i+1 : i+1+end]})
			i += end + 2
		case c >= '0' && c <= '9' || c == '.' && i+1 < len(s) && s[i+1] >= '0' && s[i+1] <= '9':
			j := i
			for j < len(s) && s[j] >= '0' && s[j] <= '9' {
				j++
			}
			if j < len(s) && s[j] == '.' {
				j++
				for j < len(s) && s[j] >= '0' && s[j] <= '9' {
					j++
				}
			}
			toks = append(toks, xpathTok{xtNumber, s[i:j]})
			i = j
		case strings.HasPrefix(s[i:], ".."), strings.HasPrefix(s[i:], "::"), strings.HasPrefix(s[i:], "//"),
			strings.HasPrefix(s[i:], "!="), strings.HasPrefix(s[i:], "<="), strings.HasPrefix(s[i:], ">="):
			toks = append(toks, xpathTok{xtPunct, s[i : i+2]})
			i += 2
		case strings.IndexByte("()[].@,/|+-=<>", c) >= 0:
			toks = append(toks, xpathTok{xtPunct, s[i : i+1]})
			i++
		case c == '*':
			if precedingAllowsOperator() {
				toks = append(toks, xpathTok{xtMul, "*"})
			} else {
				toks = append(toks, xpathTok{xtStar, "*"})
			}
			i++
		case c == '$':
			j := xpathNCName(s, i+1)
			if j == i+1 {
				return nil, false
			}
			if j < len(s) && s[j] == ':' {
				k := xpathNCName(s, j+1)
				if k == j+1 {
					return nil, false
				}
				j = k
			}
			toks = append(toks, xpathTok{xtVar, s[i+1 : j]})
			i = j
		default:
			j := xpathNCName(s, i)
			if j == i {
				return nil, false
			}
			name := s[i:j]
			if precedingAllowsOperator() {
				switch name {
				case "and", "or", "mod", "div":
					toks = append(toks, xpathTok{xtOperName, name})
					i = j
					continue
				}
				return nil, false
			}
			if j < len(s) && s[j] == ':' && !strings.HasPrefix(s[j:], "::") {
				switch {
				case j+1 < len(s) && s[j+1] == '*':
					toks = append(toks, xpathTok{xtName, name + ":*"})
					i = j + 2
					continue
				default:
					k := xpathNCName(s, j+1)
					if k == j+1 {
						return nil, false
					}
					name, j = s[i:k], k
				}
			}
			k := skip(j)
			switch {
			case k < len(s) && s[k] == '(':
				toks = append(toks, xpathTok{xtFunc, name})
			case strings.HasPrefix(s[k:], "::"):
				toks = append(toks, xpathTok{xtAxis, name})
			default:
				toks = append(toks, xpathTok{xtName, name})
			}
			i = j
		}
	}
	return toks, true
}

type xpathParser struct {
	toks []xpathTok
	i    int
}

func (p *xpathParser) peek() (xpathTok, bool) {
	if p.i < len(p.toks) {
		return p.toks[p.i], true
	}
	return xpathTok{}, false
}

func (p *xpathParser) punct(s string) bool {
	if t, ok := p.peek(); ok && t.kind == xtPunct && t.s == s {
		p.i++
		return true
	}
	return false
}

func (p *xpathParser) operName(s string) bool {
	if t, ok := p.peek(); ok && t.kind == xtOperName && t.s == s {
		p.i++
		return true
	}
	return false
}

func (p *xpathParser) expr() bool { return p.binary(0) }

// xpathLevels are the binary operators by precedence, lowest first.
var xpathLevels = [][]string{{"or"}, {"and"}, {"=", "!="}, {"<", ">", "<=", ">="}, {"+", "-"}, {"*", "div", "mod"}}

func (p *xpathParser) binary(level int) bool {
	if level == len(xpathLevels) {
		return p.unary()
	}
	if !p.binary(level + 1) {
		return false
	}
	for {
		t, ok := p.peek()
		if !ok {
			return true
		}
		matched := false
		for _, op := range xpathLevels[level] {
			if (t.kind == xtPunct || t.kind == xtOperName) && t.s == op || t.kind == xtMul && op == "*" {
				matched = true
			}
		}
		if !matched {
			return true
		}
		p.i++
		if !p.binary(level + 1) {
			return false
		}
	}
}

func (p *xpathParser) unary() bool {
	for p.punct("-") {
	}
	if !p.path() {
		return false
	}
	for p.punct("|") {
		if !p.path() {
			return false
		}
	}
	return true
}

// path parses a PathExpr.
func (p *xpathParser) path() bool {
	t, ok := p.peek()
	if !ok {
		return false
	}
	isPrimary := t.kind == xtVar || t.kind == xtLiteral || t.kind == xtNumber || t.kind == xtPunct && t.s == "(" ||
		t.kind == xtFunc && !xpathNodeTypes[t.s]
	if !isPrimary {
		return p.locationPath()
	}
	if !p.primary() {
		return false
	}
	for p.punct("[") {
		if !p.expr() || !p.punct("]") {
			return false
		}
	}
	if p.punct("/") || p.punct("//") {
		return p.relativePath()
	}
	return true
}

func (p *xpathParser) primary() bool {
	t, _ := p.peek()
	switch t.kind {
	case xtVar, xtLiteral, xtNumber:
		p.i++
		return true
	case xtFunc:
		if !strings.Contains(t.s, ":") && !xpathFunctions[t.s] {
			return false
		}
		p.i += 2 // name and '('
		if p.i > len(p.toks) {
			return false
		}
		if p.punct(")") {
			return true
		}
		for {
			if !p.expr() {
				return false
			}
			if p.punct(")") {
				return true
			}
			if !p.punct(",") {
				return false
			}
		}
	}
	p.i++ // '('
	return p.expr() && p.punct(")")
}

func (p *xpathParser) locationPath() bool {
	if p.punct("//") {
		return p.relativePath()
	}
	if p.punct("/") {
		if t, ok := p.peek(); ok && p.startsStep(t) {
			return p.relativePath()
		}
		return true
	}
	return p.relativePath()
}

func (p *xpathParser) startsStep(t xpathTok) bool {
	switch t.kind {
	case xtName, xtStar, xtAxis:
		return true
	case xtFunc:
		return xpathNodeTypes[t.s]
	case xtPunct:
		return t.s == "." || t.s == ".." || t.s == "@"
	}
	return false
}

func (p *xpathParser) relativePath() bool {
	if !p.step() {
		return false
	}
	for p.punct("/") || p.punct("//") {
		if !p.step() {
			return false
		}
	}
	return true
}

func (p *xpathParser) step() bool {
	if p.punct(".") || p.punct("..") {
		return true
	}
	t, ok := p.peek()
	if !ok {
		return false
	}
	switch {
	case t.kind == xtAxis:
		if !xpathAxes[t.s] {
			return false
		}
		p.i++
		if !p.punct("::") {
			return false
		}
	case t.kind == xtPunct && t.s == "@":
		p.i++
	}
	t, ok = p.peek()
	if !ok {
		return false
	}
	switch t.kind {
	case xtName, xtStar:
		p.i++
	case xtFunc:
		if !xpathNodeTypes[t.s] {
			return false
		}
		p.i += 2
		if t.s == "processing-instruction" {
			if lit, ok := p.peek(); ok && lit.kind == xtLiteral {
				p.i++
			}
		}
		if !p.punct(")") {
			return false
		}
	default:
		return false
	}
	for p.punct("[") {
		if !p.expr() || !p.punct("]") {
			return false
		}
	}
	return true
}
