// Package xmlregex translates the regular expression dialects of XML Schema
// (pattern facets) and XPath 2.0 (fn:matches, fn:replace, fn:tokenize) into
// the syntax of Go's regexp package.
//
// The dialects differ from RE2 mainly in their escapes (\d, \w, \s, \i, \c
// are Unicode aware or XML specific), in character class subtraction
// ([a-z-[aeiou]]), in Unicode block names (\p{IsBasicLatin}) and, for XML
// Schema, in having no anchors and an implicit match of the whole string.
// Constructs RE2 cannot express, such as back-references, are refused.
package xmlregex

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

// Error reports an invalid or unsupported regular expression.
type Error struct {
	Pattern string
	Msg     string
}

func (e *Error) Error() string { return fmt.Sprintf("regex %q: %s", e.Pattern, e.Msg) }

type dialect int

const (
	xsdDialect dialect = iota
	xpathDialect
)

var cache sync.Map // key string -> *regexp.Regexp

// CompileXSD compiles an XML Schema pattern facet. The result matches the
// whole string only.
func CompileXSD(pattern string) (*regexp.Regexp, error) {
	key := "x\x00" + pattern
	if re, ok := cache.Load(key); ok {
		return re.(*regexp.Regexp), nil
	}
	src, err := translate(pattern, "", xsdDialect)
	if err != nil {
		return nil, err
	}
	re, err := regexp.Compile(`^(?:` + src + `)$`)
	if err != nil {
		return nil, &Error{pattern, err.Error()}
	}
	cache.Store(key, re)
	return re, nil
}

// CompileXPath compiles an XPath 2.0 regular expression with the given
// flags (any of "s", "m", "i", "x").
func CompileXPath(pattern, flags string) (*regexp.Regexp, error) {
	key := "p\x00" + flags + "\x00" + pattern
	if re, ok := cache.Load(key); ok {
		return re.(*regexp.Regexp), nil
	}
	var goFlags strings.Builder
	for _, f := range flags {
		switch f {
		case 's', 'm', 'i':
			if !strings.ContainsRune(goFlags.String(), f) {
				goFlags.WriteRune(f)
			}
		case 'x':
		default:
			return nil, &Error{pattern, fmt.Sprintf("invalid flag %q", f)}
		}
	}
	src, err := translate(pattern, flags, xpathDialect)
	if err != nil {
		return nil, err
	}
	if goFlags.Len() > 0 {
		src = "(?" + goFlags.String() + ")" + src
	}
	re, err := regexp.Compile(src)
	if err != nil {
		return nil, &Error{pattern, err.Error()}
	}
	cache.Store(key, re)
	return re, nil
}

type translator struct {
	pattern string
	runes   []rune
	pos     int
	dialect dialect
	xflag   bool
	dotAll  bool
	out     strings.Builder
	groups  int
	open    int
}

func translate(pattern, flags string, d dialect) (string, error) {
	t := &translator{
		pattern: pattern,
		runes:   []rune(pattern),
		dialect: d,
		xflag:   strings.ContainsRune(flags, 'x'),
		dotAll:  strings.ContainsRune(flags, 's'),
	}
	if err := t.run(); err != nil {
		return "", err
	}
	return t.out.String(), nil
}

func (t *translator) fail(format string, args ...any) error {
	return &Error{t.pattern, fmt.Sprintf(format, args...)}
}

func (t *translator) eof() bool { return t.pos >= len(t.runes) }

func (t *translator) peek() rune { return t.runes[t.pos] }

func isXMLSpace(r rune) bool { return r == ' ' || r == '\t' || r == '\n' || r == '\r' }

