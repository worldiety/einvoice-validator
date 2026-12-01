package pdfa

import (
	"fmt"
	"slices"

	"github.com/worldiety/einvoice-validator/internal/pdf"
	"github.com/worldiety/einvoice-validator/internal/report"
)

// Options configure [Check] and [Validate].
type Options struct {
	// Part is the expected value of pdfaid:part. Zero means 3. The value
	// 2 checks PDF/A-2b files with the same rules; only rule 6.6.4-2 and
	// the PDF/A-3 specific rules 6.8-1 to 6.8-4 behave differently
	// (the latter are skipped, PDF/A-2 rule 6.8-5 is not implemented).
	Part int
	// MaxFindingsPerRule limits the findings reported per rule. Zero
	// means 20.
	MaxFindingsPerRule int
	// Limits bound the PDF parser when using [Validate].
	Limits pdf.Limits
}

// Validate parses a PDF file and checks it against PDF/A-3b. The error is
// non-nil only if the data is not a PDF file or the parser hit a limit
// while reading the file structure.
func Validate(data []byte, opts Options) ([]report.Finding, error) {
	doc, err := pdf.Open(data, pdf.Options{Limits: opts.Limits})
	if err != nil {
		return nil, err
	}
	return Check(doc, opts), nil
}

// Check checks an opened document against PDF/A-3b level B. The result
// contains the PDF/A findings (source [report.SourcePDFA], rule IDs as in
// [Rules]) followed by the findings of the PDF parser (source
// [report.SourcePDF]).
func Check(doc *pdf.Document, opts Options) []report.Finding {
	if opts.Part == 0 {
		opts.Part = 3
	}
	if opts.MaxFindingsPerRule <= 0 {
		opts.MaxFindingsPerRule = 20
	}
	c := newChecker(doc, opts)
	for _, g := range checkGroups {
		if doc.Encrypted() && !g.encrypted {
			continue
		}
		if g.part3Only && opts.Part != 3 {
			continue
		}
		c.runGroup(g)
	}
	res := c.findings
	slices.SortStableFunc(res, func(a, b report.Finding) int { return compareRuleIDs(a.RuleID, b.RuleID) })
	return append(res, doc.Findings()...)
}

// checkGroup is a set of rules checked together.
type checkGroup struct {
	name string
	// rules lists the rule IDs the group reports.
	rules []string
	run   func(*checker)
	// encrypted marks groups that also run on encrypted files.
	encrypted bool
	// part3Only marks PDF/A-3 specific groups.
	part3Only bool
}

type checker struct {
	doc  *pdf.Document
	opts Options

	findings []report.Finding
	count    map[string]int
	allowed  map[string]bool
	reported map[string]bool
	icc      map[pdf.Ref]iccResult

	// budgets bounding the work on hostile input
	opBudget, glyphBudget int
	limitReported         bool

	// outputCS is the colour space of the destination profile of the
	// PDF/A output intent ("RGB ", "CMYK", "GRAY", …); hasOutputIntent
	// reports whether a GTS_PDFA1 output intent exists.
	outputCS        string
	hasOutputIntent bool

	// state of the graphics scan
	scannedStreams map[pdf.Ref]bool
	checkedFonts   map[any]*fontInfo
	checkedImages  map[pdf.Ref]bool
	checkedGS      map[pdf.Ref]bool
	checkedCS      map[pdf.Ref]bool
	checkedShading map[pdf.Ref]bool
	checkedPattern map[pdf.Ref]bool
	separations    map[string]separation
	afKeys         map[pdf.Ref]bool
	// streamTransparency records whether nested content streams (forms,
	// tiling patterns, glyph procedures) contain transparency.
	streamTransparency map[pdf.Ref]bool
}

func newChecker(doc *pdf.Document, opts Options) *checker {
	c := &checker{
		doc:                doc,
		opts:               opts,
		count:              map[string]int{},
		allowed:            map[string]bool{},
		reported:           map[string]bool{},
		icc:                map[pdf.Ref]iccResult{},
		opBudget:           maxContentOperators,
		glyphBudget:        maxGlyphChecks,
		scannedStreams:     map[pdf.Ref]bool{},
		checkedFonts:       map[any]*fontInfo{},
		checkedImages:      map[pdf.Ref]bool{},
		checkedGS:          map[pdf.Ref]bool{},
		checkedCS:          map[pdf.Ref]bool{},
		checkedShading:     map[pdf.Ref]bool{},
		checkedPattern:     map[pdf.Ref]bool{},
		separations:        map[string]separation{},
		streamTransparency: map[pdf.Ref]bool{},
	}
	for _, g := range checkGroups {
		for _, r := range g.rules {
			c.allowed[r] = true
		}
	}
	return c
}

