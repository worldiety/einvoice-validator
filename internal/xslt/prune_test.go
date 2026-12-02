package xslt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/worldiety/einvoice-validator/internal/dom"
	"github.com/worldiety/einvoice-validator/internal/svrl"
	"github.com/worldiety/einvoice-validator/rules"
)

// serialize writes elements, attributes and text of a result tree.
func serialize(n *dom.Node) string {
	var sb strings.Builder
	var write func(n *dom.Node)
	write = func(n *dom.Node) {
		switch n.Kind() {
		case dom.TextNode:
			sb.WriteString(n.StringValue())
			return
		case dom.ElementNode:
			sb.WriteString("<" + n.LocalName())
			for _, a := range n.Attributes() {
				sb.WriteString(" " + a.LocalName() + `="` + a.StringValue() + `"`)
			}
			if len(n.Children()) == 0 {
				sb.WriteString("/>")
				return
			}
			sb.WriteString(">")
		}
		for _, c := range n.Children() {
			write(c)
		}
		if n.Kind() == dom.ElementNode {
			sb.WriteString("</" + n.LocalName() + ">")
		}
	}
	write(n)
	return sb.String()
}

// transformBoth returns the canonical reports of s for doc with and
// without pruning.
func transformBoth(t *testing.T, s *Stylesheet, doc *dom.Node) (pruned, full string) {
	t.Helper()
	run := func() string {
		out, err := s.Transform(doc, Options{})
		if err != nil {
			return "error: " + err.Error()
		}
		c, err := svrl.Canonical(out, "")
		if err != nil {
			return "error: " + err.Error()
		}
		return c
	}
	pruned = run()
	saved := map[*mode]*pruning{}
	for _, m := range s.modes {
		saved[m] = m.prune
		m.prune = nil
	}
	defer func() {
		for m, p := range saved {
			m.prune = p
		}
	}()
	return pruned, run()
}

// TestPruneEmbeddedRules compares the reports of the embedded Schematron
// stylesheets with and without pruning on the CII documents of the
// XRechnung test suite.
func TestPruneEmbeddedRules(t *testing.T) {
	if testing.Short() {
		t.Skip("short mode")
	}
	sheets := []string{
		"facturx/xslt/ZF_250/FACTUR-X_MINIMUM.xslt",
		"facturx/xslt/ZF_250/FACTUR-X_BASIC-WL.xslt",
		"facturx/xslt/ZF_250/FACTUR-X_BASIC.xslt",
		"facturx/xslt/ZF_250/FACTUR-X_EN16931.xslt",
		"facturx/xslt/ZF_250/FACTUR-X_EXTENDED.xslt",
		"kosit/resources/cii/16b/xsl/EN16931-CII-validation.xsl",
		"kosit/resources/xrechnung/3.0.2/xsl/XRechnung-CII-validation.xsl",
	}
	files, err := filepath.Glob("../../testdata/xrechnung-testsuite/instances/*/*uncefact*.xml")
	if err != nil || len(files) < 30 {
		t.Fatalf("test suite: %d files, %v", len(files), err)
	}
	var docs []*dom.Node
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		doc, err := dom.Parse(data, dom.ParseOptions{})
		if err != nil {
			t.Fatal(err)
		}
		docs = append(docs, doc)
	}
	for _, p := range sheets {
		s, err := Load(rules.FS, p)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, m := range s.modes {
			if m.prune != nil {
				n++
			}
		}
		if strings.Contains(p, "FACTUR-X") && n < 5 {
			t.Errorf("%s: %d prunable modes", p, n)
		}
		for i, doc := range docs {
			pruned, full := transformBoth(t, s, doc)
			if pruned != full {
				t.Errorf("%s on %s: pruned report differs:\n%s\nwithout pruning:\n%s", p, files[i], pruned, full)
			}
		}
	}
}

const pruneSheet = `<xsl:stylesheet version="2.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform">
  <xsl:template match="/">
    <out>
      <a><xsl:apply-templates mode="A" select="/"/></a>
      <b><xsl:apply-templates mode="B" select="/"/></b>
      <c><xsl:apply-templates mode="C" select="/"/></c>
      <d><xsl:apply-templates/></d>
    </out>
  </xsl:template>

  <!-- prunable: silent text and attribute rules -->
  <xsl:template match="/r/x/y" mode="A"><hit name="{name()}"/><xsl:apply-templates mode="A" select="@*|*"/></xsl:template>
  <xsl:template match="z/@k" mode="A"><attr value="{.}"/></xsl:template>
  <xsl:template match="text()" mode="A" priority="-1"/>
  <xsl:template match="@*|node()" mode="A" priority="-2"><xsl:apply-templates mode="A" select="@*|*"/></xsl:template>

  <!-- not prunable: the built-in rule copies text -->
  <xsl:template match="y" mode="B"><hit/></xsl:template>

  <!-- not prunable: a rule matches any element -->
  <xsl:template match="*[@k]" mode="C"><hit/><xsl:apply-templates mode="C"/></xsl:template>
  <xsl:template match="text()" mode="C"/>

  <!-- the default mode only matches the document node -->
  <xsl:template match="text()" priority="-1"/>
</xsl:stylesheet>`

const pruneDoc = `<r><x><y>1</y><w><y>2</y></w></x><v><z k="3">t</z><y>4</y></v><x><y k="5"/></x></r>`

// TestPruneModes checks which modes are prunable and that pruning keeps
// the output.
func TestPruneModes(t *testing.T) {
	s, err := Load(fstest.MapFS{"s.xsl": {Data: []byte(pruneSheet)}}, "s.xsl")
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]bool{"A": true, "B": false, "C": false, "": true} {
		var m *mode
		for k, mm := range s.modes {
			if k == name || strings.HasSuffix(k, "}"+name) {
				m = mm
			}
		}
		if m == nil {
			t.Fatalf("mode %q missing", name)
		}
		if got := m.prune != nil; got != want {
			t.Errorf("mode %q prunable = %v, want %v", name, got, want)
		}
	}
	doc, err := dom.Parse([]byte(pruneDoc), dom.ParseOptions{})
	if err != nil {
		t.Fatal(err)
	}
	want := `<out><a><hit name="y"/><attr value="3"/><hit name="y"/></a><b><hit/><hit/>t<hit/><hit/></b><c><hit/><hit/></c><d/></out>`
	for _, prune := range []bool{true, false} {
		if !prune {
			for _, m := range s.modes {
				m.prune = nil
			}
		}
		out, err := s.Transform(doc, Options{})
		if err != nil {
			t.Fatal(err)
		}
		if got := serialize(out); got != want {
			t.Errorf("pruning %v: output\n%s\nwant\n%s", prune, got, want)
		}
	}
}
