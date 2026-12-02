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

	"github.com/worldiety/einvoice-validator/internal/pdf"
)

// operators defined in ISO 32000-1, Annex A.
var knownOperators = map[string]bool{
	"b": true, "B": true, "b*": true, "B*": true, "BDC": true, "BI": true, "BMC": true, "BT": true, "BX": true,
	"c": true, "cm": true, "CS": true, "cs": true, "d": true, "d0": true, "d1": true, "Do": true, "DP": true,
	"EI": true, "EMC": true, "ET": true, "EX": true, "f": true, "F": true, "f*": true, "G": true, "g": true,
	"gs": true, "h": true, "i": true, "ID": true, "j": true, "J": true, "K": true, "k": true, "l": true,
	"m": true, "M": true, "MP": true, "n": true, "q": true, "Q": true, "re": true, "RG": true, "rg": true,
	"ri": true, "s": true, "S": true, "SC": true, "sc": true, "SCN": true, "scn": true, "sh": true,
	"T*": true, "Tc": true, "Td": true, "TD": true, "Tf": true, "TJ": true, "Tj": true, "TL": true,
	"Tm": true, "Tr": true, "Ts": true, "Tw": true, "Tz": true, "v": true, "w": true, "W": true,
	"W*": true, "y": true, "'": true, "\"": true,
}

// gstate is the part of the graphics state the checks track. Like
// veraPDF, colour spaces are checked when they are set by a colour
// operator and when they are used by a painting operator (including the
// initial DeviceGray); overprinting (6.2.4.2-2) is only checked when
// painting.
type gstate struct {
	// fill and stroke are the current colour space objects (a name or an
	// array); nil means the initial DeviceGray.
	fill, stroke pdf.Object
	op, OP       bool
	opm          int64
	tr           int64
	font         *fontInfo
	// the transparency state of veraPDF's TransparencyGraphicsState: a
	// soft mask dictionary, a blend mode other than Normal, the constant
	// alphas, and the tiling patterns selected as fill and stroke colour
	smask, blend       bool
	ca, CA             float64
	fillPat, strokePat pdf.Object
}

func newGState() *gstate {
	return &gstate{fill: pdf.Name("DeviceGray"), stroke: pdf.Name("DeviceGray"), ca: 1, CA: 1}
}

// paintTransparency mirrors veraPDF's TransparencyBehaviour for a painting
// operation that fills and/or strokes; patterns tells whether the tiling
// patterns of the colours count.
func (s *contentScan) paintTransparency(gs *gstate, fill, stroke, patterns bool) {
	switch {
	case gs.smask || gs.blend, fill && gs.ca < 1, stroke && gs.CA < 1:
		s.transparent = true
	case patterns && (fill && s.c.patternTransparent(gs.fillPat) || stroke && s.c.patternTransparent(gs.strokePat)):
		s.transparent = true
	}
}

// paint checks the colour spaces used by a painting operation.
func (s *contentScan) paint(gs *gstate, fill, stroke bool) {
	if s.noColor {
		return
	}
	if fill {
		if cs := s.c.checkColorSpace(gs.fill, s, s.loc, 0); cs != nil && gs.op && gs.opm == 1 && cs.isICCCMYK() {
			s.c.fail("6.2.4.2-2", s.loc, "ICCBased CMYK fill colour with overprinting and OPM 1")
		}
	}
	if stroke {
		if cs := s.c.checkColorSpace(gs.stroke, s, s.loc, 0); cs != nil && gs.OP && gs.opm == 1 && cs.isICCCMYK() {
			s.c.fail("6.2.4.2-2", s.loc, "ICCBased CMYK stroke colour with overprinting and OPM 1")
		}
	}
}