func (t *translator) run() error {
	// canQuantify reports whether the previous token is an atom.
	canQuantify := false
	for !t.eof() {
		r := t.peek()
		if t.xflag && isXMLSpace(r) {
			t.pos++
			continue
		}
		switch r {
		case '\\':
			set, single, err := t.escapeSet()
			if err != nil {
				return err
			}
			if set != nil {
				t.out.WriteString(set.goSyntax())
			} else {
				t.out.WriteString(regexp.QuoteMeta(string(single)))
			}
			canQuantify = true
		case '[':
			cls, err := t.class()
			if err != nil {
				return err
			}
			t.out.WriteString(cls.goSyntax())
			canQuantify = true
		case '.':
			t.pos++
			if t.dialect == xsdDialect {
				t.out.WriteString(`[^\n\r]`)
			} else if t.dotAll {
				t.out.WriteString(`(?s:.)`)
			} else {
				t.out.WriteString(`[^\n]`)
			}
			canQuantify = true
		case '^', '$':
			t.pos++
			if t.dialect == xsdDialect {
				t.out.WriteString(regexp.QuoteMeta(string(r)))
				canQuantify = true
			} else {
				t.out.WriteRune(r)
				canQuantify = false
			}
		case '(':
			t.pos++
			if !t.eof() && t.peek() == '?' {
				if t.dialect == xpathDialect && t.pos+1 < len(t.runes) && t.runes[t.pos+1] == ':' {
					t.pos += 2
					t.out.WriteString("(?:")
				} else {
					return t.fail("unsupported group construct")
				}
			} else {
				t.groups++
				t.out.WriteByte('(')
			}
			t.open++
			canQuantify = false
		case ')':
			t.pos++
			if t.open == 0 {
				return t.fail("unbalanced parenthesis")
			}
			t.open--
			t.out.WriteByte(')')
			canQuantify = true
		case '|':
			t.pos++
			t.out.WriteByte('|')
			canQuantify = false
		case '*', '+', '?':
			if !canQuantify {
				return t.fail("quantifier %q without atom", r)
			}
			t.pos++
			t.out.WriteRune(r)
			if t.dialect == xpathDialect && !t.eof() && t.peek() == '?' {
				t.pos++
				t.out.WriteByte('?')
			}
			canQuantify = false
		case '{':
			if !canQuantify {
				return t.fail("quantifier without atom")
			}
			q, err := t.quantity()
			if err != nil {
				return err
			}
			t.out.WriteString(q)
			if t.dialect == xpathDialect && !t.eof() && t.peek() == '?' {
				t.pos++
				t.out.WriteByte('?')
			}
			canQuantify = false
		case ']', '}':
			if t.dialect == xpathDialect || r == ']' {
				// XPath forbids unescaped ] and }; XSD allows } but not ].
				return t.fail("unescaped %q", r)
			}
			t.pos++
			t.out.WriteString(regexp.QuoteMeta(string(r)))
			canQuantify = true
		default:
			t.pos++
			t.out.WriteString(regexp.QuoteMeta(string(r)))
			canQuantify = true
		}
	}
	if t.open != 0 {
		return t.fail("unbalanced parenthesis")
	}
	return nil
}

func (t *translator) quantity() (string, error) {
	start := t.pos
	t.pos++ // {
	readInt := func() (int, bool) {
		s := t.pos
		for !t.eof() && t.peek() >= '0' && t.peek() <= '9' {
			t.pos++
		}
		if s == t.pos {
			return 0, false
		}
		n, err := strconv.Atoi(string(t.runes[s:t.pos]))
		return n, err == nil
	}
	lo, ok := readInt()
	if !ok {
		return "", t.fail("invalid quantifier at %d", start)
	}
	hi, hasHi, comma := lo, true, false
	if !t.eof() && t.peek() == ',' {
		comma = true
		t.pos++
		hi, hasHi = readInt()
	}
	if t.eof() || t.peek() != '}' {
		return "", t.fail("invalid quantifier at %d", start)
	}
	t.pos++
	if hasHi && hi < lo {
		return "", t.fail("quantifier {%d,%d} with max below min", lo, hi)
	}
	if lo > 1000 || (hasHi && hi > 1000) {
		return "", t.fail("quantifier above 1000 is not supported")
	}
	switch {
	case !comma:
		return fmt.Sprintf("{%d}", lo), nil
	case !hasHi:
		return fmt.Sprintf("{%d,}", lo), nil
	default:
		return fmt.Sprintf("{%d,%d}", lo, hi), nil
	}
}

