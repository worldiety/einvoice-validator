// SPDX-License-Identifier: MPL-2.0
//
// This file is a Go port of parts of veraPDF Parser (https://verapdf.org),
// Copyright (c) 2015-2026 veraPDF Consortium. veraPDF is licensed under the
// GPLv3+ or the MPLv2+; this port is licensed under the Mozilla Public
// License 2.0. Go port Copyright (c) 2026 worldiety GmbH.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at https://mozilla.org/MPL/2.0/.

package pdfa

import (
	"errors"
	"math"
)

// cffFont is the part of a CFF font program the checks need, read like
// veraPDF's CFFType1FontProgram and CFFCIDFontProgram.
type cffFont struct {
	data        []byte
	numGlyphs   int
	cidKeyed    bool
	charStrings [][]byte
	gsubrs      [][]byte
	// charStringType is the CharstringType of the top DICT (1 or 2).
	charStringType int
	// private data per font DICT
	fds      []cffPrivate
	fdSelect []byte // per glyph, nil for a single private DICT
	strings  [][]byte

	// name-keyed fonts: glyph names (charset), names to glyphs (the last
	// duplicate wins), and the built-in encoding
	gidName      map[int]string
	nameGID      map[string]int
	sidGID       map[int]int
	encodingKind int // 0 standard, 1 expert, 2 custom
	encoding     [256]int
	// CID-keyed fonts: CIDs to glyphs (the last duplicate wins) and the
	// CIDs of the charset
	cidGID map[int]int
	cids   []int

	widthCache map[int]float64
	// steps bounds the charstring bytes read for the widths of all
	// glyphs, as subroutine calls can blow up the work exponentially.
	steps int
}

// cffWidthSteps is the budget of cffFont.steps.
const cffWidthSteps = 1 << 25

type cffPrivate struct {
	defaultWidthX, nominalWidthX float64
	subrs                        [][]byte
	hasSubrs                     bool
	// fm0 is the first element of the font matrix of the font DICT and
	// defaultFM tells that the matrix is the default one, which veraPDF
	// does not apply.
	fm0       float64
	defaultFM bool
}

// cffGlyphName mirrors CFFFileBaseParser.getStringBySID.
func (f *cffFont) stringBySID(sid int) (string, bool) {
	switch {
	case sid < 0:
		return "", false
	case sid < len(vpCFFStandardStrings):
		return vpCFFStandardStrings[sid], true
	case sid-len(vpCFFStandardStrings) < len(f.strings):
		return string(f.strings[sid-len(vpCFFStandardStrings)]), true
	}
	return "", false
}

var defaultFontMatrix = [6]float64{0.001, 0, 0, 0.001, 0, 0}

// fontMatrix reads a FontMatrix operand list; ok is false if it is absent.
func fontMatrix(ops []float64) ([6]float64, bool) {
	var m [6]float64
	if len(ops) < 6 {
		return defaultFontMatrix, false
	}
	for i := range m {
		m[i] = float64(float32(ops[i]))
	}
	return m, true
}

func isDefaultFontMatrix(m [6]float64) bool {
	for i := range m {
		if float32(m[i]) != float32(defaultFontMatrix[i]) {
			return false
		}
	}
	return true
}

var errCFF = errors.New("invalid CFF font program")

func cffIndex(d []byte, off int) ([][]byte, int, error) {
	count, ok := u16(d, off)
	if !ok {
		return nil, 0, errCFF
	}
	if count == 0 {
		return nil, off + 2, nil
	}
	if off+3 > len(d) {
		return nil, 0, errCFF
	}
	offSize := int(d[off+2])
	if offSize < 1 || offSize > 4 {
		return nil, 0, errCFF
	}
	offs := make([]int, count+1)
	p := off + 3
	for i := range count + 1 {
		if p+offSize > len(d) {
			return nil, 0, errCFF
		}
		v := 0
		for j := range offSize {
			v = v<<8 | int(d[p+j])
		}
		offs[i] = v
		p += offSize
	}
	dataStart := p - 1
	items := make([][]byte, count)
	for i := range count {
		s, e := dataStart+offs[i], dataStart+offs[i+1]
		if s < dataStart || e < s || e > len(d) {
			return nil, 0, errCFF
		}
		items[i] = d[s:e]
	}
	return items, dataStart + offs[count], nil
}

