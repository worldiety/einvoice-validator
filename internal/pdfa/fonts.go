package pdfa

import (
	"strings"

	"github.com/worldiety/einvoice-validator/internal/pdf"
)

// fontInfo is a font used by a content stream with the state needed for
// the glyph level checks.
type fontInfo struct {
	obj     pdf.Object
	dict    pdf.Dict
	subtype pdf.Name
	loc     string

	// composite fonts
	cidFont *fontInfo
	cmap    *cmapInfo

	desc     pdf.Dict
	fileKey  pdf.Name
	file     *pdf.Stream
	symbolic bool

	programLoaded bool
	tt            *trueType
	cff           *cffFont
	t1            *type1Font
	cidToGID      map[int]int

	embeddingChecked bool
	checkedCodes     map[uint32]bool
	// glyphTransparency records which Type 3 glyph procedures contain
	// transparency.
	glyphTransparency map[string]bool
}

func (f *fontInfo) embedded() bool { return f.file != nil }

var standard14 = map[string]bool{
	"Times-Roman": true, "Times-Bold": true, "Times-Italic": true, "Times-BoldItalic": true,
	"Helvetica": true, "Helvetica-Bold": true, "Helvetica-Oblique": true, "Helvetica-BoldOblique": true,
	"Courier": true, "Courier-Bold": true, "Courier-Oblique": true, "Courier-BoldOblique": true,
	"Symbol": true, "ZapfDingbats": true,
}

// predefinedCMaps lists the CMaps of ISO 32000-1, Table 118, with the
// character collection veraPDF assigns to them for ISO 32000-1 based
// flavours (CharacterCollections; registry Adobe, ordering and
// supplement).
var predefinedCMaps = map[string]struct {
	ordering   string
	supplement int64
}{
	"Identity-H": {"Identity", 0}, "Identity-V": {"Identity", 0},
	"GB-EUC-H": {"GB1", 0}, "GB-EUC-V": {"GB1", 0}, "GBpc-EUC-H": {"GB1", 0}, "GBpc-EUC-V": {"GB1", 0},
	"GBK-EUC-H": {"GB1", 2}, "GBK-EUC-V": {"GB1", 2}, "GBKp-EUC-H": {"GB1", 2}, "GBKp-EUC-V": {"GB1", 2},
	"GBK2K-H": {"GB1", 4}, "GBK2K-V": {"GB1", 4}, "UniGB-UCS2-H": {"GB1", 4}, "UniGB-UCS2-V": {"GB1", 4},
	"UniGB-UTF16-H": {"GB1", 4}, "UniGB-UTF16-V": {"GB1", 4},
	"B5pc-H": {"CNS1", 0}, "B5pc-V": {"CNS1", 0}, "HKscs-B5-H": {"CNS1", 3}, "HKscs-B5-V": {"CNS1", 3},
	"ETen-B5-H": {"CNS1", 0}, "ETen-B5-V": {"CNS1", 0}, "ETenms-B5-H": {"CNS1", 0}, "ETenms-B5-V": {"CNS1", 0},
	"CNS-EUC-H": {"CNS1", 0}, "CNS-EUC-V": {"CNS1", 0}, "UniCNS-UCS2-H": {"CNS1", 3}, "UniCNS-UCS2-V": {"CNS1", 3},
	"UniCNS-UTF16-H": {"CNS1", 4}, "UniCNS-UTF16-V": {"CNS1", 4},
	"83pv-RKSJ-H": {"Japan1", 1}, "90ms-RKSJ-H": {"Japan1", 2}, "90ms-RKSJ-V": {"Japan1", 2},
	"90msp-RKSJ-H": {"Japan1", 2}, "90msp-RKSJ-V": {"Japan1", 2}, "90pv-RKSJ-H": {"Japan1", 1},
	"Add-RKSJ-H": {"Japan1", 1}, "Add-RKSJ-V": {"Japan1", 1}, "EUC-H": {"Japan1", 1}, "EUC-V": {"Japan1", 1},
	"Ext-RKSJ-H": {"Japan1", 2}, "Ext-RKSJ-V": {"Japan1", 2}, "H": {"Japan1", 1}, "V": {"Japan1", 1},
	"UniJIS-UCS2-H": {"Japan1", 4}, "UniJIS-UCS2-V": {"Japan1", 4}, "UniJIS-UCS2-HW-H": {"Japan1", 4},
	"UniJIS-UCS2-HW-V": {"Japan1", 4}, "UniJIS-UTF16-H": {"Japan1", 5}, "UniJIS-UTF16-V": {"Japan1", 5},
	"KSC-EUC-H": {"Korea1", 0}, "KSC-EUC-V": {"Korea1", 0}, "KSCms-UHC-H": {"Korea1", 1}, "KSCms-UHC-V": {"Korea1", 1},
	"KSCms-UHC-HW-H": {"Korea1", 1}, "KSCms-UHC-HW-V": {"Korea1", 1}, "KSCpc-EUC-H": {"Korea1", 0},
	"UniKS-UCS2-H": {"Korea1", 1}, "UniKS-UCS2-V": {"Korea1", 1}, "UniKS-UTF16-H": {"Korea1", 2}, "UniKS-UTF16-V": {"Korea1", 2},
}