// contentScan scans one content stream.
type contentScan struct {
	c *checker
	// The resources follow veraPDF's PDResourcesHandler: pageRes are the
	// resources of the page (its own or inherited from the page tree).
	// Nested streams (form XObjects, patterns, Type 3 glyphs, appearance
	// streams) look names up in their own resources objRes (empty if
	// they have none) and then in the page resources, which counts as
	// inheritance (6.2.2-2). A page content stream looks names up in the
	// page resources, which counts as inheritance if the page has no
	// Resources entry.
	pageRes       pdf.Dict
	objRes        pdf.Dict
	nested        bool
	pageInherited bool
	loc           string
	depth         int
	// page is the page state shared by all streams of a page.
	page *pageState
	// qBase is the q nesting level of the enclosing stream.
	qBase int
	// noColor marks streams whose colour operators are ignored: glyph
	// procedures starting with d1 and uncoloured tiling patterns.
	noColor bool
	// transparent reports that a painting operation of the stream uses
	// transparency as veraPDF's OperatorFactory detects it.
	transparent bool
}

// setColor checks a colour space set by a colour operator.
func (s *contentScan) setColor(cs pdf.Object) {
	if !s.noColor {
		s.c.checkColorSpace(cs, s, s.loc, 0)
	}
}

// pageState collects facts over all content of a page.
type pageState struct{}

const maxFormDepth = 32

// lookup finds a named resource of the given category. inherited reports
// that veraPDF counts it as inherited (see contentScan).
func (s *contentScan) lookup(cat pdf.Name, name pdf.Name) (obj pdf.Object, inherited bool) {
	find := func(res pdf.Dict) (pdf.Object, bool) {
		if d := s.c.dict(res.Get(cat)); d != nil {
			v, ok := d[name]
			return v, ok
		}
		return nil, false
	}
	if s.nested {
		if v, ok := find(s.objRes); ok {
			return v, false
		}
		if v, ok := find(s.pageRes); ok {
			return v, true
		}
		return nil, false
	}
	v, ok := find(s.pageRes)
	return v, ok && s.pageInherited
}

// resource looks up a named resource and reports 6.2.2-2 if it is
// inherited.
func (s *contentScan) resource(cat pdf.Name, name pdf.Name) pdf.Object {
	obj, inherited := s.lookup(cat, name)
	if inherited {
		s.c.fail("6.2.2-2", s.loc, "resource %s /%s is not in the resources of the content stream", cat, name)
	}
	return obj
}

func (c *checker) contentData(o pdf.Object) []byte {
	switch v := c.resolve(o).(type) {
	case *pdf.Stream:
		data, err := c.doc.Decode(v)
		if err != nil && len(data) == 0 {
			return nil
		}
		return data
	case pdf.Array:
		var buf bytes.Buffer
		for _, e := range v {
			if s := c.stream(e); s != nil {
				data, err := c.doc.Decode(s)
				if err != nil && len(data) == 0 {
					continue
				}
				buf.Write(data)
				buf.WriteByte('\n')
			}
		}
		return buf.Bytes()
	}
	return nil
}

