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
	"bytes"
	"slices"
	"strconv"

	"github.com/worldiety/einvoice-validator/internal/pdf"
)

// checkSignatures checks the signature dictionaries of signature fields
// (6.4.3). Like veraPDF (GFPDSignatureField) only the values of the
// interactive form fields of type Sig are checked.
func (c *checker) checkSignatures() {
	af := c.dict(c.doc.Catalog().Get("AcroForm"))
	if af == nil {
		return
	}
	checked := map[pdf.Ref]bool{}
	visited := map[pdf.Ref]bool{}
	var walk func(f pdf.Object, depth int)
	walk = func(f pdf.Object, depth int) {
		if depth > 32 {
			return
		}
		if r, ok := f.(pdf.Ref); ok {
			if visited[r] {
				return
			}
			visited[r] = true
		}
		d := c.dict(f)
		if d == nil {
			return
		}
		if c.fieldType(d) == "Sig" {
			v := d.Get("V")
			if sig, ok := c.resolve(v).(pdf.Dict); ok {
				r, indirect := v.(pdf.Ref)
				if !indirect || !checked[r] {
					checked[r] = indirect
					c.checkSignature(sig, v)
				}
			}
		}
		for _, k := range c.array(d.Get("Kids")) {
			walk(k, depth+1)
		}
	}
	for _, f := range c.array(af.Get("Fields")) {
		walk(f, 0)
	}
}

func (c *checker) checkSignature(d pdf.Dict, v pdf.Object) {
	l := loc(v, "signature")
	if !c.byteRangeCoversDocument(d, v) {
		c.fail("6.4.3-1", l, "ByteRange %s", pdf.Format(d.Get("ByteRange")))
	}
	contents, ok := c.resolve(d.Get("Contents")).(pdf.String)
	if !ok {
		return
	}
	certs, signers := parsePKCS7(contents.Value)
	if certs == 0 {
		c.fail("6.4.3-2", l, "the Contents hold no PKCS#7 signed data with a certificate")
	}
	if signers != 1 {
		c.fail("6.4.3-3", l, "%d SignerInfo structures", signers)
	}
}

// byteRangeCoversDocument mirrors GFPDSignature.
// getdoesByteRangeCoverEntireDocument with veraPDF's SignatureParser: the
// ByteRange must start at 0, leave out exactly the Contents value of the
// signature dictionary as written in the file, and end at the first
// %%EOF (preceded by an end-of-line marker, outside streams) after the
// first cross-reference section following the Contents, optionally
// including the end-of-line marker after it; if that %%EOF ends the file
// with its end-of-line marker, the range must include the marker.
func (c *checker) byteRangeCoversDocument(d pdf.Dict, v pdf.Object) bool {
	br := c.array(d.Get("ByteRange"))
	if len(br) < 4 {
		return false
	}
	var got [4]int64
	for i, o := range br[:4] {
		n, ok := pdf.AsNumber(c.resolve(o))
		if !ok {
			return false
		}
		got[i] = int64(int32(int64(n)))
	}
	ref, ok := v.(pdf.Ref)
	if !ok {
		return false
	}
	ind, err := c.doc.Indirect(ref.Num)
	if err != nil || ind.Offset < 0 {
		return false
	}
	data := c.doc.Data()
	sp := &sigScanner{data: data, pos: int(ind.Offset), objOffset: c.objectOffset}
	start, end, ok := sp.contentsRange()
	if !ok {
		return false
	}
	want := [3]int64{0, start, end}
	for i := range 3 {
		if got[i] != want[i] {
			return false
		}
	}
	xref := end
	var offs []int64
	for _, s := range c.doc.XRefSections() {
		offs = append(offs, s.Offset)
	}
	slices.Sort(offs)
	for _, o := range offs {
		if o > end {
			xref = o
			break
		}
	}
	eof, floating, streamEnd := nextEOF(data, xref)
	last := eof - end
	if streamEnd {
		return got[3] == last
	}
	return got[3] >= last-floating && got[3] <= last
}

