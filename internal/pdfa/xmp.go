// SPDX-License-Identifier: BSD-3-Clause
//
// This file is a Go port of parts of veraPDF's fork of the Adobe XMP Toolkit
// for Java (the xmp-core module of veraPDF Library, https://verapdf.org).
// Copyright 2006 Adobe Systems Incorporated; Copyright (c) 2015-2026 veraPDF
// Consortium; Go port Copyright (c) 2026 worldiety GmbH. All rights
// reserved.
//
// Use of this source code is governed by the BSD 3-Clause licence in
// LICENSES/BSD-3-Clause.txt.

package pdfa

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf16"
)

// Namespaces used by XMP and PDF/A.
const (
	nsRDF          = "http://www.w3.org/1999/02/22-rdf-syntax-ns#"
	nsXMPMeta      = "adobe:ns:meta/"
	nsPDFAID       = "http://www.aiim.org/pdfa/ns/id/"
	nsPDFAExt      = "http://www.aiim.org/pdfa/ns/extension/"
	nsPDFASchema   = "http://www.aiim.org/pdfa/ns/schema#"
	nsPDFAProperty = "http://www.aiim.org/pdfa/ns/property#"
	nsPDFAType     = "http://www.aiim.org/pdfa/ns/type#"
	nsPDFAField    = "http://www.aiim.org/pdfa/ns/field#"
	nsDC           = "http://purl.org/dc/elements/1.1/"
	nsDCDeprecated = "http://purl.org/dc/1.1/"
	nsXMP          = "http://ns.adobe.com/xap/1.0/"
	nsPDF          = "http://ns.adobe.com/pdf/1.3/"
)

// xmpOpt are the option bits of an XMP node (org.verapdf.xmp.options.
// PropertyOptions).
type xmpOpt uint32

const (
	optURI            xmpOpt = 0x2
	optHasQualifiers  xmpOpt = 0x10
	optQualifier      xmpOpt = 0x20
	optHasLanguage    xmpOpt = 0x40
	optHasType        xmpOpt = 0x80
	optStruct         xmpOpt = 0x100
	optArray          xmpOpt = 0x200
	optArrayOrdered   xmpOpt = 0x400
	optArrayAlternate xmpOpt = 0x800
	optArrayAltText   xmpOpt = 0x1000
	optSchemaNode     xmpOpt = 0x80000000
)

// xmpNode is a node of the XMP data model as built by the XMP toolkit
// (org.verapdf.xmp.impl.XMPNode): a schema, property, struct field, array
// item or qualifier.
type xmpNode struct {
	// name is the toolkit's node name: the registered prefix and the local
	// name for properties and fields, "[]" for array items, the qualified
	// name as written for qualifiers, the namespace for schema nodes.
	name string
	// ns and local are the namespace and local name of properties and
	// fields; array items have neither.
	ns, local string
	// prefix is the prefix used in the packet; "" stands for none.
	prefix        string
	value         string
	opts          xmpOpt
	children      []*xmpNode
	quals         []*xmpNode
	hasValueChild bool
}

func (n *xmpNode) isSimple() bool    { return n.opts&(optArray|optStruct) == 0 }
func (n *xmpNode) isStruct() bool    { return n.opts&optStruct != 0 }
func (n *xmpNode) isArray() bool     { return n.opts&optArray != 0 }
func (n *xmpNode) isOrdered() bool   { return n.opts&optArrayOrdered != 0 }
func (n *xmpNode) isAlternate() bool { return n.opts&optArrayAlternate != 0 }

// isBag, isSeq and isAlt classify arrays like veraPDF's ArrayTypeValidator.
func (n *xmpNode) isBag() bool { return n.isArray() && !n.isOrdered() && !n.isAlternate() }
func (n *xmpNode) isSeq() bool { return n.isOrdered() && !n.isAlternate() }
func (n *xmpNode) isAlt() bool { return n.isAlternate() }

