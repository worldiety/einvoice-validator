package pdfa

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/worldiety/einvoice-validator/internal/dom"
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
	nsXMP          = "http://ns.adobe.com/xap/1.0/"
	nsPDF          = "http://ns.adobe.com/pdf/1.3/"
)

// xmpKind is the kind of an XMP node.
type xmpKind uint8

const (
	xmpSimple xmpKind = iota
	xmpStruct
	xmpBag
	xmpSeq
	xmpAlt
)

// xmpNode is a node of the XMP data model: a property, a struct field or
// an array item.
type xmpNode struct {
	ns, local, prefix string
	kind              xmpKind
	value             string
	// lang is the xml:lang qualifier, if any.
	lang     string
	children []*xmpNode
	// uri marks a value given by rdf:resource.
	uri bool
}

func (n *xmpNode) isArray() bool { return n.kind == xmpBag || n.kind == xmpSeq || n.kind == xmpAlt }

// isAltText reports an alternative array with language qualified items.
func (n *xmpNode) isAltText() bool {
	if n.kind != xmpAlt {
		return false
	}
	for _, c := range n.children {
		if c.lang != "" {
			return true
		}
	}
	return false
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

// xmpPacket is a parsed XMP packet.
type xmpPacket struct {
	// header is the content of the xpacket begin processing instruction.
	header string
	// encoding is the detected character encoding.
	encoding string
	// err is the reason the serialization is invalid, or nil.
	err error
	// props are the top-level properties without pdfaExtension:schemas.
	props []*xmpNode
	// schemas is the pdfaExtension:schemas property, if any.
	schemas *xmpNode
}

var xpacketRE = regexp.MustCompile(`<\?xpacket\s[^?]*\bbegin\s*=[^?]*\?>|<\?xpacket\s+[^e][^?]*\?>`)

// parseXMP parses an XMP packet following the parsing rules of the Adobe
// XMP toolkit (without normalization).
func parseXMP(data []byte) *xmpPacket {
	p := &xmpPacket{encoding: detectXMPEncoding(data)}
	if p.encoding == "UTF-8" {
		if m := xpacketRE.Find(data); m != nil {
			p.header = string(m)
		}
	} else if conv, ok := decodeUTF16(data, p.encoding); ok {
		if m := xpacketRE.Find(conv); m != nil {
			p.header = string(m)
		}
	}
	if p.encoding == "UTF-8" && !utf8.Valid(bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})) {
		p.err = errors.New("the packet is not valid UTF-8")
		return p
	}
	root, err := dom.Parse(data, dom.ParseOptions{})
	if err != nil {
		p.err = err
		return p
	}
	rdf := findRDF(root)
	if rdf == nil {
		// the Adobe toolkit accepts packets without rdf:RDF as empty
		return p
	}
	b := &rdfBuilder{}
	props, err := b.parseRDF(rdf)
	if err != nil {
		p.err = err
		return p
	}
	for _, pr := range props {
		if pr.ns == nsPDFAExt && pr.local == "schemas" {
			p.schemas = pr
			continue
		}
		p.props = append(p.props, pr)
	}
	return p
}

func detectXMPEncoding(data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte{0x00, 0x00, 0xFE, 0xFF}), bytes.HasPrefix(data, []byte{0x00, 0x00, 0x00, '<'}):
		return "UTF-32BE"
	case bytes.HasPrefix(data, []byte{0xFF, 0xFE, 0x00, 0x00}), bytes.HasPrefix(data, []byte{'<', 0x00, 0x00, 0x00}):
		return "UTF-32LE"
	case bytes.HasPrefix(data, []byte{0xFE, 0xFF}), bytes.HasPrefix(data, []byte{0x00, '<'}):
		return "UTF-16BE"
	case bytes.HasPrefix(data, []byte{0xFF, 0xFE}), bytes.HasPrefix(data, []byte{'<', 0x00}):
		return "UTF-16LE"
	}
	return "UTF-8"
}

