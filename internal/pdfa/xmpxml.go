// SPDX-License-Identifier: BSD-3-Clause
//
// This file is a Go port of parts of veraPDF's fork of the Adobe XMP Toolkit
// for Java (the xmp-core module of veraPDF Library, https://verapdf.org).
// Copyright 2006 Adobe Systems Incorporated; Copyright (c) 2015-2026 veraPDF
// Consortium; Go port Copyright (c) 2026 worldiety GmbH. All rights
// reserved.
//
// Use of this source code is governed by the BSD 3-Clause licence in
// LICENSES/BSD-3-Clause.txt.

package pdfa

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// This file reads XMP packets as XML the way veraPDF's fork of the Adobe
// XMP toolkit does (org.verapdf.xmp.impl.XMPMetaParser): the JDK's Xerces
// parser, namespace aware, with DOCTYPE declarations disallowed, comments
// dropped and CDATA sections kept as nodes of their own. If that fails, the
// toolkit converts invalid UTF-8 bytes from Latin-1/Cp1252
// (Latin1Converter), replaces ASCII control characters and numeric
// references to them by spaces (FixASCIIControlsReader) and parses the
// resulting characters once more.

// xmlKind is the kind of an xmlNode.
type xmlKind uint8

const (
	xmlElement xmlKind = iota
	xmlText
	xmlCDATA
	xmlPI
)

// xmlNode is a node of the DOM tree the XMP toolkit works on. Comments are
// not part of the tree; adjacent text is merged.
type xmlNode struct {
	kind xmlKind
	// ns, local, prefix and qname name an element; for a processing
	// instruction local is the target.
	ns, local, prefix, qname string
	// attrs are the attributes without namespace declarations, sorted by
	// qualified name like the NamedNodeMap of Xerces.
	attrs    []*xmlAttr
	children []*xmlNode
	// data is the text of text and CDATA nodes and the data of processing
	// instructions.
	data string
}

// xmlAttr is an attribute of an xmlNode.
type xmlAttr struct {
	ns, local, prefix, qname, value string
}

const (
	nsXML   = "http://www.w3.org/XML/1998/namespace"
	nsXMLNS = "http://www.w3.org/2000/xmlns/"
	// maxXMLDepth bounds the element nesting of XMP packets.
	maxXMLDepth = 3000
)

// parseXMPXML parses an XMP packet. It returns the document's children
// (elements and processing instructions), the encoding the toolkit
// reports as the actual encoding, and the reason the packet is not
// well-formed XML.
func parseXMPXML(data []byte) ([]*xmlNode, string, error) {
	enc, text, err := xercesDecode(data)
	if err == nil {
		var doc []*xmlNode
		if doc, err = parseXMLText(text); err == nil {
			return doc, enc, nil
		}
	}
	// XMPMetaParser.parseXmlFromBytebuffer: retry with Latin-1 repair and
	// control characters replaced.
	benc := byteBufferEncoding(data)
	if benc == "UTF-8" {
		data = latin1Convert(data)
		benc = byteBufferEncoding(data)
	}
	text = fixASCIIControls(javaDecode(data, benc))
	doc, err2 := parseXMLText(text)
	if err2 != nil {
		return nil, "", err2
	}
	return doc, benc, nil
}

// xercesDecode decodes data with the encoding Xerces detects from the
// first bytes. Encodings other than UTF-8, UTF-16 and UCS-4 fail here and
// are left to the fallback of the toolkit, which reads them as UTF-8 with
// Latin-1 repair; for the ASCII based encodings this yields the same
// structure and the same reported encoding.
func xercesDecode(data []byte) (string, string, error) {
	switch {
	case hasBytes(data, 0xFE, 0xFF):
		s, err := decodeUTF16(data[2:], true)
		return "UTF-16BE", s, err
	case hasBytes(data, 0xFF, 0xFE):
		s, err := decodeUTF16(data[2:], false)
		return "UTF-16LE", s, err
	case hasBytes(data, 0xEF, 0xBB, 0xBF):
		return decodeUTF8Decl(data[3:])
	case hasBytes(data, 0x00, 0x00, 0x00, '<'):
		s, err := decodeUCS4(data, true)
		return "ISO-10646-UCS-4", s, err
	case hasBytes(data, '<', 0x00, 0x00, 0x00):
		s, err := decodeUCS4(data, false)
		return "ISO-10646-UCS-4", s, err
	case hasBytes(data, 0x00, 0x00, '<', 0x00), hasBytes(data, 0x00, '<', 0x00, 0x00), hasBytes(data, 0x4C, 0x6F, 0xA7, 0x94):
		return "", "", errors.New("unsupported encoding")
	case hasBytes(data, 0x00, '<', 0x00, '?'):
		s, err := decodeUTF16(data, true)
		return "UTF-16BE", s, err
	case hasBytes(data, '<', 0x00, '?', 0x00):
		s, err := decodeUTF16(data, false)
		return "UTF-16LE", s, err
	}
	return decodeUTF8Decl(data)
}