// escapeSet parses an escape at t.pos (a backslash) and returns either a
// set of characters or a single character.
func (t *translator) escapeSet() (*runeSet, rune, error) {
	t.pos++ // backslash
	if t.eof() {
		return nil, 0, t.fail("trailing backslash")
	}
	r := t.peek()
	t.pos++
	switch r {
	case 'n':
		return nil, '\n', nil
	case 'r':
		return nil, '\r', nil
	case 't':
		return nil, '\t', nil
	case '\\', '|', '.', '-', '^', '?', '*', '+', '{', '}', '(', ')', '[', ']':
		return nil, r, nil
	case '$':
		if t.dialect == xpathDialect {
			return nil, r, nil
		}
		return nil, 0, t.fail(`invalid escape \$`)
	case 's':
		return setOf(' ', '\t', '\n', '\r'), 0, nil
	case 'S':
		return setOf(' ', '\t', '\n', '\r').negate(), 0, nil
	case 'd':
		return tableSet(unicode.Nd), 0, nil
	case 'D':
		return tableSet(unicode.Nd).negate(), 0, nil
	case 'w':
		return wordSet().negate(), 0, nil
	case 'W':
		return wordSet(), 0, nil
	case 'i':
		return nameStartSet(), 0, nil
	case 'I':
		return nameStartSet().negate(), 0, nil
	case 'c':
		return nameCharSet(), 0, nil
	case 'C':
		return nameCharSet().negate(), 0, nil
	case 'p', 'P':
		if t.eof() || t.peek() != '{' {
			return nil, 0, t.fail(`\%c without {`, r)
		}
		end := slices.Index(t.runes[t.pos:], '}')
		if end < 0 {
			return nil, 0, t.fail(`unterminated \%c{`, r)
		}
		name := string(t.runes[t.pos+1 : t.pos+end])
		t.pos += end + 1
		s, err := propertySet(name)
		if err != nil {
			return nil, 0, t.fail("%v", err)
		}
		if r == 'P' {
			s = s.negate()
		}
		return s, 0, nil
	default:
		if r >= '0' && r <= '9' {
			return nil, 0, t.fail("back-references are not supported")
		}
		return nil, 0, t.fail(`invalid escape \%c`, r)
	}
}

// class parses a character class expression at t.pos ('[').
func (t *translator) class() (*runeSet, error) {
	t.pos++ // [
	neg := false
	if !t.eof() && t.peek() == '^' {
		neg = true
		t.pos++
	}
	set := &runeSet{}
	first := true
	for {
		if t.eof() {
			return nil, t.fail("unterminated character class")
		}
		r := t.peek()
		if r == ']' && !first {
			t.pos++
			break
		}
		if r == '-' && !first && t.pos+1 < len(t.runes) && t.runes[t.pos+1] == '[' {
			// subtraction; must be the last part of the class
			t.pos++
			sub, err := t.class()
			if err != nil {
				return nil, err
			}
			if t.eof() || t.peek() != ']' {
				return nil, t.fail("subtraction must end the character class")
			}
			t.pos++
			if neg {
				set = set.negate()
			}
			return set.subtract(sub), nil
		}
		first = false
		var lo rune
		switch r {
		case '\\':
			s, single, err := t.escapeSet()
			if err != nil {
				return nil, err
			}
			if s != nil {
				set = set.union(s)
				continue
			}
			lo = single
		case '[':
			return nil, t.fail("unescaped [ in character class")
		default:
			t.pos++
			lo = r
		}
		// range?
		if !t.eof() && t.peek() == '-' && t.pos+1 < len(t.runes) && t.runes[t.pos+1] != ']' && t.runes[t.pos+1] != '[' {
			t.pos++ // -
			hr := t.peek()
			var hi rune
			if hr == '\\' {
				s, single, err := t.escapeSet()
				if err != nil {
					return nil, err
				}
				if s != nil {
					return nil, t.fail("character class escape as range end")
				}
				hi = single
			} else {
				t.pos++
				hi = hr
			}
			if hi < lo {
				return nil, t.fail("invalid range %c-%c", lo, hi)
			}
			set.addRange(lo, hi)
			continue
		}
		set.addRange(lo, lo)
	}
	if neg {
		return set.negate(), nil
	}
	return set, nil
}

