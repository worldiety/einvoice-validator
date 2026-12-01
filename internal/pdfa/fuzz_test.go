package pdfa

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/worldiety/einvoice-validator/internal/pdf"
	"github.com/worldiety/einvoice-validator/internal/pdf/pdftest"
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

// FuzzCMap checks that reading a CMap program and decoding codes with it
// neither panics nor loops.
func FuzzCMap(f *testing.F) {
	f.Add([]byte("1 begincodespacerange <00> <80> endcodespacerange 1 begincodespacerange <8140> <FEFE> endcodespacerange " +
		"1 begincidrange <0000> <FFFF> 0 endcidrange 1 beginnotdefrange <00> <1F> 1 endnotdefrange /Identity-H usecmap"))
	f.Add([]byte("2 begincidrange <0000> <FFFF> 0 endcidrange 1 beginbfrange <00> <02> [<0041> /B <0043>] endbfrange"))
	f.Fuzz(func(t *testing.T, data []byte) {
		m := readCMapModel(data)
		for s := data; len(s) > 0; {
			code, n := m.next(s)
			if n <= 0 || n > len(s) {
				t.Fatalf("next consumed %d of %d bytes", n, len(s))
			}
			m.cid(code)
			s = s[n:]
		}
	})
}

// FuzzFontPrograms checks that the TrueType, CFF and Type 1 readers and
// their glyph lookups do not panic.
func FuzzFontPrograms(f *testing.F) {
	f.Add(pdftest.TrueType([]uint16{500, 600}, pdftest.CmapSubtable{Platform: 3, Encoding: 1, Map: map[uint32]uint16{'A': 1}}))
	f.Add(pdftest.CFF([]string{"A", "B"}, []int{600, 700}))
	f.Add([]byte("%!FontType1-1.0: T\n/Encoding StandardEncoding def\n/FontMatrix [0.001 0 0 0.001 0 0] def\ncurrentfile eexec\n\x00\x01\x02\x03"))
	f.Fuzz(func(t *testing.T, data []byte) {
		start := time.Now()
		defer func() {
			if d := time.Since(start); d > 3*time.Second {
				t.Fatalf("reading %d bytes took %v", len(data), d)
			}
		}()
		if tt, err := parseTrueType(data); err == nil {
			for _, code := range []uint32{0, 'A', 0xF041, 0xFFFF} {
				tt.anyGID(code)
				for i := range tt.cmaps {
					tt.cmaps[i].lookup(code)
					tt.cmaps[i].sampleCode()
				}
			}
			for gid := range min(tt.numGlyphs+2, 64) {
				tt.width(gid - 1)
			}
		}
		for _, d := range [][]byte{data, openTypeCFFTable(data)} {
			if cff, err := parseCFF(d); err == nil {
				for gid := range min(cff.numGlyphs+1, 64) {
					cff.width(gid)
				}
				for code := range 256 {
					cff.widthByCode(code)
					cff.hasName(cff.builtinName(code))
				}
			}
		}
		if t1 := parseType1(data); t1 != nil {
			for code := range 256 {
				t1.glyph(code)
			}
		}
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