func hasBytes(data []byte, prefix ...byte) bool {
	return len(data) >= len(prefix) && string(data[:len(prefix)]) == string(prefix)
}

// decodeUTF8Decl decodes input that Xerces reads as UTF-8 unless the
// XML declaration switches to another encoding; the reported encoding
// stays the detected one. Encodings other than UTF-8, US-ASCII, Latin-1,
// Latin-9 and Cp1252 fail and are left to the fallback.
func decodeUTF8Decl(data []byte) (string, string, error) {
	enc, _ := declaredEncoding(data)
	switch strings.ToUpper(enc) {
	case "", "UTF-8":
		if !utf8.Valid(data) {
			return "", "", errors.New("invalid UTF-8 byte sequence")
		}
		return "UTF-8", string(data), nil
	case "US-ASCII", "ASCII":
		for _, c := range data {
			if c >= 0x80 {
				return "", "", errors.New("invalid US-ASCII byte")
			}
		}
		return "UTF-8", string(data), nil
	case "ISO-8859-1", "ISO8859-1", "ISO_8859-1", "LATIN1", "L1", "CP819", "IBM819", "CSISOLATIN1", "ISO-IR-100",
		"ISO-8859-15", "ISO8859-15", "ISO_8859-15", "LATIN-9", "LATIN9", "WINDOWS-1252", "CP1252":
		upper := strings.ToUpper(enc)
		var sb strings.Builder
		for _, c := range data {
			switch {
			case strings.Contains(upper, "1252"):
				sb.WriteRune(cp1252Rune(c))
			case strings.Contains(upper, "15") || strings.Contains(upper, "9"):
				sb.WriteRune(latin9Rune(c))
			default:
				sb.WriteRune(rune(c))
			}
		}
		return "UTF-8", sb.String(), nil
	}
	return "", "", fmt.Errorf("unsupported encoding %q", enc)
}

// cp1252Rune decodes a Cp1252 byte like Java; undefined bytes become
// U+FFFD.
func cp1252Rune(c byte) rune {
	switch {
	case c < 0x80 || c >= 0xA0:
		return rune(c)
	case c == 0x81, c == 0x8D, c == 0x8F, c == 0x90, c == 0x9D:
		return utf8.RuneError
	}
	return cp1252High[c-0x80]
}

// cp1252High are the characters of the Cp1252 bytes 0x80 to 0x9F (the
// undefined ones are handled by cp1252Rune).
var cp1252High = [32]rune{0x20AC, 0x2022, 0x201A, 0x0192, 0x201E, 0x2026, 0x2020, 0x2021, 0x02C6, 0x2030,
	0x0160, 0x2039, 0x0152, 0x2022, 0x017D, 0x2022, 0x2022, 0x2018, 0x2019, 0x201C, 0x201D, 0x2022, 0x2013,
	0x2014, 0x02DC, 0x2122, 0x0161, 0x203A, 0x0153, 0x2022, 0x017E, 0x0178}

func latin9Rune(c byte) rune {
	switch c {
	case 0xA4:
		return 0x20AC
	case 0xA6:
		return 0x0160
	case 0xA8:
		return 0x0161
	case 0xB4:
		return 0x017D
	case 0xB8:
		return 0x017E
	case 0xBC:
		return 0x0152
	case 0xBD:
		return 0x0153
	case 0xBE:
		return 0x0178
	}
	return rune(c)
}

// declaredEncoding returns the encoding pseudo attribute of a leading XML
// declaration.
func declaredEncoding(data []byte) (string, bool) {
	if !hasBytes(data, '<', '?', 'x', 'm', 'l') {
		return "", false
	}
	end := strings.Index(string(data[:min(len(data), 512)]), "?>")
	if end < 0 {
		return "", false
	}
	decl := string(data[5:end])
	i := strings.Index(decl, "encoding")
	if i < 0 {
		return "", false
	}
	rest := strings.TrimLeft(decl[i+len("encoding"):], " \t\r\n")
	rest, ok := strings.CutPrefix(rest, "=")
	if !ok {
		return "", false
	}
	rest = strings.TrimLeft(rest, " \t\r\n")
	if rest == "" || (rest[0] != '"' && rest[0] != '\'') {
		return "", false
	}
	j := strings.IndexByte(rest[1:], rest[0])
	if j < 0 {
		return "", false
	}
	return rest[1 : 1+j], true
}

func decodeUTF16(data []byte, bigEndian bool) (string, error) {
	if len(data)%2 != 0 {
		return "", errors.New("truncated UTF-16 input")
	}
	units := make([]uint16, len(data)/2)
	for i := range units {
		if bigEndian {
			units[i] = uint16(data[2*i])<<8 | uint16(data[2*i+1])
		} else {
			units[i] = uint16(data[2*i+1])<<8 | uint16(data[2*i])
		}
	}
	for i := 0; i < len(units); i++ {
		if utf16.IsSurrogate(rune(units[i])) {
			if units[i] >= 0xDC00 || i+1 >= len(units) || units[i+1] < 0xDC00 || units[i+1] > 0xDFFF {
				return "", errors.New("malformed UTF-16 surrogate pair")
			}
			i++
		}
	}
	return string(utf16.Decode(units)), nil
}

