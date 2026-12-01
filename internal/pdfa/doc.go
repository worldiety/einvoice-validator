// Package pdfa checks PDF files for conformance with PDF/A-3b (ISO
// 19005-3:2012, level B).
//
// The checklist is the veraPDF PDF/A-3b validation profile
// (https://github.com/veraPDF/veraPDF-validation-profiles, PDF_A/PDFA-3B.xml).
// Findings carry the veraPDF rule ID "<clause>-<testNumber>" (for example
// "6.1.2-1"), severity [report.Error], a message based on the rule
// description and a location such as "12 0 R" or "page 1 (3 0 R)".
//
// [Rules] lists all 146 rules of the profile; [Rule.Coverage] tells for
// each rule whether it is implemented, partially implemented (with a note
// on what is not covered) or not implemented. The rules follow the profile
// and, where it leaves room, port veraPDF's implementation (its validation
// model, its fork of the Adobe XMP toolkit and its font, CMap and
// signature parsers). Their agreement with veraPDF was measured against
// the veraPDF test corpus (see TestVeraPDFCorpus), not against veraPDF
// itself.
//
// Where veraPDF's semantics are not obvious from the profile, the checks
// follow veraPDF's behaviour as documented in its corpus and sources,
// notably: colour spaces are checked when a colour operator sets them and
// when a painting operator uses them (including the initial DeviceGray,
// and for text according to the rendering mode), resources are looked up
// like veraPDF's PDResourcesHandler, so that page resources inherited from
// the page tree, and page resources used by a form XObject, pattern, Type
// 3 glyph or appearance stream, count as not explicitly associated
// (6.2.2-2), transparency is detected when painting like veraPDF's
// TransparencyBehaviour (6.2.10-2), and overprinting is checked at
// painting time with the fill flag taken from the op entry only
// (6.2.4.2-2).
//
// XMP packets are parsed like veraPDF's fork of the Adobe XMP toolkit
// (6.6.2.1-4): XML as the JDK's Xerces reads it (namespace aware, DOCTYPE
// disallowed, CDATA sections as nodes of their own), with the toolkit's
// retry on Latin-1 repaired input with control characters replaced, and
// RDF as ParseRDF reads it, without normalization. Value types (6.6.2.3.1-2)
// follow veraPDF's validators, which do not check closed choices; dates
// are what the toolkit's ISO8601Converter parses and XPath values must
// compile as XPath 1.0 expressions. veraPDF checks the catalog's metadata
// object and the metadata objects that other dictionaries refer to; a
// metadata stream needs Type Metadata and Subtype XML to count.
//
// Besides the PDF/A rules, the package reports differences between the
// document information dictionary and the XMP metadata as warnings with
// the rule ID [RuleInfoXMP]; ISO 19005-3 does not require this
// consistency. Findings of the PDF parser (source [report.SourcePDF]) are
// appended to the result of [Check].
package pdfa