// lang returns the xml:lang qualifier.
func (n *xmpNode) lang() (string, bool) {
	for _, q := range n.quals {
		if q.name == "xml:lang" {
			return q.value, true
		}
	}
	return "", false
}

// child returns the field of a struct node with the given name.
func (n *xmpNode) child(ns, local string) *xmpNode {
	for _, c := range n.children {
		if c.ns == ns && c.local == local {
			return c
		}
	}
	return nil
}

func (n *xmpNode) findChild(name string) *xmpNode {
	for _, c := range n.children {
		if c.name == name {
			return c
		}
	}
	return nil
}

// addChild appends or, for index 0, prepends a child; duplicate property
// or field names are rejected (XMPNode.assertChildNotExisting).
func (n *xmpNode) addChild(c *xmpNode, first bool) error {
	if c.name != "[]" && n.findChild(c.name) != nil {
		return fmt.Errorf("duplicate property or field node %q", c.name)
	}
	if first {
		n.children = slices.Insert(n.children, 0, c)
	} else {
		n.children = append(n.children, c)
	}
	return nil
}

// addQualifier mirrors XMPNode.addQualifier: xml:lang comes first, rdf:type
// second.
func (n *xmpNode) addQualifier(q *xmpNode) error {
	for _, x := range n.quals {
		if q.name != "[]" && x.name == q.name {
			return fmt.Errorf("duplicate %q qualifier", q.name)
		}
	}
	q.opts |= optQualifier
	n.opts |= optHasQualifiers
	switch q.name {
	case "xml:lang":
		n.opts |= optHasLanguage
		n.quals = slices.Insert(n.quals, 0, q)
	case "rdf:type":
		n.opts |= optHasType
		at := 0
		if n.opts&optHasLanguage != 0 {
			at = 1
		}
		n.quals = slices.Insert(n.quals, min(at, len(n.quals)), q)
	default:
		n.quals = append(n.quals, q)
	}
	return nil
}

func (n *xmpNode) removeQualifier(q *xmpNode) {
	switch q.name {
	case "xml:lang":
		n.opts &^= optHasLanguage
	case "rdf:type":
		n.opts &^= optHasType
	}
	n.quals = slices.DeleteFunc(n.quals, func(x *xmpNode) bool { return x == q })
	if len(n.quals) == 0 {
		n.opts &^= optHasQualifiers
	}
}

// xmpPacket is a parsed XMP packet.
type xmpPacket struct {
	// header is the data of the xpacket processing instruction, if any.
	header string
	// encoding is the encoding the toolkit reports as actual encoding;
	// it is empty if the packet has no rdf:RDF element or is invalid.
	encoding string
	// err is the reason the serialization is invalid, or nil.
	err error
	// props are the top-level properties without pdfaExtension:schemas.
	props []*xmpNode
	// schemas is the pdfaExtension:schemas property, if any.
	schemas *xmpNode
}

// parseXMP parses an XMP packet like veraPDF (VeraPDFMeta.parse): the XMP
// toolkit's XML and RDF parsing without normalization. A parse error makes
// the serialization invalid (6.6.2.1-4).
func parseXMP(data []byte) *xmpPacket {
	p := &xmpPacket{}
	doc, enc, err := parseXMPXML(data)
	if err != nil {
		p.err = err
		return p
	}
	rdf, header := findRDF(doc, "")
	if rdf == nil {
		// XMPMetaParser returns empty metadata without an actual encoding
		return p
	}
	p.encoding = enc
	p.header = header
	b := &rdfParser{reg: newNSRegistry(), root: &xmpNode{}}
	if err := b.nodeElementList(rdf); err != nil {
		p.err = err
		return p
	}
	// VeraPDFMeta.update: the properties of all schemas in order; the
	// last pdfaExtension:schemas property is the extension container.
	for _, schema := range b.schemas {
		for _, pr := range schema.children {
			if pr.ns == nsPDFAExt && pr.local == "schemas" {
				p.schemas = pr
				continue
			}
			p.props = append(p.props, pr)
		}
	}
	return p
}

