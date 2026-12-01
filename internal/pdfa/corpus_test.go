package pdfa

import (
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/worldiety/einvoice-validator/internal/report"
)

// corpusFileRE matches the file names of the veraPDF corpus, e.g.
// "veraPDF test suite 6-1-2-t01-fail-a.pdf".
var corpusFileRE = regexp.MustCompile(`veraPDF test suite ([0-9-]+)-t(\d+)-(pass|fail)-([a-z]+)\.pdf$`)

// knownCorpusDisagreements lists corpus files where this package knowingly
// disagrees with the expected result, with the reason.
var knownCorpusDisagreements = map[string]string{}

// crossClause lists corpus tests (file name prefix up to the topic) whose
// violation the veraPDF profile reports under a rule of another clause:
// the PDF/A-3b profile has no rule for them in the clause the corpus file
// is filed under.
var crossClause = map[string]struct {
	rules  []string
	reason string
}{
	"6-2-10-t01": {[]string{"6.2.4.3-2", "6.2.4.3-3"}, "a device blending colour space of a transparency group is a use of a device colour space"},
	"6-2-10-t03": {[]string{"6.2.4.3-2", "6.2.4.3-3"}, "a device blending colour space of a transparency group is a use of a device colour space"},
	"6-2-10-t04": {[]string{"6.2.4.3-2", "6.2.4.3-3", "6.2.4.3-4"}, "a device blending colour space of a transparency group is a use of a device colour space; " +
		"in instance i the transparent ExtGState is set in a glyph procedure that is never shown and paints nothing, " +
		"which veraPDF's TransparencyBehaviour does not count as transparency, so the file fails on the DeviceGray text (6.2.4.3-4) only"},
	"6-2-10-t05":  {[]string{"6.2.4.3-2", "6.2.4.3-3"}, "a device blending colour space of a transparency group is a use of a device colour space"},
	"6-2-10-t06":  {[]string{"6.2.4.3-2", "6.2.4.3-3"}, "a device blending colour space of a transparency group is a use of a device colour space"},
	"6-2-10-t07":  {[]string{"6.2.4.3-2", "6.2.4.3-3"}, "a device blending colour space of a transparency group is a use of a device colour space"},
	"6-2-4-4-t01": {[]string{"6.2.4.3-2", "6.2.4.3-3"}, "the device alternate space of a Separation or DeviceN space is a use of a device colour space"},
	"6-2-3-t01":   {[]string{"6.2.4.3-2", "6.2.4.3-3", "6.2.4.3-4"}, "without a GTS_PDFA1 output intent device colours are not allowed"},
	"6-2-2-t02":   {[]string{"6.2.6-1"}, "custom rendering intents are reported by 6.2.6"},
	"6-2-5-t05":   {[]string{"6.2.6-1"}, "custom rendering intents are reported by 6.2.6"},
	"6-2-8-1-t03": {[]string{"6.2.6-1"}, "custom rendering intents are reported by 6.2.6"},
	"6-5-2-t01":   {[]string{"6.4.1-1"}, "additional actions of widget annotations are reported by 6.4.1"},
	"6-2-11-4-1-t02": {[]string{"6.2.11.5-1", "6.2.11.8-1"}, "in instance c the subset TrueType program keeps cmap entries and widths for the glyphs " +
		"it dropped; veraPDF's TrueTypeFontProgram.containsCode only looks at the cmap and GFGlyph counts code 0 as present, " +
		"so the file fails on the widths (6.2.11.5-1) and the .notdef reference (6.2.11.8-1)"},
	"6-6-2-3-2-t01": {[]string{"6.6.2.3.1-1"}, "properties without schema definition are reported by 6.6.2.3.1"},
	"6-6-2-3-3-t03": {[]string{"6.6.2.3.1-2"}, "a value type without fields is a Text type, so structured values do not match"},
}

