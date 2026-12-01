package dom

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// utf16Marker is the label charsetReader accepts for input that toUTF8
// already converted from UTF-16.
const utf16Marker = "\x00utf16"

// toUTF8 detects UTF-16 input (by byte order mark or by the first bytes of
// an XML declaration) and converts it to UTF-8. A UTF-8 byte order mark is
// removed. Other single byte encodings are handled by charsetReader once
// the XML declaration names them.
func toUTF8(data []byte) ([]byte, error) {
	switch {
	case bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF}):
		return data[3:], nil
	case bytes.HasPrefix(data, []byte{0xFF, 0xFE}):
		return utf16ToUTF8(data[2:], false)
	case bytes.HasPrefix(data, []byte{0xFE, 0xFF}):
		return utf16ToUTF8(data[2:], true)
	case bytes.HasPrefix(data, []byte{'<', 0, '?', 0}):
		return utf16ToUTF8(data, false)
	case bytes.HasPrefix(data, []byte{0, '<', 0, '?'}):
		return utf16ToUTF8(data, true)
	}
	return data, nil
}

func utf16ToUTF8(data []byte, bigEndian bool) ([]byte, error) {
	if len(data)%2 != 0 {
		return nil, &SyntaxError{Msg: "UTF-16 input with an odd number of bytes"}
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
		u := units[i]
		switch {
		case utf16.IsSurrogate(rune(u)):
			if u >= 0xDC00 || i+1 >= len(units) || units[i+1] < 0xDC00 || units[i+1] > 0xDFFF {
				return nil, &SyntaxError{Msg: "malformed UTF-16 surrogate pair"}
			}
			i++
		}
	}
	runes := utf16.Decode(units)
	var sb strings.Builder
	sb.Grow(len(runes))
	for _, r := range runes {
		sb.WriteRune(r)
	}
	out := []byte(sb.String())
	// Mark the declaration so that charsetReader accepts it as converted.
	return markUTF16Declaration(out), nil
}

// markUTF16Declaration rewrites the encoding pseudo attribute of a leading
// XML declaration to utf16Marker so that the decoder does not convert the
// already converted input again.
func markUTF16Declaration(b []byte) []byte {
	if !bytes.HasPrefix(b, []byte("<?xml")) {
		return b
	}
	end := bytes.Index(b, []byte("?>"))
	if end < 0 {
		return b
	}
	decl := string(b[:end])
	i := strings.Index(decl, "encoding")
	if i < 0 {
		return b
	}
	rest := decl[i+len("encoding"):]
	j := strings.IndexAny(rest, `"'`)
	if j < 0 {
		return b
	}
	q := rest[j]
	k := strings.IndexByte(rest[j+1:], q)
	if k < 0 {
		return b
	}
	label := rest[j+1 : j+1+k]
	if !strings.HasPrefix(strings.ToLower(label), "utf-16") {
		return b // contradiction; let charsetReader refuse it
	}
	start := i + len("encoding") + j + 1
	out := make([]byte, 0, len(b)+8)
	out = append(out, b[:start]...)
	out = append(out, utf16Marker...)
	out = append(out, b[start+k:]...)
	return out
}

// charsetReader converts the single byte encodings commonly found in
// invoices to UTF-8.
func charsetReader(label string, input io.Reader) (io.Reader, error) {
	if label == utf16Marker {
		return input, nil
	}
	var table *[256]rune
	switch strings.ToLower(label) {
	case "us-ascii", "ascii":
		return &asciiReader{r: bufio.NewReader(input)}, nil
	case "iso-8859-1", "iso8859-1", "latin1", "l1", "iso_8859-1", "cp819", "ibm819":
		table = &latin1
	case "iso-8859-15", "iso8859-15", "latin-9", "latin9":
		table = &latin9
	case "windows-1252", "cp1252":
		table = &cp1252
	default:
		return nil, fmt.Errorf("encoding %q: %w", label, ErrUnsupported)
	}
	return &tableReader{r: bufio.NewReader(input), table: table}, nil
}

type tableReader struct {
	r     *bufio.Reader
	table *[256]rune
	buf   []byte
}

func (t *tableReader) Read(p []byte) (int, error) {
	for len(t.buf) < len(p) {
		c, err := t.r.ReadByte()
		if err != nil {
			if len(t.buf) == 0 {
				return 0, err
			}
			break
		}
		r := t.table[c]
		if r == utf8.RuneError {
			return 0, &SyntaxError{Msg: fmt.Sprintf("byte 0x%02X is not defined in the declared encoding", c)}
		}
		t.buf = utf8.AppendRune(t.buf, r)
	}
	n := copy(p, t.buf)
	t.buf = t.buf[n:]
	return n, nil
}

type asciiReader struct{ r *bufio.Reader }

func (a *asciiReader) Read(p []byte) (int, error) {
	n, err := a.r.Read(p)
	for _, c := range p[:n] {
		if c >= 0x80 {
			return 0, &SyntaxError{Msg: fmt.Sprintf("byte 0x%02X is not US-ASCII", c)}
		}
	}
	return n, err
}

var latin1, latin9, cp1252 [256]rune

func init() {
	for i := range 256 {
		latin1[i] = rune(i)
	}
	latin9 = latin1
	for b, r := range map[byte]rune{0xA4: 0x20AC, 0xA6: 0x0160, 0xA8: 0x0161, 0xB4: 0x017D, 0xB8: 0x017E, 0xBC: 0x0152, 0xBD: 0x0153, 0xBE: 0x0178} {
		latin9[b] = r
	}
	cp1252 = latin1
	high := [32]rune{
		0x20AC, utf8.RuneError, 0x201A, 0x0192, 0x201E, 0x2026, 0x2020, 0x2021, 0x02C6, 0x2030, 0x0160, 0x2039, 0x0152, utf8.RuneError, 0x017D, utf8.RuneError,
		utf8.RuneError, 0x2018, 0x2019, 0x201C, 0x201D, 0x2022, 0x2013, 0x2014, 0x02DC, 0x2122, 0x0161, 0x203A, 0x0153, utf8.RuneError, 0x017E, 0x0178,
	}
	for i, r := range high {
		cp1252[0x80+i] = r
	}
}
