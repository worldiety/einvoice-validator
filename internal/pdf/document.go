package pdf

import (
	"bytes"
	"errors"
	"fmt"
	"iter"
	"maps"
	"slices"
	"strconv"

	"github.com/worldiety/einvoice-validator/internal/report"
)

// ErrNotPDF is returned by [Open] for data without a PDF header.
var ErrNotPDF = errors.New("not a PDF file: no %PDF- header")

// Limits bound the resources spent on a document. Zero fields take the
// value of [DefaultLimits].
type Limits struct {
	// MaxDepth limits the nesting of arrays and dictionaries.
	MaxDepth int
	// MaxObjects limits the number of cross-reference entries.
	MaxObjects int
	// MaxStreamSize limits the decoded size of a single stream.
	MaxStreamSize int64
	// MaxXRefSections limits the number of cross-reference sections
	// followed through Prev links.
	MaxXRefSections int
	// MaxTreeDepth limits the depth of page, name and number trees.
	MaxTreeDepth int
	// MaxPages limits the number of pages.
	MaxPages int
	// MaxTreeEntries limits the number of entries read from a name or
	// number tree.
	MaxTreeEntries int
}

// DefaultLimits are the limits used for zero fields of [Limits].
var DefaultLimits = Limits{
	MaxDepth:        256,
	MaxObjects:      10_000_000,
	MaxStreamSize:   256 << 20,
	MaxXRefSections: 1000,
	MaxTreeDepth:    64,
	MaxPages:        100_000,
	MaxTreeEntries:  1_000_000,
}

func (l Limits) withDefaults() Limits {
	d := DefaultLimits
	if l.MaxDepth > 0 {
		d.MaxDepth = l.MaxDepth
	}
	if l.MaxObjects > 0 {
		d.MaxObjects = l.MaxObjects
	}
	if l.MaxStreamSize > 0 {
		d.MaxStreamSize = l.MaxStreamSize
	}
	if l.MaxXRefSections > 0 {
		d.MaxXRefSections = l.MaxXRefSections
	}
	if l.MaxTreeDepth > 0 {
		d.MaxTreeDepth = l.MaxTreeDepth
	}
	if l.MaxPages > 0 {
		d.MaxPages = l.MaxPages
	}
	if l.MaxTreeEntries > 0 {
		d.MaxTreeEntries = l.MaxTreeEntries
	}
	return d
}

// Options configure [Open].
type Options struct {
	Limits Limits
}

// Header describes the file header.
type Header struct {
	// Offset is the byte offset of "%PDF-".
	Offset int64
	// Line is the header line without its end-of-line marker.
	Line string
	// Version is the version number following "%PDF-", e.g. "1.7".
	Version string
	// Comment holds up to four bytes following the "%" of the comment line
	// after the header; nil if the line after the header does not start
	// with "%" directly after a single end-of-line marker.
	Comment []byte
}

// XRefSection describes one cross-reference section of the file.
type XRefSection struct {
	// Offset is the file offset of the section (the xref keyword or the
	// cross-reference stream object).
	Offset int64
	// Stream reports a cross-reference stream.
	Stream bool
	// KeywordEOL reports that the xref keyword is followed by a single
	// end-of-line marker and the first subsection header (classic tables
	// only).
	KeywordEOL bool
	// Trailer is the trailer dictionary (the stream dictionary for
	// cross-reference streams).
	Trailer Dict
}

// Indirect is an indirect object as found in the file.
type Indirect struct {
	Ref    Ref
	Object Object
	// Offset of the object header in the file, or -1 for objects stored
	// in object streams.
	Offset int64
	// ObjectStream is the number of the containing object stream, or 0.
	ObjectStream int
	// SpacingCompliant reports the object header and trailer layout
	// required by PDF/A (ISO 19005-2/3, 6.1.9): single white-space
	// characters between number, generation and obj, and end-of-line
	// markers before the object number and endobj and after obj and
	// endobj. Always true for objects in object streams.
	SpacingCompliant bool
}

type xrefEntry struct {
	kind   byte  // 0 free, 1 in use, 2 compressed
	offset int64 // file offset, or object stream number
	gen    int   // generation, or index within the object stream
}

// Document is a parsed PDF file. Objects are loaded lazily. A Document is
// not safe for concurrent use.
type Document struct {
	data   []byte
	limits Limits

	header        Header
	postEOF       int64
	sections      []XRefSection
	trailer       Dict
	xref          map[int]xrefEntry
	scanned       map[int]xrefEntry
	reconstructed bool
	encrypted     bool

	cache   map[int]*Indirect
	loading map[int]bool
	objStms map[int]*objStm

	findings []report.Finding
	seen     map[string]bool
}

type objStm struct {
	nums  []int
	offs  []int
	data  []byte
	first int
	// index maps object numbers to positions; built on the first lookup
	// whose xref index does not match
	index map[int]int
}