// useFont checks a font selected by Tf or an ExtGState and returns its
// state.
func (c *checker) useFont(obj pdf.Object, l string, s *contentScan) *fontInfo {
	d := c.dict(obj)
	if d == nil {
		return nil
	}
	var key any
	if r, ok := obj.(pdf.Ref); ok {
		key = r
		if f, ok := c.checkedFonts[key]; ok {
			return f
		}
	}
	f := c.loadFont(obj, l, 0)
	if key != nil {
		c.checkedFonts[key] = f
	}
	if f.subtype == "Type3" && s != nil {
		c.scanType3(f, s)
	}
	return f
}

// loadFont creates the font state and checks the font dictionary.
func (c *checker) loadFont(obj pdf.Object, l string, depth int) *fontInfo {
	d := c.dict(obj)
	f := &fontInfo{obj: obj, dict: d, loc: loc(obj, l), checkedCodes: map[uint32]bool{}}
	f.subtype = c.name(d.Get("Subtype"))
	fl := f.loc
	if c.name(d.Get("Type")) != "Font" {
		c.fail("6.2.11.2-1", fl, "Type is %s", pdf.Format(d.Get("Type")))
	}
	switch f.subtype {
	case "Type1", "MMType1", "TrueType", "Type3", "Type0", "CIDFontType0", "CIDFontType2":
	default:
		c.fail("6.2.11.2-2", fl, "Subtype is %s", pdf.Format(d.Get("Subtype")))
	}
	baseFont, hasBase := c.resolve(d.Get("BaseFont")).(pdf.Name)
	if f.subtype != "Type3" && !hasBase {
		c.fail("6.2.11.2-3", fl, "")
	}
	f.desc = c.dict(d.Get("FontDescriptor"))
	for _, k := range []pdf.Name{"FontFile", "FontFile2", "FontFile3"} {
		if st := c.stream(f.desc.Get(k)); st != nil {
			f.fileKey, f.file = k, st
			break
		}
	}
	if flags, ok := pdf.AsInt(c.resolve(f.desc.Get("Flags"))); ok {
		f.symbolic = flags&4 != 0
	}
	if f.file != nil {
		if st := f.file.Dict.Get("Subtype"); st != nil {
			switch c.name(st) {
			case "Type1C", "CIDFontType0C", "OpenType":
			default:
				c.fail("6.2.11.2-7", fl, "font file Subtype %s", pdf.Format(st))
			}
		}
	}
	switch f.subtype {
	case "Type1", "MMType1", "TrueType", "Type3":
		isStandard := standard14[string(baseFont)] && f.file == nil && f.subtype != "Type3"
		first, hasFirst := pdf.AsInt(c.resolve(d.Get("FirstChar")))
		last, hasLast := pdf.AsInt(c.resolve(d.Get("LastChar")))
		if !isStandard {
			if !hasFirst {
				c.fail("6.2.11.2-4", fl, "")
			}
			if !hasLast {
				c.fail("6.2.11.2-5", fl, "")
			}
			widths, ok := c.resolve(d.Get("Widths")).(pdf.Array)
			if !ok || !hasFirst || !hasLast || int64(len(widths)) != last-first+1 {
				c.fail("6.2.11.2-6", fl, "%d widths for FirstChar %d and LastChar %d", len(widths), first, last)
			}
		}
		if f.subtype == "TrueType" {
			c.checkTrueTypeEncoding(f)
		}
	case "Type0":
		c.checkType0(f, depth)
	}
	c.checkSubsetSets(f)
	switch f.subtype {
	case "CIDFontType2":
		if f.file != nil {
			switch m := c.resolve(d.Get("CIDToGIDMap")).(type) {
			case *pdf.Stream:
			case pdf.Name:
				if m != "Identity" {
					c.fail("6.2.11.3.2-1", fl, "CIDToGIDMap /%s", m)
				}
			default:
				c.fail("6.2.11.3.2-1", fl, "CIDToGIDMap %s", pdf.Format(d.Get("CIDToGIDMap")))
			}
		}
	}
	return f
}

