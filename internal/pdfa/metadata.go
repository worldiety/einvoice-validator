// SPDX-License-Identifier: MPL-2.0
//
// This file is a Go port of parts of veraPDF Library core, veraPDF Parser
// and veraPDF Validation (https://verapdf.org), Copyright (c) 2015-2026
// veraPDF Consortium. veraPDF is licensed under the GPLv3+ or the MPLv2+;
// this port is licensed under the Mozilla Public License 2.0. Go port
// Copyright (c) 2026 worldiety GmbH.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at https://mozilla.org/MPL/2.0/.

package pdfa

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/worldiety/einvoice-validator/internal/pdf"
	"github.com/worldiety/einvoice-validator/internal/report"
)

// xpacketBytesRE and xpacketEncodingRE are veraPDF's patterns for the
// bytes and encoding attributes of the xpacket header (AXLXMPPackage),
// with Java's \s.
var (
	xpacketBytesRE    = regexp.MustCompile(`bytes[ \t\n\x0B\f\r]*=[ \t\n\x0B\f\r]*'[^']*'|bytes[ \t\n\x0B\f\r]*=[ \t\n\x0B\f\r]*"[^"]*"`)
	xpacketEncodingRE = regexp.MustCompile(`encoding[ \t\n\x0B\f\r]*=[ \t\n\x0B\f\r]*'[^']*'|encoding[ \t\n\x0B\f\r]*=[ \t\n\x0B\f\r]*"[^"]*"`)
)

// isMetadataObject mirrors PDMetadata.isMetadataObject of veraPDF.
func (c *checker) isMetadataObject(s *pdf.Stream) bool {
	return s != nil && c.name(s.Dict.Get("Type")) == "Metadata" && c.name(s.Dict.Get("Subtype")) == "XML"
}

// parseMetadata decodes and parses a metadata stream.
func (c *checker) parseMetadata(s *pdf.Stream) *xmpPacket {
	data, err := c.doc.Decode(s)
	if err != nil && len(data) == 0 {
		return &xmpPacket{err: fmt.Errorf("cannot decode the metadata stream: %v", err)}
	}
	return parseXMP(data)
}

// checkMetadata checks the XMP metadata (6.6.2, 6.6.4) of the packets
// veraPDF builds: the main packet from the catalog, if its Metadata entry
// is a metadata object (Type Metadata, Subtype XML), and one packet for
// each metadata object that the Metadata entry of another dictionary
// refers to.
func (c *checker) checkMetadata() {
	mdObj := c.doc.Catalog().Get("Metadata")
	mainStream := c.stream(mdObj)
	var main *xmpPacket
	if mainStream != nil {
		main = c.parseMetadata(mainStream)
	}
	mainDefs := map[string]*schemaDefs{}
	if main != nil && main.err == nil {
		mainDefs = buildExtensionDefs(nil, main.schemas)
	}
	if !c.isMetadataObject(mainStream) {
		detail := "no metadata stream"
		if mainStream != nil {
			detail = "the metadata stream lacks Type Metadata or Subtype XML"
		}
		c.fail("6.6.2.1-1", loc(c.doc.Trailer().Get("Root"), "catalog"), "%s", detail)
	} else {
		mainLoc := loc(mdObj, "catalog metadata")
		c.checkPacket(main, mainLoc, mainDefs, mainDefs)
		c.checkIdentification(main, mainLoc)
		c.checkInfoConsistency(main, mainLoc)
	}
	for _, ref := range c.metadataRefs() {
		p := c.parseMetadata(c.stream(ref))
		if p.err == nil && main != nil && main.err != nil {
			// GFPDMetadata parses the catalog metadata again for its
			// extension schemas; its failure invalidates this packet.
			p = &xmpPacket{err: fmt.Errorf("the catalog metadata cannot be parsed: %v", main.err)}
		}
		cur := map[string]*schemaDefs{}
		if p.err == nil {
			cur = buildExtensionDefs(mainDefs, p.schemas)
		}
		c.checkPacket(p, ref.String(), cur, mainDefs)
	}
}