// Open parses the structure of a PDF file: header, cross-reference
// sections and trailer. A broken cross-reference table is reconstructed by
// scanning the file for objects; this is reported as a finding. Open
// returns an error only if data is not a PDF file or no catalog can be
// found.
func Open(data []byte, opts Options) (*Document, error) {
	d := &Document{
		data:    data,
		limits:  opts.Limits.withDefaults(),
		xref:    map[int]xrefEntry{},
		cache:   map[int]*Indirect{},
		loading: map[int]bool{},
		objStms: map[int]*objStm{},
		seen:    map[string]bool{},
	}
	if err := d.readHeader(); err != nil {
		return nil, err
	}
	d.readPostEOF()
	if err := d.readXRef(); err != nil {
		d.problem(report.Warning, "PDF-XREF", -1, "cross-reference information is broken (%v); the object table was reconstructed by scanning the file", err)
		d.reconstruct()
	}
	// objects loaded while the table was incomplete may be wrong
	d.cache = map[int]*Indirect{}
	d.objStms = map[int]*objStm{}
	if _, ok := d.Resolve(d.trailer.Get("Root")).(Dict); !ok && !d.reconstructed {
		d.problem(report.Warning, "PDF-XREF", -1, "the trailer does not reference a catalog; the object table was reconstructed by scanning the file")
		d.reconstruct()
	}
	if _, ok := d.Resolve(d.trailer.Get("Root")).(Dict); !ok {
		if ref, ok := d.findCatalog(); ok {
			if d.trailer == nil {
				d.trailer = Dict{}
			}
			d.trailer["Root"] = ref
		} else {
			return nil, errors.New("no document catalog found")
		}
	}
	d.encrypted = d.trailer.Has("Encrypt")
	return d, nil
}

// problem records a finding of the PDF layer once per message.
func (d *Document) problem(sev report.Severity, id string, off int64, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if d.seen[id+msg] {
		return
	}
	d.seen[id+msg] = true
	loc := ""
	if off >= 0 {
		loc = "offset " + strconv.FormatInt(off, 10)
	}
	if len(d.findings) > 1000 {
		return
	}
	d.findings = append(d.findings, report.Finding{Source: report.SourcePDF, Severity: sev, RuleID: id, Message: msg, Location: loc})
}

// Findings returns the problems found while reading the file so far, such
// as a reconstructed cross-reference table, unreadable objects or streams
// that cannot be decoded.
func (d *Document) Findings() []report.Finding { return slices.Clone(d.findings) }

// Data returns the bytes of the file.
func (d *Document) Data() []byte { return d.data }

// Limits returns the effective limits.
func (d *Document) Limits() Limits { return d.limits }

// Header returns the file header.
func (d *Document) Header() Header { return d.header }

// PostEOFBytes returns the number of bytes after the last %%EOF marker,
// a single end-of-line marker excluded, or -1 if the file has no %%EOF
// marker.
func (d *Document) PostEOFBytes() int64 { return d.postEOF }

// XRefSections returns the cross-reference sections in the order they
// were read (newest first). It is empty if the table was reconstructed.
func (d *Document) XRefSections() []XRefSection { return d.sections }

// Reconstructed reports that the cross-reference information was rebuilt
// by scanning the file.
func (d *Document) Reconstructed() bool { return d.reconstructed }

// Trailer returns the trailer dictionary of the newest section, with
// entries missing there taken from older sections.
func (d *Document) Trailer() Dict { return d.trailer }

// Encrypted reports a trailer with an Encrypt entry. Strings and streams
// of encrypted documents are not decrypted.
func (d *Document) Encrypted() bool { return d.encrypted }

// Catalog returns the document catalog.
func (d *Document) Catalog() Dict {
	c, _ := d.Resolve(d.trailer.Get("Root")).(Dict)
	return c
}

// Info returns the document information dictionary, or nil.
func (d *Document) Info() Dict {
	i, _ := d.Resolve(d.trailer.Get("Info")).(Dict)
	return i
}

func (d *Document) readHeader() error {
	head := d.data[:min(len(d.data), 1024)]
	idx := bytes.Index(head, []byte("%PDF-"))
	if idx < 0 {
		return ErrNotPDF
	}
	h := Header{Offset: int64(idx)}
	end := idx
	for end < len(d.data) && d.data[end] != '\r' && d.data[end] != '\n' {
		end++
	}
	h.Line = string(d.data[idx:end])
	v := d.data[idx+5 : end]
	vEnd := 0
	for vEnd < len(v) && !isWhite(v[vEnd]) && v[vEnd] != '%' {
		vEnd++
	}
	h.Version = string(v[:vEnd])
	p := end
	switch {
	case bytes.HasPrefix(d.data[p:], []byte("\r\n")):
		p += 2
	case p < len(d.data):
		p++
	}
	if p < len(d.data) && d.data[p] == '%' {
		h.Comment = bytes.Clone(d.data[p+1 : min(p+5, len(d.data))])
	}
	d.header = h
	return nil
}