// checkTrueTypeEncoding checks 6.2.11.6-2 and 6.2.11.6-3 and the cmap
// table of embedded programs (6.2.11.6-1, 6.2.11.6-4).
func (c *checker) checkTrueTypeEncoding(f *fontInfo) {
	enc := c.resolve(f.dict.Get("Encoding"))
	if f.symbolic {
		if enc != nil && !pdf.IsNull(enc) {
			c.fail("6.2.11.6-3", f.loc, "")
		}
	} else {
		var base pdf.Name
		var diffs pdf.Array
		switch e := enc.(type) {
		case pdf.Name:
			base = e
		case pdf.Dict:
			base = c.name(e.Get("BaseEncoding"))
			diffs = c.array(e.Get("Differences"))
		}
		ok := base == "MacRomanEncoding" || base == "WinAnsiEncoding"
		if ok && len(diffs) > 0 {
			for _, dn := range diffs {
				if n, isName := dn.(pdf.Name); isName && !isAGLName(string(n)) {
					ok = false
				}
			}
			if ok && f.file != nil {
				if tt := c.trueTypeProgram(f); tt != nil && tt.cmap(3, 1) == nil {
					ok = false
				}
			}
		}
		if !ok {
			c.fail("6.2.11.6-2", f.loc, "Encoding %s", pdf.Format(f.dict.Get("Encoding")))
		}
	}
	if f.file == nil {
		return
	}
	tt := c.trueTypeProgram(f)
	if tt == nil {
		return
	}
	has30 := tt.cmap(3, 0) != nil
	n := len(tt.cmaps)
	if !f.symbolic {
		if (has30 && n <= 1) || (!has30 && n == 0) {
			c.fail("6.2.11.6-1", f.loc, "")
		}
	} else if n != 1 && !has30 {
		c.fail("6.2.11.6-4", f.loc, "%d cmap subtables without (3,0)", n)
	}
}

// trueTypeProgram parses an embedded TrueType program (FontFile2 or an
// OpenType FontFile3 with glyf outlines).
func (c *checker) trueTypeProgram(f *fontInfo) *trueType {
	c.loadProgram(f)
	return f.tt
}