// metadataRefs returns the metadata objects that the Metadata entry of a
// dictionary other than the catalog refers to (GFCosDict.getMetadata), in
// object order.
func (c *checker) metadataRefs() []pdf.Ref {
	seen := map[pdf.Ref]bool{}
	var refs []pdf.Ref
	var walk func(o pdf.Object, depth int)
	walk = func(o pdf.Object, depth int) {
		if depth > 64 {
			return
		}
		var d pdf.Dict
		switch v := o.(type) {
		case pdf.Dict:
			d = v
		case *pdf.Stream:
			d = v.Dict
		case pdf.Array:
			for _, e := range v {
				walk(e, depth+1)
			}
			return
		default:
			return
		}
		if r, ok := d.Get("Metadata").(pdf.Ref); ok && !seen[r] && c.name(d.Get("Type")) != "Catalog" && c.isMetadataObject(c.stream(r)) {
			seen[r] = true
			refs = append(refs, r)
		}
		for _, k := range d.Keys() {
			walk(d.Get(k), depth+1)
		}
	}
	for ind := range c.doc.Objects() {
		walk(ind.Object, 0)
	}
	return refs
}

// checkPacket checks one XMP packet. cur are the extension schemas of
// this packet (including value types inherited from the main packet),
// main those of the main packet.
func (c *checker) checkPacket(p *xmpPacket, l string, cur, main map[string]*schemaDefs) {
	if p.err != nil {
		// veraPDF builds the package without metadata: the serialization
		// is invalid and the actual encoding unknown.
		c.fail("6.6.2.1-4", l, "%v", p.err)
		c.fail("6.6.2.1-5", l, "the packet cannot be parsed")
		return
	}
	if xpacketBytesRE.MatchString(p.header) {
		c.fail("6.6.2.1-2", l, "")
	}
	if xpacketEncodingRE.MatchString(p.header) {
		c.fail("6.6.2.1-3", l, "")
	}
	switch p.encoding {
	case "UTF-8":
	case "":
		c.fail("6.6.2.1-5", l, "the packet has no rdf:RDF element, so the XMP toolkit reports no encoding")
	default:
		c.fail("6.6.2.1-5", l, "the packet is encoded as %s", p.encoding)
	}
	for _, prop := range p.props {
		name := prop.prefix + ":" + prop.local
		if prop.prefix == "" {
			name = prop.local
		}
		var defs *schemaDefs
		switch {
		case cur[prop.ns].has(prop.ns, prop.local):
			defs = cur[prop.ns]
		case main[prop.ns].has(prop.ns, prop.local):
			defs = main[prop.ns]
		case predefinedSchemas.has(prop.ns, prop.local):
			defs = predefinedSchemas
		}
		if defs == nil {
			c.fail("6.6.2.3.1-1", l, "property %s (%s) is neither predefined nor described by an extension schema", name, prop.ns)
			c.fail("6.6.2.3.1-2", l, "property %s has no known value type", name)
			continue
		}
		t, _ := defs.typeOf(prop.ns, prop.local)
		if !defs.tc.validate(prop, t) {
			c.fail("6.6.2.3.1-2", l, "property %s is not of type %s", name, t)
		}
	}
	if p.schemas != nil {
		c.checkExtensionSchemas(p.schemas, l, cur)
	}
}

// fieldOf returns the field ns:local of a struct node.
func fieldOf(n *xmpNode, ns, local string) *xmpNode { return n.child(ns, local) }

// textField checks that a field is present, simple and written with the
// required prefix.
func textField(f *xmpNode, prefix string) bool {
	return f != nil && f.isSimple() && f.prefix == prefix
}

// optionalSeq checks an optional field that must be an ordered array (Seq
// or Alt) written with the required prefix or none.
func optionalSeq(f *xmpNode, prefix string) bool {
	return f == nil || (f.isOrdered() && (f.prefix == "" || f.prefix == prefix))
}

func (c *checker) undefinedFields(n *xmpNode, ns, l, what string) {
	allowed := extensionFieldNames[ns]
	var bad []string
	for _, f := range n.children {
		if f.ns != ns || !slices.Contains(allowed, f.local) {
			bad = append(bad, fmt.Sprintf("%s(%s)", f.local, f.ns))
		}
	}
	if len(bad) > 0 {
		c.fail("6.6.2.3.2-1", l, "%s contains undefined fields %s", what, strings.Join(bad, ", "))
	}
}

