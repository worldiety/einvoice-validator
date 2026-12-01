package pdf_test

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/worldiety/einvoice-validator/internal/pdf"
	"github.com/worldiety/einvoice-validator/internal/pdf/pdftest"
)

func fuzzSeeds() [][]byte {
	var seeds [][]byte
	f := simpleFile("<</A [1 2 (x) <414> /N#41] /B 3 0 R>>", "(text)")
	f.AddFlateStream("<</Type /ObjStm /N 1 /First 4>>", []byte("9 0 (nine)"))
	f.AddStream("<</Filter /ASCIIHexDecode>>", []byte("616263>"))
	seeds = append(seeds, f.Bytes())
	x := simpleFile()
	x.XRefStream = true
	seeds = append(seeds, x.Bytes())
	d := pdftest.NewDoc()
	d.Resources = "/Font <</F1 9 0 R>>"
	d.Content = "q BT /F1 12 Tf (Hi) Tj ET BI /W 1 /H 1 /CS /G /BPC 8 ID \x80 EI Q"
	seeds = append(seeds, d.Bytes())
	seeds = append(seeds, pdftest.AppendUpdate(f.Bytes(), []*pdftest.Object{{Num: 4, Body: "(upd)"}}, "/Root 1 0 R"))
	return seeds
}

// FuzzOpen checks that arbitrary input never panics and stays within the
// limits.
func FuzzOpen(f *testing.F) {
	for _, s := range fuzzSeeds() {
		f.Add(s)
	}
	f.Add([]byte("%PDF-1.4\n1 0 obj << /Length 9999 >> stream\nendstream endobj trailer << /Root 1 0 R >>"))
	f.Add([]byte("%PDF-1.7\nxref\n0 1\n0000000000 65535 f \ntrailer <</Prev 9 /Root 1 0 R>>\nstartxref\n9\n%%EOF"))
	f.Fuzz(func(t *testing.T, data []byte) {
		limits := pdf.Limits{MaxStreamSize: 1 << 20, MaxObjects: 10000, MaxPages: 1000, MaxTreeEntries: 10000}
		d, err := pdf.Open(data, pdf.Options{Limits: limits})
		if err != nil {
			return
		}
		n := 0
		for ind := range d.Objects() {
			if n++; n > 2000 {
				break
			}
			if s, ok := ind.Object.(*pdf.Stream); ok {
				out, _ := d.Decode(s)
				if len(out) > 1<<20 {
					t.Fatalf("decoded %d bytes beyond the limit", len(out))
				}
				for range pdf.ContentOperations(out, 0) {
				}
			}
			_ = pdf.Format(ind.Object)
		}
		for _, p := range d.Pages() {
			_ = p.Location()
		}
		cat := d.Catalog()
		for range d.NameTree(cat.Get("Names")) {
		}
		for range d.NumberTree(cat.Get("PageLabels")) {
		}
		_ = d.Findings()
	})
}

func TestFuzzSeedsOpen(t *testing.T) {
	for i, s := range fuzzSeeds() {
		if _, err := pdf.Open(s, pdf.Options{}); err != nil {
			t.Errorf("seed %d: %v", i, err)
		}
	}
	// truncations of a valid file never panic
	data := fuzzSeeds()[0]
	for i := range len(data) {
		d, err := pdf.Open(data[:i], pdf.Options{})
		if err == nil {
			for range d.Objects() {
			}
			d.Pages()
		}
	}
	// a deeply nested array hits the depth limit instead of the stack
	deep := []byte("%PDF-1.7\n1 0 obj\n" + string(bytes.Repeat([]byte("["), 100000)) + "\nendobj\ntrailer <</Root 1 0 R>>\n")
	if d, err := pdf.Open(deep, pdf.Options{}); err == nil {
		_, err := d.Get(pdf.Ref{Num: 1})
		_ = fmt.Sprint(err)
	}
}