// cffDict parses a DICT into operator → operands. Two-byte operators are
// keyed as 1200+second byte.
func cffDict(d []byte) map[int][]float64 {
	res := map[int][]float64{}
	var ops []float64
	for i := 0; i < len(d); {
		b := d[i]
		switch {
		case b <= 21:
			op := int(b)
			i++
			if b == 12 && i < len(d) {
				op = 1200 + int(d[i])
				i++
			}
			res[op] = ops
			ops = nil
		case b == 28:
			if i+3 > len(d) {
				return res
			}
			ops = append(ops, float64(int16(uint16(d[i+1])<<8|uint16(d[i+2]))))
			i += 3
		case b == 29:
			if i+5 > len(d) {
				return res
			}
			ops = append(ops, float64(int32(uint32(d[i+1])<<24|uint32(d[i+2])<<16|uint32(d[i+3])<<8|uint32(d[i+4]))))
			i += 5
		case b == 30:
			// real number in nibbles
			i++
			s := []byte{}
		nibbles:
			for i < len(d) {
				for _, n := range []byte{d[i] >> 4, d[i] & 15} {
					switch {
					case n <= 9:
						s = append(s, '0'+n)
					case n == 0xa:
						s = append(s, '.')
					case n == 0xb:
						s = append(s, 'E')
					case n == 0xc:
						s = append(s, 'E', '-')
					case n == 0xe:
						s = append(s, '-')
					case n == 0xf:
						i++
						break nibbles
					}
				}
				i++
			}
			ops = append(ops, parseFloat(string(s)))
		case b >= 32 && b <= 246:
			ops = append(ops, float64(int(b)-139))
			i++
		case b >= 247 && b <= 250:
			if i+2 > len(d) {
				return res
			}
			ops = append(ops, float64((int(b)-247)*256+int(d[i+1])+108))
			i += 2
		case b >= 251 && b <= 254:
			if i+2 > len(d) {
				return res
			}
			ops = append(ops, float64(-(int(b)-251)*256-int(d[i+1])-108))
			i += 2
		default:
			i++
		}
		if len(ops) > 48 {
			ops = ops[:48]
		}
	}
	return res
}

func parseFloat(s string) float64 {
	var mant, exp float64
	neg, expNeg := false, false
	frac := 0.0
	inExp := false
	scale := 0.1
	seenDot := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch {
		case ch == '-' && !inExp:
			neg = true
		case ch == '-' && inExp:
			expNeg = true
		case ch == '.':
			seenDot = true
		case ch == 'E':
			inExp = true
		case ch >= '0' && ch <= '9':
			v := float64(ch - '0')
			switch {
			case inExp:
				exp = exp*10 + v
			case seenDot:
				frac += v * scale
				scale /= 10
			default:
				mant = mant*10 + v
			}
		}
	}
	r := mant + frac
	if expNeg {
		exp = -exp
	}
	r *= math.Pow(10, exp)
	if neg {
		r = -r
	}
	return r
}

func first(ops []float64, def float64) float64 {
	if len(ops) > 0 {
		return ops[0]
	}
	return def
}

func parseFDSelect(d []byte, off, n int) []byte {
	if off <= 0 || off >= len(d) {
		return nil
	}
	sel := make([]byte, n)
	switch d[off] {
	case 0:
		if off+1+n > len(d) {
			return nil
		}
		copy(sel, d[off+1:off+1+n])
	case 3:
		nr, ok := u16(d, off+1)
		if !ok {
			return nil
		}
		p := off + 3
		for range nr {
			firstG, ok1 := u16(d, p)
			next, ok2 := u16(d, p+3)
			if !ok1 || !ok2 || p+2 >= len(d) {
				break
			}
			fd := d[p+2]
			for g := firstG; g < next && g < n; g++ {
				sel[g] = fd
			}
			p += 3
		}
	}
	return sel
}