// findRDF mirrors XMPMetaParser.findRootNode: it searches the rdf:RDF
// element in document order and returns it with the data of the last
// xpacket processing instruction visited before.
func findRDF(nodes []*xmlNode, header string) (*xmlNode, string) {
	for _, n := range nodes {
		switch n.kind {
		case xmlPI:
			if n.local == "xpacket" {
				header = n.data
			}
			continue
		case xmlText:
			continue
		}
		if n.ns == nsXMPMeta && (n.local == "xmpmeta" || n.local == "xapmeta") {
			return findRDF(n.children, header)
		}
		if n.kind == xmlElement && n.ns == nsRDF && n.local == "RDF" {
			return n, header
		}
		var r *xmlNode
		if r, header = findRDF(n.children, header); r != nil {
			return r, header
		}
	}
	return nil, header
}

// nsRegistry mirrors the toolkit's schema registry: the standard
// namespaces plus those registered while parsing one packet.
type nsRegistry struct {
	prefixOf map[string]string // namespace → prefix with colon
	nsOf     map[string]string // prefix with colon → namespace
}

var standardNamespaces = [][2]string{
	{nsXML, "xml"}, {nsRDF, "rdf"}, {nsDC, "dc"}, {"http://iptc.org/std/Iptc4xmpCore/1.0/xmlns/", "Iptc4xmpCore"},
	{"http://iptc.org/std/Iptc4xmpExt/2008-02-29/", "Iptc4xmpExt"}, {"http://ns.adobe.com/DICOM/", "DICOM"},
	{"http://ns.useplus.org/ldf/xmp/1.0/", "plus"}, {nsXMPMeta, "x"}, {"http://ns.adobe.com/iX/1.0/", "iX"},
	{nsXMP, "xmp"}, {nsXMPRights, "xmpRights"}, {nsXMPMM, "xmpMM"}, {nsXMPBJ, "xmpBJ"},
	{"http://ns.adobe.com/xmp/note/", "xmpNote"}, {nsPDF, "pdf"}, {"http://ns.adobe.com/pdfx/1.3/", "pdfx"},
	{"http://www.npes.org/pdfx/ns/id/", "pdfxid"}, {nsPDFASchema, "pdfaSchema"}, {nsPDFAProperty, "pdfaProperty"},
	{nsPDFAType, "pdfaType"}, {nsPDFAField, "pdfaField"}, {nsPDFAID, "pdfaid"}, {nsPDFAExt, "pdfaExtension"},
	{nsPhotoshop, "photoshop"}, {"http://ns.adobe.com/album/1.0/", "album"}, {nsEXIF, "exif"},
	{"http://cipa.jp/exif/1.0/", "exifEX"}, {nsEXIFAux, "aux"}, {nsTIFF, "tiff"}, {"http://ns.adobe.com/png/1.0/", "png"},
	{"http://ns.adobe.com/jpeg/1.0/", "jpeg"}, {"http://ns.adobe.com/jp2k/1.0/", "jp2k"}, {nsCameraRaw, "crs"},
	{"http://ns.adobe.com/StockPhoto/1.0/", "bmsp"}, {"http://ns.adobe.com/creatorAtom/1.0/", "creatorAtom"},
	{"http://ns.adobe.com/asf/1.0/", "asf"}, {"http://ns.adobe.com/xmp/wav/1.0/", "wav"},
	{"http://ns.adobe.com/bwf/bext/1.0/", "bext"}, {"http://ns.adobe.com/riff/info/", "riffinfo"},
	{"http://ns.adobe.com/xmp/1.0/Script/", "xmpScript"}, {"http://ns.adobe.com/TransformXMP/", "txmp"},
	{"http://ns.adobe.com/swf/1.0/", "swf"}, {nsDM, "xmpDM"}, {"http://ns.adobe.com/xmp/transient/1.0/", "xmpx"},
	{"http://ns.adobe.com/xap/1.0/t/", "xmpT"}, {nsXMPTPg, "xmpTPg"}, {nsGraphics, "xmpG"}, {nsImage, "xmpGImg"},
	{nsFont, "stFnt"}, {nsDimensions, "stDim"}, {nsResEvent, "stEvt"}, {nsResRef, "stRef"}, {nsVersion, "stVer"},
	{nsJob, "stJob"}, {"http://ns.adobe.com/xap/1.0/sType/ManifestItem#", "stMfs"},
	{"http://ns.adobe.com/xmp/Identifier/qual/1.0/", "xmpidq"},
}

