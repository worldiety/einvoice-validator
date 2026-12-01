// Package einvoice validates European electronic invoices (EN 16931) in the
// German flavours XRechnung and ZUGFeRD / Factur-X, in pure Go.
//
// It executes the official, unmodified validation artefacts: the KoSIT
// validator configuration for XRechnung (CEN EN 16931 and XRechnung
// Schematron, UN/CEFACT CII D16B and OASIS UBL 2.1 schemas, scenarios and
// custom levels) and the Factur-X / ZUGFeRD rules of the five profiles. PDF
// files are checked as ZUGFeRD / Factur-X containers: the embedded invoice,
// its file specification, the Factur-X XMP metadata and PDF/A-3.
//
// A [Validator] is safe for concurrent use; rule sets are loaded lazily on
// first use and shared by all validators.
package einvoice

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/worldiety/einvoice-validator/internal/report"
	"github.com/worldiety/einvoice-validator/rules"
)

// Finding is one result of a validation layer.
type Finding = report.Finding

// Severity of a finding.
type Severity = report.Severity

// Source names the validation layer of a finding.
type Source = report.Source

// Severities.
const (
	Information = report.Information
	Warning     = report.Warning
	Error       = report.Error
)

// Sources.
const (
	SourceXML         = report.SourceXML
	SourceSchema      = report.SourceSchema
	SourceSchematron  = report.SourceSchematron
	SourcePDF         = report.SourcePDF
	SourcePDFA        = report.SourcePDFA
	SourceFacturX     = report.SourceFacturX
	SourceCalculation = report.SourceCalculation
)

// Format is the container format of a validated document.
type Format string

const (
	FormatXML Format = "XML"
	FormatPDF Format = "PDF"
)

// Syntax is the XML syntax of an invoice.
type Syntax string

const (
	SyntaxUnknown       Syntax = ""
	SyntaxCII           Syntax = "UN/CEFACT CII"
	SyntaxUBLInvoice    Syntax = "UBL Invoice"
	SyntaxUBLCreditNote Syntax = "UBL CreditNote"
)

// Profile is the specification an invoice claims to follow (BT-24), in the
// names of the Factur-X conformance levels and XRechnung.
type Profile string

const (
	ProfileUnknown            Profile = ""
	ProfileMinimum            Profile = "MINIMUM"
	ProfileBasicWL            Profile = "BASIC WL"
	ProfileBasic              Profile = "BASIC"
	ProfileEN16931            Profile = "EN 16931"
	ProfileExtended           Profile = "EXTENDED"
	ProfileXRechnung          Profile = "XRECHNUNG"
	ProfileXRechnungExtension Profile = "XRECHNUNG EXTENSION"
	ProfileXRechnungCVD       Profile = "XRECHNUNG CVD"
)

// Options configure a [Validator].
type Options struct {
	// SkipPDFA disables the PDF/A-3 checks of PDF files.
	SkipPDFA bool
	// SkipCalculation disables the recalculation of the totals (Mustang's
	// arithmetic check).
	SkipCalculation bool
	// GermanPDFAWarnings applies rule BR-FX-DE-03 of the Factur-X
	// specification: for a PDF whose seller and buyer are both in Germany,
	// the embedded XML is the invoice, so violations of PDF/A (including a
	// missing Factur-X extension schema, BR-HYBRID-03) are reported as
	// warnings instead of errors. By default they are errors, as veraPDF
	// and Mustang report them.
	GermanPDFAWarnings bool
	// MaxDepth limits the element nesting of XML documents; 0 means 1000.
	MaxDepth int
	// Now fixes fn:current-dateTime() for the rules; zero means the time of
	// validation.
	Now time.Time
}

// Validator validates invoices. The zero value is not usable; use [New].
type Validator struct {
	opts Options
}

// New returns a validator.
func New(opts Options) *Validator {
	if opts.MaxDepth <= 0 {
		opts.MaxDepth = 1000
	}
	return &Validator{opts: opts}
}

var defaultValidator = New(Options{})

// Validate validates a PDF or XML invoice with the default options.
func Validate(ctx context.Context, data []byte) (*Report, error) {
	return defaultValidator.Validate(ctx, data)
}

// ValidatePDF validates a ZUGFeRD / Factur-X PDF with the default options.
func ValidatePDF(ctx context.Context, data []byte) (*Report, error) {
	return defaultValidator.ValidatePDF(ctx, data)
}

