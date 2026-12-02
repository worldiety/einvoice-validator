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
	"strconv"
	"strings"
	"sync"

	"github.com/worldiety/einvoice-validator/internal/pdf"
)

// aglNames maps the glyph names of veraPDF's Adobe Glyph List to their
// first code point.
var aglNames = sync.OnceValue(func() map[string]rune {
	m := make(map[string]rune, 4300)
	for line := range strings.Lines(vpAGL) {
		name, hex, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok {
			continue
		}
		if v, err := strconv.ParseUint(hex, 16, 32); err == nil {
			m[name] = rune(v)
		}
	}
	return m
})

// aglCodePoint mirrors AdobeGlyphList.get: an exact lookup without
// decoding uniXXXX or uXXXX names.
func aglCodePoint(name string) (rune, bool) {
	r, ok := aglNames()[name]
	return r, ok
}

// pdfEncodingName mirrors veraPDF's Encoding.getName for the Encoding
// entry of a simple font dictionary: a WinAnsi, MacRoman or MacExpert
// encoding name maps through its table, an encoding dictionary through
// its Differences (the last assignment wins) and then its BaseEncoding if
// that is one of these three; everything else, StandardEncoding included,
// has no name (ok is false), which leaves the code to the font program.
func (c *checker) pdfEncodingName(d pdf.Dict, code int) (string, bool) {
	table := func(n pdf.Name) []string {
		switch n {
		case "WinAnsiEncoding":
			return vpWinAnsi[:]
		case "MacRomanEncoding":
			return vpMacRoman[:]
		case "MacExpertEncoding":
			return vpMacExpert[:]
		}
		return nil
	}
	lookup := func(t []string) (string, bool) {
		switch {
		case t == nil:
			return "", false
		case code < len(t):
			return t[code], true
		}
		return ".notdef", true
	}
	switch e := c.resolve(d.Get("Encoding")).(type) {
	case pdf.Name:
		return lookup(table(e))
	case pdf.Dict:
		if n, ok := c.differences(e)[code]; ok {
			return n, true
		}
		return lookup(table(c.name(e.Get("BaseEncoding"))))
	}
	return "", false
}

// differences mirrors PDFont.getDifferencesFromCosEncoding.
func (c *checker) differences(e pdf.Dict) map[int]string {
	res := map[int]string{}
	idx := 0
	for _, o := range c.array(e.Get("Differences")) {
		switch v := c.resolve(o).(type) {
		case pdf.Integer:
			idx = int(int32(v))
		case pdf.Name:
			if idx != -1 {
				res[idx] = string(v)
				idx++
			}
		}
	}
	return res
}

// type3GlyphName returns the glyph name of a code of a Type 3 font.
func (c *checker) type3GlyphName(f *fontInfo, code byte) string {
	n, _ := c.pdfEncodingName(f.dict, int(code))
	return n
}

// patternTransparent reports a tiling pattern whose content contains
// transparency (GFPDTilingPattern.isContainsTransparency).
func (c *checker) patternTransparent(p pdf.Object) bool {
	if r, ok := p.(pdf.Ref); ok {
		return c.streamTransparency[r]
	}
	return false
}