// runeSet is a sorted list of disjoint, non-adjacent inclusive ranges.
type runeSet struct {
	r [][2]rune
}

func setOf(rs ...rune) *runeSet {
	s := &runeSet{}
	for _, r := range rs {
		s.addRange(r, r)
	}
	return s
}

func (s *runeSet) addRange(lo, hi rune) {
	s.r = append(s.r, [2]rune{lo, hi})
	s.normalize()
}

func (s *runeSet) normalize() {
	slices.SortFunc(s.r, func(a, b [2]rune) int { return int(a[0] - b[0]) })
	out := s.r[:0]
	for _, x := range s.r {
		if n := len(out); n > 0 && x[0] <= out[n-1][1]+1 {
			out[n-1][1] = max(out[n-1][1], x[1])
			continue
		}
		out = append(out, x)
	}
	s.r = out
}

func (s *runeSet) union(o *runeSet) *runeSet {
	res := &runeSet{r: slices.Concat(s.r, o.r)}
	res.normalize()
	return res
}

func (s *runeSet) negate() *runeSet {
	res := &runeSet{}
	next := rune(0)
	for _, x := range s.r {
		if x[0] > next {
			res.r = append(res.r, [2]rune{next, x[0] - 1})
		}
		next = x[1] + 1
	}
	if next <= unicode.MaxRune {
		res.r = append(res.r, [2]rune{next, unicode.MaxRune})
	}
	return res
}

func (s *runeSet) subtract(o *runeSet) *runeSet {
	return s.negate().union(o).negate()
}

func (s *runeSet) goSyntax() string {
	if len(s.r) == 0 {
		return `[^\x00-\x{10FFFF}]`
	}
	var sb strings.Builder
	sb.WriteByte('[')
	for _, x := range s.r {
		writeClassRune(&sb, x[0])
		if x[1] != x[0] {
			sb.WriteByte('-')
			writeClassRune(&sb, x[1])
		}
	}
	sb.WriteByte(']')
	return sb.String()
}

func writeClassRune(sb *strings.Builder, r rune) {
	if r < 0x80 && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
		sb.WriteRune(r)
		return
	}
	fmt.Fprintf(sb, `\x{%X}`, r)
}

func tableSet(tables ...*unicode.RangeTable) *runeSet {
	s := &runeSet{}
	for _, t := range tables {
		for _, r := range t.R16 {
			if r.Stride == 1 {
				s.r = append(s.r, [2]rune{rune(r.Lo), rune(r.Hi)})
				continue
			}
			for c := rune(r.Lo); c <= rune(r.Hi); c += rune(r.Stride) {
				s.r = append(s.r, [2]rune{c, c})
			}
		}
		for _, r := range t.R32 {
			if r.Stride == 1 {
				s.r = append(s.r, [2]rune{rune(r.Lo), rune(r.Hi)})
				continue
			}
			for c := rune(r.Lo); c <= rune(r.Hi); c += rune(r.Stride) {
				s.r = append(s.r, [2]rune{c, c})
			}
		}
	}
	s.normalize()
	return s
}

var (
	wordOnce sync.Once
	wordNeg  *runeSet
)

// wordSet returns the complement of \w, that is \W: punctuation, separators and other
// characters (XML Schema: [#x0000-#x10FFFF]-[\p{P}\p{Z}\p{C}]).
func wordSet() *runeSet {
	wordOnce.Do(func() {
		wordNeg = tableSet(unicode.P, unicode.Z, unicode.C)
		// unassigned code points belong to \p{Cn}, which Go's C table lacks
		wordNeg = wordNeg.union(assignedSet().negate())
	})
	return wordNeg
}

var (
	assignedOnce sync.Once
	assigned     *runeSet
)