func newNSRegistry() *nsRegistry {
	r := &nsRegistry{prefixOf: map[string]string{}, nsOf: map[string]string{}}
	for _, s := range standardNamespaces {
		r.prefixOf[s[0]] = s[1] + ":"
		r.nsOf[s[1]+":"] = s[0]
	}
	return r
}

// register mirrors XMPSchemaRegistryImpl.registerNamespace.
func (r *nsRegistry) register(ns, suggested string) (string, error) {
	if !strings.HasSuffix(suggested, ":") {
		suggested += ":"
	}
	if !isToolkitNameNS(suggested[:len(suggested)-1]) {
		return "", errors.New("the prefix is a bad XML name")
	}
	if p, ok := r.prefixOf[ns]; ok {
		return p, nil
	}
	if _, taken := r.nsOf[suggested]; taken {
		base := suggested[:len(suggested)-1]
		for i := 1; ; i++ {
			gen := fmt.Sprintf("%s_%d_:", base, i)
			if _, taken := r.nsOf[gen]; !taken {
				suggested = gen
				break
			}
		}
	}
	r.prefixOf[ns] = suggested
	r.nsOf[suggested] = ns
	return suggested, nil
}

// isToolkitNameNS mirrors Utils.isXMLNameNS of the toolkit, which works on
// UTF-16 units and so rejects supplementary characters.
func isToolkitNameNS(s string) bool {
	units := utf16.Encode([]rune(s))
	for i, u := range units {
		r := rune(u)
		if r == ':' || (r >= 0xD800 && r <= 0xDFFF) {
			return false
		}
		if i == 0 && !isNameStart(r) || i > 0 && !isNameChar(r) {
			return false
		}
	}
	return true
}

// rdfParser is a port of org.verapdf.xmp.impl.ParseRDF.
type rdfParser struct {
	reg     *nsRegistry
	root    *xmpNode
	schemas []*xmpNode
	depth   int
	nodes   int
}

// RDF term kinds of ParseRDF.getRDFTermKind.
const (
	termOther = iota
	termRDF
	termID
	termAbout
	termParseType
	termResource
	termNodeID
	termDatatype
	termDescription
	termLI
	termAboutEach
	termAboutEachPrefix
	termBagID
)

// termKind classifies an element or attribute; for attributes owner is
// the namespace of the element.
func termKind(ns, local string, isAttr bool, ownerNS string) int {
	if ns == "" && (local == "about" || local == "ID") && isAttr && ownerNS == nsRDF {
		ns = nsRDF
	}
	if ns != nsRDF {
		return termOther
	}
	switch local {
	case "li":
		return termLI
	case "parseType":
		return termParseType
	case "Description":
		return termDescription
	case "about":
		return termAbout
	case "resource":
		return termResource
	case "RDF":
		return termRDF
	case "ID":
		return termID
	case "nodeID":
		return termNodeID
	case "datatype":
		return termDatatype
	case "aboutEach":
		return termAboutEach
	case "aboutEachPrefix":
		return termAboutEachPrefix
	case "bagID":
		return termBagID
	}
	return termOther
}

func elemTerm(x *xmlNode) int {
	if x.kind != xmlElement {
		return termOther
	}
	return termKind(x.ns, x.local, false, "")
}

func attrTerm(a *xmlAttr, owner *xmlNode) int { return termKind(a.ns, a.local, true, owner.ns) }

func isPropertyElementName(t int) bool {
	return t != termDescription && !(t >= termAboutEach && t <= termBagID) && !(t >= termRDF && t <= termDatatype)
}