func (c *checker) objectOffset(num int) (int, bool) {
	ind, err := c.doc.Indirect(num)
	if err != nil || ind.Offset < 0 {
		return 0, false
	}
	return int(ind.Offset), true
}

// sigScanner reads a signature dictionary in the file like veraPDF's
// SignatureParser to find the position of its Contents value.
type sigScanner struct {
	data      []byte
	pos       int
	objOffset func(num int) (int, bool)
	depth     int
}

func (s *sigScanner) peek() int {
	if s.pos < len(s.data) {
		return int(s.data[s.pos])
	}
	return -1
}

func (s *sigScanner) skipSpaces() {
	for s.pos < len(s.data) {
		switch b := s.data[s.pos]; {
		case isPDFWhite(b):
			s.pos++
		case b == '%':
			for s.pos < len(s.data) && s.data[s.pos] != '\n' && s.data[s.pos] != '\r' {
				s.pos++
			}
		default:
			return
		}
	}
}

func isDelimiter(b byte) bool { return bytes.IndexByte([]byte("()<>[]{}/%"), b) >= 0 }

// object skips one PDF object and reports whether it is an integer.
func (s *sigScanner) object() (isInt bool, ok bool) {
	s.skipSpaces()
	if s.pos >= len(s.data) {
		return false, false
	}
	s.depth++
	defer func() { s.depth-- }()
	if s.depth > 64 {
		return false, false
	}
	switch b := s.data[s.pos]; {
	case b == '(':
		nest := 0
		for s.pos < len(s.data) {
			switch s.data[s.pos] {
			case '\\':
				s.pos++
			case '(':
				nest++
			case ')':
				nest--
				if nest == 0 {
					s.pos++
					return false, true
				}
			}
			s.pos++
		}
		return false, false
	case b == '<' && s.pos+1 < len(s.data) && s.data[s.pos+1] == '<':
		s.pos += 2
		for {
			s.skipSpaces()
			if s.pos+1 < len(s.data) && s.data[s.pos] == '>' && s.data[s.pos+1] == '>' {
				s.pos += 2
				return false, true
			}
			if _, ok := s.object(); !ok {
				return false, false
			}
		}
	case b == '<':
		end := bytes.IndexByte(s.data[s.pos:], '>')
		if end < 0 {
			return false, false
		}
		s.pos += end + 1
		return false, true
	case b == '[':
		s.pos++
		for {
			s.skipSpaces()
			if s.peek() == ']' {
				s.pos++
				return false, true
			}
			if _, ok := s.object(); !ok {
				return false, false
			}
		}
	case b == '/':
		s.pos++
		for s.pos < len(s.data) && !isPDFWhite(s.data[s.pos]) && !isDelimiter(s.data[s.pos]) {
			s.pos++
		}
		return false, true
	}
	start := s.pos
	for s.pos < len(s.data) && !isPDFWhite(s.data[s.pos]) && !isDelimiter(s.data[s.pos]) {
		s.pos++
	}
	if s.pos == start {
		return false, false
	}
	_, err := strconv.ParseInt(string(s.data[start:s.pos]), 10, 64)
	return err == nil, true
}

func (s *sigScanner) isDigit() bool { p := s.peek(); return p >= '0' && p <= '9' }

// contentsRange returns the offsets before and after the Contents value.
func (s *sigScanner) contentsRange() (int64, int64, bool) {
	// skip "n g obj"
	for range 3 {
		if _, ok := s.object(); !ok {
			return 0, 0, false
		}
	}
	s.skipSpaces()
	if !bytes.HasPrefix(s.data[s.pos:], []byte("<<")) {
		return 0, 0, false
	}
	s.pos += 2
	for range 10000 {
		s.skipSpaces()
		switch s.peek() {
		case '>':
			return 0, 0, true // no Contents: veraPDF compares with 0
		case '/':
		default:
			if _, ok := s.object(); !ok {
				return 0, 0, false
			}
			continue
		}
		keyStart := s.pos
		s.object()
		key := string(s.data[keyStart+1 : s.pos])
		if key != "Contents" {
			s.object()
			s.skipSpaces()
			if s.isDigit() {
				s.object()
				s.skipSpaces()
				if s.peek() != 'R' {
					return 0, 0, false
				}
				s.pos++
			}
			continue
		}
		return s.signatureValue()
	}
	return 0, 0, false
}

