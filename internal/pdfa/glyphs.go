package pdfa

import (
	"math"
	"regexp"
	"slices"
	"strings"

	"github.com/worldiety/einvoice-validator/internal/pdf"
)

// showGlyphs checks the glyphs shown by a text showing operator:
// embedding (6.2.11.4.1-1), glyph presence (6.2.11.4.1-2), widths
// (6.2.11.5) and .notdef references (6.2.11.8).
func (c *checker) showGlyphs(f *fontInfo, data []byte, tr int64, l string) {
	rendered := tr != 3
	target := f
	if f.subtype == "Type0" {
		if f.cidFont == nil {
			return
		}
		target = f.cidFont
	}
	if f.subtype != "Type3" && rendered && !target.embeddingChecked {
		target.embeddingChecked = true
		if !target.embedded() {
			c.fail("6.2.11.4.1-1", target.loc, "font %s is not embedded", pdf.Format(target.dict.Get("BaseFont")))
		}
	}
	c.loadProgram(target)
	for code, valid := range f.codes(data) {
		if !valid {
			if rendered && target.embedded() {
				c.fail("6.2.11.4.1-2", l, "the string shown with font %s ends with an incomplete character code", target.loc)
			}
			continue
		}
		key := code
		if rendered {
			key |= 1 << 31
		}
		if f.checkedCodes[key] {
			continue
		}
		if c.glyphBudget <= 0 {
			c.limitReached("2 million glyph checks")
			return
		}
		c.glyphBudget--
		f.checkedCodes[key] = true
		c.checkGlyph(f, target, code, rendered, l)
	}
}

// codes iterates the character codes of a string. Bytes that do not form
// a complete code of the CMap are reported as invalid.
func (f *fontInfo) codes(data []byte) func(func(uint32, bool) bool) {
	return func(yield func(uint32, bool) bool) {
		if f.subtype != "Type0" {
			for _, b := range data {
				if !yield(uint32(b), true) {
					return
				}
			}
			return
		}
		if f.cmap == nil || f.cmap.unknown {
			return
		}
		for len(data) > 0 {
			code, n := f.cmap.next(data)
			if n <= 0 {
				yield(0, false)
				return
			}
			data = data[n:]
			if !yield(code, true) {
				return
			}
		}
	}
}

// glyphRef is the glyph a character code selects.
type glyphRef struct {
	notdef  bool
	known   bool // presence could be determined
	present bool
	// width from the font program in 1000 units per em
	progWidth float64
	hasWidth  bool
}

func (c *checker) checkGlyph(f, target *fontInfo, code uint32, rendered bool, l string) {
	var g glyphRef
	var dictWidth float64
	hasDictWidth := false
	switch f.subtype {
	case "Type0":
		cid, ok := f.cmap.cid(code)
		if !ok {
			return
		}
		g = c.cidGlyph(target, cid)
		dictWidth, hasDictWidth = c.cidWidth(target, cid), true
	case "Type1", "MMType1", "TrueType":
		g = c.simpleGlyph(f, code)
		dictWidth, hasDictWidth = c.simpleWidth(f, code)
	case "Type3":
		if rendered {
			c.checkType3Width(f, code, l)
		}
		return
	default:
		return
	}
	if g.notdef {
		c.fail("6.2.11.8-1", l, "character code %d of font %s refers to .notdef", code, target.loc)
		// veraPDF does not count .notdef as a glyph of TrueType programs
		if rendered && target.tt != nil {
			c.fail("6.2.11.4.1-2", l, "font %s has no glyph for character code %d", target.loc, code)
		}
		return
	}
	if !rendered || !target.embedded() {
		return
	}
	if g.known && !g.present {
		c.fail("6.2.11.4.1-2", l, "font %s has no glyph for character code %d", target.loc, code)
		return
	}
	if g.hasWidth && hasDictWidth && math.Abs(g.progWidth-dictWidth) > 1 {
		c.fail("6.2.11.5-1", l, "glyph for code %d of font %s: width %g in the font dictionary, %g in the font program", code, target.loc, dictWidth, g.progWidth)
	}
}

