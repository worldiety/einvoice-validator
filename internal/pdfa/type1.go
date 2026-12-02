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
	"bytes"
	"regexp"
	"strconv"
)

// type1Font is the part of a Type 1 font program the checks need, read
// like veraPDF's Type1FontProgram.
type type1Font struct {
	// encodingKind is 0 without an Encoding, 1 for StandardEncoding and 2
	// for a custom encoding.
	encodingKind int
	encoding     map[int]string
	// widths maps the names of the glyphs whose width veraPDF finds to
	// their width (an integer, scaled by a font matrix other than the
	// default one).
	widths map[string]float64
}

var (
	fontMatrixRE = regexp.MustCompile(`/FontMatrix\s*\[\s*([-+0-9.eE]+)\s+([-+0-9.eE]+)\s+([-+0-9.eE]+)\s+([-+0-9.eE]+)\s+([-+0-9.eE]+)\s+([-+0-9.eE]+)\s*\]`)
	dupRE        = regexp.MustCompile(`dup\s+(\d+)\s*/([^\s/\[\]{}()<>]+)\s+put`)
	lenIVRE      = regexp.MustCompile(`/lenIV\s+(-?\d+)`)
	subrsRE      = regexp.MustCompile(`/Subrs\s+(\d+)\s+array`)
)

// glyph returns the built-in encoding's glyph name of a code
// (Type1FontProgram.getGlyph); ok is false without an encoding.
func (f *type1Font) glyph(code int) (string, bool) {
	switch f.encodingKind {
	case 1:
		if code >= 0 && code < 256 {
			return vpStandard[code], true
		}
		return ".notdef", true
	case 2:
		n, ok := f.encoding[code]
		return n, ok
	}
	return "", false
}

// hasGlyph mirrors Type1FontProgram.containsGlyph.
func (f *type1Font) hasGlyph(name string) bool {
	_, ok := f.widths[name]
	return ok && name != ".notdef"
}