// isWhitespaceNode mirrors ParseRDF.isWhitespaceNode: a text node (not a
// CDATA section) of Java white space.
func isWhitespaceNode(x *xmlNode) bool {
	if x.kind != xmlText {
		return false
	}
	for _, r := range x.data {
		if !isJavaWhitespace(r) {
			return false
		}
	}
	return true
}

// isJavaWhitespace mirrors java.lang.Character.isWhitespace.
func isJavaWhitespace(r rune) bool {
	switch {
	case r == 0x00A0 || r == 0x2007 || r == 0x202F:
		return false
	case r >= 0x09 && r <= 0x0D, r >= 0x1C && r <= 0x1F:
		return true
	}
	return unicode.In(r, unicode.Zs, unicode.Zl, unicode.Zp)
}

func rdfErr(format string, args ...any) error { return fmt.Errorf(format, args...) }

const maxXMPNodes = 100000

func (b *rdfParser) enter() error {
	b.nodes++
	if b.nodes > maxXMPNodes {
		return rdfErr("more than %d XMP nodes", maxXMPNodes)
	}
	return nil
}

// nodeElementList handles the children of rdf:RDF (7.2.10).
func (b *rdfParser) nodeElementList(rdf *xmlNode) error {
	for _, c := range rdf.children {
		if isWhitespaceNode(c) {
			continue
		}
		if err := b.nodeElement(b.root, c, true); err != nil {
			return err
		}
	}
	return nil
}

// nodeElement handles rdf:Description and typed nodes (7.2.11).
func (b *rdfParser) nodeElement(parent *xmpNode, x *xmlNode, top bool) error {
	t := elemTerm(x)
	switch {
	case t != termDescription && t != termOther:
		return rdfErr("node element must be rdf:Description or typed node")
	case top && t == termOther:
		return rdfErr("top level typed node not allowed")
	}
	if err := b.nodeElementAttrs(parent, x, top); err != nil {
		return err
	}
	return b.propertyElementList(parent, x, top)
}

// nodeElementAttrs handles the attributes of a node element.
func (b *rdfParser) nodeElementAttrs(parent *xmpNode, x *xmlNode, top bool) error {
	exclusive := 0
	for _, a := range x.attrs {
		switch t := attrTerm(a, x); t {
		case termID, termNodeID, termAbout:
			if exclusive > 0 {
				return rdfErr("mutually exclusive about, ID, nodeID attributes")
			}
			exclusive++
			if top && t == termAbout {
				if parent.name != "" {
					if parent.name != a.value && a.value != "" {
						return rdfErr("mismatched top level rdf:about values")
					}
				} else {
					parent.name = a.value
				}
			}
		case termOther:
			if _, err := b.addChildNode(parent, a.ns, a.local, a.prefix, a.value, top); err != nil {
				return err
			}
		default:
			return rdfErr("invalid nodeElement attribute %s", a.qname)
		}
	}
	return nil
}

// propertyElementList handles the property elements of a node element
// (7.2.13).
func (b *rdfParser) propertyElementList(parent *xmpNode, x *xmlNode, top bool) error {
	for _, c := range x.children {
		if isWhitespaceNode(c) {
			continue
		}
		if c.kind != xmlElement {
			return rdfErr("expected property element node not found")
		}
		if err := b.propertyElement(parent, c, top); err != nil {
			return err
		}
	}
	return nil
}