func (d *Document) readPostEOF() {
	idx := bytes.LastIndex(d.data, []byte("%%EOF"))
	if idx < 0 {
		d.postEOF = -1
		return
	}
	rest := d.data[idx+5:]
	switch {
	case bytes.HasPrefix(rest, []byte("\r\n")):
		rest = rest[2:]
	case len(rest) > 0 && (rest[0] == '\r' || rest[0] == '\n'):
		rest = rest[1:]
	}
	d.postEOF = int64(len(rest))
}

// startXRef returns the offset given after the last startxref keyword.
func (d *Document) startXRef() (int64, error) {
	idx := bytes.LastIndex(d.data, []byte("startxref"))
	if idx < 0 {
		return 0, errors.New("startxref not found")
	}
	p := newParser(d.data, idx+len("startxref"), d.limits.MaxDepth)
	p.skipWS()
	tok := p.regular()
	off, err := strconv.ParseInt(string(tok), 10, 64)
	if err != nil || off < 0 || off >= int64(len(d.data)) {
		return 0, fmt.Errorf("invalid startxref offset %q", tok)
	}
	return off, nil
}

func (d *Document) readXRef() error {
	off, err := d.startXRef()
	if err != nil {
		return err
	}
	visited := map[int64]bool{}
	first := true
	for {
		if visited[off] {
			d.problem(report.Warning, "PDF-XREF", off, "loop in the Prev chain of cross-reference sections")
			break
		}
		if len(d.sections) >= d.limits.MaxXRefSections {
			return &LimitError{Msg: fmt.Sprintf("more than %d cross-reference sections", d.limits.MaxXRefSections)}
		}
		visited[off] = true
		sec, entries, err := d.readSection(off)
		if err != nil {
			if first {
				return err
			}
			d.problem(report.Warning, "PDF-XREF", off, "cannot read the cross-reference section referenced by Prev: %v", err)
			d.fillFromScan()
			break
		}
		first = false
		d.sections = append(d.sections, sec)
		// hybrid file: the XRefStm entries take precedence over the
		// entries of this table, but not over newer sections
		if !sec.Stream {
			if xo, ok := AsInt(sec.Trailer.Get("XRefStm")); ok && xo > 0 && xo < int64(len(d.data)) && !visited[xo] {
				visited[xo] = true
				xsec, xentries, err := d.readSection(xo)
				if err == nil && xsec.Stream {
					for n, e := range xentries {
						if cur, ok := entries[n]; !ok || cur.kind == 0 {
							entries[n] = e
						}
					}
				} else {
					d.problem(report.Warning, "PDF-XREF", xo, "cannot read the cross-reference stream referenced by XRefStm")
				}
			}
		}
		for n, e := range entries {
			if _, ok := d.xref[n]; !ok {
				d.xref[n] = e
			}
		}
		if len(d.xref) > d.limits.MaxObjects {
			return &LimitError{Msg: fmt.Sprintf("more than %d objects", d.limits.MaxObjects)}
		}
		if d.trailer == nil {
			d.trailer = maps.Clone(sec.Trailer)
		} else {
			for k, v := range sec.Trailer {
				if _, ok := d.trailer[k]; !ok && k != "Prev" && k != "XRefStm" {
					d.trailer[k] = v
				}
			}
		}
		prev, ok := AsInt(sec.Trailer.Get("Prev"))
		if !ok {
			break
		}
		if prev < 0 || prev >= int64(len(d.data)) {
			d.problem(report.Warning, "PDF-XREF", off, "invalid Prev offset %d", prev)
			d.fillFromScan()
			break
		}
		off = prev
	}
	return nil
}

// readSection reads a classic cross-reference table with its trailer or a
// cross-reference stream at off.
func (d *Document) readSection(off int64) (XRefSection, map[int]xrefEntry, error) {
	p := newParser(d.data, int(off), d.limits.MaxDepth)
	p.skipWS()
	if bytes.HasPrefix(d.data[p.pos:], []byte("xref")) {
		return d.readTable(p)
	}
	// with a header at a non-zero offset, offsets may be relative to it
	ind, err := d.parseIndirectAt(int64(p.pos), -1)
	if err != nil && d.header.Offset > 0 && off+d.header.Offset < int64(len(d.data)) {
		ind, err = d.parseIndirectAt(off+d.header.Offset, -1)
	}
	if err != nil {
		return XRefSection{}, nil, err
	}
	s, ok := ind.Object.(*Stream)
	if !ok || s.Dict.Get("Type") != Name("XRef") {
		return XRefSection{}, nil, errors.New("no cross-reference table or stream at the startxref offset")
	}
	entries, err := d.readXRefStream(s)
	if err != nil {
		return XRefSection{}, nil, err
	}
	return XRefSection{Offset: off, Stream: true, Trailer: s.Dict}, entries, nil
}