// parseType1 parses a Type 1 font program (cleartext part followed by the
// binary eexec encrypted part). It returns nil where veraPDF fails: no
// eexec section, hexadecimal eexec data or no CharStrings.
func parseType1(data []byte) *type1Font {
	idx := bytes.Index(data, []byte("eexec"))
	if idx < 0 {
		return nil
	}
	f := &type1Font{widths: map[string]float64{}}
	cleartext := data[:idx]
	scale, defaultFM := 1.0, true
	if m := fontMatrixRE.FindSubmatch(cleartext); m != nil {
		var fm [6]float64
		for i := range fm {
			fm[i], _ = strconv.ParseFloat(string(m[i+1]), 64)
		}
		defaultFM = isDefaultFontMatrix(fm)
		scale = float64(float32(fm[0]) * 1000)
	}
	switch {
	case bytes.Contains(cleartext, []byte("StandardEncoding def")):
		f.encodingKind = 1
	default:
		if m := dupRE.FindAllSubmatch(cleartext, -1); len(m) > 0 {
			f.encodingKind = 2
			f.encoding = map[int]string{}
			for _, x := range m {
				code, _ := strconv.Atoi(string(x[1]))
				f.encoding[code] = string(x[2])
			}
		}
	}
	enc := data[idx+5:]
	for len(enc) > 0 && (enc[0] == '\r' || enc[0] == '\n' || enc[0] == ' ' || enc[0] == '\t') {
		enc = enc[1:]
	}
	if isHexPrefix(enc) {
		return nil
	}
	plain := t1Decrypt(enc, 55665, 4)
	lenIV := 4
	if m := lenIVRE.FindSubmatch(plain); m != nil {
		lenIV, _ = strconv.Atoi(string(m[1]))
	}
	decrypt := func(b []byte) []byte {
		if lenIV < 0 {
			return b
		}
		return t1Decrypt(b, 4330, lenIV)
	}
	subrs := parseSubrs(plain)
	cache := map[int]float64{}
	noWidth := map[int]bool{}
	resolving := map[int]bool{}
	depth := 0
	var subrWidth func(n int) (float64, bool)
	// Type1Subroutines.getWidth: memoized, cycle guarded, at most 100 deep
	subrWidth = func(n int) (float64, bool) {
		if w, ok := cache[n]; ok {
			return w, true
		}
		if noWidth[n] || resolving[n] || depth >= 100 {
			return 0, false
		}
		s, ok := subrs[n]
		if !ok {
			return 0, false
		}
		resolving[n] = true
		depth++
		w, found := type1CharStringWidth(decrypt(s), subrWidth)
		depth--
		delete(resolving, n)
		if found {
			cache[n] = w
		} else {
			noWidth[n] = true
		}
		return w, found
	}
	cs := bytes.Index(plain, []byte("/CharStrings"))
	if cs < 0 {
		return nil
	}
	p := cs + len("/CharStrings")
	// skip "<n> dict dup begin"
	if b := bytes.Index(plain[p:], []byte("begin")); b >= 0 {
		p += b + len("begin")
	}
	for n := 0; n < 65536; n++ {
		for p < len(plain) && isPDFWhite(plain[p]) {
			p++
		}
		if p >= len(plain) || plain[p] != '/' {
			break
		}
		p++
		start := p
		for p < len(plain) && !isPDFWhite(plain[p]) && plain[p] != '/' {
			p++
		}
		name := string(plain[start:p])
		for p < len(plain) && isPDFWhite(plain[p]) {
			p++
		}
		start = p
		for p < len(plain) && plain[p] >= '0' && plain[p] <= '9' {
			p++
		}
		length, err := strconv.Atoi(string(plain[start:p]))
		if err != nil || length < 0 {
			break
		}
		for p < len(plain) && isPDFWhite(plain[p]) {
			p++
		}
		// RD or -| followed by one space
		for p < len(plain) && !isPDFWhite(plain[p]) {
			p++
		}
		p++
		if p+length > len(plain) {
			break
		}
		charString := plain[p : p+length]
		p += length
		// ND, |- or "noaccess def"
		for p < len(plain) && isPDFWhite(plain[p]) {
			p++
		}
		for p < len(plain) && plain[p] != '/' && !bytes.HasPrefix(plain[p:], []byte("end")) {
			p++
		}
		if w, ok := type1CharStringWidth(decrypt(charString), subrWidth); ok {
			if defaultFM {
				f.widths[name] = float64(int64(w))
			} else {
				f.widths[name] = float64(int32(float32(w) * float32(scale)))
			}
		}
		if bytes.HasPrefix(plain[p:], []byte("end")) {
			break
		}
	}
	return f
}

// parseSubrs reads the Subrs array of the private dictionary ("dup i n RD
// <binary> NP"). Like veraPDF's Type1PrivateParser it skips all white
// space after RD.
func parseSubrs(plain []byte) map[int][]byte {
	m := subrsRE.FindSubmatchIndex(plain)
	if m == nil {
		return nil
	}
	count, _ := strconv.Atoi(string(plain[m[2]:m[3]]))
	subrs := map[int][]byte{}
	p := m[1]
	token := func() string {
		for p < len(plain) && isPDFWhite(plain[p]) {
			p++
		}
		start := p
		for p < len(plain) && !isPDFWhite(plain[p]) {
			p++
		}
		return string(plain[start:p])
	}
	for range min(count, 65536) {
		if token() != "dup" {
			break
		}
		num, err1 := strconv.Atoi(token())
		length, err2 := strconv.Atoi(token())
		if err1 != nil || err2 != nil || length < 0 {
			break
		}
		token() // RD or -|
		for p < len(plain) && isPDFWhite(plain[p]) {
			p++
		}
		if p+length > len(plain) {
			break
		}
		subrs[num] = plain[p : p+length]
		p += length
		if token() == "noaccess" {
			token() // put
		}
	}
	return subrs
}

func isHexPrefix(b []byte) bool {
	if len(b) < 4 {
		return false
	}
	for _, c := range b[:4] {
		if _, ok := hexDigit(c); !ok {
			return false
		}
	}
	return true
}

// t1Decrypt decrypts eexec or charstring data and drops the first skip
// bytes.
func t1Decrypt(data []byte, r uint16, skip int) []byte {
	const c1, c2 = 52845, 22719
	out := make([]byte, len(data))
	for i, c := range data {
		out[i] = c ^ byte(r>>8)
		r = (uint16(c)+r)*c1 + c2
	}
	if skip > len(out) {
		return nil
	}
	return out[skip:]
}
