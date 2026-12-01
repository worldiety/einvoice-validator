package pdfa

import (
	"fmt"
	"slices"
	"testing"

	"github.com/worldiety/einvoice-validator/internal/pdf/pdftest"
)

// TestCIDSystemInfo pins veraPDF's GFPDType0Font comparison of the
// character collections (6.2.11.3.1-1).
func TestCIDSystemInfo(t *testing.T) {
	for _, c := range []struct {
		name, encoding, cidSystem string
		fail                      bool
	}{
		// veraPDF's CharacterCollections for ISO 32000-1 flavours
		{"UniJIS-UTF16 is Japan1-5", "/UniJIS-UTF16-H", "<</Registry (Adobe) /Ordering (Japan1) /Supplement 5>>", false},
		{"UniJIS-UTF16 is not Japan1-6", "/UniJIS-UTF16-H", "<</Registry (Adobe) /Ordering (Japan1) /Supplement 6>>", true},
		{"UniGB-UTF16 is GB1-4", "/UniGB-UTF16-H", "<</Registry (Adobe) /Ordering (GB1) /Supplement 5>>", true},
		{"missing Supplement counts as 0", "/UniJIS-UCS2-H", "<</Registry (Adobe) /Ordering (Japan1)>>", false},
		{"names as strings", "/UniJIS-UCS2-H", "<</Registry /Adobe /Ordering /Japan1 /Supplement 1>>", false},
		{"missing Ordering", "/UniJIS-UCS2-H", "<</Registry (Adobe) /Supplement 1>>", true},
		{"missing CIDSystemInfo", "/UniJIS-UCS2-H", "null", true},
		{"unknown CMap name", "/Unknown-H", "<</Registry (Adobe) /Ordering (Japan1) /Supplement 0>>", true},
		{"Identity", "/Identity-H", "<</Registry (X) /Ordering (Y) /Supplement 9>>", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := slices.Contains(errorRules(validate(t, doc(withCID(cidFont{encoding: c.encoding, cidSystem: c.cidSystem}, "<0041>")))), "6.2.11.3.1-1")
			if got != c.fail {
				t.Errorf("6.2.11.3.1-1 reported = %v, want %v", got, c.fail)
			}
		})
	}
	// an embedded CMap without Supplement counts as 0
	got := errorRules(validate(t, doc(func(d *pdftest.Doc) {
		cmap := d.AddStream("<</Type /CMap /CMapName /Test-H /CIDSystemInfo <</Registry (Adobe) /Ordering (Japan1)>>>>",
			[]byte("/CIDInit /ProcSet findresource begin 12 dict begin begincmap 1 begincodespacerange <0000> <FFFF> endcodespacerange 1 begincidrange <0000> <FFFF> 0 endcidrange endcmap end end"))
		withCID(cidFont{encoding: fmt.Sprintf("%d 0 R", cmap), cidSystem: "<</Registry (Adobe) /Ordering (Japan1) /Supplement 1>>"}, "<0041>")(d)
	})))
	if !slices.Contains(got, "6.2.11.3.1-1") {
		t.Errorf("CIDFont supplement 1 above an embedded CMap without supplement: %v", got)
	}
}

// fontCase is a document whose findings must include the rules in want
// and none of the rules in notWant.
type fontCase struct {
	name          string
	mod           func(*pdftest.Doc)
	want, notWant []string
}

func runFontCases(t *testing.T, cases []fontCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := errorRules(validate(t, doc(c.mod)))
			for _, r := range c.want {
				if !slices.Contains(got, r) {
					t.Errorf("%s not reported (got %v)", r, got)
				}
			}
			for _, r := range c.notWant {
				if slices.Contains(got, r) {
					t.Errorf("%s reported (got %v)", r, got)
				}
			}
		})
	}
}

func ttWith(mod func(*ttFont)) ttFont {
	f := defaultTT()
	mod(&f)
	return f
}

// type3Font adds a Type 3 font with the glyph procedure a for code 97
// (and an undefined b for code 98) and the given Widths.
func type3Font(proc, widths string) func(*pdftest.Doc) {
	return func(d *pdftest.Doc) {
		a := d.AddStream("<<>>", []byte(proc))
		f := d.Add(fmt.Sprintf("<</Type /Font /Subtype /Type3 /FontBBox [0 0 1000 1000] /FontMatrix [0.001 0 0 0.001 0 0] /CharProcs <</a %d 0 R>> /Encoding <</Differences [97 /a /b]>> /FirstChar 97 /LastChar 98 /Widths [%s] /Resources <<>>>>", a, widths))
		d.Resources = fmt.Sprintf("/Font <</F1 %d 0 R>>", f)
	}
}

