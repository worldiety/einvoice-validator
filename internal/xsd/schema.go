package xsd

import (
	"github.com/worldiety/einvoice-validator/internal/dom"
	"github.com/worldiety/einvoice-validator/internal/report"
)

// Schema is a compiled set of schema components. It is immutable after
// [Load] and safe for concurrent use by multiple goroutines.
type Schema struct {
	elements     map[qname]*elementDecl
	attributes   map[qname]*attributeDecl
	types        map[qname]typeDef
	anyTypeModel *contentModel
}

func newSchema() *Schema {
	return &Schema{
		elements:   map[qname]*elementDecl{},
		attributes: map[qname]*attributeDecl{},
		types:      map[qname]typeDef{},
	}
}

// lookupType returns a type definition of the schema or a built-in one.
func (s *Schema) lookupType(q qname) typeDef {
	if q.ns == xsdNS {
		if q.local == "anyType" {
			return anyType
		}
		if t, ok := builtinSimple[q.local]; ok {
			return t
		}
		return nil
	}
	if t, ok := s.types[q]; ok {
		return t
	}
	return nil
}

// Validate validates a document (or an element as the validation root)
// and returns one finding per violation, in document order (unresolved
// IDREFs last).
// The document element must match a global element declaration.
//
// Findings have Source [report.SourceSchema] and Severity [report.Error];
// RuleID names the XML Schema 1.0 validation rule (cvc-...), Location is
// the XPath of the offending node (see [Location]) and Line/Column its
// position in the source.
func (s *Schema) Validate(doc *dom.Node) []report.Finding {
	root := doc
	if doc.Kind() == dom.DocumentNode {
		root = doc.DocumentElement()
	}
	v := &validator{s: s}
	if root == nil || root.Kind() != dom.ElementNode {
		return nil
	}
	v.root(root)
	v.resolveIDREFs()
	return v.findings
}
