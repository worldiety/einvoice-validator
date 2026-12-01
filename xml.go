package einvoice

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/worldiety/einvoice-validator/internal/calc"
	"github.com/worldiety/einvoice-validator/internal/dom"
	"github.com/worldiety/einvoice-validator/internal/report"
	"github.com/worldiety/einvoice-validator/internal/svrl"
	"github.com/worldiety/einvoice-validator/internal/xpath"
	"github.com/worldiety/einvoice-validator/internal/xslt"
	"github.com/worldiety/einvoice-validator/rules"
)

const (
	nsCII           = "urn:un:unece:uncefact:data:standard:CrossIndustryInvoice:100"
	nsRAM           = "urn:un:unece:uncefact:data:standard:ReusableAggregateBusinessInformationEntity:100"
	nsUBLInvoice    = "urn:oasis:names:specification:ubl:schema:xsd:Invoice-2"
	nsUBLCreditNote = "urn:oasis:names:specification:ubl:schema:xsd:CreditNote-2"
	nsCBC           = "urn:oasis:names:specification:ubl:schema:xsd:CommonBasicComponents-2"
	nsZUGFeRD1      = "urn:ferd:CrossIndustryDocument:invoice:1p0"
)

// ruleSet is a set of checks applied to an XML invoice.
type ruleSet struct {
	name        string
	schema      string
	stylesheets []string
	// notices are stylesheets whose findings are information only.
	notices []string
	levels  map[string]report.Severity
}

// The CEN EN 16931 and XRechnung rules for CII of the KoSIT configuration.
// Mustang ships the same CEN release.
var (
	cenCII       = "kosit/resources/cii/16b/xsl/EN16931-CII-validation.xsl"
	xrechnungCII = "kosit/resources/xrechnung/" + rules.XRechnung + "/xsl/XRechnung-CII-validation.xsl"
)

// facturXRuleSets are the rules Mustang applies to the Factur-X profiles:
// the schema and Schematron of the profile, for BASIC and EN 16931 also
// the CEN rules and, as notices, the XRechnung rules.
var facturXRuleSets = map[Profile]ruleSet{
	ProfileMinimum:  facturX("MINIMUM", "MINIMUM", "MINIMUM", false),
	ProfileBasicWL:  facturX("BASIC WL", "BASIC-WL", "BASICWL", false),
	ProfileBasic:    facturX("BASIC", "BASIC", "BASIC", true),
	ProfileEN16931:  facturX("EN 16931", "EN16931", "EN16931", true),
	ProfileExtended: facturX("EXTENDED", "EXTENDED", "EXTENDED", false),
}

func facturX(name, dir, file string, cen bool) ruleSet {
	rs := ruleSet{
		name:        "Factur-X " + rules.FacturX + " " + name,
		schema:      "facturx/schema/ZF_250/" + dir + "/FACTUR-X_" + file + ".xsd",
		stylesheets: []string{"facturx/xslt/ZF_250/FACTUR-X_" + dir + ".xslt"},
	}
	if cen {
		rs.stylesheets = append(rs.stylesheets, cenCII)
		rs.notices = []string{xrechnungCII}
	}
	return rs
}

// profileIDs maps specification identifiers (BT-24) to profiles.
var profileIDs = map[string]Profile{
	"urn:factur-x.eu:1p0:minimum":                                           ProfileMinimum,
	"urn:zugferd.de:2p0:minimum":                                            ProfileMinimum,
	"urn:factur-x.eu:1p0:basicwl":                                           ProfileBasicWL,
	"urn:zugferd.de:2p0:basicwl":                                            ProfileBasicWL,
	"urn:cen.eu:en16931:2017#compliant#urn:factur-x.eu:1p0:basic":           ProfileBasic,
	"urn:cen.eu:en16931:2017#compliant#urn:zugferd.de:2p0:basic":            ProfileBasic,
	"urn:cen.eu:en16931:2017":                                               ProfileEN16931,
	"urn:cen.eu:en16931:2017#conformant#urn:factur-x.eu:1p0:extended":       ProfileExtended,
	"urn:cen.eu:en16931:2017#conformant#urn:zugferd.de:2p0:extended":        ProfileExtended,
	"urn:cen.eu:en16931:2017#compliant#urn:xeinkauf.de:kosit:xrechnung_3.0": ProfileXRechnung,
	"urn:cen.eu:en16931:2017#compliant#urn:xeinkauf.de:kosit:xrechnung_3.0#conformant#urn:xeinkauf.de:kosit:extension:xrechnung_3.0": ProfileXRechnungExtension,
	"urn:cen.eu:en16931:2017#compliant#urn:xeinkauf.de:kosit:xrechnung_3.0#compliant#urn:xeinkauf.de:kosit:xrechnung:cvd_0.9":        ProfileXRechnungCVD,
}