// ValidateXML validates an XML invoice with the default options.
func ValidateXML(ctx context.Context, data []byte) (*Report, error) {
	return defaultValidator.ValidateXML(ctx, data)
}

// PDFInfo describes a ZUGFeRD / Factur-X PDF.
type PDFInfo struct {
	// AttachmentName is the file name of the embedded invoice.
	AttachmentName string
	// AFRelationship is the relationship of the embedded invoice.
	AFRelationship string
	// MIME is the MIME type of the embedded invoice.
	MIME string
	// DocumentType, DocumentFileName, Version and ConformanceLevel are the
	// Factur-X / ZUGFeRD properties of the XMP metadata.
	DocumentType, DocumentFileName, Version, ConformanceLevel string
	// PDFAPart and PDFAConformance are the PDF/A identification of the XMP
	// metadata, e.g. 3 and "B".
	PDFAPart        int
	PDFAConformance string
}

// Report is the result of a validation.
type Report struct {
	// Format is the container format.
	Format Format
	// Syntax is the XML syntax of the invoice.
	Syntax Syntax
	// SpecificationID is the specification identifier (BT-24).
	SpecificationID string
	// Profile is the profile derived from the specification identifier.
	Profile Profile
	// RuleSet names the applied rules, e.g. "EN16931 XRechnung (CII)".
	RuleSet string
	// Findings lists everything the validation found, in order of the
	// validation layers.
	Findings []Finding
	// PDF describes the PDF container, for PDF input.
	PDF *PDFInfo
	// XML is the invoice XML embedded in a PDF.
	XML []byte
}

// Valid reports whether the invoice passed: no finding has severity Error.
func (r *Report) Valid() bool {
	for _, f := range r.Findings {
		if f.Severity == report.Error {
			return false
		}
	}
	return true
}

// Errors returns the findings with severity Error.
func (r *Report) Errors() []Finding { return r.filter(report.Error) }

// Warnings returns the findings with severity Warning.
func (r *Report) Warnings() []Finding { return r.filter(report.Warning) }

func (r *Report) filter(s Severity) []Finding {
	var res []Finding
	for _, f := range r.Findings {
		if f.Severity == s {
			res = append(res, f)
		}
	}
	return res
}

func (r *Report) add(f Finding) { r.Findings = append(r.Findings, f) }

// String summarizes the report.
func (r *Report) String() string {
	var sb strings.Builder
	verdict := "valid"
	if !r.Valid() {
		verdict = "invalid"
	}
	fmt.Fprintf(&sb, "%s", verdict)
	if r.RuleSet != "" {
		fmt.Fprintf(&sb, " (%s)", r.RuleSet)
	}
	for _, f := range r.Findings {
		sb.WriteString("\n  " + f.String())
	}
	return sb.String()
}

// Validate validates a PDF (ZUGFeRD / Factur-X) or XML (XRechnung, Factur-X,
// EN 16931 CII or UBL) invoice. The returned error reports only problems of
// the validator itself (such as a cancelled context or a broken rule set);
// everything wrong with the document is a finding of the report.
func (v *Validator) Validate(ctx context.Context, data []byte) (*Report, error) {
	if bytes.HasPrefix(bytes.TrimLeft(data, "\x00\t\r\n "), []byte("%PDF-")) {
		return v.ValidatePDF(ctx, data)
	}
	return v.ValidateXML(ctx, data)
}

// ValidateXML validates an XML invoice. Documents matching a scenario of the
// KoSIT validator configuration are validated as the KoSIT validator does;
// other CII documents by the Factur-X rules of their profile.
func (v *Validator) ValidateXML(ctx context.Context, data []byte) (*Report, error) {
	r := &Report{Format: FormatXML}
	if err := v.validateXML(ctx, data, r, false); err != nil {
		return nil, err
	}
	return r, nil
}

// Versions returns the versions of the embedded rule artefacts.
func Versions() map[string]string {
	return map[string]string{
		"KoSIT validator configuration": rules.KoSITConfiguration,
		"XRechnung":                     rules.XRechnung,
		"XRechnung Schematron":          rules.XRechnungSchematron,
		"CEN EN 16931 Schematron":       rules.CEN,
		"Factur-X":                      rules.FacturX,
	}
}