func decodeUCS4(data []byte, bigEndian bool) (string, error) {
	if len(data)%4 != 0 {
		return "", errors.New("truncated UCS-4 input")
	}
	var sb strings.Builder
	for i := 0; i < len(data); i += 4 {
		var r uint32
		if bigEndian {
			r = uint32(data[i])<<24 | uint32(data[i+1])<<16 | uint32(data[i+2])<<8 | uint32(data[i+3])
		} else {
			r = uint32(data[i+3])<<24 | uint32(data[i+2])<<16 | uint32(data[i+1])<<8 | uint32(data[i])
		}
		if r > utf8.MaxRune || (r >= 0xD800 && r <= 0xDFFF) {
			return "", errors.New("invalid UCS-4 character")
		}
		sb.WriteRune(rune(r))
	}
	return sb.String(), nil
}

// byteBufferEncoding mirrors org.verapdf.xmp.impl.ByteBuffer.getEncoding.
func byteBufferEncoding(b []byte) string {
	switch {
	case len(b) < 2:
		return "UTF-8"
	case b[0] == 0:
		switch {
		case len(b) < 4 || b[1] != 0:
			return "UTF-16BE"
		case b[2] == 0xFE && b[3] == 0xFF:
			return "UTF-32BE"
		}
		return "UTF-32"
	case b[0] < 0x80:
		switch {
		case b[1] != 0:
			return "UTF-8"
		case len(b) < 4 || b[2] != 0:
			return "UTF-16LE"
		}
		return "UTF-32LE"
	case b[0] == 0xEF:
		return "UTF-8"
	case b[0] == 0xFE, len(b) < 4 || b[2] != 0:
		return "UTF-16"
	}
	return "UTF-32"
}

// latin1Convert mirrors org.verapdf.xmp.impl.Latin1Converter.convert for
// UTF-8 input: bytes that do not form UTF-8 sequences are read as
// Cp1252.
func latin1Convert(b []byte) []byte {
	out := make([]byte, 0, len(b)+len(b)/3)
	var ahead []byte
	expected := 0
	inSeq := false
	for i := 0; i < len(b); i++ {
		c := b[i]
		if !inSeq {
			switch {
			case c < 0x7F:
				out = append(out, c)
			case c >= 0xC0:
				expected = -1
				for t := int(c); expected < 8 && t&0x80 == 0x80; t <<= 1 {
					expected++
				}
				ahead = append(ahead[:0], c)
				inSeq = true
			default:
				out = cp1252ToUTF8(out, c)
			}
			continue
		}
		if expected > 0 && c&0xC0 == 0x80 {
			ahead = append(ahead, c)
			expected--
			if expected == 0 {
				out = append(out, ahead...)
				ahead = ahead[:0]
				inSeq = false
			}
			continue
		}
		out = cp1252ToUTF8(out, ahead[0])
		i -= len(ahead)
		ahead = ahead[:0]
		inSeq = false
	}
	if inSeq {
		for _, c := range ahead {
			out = cp1252ToUTF8(out, c)
		}
	}
	return out
}

func cp1252ToUTF8(out []byte, c byte) []byte {
	switch {
	case c < 0x80:
		return append(out, c)
	case c == 0x81, c == 0x8D, c == 0x8F, c == 0x90, c == 0x9D:
		return append(out, ' ')
	}
	return utf8.AppendRune(out, cp1252Rune(c))
}

// javaDecode decodes data like java.io.InputStreamReader, replacing
// malformed input with U+FFFD. Only the UTF-16 and UTF-32 decoders
// without explicit byte order remove a byte order mark.
func javaDecode(data []byte, enc string) string {
	var sb strings.Builder
	switch enc {
	case "UTF-8":
		for len(data) > 0 {
			r, n := utf8.DecodeRune(data)
			sb.WriteRune(r)
			data = data[n:]
		}
	case "UTF-16", "UTF-16BE", "UTF-16LE":
		big := enc != "UTF-16LE"
		if enc == "UTF-16" && len(data) >= 2 {
			switch {
			case data[0] == 0xFE && data[1] == 0xFF:
				data = data[2:]
			case data[0] == 0xFF && data[1] == 0xFE:
				big = false
				data = data[2:]
			}
		}
		units := make([]uint16, 0, len(data)/2)
		for i := 0; i+1 < len(data); i += 2 {
			if big {
				units = append(units, uint16(data[i])<<8|uint16(data[i+1]))
			} else {
				units = append(units, uint16(data[i+1])<<8|uint16(data[i]))
			}
		}
		for _, r := range utf16.Decode(units) {
			sb.WriteRune(r)
		}
		if len(data)%2 != 0 {
			sb.WriteRune(utf8.RuneError)
		}
	default: // UTF-32 variants
		big := enc != "UTF-32LE"
		if enc == "UTF-32" && len(data) >= 4 {
			switch {
			case hasBytes(data, 0, 0, 0xFE, 0xFF):
				data = data[4:]
			case hasBytes(data, 0xFF, 0xFE, 0, 0):
				big = false
				data = data[4:]
			}
		}
		for i := 0; i+3 < len(data); i += 4 {
			var r uint32
			if big {
				r = uint32(data[i])<<24 | uint32(data[i+1])<<16 | uint32(data[i+2])<<8 | uint32(data[i+3])
			} else {
				r = uint32(data[i+3])<<24 | uint32(data[i+2])<<16 | uint32(data[i+1])<<8 | uint32(data[i])
			}
			if r > utf8.MaxRune || (r >= 0xD800 && r <= 0xDFFF) {
				r = utf8.RuneError
			}
			sb.WriteRune(rune(r))
		}
		if len(data)%4 != 0 {
			sb.WriteRune(utf8.RuneError)
		}
	}
	return sb.String()
}

