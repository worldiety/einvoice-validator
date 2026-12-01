package xslt_test

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/worldiety/einvoice-validator/internal/dom"
	"github.com/worldiety/einvoice-validator/internal/svrl"
	"github.com/worldiety/einvoice-validator/internal/xslt"
	"github.com/worldiety/einvoice-validator/rules"
)

// TestSchXsltCrossCheck compares the failed assertions of the KoSIT
// compilation (SchXslt, CEN 1.3.16) with those of the CEN compilation (ISO
// skeleton, CEN 1.3.17, checked against Saxon-HE by TestSaxonOracle) on the
// reference corpus. Rule ids whose definition changed between the releases
// are listed and ignored.
func TestSchXsltCrossCheck(t *testing.T) {
	ref := os.Getenv("EINVOICE_REF_CORPUS")
	if ref == "" {
		t.Skip("EINVOICE_REF_CORPUS not set")
	}
	sets := []struct{ name, cen, kosit, corpus string }{
		{"cii", "artefacts/cen-en16931-cii-1.3.17/cii/xslt/EN16931-CII-validation.xslt", "kosit/resources/cii/16b/xsl/EN16931-CII-validation.xsl", "corpus/cen-en16931-cii-1.3.17"},
		{"ubl", "artefacts/cen-en16931-ubl-1.3.17/ubl/xslt/EN16931-UBL-validation.xslt", "kosit/resources/ubl/2.1/xsl/EN16931-UBL-validation.xsl", "corpus/cen-en16931-ubl-1.3.17"},
	}
	for _, set := range sets {
		t.Run(set.name, func(t *testing.T) {
			cen, err := xslt.Load(os.DirFS(ref), set.cen)
			if err != nil {
				t.Fatal(err)
			}
			kosit, err := xslt.Load(rules.FS, set.kosit)
			if err != nil {
				t.Fatal(err)
			}
			var inputs []string
			for _, tsv := range []string{"cases.tsv", "mutations.tsv"} {
				f, _ := os.Open(filepath.Join(ref, set.corpus, tsv))
				sc := bufio.NewScanner(f)
				sc.Buffer(nil, 1<<20)
				sc.Scan()
				for sc.Scan() {
					inputs = append(inputs, strings.Split(sc.Text(), "\t")[1])
				}
				f.Close()
			}
			diffIDs := map[string]int{}
			same, differ, bothErr := 0, 0, 0
			for _, in := range inputs {
				data, _ := os.ReadFile(filepath.Join(ref, in))
				doc, err := dom.Parse(data, dom.ParseOptions{MaxDepth: 100000})
				if err != nil {
					continue
				}
				a, errA := run(cen, doc)
				b, errB := run(kosit, doc)
				if errA != nil || errB != nil {
					if (errA == nil) != (errB == nil) {
						t.Logf("%s: error mismatch: cen=%v kosit=%v", in, errA, errB)
						differ++
					} else {
						bothErr++
					}
					continue
				}
				if slices.Equal(a, b) {
					same++
					continue
				}
				differ++
				for _, x := range symDiff(a, b) {
					diffIDs[x]++
					if !renamed(x) {
						t.Logf("%s: %s", in, x)
					}
				}
			}
			t.Logf("%s: %d same, %d differ, %d both errors; differing ids: %v", set.name, same, differ, bothErr, diffIDs)
		})
	}
}

func run(s *xslt.Stylesheet, doc *dom.Node) ([]string, error) {
	out, err := s.Transform(doc, xslt.Options{})
	if err != nil {
		return nil, err
	}
	var res []string
	for _, a := range svrl.Assertions(out) {
		res = append(res, fmt.Sprintf("%s|%s", a.ID, a.Flag))
	}
	slices.Sort(res)
	return res, nil
}

func symDiff(a, b []string) []string {
	count := map[string]int{}
	for _, x := range a {
		count[x]++
	}
	for _, x := range b {
		count[x]--
	}
	var res []string
	for k, v := range count {
		if v != 0 {
			res = append(res, fmt.Sprintf("%s(%+d)", k, v))
		}
	}
	return res
}

// renamed reports whether a difference concerns the IGIC and IPSI rules,
// renamed from BR-IG/BR-IP (1.3.16) to BR-AF/BR-AG (1.3.17).
func renamed(x string) bool {
	for _, p := range []string{"BR-AF-", "BR-AG-", "BR-IG-", "BR-IP-"} {
		if strings.HasPrefix(x, p) {
			return true
		}
	}
	return false
}