func (c *checker) loadProgram(f *fontInfo) {
	if f.programLoaded || f.file == nil {
		return
	}
	f.programLoaded = true
	data, err := c.doc.Decode(f.file)
	if err != nil && len(data) == 0 {
		return
	}
	switch f.fileKey {
	case "FontFile":
		f.t1 = parseType1(data)
	case "FontFile2":
		f.tt, _ = parseTrueType(data)
	case "FontFile3":
		switch c.name(f.file.Dict.Get("Subtype")) {
		case "OpenType":
			tt, err := parseTrueType(data)
			if err == nil {
				if tt.cffTable != nil {
					f.cff, _ = parseCFF(tt.cffTable)
					return
				}
				f.tt = tt
			}
		case "Type1C", "CIDFontType0C":
			f.cff, _ = parseCFF(data)
		}
	}
}

// checkType0 checks a composite font: its CMap (6.2.11.3.3, 6.1.13-10),
// the CIDSystemInfo relationship (6.2.11.3.1) and the descendant font.
func (c *checker) checkType0(f *fontInfo, depth int) {
	d := f.dict
	desc := c.array(d.Get("DescendantFonts"))
	if len(desc) > 0 && depth == 0 {
		f.cidFont = c.loadFont(desc[0], f.loc, depth+1)
	}
	encObj := d.Get("Encoding")
	var cmapName string
	var cmapSI pdf.Dict
	switch e := c.resolve(encObj).(type) {
	case pdf.Name:
		cmapName = string(e)
		if _, ok := predefinedCMaps[cmapName]; !ok {
			c.fail("6.2.11.3.3-1", f.loc, "CMap %s is neither predefined nor embedded", cmapName)
		}
		f.cmap = predefinedCMap(cmapName)
	case *pdf.Stream:
		cmapName = string(c.name(e.Dict.Get("CMapName")))
		switch si := c.resolve(e.Dict.Get("CIDSystemInfo")).(type) {
		case pdf.Dict:
			cmapSI = si
		case pdf.Array:
			if len(si) > 0 {
				cmapSI = c.dict(si[0])
			}
		}
		data, err := c.doc.Decode(e)
		if err == nil || len(data) > 0 {
			info := parseCMap(data)
			f.cmap = info
			l := loc(encObj, f.loc)
			if info.maxCID > 65535 {
				c.fail("6.1.13-10", l, "CID %d", info.maxCID)
			}
			dictWMode, _ := pdf.AsInt(c.resolve(e.Dict.Get("WMode")))
			if dictWMode != info.wmode {
				c.fail("6.2.11.3.3-2", l, "WMode %d in the dictionary, %d in the CMap", dictWMode, info.wmode)
			}
			used := info.useCMap
			if u := c.resolve(e.Dict.Get("UseCMap")); u != nil {
				switch uv := u.(type) {
				case pdf.Name:
					used = string(uv)
				case *pdf.Stream:
					used = string(c.name(uv.Dict.Get("CMapName")))
					if used == "" {
						used = "(embedded CMap)"
					}
				}
			}
			if used != "" {
				if _, ok := predefinedCMaps[used]; !ok {
					c.fail("6.2.11.3.3-3", l, "CMap references %s", used)
				}
			}
		}
	}
	// GFPDType0Font: the registry and ordering strings must be present
	// and equal, a missing Supplement counts as 0
	if cmapName == "Identity-H" || cmapName == "Identity-V" {
		return
	}
	var cidSI pdf.Dict
	if f.cidFont != nil {
		cidSI = c.dict(f.cidFont.dict.Get("CIDSystemInfo"))
	}
	var reg, ord string
	var regOK, ordOK bool
	var sup int64
	switch {
	case cmapSI != nil:
		reg, regOK = c.cosString(cmapSI.Get("Registry"))
		ord, ordOK = c.cosString(cmapSI.Get("Ordering"))
		sup = c.cosInt(cmapSI.Get("Supplement"))
	case isName(c.resolve(encObj)):
		if p, ok := predefinedCMaps[cmapName]; ok {
			reg, ord, sup, regOK, ordOK = "Adobe", p.ordering, p.supplement, true, true
		}
	}
	var creg, cord string
	var cregOK, cordOK bool
	var csup int64
	if cidSI != nil {
		creg, cregOK = c.cosString(cidSI.Get("Registry"))
		cord, cordOK = c.cosString(cidSI.Get("Ordering"))
		csup = c.cosInt(cidSI.Get("Supplement"))
	}
	if !cordOK || !ordOK || cord != ord || !cregOK || !regOK || creg != reg || csup > sup {
		c.fail("6.2.11.3.1-1", f.loc, "CIDFont %s-%s-%d, CMap %s-%s-%d", creg, cord, csup, reg, ord, sup)
	}
}