func (d *Document) readTable(p *parser) (XRefSection, map[int]xrefEntry, error) {
	sec := XRefSection{Offset: int64(p.pos)}
	p.pos += 4
	// a single EOL marker followed by the subsection header
	q := p.pos
	switch {
	case bytes.HasPrefix(d.data[q:], []byte("\r\n")):
		q += 2
	case q < len(d.data) && (d.data[q] == '\r' || d.data[q] == '\n'):
		q++
	default:
		q = -1
	}
	sec.KeywordEOL = q >= 0 && q < len(d.data) && isDigit(d.data[q])
	entries := map[int]xrefEntry{}
	for {
		p.skipWS()
		if bytes.HasPrefix(d.data[p.pos:], []byte("trailer")) {
			p.pos += len("trailer")
			break
		}
		startTok := p.regular()
		p.skipWS()
		countTok := p.regular()
		start, err1 := strconv.Atoi(string(startTok))
		count, err2 := strconv.Atoi(string(countTok))
		if err1 != nil || err2 != nil || start < 0 || count < 0 {
			return sec, nil, &SyntaxError{Offset: int64(p.pos), Msg: "invalid cross-reference subsection header"}
		}
		if count > d.limits.MaxObjects || len(entries)+count > d.limits.MaxObjects {
			return sec, nil, &LimitError{Msg: fmt.Sprintf("more than %d cross-reference entries", d.limits.MaxObjects)}
		}
		for i := range count {
			p.skipWS()
			offTok := p.regular()
			p.skipWS()
			genTok := p.regular()
			p.skipWS()
			typTok := p.regular()
			o, err1 := strconv.ParseInt(string(offTok), 10, 64)
			g, err2 := strconv.Atoi(string(genTok))
			if err1 != nil || err2 != nil || len(typTok) != 1 || (typTok[0] != 'n' && typTok[0] != 'f') {
				return sec, nil, &SyntaxError{Offset: int64(p.pos), Msg: "invalid cross-reference entry"}
			}
			num := start + i
			// a common writer bug: the subsection starts at 1 but lists
			// the free head of object 0
			if i == 0 && start == 1 && typTok[0] == 'f' && g == 65535 {
				start = 0
				num = 0
			}
			if _, dup := entries[num]; dup {
				continue
			}
			if typTok[0] == 'n' {
				entries[num] = xrefEntry{kind: 1, offset: o, gen: g}
			} else {
				entries[num] = xrefEntry{kind: 0, gen: g}
			}
		}
	}
	tr, err := p.parseObject()
	trailer, ok := tr.(Dict)
	if !ok {
		if err == nil {
			err = errors.New("trailer is not a dictionary")
		}
		return sec, nil, fmt.Errorf("invalid trailer: %w", err)
	}
	sec.Trailer = trailer
	return sec, entries, nil
}

func (d *Document) readXRefStream(s *Stream) (map[int]xrefEntry, error) {
	w, ok := s.Dict.Get("W").(Array)
	if !ok || len(w) < 3 {
		return nil, errors.New("cross-reference stream without valid W")
	}
	var widths [3]int
	total := 0
	for i := range 3 {
		v, ok := AsInt(w[i])
		if !ok || v < 0 || v > 8 {
			return nil, errors.New("cross-reference stream with invalid W")
		}
		widths[i] = int(v)
		total += int(v)
	}
	if total == 0 {
		return nil, errors.New("cross-reference stream with invalid W")
	}
	size, _ := AsInt(s.Dict.Get("Size"))
	var index []int64
	if idx, ok := s.Dict.Get("Index").(Array); ok {
		for _, e := range idx {
			v, _ := AsInt(e)
			index = append(index, v)
		}
	} else {
		index = []int64{0, size}
	}
	// the entries of a cross-reference stream dictionary are direct
	data, err := d.decode(s, func(o Object) Object { return o }, nil)
	if err != nil {
		return nil, fmt.Errorf("cannot decode cross-reference stream: %w", err)
	}
	entries := map[int]xrefEntry{}
	pos := 0
	field := func(width int, def int64) int64 {
		if width == 0 {
			return def
		}
		var v int64
		for range width {
			v = v<<8 | int64(data[pos])
			pos++
		}
		return v
	}
	for i := 0; i+1 < len(index); i += 2 {
		start, count := index[i], index[i+1]
		if start < 0 || count < 0 || count > int64(d.limits.MaxObjects) || int64(len(entries))+count > int64(d.limits.MaxObjects) {
			return nil, &LimitError{Msg: "too many cross-reference stream entries"}
		}
		for j := range count {
			if pos+total > len(data) {
				return entries, nil
			}
			typ := field(widths[0], 1)
			f2 := field(widths[1], 0)
			f3 := field(widths[2], 0)
			num := int(start + j)
			if _, dup := entries[num]; dup {
				continue
			}
			switch typ {
			case 0:
				entries[num] = xrefEntry{kind: 0, gen: int(f3)}
			case 1:
				entries[num] = xrefEntry{kind: 1, offset: f2, gen: int(f3)}
			case 2:
				entries[num] = xrefEntry{kind: 2, offset: f2, gen: int(f3)}
			}
		}
	}
	return entries, nil
}