// checkExtensionSchemas checks the PDF/A extension schema container
// (6.6.2.3.2, 6.6.2.3.3) like veraPDF's AXLExtensionSchema* objects.
func (c *checker) checkExtensionSchemas(schemas *xmpNode, l string, defs map[string]*schemaDefs) {
	if !schemas.isBag() || schemas.prefix != "pdfaExtension" {
		c.fail("6.6.2.3.3-1", l, "pdfaExtension:schemas is written with prefix %q and is %s", schemas.prefix, kindName(schemas))
	}
	if !schemas.isArray() {
		return
	}
	for i, schema := range schemas.children {
		what := fmt.Sprintf("extension schema %d", i+1)
		nsField := fieldOf(schema, nsPDFASchema, "namespaceURI")
		tc := emptyContainer
		if nsField != nil {
			what = fmt.Sprintf("extension schema %q", nsField.value)
			if d, ok := defs[nsField.value]; ok {
				tc = d.tc
			}
		}
		c.undefinedFields(schema, nsPDFASchema, l, what)
		if !textField(fieldOf(schema, nsPDFASchema, "schema"), "pdfaSchema") {
			c.fail("6.6.2.3.3-2", l, "%s", what)
		}
		if !textField(nsField, "pdfaSchema") {
			c.fail("6.6.2.3.3-3", l, "%s", what)
		}
		if !textField(fieldOf(schema, nsPDFASchema, "prefix"), "pdfaSchema") {
			c.fail("6.6.2.3.3-4", l, "%s", what)
		}
		props := fieldOf(schema, nsPDFASchema, "property")
		if !optionalSeq(props, "pdfaSchema") {
			c.fail("6.6.2.3.3-5", l, "%s", what)
		}
		types := fieldOf(schema, nsPDFASchema, "valueType")
		if !optionalSeq(types, "pdfaSchema") {
			c.fail("6.6.2.3.3-6", l, "%s", what)
		}
		if props != nil && props.isArray() {
			for j, p := range props.children {
				c.checkExtensionProperty(p, l, fmt.Sprintf("%s, property %d", what, j+1), tc)
			}
		}
		if types != nil && types.isArray() {
			for j, t := range types.children {
				c.checkExtensionValueType(t, l, fmt.Sprintf("%s, value type %d", what, j+1), tc)
			}
		}
	}
}

func (c *checker) checkExtensionProperty(p *xmpNode, l, what string, tc *typeContainer) {
	if nf := fieldOf(p, nsPDFAProperty, "name"); nf != nil {
		what = fmt.Sprintf("%s %q", what[:strings.LastIndexByte(what, ' ')], nf.value)
	}
	c.undefinedFields(p, nsPDFAProperty, l, what)
	if !textField(fieldOf(p, nsPDFAProperty, "name"), "pdfaProperty") {
		c.fail("6.6.2.3.3-7", l, "%s", what)
	}
	vt := fieldOf(p, nsPDFAProperty, "valueType")
	if !textField(vt, "pdfaProperty") || !tc.knownType(vt.value) {
		detail := what
		if vt != nil {
			detail += fmt.Sprintf(", value type %q", vt.value)
		}
		c.fail("6.6.2.3.3-8", l, "%s", detail)
	}
	cat := fieldOf(p, nsPDFAProperty, "category")
	if !textField(cat, "pdfaProperty") || (cat.value != "external" && cat.value != "internal") {
		c.fail("6.6.2.3.3-9", l, "%s", what)
	}
	if !textField(fieldOf(p, nsPDFAProperty, "description"), "pdfaProperty") {
		c.fail("6.6.2.3.3-10", l, "%s", what)
	}
}

func (c *checker) checkExtensionValueType(t *xmpNode, l, what string, tc *typeContainer) {
	c.undefinedFields(t, nsPDFAType, l, what)
	if !textField(fieldOf(t, nsPDFAType, "type"), "pdfaType") {
		c.fail("6.6.2.3.3-11", l, "%s", what)
	}
	if !textField(fieldOf(t, nsPDFAType, "namespaceURI"), "pdfaType") {
		c.fail("6.6.2.3.3-12", l, "%s", what)
	}
	if !textField(fieldOf(t, nsPDFAType, "prefix"), "pdfaType") {
		c.fail("6.6.2.3.3-13", l, "%s", what)
	}
	if !textField(fieldOf(t, nsPDFAType, "description"), "pdfaType") {
		c.fail("6.6.2.3.3-14", l, "%s", what)
	}
	fields := fieldOf(t, nsPDFAType, "field")
	if !optionalSeq(fields, "pdfaType") {
		c.fail("6.6.2.3.3-15", l, "%s", what)
	}
	if fields == nil || !fields.isArray() {
		return
	}
	for k, f := range fields.children {
		fwhat := fmt.Sprintf("%s, field %d", what, k+1)
		c.undefinedFields(f, nsPDFAField, l, fwhat)
		// a missing name, value type or description fails as well:
		// veraPDF requires its prefix to be pdfaField
		if !textField(fieldOf(f, nsPDFAField, "name"), "pdfaField") {
			c.fail("6.6.2.3.3-16", l, "%s", fwhat)
		}
		vt := fieldOf(f, nsPDFAField, "valueType")
		if !textField(vt, "pdfaField") || !tc.knownType(vt.value) {
			c.fail("6.6.2.3.3-17", l, "%s", fwhat)
		}
		if !textField(fieldOf(f, nsPDFAField, "description"), "pdfaField") {
			c.fail("6.6.2.3.3-18", l, "%s", fwhat)
		}
	}
}