// cidGlyph resolves a CID of a CIDFont.
func (c *checker) cidGlyph(f *fontInfo, cid int) glyphRef {
	if cid == 0 {
		return glyphRef{notdef: true}
	}
	var g glyphRef
	switch {
	case f.tt != nil:
		gid := c.cidToGID(f, cid)
		g.known = true
		g.present = gid > 0 && f.tt.validGID(gid)
		if g.present {
			g.progWidth, g.hasWidth = f.tt.advance(gid)
		}
	case f.cff != nil:
		gid := c.cffGIDForCID(f, cid)
		g.known = true
		g.present = gid > 0
		if g.present {
			g.progWidth, g.hasWidth = f.cff.width(gid)
		}
	}
	return g
}

// simpleGlyph resolves a code of a simple font.
func (c *checker) simpleGlyph(f *fontInfo, code uint32) glyphRef {
	var g glyphRef
	if f.subtype == "TrueType" && f.symbolic {
		if f.tt == nil {
			return g
		}
		gid := c.symbolicGID(f.tt, code)
		g.known = true
		g.present = gid > 0 && f.tt.validGID(gid)
		if g.present {
			g.progWidth, g.hasWidth = f.tt.advance(gid)
		}
		return g
	}
	name, ok := c.simpleGlyphName(f, code)
	if !ok {
		return g
	}
	if name == "" || name == ".notdef" {
		return glyphRef{notdef: true}
	}
	switch {
	case f.tt != nil:
		gid := c.trueTypeGIDForName(f.tt, name)
		g.known = true
		g.present = gid > 0 && f.tt.validGID(gid)
		if g.present {
			g.progWidth, g.hasWidth = f.tt.advance(gid)
		}
	case f.t1 != nil:
		w, present := f.t1.widths[name]
		g.known, g.present = true, present
		if present && w >= 0 {
			g.progWidth, g.hasWidth = w, true
		}
	case f.cff != nil && !f.cff.cidKeyed:
		if _, all := f.cff.names(); !all {
			return g
		}
		gid := f.cff.gidForName(name)
		g.known = true
		g.present = gid > 0
		if g.present {
			g.progWidth, g.hasWidth = f.cff.width(gid)
		}
	}
	return g
}

func (c *checker) symbolicGID(tt *trueType, code uint32) int {
	if cm := tt.cmap(3, 0); cm != nil {
		for _, hi := range []uint32{0, 0xF000, 0xF100, 0xF200} {
			if g := cm.lookup(hi + code); g != 0 {
				return g
			}
		}
		return 0
	}
	if cm := tt.cmap(1, 0); cm != nil {
		return cm.lookup(code)
	}
	if len(tt.cmaps) > 0 {
		return tt.cmaps[0].lookup(code)
	}
	return 0
}

// trueTypeGIDForName maps a glyph name to a glyph of a non-symbolic
// TrueType font as described in ISO 32000-1, 9.6.6.4.
func (c *checker) trueTypeGIDForName(tt *trueType, name string) int {
	if cm := tt.cmap(3, 1); cm != nil {
		if r, ok := aglRune(name); ok {
			if g := cm.lookup(uint32(r)); g != 0 {
				return g
			}
		}
	}
	if cm := tt.cmap(1, 0); cm != nil {
		if mc, ok := macRomanCode(name); ok {
			if g := cm.lookup(uint32(mc)); g != 0 {
				return g
			}
		}
	}
	// like veraPDF, fall back to the glyph names of the post table
	return tt.postNames[name]
}

// simpleGlyphName returns the glyph name of a code of a simple font: from
// the Differences of the Encoding, its base encoding or the built-in
// encoding of the font program. ok is false if the name cannot be
// determined.
func (c *checker) simpleGlyphName(f *fontInfo, code uint32) (string, bool) {
	if code > 255 {
		return "", true
	}
	var base pdf.Name
	var diffs pdf.Array
	hasEncoding := false
	switch e := c.resolve(f.dict.Get("Encoding")).(type) {
	case pdf.Name:
		base, hasEncoding = e, true
	case pdf.Dict:
		base = c.name(e.Get("BaseEncoding"))
		diffs = c.array(e.Get("Differences"))
		hasEncoding = true
	}
	cur := -1
	for _, d := range diffs {
		switch v := c.resolve(d).(type) {
		case pdf.Integer:
			cur = int(v)
		case pdf.Name:
			if cur == int(code) {
				return string(v), true
			}
			cur++
		}
	}
	switch base {
	case "WinAnsiEncoding":
		return winAnsiNames[code], true
	case "MacRomanEncoding":
		return macRomanNames[code], true
	case "StandardEncoding":
		return standardEncodingNames[code], true
	}
	_ = hasEncoding
	// built-in encoding of the font program
	switch {
	case f.t1 != nil:
		if f.t1.encoding == nil {
			return standardEncodingNames[code], true
		}
		return f.t1.encoding[int(code)], true
	case f.cff != nil && !f.cff.cidKeyed && f.cff.encodingOffset == 0:
		return standardEncodingNames[code], true
	case f.subtype == "TrueType" && !f.symbolic:
		return standardEncodingNames[code], true
	}
	return "", false
}

