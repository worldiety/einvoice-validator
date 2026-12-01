// Command einvoice-validate validates XRechnung and ZUGFeRD / Factur-X
// invoices (XML or PDF) in pure Go.
//
// Usage:
//
//	einvoice-validate [flags] FILE...
//
// A file named "-" is read from standard input. The exit status is 0 when
// every document is valid, 1 when at least one is invalid and 2 for usage
// errors, unreadable files or internal errors.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"

	einvoice "github.com/worldiety/einvoice-validator"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

type jsonFinding struct {
	Source   string `json:"source"`
	Severity string `json:"severity"`
	RuleID   string `json:"rule,omitempty"`
	Message  string `json:"message"`
	Location string `json:"location,omitempty"`
	Line     int    `json:"line,omitempty"`
	Column   int    `json:"column,omitempty"`
	Test     string `json:"test,omitempty"`
}

type jsonReport struct {
	File            string            `json:"file"`
	Valid           bool              `json:"valid"`
	Format          string            `json:"format,omitempty"`
	Syntax          string            `json:"syntax,omitempty"`
	SpecificationID string            `json:"specificationId,omitempty"`
	Profile         string            `json:"profile,omitempty"`
	RuleSet         string            `json:"ruleSet,omitempty"`
	PDF             *einvoice.PDFInfo `json:"pdf,omitempty"`
	Findings        []jsonFinding     `json:"findings"`
	Error           string            `json:"error,omitempty"`
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("einvoice-validate", flag.ContinueOnError)
	fs.SetOutput(stderr)
	format := fs.String("format", "text", "output format: text or json")
	skipPDFA := fs.Bool("skip-pdfa", false, "do not check PDF/A conformance of PDF files")
	skipCalc := fs.Bool("skip-calculation", false, "do not recalculate the invoice totals")
	germanPDFA := fs.Bool("german-pdfa-warnings", false, "report PDF/A violations of PDFs between German parties as warnings (BR-FX-DE-03)")
	minSeverity := fs.String("min-severity", "information", "lowest severity printed in text output: information, warning or error")
	extract := fs.String("extract", "", "write the invoice XML embedded in a PDF to this file")
	versions := fs.Bool("versions", false, "print the versions of the embedded rule sets and exit")
	fs.Usage = func() {
		fmt.Fprintf(stderr, "Usage: einvoice-validate [flags] FILE...\n\nValidates XRechnung and ZUGFeRD / Factur-X invoices (XML or PDF).\n\nFlags:\n")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *versions {
		for k, v := range einvoice.Versions() {
			fmt.Fprintf(stdout, "%s: %s\n", k, v)
		}
		return 0
	}
	if fs.NArg() == 0 || (*format != "text" && *format != "json") {
		fs.Usage()
		return 2
	}
	var threshold einvoice.Severity
	switch *minSeverity {
	case "information":
		threshold = einvoice.Information
	case "warning":
		threshold = einvoice.Warning
	case "error":
		threshold = einvoice.Error
	default:
		fs.Usage()
		return 2
	}
	if *extract != "" && fs.NArg() != 1 {
		fmt.Fprintln(stderr, "einvoice-validate: -extract needs exactly one file")
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	v := einvoice.New(einvoice.Options{SkipPDFA: *skipPDFA, SkipCalculation: *skipCalc, GermanPDFAWarnings: *germanPDFA})
	status := 0
	var reports []jsonReport
	for _, name := range fs.Args() {
		data, err := readInput(name, stdin)
		jr := jsonReport{File: name, Findings: []jsonFinding{}}
		if err != nil {
			jr.Error = err.Error()
			reports = append(reports, jr)
			fmt.Fprintf(stderr, "%s: %v\n", name, err)
			status = 2
			continue
		}
		r, err := v.Validate(ctx, data)
		if err != nil {
			jr.Error = err.Error()
			reports = append(reports, jr)
			fmt.Fprintf(stderr, "%s: %v\n", name, err)
			status = 2
			continue
		}
		if *extract != "" {
			if len(r.XML) == 0 {
				fmt.Fprintf(stderr, "%s: no embedded invoice XML\n", name)
				status = max(status, 1)
			} else if err := os.WriteFile(*extract, r.XML, 0o644); err != nil {
				fmt.Fprintf(stderr, "%s: %v\n", name, err)
				status = 2
			}
		}
		if !r.Valid() {
			status = max(status, 1)
		}
		if *format == "text" {
			printText(stdout, name, r, threshold)
			continue
		}
		jr.Valid, jr.Format, jr.Syntax = r.Valid(), string(r.Format), string(r.Syntax)
		jr.SpecificationID, jr.Profile, jr.RuleSet, jr.PDF = r.SpecificationID, string(r.Profile), r.RuleSet, r.PDF
		for _, f := range r.Findings {
			jr.Findings = append(jr.Findings, jsonFinding{
				Source: string(f.Source), Severity: f.Severity.String(), RuleID: f.RuleID, Message: f.Message,
				Location: f.Location, Line: f.Line, Column: f.Column, Test: f.Test,
			})
		}
		reports = append(reports, jr)
	}
	if *format == "json" {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(reports); err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
	}
	return status
}

func readInput(name string, stdin io.Reader) ([]byte, error) {
	if name == "-" {
		return io.ReadAll(stdin)
	}
	fi, err := os.Stat(name)
	if err != nil {
		return nil, err
	}
	if fi.IsDir() {
		return nil, errors.New("is a directory")
	}
	return os.ReadFile(name)
}

func printText(w io.Writer, name string, r *einvoice.Report, threshold einvoice.Severity) {
	verdict := "valid"
	if !r.Valid() {
		verdict = "invalid"
	}
	var details []string
	for _, s := range []string{string(r.Format), string(r.Syntax), string(r.Profile), r.RuleSet} {
		if s != "" {
			details = append(details, s)
		}
	}
	fmt.Fprintf(w, "%s: %s", name, verdict)
	if len(details) > 0 {
		fmt.Fprintf(w, " [%s]", strings.Join(details, ", "))
	}
	fmt.Fprintln(w)
	for _, f := range r.Findings {
		if f.Severity < threshold {
			continue
		}
		id := f.RuleID
		if id == "" {
			id = "-"
		}
		pos := ""
		switch {
		case f.Line > 0:
			pos = fmt.Sprintf(" (line %d:%d)", f.Line, f.Column)
		case f.Location != "":
			pos = " (at " + f.Location + ")"
		}
		fmt.Fprintf(w, "  %-11s %-10s %-12s %s%s\n", f.Severity, f.Source, id, f.Message, pos)
	}
}
