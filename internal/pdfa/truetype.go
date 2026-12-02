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
	"encoding/binary"
	"errors"
)

// trueType is the part of a TrueType or OpenType font program the checks
// need, read like veraPDF's TrueTypeFontParser.
type trueType struct {
	// numGlyphs comes from maxp, or is numberOfHMetrics without maxp.
	numGlyphs int
	// unitsPerEm is 2048 if there is no head table.
	unitsPerEm int
	// hmetrics are the advance widths of the numberOfHMetrics entries of
	// hmtx.
	hmetrics []uint16
	cmaps    []ttCmap
	// postNames maps glyph names of a post table of format 2.0 or 2.5 to
	// glyph indices (the last duplicate wins).
	postNames map[string]int
	// hasMaxp and hasCmapTable tell that the tables exist.
	hasMaxp, hasCmapTable bool
}

// parsePost reads the glyph names of a post table like veraPDF's
// TrueTypePostTable: formats 2.0 and 2.5 only, with veraPDF's standard
// Macintosh names.
func parsePost(post []byte) map[string]int {
	format, ok := u32(post, 0)
	if !ok {
		return nil
	}
	names := map[string]int{}
	switch format {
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
			switch {
			case idx < len(vpMacGlyphNames):
				names[vpMacGlyphNames[idx]] = g
			case idx-len(vpMacGlyphNames) < len(custom):
				names[custom[idx-len(vpMacGlyphNames)]] = g
			}
		}
	case 0x00025000:
		n, ok := u16(post, 32)
		if !ok {
			return nil
		}
		for g := range n {
			if 34+g >= len(post) {
				break
			}
			if idx := g + int(int8(post[34+g])); idx >= 0 && idx < len(vpMacGlyphNames) {
				names[vpMacGlyphNames[idx]] = g
			}
		}
	default:
		return nil
	}
	return names
}

// ttCmap is a cmap subtable. Like veraPDF's TrueTypeCmapTable only
// formats 0, 4 and 6 map codes; other formats are present but empty.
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

// parseTrueType parses the tables cmap, head, hhea, hmtx, maxp and post.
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
	tt := &trueType{unitsPerEm: 2048}
	if head := tables["head"]; head != nil {
		tt.unitsPerEm, _ = u16(head, 18)
	}
	nh := 0
	if hhea := tables["hhea"]; hhea != nil {
		nh, _ = u16(hhea, 34)
	}
	if maxp := tables["maxp"]; maxp != nil {
		tt.hasMaxp = true
		tt.numGlyphs, _ = u16(maxp, 4)
	} else {
		tt.numGlyphs = nh
	}
	if hmtx := tables["hmtx"]; hmtx != nil {
		tt.hmetrics = make([]uint16, 0, nh)
		for i := range nh {
			v, ok := u16(hmtx, 4*i)
			if !ok {
				break
			}
			tt.hmetrics = append(tt.hmetrics, uint16(v))
		}
	}
	tt.postNames = parsePost(tables["post"])
	_, tt.hasCmapTable = tables["cmap"]
	if cm := tables["cmap"]; len(cm) >= 4 {
		n, _ := u16(cm, 2)
		for i := range n {
			rec := 4 + 8*i
			pid, ok1 := u16(cm, rec)
			eid, ok2 := u16(cm, rec+2)
			off, ok3 := u32(cm, rec+4)
			if !ok1 || !ok2 || !ok3 {
				break
			}
			var sub []byte
			if int64(off) < int64(len(cm)) {
				sub = cm[off:]
			}
			tt.cmaps = append(tt.cmaps, ttCmap{platform: uint16(pid), encoding: uint16(eid), data: sub})
		}
	}
	return tt, nil
}

// cmap returns the first subtable for platform and encoding.
func (tt *trueType) cmap(platform, encoding uint16) *ttCmap {
	for i := range tt.cmaps {
		if tt.cmaps[i].platform == platform && tt.cmaps[i].encoding == encoding {
			return &tt.cmaps[i]
		}
	}
	return nil
}