// parseCFF reads a bare CFF font program. An error means that veraPDF's
// parser would fail as well, for example on string IDs beyond the String
// INDEX or unknown charset formats.
func parseCFF(d []byte) (*cffFont, error) {
	if len(d) < 4 {
		return nil, errCFF
	}
	hdrSize := int(d[2])
	_, p, err := cffIndex(d, hdrSize) // Name INDEX
	if err != nil {
		return nil, err
	}
	tops, p, err := cffIndex(d, p)
	if err != nil || len(tops) == 0 {
		return nil, errCFF
	}
	strs, p, err := cffIndex(d, p) // String INDEX
	if err != nil {
		return nil, err
	}
	gsubrs, _, err := cffIndex(d, p)
	if err != nil {
		return nil, err
	}
	top := cffDict(tops[0])
	f := &cffFont{data: d, gsubrs: gsubrs, strings: strs, charStringType: int(first(top[1206], 2)), widthCache: map[int]float64{}, steps: cffWidthSteps}
	topFM, hasTopFM := fontMatrix(top[1207])
	csOff := int(first(top[17], 0))
	if csOff <= 0 {
		return nil, errCFF
	}
	f.charStrings, _, err = cffIndex(d, csOff)
	if err != nil {
		return nil, err
	}
	f.numGlyphs = len(f.charStrings)
	_, f.cidKeyed = top[1230]
	if f.cidKeyed {
		fdArrOff := int(first(top[1236], 0))
		fdDicts, _, err := cffIndex(d, fdArrOff)
		if err != nil {
			return nil, err
		}
		for _, fd := range fdDicts {
			fdd := cffDict(fd)
			pr := f.private(fdd[18])
			fdFM, hasFD := fontMatrix(fdd[1207])
			m := defaultFontMatrix
			switch {
			case hasTopFM && hasFD:
				m = [6]float64{topFM[0]*fdFM[0] + topFM[1]*fdFM[2], topFM[0]*fdFM[1] + topFM[1]*fdFM[3],
					topFM[2]*fdFM[0] + topFM[3]*fdFM[2], topFM[2]*fdFM[1] + topFM[3]*fdFM[3], 0, 0}
			case hasTopFM:
				m = topFM
			case hasFD:
				m = fdFM
			}
			pr.fm0, pr.defaultFM = m[0], isDefaultFontMatrix(m)
			f.fds = append(f.fds, pr)
		}
		f.fdSelect = parseFDSelect(d, int(first(top[1237], 0)), f.numGlyphs)
		if err := f.readCIDCharset(int(first(top[15], 0))); err != nil {
			return nil, err
		}
		return f, nil
	}
	pr := f.private(top[18])
	pr.fm0, pr.defaultFM = topFM[0], isDefaultFontMatrix(topFM)
	f.fds = []cffPrivate{pr}
	if err := f.readCharset(int(first(top[15], 0))); err != nil {
		return nil, err
	}
	f.readEncoding(int(first(top[16], 0)))
	return f, nil
}

func (f *cffFont) private(ops []float64) cffPrivate {
	var pr cffPrivate
	if len(ops) < 2 {
		return pr
	}
	size, off := int(ops[0]), int(ops[1])
	if off < 0 || size < 0 || off > len(f.data) || size > len(f.data)-off {
		return pr
	}
	pd := cffDict(f.data[off : off+size])
	pr.defaultWidthX = first(pd[20], 0)
	pr.nominalWidthX = first(pd[21], 0)
	if so, ok := pd[19]; ok && len(so) > 0 {
		pr.subrs, _, _ = cffIndex(f.data, off+int(so[0]))
		pr.hasSubrs = true
	}
	return pr
}

// readCharset mirrors CFFType1FontProgram.readCharSet.
func (f *cffFont) readCharset(off int) error {
	f.gidName = map[int]string{0: ".notdef"}
	f.nameGID = map[string]int{".notdef": 0}
	f.sidGID = map[int]int{0: 0}
	set := func(sid, gid int) error {
		name, ok := f.stringBySID(sid)
		if !ok {
			return errCFF
		}
		f.sidGID[sid] = gid
		f.nameGID[name] = gid
		f.gidName[gid] = name
		return nil
	}
	predefined := func(names []string) error {
		if f.numGlyphs > len(names) {
			return errCFF
		}
		for g := range f.numGlyphs {
			f.nameGID[names[g]] = g
			f.gidName[g] = names[g]
		}
		for sid, n := range vpCFFStandardStrings {
			if g, ok := f.nameGID[n]; ok {
				f.sidGID[sid] = g
			}
		}
		return nil
	}
	switch off {
	case 0:
		return predefined(vpCFFISOAdobe[:])
	case 1:
		return predefined(vpCFFExpert[:])
	case 2:
		return predefined(vpCFFExpertSubset[:])
	}
	if off < 0 || off >= len(f.data) {
		return errCFF
	}
	d := f.data
	p := off + 1
	switch d[off] {
	case 0:
		for g := 1; g < f.numGlyphs; g++ {
			sid, ok := u16(d, p)
			if !ok {
				return errCFF
			}
			p += 2
			if err := set(sid, g); err != nil {
				return err
			}
		}
	case 1, 2:
		for g := 1; g < f.numGlyphs; {
			firstSID, ok := u16(d, p)
			if !ok {
				return errCFF
			}
			var left int
			if d[off] == 1 {
				if p+2 >= len(d) {
					return errCFF
				}
				left = int(d[p+2])
				p += 3
			} else {
				if left, ok = u16(d, p+2); !ok {
					return errCFF
				}
				p += 4
			}
			for j := 0; j <= left; j++ {
				if err := set(firstSID+j, g); err != nil {
					return err
				}
				g++
			}
		}
	default:
		return errCFF
	}
	return nil
}

