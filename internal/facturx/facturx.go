// Package facturx checks the PDF container of ZUGFeRD and Factur-X
// invoices, independent of the rules for the invoice XML: the embedded
// invoice file, its file specification and the Factur-X/ZUGFeRD XMP
// metadata. Optionally the PDF/A-3b checks of package pdfa run as well.
//
// The embedded invoice is searched under the names factur-x.xml,
// zugferd-invoice.xml, ZUGFeRD-invoice.xml (ZUGFeRD 1.0), xrechnung.xml and
// order-x.xml in the catalog's AF array and the EmbeddedFiles name tree.
// Other attachments (supporting documents) are allowed; they are checked by
// the PDF/A rules only (6.8: file specification, AFRelationship, AF array,
// MIME type). Receivers such as Mustang look for the invoice by its exact
// name in the EmbeddedFiles name tree, so a name in another letter case or
// an invoice missing from the name tree is an error.
//
// Findings have the source [report.SourceFacturX] and these rule IDs:
//
//	FX-PDF-01         error    the document is neither PDF/A-3 nor PDF/A-4f (BR-HYBRID-02)
//	FX-PDF-02         warning  PDF/A-4f: the PDF/A conformance is not checked
//	FX-ATTACHMENT-01  error    no embedded invoice file with a known name
//	FX-ATTACHMENT-02  error    the invoice file specification is not in the AF array of the catalog
//	FX-ATTACHMENT-03  error    AFRelationship is missing or not Data, Source or Alternative
//	FX-ATTACHMENT-04  error    the MIME type (Subtype of the embedded file) is not text/xml or application/xml
//	FX-ATTACHMENT-05  warning  the embedded file has no /Params /ModDate, or it is not a valid date
//	FX-ATTACHMENT-06  error    the embedded file stream is missing or cannot be decoded
//	FX-ATTACHMENT-07  warning  more than one embedded invoice file (error if their contents differ)
//	FX-ATTACHMENT-08  error    the file name differs from the specified name in letter case
//	FX-ATTACHMENT-09  error    the invoice is not listed in the EmbeddedFiles name tree
//	FX-ATTACHMENT-10  warning  the AFRelationship does not follow the table of the specification (BR-HYBRID-11)
//	FX-ATTACHMENT-11  info     a supporting document has a file type outside the list of the specification
//	FX-XMP-01         error    the catalog has no XMP metadata or it cannot be parsed
//	FX-XMP-02         error    the XMP metadata has no Factur-X/ZUGFeRD properties
//	FX-XMP-03         error    DocumentType is missing or invalid
//	FX-XMP-04         error    DocumentFileName is missing or not a specified name (BR-HYBRID-08)
//	FX-XMP-05         error    Version is missing or invalid (XRECHNUNG may state the XRechnung version, e.g. 3.0)
//	FX-XMP-06         error    ConformanceLevel is missing or invalid
//	FX-XMP-07         error    no PDF/A extension schema describes the Factur-X/ZUGFeRD properties
//	FX-XMP-08         warning  the ConformanceLevel XRECHNUNG is used without the DocumentFileName xrechnung.xml
//	FX-XMP-09         warning  DocumentFileName differs from the attachment name (BR-HYBRID-14)
//	FX-XMP-10         error    the Factur-X extension schema does not use the prefix fx (BR-HYBRID-05)
//	FX-XML-01         error    the embedded invoice is not well-formed XML
//	FX-XML-02         error    the root element does not fit the attachment (CII invoice, ZUGFeRD 1.0 or Order-X)
//	FX-PROFILE-01     warning  the XMP ConformanceLevel does not match the guideline ID of the XML (BR-HYBRID-15)
//	FX-PROFILE-02     error    the profile is not allowed between seller and buyer of the same country
//	                           (BR-HYBRID-DE-01, BR-HYBRID-DE-02, BR-HYBRID-FR-01)
//
// The BR-HYBRID rules are the business rules for hybrid documents of the
// Factur-X specification (1.07.2, annex 3.d), which ZUGFeRD shares.
package facturx

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/worldiety/einvoice-validator/internal/dom"
	"github.com/worldiety/einvoice-validator/internal/pdf"
	"github.com/worldiety/einvoice-validator/internal/pdfa"
	"github.com/worldiety/einvoice-validator/internal/report"
)

