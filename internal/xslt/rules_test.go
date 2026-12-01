package xslt_test

import (
	"io/fs"
	"path"
	"strings"
	"testing"

	"github.com/worldiety/einvoice-validator/internal/xslt"
	"github.com/worldiety/einvoice-validator/rules"
)

// TestLoadEmbeddedRules loads every stylesheet embedded in the rules
// package: all constructs they use must be supported.
func TestLoadEmbeddedRules(t *testing.T) {
	n := 0
	err := fs.WalkDir(rules.FS, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if ext := path.Ext(p); ext != ".xsl" && ext != ".xslt" || strings.HasSuffix(p, "-report.xsl") {
			return nil
		}
		n++
		if _, err := xslt.Load(rules.FS, p); err != nil {
			t.Errorf("%s: %v", p, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n != 9 {
		t.Errorf("loaded %d stylesheets, want 9", n)
	}
}