// scan runs over the operators of data.
func (s *contentScan) scan(data []byte) {
	gs := newGState()
	stack := []*gstate{}
	for op, err := range pdf.ContentOperations(data, 0) {
		if err != nil {
			break
		}
		if s.c.opBudget <= 0 {
			s.c.limitReached("20 million content stream operators")
			break
		}
		s.c.opBudget--
		args := op.Operands
		for _, a := range args {
			s.c.walkSyntax(a, s.loc, 0)
		}
		if op.Inline != nil {
			s.c.walkSyntax(op.Inline.Dict, s.loc, 0)
		}
		switch op.Operator {
		case "q":
			cp := *gs
			stack = append(stack, gs)
			gs = &cp
			if len(stack)+s.qBase > 28 {
				s.c.fail("6.1.13-8", s.loc, "q nesting level %d", len(stack)+s.qBase)
			}
		case "Q":
			if len(stack) > 0 {
				gs = stack[len(stack)-1]
				stack = stack[:len(stack)-1]
			}
		case "g", "rg", "k":
			gs.fill, gs.fillPat = deviceOps[op.Operator], nil
			s.setColor(gs.fill)
		case "G", "RG", "K":
			gs.stroke, gs.strokePat = deviceOps[op.Operator], nil
			s.setColor(gs.stroke)
		case "cs", "CS":
			if len(args) < 1 {
				continue
			}
			n, _ := args[0].(pdf.Name)
			var csObj pdf.Object = n
			switch n {
			case "DeviceGray", "DeviceRGB", "DeviceCMYK", "Pattern":
			default:
				csObj = s.resource("ColorSpace", n)
			}
			if op.Operator == "cs" {
				gs.fill, gs.fillPat = csObj, nil
			} else {
				gs.stroke, gs.strokePat = csObj, nil
			}
			s.setColor(csObj)
		case "sc", "SC", "scn", "SCN":
			cur := gs.fill
			if op.Operator == "SC" || op.Operator == "SCN" {
				cur = gs.stroke
			}
			if op.Operator == "scn" || op.Operator == "SCN" {
				s.setColor(cur)
			}
			if s.c.csFamily(cur) == "Pattern" && len(args) > 0 {
				if n, ok := args[len(args)-1].(pdf.Name); ok {
					p := s.resource("Pattern", n)
					s.usePattern(p, gs)
					if op.Operator == "scn" {
						gs.fillPat = p
					} else {
						gs.strokePat = p
					}
				}
			}
		case "d1":
			// uncoloured glyph: colour operators are ignored
			s.noColor = true
		case "f", "F", "f*":
			s.paint(gs, true, false)
			s.paintTransparency(gs, true, false, true)
		case "S", "s":
			s.paint(gs, false, true)
			s.paintTransparency(gs, false, true, true)
		case "B", "B*", "b", "b*":
			s.paint(gs, true, true)
			s.paintTransparency(gs, true, true, true)
		case "gs":
			if len(args) < 1 {
				continue
			}
			n, _ := args[0].(pdf.Name)
			s.useExtGState(s.resource("ExtGState", n), gs)
		case "ri":
			if len(args) > 0 {
				s.c.checkIntent(args[0], s.loc)
			}
		case "sh":
			if len(args) > 0 {
				if n, ok := args[0].(pdf.Name); ok {
					s.useShading(s.resource("Shading", n), gs)
				}
				s.paintTransparency(gs, true, false, false)
			}
		case "Do":
			if len(args) > 0 {
				if n, ok := args[0].(pdf.Name); ok {
					s.useXObject(s.resource("XObject", n), gs, len(stack))
				}
			}
		case "BI":
			if op.Inline != nil {
				s.useInlineImage(op.Inline, gs)
				s.paintTransparency(gs, true, false, false)
			}
		case "Tf":
			if len(args) > 0 {
				if n, ok := args[0].(pdf.Name); ok {
					obj := s.resource("Font", n)
					gs.font = s.c.useFont(obj, s.loc, s)
				}
			}
		case "Tr":
			if len(args) > 0 {
				if v, ok := pdf.AsInt(args[0]); ok {
					gs.tr = v
				}
			}
		case "Tj", "'":
			if len(args) > 0 {
				s.showText(gs, args[len(args)-1])
			}
		case "\"":
			if len(args) > 0 {
				s.showText(gs, args[len(args)-1])
			}
		case "TJ":
			if len(args) > 0 {
				if a, ok := args[0].(pdf.Array); ok {
					for _, e := range a {
						if _, isStr := e.(pdf.String); isStr {
							s.showText(gs, e)
						}
					}
				}
			}
		case "BDC", "DP":
			// veraPDF resolves named properties (GFOpMarkedContent), which
			// counts for 6.2.2-2
			if len(args) > 0 {
				if n, ok := args[len(args)-1].(pdf.Name); ok {
					s.resource("Properties", n)
				}
			}
		default:
			if !knownOperators[op.Operator] {
				s.c.fail("6.2.2-1", s.loc, "operator %q", op.Operator)
			}
		}
	}
}

