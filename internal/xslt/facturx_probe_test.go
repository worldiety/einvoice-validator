package xslt_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/worldiety/einvoice-validator/internal/dom"
	"github.com/worldiety/einvoice-validator/internal/svrl"
	"github.com/worldiety/einvoice-validator/internal/xslt"
	"github.com/worldiety/einvoice-validator/rules"
)

func TestFacturXProbe(t *testing.T) {
	dir := os.Getenv("FX_SAMPLES")
	if dir == "" {
		t.Skip()
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.xml"))
	for _, prof := range []string{"MINIMUM", "BASIC-WL", "BASIC", "EN16931", "EXTENDED"} {
		start := time.Now()
		s, err := xslt.Load(rules.FS, "facturx/xslt/ZF_250/FACTUR-X_"+prof+".xslt")
		if err != nil {
			t.Fatalf("%s: %v", prof, err)
		}
		t.Logf("loaded %s in %v", prof, time.Since(start))
		if prof != "EN16931" {
			continue
		}
		for _, f := range files {
			data, _ := os.ReadFile(f)
			doc, err := dom.Parse(data, dom.ParseOptions{})
			if err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			out, err := s.Transform(doc, xslt.Options{})
			if err != nil {
				t.Errorf("%s: %v", filepath.Base(f), err)
				continue
			}
			n := 0
			for _, a := range svrl.Assertions(out) {
				if !a.Report {
					n++
					t.Logf("%s: %s %s", filepath.Base(f), a.ID, a.Text)
				}
			}
			t.Logf("%s: %d failed asserts in %v", filepath.Base(f), n, time.Since(start))
		}
	}
}
