// SPDX-License-Identifier: MPL-2.0
//
// This file is a Go port of parts of veraPDF Parser and veraPDF Validation
// (https://verapdf.org), Copyright (c) 2015-2026 veraPDF Consortium. veraPDF
// is licensed under the GPLv3+ or the MPLv2+; this port is licensed under
// the Mozilla Public License 2.0. Go port Copyright (c) 2026 worldiety GmbH.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at https://mozilla.org/MPL/2.0/.

package pdfa

import (
	"math"
	"regexp"
	"slices"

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
	for code := range f.codes(data) {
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

// codes iterates the character codes of a string like veraPDF: one byte
// per code for simple fonts, CMap.getCodeFromStream for composite fonts.
func (f *fontInfo) codes(data []byte) func(func(uint32) bool) {
	return func(yield func(uint32) bool) {
		if f.subtype != "Type0" {
			for _, b := range data {
				if !yield(uint32(b)) {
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
				return
			}
			data = data[n:]
			if !yield(code) {
				return
			}
		}
	}
}

// glyphFacts are the properties veraPDF's GFGlyph computes for a
// character code; the known flags are false where veraPDF has null, which
// skips the rule.
type glyphFacts struct {
	name                 string
	hasName              bool
	present              bool
	presentKnown         bool
	progWidth, dictWidth float64
	widthKnown           bool
}

func (c *checker) checkGlyph(f, target *fontInfo, code uint32, rendered bool, l string) {
	g := c.glyphFacts(f, target, code)
	// 6.2.11.8-1: name != ".notdef", in every rendering mode
	if g.hasName && g.name == ".notdef" {
		c.fail("6.2.11.8-1", l, "character code %d of font %s refers to .notdef", code, target.loc)
	}
	if !rendered {
		return
	}
	if g.presentKnown && !g.present {
		c.fail("6.2.11.4.1-2", l, "font %s has no glyph for character code %d", target.loc, code)
	}
	if g.widthKnown && math.Abs(g.progWidth-g.dictWidth) > 1 {
		c.fail("6.2.11.5-1", l, "glyph for code %d of font %s: width %g in the font dictionary, %g in the font program", code, target.loc, g.dictWidth, g.progWidth)
	}
}

// glyphFacts mirrors the constructor of GFGlyph.
func (c *checker) glyphFacts(f, target *fontInfo, code uint32) glyphFacts {
	var g glyphFacts
	switch f.subtype {
	case "Type3":
		n, ok := c.pdfEncodingName(f.dict, int(code))
		g.name, g.hasName = n, ok
		proc := c.dict(f.dict.Get("CharProcs")).Get(pdf.Name(n))
		g.present, g.presentKnown = ok && proc != nil && !pdf.IsNull(c.resolve(proc)), true
		w := -1.0
		if st := c.stream(proc); ok && st != nil {
			w = c.type3Width(proc)
		}
		if w == -1 {
			w = c.missingWidth(f)
		}
		dw, _ := c.simpleDictWidth(f, code)
		g.progWidth, g.dictWidth, g.widthKnown = w, dw, true
	case "Type1", "MMType1", "TrueType":
		n, hasN := c.pdfEncodingName(f.dict, int(code))
		g.name, g.hasName = n, hasN
		if f.subtype == "TrueType" {
			if f.symbolic {
				g.name, g.hasName = "", false
			}
			if !g.hasName {
				switch {
				case f.progExists:
					if gn, ok := c.ttGlyphName(f, code); ok {
						g.name, g.hasName = gn, true
					} else if !c.ttContainsCode(f, code) {
						g.name, g.hasName = ".notdef", true
					}
				case code == 0:
					g.name, g.hasName = ".notdef", true
				}
			}
		}
		if !f.progOK {
			return g
		}
		w := -1.0
		switch {
		case f.tt != nil:
			g.present = c.ttContainsCode(f, code)
			w = c.ttWidth(f, code)
		case f.t1 != nil:
			name, ok := n, hasN
			if !ok {
				name, ok = f.t1.glyph(int(code))
			}
			g.present = ok && f.t1.hasGlyph(name)
			if v, has := f.t1.widths[name]; ok && has {
				w = v
			}
		case f.cff != nil:
			if hasN {
				g.present = f.cff.hasName(n)
				w = f.cff.widthByName(n)
			} else {
				g.present = f.cff.hasName(f.cff.builtinName(int(code)))
				w = f.cff.widthByCode(int(code))
			}
		}
		g.present = g.present || code == 0
		g.presentKnown = true
		if w == -1 {
			w = c.missingWidth(f)
		}
		dw, _ := c.simpleDictWidth(f, code)
		g.progWidth, g.dictWidth, g.widthKnown = w, dw, !math.IsNaN(w)
	case "Type0":
		cid, mapped := f.cmap.cid(code)
		if !target.progOK {
			return g
		}
		present := c.cidPresent(target, code, cid, mapped)
		g.present, g.presentKnown = present || code == 0, true
		// a CIDFont glyph that is not present is .notdef (without the
		// exception for code 0)
		if !present {
			g.name, g.hasName = ".notdef", true
		}
		w := c.cidProgramWidth(target, cid)
		if w == -1 {
			w = c.defaultCIDWidth(target)
		}
		g.progWidth, g.dictWidth, g.widthKnown = w, c.cidWidth(target, cid), !math.IsNaN(w)
	}
	return g
}

// missingWidth mirrors PDFont.getDefaultWidth of simple fonts.
func (c *checker) missingWidth(f *fontInfo) float64 {
	if v, ok := pdf.AsNumber(c.resolve(f.desc.Get("MissingWidth"))); ok {
		return v
	}
	return 0
}

// simpleDictWidth mirrors PDFont.getWidth: the Widths entry within
// FirstChar and LastChar (0 if it is not a number), else MissingWidth,
// else 0.
func (c *checker) simpleDictWidth(f *fontInfo, code uint32) (float64, bool) {
	d := f.dict
	if d.Has("Widths") && d.Has("FirstChar") && d.Has("LastChar") {
		fc, _ := pdf.AsInt(c.resolve(d.Get("FirstChar")))
		lc, _ := pdf.AsInt(c.resolve(d.Get("LastChar")))
		w := c.array(d.Get("Widths"))
		if len(w) > 0 && int64(code) >= fc && int64(code) <= lc {
			if i := int64(code) - fc; i < int64(len(w)) {
				if v, ok := pdf.AsNumber(c.resolve(w[i])); ok {
					return v, true
				}
			}
			return 0, true
		}
	}
	if f.desc.Has("MissingWidth") {
		return c.missingWidth(f), true
	}
	return 0, true
}

// type3Width mirrors Type3CharProcParser: the glyph procedure must start
// with "wx wy d0" or "wx wy llx lly urx ury d1"; -1 otherwise.
func (c *checker) type3Width(proc pdf.Object) float64 {
	for op, err := range pdf.ContentOperations(c.contentData(proc), 0) {
		if err != nil {
			return -1
		}
		if op.Operator == "d0" && len(op.Operands) == 2 || op.Operator == "d1" && len(op.Operands) == 6 {
			if v, ok := pdf.AsNumber(op.Operands[0]); ok {
				return v
			}
		}
		return -1
	}
	return -1
}

// ttEncoding returns the encoding table of a TrueType program; byName is
// false for symbolic fonts and fonts without Encoding entry, whose codes
// TrueTypeFontProgram maps through the (3,0) or (1,0) cmap subtables. The
// table is nil if the program could not be read.
func (c *checker) ttEncoding(f *fontInfo) (table []string, byName bool) {
	if f.symbolic || f.dict.Get("Encoding") == nil {
		return nil, false
	}
	return f.ttEncMap, true
}

// ttName returns the glyph name of a code in an encoding table, ".notdef"
// beyond it; "" stands for Java's null.
func ttName(m []string, code uint32) string {
	if m != nil && code < uint32(len(m)) {
		return m[code]
	}
	return ".notdef"
}

// buildTTEncoding computes the encoding table of TrueTypeFontProgram
// (createCIDToNameTable); ok is false where veraPDF fails to read the
// Encoding entry, which leaves the table without names and the font
// program unparsed.
func (c *checker) buildTTEncoding(f *fontInfo) (table []string, ok bool) {
	m := make([]string, 256)
	switch e := c.resolve(f.dict.Get("Encoding")).(type) {
	case pdf.Name:
		switch e {
		case "MacRomanEncoding":
			copy(m, vpMacRoman[:])
		case "WinAnsiEncoding":
			copy(m, vpWinAnsi[:])
		default:
			return m, false
		}
	case pdf.Dict:
		switch c.name(e.Get("BaseEncoding")) {
		case "WinAnsiEncoding":
			copy(m, vpWinAnsi[:])
		case "MacRomanEncoding":
			copy(m, vpMacRoman[:])
		case "MacExpertEncoding":
			copy(m, vpMacExpert[:])
		default:
			copy(m, vpStandard[:])
		}
		for code, n := range c.differences(e) {
			if code >= 0 && code < 256 {
				m[code] = n
			}
		}
		for i, n := range m {
			if n == ".notdef" {
				m[i] = vpStandard[i]
			}
		}
	default:
		return m, false
	}
	return m, true
}

// ttGlyphName mirrors TrueTypeFontProgram.getGlyphName; ok is false for
// Java's null.
func (c *checker) ttGlyphName(f *fontInfo, code uint32) (string, bool) {
	m, byName := c.ttEncoding(f)
	switch {
	case !byName:
		// tells veraPDF not to check ToUnicode
		return " ", true
	case m != nil && code < uint32(len(m)):
		return m[code], m[code] != ""
	}
	return "", false
}

// ttGIDFromCMaps mirrors TrueTypeFontProgram.getGidFromCMaps.
func ttGIDFromCMaps(tt *trueType, name string) int {
	if cm := tt.cmap(3, 1); cm != nil {
		r, ok := aglCodePoint(name)
		if ok {
			if g := cm.glyph(uint32(r)); g != 0 {
				return g
			}
		}
	}
	if cm := tt.cmap(1, 0); cm != nil {
		if mc, ok := vpMacOSRoman[name]; ok {
			return cm.glyph(uint32(mc))
		}
	}
	return 0
}

// ttGIDFrom30 mirrors TrueTypeFontProgram.getGIDFrom30; contained tells
// whether the (3,0) subtable maps the code.
func ttGIDFrom30(tt *trueType, code uint32) (gid int, contained bool) {
	cm := tt.cmap(3, 0)
	if cm == nil {
		return 0, false
	}
	hb := uint32(cm.sampleCode()) & 0xFF00
	if hb != 0 && hb != 0xF000 && hb != 0xF100 && hb != 0xF200 {
		return 0, false
	}
	return cm.lookup(hb + code)
}

// ttContainsCode mirrors TrueTypeFontProgram.containsCode.
func (c *checker) ttContainsCode(f *fontInfo, code uint32) bool {
	tt := f.tt
	if tt == nil {
		return false
	}
	if m, ok := c.ttEncoding(f); ok {
		glyph := ttName(m, code)
		if glyph == ".notdef" {
			return false
		}
		gid := ttGIDFromCMaps(tt, glyph)
		if gid == 0 {
			gid = tt.postNames[glyph]
		}
		return gid > 0 && gid < tt.numGlyphs
	}
	if tt.cmap(3, 0) != nil {
		gid, ok := ttGIDFrom30(tt, code)
		return ok && gid != 0
	}
	if cm := tt.cmap(1, 0); cm != nil {
		gid, ok := cm.lookup(code)
		return ok && gid != 0
	}
	return false
}

// ttWidth mirrors TrueTypeFontProgram.getWidth.
func (c *checker) ttWidth(f *fontInfo, code uint32) float64 {
	tt := f.tt
	m, ok := c.ttEncoding(f)
	if !ok {
		if gid, _ := ttGIDFrom30(tt, code); gid != 0 {
			return tt.width(gid)
		}
		if cm := tt.cmap(1, 0); cm != nil {
			return tt.width(cm.glyph(code))
		}
		if !tt.hasCmapTable {
			return 0
		}
		return tt.width(tt.anyGID(code))
	}
	name := ttName(m, code)
	gid := ttGIDFromCMaps(tt, name)
	if gid == 0 {
		gid = tt.postNames[name]
	}
	_, inPost := tt.postNames[name]
	if len(tt.cmaps) != 0 || inPost {
		return tt.width(gid)
	}
	if !tt.hasCmapTable {
		return 0
	}
	return tt.width(tt.anyGID(code))
}

// cidPresent mirrors PDCIDFont.glyphIsPresent: the CMap must map the code
// (mapped) to a CID of the program. A CFF program that is not CID-keyed
// takes non-zero CIDs as glyph indices and looks up other codes in its own
// encoding.
func (c *checker) cidPresent(f *fontInfo, code uint32, cid int, mapped bool) bool {
	switch {
	case f.tt != nil:
		if !mapped || cid == 0 || !f.tt.hasMaxp {
			return false
		}
		if m := f.cidToGIDMap; m != nil {
			return cid >= 0 && cid < len(m) && m[cid] < f.tt.numGlyphs
		}
		return cid < f.tt.numGlyphs
	case f.cff != nil && f.cff.cidKeyed:
		gid, ok := f.cff.cidGID[cid]
		return mapped && ok && gid != 0
	case f.cff != nil:
		if cid != 0 {
			return cid >= 0 && cid < f.cff.numGlyphs
		}
		return f.cff.hasName(f.cff.builtinName(int(code)))
	}
	return false
}

// cidProgramWidth mirrors PDCIDFont.getWidthFromProgram; -1 means the
// default width.
func (c *checker) cidProgramWidth(f *fontInfo, cid int) float64 {
	switch {
	case f.tt != nil:
		gid := cid
		if m := f.cidToGIDMap; m != nil {
			gid = 0
			if cid >= 0 && cid < len(m) {
				gid = m[cid]
			}
		}
		return f.tt.width(gid)
	case f.cff != nil && f.cff.cidKeyed:
		gid, ok := f.cff.cidGID[cid]
		if !ok {
			return -1
		}
		return f.cff.width(gid)
	case f.cff != nil:
		// CFFType1FontProgram.getWidthFromGID for non-zero CIDs, its
		// getWidth with the CMap (CID 0, glyph 0) otherwise
		if cid != 0 {
			return f.cff.width(cid)
		}
		return f.cff.width(0)
	}
	return -1
}

// defaultCIDWidth mirrors PDCIDFont.getDefaultWidth: DW, default 1000.
func (c *checker) defaultCIDWidth(f *fontInfo) float64 {
	if v, ok := pdf.AsNumber(c.resolve(f.dict.Get("DW"))); ok {
		return v
	}
	return 1000
}

// cidWidth mirrors veraPDF's CIDWArray: entries of the array form win over
// ranges; among ranges the first match counts, among array entries the
// last one.
func (c *checker) cidWidth(f *fontInfo, cid int) float64 {
	w := c.array(f.dict.Get("W"))
	var fromArray, fromRange float64
	hasArray, hasRange := false, false
	for i := 0; i < len(w); {
		start, ok := pdf.AsInt(c.resolve(w[i]))
		if !ok || i+1 >= len(w) {
			break
		}
		if arr, ok := c.resolve(w[i+1]).(pdf.Array); ok {
			if int64(cid) >= start && int64(cid) < start+int64(len(arr)) {
				if v, ok := pdf.AsNumber(c.resolve(arr[int64(cid)-start])); ok {
					fromArray, hasArray = v, true
				}
			}
			i += 2
			continue
		}
		if i+2 >= len(w) {
			break
		}
		end, _ := pdf.AsInt(c.resolve(w[i+1]))
		if !hasRange && int64(cid) >= start && int64(cid) <= end {
			if v, ok := pdf.AsNumber(c.resolve(w[i+2])); ok {
				fromRange, hasRange = v, true
			}
		}
		i += 3
	}
	switch {
	case hasArray:
		return fromArray
	case hasRange:
		return fromRange
	}
	return c.defaultCIDWidth(f)
}

// readCIDToGIDMap mirrors CIDToGIDMapping: a stream maps CIDs to glyphs
// with two bytes each (a trailing odd byte counts as its high byte);
// Identity and anything else map CIDs to themselves (nil).
func (c *checker) readCIDToGIDMap(f *fontInfo) []int {
	st := c.stream(f.dict.Get("CIDToGIDMap"))
	if st == nil {
		return nil
	}
	data, _ := c.doc.Decode(st)
	m := make([]int, 0, (len(data)+1)/2)
	for i := 0; i < len(data); i += 2 {
		v := int(data[i]) << 8
		if i+1 < len(data) {
			v += int(data[i+1])
		}
		m = append(m, v)
	}
	return m
}

var subsetRE = regexp.MustCompile(`^[A-Z]{6}\+`)

// checkSubsetSets checks the CharSet (6.2.11.4.2-1) and CIDSet
// (6.2.11.4.2-2) of embedded subset fonts like GFPDType1Font and
// GFPDCIDFont: the subset prefix is taken from BaseFont, and the font
// program must have been parsed.
func (c *checker) checkSubsetSets(f *fontInfo) {
	if f.file == nil || f.desc == nil {
		return
	}
	if !subsetRE.MatchString(string(c.name(f.dict.Get("BaseFont")))) {
		return
	}
	c.loadProgram(f)
	if !f.progOK {
		return
	}
	switch f.subtype {
	case "Type1", "MMType1":
		cs, ok := c.resolve(f.desc.Get("CharSet")).(pdf.String)
		if !ok {
			return
		}
		prog := map[string]bool{}
		switch {
		case f.t1 != nil:
			for n := range f.t1.widths {
				prog[n] = true
			}
		case f.cff != nil:
			for n := range f.cff.nameGID {
				prog[n] = true
			}
		default:
			return
		}
		desc := map[string]bool{}
		for op, err := range pdf.ContentOperations(append(cs.Value, " x"...), 0) {
			if err != nil {
				break
			}
			for _, o := range op.Operands {
				if n, ok := o.(pdf.Name); ok {
					desc[string(n)] = true
				}
			}
		}
		if !charSetMatches(desc, prog) {
			c.fail("6.2.11.4.2-1", f.loc, "CharSet lists %d glyphs, the font program has %d", len(desc), len(prog))
		}
	case "CIDFontType0", "CIDFontType2":
		set := c.stream(f.desc.Get("CIDSet"))
		if set == nil {
			return
		}
		bits, err := c.doc.Decode(set)
		if err != nil {
			c.fail("6.2.11.4.2-2", f.loc, "the CIDSet cannot be decoded: %v", err)
			return
		}
		bits = bits[:min(len(bits), 16384)]
		has := func(cid int) bool { return cid/8 < len(bits) && bits[cid/8]&(0x80>>(cid%8)) != 0 }
		var fontCIDs []int
		var contains func(cid int) bool
		switch {
		case f.tt != nil:
			if m := f.cidToGIDMap; m != nil {
				contains = func(cid int) bool {
					return cid != 0 && f.tt.hasMaxp && cid < len(m) && m[cid] < f.tt.numGlyphs
				}
				for cid := range len(m) {
					if contains(cid) {
						fontCIDs = append(fontCIDs, cid)
					}
				}
			} else {
				// like veraPDF: with an identity mapping the CIDs are the
				// glyphs with horizontal metrics
				for cid := range len(f.tt.hmetrics) {
					fontCIDs = append(fontCIDs, cid)
				}
				contains = func(cid int) bool { return cid != 0 && f.tt.hasMaxp && cid < f.tt.numGlyphs }
			}
		case f.cff != nil && f.cff.cidKeyed:
			fontCIDs = slices.Clone(f.cff.cids)
			contains = func(cid int) bool {
				gid, ok := f.cff.cidGID[cid]
				return ok && gid != 0
			}
		default:
			// a CFF program that is not CID-keyed has no CIDs for veraPDF
			contains = func(int) bool { return false }
		}
		for _, cid := range fontCIDs {
			if cid != 0 && !has(cid) {
				c.fail("6.2.11.4.2-2", f.loc, "CID %d of the font program is missing in the CIDSet", cid)
				return
			}
		}
		for cid := 1; cid < len(bits)*8; cid++ {
			if has(cid) && !contains(cid) {
				c.fail("6.2.11.4.2-2", f.loc, "the CIDSet lists CID %d, which is not in the font program", cid)
				return
			}
		}
	}
}

// charSetMatches mirrors GFPDType1Font.getcharSetListsAllGlyphs: the
// CharSet must have as many names as the program or one less, and both
// must agree on all names but .notdef.
func charSetMatches(desc, prog map[string]bool) bool {
	if len(desc) != len(prog) && len(desc) != len(prog)-1 {
		return false
	}
	for n := range desc {
		if n != ".notdef" && !prog[n] {
			return false
		}
	}
	for n := range prog {
		if n != ".notdef" && !desc[n] {
			return false
		}
	}
	return true
}