// XMP namespaces of the Factur-X and ZUGFeRD properties.
const (
	// NamespaceFacturX is used by Factur-X 1.0 and ZUGFeRD 2.1 and later.
	NamespaceFacturX = "urn:factur-x:pdfa:CrossIndustryDocument:invoice:1p0#"
	// NamespaceZUGFeRD2 is used by ZUGFeRD 2.0.
	NamespaceZUGFeRD2 = "urn:zugferd:pdfa:CrossIndustryDocument:invoice:2p0#"
	// NamespaceZUGFeRD1 is used by ZUGFeRD 1.0.
	NamespaceZUGFeRD1 = "urn:ferd:pdfa:CrossIndustryDocument:invoice:1p0#"
	// NamespaceOrderX is used by Order-X.
	NamespaceOrderX = "urn:factur-x:pdfa:CrossIndustryDocument:1p0#"
)

// ErrEncrypted is returned for encrypted PDF files.
var ErrEncrypted = errors.New("the PDF file is encrypted")

// Invoice is the embedded invoice file.
type Invoice struct {
	// FileName is the name of the attachment (UF, else F, else the name
	// tree key).
	FileName string
	// MIME is the Subtype of the embedded file stream, e.g. "text/xml".
	MIME string
	// AFRelationship of the file specification, e.g. "Alternative".
	AFRelationship string
	// XML is the decoded content of the embedded file.
	XML []byte
	// SellerCountry and BuyerCountry are the country codes of the postal
	// addresses of seller (BT-40) and buyer (BT-55) in the XML, if any.
	SellerCountry, BuyerCountry string
}

// Domestic reports whether seller and buyer are both in country.
func (inv *Invoice) Domestic(country string) bool {
	return inv != nil && inv.SellerCountry == country && inv.BuyerCountry == country
}

// Metadata are the Factur-X/ZUGFeRD properties and the PDF/A
// identification from the XMP metadata of the catalog.
type Metadata struct {
	DocumentType, DocumentFileName, Version, ConformanceLevel string
	// Namespace is the XMP namespace of the properties above, one of the
	// Namespace constants, or "".
	Namespace string
	// PDFAPart and PDFAConformance are pdfaid:part and
	// pdfaid:conformance; PDFAPart is 0 if missing.
	PDFAPart        int
	PDFAConformance string
}

// Options configure [Check].
type Options struct {
	// PDFA also runs the PDF/A-3b checks of package pdfa; their findings
	// are added to the result. They do not run for PDF/A-4f documents.
	PDFA bool
	// Limits bound the PDF parser.
	Limits pdf.Limits
}

// Result is the outcome of [Check].
type Result struct {
	// Invoice is the embedded invoice, or nil if none was found.
	Invoice  *Invoice
	Metadata Metadata
	Findings []report.Finding
}

// Check reads a PDF file and checks its ZUGFeRD/Factur-X container. The
// error is non-nil only for input that cannot be processed at all: data
// that is not a PDF file, encrypted files and files exceeding the parser
// limits. All other problems are findings.
func Check(data []byte, opts Options) (*Result, error) {
	doc, err := pdf.Open(data, pdf.Options{Limits: opts.Limits})
	if err != nil {
		return nil, err
	}
	if doc.Encrypted() {
		return nil, ErrEncrypted
	}
	c := &checker{doc: doc, res: &Result{}}
	c.checkMetadata()
	c.findInvoice()
	if inv, md := c.res.Invoice, c.res.Metadata; inv != nil && md.DocumentFileName != "" && md.DocumentFileName != inv.FileName {
		c.add(report.Warning, "FX-XMP-09", locOf(c.attachment.spec, inv.FileName),
			"[BR-HYBRID-14] the XMP DocumentFileName %q differs from the name of the embedded invoice %q", md.DocumentFileName, inv.FileName)
	}
	c.checkInvoiceXML()
	c.checkRelationship()
	findings := c.res.Findings
	switch {
	case opts.PDFA && c.res.Metadata.PDFAPart == 4:
		c.add(report.Warning, "FX-PDF-02", "metadata", "the document is a PDF/A-4f file, which BR-HYBRID-02 allows; its PDF/A conformance is not checked, only PDF/A-3 is")
		findings = append(c.res.Findings, doc.Findings()...)
	case opts.PDFA:
		findings = append(findings, pdfa.Check(doc, pdfa.Options{})...)
	default:
		findings = append(findings, doc.Findings()...)
	}
	c.res.Findings = findings
	return c.res, nil
}

type checker struct {
	doc *pdf.Document
	res *Result
	xmp *pdfa.XMP
	// expected describes the attachment the XMP namespace expects
	attachment *attachment
	// profile is the conformance level of the invoice XML, else of the XMP
	profile string
}

func (c *checker) add(sev report.Severity, id, loc, format string, args ...any) {
	c.res.Findings = append(c.res.Findings, report.Finding{
		Source:   report.SourceFacturX,
		Severity: sev,
		RuleID:   id,
		Message:  fmt.Sprintf(format, args...),
		Location: loc,
	})
}