// ProfileOf returns the profile of a specification identifier (BT-24).
func ProfileOf(specificationID string) Profile {
	return profileIDs[strings.TrimSpace(specificationID)]
}

var scenarios = sync.OnceValues(func() ([]*scenario, error) {
	return loadScenarios(rules.FS, "kosit/scenarios.xml")
})

type lazySheet struct {
	once  sync.Once
	sheet *xslt.Stylesheet
	err   error
}

var sheets sync.Map // path -> *lazySheet

func stylesheet(path string) (*xslt.Stylesheet, error) {
	v, _ := sheets.LoadOrStore(path, &lazySheet{})
	l := v.(*lazySheet)
	l.once.Do(func() { l.sheet, l.err = xslt.Load(rules.FS, path) })
	return l.sheet, l.err
}

// validateXML validates an invoice XML; embedded marks the XML of a PDF.
func (v *Validator) validateXML(ctx context.Context, data []byte, r *Report, embedded bool) error {
	doc, err := dom.Parse(data, dom.ParseOptions{MaxDepth: v.opts.MaxDepth})
	if err != nil {
		f := Finding{Source: report.SourceXML, Severity: report.Error, RuleID: "XML-WELLFORMED", Message: "the document is not well-formed XML: " + err.Error()}
		var se *dom.SyntaxError
		var le *dom.LimitError
		switch {
		case errors.As(err, &se):
			f.Line, f.Column, f.Message = se.Line, se.Column, "the document is not well-formed XML: "+se.Msg
		case errors.As(err, &le):
			f.RuleID, f.Line, f.Column, f.Message = "XML-LIMIT", le.Line, le.Column, "the document exceeds a limit: "+le.Msg
		case errors.Is(err, dom.ErrUnsupported):
			f.RuleID = "XML-UNSUPPORTED"
			f.Message = "the document uses an unsupported XML feature: " + err.Error()
		}
		r.add(f)
		return nil
	}
	root := doc.DocumentElement()
	switch {
	case root.NamespaceURI() == nsCII && root.LocalName() == "CrossIndustryInvoice":
		r.Syntax = SyntaxCII
		r.SpecificationID = ciiSpecificationID(root)
	case root.NamespaceURI() == nsUBLInvoice && root.LocalName() == "Invoice":
		r.Syntax = SyntaxUBLInvoice
		r.SpecificationID = ublSpecificationID(root)
	case root.NamespaceURI() == nsUBLCreditNote && root.LocalName() == "CreditNote":
		r.Syntax = SyntaxUBLCreditNote
		r.SpecificationID = ublSpecificationID(root)
	case root.NamespaceURI() == nsZUGFeRD1:
		r.add(Finding{Source: report.SourceXML, Severity: report.Error, RuleID: "XML-SYNTAX", Message: "ZUGFeRD 1.0 (CrossIndustryDocument) is not supported"})
		return nil
	default:
		r.add(Finding{Source: report.SourceXML, Severity: report.Error, RuleID: "XML-SYNTAX",
			Message: fmt.Sprintf("the root element {%s}%s is neither a CII CrossIndustryInvoice nor a UBL Invoice or CreditNote", root.NamespaceURI(), root.LocalName())})
		return nil
	}
	r.Profile = ProfileOf(r.SpecificationID)

	rs, err := v.selectRuleSet(doc, r, embedded)
	if err != nil {
		return err
	}
	if rs == nil {
		return nil
	}
	r.RuleSet = rs.name
	if err := ctx.Err(); err != nil {
		return err
	}
	if rs.schema != "" {
		findings, err := validateSchema(rs.schema, doc)
		if err != nil {
			return err
		}
		r.Findings = append(r.Findings, findings...)
	}
	for _, path := range rs.stylesheets {
		if err := v.runStylesheet(ctx, doc, path, rs, false, r); err != nil {
			return err
		}
	}
	for _, path := range rs.notices {
		if err := v.runStylesheet(ctx, doc, path, rs, true, r); err != nil {
			return err
		}
	}
	if !v.opts.SkipCalculation {
		r.Findings = append(r.Findings, calc.Check(doc)...)
	}
	return nil
}

