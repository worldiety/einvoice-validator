package xsd

import (
	"os"
	"testing"

	"github.com/worldiety/einvoice-validator/internal/dom"
	"github.com/worldiety/einvoice-validator/rules"
)

func BenchmarkLoad(b *testing.B) {
	paths := map[string]string{"CII": CIIPath, "UBLInvoice": UBLInvoicePath, "UBLCreditNote": UBLCreditNotePath}
	for _, p := range Profiles {
		paths["FacturX-"+string(p)], _ = FacturXPath(p)
	}
	for name, path := range paths {
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				if _, err := Load(rules.FS, path); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func benchValidate(b *testing.B, file string, schema func() (*Schema, error)) {
	data, err := os.ReadFile(file)
	if err != nil {
		b.Fatal(err)
	}
	doc, err := dom.Parse(data, dom.ParseOptions{})
	if err != nil {
		b.Fatal(err)
	}
	s, err := schema()
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for b.Loop() {
		if fs := s.Validate(doc); len(fs) > 0 {
			b.Fatal(fs)
		}
	}
}

func BenchmarkValidate(b *testing.B) {
	b.Run("UBL-XRechnung", func(b *testing.B) {
		benchValidate(b, "testdata/corpus/xr-01.01a-INVOICE_ubl.xml", UBLInvoice)
	})
	b.Run("UBL-MaxContent", func(b *testing.B) {
		benchValidate(b, "testdata/corpus/cen-Invoice-Max_content.xml", UBLInvoice)
	})
	b.Run("UBL-Signed", func(b *testing.B) {
		benchValidate(b, "testdata/docs/ubl-signed.xml", UBLInvoice)
	})
	b.Run("CII-XRechnung", func(b *testing.B) {
		benchValidate(b, "testdata/corpus/xr-01.01a-INVOICE_uncefact.xml", CII)
	})
	b.Run("FacturX-EN16931", func(b *testing.B) {
		benchValidate(b, "testdata/corpus/cen-CII_example1.xml", func() (*Schema, error) { return FacturX(EN16931) })
	})
}

// BenchmarkParseAndValidate includes parsing, as a caller sees it.
func BenchmarkParseAndValidate(b *testing.B) {
	data, err := os.ReadFile("testdata/corpus/xr-01.01a-INVOICE_ubl.xml")
	if err != nil {
		b.Fatal(err)
	}
	s, err := UBLInvoice()
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for b.Loop() {
		doc, err := dom.Parse(data, dom.ParseOptions{})
		if err != nil {
			b.Fatal(err)
		}
		if fs := s.Validate(doc); len(fs) > 0 {
			b.Fatal(fs)
		}
	}
}