func (c *checker) simpleWidth(f *fontInfo, code uint32) (float64, bool) {
	first, ok := pdf.AsInt(c.resolve(f.dict.Get("FirstChar")))
	widths := c.array(f.dict.Get("Widths"))
	if !ok || int64(code) < first || int64(code)-first >= int64(len(widths)) {
		if mw, ok := pdf.AsNumber(c.resolve(f.desc.Get("MissingWidth"))); ok {
			return mw, true
		}
		return 0, false
	}
	return pdf.AsNumber(c.resolve(widths[int64(code)-first]))
}

// checkType3Width compares the width of a Type 3 glyph procedure (d0 or
// d1) with the Widths array.
func (c *checker) checkType3Width(f *fontInfo, code uint32, l string) {
	dictWidth, ok := c.simpleWidth(f, code)
	if !ok {
		return
	}
	name, ok := c.simpleGlyphName(f, code)
	if !ok || name == "" {
		return
	}
	proc := c.dict(f.dict.Get("CharProcs")).Get(pdf.Name(name))
	if proc == nil {
		return
	}
	scale := 1.0
	if fm := c.array(f.dict.Get("FontMatrix")); len(fm) > 0 {
		if v, ok := pdf.AsNumber(c.resolve(fm[0])); ok {
			scale = math.Abs(v) * 1000
		}
	}
	for op, err := range pdf.ContentOperations(c.contentData(proc), 0) {
		if err != nil {
			return
		}
		if op.Operator != "d0" && op.Operator != "d1" {
			continue
		}
		if len(op.Operands) < 1 {
			return
		}
		wx, ok := pdf.AsNumber(op.Operands[0])
		if ok && math.Abs(wx-dictWidth)*scale > 1 {
			c.fail("6.2.11.5-1", l, "glyph %s of Type 3 font %s: width %g in the font dictionary, %g in the glyph procedure", name, f.loc, dictWidth, wx)
		}
		return
	}
}

// cidWidth returns the width of a CID from the W and DW entries.
func (c *checker) cidWidth(f *fontInfo, cid int) float64 {
	dw := 1000.0
	if v, ok := pdf.AsNumber(c.resolve(f.dict.Get("DW"))); ok {
		dw = v
	}
	w := c.array(f.dict.Get("W"))
	for i := 0; i < len(w); {
		start, ok := pdf.AsInt(c.resolve(w[i]))
		if !ok || i+1 >= len(w) {
			break
		}
		if arr, ok := c.resolve(w[i+1]).(pdf.Array); ok {
			if int64(cid) >= start && int64(cid) < start+int64(len(arr)) {
				v, _ := pdf.AsNumber(c.resolve(arr[int64(cid)-start]))
				return v
			}
			i += 2
			continue
		}
		if i+2 >= len(w) {
			break
		}
		end, _ := pdf.AsInt(c.resolve(w[i+1]))
		if int64(cid) >= start && int64(cid) <= end {
			v, _ := pdf.AsNumber(c.resolve(w[i+2]))
			return v
		}
		i += 3
	}
	return dw
}

func (c *checker) cidToGID(f *fontInfo, cid int) int {
	m := f.dict.Get("CIDToGIDMap")
	if st := c.stream(m); st != nil {
		if f.cidToGID == nil {
			f.cidToGID = map[int]int{}
			data, _ := c.doc.Decode(st)
			for i := 0; i+1 < len(data); i += 2 {
				f.cidToGID[i/2] = int(data[i])<<8 | int(data[i+1])
			}
		}
		return f.cidToGID[cid]
	}
	return cid
}