// knownNames are the specified attachment names.
var knownNames = []string{"factur-x.xml", "zugferd-invoice.xml", "ZUGFeRD-invoice.xml", "xrechnung.xml", "order-x.xml"}

type attachment struct {
	spec    pdf.Object
	dict    pdf.Dict
	name    string
	inAF    bool
	inNames bool
}

func (c *checker) fileName(d pdf.Dict) string {
	for _, k := range []pdf.Name{"UF", "F"} {
		if s, ok := c.doc.Resolve(d.Get(k)).(pdf.String); ok && len(s.Value) > 0 {
			return s.Text()
		}
	}
	return ""
}

// canonical returns the specified spelling of an attachment name.
func canonical(name string) (string, bool) {
	for _, n := range knownNames {
		if strings.EqualFold(n, name) {
			// ZUGFeRD 1.0 and 2.0 names differ only in case; keep exact
			// matches
			if n == name {
				return n, true
			}
		}
	}
	for _, n := range knownNames {
		if strings.EqualFold(n, name) {
			return n, true
		}
	}
	return "", false
}

func specKey(o pdf.Object) any {
	if r, ok := o.(pdf.Ref); ok {
		return r
	}
	return fmt.Sprintf("%p", o)
}

// findInvoice locates the embedded invoice and checks its file
// specification.
func (c *checker) findInvoice() {
	cat := c.doc.Catalog()
	var atts []*attachment
	var otherXML []string // XML attachments with other names
	var others []*attachment
	byKey := map[any]*attachment{}
	otherKeys := map[any]bool{}
	add := func(spec pdf.Object, treeName string, inAF bool) {
		d, ok := c.doc.Resolve(spec).(pdf.Dict)
		if !ok {
			return
		}
		name := c.fileName(d)
		if name == "" {
			name = treeName
		}
		if _, known := canonical(name); !known {
			if _, known := canonical(treeName); !known {
				if strings.HasSuffix(strings.ToLower(name), ".xml") && !slices.Contains(otherXML, name) {
					otherXML = append(otherXML, name)
				}
				if key := specKey(spec); !otherKeys[key] {
					otherKeys[key] = true
					others = append(others, &attachment{spec: spec, dict: d, name: name})
				}
				return
			}
			name = treeName
		}
		key := specKey(spec)
		if a, ok := byKey[key]; ok {
			a.inAF = a.inAF || inAF
			a.inNames = a.inNames || !inAF
			return
		}
		a := &attachment{spec: spec, dict: d, name: name, inAF: inAF, inNames: !inAF}
		byKey[key] = a
		atts = append(atts, a)
	}
	if af, ok := c.doc.Resolve(cat.Get("AF")).(pdf.Array); ok {
		for _, s := range af {
			add(s, "", true)
		}
	}
	if names, ok := c.doc.Resolve(cat.Get("Names")).(pdf.Dict); ok {
		for k, v := range c.doc.NameTree(names.Get("EmbeddedFiles")) {
			add(v, pdf.DecodeText([]byte(k)), false)
		}
	}
	c.checkSupportingDocuments(others)
	if len(atts) == 0 {
		msg := "the PDF has no embedded invoice (factur-x.xml, zugferd-invoice.xml, ZUGFeRD-invoice.xml, xrechnung.xml or order-x.xml)"
		switch len(otherXML) {
		case 0:
		case 1:
			msg += "; the XML attachment " + otherXML[0] + " is probably misnamed"
		default:
			msg += "; the XML attachments " + strings.Join(otherXML, ", ") + " are probably misnamed"
		}
		c.add(report.Error, "FX-ATTACHMENT-01", "catalog", "%s", msg)
		return
	}
	// prefer the attachment the XMP metadata names, then the one that is
	// both in the AF array and in the name tree
	rank := func(a *attachment) int {
		r := 0
		if a.name == c.res.Metadata.DocumentFileName {
			r += 2
		}
		if a.inAF && a.inNames {
			r++
		}
		return r
	}
	slices.SortStableFunc(atts, func(a, b *attachment) int { return rank(b) - rank(a) })
	if len(atts) > 1 {
		var names []string
		for _, a := range atts {
			names = append(names, a.name)
		}
		// identical copies (such as factur-x.xml next to zugferd-invoice.xml
		// for older readers) are tolerated; different contents make the
		// invoice ambiguous
		first := c.content(atts[0])
		differ := slices.ContainsFunc(atts[1:], func(b *attachment) bool { return !bytes.Equal(first, c.content(b)) })
		if differ {
			c.add(report.Error, "FX-ATTACHMENT-07", "catalog", "[BR-HYBRID-12] the PDF embeds more than one invoice with different contents (%s); only one invoice file is allowed, and receivers may read another one than %s", strings.Join(names, ", "), atts[0].name)
		} else {
			c.add(report.Warning, "FX-ATTACHMENT-07", "catalog", "more than one embedded invoice: %s; only one invoice file is allowed, the copies are identical", strings.Join(names, ", "))
		}
	}
	a := atts[0]
	c.attachment = a
	l := locOf(a.spec, "file specification "+a.name)
	inv := &Invoice{FileName: a.name}
	c.res.Invoice = inv
	if canon, _ := canonical(a.name); canon != a.name {
		c.add(report.Error, "FX-ATTACHMENT-08", l, "the attachment is called %q instead of %q; receivers look for the exact name", a.name, canon)
	}
	if !a.inAF {
		c.add(report.Error, "FX-ATTACHMENT-02", l, "the file specification of %s is not referenced from the AF array of the document catalog", a.name)
	}
	if !a.inNames {
		c.add(report.Error, "FX-ATTACHMENT-09", l, "%s is not listed in the EmbeddedFiles name tree, where receivers and PDF viewers look for attachments", a.name)
	}
	if rel, ok := c.doc.Resolve(a.dict.Get("AFRelationship")).(pdf.Name); ok {
		inv.AFRelationship = string(rel)
	}
	switch inv.AFRelationship {
	case "Data", "Source", "Alternative":
	case "":
		c.add(report.Error, "FX-ATTACHMENT-03", l, "the file specification of %s has no AFRelationship (Data, Source or Alternative)", a.name)
	default:
		c.add(report.Error, "FX-ATTACHMENT-03", l, "the AFRelationship of %s is %s, expected Data, Source or Alternative", a.name, inv.AFRelationship)
	}
	stObj, st := c.embeddedFile(a.dict)
	if st == nil {
		c.add(report.Error, "FX-ATTACHMENT-06", l, "the file specification of %s has no embedded file stream", a.name)
		return
	}
	sl := locOf(stObj, l)
	if sub, ok := c.doc.Resolve(st.Dict.Get("Subtype")).(pdf.Name); ok {
		inv.MIME = string(sub)
	}
	switch inv.MIME {
	case "text/xml", "application/xml":
	case "":
		c.add(report.Error, "FX-ATTACHMENT-04", sl, "the embedded file %s has no MIME type (Subtype), expected text/xml", a.name)
	default:
		c.add(report.Error, "FX-ATTACHMENT-04", sl, "the MIME type of %s is %s, expected text/xml or application/xml", a.name, inv.MIME)
	}
	params, _ := c.doc.Resolve(st.Dict.Get("Params")).(pdf.Dict)
	mod, ok := c.doc.Resolve(params.Get("ModDate")).(pdf.String)
	switch {
	case !ok:
		c.add(report.Warning, "FX-ATTACHMENT-05", sl, "the embedded file %s has no /Params /ModDate", a.name)
	case !validPDFDate(mod.Text()):
		c.add(report.Warning, "FX-ATTACHMENT-05", sl, "the ModDate %q of %s is not a valid PDF date", mod.Text(), a.name)
	}
	data, err := c.doc.Decode(st)
	if err != nil {
		c.add(report.Error, "FX-ATTACHMENT-06", sl, "the embedded file %s cannot be decoded: %v", a.name, err)
		if len(data) == 0 {
			return
		}
	}
	inv.XML = data
}