var deviceOps = map[string]pdf.Object{
	"g": pdf.Name("DeviceGray"), "G": pdf.Name("DeviceGray"),
	"rg": pdf.Name("DeviceRGB"), "RG": pdf.Name("DeviceRGB"),
	"k": pdf.Name("DeviceCMYK"), "K": pdf.Name("DeviceCMYK"),
}

// showText checks the colours and glyphs shown with the current font.
func (s *contentScan) showText(gs *gstate, str pdf.Object) {
	st, ok := str.(pdf.String)
	if !ok {
		return
	}
	// text rendering modes: 0 fill, 1 stroke, 2 both, 3 neither, 4-7 the
	// same with clipping
	mode := gs.tr
	fill, stroke := mode == 0 || mode == 2 || mode == 4 || mode == 6, mode == 1 || mode == 2 || mode == 5 || mode == 6
	s.paint(gs, fill, stroke)
	if fill || stroke {
		s.paintTransparency(gs, fill, stroke, true)
		if f := gs.font; f != nil && f.subtype == "Type3" && !s.transparent {
			// glyph procedures of the shown codes (TransparencyBehaviour.fontCheck)
			for _, code := range st.Value {
				if f.glyphTransparency[s.c.type3GlyphName(f, code)] {
					s.transparent = true
					break
				}
			}
		}
	}
	if gs.font == nil {
		return
	}
	s.c.showGlyphs(gs.font, st.Value, gs.tr, s.loc)
}

// child creates a scan for a nested content stream (form XObject,
// pattern, appearance stream or glyph procedure) with its own resources
// res, which may be nil.
func (s *contentScan) child(res pdf.Dict, l string, qBase int) *contentScan {
	return &contentScan{c: s.c, pageRes: s.pageRes, objRes: res, nested: true, loc: l, depth: s.depth + 1, page: s.page, qBase: qBase, noColor: s.noColor}
}

func (s *contentScan) useXObject(obj pdf.Object, gs *gstate, qLevel int) {
	st := s.c.stream(obj)
	if st == nil {
		return
	}
	l := loc(obj, s.loc)
	s.paintTransparency(gs, true, false, false)
	switch s.c.name(st.Dict.Get("Subtype")) {
	case "Image":
		if mask, _ := pdf.AsBool(s.c.resolve(st.Dict.Get("ImageMask"))); mask {
			// stencil masks are painted with the fill colour
			s.paint(gs, true, false)
		}
		s.c.checkImage(obj, l, s)
		// GFPDXImage.containsTransparency
		if s.c.stream(st.Dict.Get("SMask")) != nil {
			s.transparent = true
		}
		if v, _ := pdf.AsNumber(s.c.resolve(st.Dict.Get("SMaskInData"))); v > 0 {
			s.transparent = true
		}
	case "Form":
		if s.useForm(obj, st, l, qLevel+s.qBase) {
			s.transparent = true
		}
	case "PS":
		s.c.fail("6.2.9-3", l, "")
	}
}

// useForm checks and scans a form XObject. It reports whether the form
// contains transparency like GFPDXForm.containsTransparency: a
// transparency group or transparency in its content, which veraPDF
// evaluates with a fresh transparency state.
func (s *contentScan) useForm(obj pdf.Object, st *pdf.Stream, l string, qBase int) bool {
	d := st.Dict
	if d.Has("OPI") || s.c.name(d.Get("Subtype2")) == "PS" || d.Has("PS") {
		s.c.fail("6.2.9-1", l, "")
	}
	if d.Has("Ref") {
		s.c.fail("6.2.9-2", l, "")
	}
	group := false
	if g := s.c.dict(d.Get("Group")); g != nil && s.c.name(g.Get("S")) == "Transparency" {
		group = true
		if cs := g.Get("CS"); cs != nil {
			s.c.checkColorSpace(cs, s, l, 0)
		}
	}
	if s.depth >= maxFormDepth {
		return group
	}
	r, isRef := obj.(pdf.Ref)
	if isRef {
		if s.c.scannedStreams[r] {
			return group || s.c.streamTransparency[r]
		}
		s.c.scannedStreams[r] = true
	}
	resObj := d.Get("Resources")
	res := s.c.dict(resObj)
	child := s.child(res, l, qBase)
	child.scan(s.c.contentData(obj))
	if isRef {
		s.c.streamTransparency[r] = child.transparent
	}
	return group || child.transparent
}