// fillFromScan adds scanned objects for numbers missing in the table.
func (d *Document) fillFromScan() {
	for n, e := range d.scan() {
		if _, ok := d.xref[n]; !ok {
			d.xref[n] = e
		}
	}
}

// reconstruct rebuilds the object table and the trailer by scanning.
func (d *Document) reconstruct() {
	d.reconstructed = true
	d.xref = maps.Clone(d.scan())
	d.cache = map[int]*Indirect{}
	d.objStms = map[int]*objStm{}
	trailer := Dict{}
	// classic trailers, the last one wins
	for idx := 0; ; {
		i := bytes.Index(d.data[idx:], []byte("trailer"))
		if i < 0 {
			break
		}
		idx += i + len("trailer")
		p := newParser(d.data, idx, d.limits.MaxDepth)
		if t, err := p.parseObject(); err == nil {
			if td, ok := t.(Dict); ok {
				for k, v := range td {
					trailer[k] = v
				}
			}
		}
	}
	// cross-reference streams
	for _, n := range slices.Sorted(maps.Keys(d.xref)) {
		e := d.xref[n]
		if e.kind != 1 {
			continue
		}
		ind, err := d.load(n)
		if err != nil || ind == nil {
			continue
		}
		if s, ok := ind.Object.(*Stream); ok && s.Dict.Get("Type") == Name("XRef") {
			for _, k := range []Name{"Root", "Info", "ID", "Encrypt"} {
				if v, ok := s.Dict[k]; ok {
					trailer[k] = v
				}
			}
		}
	}
	delete(trailer, "Prev")
	delete(trailer, "XRefStm")
	d.trailer = trailer
	d.sections = nil
}

// findCatalog searches all objects for a catalog dictionary.
func (d *Document) findCatalog() (Ref, bool) {
	for _, n := range slices.Sorted(maps.Keys(d.xref)) {
		ind, err := d.load(n)
		if err != nil || ind == nil {
			continue
		}
		if dict, ok := ind.Object.(Dict); ok && dict.Get("Type") == Name("Catalog") {
			return ind.Ref, true
		}
	}
	return Ref{}, false
}

// scan finds all "n g obj" headers in the file. Later definitions win.
// Objects of object streams are added for numbers without a direct
// definition.
func (d *Document) scan() map[int]xrefEntry {
	if d.scanned != nil {
		return d.scanned
	}
	res := map[int]xrefEntry{}
	data := d.data
	for idx := 0; idx < len(data); {
		i := bytes.Index(data[idx:], []byte("obj"))
		if i < 0 {
			break
		}
		pos := idx + i
		idx = pos + 3
		if pos+3 < len(data) && isRegular(data[pos+3]) {
			continue
		}
		// walk back: white space, generation digits, white space, number digits
		j := pos - 1
		ws := 0
		for j >= 0 && isWhite(data[j]) && ws < 8 {
			j--
			ws++
		}
		if ws == 0 {
			continue
		}
		genEnd := j + 1
		for j >= 0 && isDigit(data[j]) && genEnd-j <= 5 {
			j--
		}
		genStart := j + 1
		if genStart == genEnd {
			continue
		}
		ws = 0
		for j >= 0 && isWhite(data[j]) && ws < 8 {
			j--
			ws++
		}
		if ws == 0 {
			continue
		}
		numEnd := j + 1
		for j >= 0 && isDigit(data[j]) && numEnd-j <= 10 {
			j--
		}
		numStart := j + 1
		if numStart == numEnd || (j >= 0 && isRegular(data[j])) {
			continue
		}
		num, err1 := strconv.Atoi(string(data[numStart:numEnd]))
		gen, err2 := strconv.Atoi(string(data[genStart:genEnd]))
		if err1 != nil || err2 != nil || num <= 0 {
			continue
		}
		res[num] = xrefEntry{kind: 1, offset: int64(numStart), gen: gen}
		if len(res) > d.limits.MaxObjects {
			break
		}
	}
	d.scanned = res
	// members of object streams; references are not resolved here to keep
	// the scan independent of the (broken) table
	direct := func(o Object) Object { return o }
	for _, n := range slices.Sorted(maps.Keys(res)) {
		if !d.looksLikeObjStm(res[n].offset) {
			continue
		}
		ind, err := d.parseIndirectAt(res[n].offset, n)
		if err != nil {
			continue
		}
		s, ok := ind.Object.(*Stream)
		if !ok || s.Dict.Get("Type") != Name("ObjStm") {
			continue
		}
		os, err := d.parseObjStm(s, direct)
		if err != nil {
			continue
		}
		for i, m := range os.nums {
			if _, ok := res[m]; !ok {
				res[m] = xrefEntry{kind: 2, offset: int64(n), gen: i}
			}
		}
	}
	return res
}

