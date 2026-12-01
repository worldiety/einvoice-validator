// Package svrl reads Schematron Validation Report Language (SVRL) results:
// it extracts the failed assertions and successful reports, and writes the
// canonical, line-oriented form used to compare reports of two engines.
package svrl

import (
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/worldiety/einvoice-validator/internal/dom"
)

// Namespace is the SVRL namespace.
const Namespace = "http://purl.oclc.org/dsdl/svrl"

// Assertion is a failed assertion or a successful report.
type Assertion struct {
	// Report is true for svrl:successful-report, false for
	// svrl:failed-assert.
	Report   bool
	ID       string
	Flag     string
	Role     string
	Location string
	Test     string
	Text     string
}

// Assertions returns the failed assertions and successful reports of an
// SVRL document in document order.
func Assertions(doc *dom.Node) []Assertion {
	var res []Assertion
	for n := range doc.Descendants() {
		if n.Kind() != dom.ElementNode || n.NamespaceURI() != Namespace {
			continue
		}
		var report bool
		switch n.LocalName() {
		case "failed-assert":
		case "successful-report":
			report = true
		default:
			continue
		}
		a := Assertion{
			Report:   report,
			ID:       n.AttrValue("", "id"),
			Flag:     n.AttrValue("", "flag"),
			Role:     n.AttrValue("", "role"),
			Location: n.AttrValue("", "location"),
			Test:     n.AttrValue("", "test"),
		}
		for c := range n.ChildElements() {
			if c.NamespaceURI() == Namespace && c.LocalName() == "text" {
				a.Text = normalize(c.StringValue())
				break
			}
		}
		res = append(res, a)
	}
	return res
}

func normalize(s string) string {
	return strings.Join(strings.FieldsFunc(s, func(r rune) bool {
		return r == ' ' || r == '\t' || r == '\n' || r == '\r'
	}), " ")
}

func quote(s string) string {
	var sb strings.Builder
	sb.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '\\':
			sb.WriteString(`\\`)
		case r == '"':
			sb.WriteString(`\"`)
		case r == '\n':
			sb.WriteString(`\n`)
		case r == '\r':
			sb.WriteString(`\r`)
		case r == '\t':
			sb.WriteString(`\t`)
		case r == ' ':
			sb.WriteByte(' ')
		case unicode.IsControl(r) || unicode.IsSpace(r) || (r >= 0x200B && r <= 0x200F) || r == 0x2060 || r == 0xFEFF || r == 0xAD:
			fmt.Fprintf(&sb, `\u{%x}`, r)
		default:
			sb.WriteRune(r)
		}
	}
	sb.WriteByte('"')
	return sb.String()
}

const dctNamespace = "http://purl.org/dc/terms/"

// Canonical writes the canonical form of an SVRL report (versions 1 and 2
// of the format used by the einvoice-validator reference corpus). docURI is
// the URI of the validated document, written as {document} in
// active-pattern/@documents.
func Canonical(doc *dom.Node, docURI string) (string, error) {
	root := doc
	if doc.Kind() == dom.DocumentNode {
		root = doc.DocumentElement()
	}
	if root == nil || root.NamespaceURI() != Namespace || root.LocalName() != "schematron-output" {
		return "", fmt.Errorf("svrl: no schematron-output element")
	}
	version := 1
	for c := range root.ChildElements() {
		if c.NamespaceURI() == Namespace && c.LocalName() == "metadata" {
			version = 2
		}
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "svrl-canonical %d\n", version)
	var write func(n *dom.Node, level int) error
	attrs := func(n *dom.Node) string {
		type kv struct{ k, v string }
		var list []kv
		for _, a := range n.Attributes() {
			name := a.LocalName()
			switch a.NamespaceURI() {
			case "":
			case dom.XMLNamespace:
				name = "xml:" + name
			default:
				name = "{" + a.NamespaceURI() + "}" + name
			}
			v := a.Value()
			if n.LocalName() == "active-pattern" && a.LocalName() == "documents" && v != "" && v == docURI {
				v = "{document}"
			}
			list = append(list, kv{name, v})
		}
		slices.SortFunc(list, func(a, b kv) int { return strings.Compare(a.k, b.k) })
		var s strings.Builder
		for _, x := range list {
			s.WriteString(" " + x.k + "=" + quote(x.v))
		}
		return s.String()
	}
	writeMeta := func(n *dom.Node, level int) error {
		var rec func(e *dom.Node, level int) error
		rec = func(e *dom.Node, level int) error {
			hasElem := e.FirstChildElement() != nil
			line := strings.Repeat("  ", level) + "{" + e.NamespaceURI() + "}" + e.LocalName() + attrs(e)
			if !hasElem {
				text := normalize(e.StringValue())
				if e.NamespaceURI() == dctNamespace && e.LocalName() == "created" && e.Parent() == n {
					text = "{run-time}"
				}
				line += " " + quote(text)
			}
			sb.WriteString(line + "\n")
			for c := range e.ChildElements() {
				if err := rec(c, level+1); err != nil {
					return err
				}
			}
			return nil
		}
		sb.WriteString(strings.Repeat("  ", level) + "metadata" + attrs(n) + "\n")
		for c := range n.ChildElements() {
			if err := rec(c, level+1); err != nil {
				return err
			}
		}
		return nil
	}
	write = func(n *dom.Node, level int) error {
		switch n.Kind() {
		case dom.CommentNode:
			sb.WriteString(strings.Repeat("  ", level) + "comment " + quote(normalize(n.Value())) + "\n")
			return nil
		case dom.TextNode:
			if normalize(n.Value()) != "" {
				return fmt.Errorf("svrl: text %q directly inside a container", n.Value())
			}
			return nil
		case dom.ProcessingInstructionNode:
			return fmt.Errorf("svrl: processing instruction in report")
		case dom.ElementNode:
		default:
			return nil
		}
		if n.NamespaceURI() != Namespace {
			return fmt.Errorf("svrl: element %s outside the SVRL namespace", n.Name())
		}
		if n.LocalName() == "metadata" {
			return writeMeta(n, level)
		}
		line := strings.Repeat("  ", level) + n.LocalName() + attrs(n)
		switch n.LocalName() {
		case "text", "diagnostic-reference", "property-reference":
			for c := range n.ChildElements() {
				return fmt.Errorf("svrl: markup %s inside %s", c.Name(), n.LocalName())
			}
			sb.WriteString(line + " " + quote(normalize(n.StringValue())) + "\n")
			return nil
		}
		sb.WriteString(line + "\n")
		childLevel := level + 1
		if n == root {
			childLevel = 0
		}
		for _, c := range n.Children() {
			if err := write(c, childLevel); err != nil {
				return err
			}
		}
		return nil
	}
	if err := write(root, 0); err != nil {
		return "", err
	}
	return sb.String(), nil
}