// embeddedFile returns the embedded file stream of a file specification
// (EF /UF, else EF /F) and its reference.
func (c *checker) embeddedFile(d pdf.Dict) (pdf.Object, *pdf.Stream) {
	ef, _ := c.doc.Resolve(d.Get("EF")).(pdf.Dict)
	for _, k := range []pdf.Name{"UF", "F"} {
		if st, ok := c.doc.Resolve(ef.Get(k)).(*pdf.Stream); ok {
			return ef.Get(k), st
		}
	}
	return nil, nil
}

// content returns the decoded embedded file of an attachment, or nil.
func (c *checker) content(a *attachment) []byte {
	_, st := c.embeddedFile(a.dict)
	if st == nil {
		return nil
	}
	data, _ := c.doc.Decode(st)
	return data
}

// Supporting documents may have these file types (Factur-X 1.07.2, 6.4:
// PDF, TXT, GIF, TIFF, JPG, CSV, XML, JSON, XLSX, ODS). PNG is missing from
// that list but named as an example in the same section, allowed for
// BT-125 by EN 16931 and used by the official ZUGFeRD examples, so it is
// accepted; so is the EDIFACT representation (.edi) the section describes.
var (
	supportingMIME = []string{"application/pdf", "text/plain", "image/gif", "image/tiff", "image/jpeg", "image/png",
		"text/csv", "text/xml", "application/xml", "application/json",
		"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", "application/vnd.oasis.opendocument.spreadsheet"}
	supportingExt = []string{"pdf", "txt", "gif", "tif", "tiff", "jpg", "jpeg", "png", "csv", "xml", "json", "xlsx", "ods", "edi"}
)