// propertyElement dispatches the forms of property elements (7.2.14).
// Like the toolkit it decides by the first attribute other than xml:lang
// in the attribute order of the DOM.
func (b *rdfParser) propertyElement(parent *xmpNode, x *xmlNode, top bool) error {
	if err := b.enter(); err != nil {
		return err
	}
	b.depth++
	defer func() { b.depth-- }()
	if b.depth > maxXMLDepth {
		return rdfErr("XMP nested too deeply")
	}
	if !isPropertyElementName(elemTerm(x)) {
		return rdfErr("invalid property element name %s", x.qname)
	}
	if len(x.attrs) > 3 {
		return b.emptyPropertyElement(parent, x, top)
	}
	for _, a := range x.attrs {
		if a.qname == "xml:lang" {
			continue
		}
		switch {
		case a.local == "datatype" && a.ns == nsRDF:
			return b.literalPropertyElement(parent, x, top)
		case !(a.local == "parseType" && a.ns == nsRDF):
			return b.emptyPropertyElement(parent, x, top)
		case a.value == "Literal":
			return rdfErr("ParseTypeLiteral property element not allowed")
		case a.value == "Resource":
			return b.parseTypeResourcePropertyElement(parent, x, top)
		case a.value == "Collection":
			return rdfErr("ParseTypeCollection property element not allowed")
		}
		return rdfErr("ParseTypeOther property element not allowed")
	}
	if len(x.children) == 0 {
		return b.emptyPropertyElement(parent, x, top)
	}
	for _, c := range x.children {
		if c.kind != xmlText {
			return b.resourcePropertyElement(parent, x, top)
		}
	}
	return b.literalPropertyElement(parent, x, top)
}

func (b *rdfParser) addLang(n *xmpNode, value string) error {
	return n.addQualifier(&xmpNode{name: "xml:lang", value: normalizeLangValue(value)})
}

// resourcePropertyElement handles structs, arrays and typed nodes
// (7.2.15).
func (b *rdfParser) resourcePropertyElement(parent *xmpNode, x *xmlNode, top bool) error {
	if top && x.qname == "iX:changes" {
		return nil
	}
	n, err := b.addChildNode(parent, x.ns, x.local, x.prefix, "", top)
	if err != nil {
		return err
	}
	for _, a := range x.attrs {
		switch {
		case a.qname == "xml:lang":
			if err := b.addLang(n, a.value); err != nil {
				return err
			}
		case a.local == "ID" && a.ns == nsRDF:
		default:
			return rdfErr("invalid attribute %s for resource property element", a.qname)
		}
	}
	found := false
	for _, c := range x.children {
		if isWhitespaceNode(c) {
			continue
		}
		switch {
		case c.kind == xmlElement && !found:
			isRDF := c.ns == nsRDF
			switch {
			case isRDF && c.local == "Bag":
				n.opts |= optArray
			case isRDF && c.local == "Seq":
				n.opts |= optArray | optArrayOrdered
			case isRDF && c.local == "Alt":
				n.opts |= optArray | optArrayOrdered | optArrayAlternate
			default:
				n.opts |= optStruct
				if !isRDF && c.local != "Description" {
					if c.ns == "" {
						return rdfErr("all XML elements must be in a namespace")
					}
					if err := n.addQualifier(&xmpNode{name: "rdf:type", value: c.ns + ":" + c.local}); err != nil {
						return err
					}
				}
			}
			if err := b.nodeElement(n, c, false); err != nil {
				return err
			}
			if n.hasValueChild {
				if err := fixupQualifiedNode(n); err != nil {
					return err
				}
			} else if n.isAlternate() {
				detectAltText(n)
			}
			found = true
		case found:
			return rdfErr("invalid child of resource property element")
		default:
			return rdfErr("children of resource property element must be XML elements")
		}
	}
	if !found {
		return rdfErr("missing child of resource property element")
	}
	return nil
}

// literalPropertyElement handles a property with a text value (7.2.16).
func (b *rdfParser) literalPropertyElement(parent *xmpNode, x *xmlNode, top bool) error {
	n, err := b.addChildNode(parent, x.ns, x.local, x.prefix, "", top)
	if err != nil {
		return err
	}
	for _, a := range x.attrs {
		switch {
		case a.qname == "xml:lang":
			if err := b.addLang(n, a.value); err != nil {
				return err
			}
		case a.ns == nsRDF && (a.local == "ID" || a.local == "datatype"):
		default:
			return rdfErr("invalid attribute %s for literal property element", a.qname)
		}
	}
	var sb strings.Builder
	for _, c := range x.children {
		if c.kind != xmlText {
			return rdfErr("invalid child of literal property element")
		}
		sb.WriteString(c.data)
	}
	n.value = sb.String()
	return nil
}

