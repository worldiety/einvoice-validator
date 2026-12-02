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
	"math"
	"strings"

	"github.com/worldiety/einvoice-validator/internal/pdf"
)

// cmapInfo describes the CMap of a composite font: the values the CMap
// rules check, read from the CMap program, and veraPDF's CMap model
// (org.verapdf.pd.font.cmap.CMap), which reads the character codes of
// strings and maps them to CIDs.
type cmapInfo struct {
	maxCID  int64
	wmode   int64
	useCMap string

	// unknown marks a CMap whose mappings come from one of veraPDF's
	// predefined CMap resources other than Identity-H and Identity-V;
	// these are not available here, so glyphs shown with such a CMap are
	// not checked.
	unknown bool
	// codespaces in veraPDF's order; invalid ranges have empty bounds
	codespaces []codespace
	shortest   int
	// cidMaps in veraPDF's search order (a later mapping comes first),
	// notdefs in the order of the CMap
	cidMaps []cidMapping
	notdefs []cidMapping
}

type codespace struct {
	lo, hi []byte
}

// cidMapping is a CIDInterval, SingleCIDMapping or NotDefInterval.
type cidMapping struct {
	lo, hi, cid int32
	// notdef maps every code of the range to cid
	notdef bool
}

func (m cidMapping) getCID(code int32) int32 {
	switch {
	case code < m.lo || code > m.hi:
		return -1
	case m.notdef:
		return m.cid
	}
	return m.cid + code - m.lo
}

// newCodespace mirrors the CodeSpace constructor: bounds of different
// lengths or with a lower byte above the upper one give an empty range.
func newCodespace(lo, hi []byte) codespace {
	if len(lo) != len(hi) {
		return codespace{}
	}
	for i := range lo {
		if lo[i] > hi[i] {
			return codespace{}
		}
	}
	return codespace{lo, hi}
}

func (cs codespace) contains(code []byte) bool {
	if len(cs.lo) != len(code) {
		return false
	}
	for i, b := range code {
		if b < cs.lo[i] || b > cs.hi[i] {
			return false
		}
	}
	return true
}

// overlaps mirrors CodeSpace.overlaps.
func (cs codespace) overlaps(o codespace) bool {
	for i := range min(len(cs.lo), len(o.lo)) {
		b1, e1, b2, e2 := cs.lo[i], cs.hi[i], o.lo[i], o.hi[i]
		if (b2 > e1 && e2 > e1) || (b2 < b1 && e2 < b1) {
			return false
		}
	}
	return true
}

func newCMapModel() *cmapInfo { return &cmapInfo{shortest: math.MaxInt} }

func (m *cmapInfo) addCodespace(cs codespace) {
	m.codespaces = append(m.codespaces, cs)
	m.shortest = min(m.shortest, len(cs.lo))
}

// use mirrors CMap.useCMap.
func (m *cmapInfo) use(o *cmapInfo) {
	m.cidMaps = append(m.cidMaps, o.cidMaps...)
	for _, cs := range o.codespaces {
		m.addCodespace(cs)
	}
	m.notdefs = append(m.notdefs, o.notdefs...)
	m.unknown = m.unknown || o.unknown
}

// identityCMap is veraPDF's Identity-H resource (Identity-V uses it):
// two byte codes mapped to the CID of the same value.
func identityCMap() *cmapInfo {
	m := newCMapModel()
	m.addCodespace(codespace{[]byte{0, 0}, []byte{0xFF, 0xFF}})
	m.cidMaps = []cidMapping{{lo: 0, hi: 0xFFFF}}
	return m
}