// readCIDCharset reads the charset of a CID-keyed font: glyph index to
// CID.
func (f *cffFont) readCIDCharset(off int) error {
	f.cidGID = map[int]int{0: 0}
	f.cids = []int{0}
	set := func(cid, gid int) {
		f.cidGID[cid] = gid
		f.cids = append(f.cids, cid)
	}
	if off <= 2 {
		for g := 1; g < f.numGlyphs; g++ {
			set(g, g)
		}
		return nil
	}
	if off >= len(f.data) {
		return errCFF
	}
	d := f.data
	p := off + 1
	switch d[off] {
	case 0:
		for g := 1; g < f.numGlyphs; g++ {
			cid, ok := u16(d, p)
			if !ok {
				return errCFF
			}
			p += 2
			set(cid, g)
		}
	case 1, 2:
		for g := 1; g < f.numGlyphs; {
			firstCID, ok := u16(d, p)
			if !ok {
				return errCFF
			}
			var left int
			if d[off] == 1 {
				if p+2 >= len(d) {
					return errCFF
				}
				left = int(d[p+2])
				p += 3
			} else {
				if left, ok = u16(d, p+2); !ok {
					return errCFF
				}
				p += 4
			}
			for j := 0; j <= left; j++ {
				set(firstCID+j, g)
				g++
			}
		}
	default:
		// veraPDF knows only CID 0 then
	}
	return nil
}

// readEncoding mirrors CFFType1FontProgram.readEncoding: codes map to
// glyph indices; supplements map codes to the glyphs of string IDs.
func (f *cffFont) readEncoding(off int) {
	switch off {
	case 0:
		f.encodingKind = 0
		return
	case 1:
		f.encodingKind = 1
		return
	}
	f.encodingKind = 2
	d := f.data
	if off < 0 || off >= len(d) {
		return
	}
	format := d[off]
	p := off + 1
	card8 := func() int {
		if p < len(d) {
			p++
			return int(d[p-1])
		}
		p++
		return 0
	}
	switch format &^ 0x80 {
	case 0:
		n := card8()
		for i := range n {
			f.encoding[card8()] = i + 1
		}
	case 1:
		n := card8()
		ptr := 1
		for range n {
			firstCode, left := card8(), card8()
			for j := 0; j <= left; j++ {
				if firstCode+j < 256 {
					f.encoding[firstCode+j] = ptr
				}
				ptr++
			}
		}
	default:
		return
	}
	if format&0x80 != 0 {
		n := card8()
		for range n {
			code := card8()
			sid, _ := u16(d, p)
			p += 2
			f.encoding[code] = f.sidGID[sid]
		}
	}
}

// builtinName mirrors CFFType1FontProgram.getGlyphName.
func (f *cffFont) builtinName(code int) string {
	switch {
	case code < 0 || code > 255:
		return ".notdef"
	case f.encodingKind == 0:
		return vpCFFStandardStrings[vpCFFStandardEncoding[code]]
	case f.encodingKind == 1:
		return vpCFFStandardStrings[vpCFFExpertEncoding[code]]
	}
	if n, ok := f.gidName[f.encoding[code]]; ok {
		return n
	}
	return ".notdef"
}

// hasName mirrors CFFType1FontProgram.containsGlyph.
func (f *cffFont) hasName(name string) bool {
	_, ok := f.nameGID[name]
	return ok
}