// runStylesheet applies a compiled Schematron and adds its failed
// assertions; notice turns them into information, as Mustang reports the
// XRechnung rules for other profiles. A finding that an earlier stylesheet
// already reported for the same rule and location is not repeated.
func (v *Validator) runStylesheet(ctx context.Context, doc *dom.Node, path string, rs *ruleSet, notice bool, r *Report) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	earlier := r.Findings[:len(r.Findings):len(r.Findings)]
	ss, err := stylesheet(path)
	if err != nil {
		return fmt.Errorf("einvoice: rule set %s: %w", path, err)
	}
	out, err := ss.Transform(doc, xslt.Options{Now: v.opts.Now})
	if err != nil {
		// the rules raised a dynamic error: the document cannot be assessed
		f := Finding{Source: report.SourceSchematron, Severity: report.Error, RuleID: "SCHEMATRON-ERROR",
			Message: "the business rules cannot be evaluated on this document: " + err.Error()}
		var xe *xpath.Error
		if errors.As(err, &xe) {
			f.RuleID = "SCHEMATRON-" + xe.Code
		}
		r.add(f)
		return nil
	}
	for _, a := range svrl.Assertions(out) {
		f := Finding{
			Source:   report.SourceSchematron,
			Severity: flagSeverity(a.Flag),
			RuleID:   a.ID,
			Message:  a.Text,
			Location: a.Location,
			Test:     a.Test,
		}
		if lvl, ok := rs.levels[a.ID]; ok {
			f.Severity = lvl
		}
		if notice {
			f.Severity = report.Information
		}
		if slices.ContainsFunc(earlier, func(g Finding) bool {
			return g.Source == f.Source && g.RuleID == f.RuleID && g.Location == f.Location && g.Severity >= f.Severity
		}) {
			continue
		}
		if n := resolveLocation(doc, a.Location); n != nil {
			f.Line, f.Column = n.Line(), n.Column()
		}
		r.add(f)
	}
	return nil
}

func flagSeverity(flag string) report.Severity {
	switch strings.ToLower(strings.TrimSpace(flag)) {
	case "warning", "warn":
		return report.Warning
	case "information", "info":
		return report.Information
	}
	return report.Error
}

// selectRuleSet chooses the rules for a document: the Factur-X rules of
// its profile for the XML of a PDF (as Mustang does), else the KoSIT
// scenario, else the Factur-X rules.
func (v *Validator) selectRuleSet(doc *dom.Node, r *Report, embedded bool) (*ruleSet, error) {
	if embedded && r.Syntax == SyntaxCII {
		if rs, ok := facturXRuleSets[r.Profile]; ok {
			return &rs, nil
		}
	}
	scs, err := scenarios()
	if err != nil {
		return nil, fmt.Errorf("einvoice: KoSIT scenarios: %w", err)
	}
	sc, err := selectScenario(scs, doc)
	if err != nil {
		r.add(Finding{Source: report.SourceXML, Severity: report.Error, RuleID: "SCENARIO", Message: "no validation scenario can be selected: " + err.Error()})
		return nil, nil
	}
	if sc != nil {
		return &ruleSet{name: sc.name, schema: sc.schema, stylesheets: sc.stylesheets, levels: sc.levels}, nil
	}
	if r.Syntax == SyntaxCII {
		if rs, ok := facturXRuleSets[r.Profile]; ok {
			return &rs, nil
		}
	}
	r.add(Finding{Source: report.SourceXML, Severity: report.Error, RuleID: "SCENARIO",
		Message: fmt.Sprintf("no validation scenario for the specification identifier (BT-24) %q", r.SpecificationID)})
	return nil, nil
}

func childNS(n *dom.Node, ns, local string) *dom.Node {
	if n == nil {
		return nil
	}
	for c := range n.ChildElements() {
		if c.NamespaceURI() == ns && c.LocalName() == local {
			return c
		}
	}
	return nil
}