// TestGlyphs pins veraPDF's GFGlyph with the font programs of its parser:
// glyph presence (6.2.11.4.1-2), widths (6.2.11.5-1) and .notdef
// references (6.2.11.8-1).
func TestGlyphs(t *testing.T) {
	const (
		present = "6.2.11.4.1-2"
		width   = "6.2.11.5-1"
		notdef  = "6.2.11.8-1"
	)
	runFontCases(t, []fontCase{
		// TrueType: GFGlyph counts code 0 as present; WinAnsiEncoding
		// names it .notdef, whose width is the width of glyph 0
		{"code 0 is present but .notdef", withTT(defaultTT(), "<00>"), []string{notdef, width}, []string{present}},
		{".notdef in rendering mode 3", withTT(defaultTT(), "3 Tr <00>"), []string{notdef}, []string{present, width}},
		{"MissingWidth outside FirstChar and LastChar", withTT(ttWith(func(f *ttFont) { f.descExtra = "/MissingWidth 500" }), "<00>"),
			[]string{notdef}, []string{width}},
		{"name not in the (3,1) cmap", withTT(defaultTT(), "(C)"), []string{present}, []string{notdef}},
		{"no cmap subtable", withTT(ttWith(func(f *ttFont) { f.cmaps = nil }), "(A)"), []string{present}, nil},
		// a TrueType Encoding name other than WinAnsi and MacRoman fails
		// TrueTypeFontProgram, which leaves glyphs without presence and
		// width but names every code .notdef
		{"unparsable Encoding", withTT(ttWith(func(f *ttFont) { f.encoding = "/StandardEncoding" }), "(A)"), []string{notdef}, []string{present, width}},
		{"Differences replace the names", withTT(ttWith(func(f *ttFont) {
			f.encoding = "<</BaseEncoding /WinAnsiEncoding /Differences [65 /B]>>"
		}), "(A)"), []string{width}, []string{present, notdef}},
		// symbolic fonts look codes up in the (3,0) subtable with the high
		// byte of its first code, and have no glyph names
		{"symbolic (3,0) with F0xx codes", withTT(ttWith(func(f *ttFont) {
			f.symbolic, f.encoding = true, ""
			f.cmaps = []pdftest.CmapSubtable{{Platform: 3, Encoding: 0, Map: map[uint32]uint16{0xF041: 1, 0xF042: 2}}}
		}), "(AB)"), nil, []string{present, width, notdef}},
		{"symbolic code without glyph", withTT(ttWith(func(f *ttFont) {
			f.symbolic, f.encoding = true, ""
			f.cmaps = []pdftest.CmapSubtable{{Platform: 3, Encoding: 0, Map: map[uint32]uint16{0xF041: 1}}}
		}), "(B)"), []string{present}, []string{notdef}},
		// Type 3: the width of d0 or d1 against Widths
		{"Type 3 d0 width", func(d *pdftest.Doc) {
			type3Font("600 0 d0 0 0 10 10 re f", "600 0")(d)
			d.Content = "BT /F1 12 Tf (a) Tj ET"
		}, nil, []string{present, width, notdef}},
		{"Type 3 d0 width differs", func(d *pdftest.Doc) {
			type3Font("600 0 d0 0 0 10 10 re f", "500 0")(d)
			d.Content = "BT /F1 12 Tf (a) Tj ET"
		}, []string{width}, []string{present}},
		{"Type 3 procedure not starting with d0", func(d *pdftest.Doc) {
			type3Font("q 600 0 d0 Q", "600 0")(d)
			d.Content = "BT /F1 12 Tf (a) Tj ET"
		}, []string{width}, nil},
		{"Type 3 glyph without procedure", func(d *pdftest.Doc) {
			type3Font("600 0 d0", "600 0")(d)
			d.Content = "BT /F1 12 Tf (b) Tj ET"
		}, []string{present}, []string{width}},
		// composite fonts
		{"CID in the font", withCID(cidFont{}, "<0001>"), nil, []string{present, width, notdef}},
		{"CID 0 is present but not a glyph", withCID(cidFont{}, "<0000>"), []string{notdef}, []string{present}},
		// Identity-H reads two bytes, a missing low byte is 0xFF
		{"odd byte of Identity-H", withCID(cidFont{}, "<000100>"), []string{present, notdef}, nil},
		{"CID beyond the CIDToGIDMap", func(d *pdftest.Doc) {
			m := d.AddStream("<<>>", []byte{0, 0, 0, 1})
			withCID(cidFont{cidToGID: fmt.Sprintf("%d 0 R", m)}, "<0002>")(d)
		}, []string{present, notdef}, nil},
		{"CIDToGIDMap stream", func(d *pdftest.Doc) {
			m := d.AddStream("<<>>", []byte{0, 0, 0, 1})
			withCID(cidFont{cidToGID: fmt.Sprintf("%d 0 R", m)}, "<0001>")(d)
		}, nil, []string{present, width, notdef}},
		// CMapParser: a list shorter than announced makes the CMap empty,
		// whose codes are five bytes long and 0
		{"CMap list shorter than announced", withCMap("", "2 begincidrange <0000> <FFFF> 0 endcidrange"), []string{notdef}, []string{present}},
		{"CMap", withCMap("", "1 begincidrange <0000> <FFFF> 0 endcidrange"), nil, []string{present, width, notdef}},
		// later mappings come first
		{"cidchar after cidrange wins", withCMap("", "1 begincidrange <0000> <FFFF> 0 endcidrange 1 begincidchar <0001> 5 endcidchar"),
			[]string{present, notdef}, nil},
		{"cidrange after cidchar wins", withCMap("", "1 begincidchar <0001> 5 endcidchar 1 begincidrange <0000> <FFFF> 0 endcidrange"),
			nil, []string{present, notdef}},
		// a notdefrange maps all its codes to one CID
		{"notdefrange", func(d *pdftest.Doc) {
			withCMap("", "1 begincidrange <0000> <0000> 0 endcidrange 1 beginnotdefrange <0001> <00FF> 2 endnotdefrange")(d)
			d.Content = "BT /F1 12 Tf <0005> Tj ET"
		}, nil, []string{present, width, notdef}},
	})
}