// checkSupportingDocuments reports supporting documents of a file type the
// specification does not list. The PDF/A rules (6.8) check their file
// specifications.
func (c *checker) checkSupportingDocuments(others []*attachment) {
	for _, o := range others {
		mime := ""
		if _, st := c.embeddedFile(o.dict); st != nil {
			if sub, ok := c.doc.Resolve(st.Dict.Get("Subtype")).(pdf.Name); ok {
				mime = strings.ToLower(string(sub))
			}
		}
		ext := ""
		if i := strings.LastIndexByte(o.name, '.'); i >= 0 {
			ext = strings.ToLower(o.name[i+1:])
		}
		if mime != "" && slices.Contains(supportingMIME, mime) || mime == "" && slices.Contains(supportingExt, ext) {
			continue
		}
		what := mime
		if what == "" {
			what = "no MIME type"
		}
		c.add(report.Information, "FX-ATTACHMENT-11", locOf(o.spec, "file specification "+o.name),
			"the supporting document %s (%s) is not of a file type the specification lists for attachments (PDF, TXT, GIF, TIFF, JPG, CSV, XML, JSON, XLSX, ODS)", o.name, what)
	}
}

func locOf(o pdf.Object, fallback string) string {
	if r, ok := o.(pdf.Ref); ok {
		return r.String()
	}
	return fallback
}