// widthByName mirrors CFFType1FontProgram.getWidth(String): a name that
// is not in the charset gets the width of glyph 0.
func (f *cffFont) widthByName(name string) float64 {
	g, ok := f.nameGID[name]
	if !ok || g >= f.numGlyphs {
		g = 0
	}
	return f.width(g)
}

// widthByCode mirrors CFFType1FontProgram.getWidth(int).
func (f *cffFont) widthByCode(code int) float64 {
	if f.encodingKind == 2 && code >= 0 && code < 256 {
		g := f.encoding[code]
		if g >= f.numGlyphs {
			g = 0
		}
		return f.width(g)
	}
	return f.widthByName(f.builtinName(code))
}

// width mirrors CharStringsWidths.getWidth: the width from the start of
// the charstring, or defaultWidthX, scaled by a font matrix other than
// the default; -1 if the charstring cannot be read, NaN if the step
// budget of the font is used up.
func (f *cffFont) width(gid int) float64 {
	if w, ok := f.widthCache[gid]; ok {
		return w
	}
	w := f.computeWidth(gid)
	f.widthCache[gid] = w
	return w
}

func (f *cffFont) computeWidth(gid int) float64 {
	if gid < 0 || gid >= f.numGlyphs || len(f.fds) == 0 {
		return -1
	}
	pr := f.fds[0]
	if f.fdSelect != nil {
		if gid >= len(f.fdSelect) || int(f.fdSelect[gid]) >= len(f.fds) {
			return -1
		}
		pr = f.fds[f.fdSelect[gid]]
	}
	var w float64
	var found, ok bool
	if f.charStringType == 1 {
		w, found = type1CharStringWidth(f.charStrings[gid], nil)
		ok = true
	} else {
		lbias := 0
		if pr.hasSubrs {
			lbias = subrBias(len(pr.subrs))
		}
		w, found, ok = type2CharStringWidth(f.charStrings[gid], pr.subrs, lbias, f.gsubrs, subrBias(len(f.gsubrs)), &f.steps)
		if f.steps <= 0 {
			return math.NaN()
		}
	}
	if !ok {
		return -1
	}
	res := float32(pr.defaultWidthX)
	if found {
		res = float32(w) + float32(pr.nominalWidthX)
	}
	if !pr.defaultFM {
		res *= float32(pr.fm0) * 1000
	}
	return float64(res)
}

func subrBias(n int) int {
	switch {
	case n < 1240:
		return 107
	case n < 33900:
		return 1131
	}
	return 32768
}

// charStringReader reads bytes of a charstring and the subroutines it
// calls like the stream stack of veraPDF's BaseCharStringParser.
type charStringReader struct {
	streams [][]byte
	steps   int
	// budget, if set, is the step budget of the font; it is 0 after a
	// charstring ran out of steps
	budget *int
}

func (r *charStringReader) next() (byte, bool) {
	for len(r.streams) > 0 {
		top := r.streams[len(r.streams)-1]
		if len(top) == 0 {
			r.streams = r.streams[:len(r.streams)-1]
			continue
		}
		r.streams[len(r.streams)-1] = top[1:]
		r.steps++
		if r.budget != nil {
			*r.budget--
			if *r.budget <= 0 || r.steps >= 1<<20 {
				*r.budget = 0
				return 0, false
			}
		}
		return top[0], r.steps < 1<<20
	}
	return 0, false
}

func (r *charStringReader) push(s []byte) {
	if len(r.streams) < 64 {
		r.streams = append(r.streams, s)
	}
}

// number reads the operands 32 to 254 of both charstring formats.
func (r *charStringReader) number(b byte) (float64, bool) {
	switch {
	case b <= 246:
		return float64(int(b) - 139), true
	case b <= 250:
		n, ok := r.next()
		return float64((int(b)-247)*256 + int(n) + 108), ok
	}
	n, ok := r.next()
	return float64(-(int(b)-251)*256 - int(n) - 108), ok
}

func (r *charStringReader) int32() (int32, bool) {
	var v uint32
	for range 4 {
		b, ok := r.next()
		if !ok {
			return 0, false
		}
		v = v<<8 | uint32(b)
	}
	return int32(v), true
}

