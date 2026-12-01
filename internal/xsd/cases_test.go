package xsd

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/worldiety/einvoice-validator/internal/dom"
	"github.com/worldiety/einvoice-validator/internal/report"
)

// The oracle cases: every document of testdata/corpus and testdata/docs
// against the schema its document element selects (CII documents also
// against every Factur-X profile), and every edit of testdata/cases.tsv.
// testdata/expected.tsv holds the verdict of xmllint for each case,
// testdata/disagreements.tsv the cases where this package differs from it,
// with the reason.

var updateGolden = flag.Bool("update-golden", false, "rewrite testdata/expected.tsv from xmllint")

type oracleCase struct {
	id     string
	schema string // schema key, see schemaByKey
	data   []byte
}

// schemaKeys lists the schema keys with the file xmllint loads.
var schemaFiles = map[string]string{
	"ubl-invoice":    "../../rules/" + UBLInvoicePath,
	"ubl-creditnote": "../../rules/" + UBLCreditNotePath,
	"cii":            "../../rules/" + CIIPath,
	"syn":            "testdata/synthetic/syn.xsd",
}

func init() {
	for _, p := range Profiles {
		path, _ := FacturXPath(p)
		schemaFiles["fx-"+string(p)] = "../../rules/" + path
	}
}

var synSchema = func() func() (*Schema, error) {
	var s *Schema
	var err error
	done := false
	return func() (*Schema, error) {
		if !done {
			s, err = Load(os.DirFS("testdata/synthetic"), "syn.xsd")
			done = true
		}
		return s, err
	}
}()

func schemaByKey(key string) (*Schema, error) {
	switch key {
	case "ubl-invoice":
		return UBLInvoice()
	case "ubl-creditnote":
		return UBLCreditNote()
	case "cii":
		return CII()
	case "syn":
		return synSchema()
	}
	if p, ok := strings.CutPrefix(key, "fx-"); ok {
		return FacturX(Profile(p))
	}
	return nil, fmt.Errorf("unknown schema key %q", key)
}

// autoSchema returns the schema key for a document by its root element.
func autoSchema(data []byte) string {
	switch {
	case strings.Contains(string(data), "CrossIndustryInvoice"):
		return "cii"
	case strings.Contains(string(data), "urn:oasis:names:specification:ubl:schema:xsd:CreditNote-2"):
		return "ubl-creditnote"
	}
	return "ubl-invoice"
}

func unescapeTSV(s string) string {
	if s == `\e` {
		return ""
	}
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			switch s[i+1] {
			case 'n':
				sb.WriteByte('\n')
				i++
				continue
			case 't':
				sb.WriteByte('\t')
				i++
				continue
			case 'r':
				sb.WriteByte('\r')
				i++
				continue
			case '\\':
				sb.WriteByte('\\')
				i++
				continue
			}
		}
		sb.WriteByte(s[i])
	}
	return sb.String()
}

func readTSV(t testing.TB, name string) [][]string {
	f, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var rows [][]string
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		rows = append(rows, strings.Split(line, "\t"))
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return rows
}