// Work limits of the content checks.
const (
	maxContentOperators = 20_000_000
	maxGlyphChecks      = 2_000_000
)

// limitReached reports once that a work limit stopped the checks.
func (c *checker) limitReached(what string) {
	if c.limitReported {
		return
	}
	c.limitReported = true
	c.findings = append(c.findings, report.Finding{
		Source:   report.SourcePDFA,
		Severity: report.Warning,
		RuleID:   "PDFA-LIMIT",
		Message:  "the checks were stopped after " + what + "; the results are incomplete",
	})
}

// runGroup runs a check group. A panic caused by unexpected input is
// turned into a warning so that one broken structure does not stop the
// validation.
func (c *checker) runGroup(g checkGroup) {
	defer func() {
		if r := recover(); r != nil {
			c.findings = append(c.findings, report.Finding{
				Source:   report.SourcePDFA,
				Severity: report.Warning,
				RuleID:   "PDFA-INTERNAL",
				Message:  fmt.Sprintf("the %s checks were aborted by an internal error: %v", g.name, r),
			})
		}
	}()
	g.run(c)
}

// fail reports a violation of rule at loc. The message is the rule
// description followed by the formatted details. Every reported rule must
// be listed in a check group; a test enforces this.
func (c *checker) fail(rule, loc, format string, args ...any) {
	if c.count[rule] >= c.opts.MaxFindingsPerRule {
		return
	}
	msg := ruleByID[rule].Description
	if format != "" {
		msg += " (" + fmt.Sprintf(format, args...) + ")"
	}
	key := rule + "\x00" + loc + "\x00" + msg
	if c.reported[key] {
		return
	}
	c.reported[key] = true
	c.count[rule]++
	c.findings = append(c.findings, report.Finding{
		Source:   report.SourcePDFA,
		Severity: report.Error,
		RuleID:   rule,
		Message:  msg,
		Location: loc,
	})
}

// resolve resolves references.
func (c *checker) resolve(o pdf.Object) pdf.Object { return c.doc.Resolve(o) }

func (c *checker) dict(o pdf.Object) pdf.Dict {
	switch v := c.resolve(o).(type) {
	case pdf.Dict:
		return v
	case *pdf.Stream:
		return v.Dict
	}
	return nil
}

func (c *checker) array(o pdf.Object) pdf.Array {
	a, _ := c.resolve(o).(pdf.Array)
	return a
}

func (c *checker) name(o pdf.Object) pdf.Name {
	n, _ := c.resolve(o).(pdf.Name)
	return n
}

func (c *checker) stream(o pdf.Object) *pdf.Stream {
	s, _ := c.resolve(o).(*pdf.Stream)
	return s
}

// loc formats an object location: the reference of o if it is indirect,
// else the fallback.
func loc(o pdf.Object, fallback string) string {
	if r, ok := o.(pdf.Ref); ok {
		return r.String()
	}
	if s, ok := o.(*pdf.Stream); ok && !s.Ref.IsZero() {
		return s.Ref.String()
	}
	return fallback
}

// compareRuleIDs orders rule IDs numerically by clause and test number.
func compareRuleIDs(a, b string) int {
	pa, pb := splitRuleID(a), splitRuleID(b)
	for i := 0; i < len(pa) && i < len(pb); i++ {
		if pa[i] != pb[i] {
			return pa[i] - pb[i]
		}
	}
	return len(pa) - len(pb)
}

func splitRuleID(id string) []int {
	var res []int
	n := 0
	digits := false
	for i := 0; i < len(id); i++ {
		ch := id[i]
		if ch >= '0' && ch <= '9' {
			n = n*10 + int(ch-'0')
			digits = true
			continue
		}
		if digits {
			res = append(res, n)
		}
		n, digits = 0, false
	}
	if digits {
		res = append(res, n)
	}
	return res
}

