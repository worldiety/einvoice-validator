// Package xsd validates XML documents against XML Schema 1.0 (Second
// Edition) schemas, as the KoSIT validator does before it runs the
// Schematron rules of XRechnung, EN 16931 and Factur-X.
//
// It implements the subset of XML Schema the e-invoicing schemas use
// (UN/CEFACT CII D16B, OASIS UBL 2.1 Invoice and CreditNote with the XML
// Signature and XAdES modules, the five Factur-X profiles) plus the common
// constructs around it, and refuses any other construct when a schema is
// loaded, with a [*LoadError] that wraps [ErrUnsupported] and names the
// construct and its file:line. A schema is therefore never validated
// half-way.
//
// # Usage
//
//	s, err := xsd.UBLInvoice() // or Load(fsys, path), CII(), FacturX(xsd.EN16931), ...
//	doc, err := dom.Parse(data, dom.ParseOptions{})
//	findings := s.Validate(doc)
//
// A [*Schema] is immutable after [Load] and may be used by several
// goroutines at once. The constructors of the embedded schemas load each
// schema once, on first use.
//
// # Supported constructs
//
//   - xs:schema with targetNamespace, elementFormDefault,
//     attributeFormDefault, blockDefault, finalDefault; xs:import and
//     xs:include (schemaLocation relative to the including document; an
//     import without schemaLocation only refers to documents loaded
//     otherwise); xs:annotation anywhere. A document type declaration whose
//     internal subset declares only unused entities and #FIXED attribute
//     defaults the document already has (as in the XML Signature schema) is
//     ignored.
//   - Global and local element declarations (type, inline types, ref, form,
//     default, fixed, nillable, abstract, block, final), global and local
//     attribute declarations (ref, form, use, default, fixed), named and
//     anonymous complex and simple types, named model groups (xs:group) and
//     attribute groups.
//   - Model groups xs:sequence, xs:choice and xs:all, minOccurs and
//     maxOccurs of any size including unbounded, xs:any and xs:anyAttribute
//     with ##any, ##other, ##targetNamespace, ##local and namespace lists,
//     processContents strict, lax and skip; mixed content; empty content.
//   - Complex types by restriction of xs:anyType, by extension and
//     restriction of complex content, by extension and restriction of
//     simple content; attribute inheritance, prohibition and wildcard union
//     and intersection; abstract types; block and final.
//   - Simple types by restriction, list and union with the facets length,
//     minLength, maxLength, pattern (translated by package xmlregex),
//     enumeration, whiteSpace, maxInclusive, maxExclusive, minInclusive,
//     minExclusive, totalDigits and fractionDigits.
//   - All built-in types except NOTATION, with their exact lexical spaces
//     (decimals of any precision, years of any length, anyURI as RFC 2396
//     with RFC 2732 after XLink escaping) and value comparisons (decimal,
//     float and double, the partial orders of the date and time types with
//     and without timezone and of duration). ENTITY and ENTITIES values are
//     always invalid, as no unparsed entity can be declared.
//   - xsi:type (resolved and checked for derivation and blocking), xsi:nil;
//     xsi:schemaLocation and xsi:noNamespaceSchemaLocation are ignored.
//   - ID uniqueness (elements and attributes) and IDREF/IDREFS resolution.
//
// The schema constraints that keep content models deterministic, Unique
// Particle Attribution and Element Declarations Consistent, are checked at
// load time. Other component constraints are only checked where they are
// cheap (for instance that a restriction keeps required attributes); in
// particular, a complex content restriction is not checked to be a valid
// restriction of its base particle.
//
// # Refused constructs
//
// xs:redefine, xs:notation and the NOTATION type, substitution groups,
// identity constraints (xs:unique, xs:key, xs:keyref), chameleon includes,
// XML Schema 1.1 constructs, and unknown elements or attributes in the XML
// Schema namespace.
//
// # Content models
//
// Sequences and choices compile into a Glushkov automaton with one state
// per element particle or wildcard. Occurrence ranges other than 0..1,
// 1..1, 0..unbounded and 1..unbounded are not unfolded: the particle gets a
// counter checked and updated on the transitions, so maxOccurs="1000000"
// costs as much as maxOccurs="2". Matching a child costs a map lookup and a
// binary search per configuration; thanks to Unique Particle Attribution
// there is a single configuration except for nested counted particles such
// as (a{1,50}){1,50}, whose configurations are bounded by the product of
// the counter ranges (and capped).
//
// # Findings
//
// Validate reports one finding per violation and continues after errors.
// After the first content model error among the children of an element,
// no further content model errors are reported for that element; its
// remaining children are still validated against the declaration the
// model has for their name (unknown ones are skipped), so independent
// errors deeper in the tree are found. A missing child is reported once at
// the end of its parent.
//
// RuleID is the name of the XML Schema validation rule (cvc-elt.1.a,
// cvc-complex-type.2.4.a, cvc-datatype-valid.1.2.1, cvc-pattern-valid,
// cvc-enumeration-valid, cvc-id.2, ...; the facet rules are named as
// Xerces names them). Messages follow libxml2 ("Element '{ns}local': This
// element is not expected. Expected is ( {ns}a, {ns}b ).").
//
// Line and Column are the start of the element's start tag (attributes
// carry the position of their element). Location is an XPath with one
// step per element, /*:local[namespace-uri()='ns'][n], n counting the
// preceding siblings with the same expanded name, and a last step @local
// or @*:local[namespace-uri()='ns'] for attributes (see [Location]).
//
// # Differences from xmllint
//
// The test suite compares the verdicts with xmllint (libxml2). Where they
// differ, this package follows the specification and libxml2 does not:
// whitespace collapsing of QName, date, time and duration values, decimals
// with more than 24 digits, the base64 alphabet, the minimum length of the
// built-in list types, signs of the unsigned integer types, float exponents
// without digits, RFC 2396 URI syntax, hour 24 in value comparisons, fixed
// element values compared as values, IDs of element content, and IDREF
// resolution (testdata/disagreements.tsv lists every case).
package xsd
