package pdfa

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/worldiety/einvoice-validator/internal/pdf"
	"github.com/worldiety/einvoice-validator/internal/report"
)

var (
	xpacketBytesRE    = regexp.MustCompile(`bytes\s*=\s*'[^']*'|bytes\s*=\s*"[^"]*"`)
	xpacketEncodingRE = regexp.MustCompile(`encoding\s*=\s*'[^']*'|encoding\s*=\s*"[^"]*"`)
)

// mainXMP parses the catalog metadata stream.
func (c *checker) mainXMP() (*xmpPacket, string, bool) {
	mdObj := c.doc.Catalog().Get("Metadata")
	md := c.stream(mdObj)
	if md == nil {
		return nil, "", false
	}
	l := loc(mdObj, "catalog metadata")
	data, err := c.doc.Decode(md)
	if err != nil && len(data) == 0 {
		return &xmpPacket{encoding: "UTF-8", err: fmt.Errorf("cannot decode the metadata stream: %v", err)}, l, true
	}
	return parseXMP(data), l, true
}

// checkMetadata checks the XMP metadata (6.6.2, 6.6.4).
func (c *checker) checkMetadata() {
	main, mainLoc, ok := c.mainXMP()
	if !ok {
		c.fail("6.6.2.1-1", loc(c.doc.Trailer().Get("Root"), "catalog"), "")
		c.fail("6.6.4-1", "catalog", "no metadata")
		return
	}
	mainDefs := map[string]*schemaDefs{}
	if main.err == nil {
		mainDefs = buildExtensionDefs(nil, main.schemas)
	}
	c.checkPacket(main, mainLoc, mainDefs, mainDefs)
	c.checkIdentification(main, mainLoc)
	c.checkInfoConsistency(main, mainLoc)

	mainRef, _ := c.doc.Catalog().Get("Metadata").(pdf.Ref)
	for ind := range c.doc.Objects() {
		s, ok := ind.Object.(*pdf.Stream)
		if !ok || ind.Ref.Num == mainRef.Num || c.name(s.Dict.Get("Type")) != "Metadata" {
			continue
		}
		data, err := c.doc.Decode(s)
		var p *xmpPacket
		if err != nil && len(data) == 0 {
			p = &xmpPacket{encoding: "UTF-8", err: fmt.Errorf("cannot decode the metadata stream: %v", err)}
		} else {
			p = parseXMP(data)
		}
		cur := map[string]*schemaDefs{}
		if p.err == nil {
			cur = buildExtensionDefs(mainDefs, p.schemas)
		}
		c.checkPacket(p, ind.Ref.String(), cur, mainDefs)
	}
}