// decodeUTF16 converts UTF-16 data to UTF-8 for header inspection.
func decodeUTF16(data []byte, enc string) ([]byte, bool) {
	if enc != "UTF-16BE" && enc != "UTF-16LE" {
		return nil, false
	}
	var sb strings.Builder
	for i := 0; i+1 < len(data); i += 2 {
		var u uint16
		if enc == "UTF-16BE" {
			u = uint16(data[i])<<8 | uint16(data[i+1])
		} else {
			u = uint16(data[i+1])<<8 | uint16(data[i])
		}
		sb.WriteRune(rune(u))
	}
	return []byte(sb.String()), true
}

func findRDF(n *dom.Node) *dom.Node {
	if n.Kind() == dom.ElementNode && n.NamespaceURI() == nsRDF && n.LocalName() == "RDF" {
		return n
	}
	for c := range n.ChildElements() {
		if r := findRDF(c); r != nil {
			return r
		}
	}
	if n.Kind() == dom.DocumentNode {
		if e := n.DocumentElement(); e != nil {
			return findRDF(e)
		}
	}
	return nil
}

type rdfBuilder struct {
	about    string
	hasAbout bool
	nodes    int
}

const maxXMPNodes = 100000

func rdfErr(n *dom.Node, format string, args ...any) error {
	msg := fmt.Sprintf(format, args...)
	if n != nil && n.Line() > 0 {
		msg = fmt.Sprintf("line %d: %s", n.Line(), msg)
	}
	return errors.New(msg)
}

// isWS reports text consisting of XML white space only.
func isWS(s string) bool { return strings.Trim(s, " \t\r\n") == "" }

func (b *rdfBuilder) parseRDF(rdf *dom.Node) ([]*xmpNode, error) {
	var props []*xmpNode
	for _, c := range rdf.Children() {
		switch c.Kind() {
		case dom.TextNode:
			if !isWS(c.Value()) {
				return nil, rdfErr(c, "text in rdf:RDF")
			}
			continue
		case dom.ElementNode:
		default:
			continue
		}
		if c.NamespaceURI() != nsRDF || c.LocalName() != "Description" {
			return nil, rdfErr(c, "top level node element %s must be rdf:Description", c.Name())
		}
		for _, a := range c.Attributes() {
			if a.NamespaceURI() == nsRDF && a.LocalName() == "about" {
				if b.hasAbout && a.Value() != b.about && a.Value() != "" && b.about != "" {
					return nil, rdfErr(c, "mismatched top level rdf:about values")
				}
				if !b.hasAbout || b.about == "" {
					b.about = a.Value()
				}
				b.hasAbout = true
			}
		}
		fields, err := b.nodeElementContent(c, true)
		if err != nil {
			return nil, err
		}
		for _, f := range fields {
			for _, p := range props {
				if p.ns == f.ns && p.local == f.local {
					return nil, rdfErr(c, "duplicate property %s", f.prefix+":"+f.local)
				}
			}
			props = append(props, f)
		}
	}
	return props, nil
}

