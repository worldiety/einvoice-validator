package einvoice

import (
	"fmt"
	"io/fs"
	"path"
	"strings"

	"github.com/worldiety/einvoice-validator/internal/dom"
	"github.com/worldiety/einvoice-validator/internal/report"
	"github.com/worldiety/einvoice-validator/internal/xpath"
)

const scenariosNamespace = "http://www.xoev.de/de/validator/framework/1/scenarios"

// scenario is a validation scenario of the KoSIT validator configuration.
type scenario struct {
	name        string
	match       *xpath.Expr
	schema      string   // path within the rules file system
	stylesheets []string // paths within the rules file system
	levels      map[string]report.Severity
}

// loadScenarios reads the scenarios.xml of a KoSIT validator configuration.
func loadScenarios(fsys fs.FS, file string) ([]*scenario, error) {
	data, err := fs.ReadFile(fsys, file)
	if err != nil {
		return nil, err
	}
	doc, err := dom.Parse(data, dom.ParseOptions{})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	dir := path.Dir(file)
	root := doc.DocumentElement()
	child := func(n *dom.Node, local string) *dom.Node {
		for c := range n.ChildElements() {
			if c.NamespaceURI() == scenariosNamespace && c.LocalName() == local {
				return c
			}
		}
		return nil
	}
	location := func(n *dom.Node) string {
		if n == nil {
			return ""
		}
		if r := child(n, "resource"); r != nil {
			if l := child(r, "location"); l != nil {
				return path.Join(dir, strings.TrimSpace(l.StringValue()))
			}
		}
		return ""
	}
	var res []*scenario
	for s := range root.ChildElements() {
		if s.NamespaceURI() != scenariosNamespace || s.LocalName() != "scenario" {
			continue
		}
		sc := &scenario{levels: map[string]report.Severity{}}
		ns := map[string]string{}
		for c := range s.ChildElements() {
			if c.NamespaceURI() != scenariosNamespace {
				continue
			}
			switch c.LocalName() {
			case "name":
				sc.name = strings.TrimSpace(c.StringValue())
			case "namespace":
				ns[c.AttrValue("", "prefix")] = strings.TrimSpace(c.StringValue())
			case "validateWithXmlSchema":
				sc.schema = location(c)
			case "validateWithSchematron":
				sc.stylesheets = append(sc.stylesheets, location(c))
			case "createReport":
				for cl := range c.ChildElements() {
					if cl.LocalName() != "customLevel" {
						continue
					}
					var sev report.Severity
					switch cl.AttrValue("", "level") {
					case "error":
						sev = report.Error
					case "warning":
						sev = report.Warning
					case "information":
						sev = report.Information
					default:
						return nil, fmt.Errorf("%s: scenario %s: unknown custom level %q", file, sc.name, cl.AttrValue("", "level"))
					}
					for id := range strings.FieldsSeq(cl.StringValue()) {
						sc.levels[id] = sev
					}
				}
			}
		}
		m := child(s, "match")
		if m == nil {
			return nil, fmt.Errorf("%s: scenario %s without match", file, sc.name)
		}
		sc.match, err = xpath.Compile(m.StringValue(), &xpath.StaticContext{Namespaces: ns})
		if err != nil {
			return nil, fmt.Errorf("%s: scenario %s: %w", file, sc.name, err)
		}
		res = append(res, sc)
	}
	if len(res) == 0 {
		return nil, fmt.Errorf("%s: no scenarios", file)
	}
	return res, nil
}

// selectScenario returns the first scenario whose match expression is true
// for the document.
func selectScenario(scenarios []*scenario, doc *dom.Node) (*scenario, error) {
	for _, s := range scenarios {
		ok, err := s.match.EvalBool(xpath.NewContext(doc, nil))
		if err != nil {
			return nil, fmt.Errorf("scenario %s: %w", s.name, err)
		}
		if ok {
			return s, nil
		}
	}
	return nil, nil
}
