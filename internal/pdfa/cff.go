package pdfa

import (
	"errors"
	"math"
)

// cffFont is the part of a CFF font program the checks need.
type cffFont struct {
	data        []byte
	numGlyphs   int
	cidKeyed    bool
	charset     []int // glyph index to SID or CID
	charStrings [][]byte
	gsubrs      [][]byte
	// private data per font DICT
	fds      []cffPrivate
	fdSelect []byte // per glyph, nil for a single private DICT
	scale    float64

	strings        [][]byte
	encodingOffset int
	nameToGID      map[string]int
	nameList       []string
	allNamesKnown  bool
}

// glyphName returns the name of glyph gid of a name-keyed font; ok is
// false if the name is an unknown expert standard string.
func (f *cffFont) glyphName(gid int) (string, bool) {
	if gid < 0 || gid >= len(f.charset) {
		return "", false
	}
	sid := f.charset[gid]
	if sid < 391 {
		n, ok := cffStandardStrings[sid]
		return n, ok
	}
	if i := sid - 391; i < len(f.strings) {
		return string(f.strings[i]), true
	}
	return "", false
}

// names returns the glyph names of a name-keyed font and whether all of
// them are known.
func (f *cffFont) names() ([]string, bool) {
	if f.nameList == nil {
		f.allNamesKnown = true
		f.nameList = []string{}
		for g := range f.numGlyphs {
			n, ok := f.glyphName(g)
			if !ok {
				f.allNamesKnown = false
				continue
			}
			f.nameList = append(f.nameList, n)
		}
	}
	return f.nameList, f.allNamesKnown
}

// gidForName maps a glyph name of a name-keyed font to its glyph index,
// or -1.
func (f *cffFont) gidForName(name string) int {
	if f.nameToGID == nil {
		f.nameToGID = map[string]int{}
		for g := range f.numGlyphs {
			if n, ok := f.glyphName(g); ok {
				if _, dup := f.nameToGID[n]; !dup {
					f.nameToGID[n] = g
				}
			}
		}
	}
	if g, ok := f.nameToGID[name]; ok {
		return g
	}
	return -1
}

type cffPrivate struct {
	defaultWidthX, nominalWidthX float64
	subrs                        [][]byte
	scale                        float64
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

// parseCFF reads a bare CFF font program.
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
	f := &cffFont{data: d, gsubrs: gsubrs, scale: 1, strings: strs}
	f.encodingOffset = int(first(top[16], 0))
	// FontMatrix: the top DICT and the font DICTs of CIDFonts are combined
	// when both are given (as FreeType does); the default is 0.001.
	topFM := 0.0
	if fm, ok := top[1207]; ok && len(fm) >= 1 && fm[0] != 0 {
		topFM = fm[0]
		f.scale = topFM * 1000
	}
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
	f.charset = parseCFFCharset(d, int(first(top[15], 0)), f.numGlyphs)
	if f.cidKeyed {
		fdArrOff := int(first(top[1236], 0))
		fdDicts, _, err := cffIndex(d, fdArrOff)
		if err != nil {
			return nil, err
		}
		for _, fd := range fdDicts {
			fdd := cffDict(fd)
			pr := f.private(fdd[18])
			fdFM := 0.0
			if fm, ok := fdd[1207]; ok && len(fm) >= 1 && fm[0] != 0 {
				fdFM = fm[0]
			}
			switch {
			case topFM != 0 && fdFM != 0:
				pr.scale = topFM * fdFM * 1000
			case topFM != 0:
				pr.scale = topFM * 1000
			case fdFM != 0:
				pr.scale = fdFM * 1000
			default:
				pr.scale = 1
			}
			f.fds = append(f.fds, pr)
		}
		f.fdSelect = parseFDSelect(d, int(first(top[1237], 0)), f.numGlyphs)
	} else {
		f.fds = []cffPrivate{f.private(top[18])}
	}
	return f, nil
}

func (f *cffFont) private(ops []float64) cffPrivate {
	pr := cffPrivate{scale: 1}
	if len(ops) < 2 {
		return pr
	}
	size, off := int(ops[0]), int(ops[1])
	if off < 0 || size < 0 || off+size > len(f.data) {
		return pr
	}
	pd := cffDict(f.data[off : off+size])
	pr.defaultWidthX = first(pd[20], 0)
	pr.nominalWidthX = first(pd[21], 0)
	if so, ok := pd[19]; ok && len(so) > 0 {
		pr.subrs, _, _ = cffIndex(f.data, off+int(so[0]))
	}
	return pr
}

