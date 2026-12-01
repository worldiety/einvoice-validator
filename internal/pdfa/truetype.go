package pdfa

import (
	"encoding/binary"
	"errors"
)

// trueType is the part of a TrueType or OpenType font program the checks
// need.
type trueType struct {
	numGlyphs  int
	unitsPerEm int
	advances   []uint16
	cmaps      []ttCmap
	loca       []uint32 // glyph offsets, nil if there is no glyf table
	// cffTable is the CFF table of an OpenType font with CFF outlines.
	cffTable []byte
	// postNames maps glyph names of the post table to glyph indices.
	postNames map[string]int
}

// macGlyphNames are the 258 standard Macintosh glyph names of the post
// table.
var macGlyphNames = func() []string {
	names := []string{".notdef", ".null", "nonmarkingreturn"}
	names = append(names, asciiNames...)
	for _, n := range mac128Names {
		if n == "space" {
			n = "nonbreakingspace"
		}
		names = append(names, n)
	}
	return append(names, "Lslash", "lslash", "Scaron", "scaron", "Zcaron", "zcaron", "brokenbar", "Eth", "eth",
		"Yacute", "yacute", "Thorn", "thorn", "minus", "multiply", "onesuperior", "twosuperior", "threesuperior",
		"onehalf", "onequarter", "threequarters", "franc", "Gbreve", "gbreve", "Idotaccent", "Scedilla", "scedilla",
		"Cacute", "cacute", "Ccaron", "ccaron", "dcroat")
}()

// parsePost reads the glyph names of a post table (formats 1 and 2).
func parsePost(post []byte) map[string]int {
	format, ok := u32(post, 0)
	if !ok {
		return nil
	}
	names := map[string]int{}
	switch format {
	case 0x00010000:
		for i, n := range macGlyphNames {
			names[n] = i
		}
	case 0x00020000:
		n, ok := u16(post, 32)
		if !ok {
			return nil
		}
		var custom []string
		for p := 34 + 2*n; p < len(post); {
			l := int(post[p])
			if p+1+l > len(post) {
				break
			}
			custom = append(custom, string(post[p+1:p+1+l]))
			p += 1 + l
		}
		for g := range n {
			idx, ok := u16(post, 34+2*g)
			if !ok {
				break
			}
			var name string
			switch {
			case idx < len(macGlyphNames):
				name = macGlyphNames[idx]
			case idx-len(macGlyphNames) < len(custom):
				name = custom[idx-len(macGlyphNames)]
			default:
				continue
			}
			if _, dup := names[name]; !dup {
				names[name] = g
			}
		}
	default:
		return nil
	}
	return names
}

type ttCmap struct {
	platform, encoding uint16
	data               []byte // the subtable
}

var errTrueType = errors.New("invalid TrueType font program")

func u16(b []byte, off int) (int, bool) {
	if off < 0 || off+2 > len(b) {
		return 0, false
	}
	return int(binary.BigEndian.Uint16(b[off:])), true
}

func u32(b []byte, off int) (uint32, bool) {
	if off < 0 || off+4 > len(b) {
		return 0, false
	}
	return binary.BigEndian.Uint32(b[off:]), true
}

// parseTrueType parses the tables cmap, head, hhea, hmtx, maxp and loca.
func parseTrueType(data []byte) (*trueType, error) {
	if len(data) < 12 {
		return nil, errTrueType
	}
	base := 0
	if string(data[0:4]) == "ttcf" {
		off, ok := u32(data, 12)
		if !ok || int(off) >= len(data) {
			return nil, errTrueType
		}
		base = int(off)
	}
	numTables, ok := u16(data, base+4)
	if !ok || numTables > 512 {
		return nil, errTrueType
	}
	tables := map[string][]byte{}
	for i := range numTables {
		rec := base + 12 + 16*i
		if rec+16 > len(data) {
			return nil, errTrueType
		}
		tag := string(data[rec : rec+4])
		off, _ := u32(data, rec+8)
		length, _ := u32(data, rec+12)
		if uint64(off)+uint64(length) > uint64(len(data)) {
			// tolerate truncated last tables
			if uint64(off) >= uint64(len(data)) {
				continue
			}
			length = uint32(len(data)) - off
		}
		tables[tag] = data[off : off+length]
	}
	tt := &trueType{cffTable: tables["CFF "]}
	if head := tables["head"]; len(head) >= 54 {
		tt.unitsPerEm, _ = u16(head, 18)
	}
	if tt.unitsPerEm == 0 {
		tt.unitsPerEm = 1000
	}
	if maxp := tables["maxp"]; len(maxp) >= 6 {
		tt.numGlyphs, _ = u16(maxp, 4)
	}
	if hhea, hmtx := tables["hhea"], tables["hmtx"]; len(hhea) >= 36 && hmtx != nil {
		nh, _ := u16(hhea, 34)
		n := max(tt.numGlyphs, nh)
		if n > 65536 {
			n = 65536
		}
		tt.advances = make([]uint16, 0, n)
		var last uint16
		for i := range n {
			if i < nh {
				if v, ok := u16(hmtx, 4*i); ok {
					last = uint16(v)
				}
			}
			tt.advances = append(tt.advances, last)
		}
	}
	if head, loca := tables["head"], tables["loca"]; len(head) >= 54 && loca != nil && tables["glyf"] != nil {
		long, _ := u16(head, 50)
		glyfLen := uint32(len(tables["glyf"]))
		for i := 0; i <= tt.numGlyphs; i++ {
			var off uint32
			if long == 1 {
				v, ok := u32(loca, 4*i)
				if !ok {
					break
				}
				off = v
			} else {
				v, ok := u16(loca, 2*i)
				if !ok {
					break
				}
				off = uint32(v) * 2
			}
			tt.loca = append(tt.loca, min(off, glyfLen))
		}
	}
	tt.postNames = parsePost(tables["post"])
	if cm := tables["cmap"]; len(cm) >= 4 {
		n, _ := u16(cm, 2)
		for i := range n {
			rec := 4 + 8*i
			pid, ok1 := u16(cm, rec)
			eid, ok2 := u16(cm, rec+2)
			off, ok3 := u32(cm, rec+4)
			if !ok1 || !ok2 || !ok3 || int(off) >= len(cm) {
				continue
			}
			tt.cmaps = append(tt.cmaps, ttCmap{platform: uint16(pid), encoding: uint16(eid), data: cm[off:]})
		}
	}
	return tt, nil
}