// TestSubsetSets pins GFPDType1Font.charSetListsAllGlyphs (6.2.11.4.2-1)
// and GFPDCIDFont.cidSetListsAllGlyphs (6.2.11.4.2-2).
func TestSubsetSets(t *testing.T) {
	const charSet, cidSet = "6.2.11.4.2-1", "6.2.11.4.2-2"
	withCIDSet := func(bits ...byte) func(*pdftest.Doc) {
		return func(d *pdftest.Doc) {
			set := d.AddStream("<<>>", bits)
			withCID(cidFont{descExtra: fmt.Sprintf("/CIDSet %d 0 R", set)}, "<0001>")(d)
		}
	}
	runFontCases(t, []fontCase{
		{"CharSet without .notdef", func(d *pdftest.Doc) { type1C(d, "(/A/B)") }, nil, []string{charSet}},
		{"CharSet with .notdef", func(d *pdftest.Doc) { type1C(d, "(/B /.notdef /A)") }, nil, []string{charSet}},
		{"CharSet missing a glyph", func(d *pdftest.Doc) { type1C(d, "(/A)") }, []string{charSet}, nil},
		{"CharSet with a glyph not in the program", func(d *pdftest.Doc) { type1C(d, "(/A/C)") }, []string{charSet}, nil},
		{"CharSet with an extra glyph", func(d *pdftest.Doc) { type1C(d, "(/A/B/C)") }, []string{charSet}, nil},
		{"CharSet that is not a string", func(d *pdftest.Doc) { type1C(d, "/A") }, nil, []string{charSet}},
		{"CIDSet with all CIDs", withCIDSet(0x60), nil, []string{cidSet}},
		{"CIDSet with CID 0", withCIDSet(0xE0), nil, []string{cidSet}},
		{"CIDSet missing a CID", withCIDSet(0x40), []string{cidSet}, nil},
		{"CIDSet with a CID not in the font", withCIDSet(0x70), []string{cidSet}, nil},
		{"CIDSet with a CID far beyond the font", withCIDSet(0x60, 0, 0, 1), []string{cidSet}, nil},
	})
}

// TestTrueTypeEncoding pins the 6.2.11.6-2 rule of veraPDF: the Encoding
// (or its BaseEncoding) must be MacRomanEncoding or WinAnsiEncoding, and
// Differences need a parsed program with a (3,1) cmap and names of the
// Adobe Glyph List.
func TestTrueTypeEncoding(t *testing.T) {
	const rule = "6.2.11.6-2"
	enc := func(e string, mod func(*ttFont)) func(*pdftest.Doc) {
		return withTT(ttWith(func(f *ttFont) {
			f.encoding = e
			if mod != nil {
				mod(f)
			}
		}), "(A)")
	}
	noProgram := func(f *ttFont) { f.notEmbedded = true }
	only10 := func(f *ttFont) {
		f.cmaps = []pdftest.CmapSubtable{{Platform: 1, Encoding: 0, Map: map[uint32]uint16{'A': 1, 'B': 2}}}
	}
	runFontCases(t, []fontCase{
		{"WinAnsiEncoding", enc("/WinAnsiEncoding", nil), nil, []string{rule}},
		{"StandardEncoding", enc("/StandardEncoding", nil), []string{rule}, nil},
		{"no BaseEncoding", enc("<</Differences [65 /A]>>", nil), []string{rule}, nil},
		{"BaseEncoding as string", enc("<</BaseEncoding (MacRomanEncoding)>>", nil), nil, []string{rule}},
		{"Differences of glyph list names", enc("<</BaseEncoding /WinAnsiEncoding /Differences [65 /A /B]>>", nil), nil, []string{rule}},
		{"empty Differences without (3,1) cmap", enc("<</BaseEncoding /WinAnsiEncoding /Differences []>>", only10), []string{rule}, nil},
		{"Differences with another name", enc("<</BaseEncoding /WinAnsiEncoding /Differences [65 /A.alt]>>", nil), []string{rule}, nil},
		{"Differences with uniXXXX name", enc("<</BaseEncoding /WinAnsiEncoding /Differences [65 /uni0041]>>", nil), []string{rule}, nil},
		{"Differences without program", enc("<</BaseEncoding /WinAnsiEncoding /Differences [65 /A.alt]>>", noProgram), nil, []string{rule}},
	})
}