// TestVeraPDFCorpus compares the implemented rules with the veraPDF test
// corpus (https://github.com/veraPDF/veraPDF-corpus). It runs only if
// VERAPDF_CORPUS points to a checkout. The corpus names files after the
// clause they test, not after the rule number, so agreement is measured
// per clause: a -fail- file must trigger at least one rule of its clause
// and a -pass- file must not trigger any rule of its clause. Fail files of
// clauses with unimplemented rules that trigger nothing are counted as
// not covered.
func TestVeraPDFCorpus(t *testing.T) {
	dir := os.Getenv("VERAPDF_CORPUS")
	if dir == "" {
		t.Skip("set VERAPDF_CORPUS to a checkout of https://github.com/veraPDF/veraPDF-corpus")
	}
	verbose := os.Getenv("VERAPDF_VERBOSE") != ""
	only := os.Getenv("VERAPDF_ONLY")

	profileClauses := map[string][]string{}
	for _, r := range Rules {
		clause := r.ID[:strings.LastIndex(r.ID, "-")]
		profileClauses[clause] = append(profileClauses[clause], r.ID)
	}
	type stat struct {
		failAgree, failCross, failMiss, failUncovered, passAgree, passFalse int
	}
	stats := map[string]*stat{}
	ruleHits := map[string]int{}
	ruleFalse := map[string]int{}
	var problems []string

	for _, set := range []struct {
		sub  string
		part int
	}{{"PDF_A-2b", 2}, {"PDF_A-3b", 3}} {
		root := filepath.Join(dir, set.sub)
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			m := corpusFileRE.FindStringSubmatch(path)
			if m == nil {
				return nil
			}
			clause := strings.ReplaceAll(m[1], "-", ".")
			for profileClauses[clause] == nil && strings.Contains(clause, ".") {
				clause = clause[:strings.LastIndex(clause, ".")]
			}
			rules := profileClauses[clause]
			implemented, complete := 0, true
			for _, id := range rules {
				if coverageOf(id).Status != NotImplemented {
					implemented++
				} else {
					complete = false
				}
			}
			if implemented == 0 {
				return nil
			}
			if only != "" && !strings.Contains(path, only) {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			findings, err := Validate(data, Options{Part: set.part, MaxFindingsPerRule: 1000})
			name := set.sub + "/" + filepath.Base(path)
			var hit []string
			if err != nil {
				problems = append(problems, fmt.Sprintf("%s: %v", name, err))
			}
			var extra []string
			if m[3] == "fail" {
				extra = crossClause[m[1]+"-t"+m[2]].rules
			}
			for _, f := range findings {
				if f.RuleID == "PDFA-INTERNAL" || f.RuleID == "PDFA-LIMIT" {
					problems = append(problems, fmt.Sprintf("%s: %v", name, f))
				}
				if f.Source == report.SourcePDFA && f.Severity == report.Error &&
					(strings.HasPrefix(f.RuleID, clause+"-") || slices.Contains(extra, f.RuleID)) {
					hit = append(hit, f.RuleID)
				}
			}
			hit = slices.Compact(slices.Sorted(slices.Values(hit)))
			st := stats[clause]
			if st == nil {
				st = &stat{}
				stats[clause] = st
			}
			_, known := knownCorpusDisagreements[name]
			own := slices.ContainsFunc(hit, func(id string) bool { return strings.HasPrefix(id, clause+"-") })
			switch m[3] {
			case "fail":
				switch {
				case len(hit) > 0:
					if own {
						st.failAgree++
					} else {
						st.failCross++
					}
					for _, h := range hit {
						ruleHits[h]++
					}
				case complete && !known:
					st.failMiss++
					var others []string
					for _, f := range findings {
						if f.Severity == report.Error {
							others = append(others, f.RuleID)
						}
					}
					problems = append(problems, fmt.Sprintf("%s: expected a finding of clause %s, got none (other errors: %v)", name, clause, slices.Compact(others)))
				default:
					st.failUncovered++
				}
			case "pass":
				if len(hit) == 0 {
					st.passAgree++
				} else {
					st.passFalse++
					for _, h := range hit {
						ruleFalse[h]++
					}
					if !known {
						var msgs []string
						for _, f := range findings {
							if slices.Contains(hit, f.RuleID) {
								msgs = append(msgs, f.String())
							}
						}
						problems = append(problems, fmt.Sprintf("%s: unexpected %v: %s", name, hit, strings.Join(msgs, " | ")))
					}
				}
			}
			if verbose {
				t.Logf("%s: %v", name, hit)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	var total stat
	var lines []string
	for _, clause := range slices.SortedFunc(maps.Keys(stats), compareRuleIDs) {
		s := stats[clause]
		lines = append(lines, fmt.Sprintf("%-12s fail: %3d agree %3d via other clause %3d missed %3d not covered | pass: %3d agree %3d false positive",
			clause, s.failAgree, s.failCross, s.failMiss, s.failUncovered, s.passAgree, s.passFalse))
		total.failAgree += s.failAgree
		total.failCross += s.failCross
		total.failMiss += s.failMiss
		total.failUncovered += s.failUncovered
		total.passAgree += s.passAgree
		total.passFalse += s.passFalse
	}
	t.Logf("per clause:\n%s", strings.Join(lines, "\n"))
	t.Logf("total: fail files %d agree (%d more only via a rule of another clause, see crossClause), %d missed, %d not covered; pass files %d agree, %d false positives",
		total.failAgree, total.failCross, total.failMiss, total.failUncovered, total.passAgree, total.passFalse)
	var ruleLines []string
	for _, id := range ImplementedRules() {
		ruleLines = append(ruleLines, fmt.Sprintf("%-14s triggered by %3d fail files, %3d pass files", id, ruleHits[id], ruleFalse[id]))
	}
	t.Logf("per rule:\n%s", strings.Join(ruleLines, "\n"))
	for _, p := range problems {
		t.Error(p)
	}
}