// veraPDFCMaps are the predefined CMaps veraPDF ships as resources.
var veraPDFCMaps = func() map[string]bool {
	m := map[string]bool{}
	for n := range strings.FieldsSeq(`83pv-RKSJ-H 90ms-RKSJ-H 90ms-RKSJ-V 90msp-RKSJ-H 90msp-RKSJ-V 90pv-RKSJ-H
		90pv-RKSJ-V Add-RKSJ-H Add-RKSJ-V Adobe-CNS1-0 Adobe-CNS1-1 Adobe-CNS1-2 Adobe-CNS1-3 Adobe-CNS1-4
		Adobe-CNS1-5 Adobe-CNS1-6 Adobe-CNS1-7 Adobe-CNS1-UCS2 Adobe-GB1-0 Adobe-GB1-1 Adobe-GB1-2 Adobe-GB1-3
		Adobe-GB1-4 Adobe-GB1-5 Adobe-GB1-6 Adobe-GB1-UCS2 Adobe-Japan1-0 Adobe-Japan1-1 Adobe-Japan1-2
		Adobe-Japan1-3 Adobe-Japan1-4 Adobe-Japan1-5 Adobe-Japan1-6 Adobe-Japan1-7 Adobe-Japan1-UCS2
		Adobe-Japan2-0 Adobe-KR-0 Adobe-KR-1 Adobe-KR-2 Adobe-KR-3 Adobe-KR-4 Adobe-KR-5 Adobe-KR-6 Adobe-KR-7
		Adobe-KR-8 Adobe-KR-9 Adobe-KR-UCS2 Adobe-Korea1-0 Adobe-Korea1-1 Adobe-Korea1-2 Adobe-Korea1-UCS2
		B5pc-H B5pc-V CNS-EUC-H CNS-EUC-V ETen-B5-H ETen-B5-V ETenms-B5-H ETenms-B5-V EUC-H EUC-V Ext-RKSJ-H
		Ext-RKSJ-V GB-EUC-H GB-EUC-V GB-H GB-V GBK-EUC-H GBK-EUC-V GBK2K-H GBK2K-V GBKp-EUC-H GBKp-EUC-V
		GBT-EUC-H GBT-EUC-V GBT-H GBT-V GBTpc-EUC-H GBTpc-EUC-V GBpc-EUC-H GBpc-EUC-V H HKscs-B5-H HKscs-B5-V
		Identity-H Identity-V KSC-EUC-H KSC-EUC-V KSCms-UHC-H KSCms-UHC-HW-H KSCms-UHC-HW-V KSCms-UHC-V
		KSCpc-EUC-H KSCpc-EUC-V UniAKR-UTF16-H UniCNS-UCS2-H UniCNS-UCS2-V UniCNS-UTF16-H UniCNS-UTF16-V
		UniGB-UCS2-H UniGB-UCS2-V UniGB-UTF16-H UniGB-UTF16-V UniGB-UTF32-H UniGB-UTF32-V UniGB-UTF8-H
		UniGB-UTF8-V UniJIS-UCS2-H UniJIS-UCS2-HW-H UniJIS-UCS2-HW-V UniJIS-UCS2-V UniJIS-UTF16-H
		UniJIS-UTF16-V UniKS-UCS2-H UniKS-UCS2-V UniKS-UTF16-H UniKS-UTF16-V V`) {
		m[n] = true
	}
	return m
}()

// predefinedCMap mirrors loading a CMap resource by name; nil if veraPDF
// has no such resource.
func predefinedCMap(name string) *cmapInfo {
	switch {
	case name == "Identity-H" || name == "Identity-V":
		return identityCMap()
	case veraPDFCMaps[name]:
		m := newCMapModel()
		m.unknown = true
		return m
	}
	return nil
}

// cmapKeyword is an executable name of a CMap program.
type cmapKeyword string

// maxCMapMappings bounds the mappings kept per CMap.
const maxCMapMappings = 1 << 16