func parseCFFCharset(d []byte, off, n int) []int {
	cs := make([]int, n)
	if off <= 2 {
		for i := range cs {
			cs[i] = i
		}
		return cs
	}
	if off >= len(d) {
		return cs
	}
	format := d[off]
	p := off + 1
	g := 1
	switch format {
	case 0:
		for ; g < n; g++ {
			v, ok := u16(d, p)
			if !ok {
				break
			}
			cs[g] = v
			p += 2
		}
	case 1, 2:
		for g < n {
			firstSID, ok := u16(d, p)
			if !ok {
				break
			}
			var left int
			if format == 1 {
				if p+2 >= len(d) {
					break
				}
				left = int(d[p+2])
				p += 3
			} else {
				left, ok = u16(d, p+2)
				if !ok {
					break
				}
				p += 4
			}
			for j := 0; j <= left && g < n; j++ {
				cs[g] = firstSID + j
				g++
			}
		}
	}
	return cs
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

// gidForCID maps a CID to a glyph index of a CID-keyed font.
func (f *cffFont) gidForCID(cid int) int {
	if !f.cidKeyed {
		if cid < f.numGlyphs {
			return cid
		}
		return -1
	}
	if cid == 0 {
		return 0
	}
	for g, c := range f.charset {
		if g > 0 && c == cid {
			return g
		}
	}
	return -1
}

// width returns the advance width of glyph gid in 1000 units per em.
func (f *cffFont) width(gid int) (float64, bool) {
	if gid < 0 || gid >= f.numGlyphs || len(f.fds) == 0 {
		return 0, false
	}
	pr := f.fds[0]
	if f.fdSelect != nil && gid < len(f.fdSelect) && int(f.fdSelect[gid]) < len(f.fds) {
		pr = f.fds[f.fdSelect[gid]]
	}
	w, explicit, ok := charStringWidth(f.charStrings[gid], pr.subrs, f.gsubrs)
	if !ok {
		return 0, false
	}
	res := pr.defaultWidthX
	if explicit {
		res = pr.nominalWidthX + w
	}
	scale := f.scale
	if f.cidKeyed {
		scale = pr.scale
	}
	return res * scale, true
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

// charStringWidth interprets the start of a Type 2 charstring up to the
// first stack clearing operator and returns the width argument, if any.
func charStringWidth(cs []byte, subrs, gsubrs [][]byte) (w float64, explicit, ok bool) {
	var stack []float64
	nStems := 0
	done := false
	var run func(cs []byte, depth int) bool
	run = func(cs []byte, depth int) bool {
		if depth > 10 {
			return false
		}
		for i := 0; i < len(cs) && !done; {
			b := cs[i]
			switch {
			case b == 28:
				if i+3 > len(cs) {
					return false
				}
				stack = append(stack, float64(int16(uint16(cs[i+1])<<8|uint16(cs[i+2]))))
				i += 3
			case b >= 32 && b <= 246:
				stack = append(stack, float64(int(b)-139))
				i++
			case b >= 247 && b <= 250:
				if i+2 > len(cs) {
					return false
				}
				stack = append(stack, float64((int(b)-247)*256+int(cs[i+1])+108))
				i += 2
			case b >= 251 && b <= 254:
				if i+2 > len(cs) {
					return false
				}
				stack = append(stack, float64(-(int(b)-251)*256-int(cs[i+1])-108))
				i += 2
			case b == 255:
				if i+5 > len(cs) {
					return false
				}
				v := int32(uint32(cs[i+1])<<24 | uint32(cs[i+2])<<16 | uint32(cs[i+3])<<8 | uint32(cs[i+4]))
				stack = append(stack, float64(v)/65536)
				i += 5
			default:
				op := int(b)
				i++
				if b == 12 {
					// escaped operators do not occur before the width
					return false
				}
				switch op {
				case 1, 3, 18, 23: // stems
					if len(stack)%2 == 1 {
						w, explicit = stack[0], true
					}
					nStems += len(stack) / 2
					done = true
				case 19, 20: // hintmask, cntrmask
					if len(stack)%2 == 1 {
						w, explicit = stack[0], true
					}
					done = true
				case 21: // rmoveto
					if len(stack) > 2 {
						w, explicit = stack[0], true
					}
					done = true
				case 22, 4: // hmoveto, vmoveto
					if len(stack) > 1 {
						w, explicit = stack[0], true
					}
					done = true
				case 14: // endchar
					if len(stack) == 1 || len(stack) == 5 {
						w, explicit = stack[0], true
					}
					done = true
				case 10, 29: // callsubr, callgsubr
					if len(stack) == 0 {
						return false
					}
					idx := int(stack[len(stack)-1])
					stack = stack[:len(stack)-1]
					set := subrs
					if op == 29 {
						set = gsubrs
					}
					idx += subrBias(len(set))
					if idx < 0 || idx >= len(set) {
						return false
					}
					if !run(set[idx], depth+1) {
						return false
					}
				case 11: // return
					return true
				default:
					return false
				}
			}
			if len(stack) > 48 {
				return false
			}
		}
		return true
	}
	if !run(cs, 0) || !done {
		return 0, false, false
	}
	return w, explicit, true
}
