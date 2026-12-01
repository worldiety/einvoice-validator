package pdf_test

import (
	"bytes"
	"compress/lzw"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/worldiety/einvoice-validator/internal/pdf"
	"github.com/worldiety/einvoice-validator/internal/pdf/pdftest"
)

func open(t *testing.T, data []byte) *pdf.Document {
	t.Helper()
	d, err := pdf.Open(data, pdf.Options{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	return d
}

func simpleFile(objs ...string) *pdftest.File {
	f := &pdftest.File{}
	cat := f.Add("<</Type /Catalog /Pages 2 0 R>>")
	f.Add("<</Type /Pages /Kids [3 0 R] /Count 1>>")
	f.Add("<</Type /Page /Parent 2 0 R /MediaBox [0 0 100 100]>>")
	for _, o := range objs {
		f.Add(o)
	}
	f.Trailer = fmt.Sprintf("/Root %d 0 R", cat)
	return f
}

func TestObjects(t *testing.T) {
	f := simpleFile(
		`<</S (a\(b\)\n\101\
c) /H <48 65 6c6c 6F> /Odd <414> /Bad <4G> /N /A#20B /I 42 /R -1.5 /Neg -.5 /Big 99999999999 /Ref 1 0 R /Arr [1 2 0 R (x) [true false null]] /D <</X 1>>>>`,
	)
	d := open(t, f.Bytes())
	o, err := d.Get(pdf.Ref{Num: 4})
	if err != nil {
		t.Fatal(err)
	}
	dict := o.(pdf.Dict)
	if s := dict["S"].(pdf.String); string(s.Value) != "a(b)\nAc" {
		t.Errorf("literal string: %q", s.Value)
	}
	if s := dict["H"].(pdf.String); string(s.Value) != "Hello" || !s.Hex || s.HexDigits != 10 {
		t.Errorf("hex string: %+v", s)
	}
	if s := dict["Odd"].(pdf.String); s.HexDigits != 3 || string(s.Value) != "A@" {
		t.Errorf("odd hex string: %+v", s)
	}
	if s := dict["Bad"].(pdf.String); !s.HexInvalid {
		t.Errorf("invalid hex string not flagged: %+v", s)
	}
	if n := dict["N"]; n != pdf.Name("A B") {
		t.Errorf("name: %v", n)
	}
	if v := dict["I"]; v != pdf.Integer(42) {
		t.Errorf("integer: %v", v)
	}
	if v := dict["R"]; v != pdf.Real(-1.5) {
		t.Errorf("real: %v", v)
	}
	if v := dict["Neg"]; v != pdf.Real(-0.5) {
		t.Errorf("real: %v", v)
	}
	if v := dict["Big"].(pdf.Integer); v <= 2147483647 {
		t.Errorf("big integer: %v", v)
	}
	if v := dict["Ref"]; v != (pdf.Ref{Num: 1}) {
		t.Errorf("ref: %v", v)
	}
	arr := dict["Arr"].(pdf.Array)
	if len(arr) != 4 || arr[1] != (pdf.Ref{Num: 2}) {
		t.Errorf("array: %v", pdf.Format(arr))
	}
	if inner := arr[3].(pdf.Array); len(inner) != 3 || inner[0] != pdf.Bool(true) || !pdf.IsNull(inner[2]) {
		t.Errorf("inner array: %v", pdf.Format(inner))
	}
	if d.Resolve(dict["Ref"]).(pdf.Dict)["Type"] != pdf.Name("Catalog") {
		t.Error("resolve failed")
	}
}

func TestHeaderTrailerFacts(t *testing.T) {
	f := simpleFile()
	f.PostEOF = "garbage"
	d := open(t, f.Bytes())
	h := d.Header()
	if h.Offset != 0 || h.Line != "%PDF-1.7" || h.Version != "1.7" || len(h.Comment) != 4 {
		t.Errorf("header %+v", h)
	}
	if d.PostEOFBytes() != 7 {
		t.Errorf("post EOF bytes %d", d.PostEOFBytes())
	}
	secs := d.XRefSections()
	if len(secs) != 1 || secs[0].Stream || !secs[0].KeywordEOL {
		t.Errorf("sections %+v", secs)
	}
	f2 := simpleFile()
	f2.XRefKeywordEOL = " \n"
	d2 := open(t, f2.Bytes())
	if d2.XRefSections()[0].KeywordEOL {
		t.Error("xref keyword EOL not detected")
	}
	if _, err := pdf.Open([]byte("hello world"), pdf.Options{}); !errors.Is(err, pdf.ErrNotPDF) {
		t.Errorf("not a PDF: %v", err)
	}
}

func TestIndirectSpacingAndStreams(t *testing.T) {
	f := simpleFile()
	n := f.AddStream("<</X 1>>", []byte("abc"))
	f.Objects = append(f.Objects, &pdftest.Object{Num: n + 1, Raw: fmt.Sprintf("%d  0 obj<</Y 2>>endobj\n", n+1)})
	f.Objects = append(f.Objects, &pdftest.Object{Num: n + 2, Raw: fmt.Sprintf("%d 0 obj\n<</Length 5>>\nstream\nabc\nendstream\nendobj\n", n+2)})
	f.Objects = append(f.Objects, &pdftest.Object{Num: n + 3, Raw: fmt.Sprintf("%d 0 obj\n<</Length 3>>\nstream abcendstream\nendobj\n", n+3)})
	d := open(t, f.Bytes())
	ind, _ := d.Indirect(n)
	s := ind.Object.(*pdf.Stream)
	if !ind.SpacingCompliant || s.Length != 3 || s.RealLength != 3 || !s.KeywordEOL || !s.EndKeywordEOL || string(s.Raw) != "abc" {
		t.Errorf("good stream: %+v %+v", ind, s)
	}
	ind, _ = d.Indirect(n + 1)
	if ind.SpacingCompliant {
		t.Error("bad spacing not detected")
	}
	ind, _ = d.Indirect(n + 2)
	if s := ind.Object.(*pdf.Stream); s.RealLength != 3 || s.Length != 5 {
		t.Errorf("length mismatch: %+v", s)
	}
	ind, _ = d.Indirect(n + 3)
	if s := ind.Object.(*pdf.Stream); s.KeywordEOL || s.EndKeywordEOL || string(s.Raw) != "abc" {
		t.Errorf("stream keyword EOL: %+v", s)
	}
}

func TestIncrementalUpdateAndLoop(t *testing.T) {
	f := simpleFile("(old)")
	base := f.Bytes()
	upd := pdftest.AppendUpdate(base, []*pdftest.Object{{Num: 4, Body: "(new)"}}, "/Root 1 0 R")
	d := open(t, upd)
	o, _ := d.Get(pdf.Ref{Num: 4})
	if s := o.(pdf.String); string(s.Value) != "new" {
		t.Errorf("incremental update not applied: %q", s.Value)
	}
	if len(d.XRefSections()) != 2 {
		t.Errorf("sections: %d", len(d.XRefSections()))
	}
	// Prev pointing to the section itself
	off := pdftest.StartXRef(upd)
	prev := fmt.Sprintf("/Prev %d", pdftest.StartXRef(base))
	self := fmt.Sprintf("/Prev %-*d", len(prev)-6, off)
	loop := bytes.Replace(upd, []byte(prev), []byte(self), 1)
	d = open(t, loop)
	// the catalog is only in the unreachable older section: the loop is
	// reported and the table is rebuilt by scanning
	if !d.Reconstructed() || !strings.Contains(fmt.Sprint(d.Findings()), "loop in the Prev chain") {
		t.Errorf("loop not handled: %v", d.Findings())
	}
	if o, _ := d.Get(pdf.Ref{Num: 4}); o == nil {
		t.Error("object missing after Prev loop")
	}
}

func TestXRefStreamAndObjectStream(t *testing.T) {
	f := &pdftest.File{XRefStream: true}
	f.Add("<</Type /Catalog /Pages 2 0 R>>")
	f.Add("<</Type /Pages /Kids [3 0 R] /Count 1>>")
	f.Add("<</Type /Page /Parent 2 0 R>>")
	// object stream with objects 10 and 11 is not referenced from the
	// xref stream written by pdftest; build it by hand
	f.Trailer = "/Root 1 0 R"
	d := open(t, f.Bytes())
	if !d.XRefSections()[0].Stream {
		t.Fatal("expected a cross-reference stream")
	}
	if len(d.Pages()) != 1 {
		t.Error("page not found")
	}

	// object stream: objects 5 and 6 inside stream 4
	objs := []byte("5 0 6 7 (five) <</Six 6>>")
	first := bytes.Index(objs, []byte("(five)"))
	data := pdftest.Deflate(objs)
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n%\xE2\xE3\xCF\xD3\n")
	o1 := b.Len()
	b.WriteString("1 0 obj\n<</Type /Catalog /Pages 2 0 R /X 5 0 R /Y 6 0 R>>\nendobj\n")
	o2 := b.Len()
	b.WriteString("2 0 obj\n<</Type /Pages /Kids [] /Count 0>>\nendobj\n")
	o4 := b.Len()
	fmt.Fprintf(&b, "4 0 obj\n<</Type /ObjStm /N 2 /First %d /Filter /FlateDecode /Length %d>>\nstream\n", first, len(data))
	b.Write(data)
	b.WriteString("\nendstream\nendobj\n")
	x := b.Len()
	var xd bytes.Buffer
	entry := func(t, a, c int) { xd.Write([]byte{byte(t), byte(a >> 8), byte(a), byte(c)}) }
	entry(0, 0, 255)
	entry(1, o1, 0)
	entry(1, o2, 0)
	entry(0, 0, 0)
	entry(1, o4, 0)
	entry(2, 4, 0)
	entry(2, 4, 1)
	entry(1, x, 0)
	// PNG predictor (Up) encoding of the rows
	raw := xd.Bytes()
	var pred bytes.Buffer
	prev := make([]byte, 4)
	for i := 0; i < len(raw); i += 4 {
		pred.WriteByte(2)
		for j := range 4 {
			pred.WriteByte(raw[i+j] - prev[j])
		}
		copy(prev, raw[i:i+4])
	}
	xs := pdftest.Deflate(pred.Bytes())
	fmt.Fprintf(&b, "7 0 obj\n<</Type /XRef /Size 8 /W [1 2 1] /Root 1 0 R /Filter /FlateDecode /DecodeParms <</Predictor 12 /Columns 4>> /Length %d>>\nstream\n", len(xs))
	b.Write(xs)
	fmt.Fprintf(&b, "\nendstream\nendobj\nstartxref\n%d\n%%%%EOF\n", x)
	d = open(t, b.Bytes())
	if d.Reconstructed() {
		t.Fatalf("reconstructed: %v", d.Findings())
	}
	cat := d.Catalog()
	if s, _ := d.Resolve(cat["X"]).(pdf.String); string(s.Value) != "five" {
		t.Errorf("object 5: %v", pdf.Format(d.Resolve(cat["X"])))
	}
	if dd, _ := d.Resolve(cat["Y"]).(pdf.Dict); dd["Six"] != pdf.Integer(6) {
		t.Errorf("object 6: %v", pdf.Format(d.Resolve(cat["Y"])))
	}
	ind, _ := d.Indirect(5)
	if ind.ObjectStream != 4 || ind.Offset != -1 {
		t.Errorf("object stream member: %+v", ind)
	}
}

func TestReconstruction(t *testing.T) {
	f := simpleFile("(x)")
	data := f.Bytes()
	// break startxref
	i := bytes.LastIndex(data, []byte("startxref"))
	broken := append(slices.Clone(data[:i]), []byte("startxref\n999999\n%%EOF\n")...)
	d := open(t, broken)
	if !d.Reconstructed() {
		t.Fatal("expected reconstruction")
	}
	found := false
	for _, fd := range d.Findings() {
		if fd.RuleID == "PDF-XREF" {
			found = true
		}
	}
	if !found {
		t.Error("reconstruction not reported")
	}
	if len(d.Pages()) != 1 {
		t.Error("pages not found after reconstruction")
	}
	// shifted offsets are repaired per object
	shifted := bytes.Replace(data, []byte("3 0 obj"), []byte("  3 0 obj"), 1)
	d = open(t, shifted)
	if len(d.Pages()) != 1 {
		t.Error("page with wrong offset not found")
	}
}

func TestFilters(t *testing.T) {
	f := simpleFile()
	payload := []byte("BT /F1 12 Tf (Hello) Tj ET\n")
	ahx := f.AddStream("<</Filter /ASCIIHexDecode>>", []byte(fmt.Sprintf("%X>", payload)))
	a85 := f.AddStream("<</Filter /ASCII85Decode>>", []byte(`87cURD]i,"Ebo80~>`))
	rl := f.AddStream("<</Filter /RunLengthDecode>>", []byte{2, 'a', 'b', 'c', 253, 'x', 128})
	var lz bytes.Buffer
	w := lzw.NewWriter(&lz, lzw.MSB, 8)
	w.Write(payload)
	w.Close()
	lzwObj := f.AddStream("<</Filter /LZWDecode /DecodeParms <</EarlyChange 0>>>>", lz.Bytes())
	chain := f.AddStream("<</Filter [/ASCIIHexDecode /FlateDecode]>>", []byte(fmt.Sprintf("%X>", pdftest.Deflate(payload))))
	img := f.AddStream("<</Filter /DCTDecode>>", []byte{0xFF, 0xD8})
	d := open(t, f.Bytes())
	check := func(num int, want string) {
		t.Helper()
		ind, _ := d.Indirect(num)
		got, err := d.Decode(ind.Object.(*pdf.Stream))
		if err != nil || string(got) != want {
			t.Errorf("object %d: %q, %v", num, got, err)
		}
	}
	check(ahx, string(payload))
	check(a85, "Hello World!")
	check(rl, "abcxxxx")
	check(lzwObj, string(payload))
	check(chain, string(payload))
	ind, _ := d.Indirect(img)
	if _, err := d.Decode(ind.Object.(*pdf.Stream)); !errors.Is(err, pdf.ErrUnsupportedFilter) {
		t.Errorf("DCT: %v", err)
	}
	data, rest, err := d.DecodeUntilImage(ind.Object.(*pdf.Stream))
	if err != nil || len(rest) != 1 || len(data) != 2 {
		t.Errorf("DecodeUntilImage: %v %v %v", data, rest, err)
	}
}

func TestLZWEarlyChange(t *testing.T) {
	// the example of ISO 32000-1, 7.4.4.2
	f := simpleFile()
	n := f.AddStream("<</Filter /LZWDecode>>", []byte{0x80, 0x0B, 0x60, 0x50, 0x22, 0x0C, 0x0C, 0x85, 0x01})
	d := open(t, f.Bytes())
	ind, _ := d.Indirect(n)
	got, err := d.Decode(ind.Object.(*pdf.Stream))
	if err != nil || string(got) != "-----A---B" {
		t.Errorf("%q %v", got, err)
	}
}

func TestHybridFile(t *testing.T) {
	// object 4 is only listed in the cross-reference stream referenced by
	// XRefStm; the classic table marks it free
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n%\xE2\xE3\xCF\xD3\n")
	o1 := b.Len()
	b.WriteString("1 0 obj\n<</Type /Catalog /Pages 2 0 R /X 4 0 R>>\nendobj\n")
	o2 := b.Len()
	b.WriteString("2 0 obj\n<</Type /Pages /Kids [] /Count 0>>\nendobj\n")
	o4 := b.Len()
	b.WriteString("4 0 obj\n(hybrid)\nendobj\n")
	o5 := b.Len()
	xs := []byte{1, byte(o4 >> 8), byte(o4), 0}
	fmt.Fprintf(&b, "5 0 obj\n<</Type /XRef /Size 6 /Index [4 1] /W [1 2 1] /Length %d>>\nstream\n", len(xs))
	b.Write(xs)
	b.WriteString("\nendstream\nendobj\n")
	x := b.Len()
	fmt.Fprintf(&b, "xref\n0 6\n0000000000 65535 f\r\n%010d 00000 n\r\n%010d 00000 n\r\n0000000000 65535 f\r\n0000000000 00001 f\r\n%010d 00000 n\r\n", o1, o2, o5)
	fmt.Fprintf(&b, "trailer\n<</Size 6 /Root 1 0 R /XRefStm %d>>\nstartxref\n%d\n%%%%EOF\n", o5, x)
	d := open(t, b.Bytes())
	if d.Reconstructed() {
		t.Fatalf("reconstructed: %v", d.Findings())
	}
	if s, _ := d.Resolve(d.Catalog()["X"]).(pdf.String); string(s.Value) != "hybrid" {
		t.Errorf("object 4: %v", pdf.Format(d.Resolve(d.Catalog()["X"])))
	}
}

func TestHugePredictorColumns(t *testing.T) {
	f := simpleFile()
	n := f.AddFlateStream("<</DecodeParms <</Predictor 12 /Colors 64 /BitsPerComponent 16 /Columns 16000000>>>>", []byte{2, 1, 2, 3})
	d := open(t, f.Bytes())
	ind, _ := d.Indirect(n)
	got, err := d.Decode(ind.Object.(*pdf.Stream))
	if err != nil || !bytes.Equal(got, []byte{1, 2, 3}) {
		t.Errorf("%v %v", got, err)
	}
}

func TestStreamLimit(t *testing.T) {
	f := simpleFile()
	n := f.AddFlateStream("<<>>", bytes.Repeat([]byte("a"), 1<<20))
	d, err := pdf.Open(f.Bytes(), pdf.Options{Limits: pdf.Limits{MaxStreamSize: 1000}})
	if err != nil {
		t.Fatal(err)
	}
	ind, _ := d.Indirect(n)
	_, err = d.Decode(ind.Object.(*pdf.Stream))
	var le *pdf.LimitError
	if !errors.As(err, &le) {
		t.Errorf("expected limit error, got %v", err)
	}
}

func TestPagesInheritanceAndLoop(t *testing.T) {
	f := &pdftest.File{}
	f.Add("<</Type /Catalog /Pages 2 0 R>>")
	f.Add("<</Type /Pages /Kids [3 0 R 4 0 R 2 0 R] /Count 2 /Resources <</Font <</F1 5 0 R>>>> /MediaBox [0 0 10 20] /Rotate 90>>")
	f.Add("<</Type /Page /Parent 2 0 R>>")
	f.Add("<</Type /Page /Parent 2 0 R /Resources <<>> /MediaBox [0 0 30 40]>>")
	f.Add("<</Type /Font>>")
	f.Trailer = "/Root 1 0 R"
	d := open(t, f.Bytes())
	pages := d.Pages()
	if len(pages) != 2 {
		t.Fatalf("pages: %d", len(pages))
	}
	if !pages[0].InheritedResources || pages[0].Resources["Font"] == nil || pages[0].Rotate != 90 || pdf.Format(pages[0].MediaBox) != "[0 0 10 20]" {
		t.Errorf("page 1: %+v", pages[0])
	}
	if pages[1].InheritedResources || pdf.Format(pages[1].MediaBox) != "[0 0 30 40]" {
		t.Errorf("page 2: %+v", pages[1])
	}
	loopReported := false
	for _, fd := range d.Findings() {
		if fd.RuleID == "PDF-PAGES" {
			loopReported = true
		}
	}
	if !loopReported {
		t.Error("page tree loop not reported")
	}
}

func TestNameAndNumberTrees(t *testing.T) {
	f := simpleFile(
		"<</Kids [5 0 R 6 0 R 4 0 R]>>",
		"<</Names [(a) 1 (b) 2]>>",
		"<</Names [(c) 3]>>",
		"<</Nums [1 (one) 5 (five)]>>",
	)
	d := open(t, f.Bytes())
	var keys []string
	for k, v := range d.NameTree(pdf.Ref{Num: 4}) {
		keys = append(keys, fmt.Sprintf("%s=%v", k, v))
	}
	if strings.Join(keys, ",") != "a=1,b=2,c=3" {
		t.Errorf("name tree: %v", keys)
	}
	var nums []int64
	for k := range d.NumberTree(pdf.Ref{Num: 7}) {
		nums = append(nums, k)
	}
	if !slices.Equal(nums, []int64{1, 5}) {
		t.Errorf("number tree: %v", nums)
	}
}

func TestContentOperations(t *testing.T) {
	content := []byte("q 1 0 0 1 0 0 cm /F1 12 Tf [(a) -10 (b)] TJ BI /W 2 /H 1 /CS /G /BPC 8 ID \x00\xFF EI Q % comment\n0.5 g")
	var ops []string
	for op, err := range pdf.ContentOperations(content, 0) {
		if err != nil {
			t.Fatal(err)
		}
		s := op.Operator
		if op.Inline != nil {
			s += fmt.Sprintf("(%s,%x)", pdf.Format(op.Inline.Dict), op.Inline.Data)
		}
		ops = append(ops, fmt.Sprintf("%s/%d", s, len(op.Operands)))
	}
	want := "q/0 cm/6 Tf/2 TJ/1 BI(<</BPC 8 /CS /G /H 1 /W 2 >>,00ff)/0 Q/0 g/1"
	if got := strings.Join(ops, " "); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestDecodeText(t *testing.T) {
	if s := pdf.DecodeText([]byte{0xFE, 0xFF, 0, 'A', 0x20, 0xAC}); s != "A€" {
		t.Errorf("UTF-16: %q", s)
	}
	if s := pdf.DecodeText([]byte{'a', 0x80, 0xE4}); s != "a•ä" {
		t.Errorf("PDFDocEncoding: %q", s)
	}
}