// readCMapModel fills the CMap model from a CMap program like veraPDF's
// CMapParser: lists of code space ranges and CID mappings must hold the
// announced number of entries of the expected token types, otherwise the
// whole CMap is empty.
func readCMapModel(data []byte) *cmapInfo {
	var toks []any
	for op, err := range pdf.ContentOperations(data, 0) {
		if err != nil {
			break
		}
		for _, o := range op.Operands {
			toks = append(toks, o)
		}
		toks = append(toks, cmapKeyword(op.Operator))
	}
	m := newCMapModel()
	i := 0
	next := func() any {
		if i >= len(toks) {
			return nil
		}
		i++
		return toks[i-1]
	}
	hex := func() ([]byte, bool) {
		s, ok := next().(pdf.String)
		return s.Value, ok && s.Hex
	}
	integer := func() (int32, bool) {
		v, ok := next().(pdf.Integer)
		return int32(v), ok
	}
	add := func(list *[]cidMapping, mp cidMapping, front bool) {
		if len(*list) >= maxCMapMappings {
			return
		}
		if front {
			*list = append([]cidMapping{mp}, *list...)
		} else {
			*list = append(*list, mp)
		}
	}
	// processList returns handled=false for a keyword that is not a
	// known list and ok=false where veraPDF throws.
	processList := func(n int32, kw cmapKeyword) (handled, ok bool) {
		key, isList := strings.CutPrefix(string(kw), "begin")
		if !isList {
			return false, true
		}
		for range max(n, 0) {
			switch key {
			case "codespacerange":
				lo, ok1 := hex()
				hi, ok2 := hex()
				if !ok1 || !ok2 {
					return true, false
				}
				cs := newCodespace(lo, hi)
				overlaps := false
				for _, o := range m.codespaces {
					if o.overlaps(cs) {
						overlaps = true
						break
					}
				}
				if !overlaps && len(m.codespaces) < maxCMapMappings {
					m.addCodespace(cs)
				}
			case "cidrange", "notdefrange":
				lo, ok1 := hex()
				hi, ok2 := hex()
				cid, ok3 := integer()
				if !ok1 || !ok2 || !ok3 {
					return true, false
				}
				mp := cidMapping{lo: numberFromBytes(lo), hi: numberFromBytes(hi), cid: cid}
				if key == "cidrange" {
					add(&m.cidMaps, mp, true)
				} else {
					mp.notdef = true
					add(&m.notdefs, mp, false)
				}
			case "cidchar", "notdefchar":
				code, ok1 := hex()
				cid, ok2 := integer()
				if !ok1 || !ok2 {
					return true, false
				}
				v := numberFromBytes(code)
				mp := cidMapping{lo: v, hi: v, cid: cid}
				if key == "cidchar" {
					add(&m.cidMaps, mp, true)
				} else {
					add(&m.notdefs, mp, false)
				}
			case "bfchar":
				if _, ok := hex(); !ok {
					return true, false
				}
				if !isUnicodeToken(next()) {
					return true, false
				}
			case "bfrange":
				lo, ok1 := hex()
				hi, ok2 := hex()
				if !ok1 || !ok2 {
					return true, false
				}
				if arr, isArr := next().(pdf.Array); isArr {
					count := int64(bfRangeEnd(hi, lo)) - int64(numberFromBytes(lo)) + 1
					if count > int64(len(arr)) {
						return true, false
					}
					for _, o := range arr[:max(count, 0)] {
						if !isUnicodeToken(o) {
							return true, false
						}
					}
				}
			default:
				return false, true
			}
		}
		next() // the end keyword
		return true, true
	}
	var lastName string
	for i < len(toks) {
		switch t := next().(type) {
		case pdf.Integer:
			kw, isKW := next().(cmapKeyword)
			if isKW {
				_, ok := processList(int32(t), kw)
				if !ok {
					return newCMapModel()
				}
			}
		case pdf.Name:
			lastName = string(t)
		case cmapKeyword:
			if t != "usecmap" {
				lastName = string(t)
				continue
			}
			if u := predefinedCMap(lastName); u != nil {
				m.use(u)
			}
		}
	}
	return m
}