// parseTypeResourcePropertyElement handles rdf:parseType="Resource"
// (7.2.18).
func (b *rdfParser) parseTypeResourcePropertyElement(parent *xmpNode, x *xmlNode, top bool) error {
	n, err := b.addChildNode(parent, x.ns, x.local, x.prefix, "", top)
	if err != nil {
		return err
	}
	n.opts |= optStruct
	for _, a := range x.attrs {
		switch {
		case a.qname == "xml:lang":
			if err := b.addLang(n, a.value); err != nil {
				return err
			}
		case a.ns == nsRDF && (a.local == "ID" || a.local == "parseType"):
		default:
			return rdfErr("invalid attribute %s for ParseTypeResource property element", a.qname)
		}
	}
	if err := b.propertyElementList(n, x, false); err != nil {
		return err
	}
	if n.hasValueChild {
		return fixupQualifiedNode(n)
	}
	return nil
}

// emptyPropertyElement handles property elements without content
// (7.2.21): an empty value, a URI (rdf:resource), a value with qualifiers
// (rdf:value) or a struct of attributes.
func (b *rdfParser) emptyPropertyElement(parent *xmpNode, x *xmlNode, top bool) error {
	if len(x.children) > 0 {
		return rdfErr("nested content not allowed with rdf:resource or property attributes")
	}
	hasPropertyAttrs, hasResource, hasNodeID, hasValue := false, false, false, false
	var valueAttr *xmlAttr
	for _, a := range x.attrs {
		switch attrTerm(a, x) {
		case termID:
		case termResource:
			if hasNodeID {
				return rdfErr("empty property element can't have both rdf:resource and rdf:nodeID")
			}
			if hasValue {
				return rdfErr("empty property element can't have both rdf:value and rdf:resource")
			}
			hasResource = true
			valueAttr = a
		case termNodeID:
			if hasResource {
				return rdfErr("empty property element can't have both rdf:resource and rdf:nodeID")
			}
			hasNodeID = true
		case termOther:
			switch {
			case a.local == "value" && a.ns == nsRDF:
				if hasResource {
					return rdfErr("empty property element can't have both rdf:value and rdf:resource")
				}
				hasValue = true
				valueAttr = a
			case a.qname != "xml:lang":
				hasPropertyAttrs = true
			}
		default:
			return rdfErr("unrecognized attribute %s of empty property element", a.qname)
		}
	}
	n, err := b.addChildNode(parent, x.ns, x.local, x.prefix, "", top)
	if err != nil {
		return err
	}
	isStruct := false
	switch {
	case hasValue || hasResource:
		n.value = valueAttr.value
		if !hasValue {
			n.opts |= optURI
		}
	case hasPropertyAttrs:
		n.opts |= optStruct
		isStruct = true
	}
	for _, a := range x.attrs {
		if a == valueAttr {
			continue
		}
		switch attrTerm(a, x) {
		case termID, termNodeID:
		case termResource:
			if err := n.addQualifier(&xmpNode{name: "rdf:resource", value: a.value}); err != nil {
				return err
			}
		case termOther:
			switch {
			case !isStruct && a.qname == "xml:lang":
				if err := b.addLang(n, a.value); err != nil {
					return err
				}
			case !isStruct:
				if err := n.addQualifier(&xmpNode{name: a.qname, value: a.value}); err != nil {
					return err
				}
			case a.qname == "xml:lang":
				if err := b.addLang(n, a.value); err != nil {
					return err
				}
			default:
				if _, err := b.addChildNode(n, a.ns, a.local, a.prefix, a.value, false); err != nil {
					return err
				}
			}
		default:
			return rdfErr("unrecognized attribute %s of empty property element", a.qname)
		}
	}
	return nil
}