// looksLikeObjStm cheaply checks whether the object at off mentions
// /ObjStm before its stream data.
func (d *Document) looksLikeObjStm(off int64) bool {
	head := d.data[off:min(int64(len(d.data)), off+2048)]
	if i := bytes.Index(head, []byte("stream")); i >= 0 {
		head = head[:i]
	}
	return bytes.Contains(head, []byte("/ObjStm"))
}

// Get loads the object with the given reference. A missing or free object
// yields Null.
func (d *Document) Get(r Ref) (Object, error) {
	ind, err := d.load(r.Num)
	if err != nil {
		return Null{}, err
	}
	if ind == nil {
		return Null{}, nil
	}
	return ind.Object, nil
}

// Indirect loads an indirect object with its file facts. It returns nil
// for missing and free objects.
func (d *Document) Indirect(num int) (*Indirect, error) { return d.load(num) }

// Resolve follows references until a direct object is reached. Missing
// objects and reference cycles yield Null.
func (d *Document) Resolve(o Object) Object {
	for range 32 {
		r, ok := o.(Ref)
		if !ok {
			return o
		}
		v, err := d.Get(r)
		if err != nil {
			return Null{}
		}
		o = v
	}
	return Null{}
}

// ObjectNumbers returns the numbers of all objects in use according to the
// cross-reference information, sorted.
func (d *Document) ObjectNumbers() []int {
	var nums []int
	for n, e := range d.xref {
		if e.kind != 0 && n > 0 {
			nums = append(nums, n)
		}
	}
	slices.Sort(nums)
	return nums
}

// Objects iterates all objects in use, in object number order. Objects
// that cannot be read are skipped and reported as findings.
func (d *Document) Objects() iter.Seq[*Indirect] {
	return func(yield func(*Indirect) bool) {
		for _, n := range d.ObjectNumbers() {
			ind, err := d.load(n)
			if err != nil || ind == nil {
				continue
			}
			if !yield(ind) {
				return
			}
		}
	}
}

func (d *Document) load(num int) (*Indirect, error) {
	if ind, ok := d.cache[num]; ok {
		return ind, nil
	}
	if d.loading[num] {
		return nil, fmt.Errorf("object %d references itself while loading", num)
	}
	e, ok := d.xref[num]
	if !ok || e.kind == 0 {
		return nil, nil
	}
	d.loading[num] = true
	defer delete(d.loading, num)
	var ind *Indirect
	var err error
	switch e.kind {
	case 1:
		ind, err = d.parseIndirectAt(e.offset, num)
		if err != nil && d.header.Offset > 0 {
			if ind2, err2 := d.parseIndirectAt(e.offset+d.header.Offset, num); err2 == nil {
				ind, err = ind2, nil
			}
		}
		if err != nil && !d.reconstructed {
			if se, ok := d.scan()[num]; ok && se.kind == 1 && se.offset != e.offset {
				if ind2, err2 := d.parseIndirectAt(se.offset, num); err2 == nil {
					d.problem(report.Warning, "PDF-XREF", e.offset, "the cross-reference entry of object %d points to a wrong offset", num)
					ind, err = ind2, nil
				}
			}
		}
	case 2:
		ind, err = d.loadFromObjStm(num, int(e.offset), e.gen)
	}
	if err != nil {
		d.problem(report.Error, "PDF-OBJECT", -1, "cannot read object %d: %v", num, err)
		var le *LimitError
		if errors.As(err, &le) {
			return nil, err
		}
		// cache the failure as a missing object
		d.cache[num] = nil
		return nil, err
	}
	d.cache[num] = ind
	return ind, nil
}

