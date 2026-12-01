package pdfa

import (
	"math"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/worldiety/einvoice-validator/internal/pdf"
)

var headerRE = regexp.MustCompile(`^%PDF-1\.[0-7]$`)

// checkFileStructure checks the header, trailer and cross-reference
// layout (6.1.2, 6.1.3, 6.1.4, 6.1.13-7).
func (c *checker) checkFileStructure() {
	h := c.doc.Header()
	if h.Offset != 0 || !headerRE.MatchString(h.Line) {
		c.fail("6.1.2-1", "file header", "header %q at offset %d", h.Line, h.Offset)
	}
	ok := len(h.Comment) >= 4
	for _, b := range h.Comment {
		if b <= 127 {
			ok = false
		}
	}
	if !ok {
		c.fail("6.1.2-2", "file header", "binary comment bytes %v", h.Comment)
	}
	trailer := c.doc.Trailer()
	if secs := c.doc.XRefSections(); len(secs) > 0 {
		trailer = secs[0].Trailer
	}
	if !nonEmptyID(c.resolve(trailer.Get("ID"))) {
		c.fail("6.1.3-1", "trailer", "missing or empty ID")
	}
	if c.doc.Encrypted() {
		c.fail("6.1.3-2", "trailer", "")
	}
	switch n := c.doc.PostEOFBytes(); {
	case n < 0:
		c.fail("6.1.3-3", "end of file", "no %%EOF marker")
	case n > 0:
		c.fail("6.1.3-3", "end of file", "%d bytes after the last %%EOF marker", n)
	}
	for _, s := range c.doc.XRefSections() {
		if !s.Stream && !s.KeywordEOL {
			c.fail("6.1.4-2", locOffset(s.Offset), "")
		}
	}
	if n := len(c.doc.ObjectNumbers()); n > maxIndirectObjects {
		c.fail("6.1.13-7", "file", "%d indirect objects", n)
	}
}

// maxIndirectObjects is the limit of 6.1.13-7; a variable for tests.
var maxIndirectObjects = 8388607

func locOffset(off int64) string {
	return "offset " + itoa(int(off))
}

func nonEmptyID(o pdf.Object) bool {
	a, ok := o.(pdf.Array)
	if !ok || len(a) == 0 {
		return false
	}
	for _, e := range a {
		if s, ok := e.(pdf.String); ok && len(s.Value) > 0 {
			return true
		}
	}
	return false
}

// allowedFilters are the standard filters of ISO 32000-1, Table 6, without
// LZWDecode and Crypt.
var allowedFilters = map[pdf.Name]bool{
	"ASCIIHexDecode": true, "ASCII85Decode": true, "FlateDecode": true, "RunLengthDecode": true,
	"CCITTFaxDecode": true, "JBIG2Decode": true, "DCTDecode": true, "JPXDecode": true,
}

// checkObjects checks the syntax facts of all indirect objects (6.1.6,
// 6.1.7, 6.1.8, 6.1.9, 6.1.13).
func (c *checker) checkObjects() {
	for ind := range c.doc.Objects() {
		l := ind.Ref.String()
		if ind.ObjectStream == 0 && !ind.SpacingCompliant {
			c.fail("6.1.9-1", l, "")
		}
		c.walkSyntax(ind.Object, l, 0)
		if s, ok := ind.Object.(*pdf.Stream); ok {
			c.checkStreamSyntax(s, l)
		}
	}
	c.walkSyntax(c.doc.Trailer(), "trailer", 0)
}

