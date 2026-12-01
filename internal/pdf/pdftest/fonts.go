package pdftest

import (
	"bytes"
	"encoding/binary"
	"slices"
	"sort"
)

// CmapSubtable describes a cmap subtable of [TrueType]: platform and
// encoding ID and the mapping from character codes to glyph indices.
type CmapSubtable struct {
	Platform, Encoding uint16
	Map                map[uint32]uint16
}

// TrueType builds a minimal TrueType font program with the given advance
// widths (in units of 1000 per em, one per glyph, glyph 0 is .notdef) and
// cmap subtables. All glyphs have empty outlines.
func TrueType(advances []uint16, cmaps ...CmapSubtable) []byte {
	n := len(advances)
	tables := map[string][]byte{}

	head := make([]byte, 54)
	binary.BigEndian.PutUint32(head[0:], 0x00010000)
	binary.BigEndian.PutUint32(head[12:], 0x5F0F3CF5)
	binary.BigEndian.PutUint16(head[18:], 1000) // unitsPerEm
	binary.BigEndian.PutUint16(head[50:], 0)    // short loca
	tables["head"] = head

	hhea := make([]byte, 36)
	binary.BigEndian.PutUint32(hhea[0:], 0x00010000)
	binary.BigEndian.PutUint16(hhea[34:], uint16(n))
	tables["hhea"] = hhea

	hmtx := make([]byte, 4*n)
	for i, a := range advances {
		binary.BigEndian.PutUint16(hmtx[4*i:], a)
	}
	tables["hmtx"] = hmtx

	maxp := make([]byte, 6)
	binary.BigEndian.PutUint32(maxp[0:], 0x00005000)
	binary.BigEndian.PutUint16(maxp[4:], uint16(n))
	tables["maxp"] = maxp

	tables["loca"] = make([]byte, 2*(n+1))
	tables["glyf"] = []byte{}

	var cm bytes.Buffer
	binary.Write(&cm, binary.BigEndian, uint16(0))
	binary.Write(&cm, binary.BigEndian, uint16(len(cmaps)))
	var subs [][]byte
	for _, c := range cmaps {
		subs = append(subs, cmapFormat4(c.Map))
	}
	off := 4 + 8*len(cmaps)
	for i, c := range cmaps {
		binary.Write(&cm, binary.BigEndian, c.Platform)
		binary.Write(&cm, binary.BigEndian, c.Encoding)
		binary.Write(&cm, binary.BigEndian, uint32(off))
		off += len(subs[i])
	}
	for _, s := range subs {
		cm.Write(s)
	}
	tables["cmap"] = cm.Bytes()
	return sfnt(tables)
}

// cmapFormat4 writes a format 4 subtable with one segment per mapping.
func cmapFormat4(m map[uint32]uint16) []byte {
	codes := make([]uint32, 0, len(m))
	for c := range m {
		codes = append(codes, c)
	}
	slices.Sort(codes)
	segs := len(codes) + 1
	var b bytes.Buffer
	w := func(v uint16) { binary.Write(&b, binary.BigEndian, v) }
	w(4)
	w(uint16(16 + 8*segs))
	w(0)
	w(uint16(2 * segs))
	w(0)
	w(0)
	w(0)
	for _, c := range codes {
		w(uint16(c))
	}
	w(0xFFFF)
	w(0)
	for _, c := range codes {
		w(uint16(c))
	}
	w(0xFFFF)
	for _, c := range codes {
		w(m[c] - uint16(c))
	}
	w(1)
	for range segs {
		w(0)
	}
	return b.Bytes()
}

func sfnt(tables map[string][]byte) []byte {
	tags := make([]string, 0, len(tables))
	for t := range tables {
		tags = append(tags, t)
	}
	sort.Strings(tags)
	var b bytes.Buffer
	binary.Write(&b, binary.BigEndian, uint32(0x00010000))
	binary.Write(&b, binary.BigEndian, uint16(len(tags)))
	b.Write(make([]byte, 6))
	off := 12 + 16*len(tags)
	for _, t := range tags {
		b.WriteString(t)
		binary.Write(&b, binary.BigEndian, uint32(0))
		binary.Write(&b, binary.BigEndian, uint32(off))
		binary.Write(&b, binary.BigEndian, uint32(len(tables[t])))
		off += (len(tables[t]) + 3) &^ 3
	}
	for _, t := range tags {
		b.Write(tables[t])
		b.Write(make([]byte, ((len(tables[t])+3)&^3)-len(tables[t])))
	}
	return b.Bytes()
}

// CFF builds a minimal name-keyed CFF font program (FontFile3 /Type1C)
// whose glyphs (after .notdef) have the given custom names and widths.
func CFF(names []string, widths []int) []byte {
	index := func(items [][]byte) []byte {
		var b bytes.Buffer
		binary.Write(&b, binary.BigEndian, uint16(len(items)))
		if len(items) == 0 {
			return b.Bytes()
		}
		b.WriteByte(4)
		off := 1
		binary.Write(&b, binary.BigEndian, uint32(off))
		for _, it := range items {
			off += len(it)
			binary.Write(&b, binary.BigEndian, uint32(off))
		}
		for _, it := range items {
			b.Write(it)
		}
		return b.Bytes()
	}
	num := func(v int) []byte {
		return []byte{29, byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)}
	}
	var strs [][]byte
	for _, n := range names {
		strs = append(strs, []byte(n))
	}
	// charstrings: width endchar (nominalWidthX is 0)
	cs := [][]byte{{byte(139 + 0), 14}}
	for _, w := range widths {
		cs = append(cs, append(type2Num(w), 14))
	}
	// charset format 0
	charset := []byte{0}
	for i := range names {
		sid := 391 + i
		charset = append(charset, byte(sid>>8), byte(sid))
	}
	private := []byte{}
	header := []byte{1, 0, 4, 4}
	nameIdx := index([][]byte{[]byte("Test")})
	strIdx := index(strs)
	gsubrIdx := index(nil)
	// top DICT with fixed size operands so offsets can be computed
	topLen := func() int { return len(index([][]byte{make([]byte, 5+1+5+1+5+5+1)})) }()
	base := len(header) + len(nameIdx) + topLen + len(strIdx) + len(gsubrIdx)
	charsetOff := base
	csOff := charsetOff + len(charset)
	csIdx := index(cs)
	privOff := csOff + len(csIdx)
	var top []byte
	top = append(top, num(charsetOff)...)
	top = append(top, 15)
	top = append(top, num(csOff)...)
	top = append(top, 17)
	top = append(top, num(len(private))...)
	top = append(top, num(privOff)...)
	top = append(top, 18)
	var b bytes.Buffer
	b.Write(header)
	b.Write(nameIdx)
	b.Write(index([][]byte{top}))
	b.Write(strIdx)
	b.Write(gsubrIdx)
	b.Write(charset)
	b.Write(csIdx)
	b.Write(private)
	return b.Bytes()
}

func type2Num(v int) []byte {
	if v >= -107 && v <= 107 {
		return []byte{byte(v + 139)}
	}
	return []byte{28, byte(v >> 8), byte(v)}
}