func ciiSpecificationID(root *dom.Node) string {
	ctx := childNS(root, nsCII, "ExchangedDocumentContext")
	g := childNS(ctx, nsRAM, "GuidelineSpecifiedDocumentContextParameter")
	id := childNS(g, nsRAM, "ID")
	if id == nil {
		return ""
	}
	return strings.TrimSpace(id.StringValue())
}

func ublSpecificationID(root *dom.Node) string {
	if id := childNS(root, nsCBC, "CustomizationID"); id != nil {
		return strings.TrimSpace(id.StringValue())
	}
	return ""
}

// resolveLocation finds the node an SVRL location points to. It understands
// the paths of the ISO Schematron skeleton
// (/*:a[namespace-uri()='…'][1]/@*[local-name()='b' and namespace-uri()=”]),
// SchXslt (/Q{…}a[1]/@Q{}b) and simple prefixed paths (/rsm:a[1]/ram:b[2]).
func resolveLocation(doc *dom.Node, loc string) *dom.Node {
	if !strings.HasPrefix(loc, "/") {
		return nil
	}
	cur := doc
	for _, seg := range splitLocation(loc[1:]) {
		if cur == nil {
			return nil
		}
		cur = locateStep(cur, seg)
	}
	if cur == doc {
		return nil
	}
	return cur
}

// splitLocation splits at slashes outside brackets, braces and quotes.
func splitLocation(s string) []string {
	var res []string
	depth := 0
	var quote byte
	start := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		case c == '[' || c == '{':
			depth++
		case c == ']' || c == '}':
			depth--
		case c == '/' && depth == 0:
			res = append(res, s[start:i])
			start = i + 1
		}
	}
	return append(res, s[start:])
}

func locateStep(cur *dom.Node, seg string) *dom.Node {
	attr := strings.HasPrefix(seg, "@")
	seg = strings.TrimPrefix(seg, "@")
	var ns, local string
	hasNS := false
	index := 1
	switch {
	case strings.HasPrefix(seg, "Q{"):
		end := strings.IndexByte(seg, '}')
		if end < 0 {
			return nil
		}
		ns, hasNS = seg[2:end], true
		rest := seg[end+1:]
		local, rest, _ = strings.Cut(rest, "[")
		if rest != "" {
			fmt.Sscanf(rest, "%d]", &index)
		}
	case strings.HasPrefix(seg, "*:") || strings.HasPrefix(seg, "*["):
		rest := strings.TrimPrefix(seg, "*")
		rest = strings.TrimPrefix(rest, ":")
		local, rest, _ = strings.Cut(rest, "[")
		for rest != "" {
			pred, after, _ := strings.Cut(rest, "]")
			switch {
			case strings.HasPrefix(pred, "namespace-uri()='"):
				ns, hasNS = strings.TrimSuffix(strings.TrimPrefix(pred, "namespace-uri()='"), "'"), true
			case strings.HasPrefix(pred, "local-name()='"):
				// @*[local-name()='x' and namespace-uri()='y']
				l, r, _ := strings.Cut(strings.TrimPrefix(pred, "local-name()='"), "'")
				local = l
				if i := strings.Index(r, "namespace-uri()='"); i >= 0 {
					ns, hasNS = strings.TrimSuffix(r[i+len("namespace-uri()='"):], "'"), true
				}
			default:
				fmt.Sscanf(pred, "%d", &index)
			}
			rest = strings.TrimPrefix(after, "[")
		}
	default:
		name, rest, _ := strings.Cut(seg, "[")
		if prefix, l, ok := strings.Cut(name, ":"); ok {
			local = l
			if uri, found := cur.LookupNamespace(prefix); found && cur.Kind() == dom.ElementNode {
				ns, hasNS = uri, true
			} else if de := cur.DocumentElement(); de != nil {
				if uri, found := de.LookupNamespace(prefix); found {
					ns, hasNS = uri, true
				}
			}
		} else {
			local = name
		}
		if rest != "" {
			fmt.Sscanf(rest, "%d]", &index)
		}
	}
	if attr {
		for _, a := range cur.Attributes() {
			if a.LocalName() == local && (!hasNS || a.NamespaceURI() == ns) {
				return a
			}
		}
		return nil
	}
	n := 0
	for c := range cur.ChildElements() {
		if c.LocalName() == local && (!hasNS || c.NamespaceURI() == ns) {
			n++
			if n == index {
				return c
			}
		}
	}
	return nil
}