func (c *checker) cffGIDForCID(f *fontInfo, cid int) int {
	if !f.cff.cidKeyed {
		if cid < f.cff.numGlyphs {
			return cid
		}
		return -1
	}
	if f.cidToGID == nil {
		f.cidToGID = map[int]int{}
		for g, cc := range f.cff.charset {
			if _, dup := f.cidToGID[cc]; !dup {
				f.cidToGID[cc] = g
			}
		}
	}
	g, ok := f.cidToGID[cid]
	if !ok {
		return -1
	}
	return g
}

var subsetRE = regexp.MustCompile(`^[A-Z]{6}\+`)

// checkSubsetSets checks the CharSet (6.2.11.4.2-1) and CIDSet
// (6.2.11.4.2-2) of embedded subset fonts.
func (c *checker) checkSubsetSets(f *fontInfo) {
	if f.file == nil || f.desc == nil {
		return
	}
	name := string(c.name(f.desc.Get("FontName")))
	if name == "" {
		name = string(c.name(f.dict.Get("BaseFont")))
	}
	if !subsetRE.MatchString(name) {
		return
	}
	switch f.subtype {
	case "Type1", "MMType1":
		cs, ok := c.resolve(f.desc.Get("CharSet")).(pdf.String)
		if !ok {
			return
		}
		c.loadProgram(f)
		var prog []string
		switch {
		case f.t1 != nil:
			for n := range f.t1.widths {
				prog = append(prog, n)
			}
		case f.cff != nil && !f.cff.cidKeyed:
			names, all := f.cff.names()
			if !all {
				return
			}
			prog = names
		default:
			return
		}
		desc := strings.FieldsFunc(cs.Text(), func(r rune) bool { return r == '/' || r == ' ' || r == '\n' || r == '\r' || r == '\t' })
		if !sameCharSet(desc, prog) {
			c.fail("6.2.11.4.2-1", f.loc, "CharSet lists %d glyphs, the font program has %d", len(desc), len(prog))
		}
	case "CIDFontType0", "CIDFontType2":
		set := c.stream(f.desc.Get("CIDSet"))
		if set == nil {
			return
		}
		c.loadProgram(f)
		bits, err := c.doc.Decode(set)
		if err != nil {
			return
		}
		has := func(cid int) bool { return cid/8 < len(bits) && bits[cid/8]&(0x80>>(cid%8)) != 0 }
		var fontCIDs []int
		var contains func(cid int) bool
		switch {
		case f.cff != nil && f.cff.cidKeyed:
			inFont := map[int]bool{}
			for _, cid := range f.cff.charset {
				inFont[cid] = true
			}
			fontCIDs = f.cff.charset
			contains = func(cid int) bool { return inFont[cid] }
		case f.tt != nil:
			// like veraPDF: with an identity mapping all glyphs of the
			// program are CIDs of the font
			n := max(f.tt.numGlyphs, len(f.tt.advances))
			if c.stream(f.dict.Get("CIDToGIDMap")) == nil {
				for cid := range n {
					fontCIDs = append(fontCIDs, cid)
				}
				contains = func(cid int) bool { return cid < f.tt.numGlyphs }
			} else {
				c.cidToGID(f, 0)
				for cid, gid := range f.cidToGID {
					if gid < f.tt.numGlyphs {
						fontCIDs = append(fontCIDs, cid)
					}
				}
				slices.Sort(fontCIDs)
				contains = func(cid int) bool {
					gid, ok := f.cidToGID[cid]
					return ok && gid < f.tt.numGlyphs
				}
			}
		default:
			return
		}
		for _, cid := range fontCIDs {
			if cid != 0 && !has(cid) {
				c.fail("6.2.11.4.2-2", f.loc, "CID %d of the font program is missing in the CIDSet", cid)
				return
			}
		}
		// CIDs are at most 65535 (6.1.13-10)
		for cid := 1; cid < min(len(bits)*8, 1<<16); cid++ {
			if has(cid) && !contains(cid) {
				c.fail("6.2.11.4.2-2", f.loc, "the CIDSet lists CID %d, which is not in the font program", cid)
				return
			}
		}
	}
}

// sameCharSet compares glyph name sets ignoring .notdef.
func sameCharSet(a, b []string) bool {
	norm := func(s []string) []string {
		var r []string
		for _, n := range s {
			if n != ".notdef" && n != "" {
				r = append(r, n)
			}
		}
		slices.Sort(r)
		return slices.Compact(r)
	}
	return slices.Equal(norm(a), norm(b))
}