// signatureValue mirrors SignatureParser.parseSignatureValue, which
// follows an indirect Contents value to its object.
func (s *sigScanner) signatureValue() (int64, int64, bool) {
	if s.depth > 16 {
		return 0, 0, false
	}
	s.skipSpaces()
	start := s.pos
	isInt, ok := s.object()
	if !ok {
		return 0, 0, false
	}
	end := s.pos
	s.skipSpaces()
	if !s.isDigit() {
		return int64(start), int64(end), true
	}
	genInt, ok := s.object()
	if !ok {
		return 0, 0, false
	}
	s.skipSpaces()
	switch s.peek() {
	case 'R':
		if !isInt || !genInt {
			return 0, 0, false
		}
		num, _ := strconv.Atoi(string(s.data[start:end]))
		off, ok := s.objOffset(num)
		if !ok {
			return 0, 0, false
		}
		s.pos = off
		s.depth++
		defer func() { s.depth-- }()
		return s.signatureValue()
	case 'o':
		if !bytes.HasPrefix(s.data[s.pos:], []byte("obj")) {
			return 0, 0, false
		}
		s.pos += 3
		s.skipSpaces()
		start = s.pos
		if _, ok := s.object(); !ok {
			return 0, 0, false
		}
		return int64(start), int64(s.pos), true
	}
	return 0, 0, false
}

// nextEOF mirrors SignatureParser.getOffsetOfNextEOF: it scans from off
// for "%%EOF" directly after an end-of-line marker, skipping stream
// data, and returns the offset after it including a following CR, LF or
// CR LF (or the file length if there is none), the number of those
// end-of-line bytes and whether the file ends there.
func nextEOF(data []byte, off int64) (int64, int64, bool) {
	n := len(data)
	if off < 0 || off >= int64(n) {
		return int64(n), 0, true
	}
	window := func(p int) []byte { return data[p:min(p+5, n)] }
	found := func(start int) bool {
		return start > 0 && bytes.Equal(window(start), []byte("%%EOF")) && (data[start-1] == '\n' || data[start-1] == '\r')
	}
	pos := int(off) + 1 // the parser reads one byte ahead of the window
	start := int(off)
	inStream := false
	for inStream || !found(start) {
		kw := []byte("stream")
		if inStream {
			kw = []byte("endstream")
		}
		if bytes.HasPrefix(data[min(pos, n):], kw) {
			inStream = !inStream
			pos += len(kw)
			start = -1
			if pos >= n {
				return int64(n), 0, true
			}
			continue
		}
		start = pos
		if pos+5 >= n {
			return int64(n), 0, true
		}
		pos++
	}
	res := int64(start + 5)
	floating := int64(0)
	p := start + 5
	next := -1
	if p < n {
		next = int(data[p])
	}
	switch next {
	case '\n':
		res++
		floating++
		p++
	case '\r':
		res++
		floating++
		p++
		if p < n && data[p] == '\n' {
			res++
			floating++
			p++
		}
	}
	return res, floating, p >= n
}

func hexDigit(b byte) (byte, bool) {
	switch {
	case b >= '0' && b <= '9', b >= 'a' && b <= 'f', b >= 'A' && b <= 'F':
		return b, true
	}
	return 0, false
}

func isPDFWhite(b byte) bool {
	return b == 0 || b == '\t' || b == '\n' || b == '\f' || b == '\r' || b == ' '
}