func kindName(n *xmpNode) string {
	switch {
	case n.isStruct():
		return "a struct"
	case n.isAlt():
		return "an Alt"
	case n.isSeq():
		return "a Seq"
	case n.isArray():
		return "a Bag"
	}
	return "a simple value"
}

// javaParseInt mirrors java.lang.Integer.parseInt: an optional sign and
// decimal digits of any script, no white space, within 32 bits.
func javaParseInt(s string) (int64, bool) {
	rs := []rune(s)
	if len(rs) == 0 {
		return 0, false
	}
	neg := false
	if rs[0] == '-' || rs[0] == '+' {
		neg = rs[0] == '-'
		rs = rs[1:]
		if len(rs) == 0 {
			return 0, false
		}
	}
	var v int64
	for _, r := range rs {
		d := javaDigit(r)
		if d < 0 {
			return 0, false
		}
		if v = v*10 + int64(d); v > 1<<31 {
			return 0, false
		}
	}
	if neg {
		v = -v
	}
	if v > 1<<31-1 {
		return 0, false
	}
	return v, true
}

// javaDigit mirrors Character.digit(r, 10): the value of a decimal digit
// of any script, or -1. Decimal digits come in runs of ten starting with
// zero.
func javaDigit(r rune) int {
	if r >= '0' && r <= '9' {
		return int(r - '0')
	}
	if !unicode.IsDigit(r) {
		return -1
	}
	for _, rg := range unicode.Nd.R16 {
		if rune(rg.Lo) <= r && r <= rune(rg.Hi) {
			return int(r-rune(rg.Lo)) / int(rg.Stride) % 10
		}
	}
	for _, rg := range unicode.Nd.R32 {
		if rune(rg.Lo) <= r && r <= rune(rg.Hi) {
			return int(r-rune(rg.Lo)) / int(rg.Stride) % 10
		}
	}
	return -1
}

// checkIdentification checks the PDF/A identification schema (6.6.4)
// like veraPDF's AXLPDFAIdentification: a part that is not simple or not
// an integer counts as missing, and properties written without prefix
// pass the prefix rules.
func (c *checker) checkIdentification(p *xmpPacket, l string) {
	var part, conf, amd, corr *xmpNode
	found := false
	if p.err == nil {
		for _, prop := range p.props {
			if prop.ns != nsPDFAID {
				continue
			}
			found = true
			switch prop.local {
			case "part":
				part = prop
			case "conformance":
				conf = prop
			case "amd":
				amd = prop
			case "corr":
				corr = prop
			}
		}
	}
	if !found {
		c.fail("6.6.4-1", l, "")
		return
	}
	want := c.opts.Part
	switch {
	case part == nil:
		c.fail("6.6.4-2", l, "pdfaid:part is missing")
	case !part.isSimple():
		c.fail("6.6.4-2", l, "pdfaid:part is not a simple value")
	default:
		if v, ok := javaParseInt(part.value); !ok || v != int64(want) {
			c.fail("6.6.4-2", l, "pdfaid:part is %q, expected %d", part.value, want)
		}
	}
	if conf == nil || !conf.isSimple() || (conf.value != "A" && conf.value != "B" && conf.value != "U") {
		v := ""
		if conf != nil {
			v = conf.value
		}
		c.fail("6.6.4-3", l, "pdfaid:conformance is %q", v)
	}
	for _, x := range []struct {
		n    *xmpNode
		rule string
	}{{part, "6.6.4-4"}, {conf, "6.6.4-5"}, {amd, "6.6.4-6"}, {corr, "6.6.4-7"}} {
		if x.n != nil && x.n.prefix != "" && x.n.prefix != "pdfaid" {
			c.fail(x.rule, l, "prefix %q", x.n.prefix)
		}
	}
}