// nodeElementContent returns the properties (fields) given by the
// attributes and property elements of a node element (rdf:Description).
func (b *rdfBuilder) nodeElementContent(e *dom.Node, topLevel bool) ([]*xmpNode, error) {
	var fields []*xmpNode
	add := func(f *xmpNode) error {
		for _, x := range fields {
			if x.ns == f.ns && x.local == f.local {
				return rdfErr(e, "duplicate property or field %s", f.prefix+":"+f.local)
			}
		}
		fields = append(fields, f)
		return nil
	}
	for _, a := range e.Attributes() {
		switch {
		case a.NamespaceURI() == nsRDF:
			switch a.LocalName() {
			case "about", "ID", "nodeID":
				continue
			}
			return nil, rdfErr(e, "invalid attribute rdf:%s on a node element", a.LocalName())
		case a.NamespaceURI() == dom.XMLNamespace:
			continue
		case a.NamespaceURI() == "":
			return nil, rdfErr(e, "attribute %s without namespace", a.LocalName())
		}
		if err := b.count(e); err != nil {
			return nil, err
		}
		if err := add(&xmpNode{ns: a.NamespaceURI(), local: a.LocalName(), prefix: a.Prefix(), value: a.Value()}); err != nil {
			return nil, err
		}
	}
	for _, c := range e.Children() {
		switch c.Kind() {
		case dom.TextNode:
			if !isWS(c.Value()) {
				return nil, rdfErr(c, "text in a node element")
			}
			continue
		case dom.ElementNode:
		default:
			continue
		}
		if c.NamespaceURI() == nsRDF && c.LocalName() == "li" {
			return nil, rdfErr(c, "rdf:li outside an array")
		}
		f, err := b.propertyElement(c, 0)
		if err != nil {
			return nil, err
		}
		if err := add(f); err != nil {
			return nil, err
		}
	}
	return fields, nil
}

func (b *rdfBuilder) count(n *dom.Node) error {
	b.nodes++
	if b.nodes > maxXMPNodes {
		return rdfErr(n, "more than %d XMP nodes", maxXMPNodes)
	}
	return nil
}

// propertyElement parses a property element or an array item.
func (b *rdfBuilder) propertyElement(e *dom.Node, depth int) (*xmpNode, error) {
	if depth > 64 {
		return nil, rdfErr(e, "XMP nested too deeply")
	}
	if err := b.count(e); err != nil {
		return nil, err
	}
	if e.NamespaceURI() == "" {
		return nil, rdfErr(e, "property element %s without namespace", e.Name())
	}
	if e.NamespaceURI() == nsRDF && e.LocalName() != "li" && e.LocalName() != "value" {
		return nil, rdfErr(e, "invalid property element name rdf:%s", e.LocalName())
	}
	n := &xmpNode{ns: e.NamespaceURI(), local: e.LocalName(), prefix: e.Prefix()}
	n.lang = e.AttrValue(dom.XMLNamespace, "lang")
	parseType := ""
	hasParseType := false
	resource, hasResource := "", false
	var propAttrs []*dom.Node
	for _, a := range e.Attributes() {
		switch {
		case a.NamespaceURI() == nsRDF:
			switch a.LocalName() {
			case "parseType":
				parseType, hasParseType = a.Value(), true
			case "resource":
				resource, hasResource = a.Value(), true
			case "ID", "nodeID", "datatype":
			default:
				return nil, rdfErr(e, "invalid attribute rdf:%s on a property element", a.LocalName())
			}
		case a.NamespaceURI() == dom.XMLNamespace:
		case a.NamespaceURI() == "":
			return nil, rdfErr(e, "attribute %s without namespace", a.LocalName())
		default:
			propAttrs = append(propAttrs, a)
		}
	}
	var elems []*dom.Node
	text := ""
	for _, c := range e.Children() {
		switch c.Kind() {
		case dom.ElementNode:
			elems = append(elems, c)
		case dom.TextNode:
			text += c.Value()
		}
	}
	if hasParseType {
		switch parseType {
		case "Resource":
			if !isWS(text) {
				return nil, rdfErr(e, "text in a parseType=Resource property element")
			}
			n.kind = xmpStruct
			fields, err := b.structFields(e, elems, propAttrs, depth)
			if err != nil {
				return nil, err
			}
			n.children = fields
			return n, nil
		default:
			return nil, rdfErr(e, "rdf:parseType=%q is not supported by XMP", parseType)
		}
	}
	if len(elems) > 0 {
		if !isWS(text) {
			return nil, rdfErr(e, "mixed content in property element %s", e.Name())
		}
		if len(elems) > 1 {
			return nil, rdfErr(e, "property element %s with more than one child element", e.Name())
		}
		if hasResource || len(propAttrs) > 0 {
			return nil, rdfErr(e, "invalid attributes on resource property element %s", e.Name())
		}
		c := elems[0]
		if c.NamespaceURI() == nsRDF {
			switch c.LocalName() {
			case "Bag", "Seq", "Alt":
				switch c.LocalName() {
				case "Bag":
					n.kind = xmpBag
				case "Seq":
					n.kind = xmpSeq
				default:
					n.kind = xmpAlt
				}
				for _, a := range c.Attributes() {
					if a.NamespaceURI() != nsRDF && a.NamespaceURI() != dom.XMLNamespace {
						return nil, rdfErr(c, "invalid attribute %s on an array", a.Name())
					}
				}
				for _, item := range c.Children() {
					switch item.Kind() {
					case dom.TextNode:
						if !isWS(item.Value()) {
							return nil, rdfErr(item, "text in an array")
						}
						continue
					case dom.ElementNode:
					default:
						continue
					}
					if item.NamespaceURI() != nsRDF || item.LocalName() != "li" {
						return nil, rdfErr(item, "array item must be rdf:li, found %s", item.Name())
					}
					it, err := b.propertyElement(item, depth+1)
					if err != nil {
						return nil, err
					}
					n.children = append(n.children, it)
				}
				return n, nil
			case "Description":
				return b.describedValue(n, c, depth)
			}
			return nil, rdfErr(c, "invalid node element rdf:%s", c.LocalName())
		}
		// a typed node: a struct with an rdf:type
		return b.describedValue(n, c, depth)
	}
	// literal or empty property element
	if hasResource {
		n.value = resource
		n.uri = true
		if len(propAttrs) > 0 {
			// qualifiers of a URI value are ignored
			return n, nil
		}
		return n, nil
	}
	if len(propAttrs) > 0 {
		if text != "" && !isWS(text) {
			return nil, rdfErr(e, "property element %s with attributes and text", e.Name())
		}
		n.kind = xmpStruct
		fields, err := b.structFields(e, nil, propAttrs, depth)
		if err != nil {
			return nil, err
		}
		n.children = fields
		return n, nil
	}
	n.value = text
	return n, nil
}

