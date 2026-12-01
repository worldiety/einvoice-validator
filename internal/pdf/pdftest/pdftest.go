// Package pdftest builds small PDF files for tests. Objects are written as
// raw PDF syntax so that tests can produce valid files as well as files
// that violate single syntax rules. It is used by tests only.
package pdftest

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"strings"
)

// Object is an indirect object of a [File].
type Object struct {
	Num int
	// Body is the object in PDF syntax; for streams the stream dictionary
	// without /Length, which is added when the file is written.
	Body string
	// Stream holds the stream data; nil for non-stream objects.
	Stream []byte
	// Raw, if not empty, is written verbatim instead of the object (the
	// xref entry still points to it).
	Raw string
	// Gen is the generation number.
	Gen int
}

// File is a PDF file under construction.
type File struct {
	// Header is the first line, "%PDF-1.7" by default.
	Header string
	// Comment are the bytes of the comment line after the header; nil
	// writes the default binary comment, an empty slice none.
	Comment []byte
	// Trailer holds additional trailer entries, e.g. "/Root 1 0 R".
	Trailer string
	// NoID suppresses the default ID entry of the trailer.
	NoID bool
	// XRefStream writes a cross-reference stream instead of a table.
	XRefStream bool
	// XRefKeywordEOL is written between xref and the subsection header;
	// "\n" by default.
	XRefKeywordEOL string
	// PostEOF is appended after the %%EOF marker and its EOL.
	PostEOF string
	Objects []*Object
}

// Add appends an object and returns its number.
func (f *File) Add(body string) int {
	o := &Object{Num: len(f.Objects) + 1, Body: body}
	f.Objects = append(f.Objects, o)
	return o.Num
}

// AddStream appends a stream object and returns its number.
func (f *File) AddStream(dict string, data []byte) int {
	o := &Object{Num: len(f.Objects) + 1, Body: dict, Stream: data}
	if o.Stream == nil {
		o.Stream = []byte{}
	}
	f.Objects = append(f.Objects, o)
	return o.Num
}

// AddFlateStream appends a FlateDecode compressed stream.
func (f *File) AddFlateStream(dict string, data []byte) int {
	dict = strings.TrimSuffix(strings.TrimSpace(dict), ">>")
	return f.AddStream(dict+" /Filter /FlateDecode>>", Deflate(data))
}

// StartXRef returns the offset given after the last startxref keyword.
func StartXRef(data []byte) int {
	i := bytes.LastIndex(data, []byte("startxref"))
	if i < 0 {
		return 0
	}
	fields := strings.Fields(string(data[i+len("startxref"):]))
	if len(fields) == 0 {
		return 0
	}
	var off int
	fmt.Sscan(fields[0], &off)
	return off
}

// Object returns the object with the given number.
func (f *File) Object(num int) *Object { return f.Objects[num-1] }

// Set replaces the body of an object.
func (f *File) Set(num int, body string) { f.Objects[num-1].Body = body }

// Deflate compresses data with zlib.
func Deflate(data []byte) []byte {
	var buf bytes.Buffer
	w := zlib.NewWriter(&buf)
	w.Write(data)
	w.Close()
	return buf.Bytes()
}