// lookup maps a character code through a cmap subtable like veraPDF's
// map of codes to glyphs: ok reports that the subtable maps the code (to
// a glyph that may be 0). For overlapping format 4 segments the last one
// wins.
func (cm *ttCmap) lookup(code uint32) (gid int, ok bool) {
	d := cm.data
	format, fok := u16(d, 0)
	if !fok {
		return 0, false
	}
	switch format {
	case 0:
		if code < 256 && 6+int(code) < len(d) {
			return int(d[6+code]), true
		}
	case 4:
		segX2, _ := u16(d, 6)
		segs := segX2 / 2
		endOff := 14
		startOff := endOff + segX2 + 2
		deltaOff := startOff + segX2
		rangeOff := deltaOff + segX2
		for i := segs - 1; i >= 0; i-- {
			end, ok1 := u16(d, endOff+2*i)
			start, ok2 := u16(d, startOff+2*i)
			delta, ok3 := u16(d, deltaOff+2*i)
			ro, ok4 := u16(d, rangeOff+2*i)
			if !ok1 || !ok2 || !ok3 || !ok4 || code < uint32(start) || code > uint32(end) {
				continue
			}
			if ro == 0 {
				return (int(code) + delta) % 65536, true
			}
			if start == 65535 || end == 65535 {
				continue
			}
			gi, ok := u16(d, rangeOff+2*i+ro+2*(int(code)-start))
			if !ok {
				return 0, false
			}
			if gi != 0 {
				gi = (gi + delta) % 65536
			}
			return gi, true
		}
	case 6:
		first, _ := u16(d, 6)
		count, _ := u16(d, 8)
		if code >= uint32(first) && code < uint32(first+count) {
			g, ok := u16(d, 10+2*(int(code)-first))
			return g, ok
		}
	}
	return 0, false
}

// glyph returns the glyph a subtable maps a code to, 0 if none.
func (cm *ttCmap) glyph(code uint32) int {
	g, _ := cm.lookup(code)
	return g
}

// sampleCode is the first code veraPDF's parser maps, or -1.
func (cm *ttCmap) sampleCode() int {
	d := cm.data
	format, ok := u16(d, 0)
	if !ok {
		return -1
	}
	switch format {
	case 0:
		if len(d) >= 6+256 {
			return 0
		}
	case 4:
		segX2, _ := u16(d, 6)
		segs := segX2 / 2
		startOff := 14 + segX2 + 2
		rangeOff := startOff + 2*segX2
		for i := range segs {
			end, ok1 := u16(d, 14+2*i)
			start, ok2 := u16(d, startOff+2*i)
			ro, ok3 := u16(d, rangeOff+2*i)
			if !ok1 || !ok2 || !ok3 {
				return -1
			}
			if start <= end && (ro == 0 || start != 65535 && end != 65535) {
				return start
			}
		}
	case 6:
		first, _ := u16(d, 6)
		if count, _ := u16(d, 8); count > 0 {
			return first
		}
	}
	return -1
}

// anyGID mirrors TrueTypeCmapTable.getGID: the glyph of the first
// subtable that maps the code.
func (tt *trueType) anyGID(code uint32) int {
	for i := range tt.cmaps {
		if g, ok := tt.cmaps[i].lookup(code); ok {
			return g
		}
	}
	return 0
}

// width mirrors BaseTrueTypeProgram.getWidthWithCheck: the advance width
// of a glyph in 1000 units per em, computed in float32 as Java does.
func (tt *trueType) width(gid int) float64 {
	scale := float32(1000) / float32(tt.unitsPerEm)
	n := len(tt.hmetrics)
	switch {
	case gid >= 0 && gid < n:
		return float64(float32(tt.hmetrics[gid]) * scale)
	case n == 0:
		return 0
	case gid < tt.numGlyphs:
		return float64(float32(tt.hmetrics[n-1]) * scale)
	}
	return float64(float32(tt.hmetrics[0]) * scale)
}