// RuleInfoXMP is the rule ID of the warnings about differences between the
// document information dictionary and the XMP metadata. ISO 19005-3 does
// not require this consistency (ISO 19005-1 did, ISO 32000-1, 14.3.3
// recommends it); veraPDF's PDF/A-3b profile has no such rule.
const RuleInfoXMP = "INFO-XMP"

// checkInfoConsistency compares the document information dictionary
// with the corresponding XMP properties and reports differences as
// warnings.
func (c *checker) checkInfoConsistency(p *xmpPacket, l string) {
	info := c.doc.Info()
	if info == nil || p.err != nil {
		return
	}
	prop := func(ns, local string) *xmpNode {
		for _, n := range p.props {
			if n.ns == ns && n.local == local {
				return n
			}
		}
		return nil
	}
	firstItem := func(n *xmpNode, preferDefault bool) (string, bool) {
		if n == nil {
			return "", false
		}
		if n.isSimple() {
			return n.value, true
		}
		if len(n.children) == 0 {
			return "", false
		}
		if preferDefault {
			for _, ch := range n.children {
				if lang, _ := ch.lang(); lang == "x-default" {
					return ch.value, true
				}
			}
		}
		return n.children[0].value, true
	}
	type entry struct {
		key       pdf.Name
		ns, local string
		date      bool
	}
	entries := []entry{
		{"Title", nsDC, "title", false},
		{"Author", nsDC, "creator", false},
		{"Subject", nsDC, "description", false},
		{"Keywords", nsPDF, "Keywords", false},
		{"Creator", nsXMP, "CreatorTool", false},
		{"Producer", nsPDF, "Producer", false},
		{"CreationDate", nsXMP, "CreateDate", true},
		{"ModDate", nsXMP, "ModifyDate", true},
	}
	for _, e := range entries {
		s, ok := c.resolve(info.Get(e.key)).(pdf.String)
		if !ok {
			continue
		}
		iv := s.Text()
		xv, ok := firstItem(prop(e.ns, e.local), true)
		name := e.ns
		switch e.ns {
		case nsDC:
			name = "dc:" + e.local
		case nsPDF:
			name = "pdf:" + e.local
		case nsXMP:
			name = "xmp:" + e.local
		}
		if !ok {
			c.warn(RuleInfoXMP, l, fmt.Sprintf("the document information entry %s has no equivalent %s in the XMP metadata", e.key, name))
			continue
		}
		same := iv == xv
		if e.date {
			t1, ok1 := parsePDFDate(iv)
			t2, ok2 := parseXMPDate(xv)
			same = ok1 && ok2 && t1.Equal(t2)
		}
		if !same {
			c.warn(RuleInfoXMP, l, fmt.Sprintf("the document information entry %s (%q) differs from %s (%q) in the XMP metadata", e.key, iv, name, xv))
		}
	}
}

func (c *checker) warn(id, l, msg string) {
	c.findings = append(c.findings, report.Finding{Source: report.SourcePDFA, Severity: report.Warning, RuleID: id, Message: msg, Location: l})
}

var pdfDateRE = regexp.MustCompile(`^D?:?(\d{4})(\d{2})?(\d{2})?(\d{2})?(\d{2})?(\d{2})?([Zz+\-])?(\d{2})?'?(\d{2})?'?$`)

// parsePDFDate parses a PDF date string (ISO 32000-1, 7.9.4).
func parsePDFDate(s string) (time.Time, bool) {
	m := pdfDateRE.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return time.Time{}, false
	}
	num := func(s string, def int) int {
		if s == "" {
			return def
		}
		v, _ := strconv.Atoi(s)
		return v
	}
	loc := time.UTC
	switch m[7] {
	case "+", "-":
		off := num(m[8], 0)*3600 + num(m[9], 0)*60
		if m[7] == "-" {
			off = -off
		}
		loc = time.FixedZone("", off)
	}
	return time.Date(num(m[1], 0), time.Month(num(m[2], 1)), num(m[3], 1), num(m[4], 0), num(m[5], 0), num(m[6], 0), 0, loc), true
}

// parseXMPDate parses an XMP (ISO 8601) date.
func parseXMPDate(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05", "2006-01-02T15:04Z07:00", "2006-01-02T15:04", "2006-01-02", "2006-01", "2006"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}