// isJavaControl mirrors org.verapdf.xmp.impl.Utils.isControlChar.
func isJavaControl(c rune) bool {
	return (c <= 0x1F || c == 0x7F) && c != 0x09 && c != 0x0A && c != 0x0D
}

// fixASCIIControls mirrors org.verapdf.xmp.impl.FixASCIIControlsReader:
// control characters and numeric character references to control
// characters (as Java chars) become spaces.
func fixASCIIControls(s string) string {
	const (
		stStart = iota
		stAmp
		stHash
		stHex
		stDig
		stError
	)
	in := []rune(s)
	out := make([]rune, 0, len(in))
	state := stStart
	control, digits := 0, 0
	var ahead []rune
	process := func(ch rune) rune {
		switch state {
		case stStart:
			if ch == '&' {
				state = stAmp
			}
		case stAmp:
			if ch == '#' {
				state = stHash
			} else {
				state = stError
			}
		case stHash:
			switch {
			case ch == 'x':
				control, digits, state = 0, 0, stHex
			case '0' <= ch && ch <= '9':
				control, digits, state = int(ch-'0'), 1, stDig
			default:
				state = stError
			}
		case stDig:
			switch {
			case '0' <= ch && ch <= '9':
				control = control*10 + int(ch-'0')
				digits++
				if digits > 5 {
					state = stError
				}
			case ch == ';' && isJavaControl(rune(uint16(control))):
				state = stStart
				return rune(uint16(control))
			default:
				state = stError
			}
		case stHex:
			switch {
			case '0' <= ch && ch <= '9', 'a' <= ch && ch <= 'f', 'A' <= ch && ch <= 'F':
				v := int(ch - '0')
				if ch >= 'a' {
					v = int(ch-'a') + 10
				} else if ch >= 'A' {
					v = int(ch-'A') + 10
				}
				control = control*16 + v
				digits++
				if digits > 4 {
					state = stError
				}
			case ch == ';' && isJavaControl(rune(uint16(control))):
				state = stStart
				return rune(uint16(control))
			default:
				state = stError
			}
		case stError:
			state = stStart
		}
		return ch
	}
	// pending holds characters pushed back after an aborted reference;
	// they are read again before the rest of the input.
	var pending []rune
	i := 0
	next := func() (rune, bool) {
		if len(pending) > 0 {
			c := pending[0]
			pending = pending[1:]
			return c, true
		}
		if i < len(in) {
			i++
			return in[i-1], true
		}
		return 0, false
	}
	for {
		ch, ok := next()
		if !ok {
			if len(ahead) == 0 {
				break
			}
			// the input ends within a reference
			pending = append(slices.Clone(ahead), pending...)
			ahead = ahead[:0]
			state = stError
			continue
		}
		c := process(ch)
		switch state {
		case stStart:
			if isJavaControl(c) {
				c = ' '
			}
			out = append(out, c)
			ahead = ahead[:0]
		case stError:
			pending = append(append(slices.Clone(ahead), ch), pending...)
			ahead = ahead[:0]
		default:
			ahead = append(ahead, ch)
		}
	}
	return string(out)
}

// xmlParser is a namespace aware, non-validating XML 1.0 parser following
// the well-formedness checks of Xerces with DOCTYPE declarations
// disallowed.
type xmlParser struct {
	s     string
	i     int
	xml11 bool
	// ns is the stack of namespace bindings in scope.
	ns    []nsBinding
	depth int
}

type nsBinding struct{ prefix, uri string }

type xmlError struct {
	line int
	msg  string
}

func (e *xmlError) Error() string {
	return fmt.Sprintf("XML parsing failure at line %d: %s", e.line, e.msg)
}

func (p *xmlParser) fail(format string, args ...any) error {
	return &xmlError{line: 1 + strings.Count(p.s[:min(p.i, len(p.s))], "\n"), msg: fmt.Sprintf(format, args...)}
}