func (s *contentScan) usePattern(obj pdf.Object, gs *gstate) {
	d := s.c.dict(obj)
	if d == nil {
		return
	}
	if r, ok := obj.(pdf.Ref); ok {
		if s.c.checkedPattern[r] {
			return
		}
		s.c.checkedPattern[r] = true
	}
	l := loc(obj, s.loc)
	pt, _ := pdf.AsInt(s.c.resolve(d.Get("PatternType")))
	switch pt {
	case 1:
		if s.depth >= maxFormDepth {
			return
		}
		resObj := d.Get("Resources")
		child := s.child(s.c.dict(resObj), l, 0)
		if paintType, _ := pdf.AsInt(s.c.resolve(d.Get("PaintType"))); paintType == 2 {
			child.noColor = true
		}
		child.scan(s.c.contentData(obj))
		if r, ok := obj.(pdf.Ref); ok {
			s.c.streamTransparency[r] = child.transparent
		}
	case 2:
		s.useShading(d.Get("Shading"), gs)
		if g := d.Get("ExtGState"); g != nil {
			s.useExtGState(g, &gstate{})
		}
	}
}

func (s *contentScan) useShading(obj pdf.Object, gs *gstate) {
	d := s.c.dict(obj)
	if d == nil {
		return
	}
	if r, ok := obj.(pdf.Ref); ok {
		if s.c.checkedShading[r] {
			return
		}
		s.c.checkedShading[r] = true
	}
	if cs := d.Get("ColorSpace"); cs != nil {
		s.c.checkColorSpace(cs, s, loc(obj, s.loc), 0)
	}
}

var allowedBlendModes = map[pdf.Name]bool{
	"Normal": true, "Compatible": true, "Multiply": true, "Screen": true, "Overlay": true, "Darken": true,
	"Lighten": true, "ColorDodge": true, "ColorBurn": true, "HardLight": true, "SoftLight": true,
	"Difference": true, "Exclusion": true, "Hue": true, "Saturation": true, "Color": true, "Luminosity": true,
}

var allowedIntents = map[pdf.Name]bool{
	"RelativeColorimetric": true, "AbsoluteColorimetric": true, "Perceptual": true, "Saturation": true,
}

func (c *checker) checkIntent(o pdf.Object, l string) {
	n, ok := c.resolve(o).(pdf.Name)
	if !ok || !allowedIntents[n] {
		c.fail("6.2.6-1", l, "rendering intent %s", pdf.Format(o))
	}
}