// checkPacket checks one XMP packet. cur are the extension schemas of
// this packet (including inherited value types), main those of the main
// packet.
func (c *checker) checkPacket(p *xmpPacket, l string, cur, main map[string]*schemaDefs) {
	if xpacketBytesRE.MatchString(p.header) {
		c.fail("6.6.2.1-2", l, "")
	}
	if xpacketEncodingRE.MatchString(p.header) {
		c.fail("6.6.2.1-3", l, "")
	}
	if p.encoding != "UTF-8" {
		c.fail("6.6.2.1-5", l, "the packet is encoded as %s", p.encoding)
	}
	if p.err != nil {
		c.fail("6.6.2.1-4", l, "%v", p.err)
		return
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
	return f != nil && f.kind == xmpSimple && f.prefix == prefix
}

// optionalSeq checks an optional field that must be an ordered array.
func optionalSeq(f *xmpNode, prefix string) bool {
	return f == nil || ((f.kind == xmpSeq || f.kind == xmpAlt) && f.prefix == prefix)
}

func (c *checker) undefinedFields(n *xmpNode, ns, l, what string) {
	allowed := extensionFieldNames[ns]
	var bad []string
	for _, f := range n.children {
		ok := f.ns == ns
		if ok {
			ok = false
			for _, a := range allowed {
				if f.local == a {
					ok = true
				}
			}
		}
		if !ok {
			bad = append(bad, fmt.Sprintf("%s(%s)", f.local, f.ns))
		}
	}
	if len(bad) > 0 {
		c.fail("6.6.2.3.2-1", l, "%s contains undefined fields %s", what, strings.Join(bad, ", "))
	}
}

// checkExtensionSchemas checks the PDF/A extension schema container
// (6.6.2.3.2, 6.6.2.3.3).
func (c *checker) checkExtensionSchemas(schemas *xmpNode, l string, defs map[string]*schemaDefs) {
	if schemas.kind != xmpBag || schemas.prefix != "pdfaExtension" {
		c.fail("6.6.2.3.3-1", l, "pdfaExtension:schemas is written as %s:schemas and is %s", schemas.prefix, kindName(schemas.kind))
	}
	if !schemas.isArray() {
		return
	}
	for i, schema := range schemas.children {
		what := fmt.Sprintf("extension schema %d", i+1)
		nsField := fieldOf(schema, nsPDFASchema, "namespaceURI")
		if nsField != nil {
			what = fmt.Sprintf("extension schema %q", nsField.value)
		}
		tc := baseContainer()
		if nsField != nil {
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
				pwhat := fmt.Sprintf("%s, property %d", what, j+1)
				if nf := fieldOf(p, nsPDFAProperty, "name"); nf != nil {
					pwhat = fmt.Sprintf("%s, property %q", what, nf.value)
				}
				c.undefinedFields(p, nsPDFAProperty, l, pwhat)
				if !textField(fieldOf(p, nsPDFAProperty, "name"), "pdfaProperty") {
					c.fail("6.6.2.3.3-7", l, "%s", pwhat)
				}
				vt := fieldOf(p, nsPDFAProperty, "valueType")
				if !textField(vt, "pdfaProperty") || !tc.knownType(vt.value) {
					detail := pwhat
					if vt != nil {
						detail += fmt.Sprintf(", value type %q", vt.value)
					}
					c.fail("6.6.2.3.3-8", l, "%s", detail)
				}
				cat := fieldOf(p, nsPDFAProperty, "category")
				if !textField(cat, "pdfaProperty") || (cat.value != "external" && cat.value != "internal") {
					c.fail("6.6.2.3.3-9", l, "%s", pwhat)
				}
				if !textField(fieldOf(p, nsPDFAProperty, "description"), "pdfaProperty") {
					c.fail("6.6.2.3.3-10", l, "%s", pwhat)
				}
			}
		}
		if types != nil && types.isArray() {
			for j, t := range types.children {
				twhat := fmt.Sprintf("%s, value type %d", what, j+1)
				c.undefinedFields(t, nsPDFAType, l, twhat)
				if !textField(fieldOf(t, nsPDFAType, "type"), "pdfaType") {
					c.fail("6.6.2.3.3-11", l, "%s", twhat)
				}
				if !textField(fieldOf(t, nsPDFAType, "namespaceURI"), "pdfaType") {
					c.fail("6.6.2.3.3-12", l, "%s", twhat)
				}
				if !textField(fieldOf(t, nsPDFAType, "prefix"), "pdfaType") {
					c.fail("6.6.2.3.3-13", l, "%s", twhat)
				}
				if !textField(fieldOf(t, nsPDFAType, "description"), "pdfaType") {
					c.fail("6.6.2.3.3-14", l, "%s", twhat)
				}
				fields := fieldOf(t, nsPDFAType, "field")
				if !optionalSeq(fields, "pdfaType") {
					c.fail("6.6.2.3.3-15", l, "%s", twhat)
				}
				if fields != nil && fields.isArray() {
					for k, f := range fields.children {
						fwhat := fmt.Sprintf("%s, field %d", twhat, k+1)
						c.undefinedFields(f, nsPDFAField, l, fwhat)
						if nf := fieldOf(f, nsPDFAField, "name"); !optionalText(nf, "pdfaField") {
							c.fail("6.6.2.3.3-16", l, "%s", fwhat)
						}
						vt := fieldOf(f, nsPDFAField, "valueType")
						if !optionalText(vt, "pdfaField") || (vt != nil && !tc.knownType(vt.value)) {
							c.fail("6.6.2.3.3-17", l, "%s", fwhat)
						}
						if !optionalText(fieldOf(f, nsPDFAField, "description"), "pdfaField") {
							c.fail("6.6.2.3.3-18", l, "%s", fwhat)
						}
					}
				}
			}
		}
	}
}

// optionalText mirrors veraPDF for the pdfaField fields: a missing field
// is valid text, but its prefix must still be pdfaField.
func optionalText(f *xmpNode, prefix string) bool {
	return f != nil && f.kind == xmpSimple && f.prefix == prefix
}

func kindName(k xmpKind) string {
	switch k {
	case xmpStruct:
		return "a struct"
	case xmpBag:
		return "a Bag"
	case xmpSeq:
		return "a Seq"
	case xmpAlt:
		return "an Alt"
	}
	return "a simple value"
}

// checkIdentification checks the PDF/A identification schema (6.6.4).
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
	if part == nil || part.kind != xmpSimple {
		c.fail("6.6.4-2", l, "pdfaid:part is missing")
	} else if v, err := strconv.Atoi(strings.TrimSpace(part.value)); err != nil || v != want {
		c.fail("6.6.4-2", l, "pdfaid:part is %q, expected %d", part.value, want)
	}
	if conf == nil || conf.kind != xmpSimple || (conf.value != "A" && conf.value != "B" && conf.value != "U") {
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
		if x.n != nil && x.n.prefix != "pdfaid" {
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
		if n.kind == xmpSimple {
			return n.value, true
		}
		if len(n.children) == 0 {
			return "", false
		}
		if preferDefault {
			for _, ch := range n.children {
				if ch.lang == "x-default" {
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
