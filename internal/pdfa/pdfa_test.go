package pdfa

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/worldiety/einvoice-validator/internal/pdf/pdftest"
	"github.com/worldiety/einvoice-validator/internal/report"
)

func validate(t *testing.T, data []byte) []report.Finding {
	t.Helper()
	fs, err := Validate(data, Options{MaxFindingsPerRule: 1000})
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	for _, f := range fs {
		if f.RuleID == "PDFA-INTERNAL" {
			t.Errorf("internal error: %v", f)
		}
	}
	return fs
}

func errorRules(fs []report.Finding) []string {
	var ids []string
	for _, f := range fs {
		if f.Severity == report.Error {
			ids = append(ids, f.RuleID)
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

// doc builds a PDF/A-3b document modified by mods.
func doc(mods ...func(d *pdftest.Doc)) []byte {
	d := pdftest.NewDoc()
	for _, m := range mods {
		m(d)
	}
	return d.Bytes()
}

func TestBaseDocumentIsValid(t *testing.T) {
	fs := validate(t, doc())
	if len(fs) != 0 {
		t.Errorf("unexpected findings: %v", fs)
	}
	// the variant with a cross-reference stream as well
	fs = validate(t, doc(func(d *pdftest.Doc) { d.XRefStream = true }))
	if len(fs) != 0 {
		t.Errorf("unexpected findings with xref stream: %v", fs)
	}
}

// TestTypstDocuments checks PDF/A-3b files written by typst 0.15.1, which
// are designed to pass veraPDF. They were created from the .typ files in
// testdata (the images were generated with Go's image packages) with
//
//	typst compile --ignore-system-fonts --pdf-standard a-3b --creation-timestamp 1764590400 typst-<name>.typ typst-<name>-a3b.pdf
//
// and cover CFF (CIDFontType0) and TrueType (CIDFontType2) fonts with
// CIDSets, ICC based colours, PNG images with soft masks, JPEG images,
// transparency, shadings, link annotations and outlines.
func TestTypstDocuments(t *testing.T) {
	files, _ := filepath.Glob("testdata/typst-*.pdf")
	if len(files) == 0 {
		t.Fatal("no typst test files")
	}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, fd := range validate(t, data) {
			t.Errorf("%s: %v", f, fd)
		}
	}
}

func TestRuleTables(t *testing.T) {
	if len(Rules) != 146 {
		t.Errorf("%d rules, the PDF/A-3b profile has 146", len(Rules))
	}
	seen := map[string]bool{}
	for _, r := range Rules {
		if seen[r.ID] {
			t.Errorf("duplicate rule %s", r.ID)
		}
		seen[r.ID] = true
	}
	registered := map[string]bool{}
	for _, g := range checkGroups {
		for _, id := range g.rules {
			if !seen[id] {
				t.Errorf("group %s registers unknown rule %s", g.name, id)
			}
			registered[id] = true
		}
	}
	for id, cov := range coverageNotes {
		if !seen[id] {
			t.Errorf("coverage note for unknown rule %s", id)
		}
		if cov.Note == "" {
			t.Errorf("coverage note of %s is empty", id)
		}
		if cov.Status != NotImplemented && !registered[id] {
			t.Errorf("rule %s is marked %s but no check group reports it", id, cov.Status)
		}
		if cov.Status == NotImplemented && registered[id] {
			t.Errorf("rule %s is marked not implemented but a check group reports it", id)
		}
	}
	for _, r := range Rules {
		cov := r.Coverage()
		if registered[r.ID] != (cov.Status != NotImplemented) {
			t.Errorf("rule %s: registered %v, status %s", r.ID, registered[r.ID], cov.Status)
		}
	}
	// every implemented rule has a synthetic failing and passing case
	cases := map[string]bool{}
	for _, c := range ruleCases {
		cases[c.rule] = true
	}
	for _, id := range ImplementedRules() {
		if !cases[id] {
			t.Errorf("rule %s has no test case", id)
		}
	}
}

func TestRules(t *testing.T) {
	for _, c := range ruleCases {
		t.Run(c.rule, func(t *testing.T) {
			restore := func() {}
			if c.setup != nil {
				restore = c.setup()
			}
			fail := validate(t, c.fail())
			restore()
			if !slices.Contains(errorRules(fail), c.rule) {
				t.Errorf("failing case does not report %s: %v", c.rule, fail)
			}
			for _, f := range fail {
				if f.Source == report.SourcePDFA && f.Severity == report.Error && !slices.Contains(ImplementedRules(), f.RuleID) {
					t.Errorf("unregistered rule reported: %v", f)
				}
			}
			pass := validate(t, c.pass())
			if slices.Contains(errorRules(pass), c.rule) {
				t.Errorf("passing case reports %s: %v", c.rule, pass)
			}
		})
	}
}

func TestPart2(t *testing.T) {
	data := doc(func(d *pdftest.Doc) { d.Part = "2" })
	fs, err := Validate(data, Options{Part: 2})
	if err != nil || len(fs) != 0 {
		t.Errorf("PDF/A-2 document with Part 2: %v %v", fs, err)
	}
	fs, _ = Validate(data, Options{})
	if !slices.Contains(errorRules(fs), "6.6.4-2") {
		t.Errorf("PDF/A-2 document checked as PDF/A-3: %v", fs)
	}
}

func TestInfoConsistencyWarning(t *testing.T) {
	data := doc(func(d *pdftest.Doc) {
		info := d.Add("<</Title (Invoice) /Producer (p)>>")
		d.Trailer = fmt.Sprintf("/Info %d 0 R", info)
		d.XMPProperties = `<rdf:Description rdf:about="" xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title><rdf:Alt><rdf:li xml:lang="x-default">Other</rdf:li></rdf:Alt></dc:title></rdf:Description>`
	})
	fs := validate(t, data)
	var msgs []string
	for _, f := range fs {
		if f.RuleID == RuleInfoXMP {
			if f.Severity != report.Warning {
				t.Errorf("not a warning: %v", f)
			}
			msgs = append(msgs, f.Message)
		}
	}
	if len(msgs) != 2 || !strings.Contains(msgs[0]+msgs[1], "Title") || !strings.Contains(msgs[0]+msgs[1], "Producer") {
		t.Errorf("info/XMP warnings: %v", msgs)
	}
}

func TestPDFDates(t *testing.T) {
	a, ok1 := parsePDFDate("D:20261201120000+01'00'")
	b, ok2 := parseXMPDate("2026-12-01T11:00:00Z")
	if !ok1 || !ok2 || !a.Equal(b) {
		t.Errorf("%v %v %v %v", a, ok1, b, ok2)
	}
}

// pkcs7 returns a minimal DER encoded SignedData object with the given
// numbers of certificates and SignerInfos.
func pkcs7(certs, signers int) []byte {
	seq := func(class, tag int, compound bool, content []byte) asn1.RawValue {
		return asn1.RawValue{Class: class, Tag: tag, IsCompound: compound, Bytes: content}
	}
	marshal := func(v any) []byte {
		b, err := asn1.Marshal(v)
		if err != nil {
			panic(err)
		}
		return b
	}
	dummy := marshal(seq(0, asn1.TagSequence, true, marshal(1)))
	var certBytes, signerBytes []byte
	for range certs {
		certBytes = append(certBytes, testCertificate()...)
	}
	for range signers {
		signerBytes = append(signerBytes, dummy...)
	}
	var sd []byte
	sd = append(sd, marshal(1)...)
	sd = append(sd, marshal(seq(0, asn1.TagSet, true, nil))...)
	sd = append(sd, marshal(seq(0, asn1.TagSequence, true, marshal(asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 1})))...)
	if certs > 0 {
		sd = append(sd, marshal(seq(asn1.ClassContextSpecific, 0, true, certBytes))...)
	}
	sd = append(sd, marshal(seq(0, asn1.TagSet, true, signerBytes))...)
	content := marshal(seq(0, asn1.TagSequence, true, sd))
	var ci []byte
	ci = append(ci, marshal(asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 2})...)
	ci = append(ci, marshal(seq(asn1.ClassContextSpecific, 0, true, content))...)
	return marshal(seq(0, asn1.TagSequence, true, ci))
}

// testCertificate returns a self-signed certificate.
func testCertificate() []byte {
	key := ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "Test"},
		NotBefore:    time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		NotAfter:     time.Date(2036, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	if err != nil {
		panic(err)
	}
	return der
}

func TestPKCS7(t *testing.T) {
	if c, s := parsePKCS7(pkcs7(2, 1)); c != 2 || s != 1 {
		t.Errorf("%d %d", c, s)
	}
}