// addChildNode mirrors ParseRDF.addChildNode. Top-level properties are
// added to the schema node of their namespace.
func (b *rdfParser) addChildNode(parent *xmpNode, ns, local, prefix, value string, top bool) (*xmpNode, error) {
	if ns == "" {
		return nil, rdfErr("XML namespace required for all elements and attributes")
	}
	if ns == nsDCDeprecated {
		ns = nsDC
	}
	reg, ok := b.reg.prefixOf[ns]
	if !ok {
		suggested := prefix
		if suggested == "" {
			suggested = "_dflt"
		}
		var err error
		if reg, err = b.reg.register(ns, suggested); err != nil {
			return nil, err
		}
	}
	name := reg + local
	if top {
		parent = b.schemaNode(ns, reg)
	}
	n := &xmpNode{name: name, ns: ns, local: local, prefix: prefix, value: value}
	isValue := name == "rdf:value"
	if err := parent.addChild(n, isValue); err != nil {
		return nil, err
	}
	if isValue {
		if top || !parent.isStruct() {
			return nil, rdfErr("misplaced rdf:value element")
		}
		parent.hasValueChild = true
	}
	if name == "rdf:li" {
		if !parent.isArray() {
			return nil, rdfErr("misplaced rdf:li element")
		}
		n.name, n.ns, n.local = "[]", "", "[]"
	}
	return n, nil
}

func (b *rdfParser) schemaNode(ns, prefix string) *xmpNode {
	for _, s := range b.schemas {
		if s.name == ns {
			return s
		}
	}
	s := &xmpNode{name: ns, value: prefix, opts: optSchemaNode}
	b.schemas = append(b.schemas, s)
	return s
}

// fixupQualifiedNode mirrors ParseRDF.fixupQualifiedNode: a struct with an
// rdf:value field becomes the value with the other fields as qualifiers.
func fixupQualifiedNode(parent *xmpNode) error {
	if len(parent.children) == 0 {
		return nil
	}
	value := parent.children[0]
	if value.opts&optHasLanguage != 0 {
		if parent.opts&optHasLanguage != 0 {
			return rdfErr("redundant xml:lang for rdf:value element")
		}
		lang := value.quals[0]
		value.removeQualifier(lang)
		if err := parent.addQualifier(lang); err != nil {
			return err
		}
	}
	for _, q := range value.quals {
		if err := parent.addQualifier(q); err != nil {
			return err
		}
	}
	for _, c := range parent.children[1:] {
		if err := parent.addQualifier(c); err != nil {
			return err
		}
	}
	parent.hasValueChild = false
	parent.opts &^= optStruct
	parent.opts |= value.opts
	parent.value = value.value
	parent.children = value.children
	return nil
}

// detectAltText mirrors XMPNodeUtils.detectAltText and normalizeLangArray.
func detectAltText(n *xmpNode) {
	if !n.isAlternate() || len(n.children) == 0 {
		return
	}
	if !slices.ContainsFunc(n.children, func(c *xmpNode) bool { return c.opts&optHasLanguage != 0 }) {
		return
	}
	n.opts |= optArrayAltText
	for i := 1; i < len(n.children); i++ {
		c := n.children[i]
		if len(c.quals) > 0 && c.quals[0].value == "x-default" {
			n.children = slices.Delete(n.children, i, i+1)
			n.children = slices.Insert(n.children, 0, c)
			if i == 1 {
				// the toolkit overwrites the value of the item moved down
				n.children[1].value = c.value
			}
			break
		}
	}
}

// normalizeLangValue mirrors Utils.normalizeLangValue.
func normalizeLangValue(v string) string {
	if v == "x-default" {
		return v
	}
	var sb strings.Builder
	sub := 1
	for _, r := range v {
		switch r {
		case '-', '_':
			sb.WriteByte('-')
			sub++
		case ' ':
		default:
			if sub != 2 {
				sb.WriteRune(unicode.ToLower(r))
			} else {
				sb.WriteRune(unicode.ToUpper(r))
			}
		}
	}
	return sb.String()
}