func isName(o pdf.Object) bool { _, ok := o.(pdf.Name); return ok }

// cosString mirrors COSObject.getString of veraPDF for string values:
// strings and names have a string value.
func (c *checker) cosString(o pdf.Object) (string, bool) {
	switch v := c.resolve(o).(type) {
	case pdf.String:
		return v.Text(), true
	case pdf.Name:
		return string(v), true
	}
	return "", false
}

// cosInt mirrors COSObject.getInteger of veraPDF, with 0 for missing or
// non-numeric values.
func (c *checker) cosInt(o pdf.Object) int64 {
	n, _ := pdf.AsNumber(c.resolve(o))
	return int64(n)
}

// scanType3 scans the glyph procedures of a Type 3 font.
func (c *checker) scanType3(f *fontInfo, s *contentScan) {
	if s.depth >= maxFormDepth {
		return
	}
	resObj := f.dict.Get("Resources")
	procs := c.dict(f.dict.Get("CharProcs"))
	f.glyphTransparency = map[string]bool{}
	for _, k := range procs.Keys() {
		p := procs[k]
		r, isRef := p.(pdf.Ref)
		if isRef && c.scannedStreams[r] {
			f.glyphTransparency[string(k)] = c.streamTransparency[r]
			continue
		}
		if isRef {
			c.scannedStreams[r] = true
		}
		child := s.child(c.dict(resObj), loc(p, f.loc), 0)
		child.scan(c.contentData(p))
		f.glyphTransparency[string(k)] = child.transparent
		if isRef {
			c.streamTransparency[r] = child.transparent
		}
	}
}

// cmapInfo describes the CMap of a composite font.
type cmapInfo struct {
	identity   bool
	codespaces []codespace
	ranges     []cidRange
	maxCID     int64
	wmode      int64
	useCMap    string
	unknown    bool
}

type codespace struct {
	lo, hi []byte
}

type cidRange struct {
	lo, hi uint32
	n      int // byte length
	cid    int64
}

func predefinedCMap(name string) *cmapInfo {
	if name == "Identity-H" || name == "Identity-V" {
		return &cmapInfo{identity: true}
	}
	return &cmapInfo{unknown: true}
}

// maxCMapRanges bounds the CID mappings kept per CMap; the maximum CID
// (6.1.13-10) is computed over all of them.
const maxCMapRanges = 10000