// parseIndirectAt parses "num gen obj ... endobj" at off. If want >= 0 the
// object number must match.
func (d *Document) parseIndirectAt(off int64, want int) (*Indirect, error) {
	if off < 0 || off >= int64(len(d.data)) {
		return nil, fmt.Errorf("offset %d outside the file", off)
	}
	data := d.data
	p := newParser(data, int(off), d.limits.MaxDepth)
	p.maxStringLen = int(min(d.limits.MaxStreamSize, 1<<30))
	compliant := off == 0 || data[off-1] == '\r' || data[off-1] == '\n'
	numTok := p.regular()
	if !isAllDigits(numTok) {
		return nil, &SyntaxError{Offset: off, Msg: "expected object number"}
	}
	ws := p.pos
	p.skipWS()
	if p.pos-ws != 1 {
		compliant = false
	}
	genTok := p.regular()
	if !isAllDigits(genTok) {
		return nil, &SyntaxError{Offset: off, Msg: "expected generation number"}
	}
	ws = p.pos
	p.skipWS()
	if p.pos-ws != 1 {
		compliant = false
	}
	if !bytes.HasPrefix(data[p.pos:], []byte("obj")) {
		return nil, &SyntaxError{Offset: off, Msg: "expected obj keyword"}
	}
	p.pos += 3
	if p.pos >= len(data) || (data[p.pos] != '\r' && data[p.pos] != '\n') {
		compliant = false
	}
	num, err1 := strconv.Atoi(string(numTok))
	gen, err2 := strconv.Atoi(string(genTok))
	if err1 != nil || err2 != nil {
		return nil, &SyntaxError{Offset: off, Msg: "invalid object number"}
	}
	if want >= 0 && num != want {
		return nil, &SyntaxError{Offset: off, Msg: fmt.Sprintf("found object %d instead of %d", num, want)}
	}
	ref := Ref{Num: num, Gen: gen}
	obj, err := p.parseObject()
	if err == errKeyword {
		kw := string(p.keyword)
		if kw == "endobj" {
			p.pos -= len(p.keyword)
			obj = Null{}
			err = nil
		} else {
			return nil, &SyntaxError{Offset: int64(p.pos), Msg: fmt.Sprintf("unexpected keyword %q in object %d", kw, num)}
		}
	}
	if err != nil {
		var le *LimitError
		if errors.As(err, &le) || obj == nil {
			return nil, err
		}
		d.problem(report.Warning, "PDF-SYNTAX", int64(off), "object %d: %v", num, err)
	}
	if dict, ok := obj.(Dict); ok && p.peekKeyword("stream") {
		p.skipWS()
		p.pos += len("stream")
		s, err := d.readStreamData(p, dict, ref)
		if err != nil {
			return nil, err
		}
		obj = s
	}
	// endobj
	save := p.pos
	p.skipWS()
	if bytes.HasPrefix(data[p.pos:], []byte("endobj")) {
		if p.pos == 0 || (data[p.pos-1] != '\r' && data[p.pos-1] != '\n') {
			compliant = false
		}
		after := p.pos + len("endobj")
		if after < len(data) && data[after] != '\r' && data[after] != '\n' {
			compliant = false
		}
	} else {
		p.pos = save
		compliant = false
	}
	return &Indirect{Ref: ref, Object: obj, Offset: off, SpacingCompliant: compliant}, nil
}

// readStreamData reads the data following the stream keyword and records
// the syntax facts PDF/A checks.
func (d *Document) readStreamData(p *parser, dict Dict, ref Ref) (*Stream, error) {
	data := d.data
	s := &Stream{Dict: dict, Ref: ref, Length: -1}
	pos := p.pos
	switch {
	case bytes.HasPrefix(data[pos:], []byte("\r\n")):
		s.KeywordEOL = true
		pos += 2
	case pos < len(data) && data[pos] == '\n':
		s.KeywordEOL = true
		pos++
	case pos < len(data) && data[pos] == '\r':
		pos++
	default:
		for pos < len(data) && (data[pos] == ' ' || data[pos] == '\t') {
			pos++
		}
		if bytes.HasPrefix(data[pos:], []byte("\r\n")) {
			pos += 2
		} else if pos < len(data) && (data[pos] == '\n' || data[pos] == '\r') {
			pos++
		}
	}
	s.Offset = int64(pos)
	lengthObj := dict.Get("Length")
	if r, ok := lengthObj.(Ref); ok {
		if v, err := d.Get(r); err == nil {
			lengthObj = v
		}
	}
	if l, ok := AsInt(lengthObj); ok && l >= 0 {
		s.Length = l
	}
	end := -1 // end of the data (exclusive), before the EOL preceding endstream
	if s.Length >= 0 && int64(pos)+s.Length <= int64(len(data)) {
		q := pos + int(s.Length)
		rest := data[q:]
		switch {
		case bytes.HasPrefix(rest, []byte("\r\nendstream")):
			end, s.EndKeywordEOL = q, true
		case bytes.HasPrefix(rest, []byte("\nendstream")), bytes.HasPrefix(rest, []byte("\rendstream")):
			end, s.EndKeywordEOL = q, true
		}
	}
	var endKw int
	if end >= 0 {
		endKw = bytes.Index(data[end:], []byte("endstream")) + end
	} else {
		i := bytes.Index(data[pos:], []byte("endstream"))
		if i < 0 {
			// no endstream: take Length bytes, or everything
			end = len(data)
			if s.Length >= 0 && int64(pos)+s.Length <= int64(len(data)) {
				end = pos + int(s.Length)
			}
			d.problem(report.Error, "PDF-SYNTAX", int64(pos), "stream of object %s has no endstream keyword", ref)
			s.Raw = data[pos:end]
			s.RealLength = int64(end - pos)
			p.pos = end
			return s, nil
		}
		endKw = pos + i
		end = endKw
		switch {
		case end-2 >= pos && data[end-2] == '\r' && data[end-1] == '\n':
			end -= 2
			s.EndKeywordEOL = true
		case end-1 >= pos && (data[end-1] == '\n' || data[end-1] == '\r'):
			end--
			s.EndKeywordEOL = true
		}
	}
	s.RealLength = int64(end - pos)
	s.Raw = data[pos:end]
	p.pos = endKw + len("endstream")
	return s, nil
}