// useExtGState applies an ExtGState dictionary and checks it (6.2.5,
// 6.2.6, 6.2.10).
func (s *contentScan) useExtGState(obj pdf.Object, gs *gstate) {
	d := s.c.dict(obj)
	if d == nil {
		return
	}
	l := loc(obj, s.loc)
	first := true
	if r, ok := obj.(pdf.Ref); ok {
		first = !s.c.checkedGS[r]
		s.c.checkedGS[r] = true
	}
	if first {
		if d.Has("TR") {
			s.c.fail("6.2.5-1", l, "")
		}
		if d.Has("TR2") && s.c.name(d.Get("TR2")) != "Default" {
			s.c.fail("6.2.5-2", l, "")
		}
		if d.Has("HTP") {
			s.c.fail("6.2.5-3", l, "")
		}
		if ht := d.Get("HT"); ht != nil {
			s.c.checkHalftone(ht, l)
		}
		if ri := d.Get("RI"); ri != nil {
			s.c.checkIntent(ri, l)
		}
		switch bm := s.c.resolve(d.Get("BM")).(type) {
		case pdf.Name:
			if !allowedBlendModes[bm] {
				s.c.fail("6.2.10-1", l, "blend mode %s", bm)
			}
		case pdf.Array:
			for _, e := range bm {
				if n := s.c.name(e); !allowedBlendModes[n] {
					s.c.fail("6.2.10-1", l, "blend mode %s", pdf.Format(e))
				}
			}
		}
	}
	// TransparencyGraphicsState.copyPropertiesFormExtGState
	if sm := d.Get("SMask"); sm != nil {
		gs.smask = s.c.dict(sm) != nil
	}
	if bm := d.Get("BM"); bm != nil {
		gs.blend = blendIsTransparent(s.c.resolve(bm))
	}
	if v, ok := pdf.AsNumber(s.c.resolve(d.Get("ca"))); ok {
		gs.ca = v
	}
	if v, ok := pdf.AsNumber(s.c.resolve(d.Get("CA"))); ok {
		gs.CA = v
	}
	if sm := s.c.dict(d.Get("SMask")); sm != nil {
		if g := sm.Get("G"); g != nil {
			if st := s.c.stream(g); st != nil {
				s.useForm(g, st, loc(g, l), 0)
			}
		}
	}
	// like veraPDF, the fill overprint flag is taken from op only
	if v, ok := pdf.AsBool(s.c.resolve(d.Get("OP"))); ok {
		gs.OP = v
	}
	if v, ok := pdf.AsBool(s.c.resolve(d.Get("op"))); ok {
		gs.op = v
	}
	if v, ok := pdf.AsInt(s.c.resolve(d.Get("OPM"))); ok {
		gs.opm = v
	}
	if f := s.c.array(d.Get("Font")); len(f) > 0 {
		gs.font = s.c.useFont(f[0], l, s)
	}
}

// blendIsTransparent mirrors the blend mode part of
// TransparencyBehaviour.baseCheck: any blend mode but Normal, including
// Compatible, an array of other than one element, and other values.
func blendIsTransparent(bm pdf.Object) bool {
	switch v := bm.(type) {
	case pdf.Name:
		return v != "Normal"
	case pdf.Array:
		if len(v) != 1 {
			return true
		}
		n, ok := v[0].(pdf.Name)
		return ok && n != "Normal"
	case nil, pdf.Null:
		return false
	}
	return true
}

// checkHalftone checks a halftone dictionary or stream (6.2.5-4 to -6).
func (c *checker) checkHalftone(ht pdf.Object, l string) {
	if c.name(ht) == "Default" {
		return
	}
	d := c.dict(ht)
	if d == nil {
		return
	}
	l = loc(ht, l)
	var check func(d pdf.Dict, colorant string, depth int)
	check = func(d pdf.Dict, colorant string, depth int) {
		t, ok := pdf.AsInt(c.resolve(d.Get("HalftoneType")))
		if !ok || (t != 1 && t != 5) {
			c.fail("6.2.5-4", l, "HalftoneType %s", pdf.Format(d.Get("HalftoneType")))
		}
		if d.Has("HalftoneName") {
			c.fail("6.2.5-5", l, "")
		}
		tf := d.Has("TransferFunction")
		switch colorant {
		case "Default":
		case "", "Cyan", "Magenta", "Yellow", "Black":
			if tf {
				c.fail("6.2.5-6", l, "TransferFunction in the halftone for %q", colorant)
			}
		default:
			if !tf {
				c.fail("6.2.5-6", l, "missing TransferFunction in the halftone for %q", colorant)
			}
		}
		if t == 5 && depth == 0 {
			for _, k := range d.Keys() {
				if k == "Type" || k == "HalftoneType" || k == "HalftoneName" {
					continue
				}
				if sub := c.dict(d[k]); sub != nil {
					check(sub, string(k), depth+1)
				}
			}
		}
	}
	check(d, "", 0)
}