func assignedSet() *runeSet {
	assignedOnce.Do(func() {
		var tables []*unicode.RangeTable
		for _, t := range unicode.Categories {
			tables = append(tables, t)
		}
		assigned = tableSet(tables...)
	})
	return assigned
}

var (
	nameOnce             sync.Once
	nameStart, nameChars *runeSet
)

func initNames() {
	nameOnce.Do(func() {
		// XML 1.0 fifth edition NameStartChar and NameChar
		nameStart = &runeSet{}
		for _, r := range [][2]rune{{':', ':'}, {'A', 'Z'}, {'_', '_'}, {'a', 'z'}, {0xC0, 0xD6}, {0xD8, 0xF6}, {0xF8, 0x2FF}, {0x370, 0x37D}, {0x37F, 0x1FFF}, {0x200C, 0x200D}, {0x2070, 0x218F}, {0x2C00, 0x2FEF}, {0x3001, 0xD7FF}, {0xF900, 0xFDCF}, {0xFDF0, 0xFFFD}, {0x10000, 0xEFFFF}} {
			nameStart.r = append(nameStart.r, r)
		}
		nameStart.normalize()
		nameChars = nameStart.union(&runeSet{r: [][2]rune{{'-', '-'}, {'.', '.'}, {'0', '9'}, {0xB7, 0xB7}, {0x300, 0x36F}, {0x203F, 0x2040}}})
	})
}

func nameStartSet() *runeSet { initNames(); return nameStart }
func nameCharSet() *runeSet  { initNames(); return nameChars }

func propertySet(name string) (*runeSet, error) {
	if b, ok := strings.CutPrefix(name, "Is"); ok {
		for _, blk := range blocks {
			if blk.name == b {
				return &runeSet{r: [][2]rune{{blk.lo, blk.hi}}}, nil
			}
		}
		return nil, fmt.Errorf("unsupported Unicode block %q", b)
	}
	if name == "Cn" {
		return assignedSet().negate(), nil
	}
	if name == "C" {
		return tableSet(unicode.C).union(assignedSet().negate()), nil
	}
	if t, ok := unicode.Categories[name]; ok {
		return tableSet(t), nil
	}
	return nil, fmt.Errorf("unknown property %q", name)
}

// blocks lists Unicode blocks by their XML Schema names.
var blocks = []struct {
	name   string
	lo, hi rune
}{
	{"BasicLatin", 0x0000, 0x007F},
	{"Latin-1Supplement", 0x0080, 0x00FF},
	{"LatinExtended-A", 0x0100, 0x017F},
	{"LatinExtended-B", 0x0180, 0x024F},
	{"IPAExtensions", 0x0250, 0x02AF},
	{"SpacingModifierLetters", 0x02B0, 0x02FF},
	{"CombiningDiacriticalMarks", 0x0300, 0x036F},
	{"Greek", 0x0370, 0x03FF},
	{"GreekandCoptic", 0x0370, 0x03FF},
	{"Cyrillic", 0x0400, 0x04FF},
	{"Armenian", 0x0530, 0x058F},
	{"Hebrew", 0x0590, 0x05FF},
	{"Arabic", 0x0600, 0x06FF},
	{"LatinExtendedAdditional", 0x1E00, 0x1EFF},
	{"GreekExtended", 0x1F00, 0x1FFF},
	{"GeneralPunctuation", 0x2000, 0x206F},
	{"SuperscriptsandSubscripts", 0x2070, 0x209F},
	{"CurrencySymbols", 0x20A0, 0x20CF},
	{"LetterlikeSymbols", 0x2100, 0x214F},
	{"NumberForms", 0x2150, 0x218F},
	{"Arrows", 0x2190, 0x21FF},
	{"MathematicalOperators", 0x2200, 0x22FF},
	{"BoxDrawing", 0x2500, 0x257F},
	{"PrivateUse", 0xE000, 0xF8FF},
	{"AlphabeticPresentationForms", 0xFB00, 0xFB4F},
	{"HalfwidthandFullwidthForms", 0xFF00, 0xFFEF},
	{"Specials", 0xFFF0, 0xFFFF},
}
