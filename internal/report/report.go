// Package report defines the findings shared by all validation layers.
package report

import "fmt"

// Severity of a finding.
type Severity int

const (
	// Information is a remark that does not affect acceptance.
	Information Severity = iota
	// Warning is a deviation that does not make the document invalid.
	Warning
	// Error makes the document invalid.
	Error
)

func (s Severity) String() string {
	switch s {
	case Information:
		return "information"
	case Warning:
		return "warning"
	case Error:
		return "error"
	}
	return fmt.Sprintf("severity(%d)", int(s))
}

// Source names the validation layer that produced a finding.
type Source string

const (
	SourceXML         Source = "xml"         // well-formedness
	SourceSchema      Source = "schema"      // XML Schema
	SourceSchematron  Source = "schematron"  // business rules
	SourcePDF         Source = "pdf"         // PDF syntax and structure
	SourcePDFA        Source = "pdfa"        // PDF/A conformance
	SourceFacturX     Source = "facturx"     // ZUGFeRD / Factur-X container
	SourceCalculation Source = "calculation" // recalculated totals
)

// Finding is one result of a validation layer.
type Finding struct {
	Source   Source
	Severity Severity
	// RuleID identifies the violated rule, e.g. "BR-DE-21", "6.1.2-1" or
	// "cvc-complex-type.2.4.a". It may be empty.
	RuleID string
	// Message is a human readable description.
	Message string
	// Location points into the checked document: an XPath for XML
	// findings, an object reference such as "12 0 R" for PDF findings.
	Location string
	// Line and Column locate XML findings in the source, if known.
	Line, Column int
	// Test is the XPath test of a Schematron assertion, if any.
	Test string
}

func (f Finding) String() string {
	id := f.RuleID
	if id == "" {
		id = "-"
	}
	s := fmt.Sprintf("%s %s %s: %s", f.Severity, f.Source, id, f.Message)
	if f.Line > 0 {
		s += fmt.Sprintf(" (line %d:%d)", f.Line, f.Column)
	} else if f.Location != "" {
		s += " (at " + f.Location + ")"
	}
	return s
}