// describedValue handles a property whose value is a node element: a
// struct, or a simple value with qualifiers given by rdf:value.
func (b *rdfBuilder) describedValue(n *xmpNode, desc *dom.Node, depth int) (*xmpNode, error) {
	fields, err := b.nodeElementContent(desc, false)
	if err != nil {
		return nil, err
	}
	for _, f := range fields {
		if f.ns == nsRDF && f.local == "value" {
			// qualified simple value
			n.kind = f.kind
			n.value = f.value
			n.children = f.children
			n.uri = f.uri
			for _, q := range fields {
				if q.ns == dom.XMLNamespace && q.local == "lang" {
					n.lang = q.value
				}
			}
			return n, nil
		}
	}
	n.kind = xmpStruct
	n.children = fields
	_ = depth
	return n, nil
}

func (b *rdfBuilder) structFields(e *dom.Node, elems []*dom.Node, attrs []*dom.Node, depth int) ([]*xmpNode, error) {
	var fields []*xmpNode
	add := func(f *xmpNode) error {
		for _, x := range fields {
			if x.ns == f.ns && x.local == f.local {
				return rdfErr(e, "duplicate field %s", f.prefix+":"+f.local)
			}
		}
		fields = append(fields, f)
		return nil
	}
	for _, a := range attrs {
		if err := b.count(e); err != nil {
			return nil, err
		}
		if err := add(&xmpNode{ns: a.NamespaceURI(), local: a.LocalName(), prefix: a.Prefix(), value: a.Value()}); err != nil {
			return nil, err
		}
	}
	for _, c := range elems {
		if c.NamespaceURI() == nsRDF && c.LocalName() == "li" {
			return nil, rdfErr(c, "rdf:li in a struct")
		}
		f, err := b.propertyElement(c, depth+1)
		if err != nil {
			return nil, err
		}
		if err := add(f); err != nil {
			return nil, err
		}
	}
	return fields, nil
}
