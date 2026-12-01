package pdfa

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/worldiety/einvoice-validator/internal/pdf"
)

// FuzzParseXMP checks that the XMP parser and the value type checks
// neither panic nor take long on arbitrary packets.
func FuzzParseXMP(f *testing.F) {
	for _, c := range xmpSerializationCases {
		f.Add([]byte(c.data))
	}
	f.Add([]byte(packet(extensionSchema)))
	f.Fuzz(func(t *testing.T, data []byte) {
		start := time.Now()
		p := parseXMP(data)
		defs := buildExtensionDefs(nil, p.schemas)
		for _, prop := range p.props {
			for _, d := range []*schemaDefs{defs[prop.ns], predefinedSchemas} {
				if typ, ok := d.typeOf(prop.ns, prop.local); ok {
					d.tc.validate(prop, typ)
				}
			}
		}
		if d := time.Since(start); d > 3*time.Second {
			t.Fatalf("parsing %d bytes took %v", len(data), d)
		}
	})
}

// FuzzPKCS7 checks that the PKCS#7 reader does not panic.
func FuzzPKCS7(f *testing.F) {
	f.Add(pkcs7(1, 1))
	f.Add(berIndefinite(pkcs7(2, 1)))
	f.Fuzz(func(t *testing.T, data []byte) {
		parsePKCS7(data)
	})
}

// FuzzValidate checks that the PDF/A checks neither panic (a recovered
// panic is reported as PDFA-INTERNAL) nor exceed the parser limits on
// arbitrary input.
func FuzzValidate(f *testing.F) {
	for i, c := range ruleCases {
		if i%3 == 0 {
			f.Add(c.fail())
		}
	}
	files, _ := filepath.Glob("testdata/*.pdf")
	for _, file := range files {
		if data, err := os.ReadFile(file); err == nil {
			f.Add(data)
		}
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		start := time.Now()
		fs, err := Validate(data, Options{Limits: pdf.Limits{MaxStreamSize: 1 << 20, MaxObjects: 10000, MaxPages: 100}})
		if d := time.Since(start); d > 3*time.Second {
			t.Fatalf("validation of %d bytes took %v", len(data), d)
		}
		if err != nil {
			return
		}
		for _, fd := range fs {
			if fd.RuleID == "PDFA-INTERNAL" {
				t.Fatalf("internal error: %v", fd)
			}
		}
	})
}