// type2CharStringWidth mirrors veraPDF's Type2CharStringParser: the width
// is the first stack value before the first stem, mask, move or endchar
// operator if the stack has one value too many; subroutines are followed,
// and any other operator ends the scan without a width. ok is false where
// veraPDF fails with an index error.
func type2CharStringWidth(cs []byte, lsubrs [][]byte, lbias int, gsubrs [][]byte, gbias int, budget *int) (w float64, found, ok bool) {
	r := &charStringReader{streams: [][]byte{cs}, budget: budget}
	var stack []float64
	for {
		b, more := r.next()
		if !more {
			return 0, false, true
		}
		if b > 31 {
			if b == 255 {
				v, ok := r.int32()
				if !ok {
					return 0, false, true
				}
				stack = append(stack, float64(float32(v))/65536)
			} else {
				v, ok := r.number(b)
				if !ok {
					return 0, false, true
				}
				stack = append(stack, v)
			}
			continue
		}
		switch b {
		case 19, 20, 1, 3, 18, 23:
			if len(stack)%2 == 1 {
				return stack[0], true, true
			}
			return 0, false, true
		case 14:
			if len(stack) > 0 && len(stack) != 4 {
				return stack[0], true, true
			}
			return 0, false, true
		case 4, 22:
			if len(stack) > 1 {
				return stack[0], true, true
			}
			return 0, false, true
		case 21:
			if len(stack) > 2 {
				return stack[0], true, true
			}
			return 0, false, true
		case 28:
			hi, ok1 := r.next()
			lo, ok2 := r.next()
			if !ok1 || !ok2 {
				return 0, false, true
			}
			stack = append(stack, float64(int16(uint16(hi)<<8|uint16(lo))))
		case 10, 29:
			if len(stack) == 0 {
				continue
			}
			n := int(stack[len(stack)-1]) // CFFNumber.getInteger truncates
			stack = stack[:len(stack)-1]
			subrs, bias := lsubrs, lbias
			if b == 29 {
				subrs, bias = gsubrs, gbias
			}
			if len(subrs) > max(n+bias, 0) {
				if n+bias < 0 {
					return 0, false, false
				}
				r.push(subrs[n+bias])
			}
		case 11:
		default:
			return 0, false, true
		}
		if len(stack) > 1024 {
			return 0, false, true
		}
	}
}

// type1CharStringWidth mirrors veraPDF's Type1CharStringParser: it scans
// a decrypted Type 1 charstring for hsbw or sbw, keeping the stack effects
// of the other operators, and asks subrWidth for the width of called
// subroutines.
func type1CharStringWidth(cs []byte, subrWidth func(n int) (float64, bool)) (float64, bool) {
	r := &charStringReader{streams: [][]byte{cs}}
	var stack []float64
	pop := func(n int) {
		stack = stack[:max(0, len(stack)-n)]
	}
	for {
		b, more := r.next()
		if !more {
			return 0, false
		}
		if b > 31 {
			if b == 255 {
				v, ok := r.int32()
				if !ok {
					return 0, false
				}
				stack = append(stack, float64(v))
			} else {
				v, ok := r.number(b)
				if !ok {
					return 0, false
				}
				stack = append(stack, v)
			}
			if len(stack) > 1024 {
				return 0, false
			}
			continue
		}
		if b != 12 {
			switch b {
			case 6, 22, 7, 4:
				pop(1)
			case 5, 21, 1, 3:
				pop(2)
			case 31, 30:
				pop(4)
			case 8:
				pop(6)
			case 13: // hsbw
				if len(stack) == 0 {
					return 0, false
				}
				return stack[len(stack)-1], true
			case 10: // callsubr
				if len(stack) > 0 {
					n := int(stack[len(stack)-1])
					stack = stack[:len(stack)-1]
					if subrWidth != nil {
						if w, ok := subrWidth(n); ok {
							return w, true
						}
					}
				}
			}
			continue
		}
		e, more := r.next()
		if !more {
			return 0, false
		}
		switch e {
		case 33:
			pop(2)
		case 6:
			pop(5)
		case 2, 1:
			pop(6)
		case 17:
			pop(1)
		case 7: // sbw
			pop(1)
			if len(stack) == 0 {
				return 0, false
			}
			return stack[len(stack)-1], true
		case 12: // div
			if len(stack) > 1 {
				a, b := stack[len(stack)-2], stack[len(stack)-1]
				stack = append(stack[:len(stack)-2], float64(float32(a/b)))
			}
		}
	}
}