// checkGroups lists all checks. The rule IDs of all groups together are
// the implemented rules.
var checkGroups = []checkGroup{
	{
		name:      "file structure",
		rules:     []string{"6.1.2-1", "6.1.2-2", "6.1.3-1", "6.1.3-2", "6.1.3-3", "6.1.4-2", "6.1.13-7"},
		run:       (*checker).checkFileStructure,
		encrypted: true,
	},
	{
		name: "objects",
		rules: []string{"6.1.6-1", "6.1.6-2", "6.1.7.1-1", "6.1.7.1-2", "6.1.7.1-3", "6.1.7.2-1", "6.1.8-1", "6.1.9-1",
			"6.1.13-1", "6.1.13-2", "6.1.13-3", "6.1.13-4", "6.1.13-5"},
		run: (*checker).checkObjects,
	},
	{
		name:  "document",
		rules: []string{"6.1.12-1", "6.1.12-2", "6.4.1-3", "6.4.2-1", "6.4.2-2", "6.5.2-1", "6.10-1", "6.11-1", "6.9-1", "6.9-2", "6.9-3", "6.9-4"},
		run:   (*checker).checkDocument,
	},
	{
		name: "metadata",
		rules: []string{"6.6.2.1-1", "6.6.2.1-2", "6.6.2.1-3", "6.6.2.1-4", "6.6.2.1-5", "6.6.2.3.1-1", "6.6.2.3.1-2", "6.6.2.3.2-1",
			"6.6.2.3.3-1", "6.6.2.3.3-2", "6.6.2.3.3-3", "6.6.2.3.3-4", "6.6.2.3.3-5", "6.6.2.3.3-6", "6.6.2.3.3-7", "6.6.2.3.3-8",
			"6.6.2.3.3-9", "6.6.2.3.3-10", "6.6.2.3.3-11", "6.6.2.3.3-12", "6.6.2.3.3-13", "6.6.2.3.3-14", "6.6.2.3.3-15",
			"6.6.2.3.3-16", "6.6.2.3.3-17", "6.6.2.3.3-18", "6.6.4-1", "6.6.4-2", "6.6.4-3", "6.6.4-4", "6.6.4-5", "6.6.4-6", "6.6.4-7"},
		run: (*checker).checkMetadata,
	},
	{
		name:  "output intents",
		rules: []string{"6.2.3-1", "6.2.3-2", "6.2.3-3"},
		run:   (*checker).checkOutputIntents,
	},
	{
		name: "pages and content",
		rules: []string{"6.1.10-1", "6.1.13-8", "6.1.13-9", "6.1.13-10", "6.1.13-11", "6.2.2-1", "6.2.2-2",
			"6.2.4.2-1", "6.2.4.2-2", "6.2.4.3-2", "6.2.4.3-3", "6.2.4.3-4", "6.2.4.4-1", "6.2.4.4-2",
			"6.2.5-1", "6.2.5-2", "6.2.5-3", "6.2.5-4", "6.2.5-5", "6.2.5-6", "6.2.6-1",
			"6.2.8-1", "6.2.8-2", "6.2.8-3", "6.2.8-4", "6.2.8-5", "6.2.8.3-1", "6.2.8.3-2", "6.2.8.3-3", "6.2.8.3-4", "6.2.8.3-5",
			"6.2.9-1", "6.2.9-2", "6.2.9-3", "6.2.10-1", "6.2.10-2",
			"6.2.11.2-1", "6.2.11.2-2", "6.2.11.2-3", "6.2.11.2-4", "6.2.11.2-5", "6.2.11.2-6", "6.2.11.2-7",
			"6.2.11.3.1-1", "6.2.11.3.2-1", "6.2.11.3.3-1", "6.2.11.3.3-2", "6.2.11.3.3-3", "6.2.11.4.1-1",
			"6.2.11.4.1-2", "6.2.11.4.2-1", "6.2.11.4.2-2", "6.2.11.5-1", "6.2.11.6-1", "6.2.11.6-2", "6.2.11.6-3", "6.2.11.6-4", "6.2.11.8-1",
			"6.3.1-1", "6.3.2-1", "6.3.2-2", "6.3.3-1", "6.3.3-2", "6.3.3-3", "6.3.3-4",
			"6.4.1-1", "6.4.1-2", "6.5.1-1", "6.5.1-2", "6.5.2-2", "6.10-2"},
		run: (*checker).checkPages,
	},
	{
		name:  "signatures",
		rules: []string{"6.4.3-1", "6.4.3-2", "6.4.3-3"},
		run:   (*checker).checkSignatures,
	},
	{
		name:      "embedded files",
		rules:     []string{"6.8-1", "6.8-2", "6.8-3", "6.8-4"},
		run:       (*checker).checkEmbeddedFiles,
		part3Only: true,
	},
}

// ImplementedRules returns the IDs of all rules checked by this package,
// in profile order.
func ImplementedRules() []string {
	set := map[string]bool{}
	for _, g := range checkGroups {
		for _, r := range g.rules {
			set[r] = true
		}
	}
	var res []string
	for _, r := range Rules {
		if set[r.ID] {
			res = append(res, r.ID)
		}
	}
	return res
}