func (d *Document) loadFromObjStm(num, stmNum, index int) (*Indirect, error) {
	os, err := d.objStm(stmNum)
	if err != nil {
		return nil, err
	}
	i := index
	if i < 0 || i >= len(os.nums) || os.nums[i] != num {
		if os.index == nil {
			os.index = make(map[int]int, len(os.nums))
			for j, n := range os.nums {
				if _, dup := os.index[n]; !dup {
					os.index[n] = j
				}
			}
		}
		var ok bool
		if i, ok = os.index[num]; !ok {
			return nil, fmt.Errorf("object %d not found in object stream %d", num, stmNum)
		}
	}
	start := os.first + os.offs[i]
	if start < 0 || start >= len(os.data) {
		return nil, fmt.Errorf("invalid offset of object %d in object stream %d", num, stmNum)
	}
	p := newParser(os.data, start, d.limits.MaxDepth)
	obj, err := p.parseObject()
	if err == errKeyword {
		obj, err = Null{}, nil
	}
	if err != nil {
		var le *LimitError
		if errors.As(err, &le) || obj == nil {
			return nil, err
		}
	}
	return &Indirect{Ref: Ref{Num: num}, Object: obj, Offset: -1, ObjectStream: stmNum, SpacingCompliant: true}, nil
}

func (d *Document) objStm(num int) (*objStm, error) {
	if os, ok := d.objStms[num]; ok {
		if os == nil {
			return nil, fmt.Errorf("object stream %d is invalid", num)
		}
		return os, nil
	}
	d.objStms[num] = nil
	e, ok := d.xref[num]
	if !ok || e.kind != 1 {
		return nil, fmt.Errorf("object stream %d not found", num)
	}
	ind, err := d.load(num)
	if err != nil || ind == nil {
		return nil, fmt.Errorf("object stream %d cannot be read", num)
	}
	s, ok := ind.Object.(*Stream)
	if !ok {
		return nil, fmt.Errorf("object %d is not an object stream", num)
	}
	os, err := d.parseObjStm(s, d.Resolve)
	if err != nil {
		return nil, err
	}
	d.objStms[num] = os
	return os, nil
}

func (d *Document) parseObjStm(s *Stream, resolve func(Object) Object) (*objStm, error) {
	n, ok1 := AsInt(resolve(s.Dict.Get("N")))
	first, ok2 := AsInt(resolve(s.Dict.Get("First")))
	if !ok1 || !ok2 || n < 0 || first < 0 || n > int64(d.limits.MaxObjects) {
		return nil, errors.New("object stream without valid N and First")
	}
	data, err := d.decode(s, resolve, nil)
	if err != nil {
		return nil, err
	}
	if first > int64(len(data)) {
		return nil, errors.New("object stream First beyond the data")
	}
	os := &objStm{data: data, first: int(first)}
	p := newParser(data[:first], 0, d.limits.MaxDepth)
	for range n {
		p.skipWS()
		a := p.regular()
		p.skipWS()
		b := p.regular()
		num, err1 := strconv.Atoi(string(a))
		off, err2 := strconv.Atoi(string(b))
		if err1 != nil || err2 != nil {
			break
		}
		os.nums = append(os.nums, num)
		os.offs = append(os.offs, off)
	}
	return os, nil
}

// Decode returns the decoded data of a stream. Streams that use an image
// filter (DCTDecode, JPXDecode, CCITTFaxDecode, JBIG2Decode) yield an
// error wrapping [ErrUnsupportedFilter]; use [Document.DecodeUntilImage]
// for them.
func (d *Document) Decode(s *Stream) ([]byte, error) {
	return d.decodeAll(s, nil)
}

// DecodeUntilImage applies the filters of a stream up to the first image
// filter and returns the data and the remaining filter names.
func (d *Document) DecodeUntilImage(s *Stream) ([]byte, []Name, error) {
	var rest []Name
	data, err := d.decodeAll(s, &rest)
	return data, rest, err
}

func (d *Document) decodeAll(s *Stream, stopAtImage *[]Name) ([]byte, error) {
	return d.decode(s, d.Resolve, stopAtImage)
}

// decode applies the stream filters. On a decoding error after partial
// output, the partial data is returned together with the error; limit
// violations and unsupported filters return no data.
func (d *Document) decode(s *Stream, resolve func(Object) Object, stopAtImage *[]Name) ([]byte, error) {
	if s == nil {
		return nil, errors.New("nil stream")
	}
	names, params := Filters(s.Dict, "Filter", "DecodeParms", resolve)
	data := s.Raw
	for i, n := range names {
		if stopAtImage != nil && IsImageFilter(n) {
			*stopAtImage = names[i:]
			return data, nil
		}
		out, err := decodeOne(n, params[i], data, d.limits.MaxStreamSize, resolve)
		if err != nil {
			var le *LimitError
			if errors.As(err, &le) || errors.Is(err, ErrUnsupportedFilter) || len(out) == 0 {
				return nil, err
			}
			return out, err
		}
		data = out
	}
	if err := checkLimit(len(data), d.limits.MaxStreamSize); err != nil {
		return nil, err
	}
	return data, nil
}