// parseXMLText parses a decoded document. The declared encoding is not
// considered, and a byte order mark left in s is content, as for the
// character stream the toolkit passes to Xerces in its fallback.
func parseXMLText(s string) ([]*xmlNode, error) {
	p := &xmlParser{s: s}
	if err := p.xmlDecl(); err != nil {
		return nil, err
	}
	p.s = normalizeLineEnds(p.s, p.i, p.xml11)
	var doc []*xmlNode
	seenRoot := false
	for {
		p.skipSpace()
		if p.i >= len(p.s) {
			break
		}
		switch {
		case strings.HasPrefix(p.s[p.i:], "<!--"):
			if err := p.comment(); err != nil {
				return nil, err
			}
		case strings.HasPrefix(p.s[p.i:], "<?"):
			pi, err := p.pi()
			if err != nil {
				return nil, err
			}
			doc = append(doc, pi)
		case strings.HasPrefix(p.s[p.i:], "<!DOCTYPE"):
			return nil, p.fail("DOCTYPE is disallowed")
		case !seenRoot && strings.HasPrefix(p.s[p.i:], "<") && !strings.HasPrefix(p.s[p.i:], "<!"):
			e, err := p.element()
			if err != nil {
				return nil, err
			}
			doc = append(doc, e)
			seenRoot = true
		case seenRoot:
			return nil, p.fail("content is not allowed in trailing section")
		default:
			return nil, p.fail("content is not allowed in prolog")
		}
	}
	if !seenRoot {
		return nil, p.fail("premature end of file")
	}
	return doc, nil
}

// normalizeLineEnds normalizes line ends from position from on.
func normalizeLineEnds(s string, from int, xml11 bool) string {
	if !strings.ContainsRune(s[from:], '\r') && (!xml11 || !strings.ContainsAny(s[from:], "\u0085 ")) {
		return s
	}
	var sb strings.Builder
	sb.WriteString(s[:from])
	rest := s[from:]
	for i := 0; i < len(rest); {
		r, n := utf8.DecodeRuneInString(rest[i:])
		switch {
		case r == '\r':
			sb.WriteByte('\n')
			if i+1 < len(rest) && rest[i+1] == '\n' {
				n = 2
			} else if xml11 && strings.HasPrefix(rest[i+1:], "\u0085") {
				n = 1 + len("\u0085")
			}
		case xml11 && (r == 0x85 || r == 0x2028):
			sb.WriteByte('\n')
		default:
			sb.WriteString(rest[i : i+n])
		}
		i += n
	}
	return sb.String()
}

func isXMLSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

func (p *xmlParser) skipSpace() bool {
	start := p.i
	for p.i < len(p.s) && isXMLSpace(p.s[p.i]) {
		p.i++
	}
	return p.i > start
}

// xmlDecl parses an optional XML declaration at the start of the input.
func (p *xmlParser) xmlDecl() error {
	if !strings.HasPrefix(p.s, "<?xml") || len(p.s) < 6 || !(isXMLSpace(p.s[5]) || strings.HasPrefix(p.s[5:], "?>")) {
		return nil
	}
	p.i = 5
	attr := func(name string, required bool) (string, bool, error) {
		save := p.i
		sp := p.skipSpace()
		if !strings.HasPrefix(p.s[p.i:], name) {
			p.i = save
			if required {
				return "", false, p.fail("the version is required in the XML declaration")
			}
			return "", false, nil
		}
		if !sp {
			return "", false, p.fail("white space is required before %s in the XML declaration", name)
		}
		p.i += len(name)
		p.skipSpace()
		if p.i >= len(p.s) || p.s[p.i] != '=' {
			return "", false, p.fail("'=' expected after %s", name)
		}
		p.i++
		p.skipSpace()
		if p.i >= len(p.s) || (p.s[p.i] != '"' && p.s[p.i] != '\'') {
			return "", false, p.fail("quoted value expected for %s", name)
		}
		q := p.s[p.i]
		end := strings.IndexByte(p.s[p.i+1:], q)
		if end < 0 {
			return "", false, p.fail("unterminated %s value", name)
		}
		v := p.s[p.i+1 : p.i+1+end]
		p.i += end + 2
		return v, true, nil
	}
	version, _, err := attr("version", true)
	if err != nil {
		return err
	}
	switch version {
	case "1.0":
	case "1.1":
		p.xml11 = true
	default:
		return p.fail("XML version %q is not supported", version)
	}
	enc, ok, err := attr("encoding", false)
	if err != nil {
		return err
	}
	if ok && !isEncName(enc) {
		return p.fail("invalid encoding name %q", enc)
	}
	sa, ok, err := attr("standalone", false)
	if err != nil {
		return err
	}
	if ok && sa != "yes" && sa != "no" {
		return p.fail("standalone must be yes or no")
	}
	p.skipSpace()
	if !strings.HasPrefix(p.s[p.i:], "?>") {
		return p.fail("the XML declaration must end with ?>")
	}
	p.i += 2
	return nil
}