func isUnicodeToken(o any) bool {
	switch v := o.(type) {
	case pdf.Name:
		return true
	case pdf.String:
		return v.Hex
	}
	return false
}

// numberFromBytes mirrors CMapParser.numberFromBytes with the cast to int.
func numberFromBytes(b []byte) int32 {
	var res int64
	for i, x := range b {
		res += int64(x) << (uint((len(b)-i-1)*8) % 64)
	}
	return int32(res)
}

// bfRangeEnd mirrors CMapParser.getBfrangeEndFromBytes.
func bfRangeEnd(end, begin []byte) int32 {
	n := max(len(begin), len(end))
	b := make([]byte, n)
	copy(b[n-len(begin):], begin)
	e := make([]byte, n)
	copy(e[n-len(end):], end)
	var res int64
	i := 0
	for ; i < n-1; i++ {
		res += int64(int32(b[i]) << (uint((n-i-1)*8) % 32))
	}
	if n > 0 {
		res += int64(int32(e[i]) << (uint((n-i-1)*8) % 32))
	}
	return int32(res)
}

// next mirrors CMap.getCodeFromStream for a string: it returns the next
// code and the number of bytes consumed. Reads past the end give 0xFF like
// Java's (byte) -1.
func (m *cmapInfo) next(data []byte) (uint32, int) {
	var cc [5]byte
	pos := 0
	prev := m.shortest
	for i := 0; i <= 4; i++ {
		if pos < len(data) {
			cc[i] = data[pos]
			pos++
		} else {
			cc[i] = 0xFF
		}
		cur := cc[:i+1]
		for _, cs := range m.codespaces {
			if cs.contains(cur) {
				if res := numberFromBytes(cur); res != -1 {
					return uint32(res), pos
				}
			}
		}
		shortest := math.MaxInt
	partial:
		for _, cs := range m.codespaces {
			for j := 0; j <= i; j++ {
				if j >= len(cs.lo) {
					// CodeSpace.isPartialMatch throws, which ends the search
					break partial
				}
				if cc[j] < cs.lo[j] || cc[j] > cs.hi[j] {
					continue partial
				}
			}
			shortest = min(shortest, len(cs.lo))
		}
		if shortest == math.MaxInt && len(m.codespaces) > 0 {
			if skip := prev - i - 1; prev != math.MaxInt && skip > 0 {
				pos = min(pos+skip, len(data))
			}
			return 0, pos
		}
		prev = shortest
	}
	return 0, pos
}

// cid mirrors CMap.toCID and CMap.containsCode.
func (m *cmapInfo) cid(code uint32) (cid int, contains bool) {
	c := int32(code)
	for _, mp := range m.cidMaps {
		if r := mp.getCID(c); r != -1 {
			return int(r), true
		}
	}
	for _, mp := range m.notdefs {
		if r := mp.getCID(c); r != -1 {
			return int(r), true
		}
	}
	return 0, false
}

// loadCMap mirrors PDCMap.getCMapFile for the Encoding of a Type 0 font:
// a predefined CMap by name or an embedded CMap with the CMap it uses.
func (c *checker) loadCMap(enc pdf.Object, data []byte, depth int) *cmapInfo {
	switch e := c.resolve(enc).(type) {
	case pdf.Name:
		return predefinedCMap(string(e))
	case *pdf.Stream:
		m := readCMapModel(data)
		if u := e.Dict.Get("UseCMap"); u != nil && depth < 8 {
			var used *cmapInfo
			switch uv := c.resolve(u).(type) {
			case pdf.Name:
				used = predefinedCMap(string(uv))
			case *pdf.Stream:
				if d, err := c.doc.Decode(uv); err == nil || len(d) > 0 {
					used = c.loadCMap(uv, d, depth+1)
				}
			}
			if used != nil {
				m.use(used)
			}
		}
		return m
	}
	return nil
}