// Bytes writes the file.
func (f *File) Bytes() []byte {
	var b bytes.Buffer
	header := f.Header
	if header == "" {
		header = "%PDF-1.7"
	}
	b.WriteString(header + "\n")
	switch {
	case f.Comment == nil:
		b.WriteString("%\xE2\xE3\xCF\xD3\n")
	case len(f.Comment) > 0:
		b.WriteByte('%')
		b.Write(f.Comment)
		b.WriteByte('\n')
	}
	offsets := make([]int, len(f.Objects)+1)
	for _, o := range f.Objects {
		offsets[o.Num] = b.Len()
		if o.Raw != "" {
			b.WriteString(o.Raw)
			continue
		}
		fmt.Fprintf(&b, "%d %d obj\n", o.Num, o.Gen)
		if o.Stream != nil {
			body := strings.TrimSpace(o.Body)
			body = strings.TrimSuffix(body, ">>")
			fmt.Fprintf(&b, "%s /Length %d>>\nstream\n", body, len(o.Stream))
			b.Write(o.Stream)
			b.WriteString("\nendstream\n")
		} else {
			b.WriteString(o.Body + "\n")
		}
		b.WriteString("endobj\n")
	}
	trailer := f.Trailer
	if !f.NoID {
		trailer += " /ID [<0123456789ABCDEF0123456789ABCDEF> <0123456789ABCDEF0123456789ABCDEF>]"
	}
	size := len(f.Objects) + 1
	xrefOff := b.Len()
	if f.XRefStream {
		size++
		var data bytes.Buffer
		data.Write([]byte{0, 0, 0, 0xFF, 0xFF})
		for i := 1; i < size-1; i++ {
			off := offsets[i]
			data.Write([]byte{1, byte(off >> 16), byte(off >> 8), byte(off), 0})
		}
		off := xrefOff
		data.Write([]byte{1, byte(off >> 16), byte(off >> 8), byte(off), 0})
		fmt.Fprintf(&b, "%d 0 obj\n<</Type /XRef /Size %d /W [1 3 1] %s /Length %d>>\nstream\n", size-1, size, trailer, data.Len())
		b.Write(data.Bytes())
		b.WriteString("\nendstream\nendobj\n")
	} else {
		eol := f.XRefKeywordEOL
		if eol == "" {
			eol = "\n"
		}
		fmt.Fprintf(&b, "xref%s0 %d\n0000000000 65535 f\r\n", eol, size)
		for i := 1; i < size; i++ {
			fmt.Fprintf(&b, "%010d 00000 n\r\n", offsets[i])
		}
		fmt.Fprintf(&b, "trailer\n<</Size %d %s>>\n", size, trailer)
	}
	fmt.Fprintf(&b, "startxref\n%d\n%%%%EOF\n", xrefOff)
	b.WriteString(f.PostEOF)
	return b.Bytes()
}

// AppendUpdate appends an incremental update to a file written by
// [File.Bytes]: the given objects (number → body; streams use
// [Object.Stream]) and a new trailer with /Prev. root is the catalog
// reference used in the new trailer.
func AppendUpdate(base []byte, objs []*Object, trailer string) []byte {
	prevOff := StartXRef(base)
	var b bytes.Buffer
	b.Write(base)
	if !bytes.HasSuffix(base, []byte("\n")) {
		b.WriteByte('\n')
	}
	offsets := map[int]int{}
	maxNum := 0
	for _, o := range objs {
		offsets[o.Num] = b.Len()
		maxNum = max(maxNum, o.Num)
		fmt.Fprintf(&b, "%d %d obj\n", o.Num, o.Gen)
		if o.Stream != nil {
			body := strings.TrimSuffix(strings.TrimSpace(o.Body), ">>")
			fmt.Fprintf(&b, "%s /Length %d>>\nstream\n", body, len(o.Stream))
			b.Write(o.Stream)
			b.WriteString("\nendstream\n")
		} else {
			b.WriteString(o.Body + "\n")
		}
		b.WriteString("endobj\n")
	}
	xrefOff := b.Len()
	b.WriteString("xref\n")
	for _, o := range objs {
		fmt.Fprintf(&b, "%d 1\n%010d %05d n\r\n", o.Num, offsets[o.Num], o.Gen)
	}
	size := maxNum + 1
	if i := bytes.LastIndex(base, []byte("/Size ")); i >= 0 {
		var s int
		if fields := strings.Fields(string(base[i+6:])); len(fields) > 0 {
			fmt.Sscan(fields[0], &s)
		}
		size = max(size, s)
	}
	fmt.Fprintf(&b, "trailer\n<</Size %d /Prev %d %s>>\nstartxref\n%d\n%%%%EOF\n", size, prevOff, trailer, xrefOff)
	return b.Bytes()
}