// hasGlyph reports whether glyph gid exists and has an outline (glyph 0
// and empty glyphs such as space count as present if gid is valid).
func (tt *trueType) validGID(gid int) bool { return gid >= 0 && gid < tt.numGlyphs }

// cmap returns the subtable for platform and encoding.
func (tt *trueType) cmap(platform, encoding uint16) *ttCmap {
	for i := range tt.cmaps {
		if tt.cmaps[i].platform == platform && tt.cmaps[i].encoding == encoding {
			return &tt.cmaps[i]
		}
	}
	return nil
}

// lookup maps a character code through a cmap subtable; 0 means not
// mapped.
func (cm *ttCmap) lookup(code uint32) int {
	d := cm.data
	format, ok := u16(d, 0)
	if !ok {
		return 0
	}
	switch format {
	case 0:
		if code < 256 && 6+int(code) < len(d) {
			return int(d[6+code])
		}
	case 4:
		segX2, _ := u16(d, 6)
		segs := segX2 / 2
		endOff := 14
		startOff := endOff + segX2 + 2
		deltaOff := startOff + segX2
		rangeOff := deltaOff + segX2
		// the segments are sorted by end code: binary search for the
		// first segment ending at or after code
		lo, hi := 0, segs
		for lo < hi {
			mid := (lo + hi) / 2
			end, ok := u16(d, endOff+2*mid)
			if !ok {
				return 0
			}
			if uint32(end) < code {
				lo = mid + 1
			} else {
				hi = mid
			}
		}
		if i := lo; i < segs {
			end, ok := u16(d, endOff+2*i)
			if !ok || code > uint32(end) {
				return 0
			}
			start, _ := u16(d, startOff+2*i)
			if code < uint32(start) {
				return 0
			}
			delta, _ := u16(d, deltaOff+2*i)
			ro, _ := u16(d, rangeOff+2*i)
			if ro == 0 {
				return int(uint16(int(code) + delta))
			}
			gi, ok := u16(d, rangeOff+2*i+ro+2*(int(code)-start))
			if !ok || gi == 0 {
				return 0
			}
			return int(uint16(gi + delta))
		}
	case 6:
		first, _ := u16(d, 6)
		count, _ := u16(d, 8)
		if code >= uint32(first) && code < uint32(first+count) {
			g, _ := u16(d, 10+2*(int(code)-first))
			return g
		}
	case 12:
		n, _ := u32(d, 12)
		n = min(n, uint32(max(0, len(d)-16)/12))
		// the groups are sorted by start code
		lo, hi := 0, int(n)
		for lo < hi {
			mid := (lo + hi) / 2
			rec := 16 + 12*mid
			s, _ := u32(d, rec)
			e, _ := u32(d, rec+4)
			switch {
			case code < s:
				hi = mid
			case code > e:
				lo = mid + 1
			default:
				g, _ := u32(d, rec+8)
				return int(g + code - s)
			}
		}
	}
	return 0
}

// advance returns the advance width of a glyph scaled to 1000 units per
// em, and false if unknown.
func (tt *trueType) advance(gid int) (float64, bool) {
	if gid < 0 || gid >= len(tt.advances) {
		return 0, false
	}
	return float64(tt.advances[gid]) * 1000 / float64(tt.unitsPerEm), true
}