func isEncName(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		alpha := c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z'
		if i == 0 && !alpha {
			return false
		}
		if !alpha && !(c >= '0' && c <= '9') && c != '.' && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

func isXMLChar(r rune, xml11 bool) bool {
	switch {
	case r == 0x9 || r == 0xA || r == 0xD:
		return true
	case r < 0x20:
		return false
	case xml11 && r >= 0x7F && r <= 0x9F && r != 0x85:
		return false
	case r <= 0xD7FF:
		return true
	case r >= 0xE000 && r <= 0xFFFD:
		return true
	}
	return r >= 0x10000 && r <= 0x10FFFF
}

// isNameStart and isNameChar are the name characters of XML 1.0 (5th
// edition) and XML 1.1, which Xerces uses for XML 1.1 documents and the
// XMP toolkit for prefixes.
func isNameStart(r rune) bool {
	switch {
	case r == ':' || r == '_' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z':
		return true
	case r < 0xC0:
		return false
	}
	return r <= 0xD6 || r >= 0xD8 && r <= 0xF6 || r >= 0xF8 && r <= 0x2FF || r >= 0x370 && r <= 0x37D ||
		r >= 0x37F && r <= 0x1FFF || r >= 0x200C && r <= 0x200D || r >= 0x2070 && r <= 0x218F ||
		r >= 0x2C00 && r <= 0x2FEF || r >= 0x3001 && r <= 0xD7FF || r >= 0xF900 && r <= 0xFDCF ||
		r >= 0xFDF0 && r <= 0xFFFD || r >= 0x10000 && r <= 0xEFFFF
}

func isNameChar(r rune) bool {
	return isNameStart(r) || r == '-' || r == '.' || r >= '0' && r <= '9' || r == 0xB7 ||
		r >= 0x300 && r <= 0x36F || r >= 0x203F && r <= 0x2040
}

// nameStart and nameChar are the name characters of the document's XML
// version as Xerces checks them (XMLChar, XML11Char).
func (p *xmlParser) nameStart(r rune) bool {
	if p.xml11 {
		return isNameStart(r)
	}
	return isXML4NameStart(r)
}

func (p *xmlParser) nameChar(r rune) bool {
	if p.xml11 {
		return isNameChar(r)
	}
	return isXML4NameChar(r)
}

// name scans an XML Name.
func (p *xmlParser) name() (string, error) {
	start := p.i
	for p.i < len(p.s) {
		r, n := utf8.DecodeRuneInString(p.s[p.i:])
		if p.i == start && !p.nameStart(r) || p.i > start && !p.nameChar(r) {
			break
		}
		p.i += n
	}
	if p.i == start {
		return "", p.fail("a name is expected")
	}
	return p.s[start:p.i], nil
}

// splitQName splits a qualified name; ok is false if it is not a valid
// QName of the namespaces recommendation.
func (p *xmlParser) splitQName(q string) (prefix, local string, ok bool) {
	i := strings.IndexByte(q, ':')
	if i < 0 {
		return "", q, true
	}
	prefix, local = q[:i], q[i+1:]
	if prefix == "" || local == "" || strings.IndexByte(local, ':') >= 0 {
		return "", "", false
	}
	r, _ := utf8.DecodeRuneInString(local)
	return prefix, local, p.nameStart(r)
}

func (p *xmlParser) comment() error {
	p.i += len("<!--")
	end := strings.Index(p.s[p.i:], "--")
	if end < 0 {
		return p.fail("unterminated comment")
	}
	body := p.s[p.i : p.i+end]
	if !strings.HasPrefix(p.s[p.i+end:], "-->") {
		return p.fail("'--' is not permitted in comments")
	}
	if err := p.checkChars(body); err != nil {
		return err
	}
	p.i += end + 3
	return nil
}

func (p *xmlParser) checkChars(s string) error {
	for _, r := range s {
		if !isXMLChar(r, p.xml11) {
			return p.fail("invalid XML character U+%04X", r)
		}
	}
	return nil
}

func (p *xmlParser) pi() (*xmlNode, error) {
	p.i += 2
	target, err := p.name()
	if err != nil {
		return nil, err
	}
	if strings.EqualFold(target, "xml") {
		return nil, p.fail("the processing instruction target %q is reserved", target)
	}
	if strings.IndexByte(target, ':') >= 0 {
		return nil, p.fail("colons are not allowed in processing instruction targets")
	}
	if strings.HasPrefix(p.s[p.i:], "?>") {
		p.i += 2
		return &xmlNode{kind: xmlPI, local: target}, nil
	}
	if !p.skipSpace() {
		return nil, p.fail("white space is required after the processing instruction target")
	}
	end := strings.Index(p.s[p.i:], "?>")
	if end < 0 {
		return nil, p.fail("unterminated processing instruction")
	}
	data := p.s[p.i : p.i+end]
	if err := p.checkChars(data); err != nil {
		return nil, err
	}
	p.i += end + 2
	return &xmlNode{kind: xmlPI, local: target, data: data}, nil
}

func (p *xmlParser) lookup(prefix string) (string, bool) {
	for i := len(p.ns) - 1; i >= 0; i-- {
		if p.ns[i].prefix == prefix {
			return p.ns[i].uri, p.ns[i].uri != "" || prefix == ""
		}
	}
	switch prefix {
	case "xml":
		return nsXML, true
	case "":
		return "", true
	}
	return "", false
}

type rawAttr struct{ qname, value string }

// element parses an element starting at '<'.
func (p *xmlParser) element() (*xmlNode, error) {
	p.depth++
	defer func() { p.depth-- }()
	if p.depth > maxXMLDepth {
		return nil, p.fail("elements nested deeper than %d levels", maxXMLDepth)
	}
	p.i++
	qname, err := p.name()
	if err != nil {
		return nil, err
	}
	var raw []rawAttr
	empty := false
	for {
		sp := p.skipSpace()
		if p.i >= len(p.s) {
			return nil, p.fail("unexpected end of input in the start tag of %s", qname)
		}
		if strings.HasPrefix(p.s[p.i:], "/>") {
			p.i += 2
			empty = true
			break
		}
		if p.s[p.i] == '>' {
			p.i++
			break
		}
		if !sp {
			return nil, p.fail("white space is required between attributes of %s", qname)
		}
		an, err := p.name()
		if err != nil {
			return nil, err
		}
		p.skipSpace()
		if p.i >= len(p.s) || p.s[p.i] != '=' {
			return nil, p.fail("'=' expected after attribute %s", an)
		}
		p.i++
		p.skipSpace()
		v, err := p.attValue()
		if err != nil {
			return nil, err
		}
		for _, a := range raw {
			if a.qname == an {
				return nil, p.fail("attribute %s of %s is not unique", an, qname)
			}
		}
		raw = append(raw, rawAttr{an, v})
	}
	mark := len(p.ns)
	defer func() { p.ns = p.ns[:mark] }()
	var attrs []*xmlAttr
	for _, a := range raw {
		switch {
		case a.qname == "xmlns":
			if a.value == nsXML || a.value == nsXMLNS {
				return nil, p.fail("the namespace %q cannot be the default namespace", a.value)
			}
			p.ns = append(p.ns, nsBinding{"", a.value})
		case strings.HasPrefix(a.qname, "xmlns:"):
			_, local, ok := p.splitQName(a.qname)
			if !ok {
				return nil, p.fail("invalid namespace declaration %s", a.qname)
			}
			switch {
			case local == "xmlns":
				return nil, p.fail("the prefix xmlns cannot be declared")
			case local == "xml" && a.value != nsXML, local != "xml" && a.value == nsXML:
				return nil, p.fail("the prefix xml must be bound to its namespace only")
			case a.value == nsXMLNS:
				return nil, p.fail("the xmlns namespace cannot be bound")
			case a.value == "" && !p.xml11:
				return nil, p.fail("the namespace of prefix %s is empty", local)
			}
			p.ns = append(p.ns, nsBinding{local, a.value})
		default:
			pfx, local, ok := p.splitQName(a.qname)
			if !ok {
				return nil, p.fail("invalid attribute name %s", a.qname)
			}
			attrs = append(attrs, &xmlAttr{prefix: pfx, local: local, qname: a.qname, value: a.value})
		}
	}
	pfx, local, ok := p.splitQName(qname)
	if !ok || pfx == "xmlns" {
		return nil, p.fail("invalid element name %s", qname)
	}
	ns, bound := p.lookup(pfx)
	if !bound {
		return nil, p.fail("the prefix %q of element %s is not bound", pfx, qname)
	}
	e := &xmlNode{kind: xmlElement, ns: ns, local: local, prefix: pfx, qname: qname}
	for _, a := range attrs {
		if a.prefix != "" {
			if a.ns, bound = p.lookup(a.prefix); !bound {
				return nil, p.fail("the prefix %q of attribute %s is not bound", a.prefix, a.qname)
			}
		}
	}
	for i, a := range attrs {
		for _, b := range attrs[:i] {
			if a.ns != "" && a.ns == b.ns && a.local == b.local {
				return nil, p.fail("attribute %s of %s is not unique", a.qname, qname)
			}
		}
	}
	slices.SortStableFunc(attrs, func(a, b *xmlAttr) int { return compareUTF16(a.qname, b.qname) })
	e.attrs = attrs
	if empty {
		return e, nil
	}
	if err := p.content(e); err != nil {
		return nil, err
	}
	return e, nil
}

// compareUTF16 compares strings like java.lang.String.compareTo.
func compareUTF16(a, b string) int {
	if a == b {
		return 0
	}
	ua, ub := utf16.Encode([]rune(a)), utf16.Encode([]rune(b))
	return slices.Compare(ua, ub)
}

// attValue scans a quoted attribute value and normalizes it.
func (p *xmlParser) attValue() (string, error) {
	if p.i >= len(p.s) || (p.s[p.i] != '"' && p.s[p.i] != '\'') {
		return "", p.fail("quoted attribute value expected")
	}
	q := p.s[p.i]
	p.i++
	var sb strings.Builder
	for {
		if p.i >= len(p.s) {
			return "", p.fail("unterminated attribute value")
		}
		c := p.s[p.i]
		switch {
		case c == q:
			p.i++
			return sb.String(), nil
		case c == '<':
			return "", p.fail("'<' is not allowed in attribute values")
		case c == '&':
			r, err := p.reference()
			if err != nil {
				return "", err
			}
			sb.WriteRune(r)
		case c == '\t' || c == '\n' || c == '\r':
			sb.WriteByte(' ')
			p.i++
		default:
			r, n := utf8.DecodeRuneInString(p.s[p.i:])
			if !isXMLChar(r, p.xml11) {
				return "", p.fail("invalid XML character U+%04X in an attribute value", r)
			}
			sb.WriteString(p.s[p.i : p.i+n])
			p.i += n
		}
	}
}

// reference scans an entity or character reference starting at '&'.
func (p *xmlParser) reference() (rune, error) {
	end := strings.IndexByte(p.s[p.i:], ';')
	if end < 0 {
		return 0, p.fail("unterminated reference")
	}
	ref := p.s[p.i+1 : p.i+end]
	p.i += end + 1
	if num, ok := strings.CutPrefix(ref, "#"); ok {
		base := 10
		if h, ok := strings.CutPrefix(num, "x"); ok {
			base, num = 16, h
		}
		if num == "" {
			return 0, p.fail("invalid character reference &%s;", ref)
		}
		v := 0
		for _, c := range num {
			d := -1
			switch {
			case c >= '0' && c <= '9':
				d = int(c - '0')
			case base == 16 && c >= 'a' && c <= 'f':
				d = int(c-'a') + 10
			case base == 16 && c >= 'A' && c <= 'F':
				d = int(c-'A') + 10
			}
			if d < 0 {
				return 0, p.fail("invalid character reference &%s;", ref)
			}
			if v = v*base + d; v > 0x10FFFF {
				return 0, p.fail("invalid character reference &%s;", ref)
			}
		}
		r := rune(v)
		if !isXMLChar(r, p.xml11) && !(p.xml11 && r >= 1 && r <= 0x9F) {
			return 0, p.fail("character reference &%s; is not a legal XML character", ref)
		}
		return r, nil
	}
	switch ref {
	case "lt":
		return '<', nil
	case "gt":
		return '>', nil
	case "amp":
		return '&', nil
	case "apos":
		return '\'', nil
	case "quot":
		return '"', nil
	}
	return 0, p.fail("the entity %q was referenced, but not declared", ref)
}

// content parses the content of e up to and including its end tag.
func (p *xmlParser) content(e *xmlNode) error {
	var text strings.Builder
	flush := func() {
		if text.Len() > 0 {
			e.children = append(e.children, &xmlNode{kind: xmlText, data: text.String()})
			text.Reset()
		}
	}
	for {
		if p.i >= len(p.s) {
			return p.fail("element %s is not closed", e.qname)
		}
		rest := p.s[p.i:]
		switch {
		case strings.HasPrefix(rest, "</"):
			flush()
			p.i += 2
			n, err := p.name()
			if err != nil {
				return err
			}
			if n != e.qname {
				return p.fail("element %s is closed by </%s>", e.qname, n)
			}
			p.skipSpace()
			if p.i >= len(p.s) || p.s[p.i] != '>' {
				return p.fail("'>' expected in the end tag of %s", e.qname)
			}
			p.i++
			return nil
		case strings.HasPrefix(rest, "<!--"):
			// comments are dropped; the text around them is merged
			if err := p.comment(); err != nil {
				return err
			}
		case strings.HasPrefix(rest, "<![CDATA["):
			flush()
			end := strings.Index(rest, "]]>")
			if end < 0 {
				return p.fail("unterminated CDATA section")
			}
			data := rest[len("<![CDATA["):end]
			if err := p.checkChars(data); err != nil {
				return err
			}
			e.children = append(e.children, &xmlNode{kind: xmlCDATA, data: data})
			p.i += end + 3
		case strings.HasPrefix(rest, "<?"):
			flush()
			pi, err := p.pi()
			if err != nil {
				return err
			}
			e.children = append(e.children, pi)
		case strings.HasPrefix(rest, "<!"):
			return p.fail("markup declarations are not allowed in content")
		case rest[0] == '<':
			flush()
			c, err := p.element()
			if err != nil {
				return err
			}
			e.children = append(e.children, c)
		case rest[0] == '&':
			r, err := p.reference()
			if err != nil {
				return err
			}
			text.WriteRune(r)
		default:
			end := strings.IndexAny(rest, "<&")
			if end < 0 {
				end = len(rest)
			}
			chunk := rest[:end]
			if strings.Contains(chunk, "]]>") {
				return p.fail("the character sequence ']]>' must not appear in content")
			}
			if err := p.checkChars(chunk); err != nil {
				return err
			}
			text.WriteString(chunk)
			p.i += end
		}
	}
}