// checkPages checks all pages, their content, annotations and the
// interactive form fields.
func (c *checker) checkPages() {
	for _, p := range c.doc.Pages() {
		// the colour checks of nested streams depend on the Default colour
		// spaces of the page, so they are scanned once per page
		clear(c.scannedStreams)
		clear(c.checkedImages)
		clear(c.checkedPattern)
		clear(c.checkedShading)
		c.checkPage(p)
	}
	c.checkFields()
}

var boxKeys = []pdf.Name{"MediaBox", "CropBox", "BleedBox", "TrimBox", "ArtBox"}

func (c *checker) checkPage(p *pdf.Page) {
	l := p.Location()
	for _, k := range boxKeys {
		var box pdf.Array
		switch k {
		case "MediaBox":
			box = p.MediaBox
		case "CropBox":
			box = p.CropBox
		default:
			box = c.array(p.Dict.Get(k))
		}
		if len(box) < 4 {
			continue
		}
		var v [4]float64
		for i := range 4 {
			v[i], _ = pdf.AsNumber(c.resolve(box[i]))
		}
		w, h := abs(v[2]-v[0]), abs(v[3]-v[1])
		if w < 3 || h < 3 || w > 14400 || h > 14400 {
			c.fail("6.1.13-11", l, "%s %gx%g", k, w, h)
		}
	}
	if p.Dict.Has("AA") {
		c.fail("6.5.2-2", l, "")
	}
	if p.Dict.Has("PresSteps") {
		c.fail("6.10-2", l, "")
	}
	ps := &pageState{}
	// resources inherited from the page tree are not explicitly associated
	// with the content stream (6.2.2-2)
	s := &contentScan{c: c, pageRes: p.Resources, pageInherited: p.InheritedResources, loc: l, page: ps}
	group := c.dict(p.Dict.Get("Group"))
	if group != nil {
		if cs := group.Get("CS"); cs != nil {
			c.checkColorSpace(cs, s, l, 0)
		}
	}
	s.scan(c.contentData(p.Dict.Get("Contents")))
	c.checkAnnotations(p, s)
	// GFPDPage: gOutputCS != null || containsGroupCS || !containsTransparency
	if s.transparent && !c.hasOutputIntent && !c.groupHasColorSpace(group) {
		c.fail("6.2.10-2", l, "")
	}
}

// groupHasColorSpace mirrors GFPDPage.getcontainsGroupCS: the CS entry of
// the group must be a colour space ColorSpaceFactory can build without
// resources.
func (c *checker) groupHasColorSpace(group pdf.Dict) bool {
	if group == nil {
		return false
	}
	var known func(o pdf.Object, depth int) bool
	known = func(o pdf.Object, depth int) bool {
		switch v := c.resolve(o).(type) {
		case pdf.Name:
			switch v {
			case "DeviceGray", "DeviceRGB", "DeviceCMYK", "Pattern":
				return true
			}
		case pdf.Array:
			switch {
			case len(v) == 1 && depth < 8:
				return known(v[0], depth+1)
			case len(v) > 1:
				switch c.name(v[0]) {
				case "CalGray", "CalRGB", "Lab", "ICCBased", "Separation", "DeviceN", "Indexed", "Pattern", "CalCMYK":
					return true
				}
			}
		case pdf.Dict, *pdf.Stream:
			d := c.dict(v)
			pt, _ := pdf.AsInt(c.resolve(d.Get("PatternType")))
			return pt == 1 || pt == 2
		}
		return false
	}
	return known(group.Get("CS"), 0)
}

func abs(f float64) float64 {
	if f < 0 {
		return -f
	}
	return f
}
