package xslt_test

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/worldiety/einvoice-validator/internal/dom"
	"github.com/worldiety/einvoice-validator/internal/svrl"
	"github.com/worldiety/einvoice-validator/internal/xpath"
	"github.com/worldiety/einvoice-validator/internal/xslt"
)

// TestSaxonOracle runs the CEN EN 16931 stylesheets on the corpus of the
// einvoice-validator reference project and compares every report with the
// report of Saxon-HE 12.10 recorded there. Set EINVOICE_REF_CORPUS to a
// checkout of https://github.com/einvoice-validator/einvoice-validator.
func TestSaxonOracle(t *testing.T) {
	ref := os.Getenv("EINVOICE_REF_CORPUS")
	if ref == "" {
		t.Skip("EINVOICE_REF_CORPUS not set")
	}
	sets := []struct {
		name, stylesheet, corpus string
	}{
		{"cii", "artefacts/cen-en16931-cii-1.3.17/cii/xslt/EN16931-CII-validation.xslt", "corpus/cen-en16931-cii-1.3.17"},
		{"ubl", "artefacts/cen-en16931-ubl-1.3.17/ubl/xslt/EN16931-UBL-validation.xslt", "corpus/cen-en16931-ubl-1.3.17"},
	}
	fsys := os.DirFS(ref)
	for _, set := range sets {
		t.Run(set.name, func(t *testing.T) {
			ss, err := xslt.Load(fsys, set.stylesheet)
			if err != nil {
				t.Fatal(err)
			}
			var cases [][2]string
			for _, tsv := range []string{"cases.tsv", "mutations.tsv"} {
				f, err := os.Open(filepath.Join(ref, set.corpus, tsv))
				if err != nil {
					t.Fatal(err)
				}
				sc := bufio.NewScanner(f)
				sc.Buffer(nil, 1<<20)
				first := true
				for sc.Scan() {
					if first {
						first = false
						continue
					}
					cols := strings.Split(sc.Text(), "\t")
					cases = append(cases, [2]string{cols[0], cols[1]})
				}
				f.Close()
			}
			pass, fail := 0, 0
			for _, c := range cases {
				ok := runCase(t, ss, ref, set.corpus, c[0], c[1])
				if ok {
					pass++
				} else {
					fail++
				}
			}
			t.Logf("%s: %d identical, %d different", set.name, pass, fail)
		})
	}
}

func runCase(t *testing.T, ss *xslt.Stylesheet, ref, corpus, id, input string) bool {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(ref, input))
	if err != nil {
		t.Errorf("%s: %v", id, err)
		return false
	}
	goldenBase := filepath.Join(ref, corpus, "golden", id)
	wantSVRL, errSVRL := os.ReadFile(goldenBase + ".svrl.txt")
	wantErr, _ := os.ReadFile(goldenBase + ".error.txt")
	doc, err := dom.Parse(data, dom.ParseOptions{MaxDepth: 100_000})
	if err != nil {
		t.Errorf("%s: parse: %v", id, err)
		return false
	}
	out, err := ss.Transform(doc, xslt.Options{Now: time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)})
	if err != nil {
		if len(wantErr) > 0 {
			code := strings.TrimPrefix(strings.SplitN(string(wantErr), "\n", 2)[0], "error ")
			var xe *xpath.Error
			if errors.As(err, &xe) && xe.Code == code {
				return true
			}
			var se *xslt.Error
			if errors.As(err, &se) && se.Code == code {
				return true
			}
			t.Errorf("%s: error %v, want %s", id, err, code)
			return false
		}
		t.Errorf("%s: unexpected error %v", id, err)
		return false
	}
	if errSVRL != nil {
		t.Errorf("%s: no error, want %s", id, strings.SplitN(string(wantErr), "\n", 2)[0])
		return false
	}
	got, err := svrl.Canonical(out, "")
	if err != nil {
		t.Errorf("%s: canonical: %v", id, err)
		return false
	}
	if got != string(wantSVRL) {
		t.Errorf("%s: report differs:\n%s", id, diff(string(wantSVRL), got))
		return false
	}
	return true
}

func diff(want, got string) string {
	wl := strings.Split(want, "\n")
	gl := strings.Split(got, "\n")
	for i := range max(len(wl), len(gl)) {
		var w, g string
		if i < len(wl) {
			w = wl[i]
		}
		if i < len(gl) {
			g = gl[i]
		}
		if w != g {
			return fmt.Sprintf("line %d:\n want: %s\n  got: %s", i+1, w, g)
		}
	}
	return ""
}