// loadCases returns all oracle cases in a stable order.
func loadCases(t testing.TB) []oracleCase {
	var cases []oracleCase
	for _, dir := range []string{"corpus", "docs"} {
		files, err := filepath.Glob(filepath.Join("testdata", dir, "*.xml"))
		if err != nil {
			t.Fatal(err)
		}
		slices.Sort(files)
		for _, f := range files {
			data, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			key := autoSchema(data)
			name := dir + "/" + filepath.Base(f)
			cases = append(cases, oracleCase{name + "@" + key, key, data})
			if key == "cii" {
				for _, p := range Profiles {
					cases = append(cases, oracleCase{name + "@fx-" + string(p), "fx-" + string(p), data})
				}
			}
		}
	}
	cases = append(cases, oracleCase{"synthetic/syn.xml@syn", "syn", must(os.ReadFile("testdata/synthetic/syn.xml"))})
	seen := map[string]bool{}
	for _, row := range readTSV(t, "testdata/cases.tsv") {
		if len(row) < 3 || len(row)%2 == 0 {
			t.Fatalf("cases.tsv: malformed row %q", row)
		}
		id, key, base := row[0], row[1], row[2]
		if seen[id] {
			t.Fatalf("cases.tsv: duplicate id %s", id)
		}
		seen[id] = true
		data, err := os.ReadFile(filepath.Join("testdata", base))
		if err != nil {
			t.Fatalf("cases.tsv %s: %v", id, err)
		}
		// Some upstream documents use CRLF; edits are written with LF.
		text := strings.ReplaceAll(string(data), "\r\n", "\n")
		for i := 3; i+1 < len(row); i += 2 {
			find, repl := unescapeTSV(row[i]), unescapeTSV(row[i+1])
			if n := strings.Count(text, find); n != 1 {
				t.Fatalf("cases.tsv %s: %q occurs %d times in %s", id, find, n, base)
			}
			text = strings.Replace(text, find, repl, 1)
		}
		if key == "auto" {
			key = autoSchema([]byte(text))
		}
		cases = append(cases, oracleCase{"mutation/" + id, key, []byte(text)})
	}
	return cases
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// verdict of this package for a case: valid, invalid or malformed.
func ourVerdict(t testing.TB, c oracleCase) (string, []report.Finding) {
	doc, err := dom.Parse(c.data, dom.ParseOptions{})
	if err != nil {
		return "malformed", nil
	}
	s, err := schemaByKey(c.schema)
	if err != nil {
		t.Fatal(err)
	}
	fs := s.Validate(doc)
	if len(fs) == 0 {
		return "valid", nil
	}
	return "invalid", fs
}

type expectation struct {
	verdict  string
	messages string
}

func readExpected(t testing.TB) map[string]expectation {
	res := map[string]expectation{}
	for _, row := range readTSV(t, "testdata/expected.tsv") {
		e := expectation{verdict: row[1]}
		if len(row) > 2 {
			e.messages = row[2]
		}
		res[row[0]] = e
	}
	return res
}

func readDisagreements(t testing.TB) map[string]string {
	res := map[string]string{}
	for _, row := range readTSV(t, "testdata/disagreements.tsv") {
		if len(row) != 2 {
			t.Fatalf("disagreements.tsv: malformed row %q", row)
		}
		res[row[0]] = row[1]
	}
	return res
}

// TestGolden compares the verdicts of this package with those of xmllint
// recorded in testdata/expected.tsv. A difference must be listed in
// testdata/disagreements.tsv, and every listed difference must occur.
func TestGolden(t *testing.T) {
	cases := loadCases(t)
	expected := readExpected(t)
	disagree := readDisagreements(t)
	agree, differ := 0, 0
	stats := map[string]int{}
	for _, c := range cases {
		e, ok := expected[c.id]
		if !ok {
			t.Errorf("%s: no expectation; run go test -run TestXmllint -update-golden", c.id)
			continue
		}
		got, fs := ourVerdict(t, c)
		stats[got]++
		for _, f := range fs {
			if f.RuleID == "" || f.Line == 0 || !strings.HasPrefix(f.Location, "/*:") || f.Source != report.SourceSchema || f.Severity != report.Error {
				t.Errorf("%s: incomplete finding %+v", c.id, f)
			}
		}
		reason, listed := disagree[c.id]
		switch {
		case got == e.verdict && listed:
			t.Errorf("%s: listed as disagreement (%s) but agrees with xmllint (%s)", c.id, reason, got)
		case got == e.verdict:
			agree++
		case listed:
			differ++
		default:
			t.Errorf("%s: we say %s, xmllint %s\n  ours:\n%s  xmllint: %s", c.id, got, e.verdict, findingsText(fs), e.messages)
		}
		delete(disagree, c.id)
	}
	for id := range disagree {
		t.Errorf("%s: listed disagreement for an unknown case", id)
	}
	t.Logf("%d cases (%v): %d agree with xmllint, %d documented disagreements", len(cases), stats, agree, differ)
}
