package einvoice

import (
	"context"
	"errors"

	"github.com/worldiety/einvoice-validator/internal/facturx"
	"github.com/worldiety/einvoice-validator/internal/pdf"
	"github.com/worldiety/einvoice-validator/internal/report"
)

// ValidatePDF validates a ZUGFeRD / Factur-X PDF: the PDF/A-3 conformance
// (unless Options.SkipPDFA), the embedded invoice, its file specification
// and the Factur-X XMP metadata, and the embedded XML with the rules of its
// profile, as the Mustang validator does. An embedded XRechnung is
// validated with the KoSIT XRechnung scenario.
func (v *Validator) ValidatePDF(ctx context.Context, data []byte) (*Report, error) {
	r := &Report{Format: FormatPDF}
	res, err := facturx.Check(data, facturx.Options{PDFA: !v.opts.SkipPDFA})
	if err != nil {
		f := Finding{Source: report.SourcePDF, Severity: report.Error, RuleID: "PDF-UNREADABLE", Message: "the PDF file cannot be processed: " + err.Error()}
		var le *pdf.LimitError
		switch {
		case errors.Is(err, facturx.ErrEncrypted):
			f.RuleID, f.Message = "PDF-ENCRYPTED", "the PDF file is encrypted; PDF/A forbids encryption"
		case errors.Is(err, pdf.ErrNotPDF):
			f.RuleID, f.Message = "PDF-HEADER", "the file is not a PDF: no %PDF- header"
		case errors.As(err, &le):
			f.RuleID = "PDF-LIMIT"
		}
		r.add(f)
		return r, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	md := res.Metadata
	r.PDF = &PDFInfo{
		DocumentType:     md.DocumentType,
		DocumentFileName: md.DocumentFileName,
		Version:          md.Version,
		ConformanceLevel: md.ConformanceLevel,
		PDFAPart:         md.PDFAPart,
		PDFAConformance:  md.PDFAConformance,
	}
	if v.opts.GermanPDFAWarnings && res.Invoice.Domestic("DE") {
		for i, f := range res.Findings {
			if f.Severity == report.Error && (f.Source == report.SourcePDFA || f.RuleID == "FX-PDF-01" || f.RuleID == "FX-XMP-07") {
				f.Severity = report.Warning
				f.Message += " (only a warning for an invoice between German parties, BR-FX-DE-03)"
				res.Findings[i] = f
			}
		}
	}
	r.Findings = append(r.Findings, res.Findings...)
	inv := res.Invoice
	if inv == nil || len(inv.XML) == 0 {
		return r, nil
	}
	r.PDF.AttachmentName, r.PDF.AFRelationship, r.PDF.MIME = inv.FileName, inv.AFRelationship, inv.MIME
	r.XML = inv.XML
	for _, f := range res.Findings {
		if f.RuleID == "FX-XML-01" {
			return r, nil // not well-formed: already reported
		}
	}
	if err := v.validateXML(ctx, inv.XML, r, true); err != nil {
		return nil, err
	}
	return r, nil
}