// parseCMap reads the code space ranges, CID mappings, WMode and usecmap
// of an embedded CMap.
func parseCMap(data []byte) *cmapInfo {
	info := &cmapInfo{}
	for op, err := range pdf.ContentOperations(data, 0) {
		if err != nil {
			break
		}
		a := op.Operands
		switch op.Operator {
		case "endcodespacerange":
			for i := 0; i+1 < len(a); i += 2 {
				lo, _ := a[i].(pdf.String)
				hi, _ := a[i+1].(pdf.String)
				if len(lo.Value) > 0 && len(lo.Value) == len(hi.Value) {
					info.codespaces = append(info.codespaces, codespace{lo.Value, hi.Value})
				}
			}
		case "endcidrange":
			for i := 0; i+2 < len(a); i += 3 {
				lo, _ := a[i].(pdf.String)
				hi, _ := a[i+1].(pdf.String)
				cid, _ := pdf.AsInt(a[i+2])
				r := cidRange{lo: beUint(lo.Value), hi: beUint(hi.Value), n: len(lo.Value), cid: cid}
				if len(info.ranges) < maxCMapRanges {
					info.ranges = append(info.ranges, r)
				}
				if top := cid + int64(r.hi) - int64(r.lo); top > info.maxCID {
					info.maxCID = top
				}
				if cid > info.maxCID {
					info.maxCID = cid
				}
			}
		case "endcidchar":
			for i := 0; i+1 < len(a); i += 2 {
				code, _ := a[i].(pdf.String)
				cid, _ := pdf.AsInt(a[i+1])
				v := beUint(code.Value)
				if len(info.ranges) < maxCMapRanges {
					info.ranges = append(info.ranges, cidRange{lo: v, hi: v, n: len(code.Value), cid: cid})
				}
				if cid > info.maxCID {
					info.maxCID = cid
				}
			}
		case "def":
			if len(a) >= 2 {
				if n, ok := a[len(a)-2].(pdf.Name); ok && n == "WMode" {
					info.wmode, _ = pdf.AsInt(a[len(a)-1])
				}
			}
		case "usecmap":
			if len(a) >= 1 {
				if n, ok := a[len(a)-1].(pdf.Name); ok {
					info.useCMap = string(n)
				}
			}
		}
	}
	return info
}

func beUint(b []byte) uint32 {
	var v uint32
	for _, x := range b {
		v = v<<8 | uint32(x)
	}
	return v
}

// next decodes the next character code of a string.
func (m *cmapInfo) next(data []byte) (uint32, int) {
	if m.identity {
		if len(data) < 2 {
			return 0, 0
		}
		return uint32(data[0])<<8 | uint32(data[1]), 2
	}
	if m.unknown || len(m.codespaces) == 0 {
		return 0, 0
	}
	for n := 1; n <= 4 && n <= len(data); n++ {
		for _, cs := range m.codespaces {
			if len(cs.lo) != n {
				continue
			}
			in := true
			for i := range n {
				if data[i] < cs.lo[i] || data[i] > cs.hi[i] {
					in = false
					break
				}
			}
			if in {
				return beUint(data[:n]), n
			}
		}
	}
	return uint32(data[0]), 1
}

// cid maps a character code to a CID.
func (m *cmapInfo) cid(code uint32) (int, bool) {
	if m.identity {
		return int(code), true
	}
	for _, r := range m.ranges {
		if code >= r.lo && code <= r.hi {
			return int(r.cid + int64(code-r.lo)), true
		}
	}
	return 0, false
}

// isAGLName reports glyph names of the Adobe Glyph List. Only the names
// of the Latin text encodings are known; uniXXXX and uXXXX[XX] names are
// accepted as well.
func isAGLName(n string) bool {
	if _, ok := aglRune(n); ok {
		return true
	}
	return false
}

// aglRune maps a glyph name to a Unicode code point.
func aglRune(n string) (rune, bool) {
	if r, ok := glyphRunes[n]; ok {
		return r, true
	}
	if rest, ok := strings.CutPrefix(n, "uni"); ok && len(rest) == 4 {
		if v, ok := hexRune(rest); ok {
			return v, true
		}
	}
	if rest, ok := strings.CutPrefix(n, "u"); ok && len(rest) >= 4 && len(rest) <= 6 {
		if v, ok := hexRune(rest); ok {
			return v, true
		}
	}
	return 0, false
}

func hexRune(s string) (rune, bool) {
	var v rune
	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch {
		case ch >= '0' && ch <= '9':
			v = v*16 + rune(ch-'0')
		case ch >= 'A' && ch <= 'F':
			v = v*16 + rune(ch-'A'+10)
		default:
			return 0, false
		}
	}
	return v, true
}

func macRomanCode(name string) (int, bool) {
	for i, n := range macRomanNames {
		if n == name && n != "" {
			return i, true
		}
	}
	return 0, false
}