func validPDFDate(s string) bool {
	s = strings.TrimPrefix(s, "D:")
	if len(s) < 4 {
		return false
	}
	for i := range min(len(s), 14) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// profile describes the Factur-X/ZUGFeRD flavour of a namespace.
type profile struct {
	name     string
	files    []string
	levels   []string
	docTypes []string
	versions []string
}

var profiles = map[string]profile{
	NamespaceFacturX: {
		name:     "Factur-X / ZUGFeRD 2",
		files:    []string{"factur-x.xml", "xrechnung.xml"},
		levels:   []string{"MINIMUM", "BASIC WL", "BASIC", "EN 16931", "EXTENDED", "XRECHNUNG"},
		docTypes: []string{"INVOICE"},
		versions: []string{"1.0"},
	},
	NamespaceZUGFeRD2: {
		name:     "ZUGFeRD 2.0",
		files:    []string{"zugferd-invoice.xml"},
		levels:   []string{"MINIMUM", "BASIC WL", "BASIC", "EN 16931", "EXTENDED"},
		docTypes: []string{"INVOICE"},
		versions: []string{"2p0", "1.0"},
	},
	NamespaceZUGFeRD1: {
		name:     "ZUGFeRD 1.0",
		files:    []string{"ZUGFeRD-invoice.xml"},
		levels:   []string{"BASIC", "COMFORT", "EXTENDED"},
		docTypes: []string{"INVOICE"},
		versions: []string{"1.0"},
	},
	NamespaceOrderX: {
		name:     "Order-X",
		files:    []string{"order-x.xml"},
		levels:   []string{"BASIC", "COMFORT", "EXTENDED"},
		docTypes: []string{"ORDER", "ORDER_RESPONSE", "ORDER_CHANGE"},
		versions: []string{"1.0"},
	},
}

// xrechnungVersions are the Version values of the XRECHNUNG conformance
// level that state the XRechnung version (as accepted by Mustang).
var xrechnungVersions = []string{"1.2", "2.0", "2.1", "2.2", "2.3", "3.0"}

var namespaceOrder = []string{NamespaceFacturX, NamespaceZUGFeRD2, NamespaceZUGFeRD1, NamespaceOrderX}

var fxProperties = []string{"DocumentType", "DocumentFileName", "Version", "ConformanceLevel"}

// checkMetadata reads the XMP metadata of the catalog and checks the
// Factur-X/ZUGFeRD properties and their extension schema.
func (c *checker) checkMetadata() {
	cat := c.doc.Catalog()
	mdObj := cat.Get("Metadata")
	st, ok := c.doc.Resolve(mdObj).(*pdf.Stream)
	if !ok {
		c.add(report.Error, "FX-XMP-01", "catalog", "the document catalog has no XMP metadata stream")
		return
	}
	l := locOf(mdObj, "metadata")
	data, err := c.doc.Decode(st)
	if err != nil && len(data) == 0 {
		c.add(report.Error, "FX-XMP-01", l, "the XMP metadata cannot be decoded: %v", err)
		return
	}
	x, err := pdfa.ParseXMP(data)
	if err != nil {
		c.add(report.Error, "FX-XMP-01", l, "the XMP metadata cannot be parsed: %v", err)
		return
	}
	c.xmp = x
	md := &c.res.Metadata
	if v, _, _, ok := x.Property("http://www.aiim.org/pdfa/ns/id/", "part"); ok {
		fmt.Sscan(strings.TrimSpace(v), &md.PDFAPart)
	}
	md.PDFAConformance, _, _, _ = x.Property("http://www.aiim.org/pdfa/ns/id/", "conformance")
	switch {
	case md.PDFAPart == 3:
	case md.PDFAPart == 4 && strings.EqualFold(strings.TrimSpace(md.PDFAConformance), "F"):
		// BR-HYBRID-02: PDF/A-4f is allowed as well
	case md.PDFAPart == 4:
		c.add(report.Error, "FX-PDF-01", l, "[BR-HYBRID-02] ZUGFeRD and Factur-X invoices must be PDF/A-3 or PDF/A-4f files, this is PDF/A-4 with conformance %q", md.PDFAConformance)
	default:
		c.add(report.Error, "FX-PDF-01", l, "[BR-HYBRID-02] ZUGFeRD and Factur-X invoices must be PDF/A-3 or PDF/A-4f files, pdfaid:part is %d", md.PDFAPart)
	}
	for _, ns := range namespaceOrder {
		if x.HasNamespace(ns) {
			md.Namespace = ns
			break
		}
	}
	if md.Namespace == "" {
		c.add(report.Error, "FX-XMP-02", l, "the XMP metadata has no Factur-X/ZUGFeRD properties (namespace %s)", NamespaceFacturX)
		return
	}
	ns := md.Namespace
	prof := profiles[ns]
	get := func(local string) (string, bool) {
		v, _, simple, ok := x.Property(ns, local)
		return strings.TrimSpace(v), ok && simple
	}
	var okType, okName, okVersion, okLevel bool
	md.DocumentType, okType = get("DocumentType")
	md.DocumentFileName, okName = get("DocumentFileName")
	md.Version, okVersion = get("Version")
	md.ConformanceLevel, okLevel = get("ConformanceLevel")
	switch {
	case !okType:
		c.add(report.Error, "FX-XMP-03", l, "the XMP metadata has no %s DocumentType", prof.name)
	case !slices.Contains(prof.docTypes, md.DocumentType):
		c.add(report.Error, "FX-XMP-03", l, "the DocumentType %q is invalid, expected %s", md.DocumentType, strings.Join(prof.docTypes, " or "))
	}
	switch {
	case !okName:
		c.add(report.Error, "FX-XMP-04", l, "the XMP metadata has no %s DocumentFileName", prof.name)
	case !slices.Contains(prof.files, md.DocumentFileName):
		c.add(report.Error, "FX-XMP-04", l, "[BR-HYBRID-08] the DocumentFileName %q is invalid for %s, expected %s", md.DocumentFileName, prof.name, strings.Join(prof.files, " or "))
	}
	switch {
	case !okVersion:
		c.add(report.Error, "FX-XMP-05", l, "the XMP metadata has no %s Version", prof.name)
	case md.ConformanceLevel == "XRECHNUNG" && slices.Contains(xrechnungVersions, md.Version):
		// the XRechnung profile states the XRechnung version, as Mustang accepts
	case !slices.Contains(prof.versions, md.Version):
		c.add(report.Error, "FX-XMP-05", l, "the Version %q is invalid, expected %s", md.Version, strings.Join(prof.versions, " or "))
	}
	switch {
	case !okLevel:
		c.add(report.Error, "FX-XMP-06", l, "the XMP metadata has no %s ConformanceLevel", prof.name)
	case !slices.Contains(prof.levels, md.ConformanceLevel):
		c.add(report.Error, "FX-XMP-06", l, "the ConformanceLevel %q is invalid, expected one of %s", md.ConformanceLevel, strings.Join(prof.levels, ", "))
	}
	if okLevel && md.ConformanceLevel == "XRECHNUNG" && okName && md.DocumentFileName != "xrechnung.xml" {
		// ZUGFeRD names the XRechnung attachment xrechnung.xml; Mustang
		// accepts factur-x.xml as well, so this is only a warning.
		c.add(report.Warning, "FX-XMP-08", l, "the ConformanceLevel XRECHNUNG should use the DocumentFileName xrechnung.xml, found %q", md.DocumentFileName)
	}
	declared, ok := x.ExtensionProperties(ns)
	if !ok {
		c.add(report.Error, "FX-XMP-07", l, "[BR-HYBRID-03] no PDF/A extension schema describes the namespace %s", ns)
		return
	}
	var missing []string
	for _, p := range fxProperties {
		if _, ok := declared[p]; !ok {
			missing = append(missing, p)
		}
	}
	if len(missing) > 0 {
		c.add(report.Error, "FX-XMP-07", l, "[BR-HYBRID-03] the PDF/A extension schema of %s does not describe %s", ns, strings.Join(missing, ", "))
	}
	if ns == NamespaceFacturX {
		if prefix, ok := x.ExtensionPrefix(ns); ok && prefix != "fx" {
			c.add(report.Error, "FX-XMP-10", l, "[BR-HYBRID-05] the prefix of the Factur-X extension schema is %q, it must be fx", prefix)
		}
	}
}

// root element namespaces of the embedded XML
const (
	nsCII      = "urn:un:unece:uncefact:data:standard:CrossIndustryInvoice:100"
	nsZUGFeRD1 = "urn:ferd:CrossIndustryDocument:invoice:1p0"
	nsOrderX   = "urn:un:unece:uncefact:data:standard:SCRDMCCBDACIOMessageStructure:100"
)

// guidelines maps the guideline IDs of the XML to XMP conformance levels.
var guidelines = map[string]string{
	"urn:factur-x.eu:1p0:minimum":                                       "MINIMUM",
	"urn:factur-x.eu:1p0:basicwl":                                       "BASIC WL",
	"urn:cen.eu:en16931:2017#compliant#urn:factur-x.eu:1p0:basic":       "BASIC",
	"urn:cen.eu:en16931:2017":                                           "EN 16931",
	"urn:cen.eu:en16931:2017#conformant#urn:factur-x.eu:1p0:extended":   "EXTENDED",
	"urn:cen.eu:en16931:2017#compliant#urn:xeinkauf.de:kosit:xrechnung": "XRECHNUNG",
	"urn:cen.eu:en16931:2017#compliant#urn:zugferd.de:2p0:basic":        "BASIC",
	"urn:cen.eu:en16931:2017#conformant#urn:zugferd.de:2p0:extended":    "EXTENDED",
	"urn:zugferd.de:2p0:minimum":                                        "MINIMUM",
	"urn:zugferd.de:2p0:basicwl":                                        "BASIC WL",
	"urn:ferd:CrossIndustryDocument:invoice:1p0:basic":                  "BASIC",
	"urn:ferd:CrossIndustryDocument:invoice:1p0:comfort":                "COMFORT",
	"urn:ferd:CrossIndustryDocument:invoice:1p0:extended":               "EXTENDED",
}

// checkInvoiceXML checks that the embedded file is well-formed XML of the
// expected kind and that its profile matches the XMP conformance level.
func (c *checker) checkInvoiceXML() {
	inv := c.res.Invoice
	if inv == nil || inv.XML == nil {
		return
	}
	l := locOf(c.attachment.spec, inv.FileName)
	root, err := dom.Parse(inv.XML, dom.ParseOptions{})
	if err != nil {
		c.add(report.Error, "FX-XML-01", l, "the embedded invoice %s is not well-formed XML: %v", inv.FileName, err)
		return
	}
	e := root.DocumentElement()
	name, _ := canonical(inv.FileName)
	var wantNS, wantLocal string
	switch name {
	case "ZUGFeRD-invoice.xml":
		wantNS, wantLocal = nsZUGFeRD1, "CrossIndustryDocument"
	case "order-x.xml":
		wantNS, wantLocal = nsOrderX, "SCRDMCCBDACIOMessageStructure"
	default:
		wantNS, wantLocal = nsCII, "CrossIndustryInvoice"
	}
	if e == nil || e.NamespaceURI() != wantNS || e.LocalName() != wantLocal {
		got := ""
		if e != nil {
			got = fmt.Sprintf("{%s}%s", e.NamespaceURI(), e.LocalName())
		}
		c.add(report.Error, "FX-XML-02", l, "the root element of %s is %s, expected {%s}%s", inv.FileName, got, wantNS, wantLocal)
		return
	}
	inv.SellerCountry = partyCountry(e, "SellerTradeParty")
	inv.BuyerCountry = partyCountry(e, "BuyerTradeParty")
	level := c.res.Metadata.ConformanceLevel
	id := guidelineID(e)
	xmlLevel, known := guidelineLevel(id)
	if known && level != "" && xmlLevel != level {
		c.add(report.Warning, "FX-PROFILE-01", l, "[BR-HYBRID-15] the XMP ConformanceLevel is %q, but the invoice declares the guideline %q (%s)", level, id, xmlLevel)
	}
	if !known {
		xmlLevel = level
	}
	c.profile = xmlLevel
	switch {
	case inv.Domestic("DE") && (xmlLevel == "MINIMUM" || xmlLevel == "BASIC WL") && documentTypeCode(e) != "751":
		// Factur-X 1.07.2, 5.3: in Germany these profiles may only be used
		// as accounting aid (type code 751), they are no invoices
		rule := "BR-HYBRID-DE-01"
		if xmlLevel == "BASIC WL" {
			rule = "BR-HYBRID-DE-02"
		}
		c.add(report.Error, "FX-PROFILE-02", l, "[%s] seller and buyer are in Germany, so the profile %s must not be used for an invoice; it does not meet German VAT law (use BASIC or higher, or type code 751 for an accounting aid)", rule, xmlLevel)
	case inv.Domestic("FR") && xmlLevel == "XRECHNUNG":
		c.add(report.Error, "FX-PROFILE-02", l, "[BR-HYBRID-FR-01] seller and buyer are in France, so the profile XRECHNUNG must not be used")
	}
}

// checkRelationship compares the AFRelationship of the invoice with the
// table of the specification (Factur-X 1.07.2, 6.2.2): Data for MINIMUM and
// BASIC WL, Alternative for XRECHNUNG and, in Germany, for BASIC, EN 16931
// and EXTENDED (elsewhere Data, Source or Alternative, which
// FX-ATTACHMENT-03 checks). The German column applies when the seller is
// in Germany.
func (c *checker) checkRelationship() {
	inv := c.res.Invoice
	if inv == nil {
		return
	}
	switch inv.AFRelationship {
	case "Data", "Source", "Alternative":
	default:
		return // FX-ATTACHMENT-03
	}
	level := c.res.Metadata.ConformanceLevel
	if level == "" {
		level = c.profile
	}
	want := ""
	switch level {
	case "MINIMUM", "BASIC WL":
		want = "Data"
	case "XRECHNUNG":
		want = "Alternative"
	case "BASIC", "EN 16931", "EXTENDED":
		if inv.SellerCountry == "DE" {
			want = "Alternative"
		}
	}
	if want != "" && inv.AFRelationship != want {
		where := ""
		if want == "Alternative" && level != "XRECHNUNG" {
			where = " for a seller in Germany"
		}
		c.add(report.Warning, "FX-ATTACHMENT-10", locOf(c.attachment.spec, inv.FileName),
			"[BR-HYBRID-11] the AFRelationship of the invoice is %s, the specification requires %s for the profile %s%s", inv.AFRelationship, want, level, where)
	}
}

// partyCountry returns the country of the postal address of a trade party
// of the header agreement (CII and ZUGFeRD 1.0 element names).
func partyCountry(root *dom.Node, party string) string {
	n := child(root, "SupplyChainTradeTransaction", "SpecifiedSupplyChainTradeTransaction")
	n = child(n, "ApplicableHeaderTradeAgreement", "ApplicableSupplyChainTradeAgreement")
	n = child(n, party)
	n = child(n, "PostalTradeAddress")
	n = child(n, "CountryID")
	if n == nil {
		return ""
	}
	return strings.ToUpper(strings.TrimSpace(n.StringValue()))
}

// documentTypeCode returns the type code (BT-3) of the document.
func documentTypeCode(root *dom.Node) string {
	n := child(root, "ExchangedDocument", "HeaderExchangedDocument")
	n = child(n, "TypeCode")
	if n == nil {
		return ""
	}
	return strings.TrimSpace(n.StringValue())
}

// child returns the first child element with one of the local names.
func child(n *dom.Node, names ...string) *dom.Node {
	if n == nil {
		return nil
	}
	for c := range n.ChildElements() {
		if slices.Contains(names, c.LocalName()) {
			return c
		}
	}
	return nil
}

// guidelineLevel maps a guideline ID to an XMP conformance level; the
// XRechnung IDs carry a version suffix.
func guidelineLevel(id string) (string, bool) {
	if l, ok := guidelines[id]; ok {
		return l, true
	}
	if strings.HasPrefix(id, "urn:cen.eu:en16931:2017#compliant#urn:xeinkauf.de:kosit:xrechnung") {
		return "XRECHNUNG", true
	}
	return "", false
}

// guidelineID returns the specification identifier of a CII document
// (ExchangedDocumentContext/GuidelineSpecifiedDocumentContextParameter/ID).
func guidelineID(root *dom.Node) string {
	for ctx := range root.ChildElements() {
		if ctx.LocalName() != "ExchangedDocumentContext" && ctx.LocalName() != "SpecifiedExchangedDocumentContext" {
			continue
		}
		for p := range ctx.ChildElements() {
			if p.LocalName() != "GuidelineSpecifiedDocumentContextParameter" {
				continue
			}
			for id := range p.ChildElements() {
				if id.LocalName() == "ID" {
					return strings.TrimSpace(id.StringValue())
				}
			}
		}
	}
	return ""
}