func (c *checker) checkStreamSyntax(s *pdf.Stream, l string) {
	if s.Length != s.RealLength {
		if s.Length < 0 {
			c.fail("6.1.7.1-1", l, "Length is missing, the stream has %d bytes", s.RealLength)
		} else {
			c.fail("6.1.7.1-1", l, "Length is %d, the stream has %d bytes", s.Length, s.RealLength)
		}
	}
	if !s.KeywordEOL || !s.EndKeywordEOL {
		c.fail("6.1.7.1-2", l, "")
	}
	for _, k := range []pdf.Name{"F", "FFilter", "FDecodeParms"} {
		if s.Dict.Has(k) {
			c.fail("6.1.7.1-3", l, "key %s", k)
		}
	}
	names, params := pdf.Filters(s.Dict, "Filter", "DecodeParms", c.resolve)
	for i, n := range names {
		if allowedFilters[n] {
			continue
		}
		if n == "Crypt" && params[i] != nil && c.name(params[i].Get("Name")) == "Identity" {
			continue
		}
		c.fail("6.1.7.2-1", l, "filter %s", n)
	}
}

// walkSyntax checks the direct objects nested in o.
func (c *checker) walkSyntax(o pdf.Object, l string, depth int) {
	if depth > 512 {
		return
	}
	switch v := o.(type) {
	case pdf.Integer:
		if v > math.MaxInt32 || v < math.MinInt32 {
			c.fail("6.1.13-1", l, "integer %d", int64(v))
		}
	case pdf.Real:
		f := math.Abs(float64(v))
		if f > 3.403e38 {
			c.fail("6.1.13-2", l, "real %g", float64(v))
		}
		if f != 0 && f < 1.175e-38 {
			c.fail("6.1.13-5", l, "real %g", float64(v))
		}
	case pdf.String:
		c.checkString(v, l)
	case pdf.Name:
		c.checkName(v, l)
	case pdf.Array:
		if len(v) >= 2 {
			switch v[0] {
			case pdf.Name("Separation"):
				if n, ok := v[1].(pdf.Name); ok {
					c.checkUnicodeName(n, l, "colourant")
				}
			case pdf.Name("DeviceN"):
				if names, ok := c.resolve(v[1]).(pdf.Array); ok {
					for _, e := range names {
						if n, ok := e.(pdf.Name); ok {
							c.checkUnicodeName(n, l, "colourant")
						}
					}
				}
			}
		}
		for _, e := range v {
			c.walkSyntax(e, l, depth+1)
		}
	case pdf.Dict:
		c.walkDictSyntax(v, l, depth)
	case *pdf.Stream:
		c.walkDictSyntax(v.Dict, l, depth)
	}
}

func (c *checker) walkDictSyntax(d pdf.Dict, l string, depth int) {
	switch d.Get("Type") {
	case pdf.Name("Font"):
		if n, ok := d.Get("BaseFont").(pdf.Name); ok {
			c.checkUnicodeName(n, l, "font name")
		}
	case pdf.Name("FontDescriptor"):
		if n, ok := d.Get("FontName").(pdf.Name); ok {
			c.checkUnicodeName(n, l, "font name")
		}
	case pdf.Name("StructElem"):
		if n, ok := d.Get("S").(pdf.Name); ok {
			c.checkUnicodeName(n, l, "structure type")
		}
	}
	for _, k := range d.Keys() {
		c.checkName(k, l)
		c.walkSyntax(d[k], l, depth+1)
	}
}

func (c *checker) checkString(s pdf.String, l string) {
	if s.Hex && s.HexDigits%2 != 0 {
		c.fail("6.1.6-1", l, "%d hexadecimal digits", s.HexDigits)
	}
	if s.Hex && s.HexInvalid {
		c.fail("6.1.6-2", l, "")
	}
	if len(s.Value) > 32767 {
		c.fail("6.1.13-3", l, "string of %d bytes", len(s.Value))
	}
}

func (c *checker) checkName(n pdf.Name, l string) {
	if len(n) > 127 {
		c.fail("6.1.13-4", l, "name of %d bytes", len(n))
	}
}

func (c *checker) checkUnicodeName(n pdf.Name, l, what string) {
	if !utf8.ValidString(string(n)) {
		c.fail("6.1.8-1", l, "%s %q", what, strings.ToValidUTF8(string(n), "?"))
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [24]byte
	i := len(b)
	neg := n < 0
	if neg {
		n = -n
	}
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
