package dom

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
)

// DefaultMaxDepth is the default maximum element nesting accepted by
// [Parse]; it equals the default of libxml2.
const DefaultMaxDepth = 256

// ParseOptions control [Parse].
type ParseOptions struct {
	// BaseURI is recorded as the base URI of the document.
	BaseURI string
	// MaxDepth limits the element nesting; 0 means DefaultMaxDepth.
	MaxDepth int
}

// SyntaxError reports a document that is not well-formed or cannot be read.
type SyntaxError struct {
	Line, Column int
	Msg          string
}

func (e *SyntaxError) Error() string {
	if e.Line > 0 {
		return fmt.Sprintf("%d:%d: %s", e.Line, e.Column, e.Msg)
	}
	return e.Msg
}

// ErrUnsupported is wrapped by errors for documents that are well-formed
// but use features this parser refuses, such as unknown encodings or DTD
// internal subsets.
var ErrUnsupported = errors.New("unsupported")

// LimitError reports a document exceeding a parser limit.
type LimitError struct {
	Line, Column int
	Msg          string
}

func (e *LimitError) Error() string { return fmt.Sprintf("%d:%d: %s", e.Line, e.Column, e.Msg) }

// Parse reads a complete XML 1.0 document with namespaces and returns its
// document node. Text and CDATA sections are merged into text nodes,
// whitespace is kept, and line ends are normalized to LF.
func Parse(data []byte, opts ParseOptions) (*Node, error) {
	if opts.MaxDepth <= 0 {
		opts.MaxDepth = DefaultMaxDepth
	}
	utf8Data, err := toUTF8(data)
	if err != nil {
		return nil, err
	}
	p := &parser{
		dec:  xml.NewDecoder(bytes.NewReader(utf8Data)),
		b:    NewBuilder(opts.BaseURI),
		opts: opts,
	}
	p.dec.Strict = true
	p.dec.CharsetReader = charsetReader
	return p.parse()
}

type openElem struct {
	rawPrefix, rawLocal string
	node                *Node
}

type parser struct {
	dec     *xml.Decoder
	b       *Builder
	opts    ParseOptions
	open    []openElem
	sawRoot bool
	first   bool
}

func (p *parser) errAt(line, col int, format string, args ...any) error {
	return &SyntaxError{Line: line, Column: col, Msg: fmt.Sprintf(format, args...)}
}

func (p *parser) parse() (*Node, error) {
	p.b.StartDocument()
	p.first = true
	for {
		line, col := p.dec.InputPos()
		tok, err := p.dec.RawToken()
		if err == io.EOF {
			break
		}
		if err != nil {
			var se *xml.SyntaxError
			if errors.As(err, &se) {
				l, c := p.dec.InputPos()
				return nil, &SyntaxError{Line: l, Column: c, Msg: se.Msg}
			}
			if errors.Is(err, ErrUnsupported) {
				return nil, err
			}
			l, c := p.dec.InputPos()
			return nil, &SyntaxError{Line: l, Column: c, Msg: err.Error()}
		}
		first := p.first
		p.first = false
		switch t := tok.(type) {
		case xml.StartElement:
			if len(p.open) == 0 {
				if p.sawRoot {
					return nil, p.errAt(line, col, "content after the document element")
				}
				p.sawRoot = true
			}
			if len(p.open)+1 > p.opts.MaxDepth {
				return nil, &LimitError{Line: line, Column: col, Msg: fmt.Sprintf("element nesting exceeds %d", p.opts.MaxDepth)}
			}
			if err := p.start(t, line, col); err != nil {
				return nil, err
			}
		case xml.EndElement:
			if len(p.open) == 0 {
				return nil, p.errAt(line, col, "unexpected end element </%s>", rawName(t.Name))
			}
			top := p.open[len(p.open)-1]
			if top.rawPrefix != t.Name.Space || top.rawLocal != t.Name.Local {
				return nil, p.errAt(line, col, "element <%s> closed by </%s>", joinRaw(top.rawPrefix, top.rawLocal), rawName(t.Name))
			}
			p.open = p.open[:len(p.open)-1]
			p.b.EndElement()
		case xml.CharData:
			if len(p.open) == 0 {
				if len(bytes.Trim(t, " \t\r\n")) != 0 {
					return nil, p.errAt(line, col, "text outside the document element")
				}
				continue
			}
			p.b.TextAt(string(t), line, col)
		case xml.Comment:
			if bytes.Contains(t, []byte("--")) || bytes.HasSuffix(t, []byte("-")) {
				return nil, p.errAt(line, col, "'--' in comment")
			}
			p.b.Comment(string(t))
		case xml.ProcInst:
			if strings.EqualFold(t.Target, "xml") {
				if !first || t.Target != "xml" {
					return nil, p.errAt(line, col, "misplaced XML declaration")
				}
				continue
			}
			p.b.ProcessingInstruction(t.Target, strings.TrimLeft(string(t.Inst), " \t\r\n"))
		case xml.Directive:
			if len(p.open) > 0 || p.sawRoot {
				return nil, p.errAt(line, col, "misplaced markup declaration")
			}
			d := string(t)
			if !strings.HasPrefix(d, "DOCTYPE") {
				return nil, p.errAt(line, col, "unexpected markup declaration")
			}
			if strings.Contains(d, "[") {
				return nil, fmt.Errorf("%d:%d: DTD internal subset: %w", line, col, ErrUnsupported)
			}
		}
	}
	if !p.sawRoot {
		return nil, &SyntaxError{Msg: "no document element"}
	}
	if len(p.open) > 0 {
		l, c := p.dec.InputPos()
		return nil, p.errAt(l, c, "unexpected end of document, <%s> not closed", joinRaw(p.open[len(p.open)-1].rawPrefix, p.open[len(p.open)-1].rawLocal))
	}
	p.b.EndDocument()
	tree, err := p.b.Finish()
	if err != nil {
		return nil, err
	}
	return tree.root, nil
}

func rawName(n xml.Name) string { return joinRaw(n.Space, n.Local) }

func joinRaw(prefix, local string) string {
	if prefix == "" {
		return local
	}
	return prefix + ":" + local
}

func (p *parser) start(t xml.StartElement, line, col int) error {
	type pendingAttr struct {
		prefix, local, value string
	}
	var decls []NSDecl
	var attrs []pendingAttr
	for _, a := range t.Attr {
		switch {
		case a.Name.Space == "" && a.Name.Local == "xmlns":
			if a.Value == XMLNamespace || a.Value == XMLNSNamespace {
				return p.errAt(line, col, "reserved namespace %q bound as default namespace", a.Value)
			}
			decls = append(decls, NSDecl{Prefix: "", URI: a.Value})
		case a.Name.Space == "xmlns":
			if a.Name.Local == "xmlns" {
				return p.errAt(line, col, "the prefix xmlns must not be declared")
			}
			if a.Name.Local == "xml" {
				if a.Value != XMLNamespace {
					return p.errAt(line, col, "the prefix xml must not be bound to %q", a.Value)
				}
				continue
			}
			if a.Value == "" {
				return p.errAt(line, col, "namespace prefix %s undeclared (XML 1.0 forbids it)", a.Name.Local)
			}
			if a.Value == XMLNamespace || a.Value == XMLNSNamespace {
				return p.errAt(line, col, "reserved namespace %q bound to prefix %s", a.Value, a.Name.Local)
			}
			decls = append(decls, NSDecl{Prefix: a.Name.Local, URI: a.Value})
		default:
			if strings.Contains(a.Name.Local, ":") {
				return p.errAt(line, col, "invalid attribute name %s", rawName(a.Name))
			}
			attrs = append(attrs, pendingAttr{a.Name.Space, a.Name.Local, a.Value})
		}
	}
	for i := range decls {
		for j := range i {
			if decls[i].Prefix == decls[j].Prefix {
				return p.errAt(line, col, "duplicate namespace declaration %q", decls[i].Prefix)
			}
		}
	}
	if strings.Contains(t.Name.Local, ":") {
		return p.errAt(line, col, "invalid element name %s", rawName(t.Name))
	}
	parent := p.b.current()
	lookup := func(prefix string) (string, bool) {
		for _, d := range decls {
			if d.Prefix == prefix {
				if d.URI == "" {
					return "", prefix == ""
				}
				return d.URI, true
			}
		}
		if parent != nil && parent.kind == ElementNode {
			return parent.LookupNamespace(prefix)
		}
		if prefix == "xml" {
			return XMLNamespace, true
		}
		return "", prefix == ""
	}
	space, ok := lookup(t.Name.Space)
	if !ok {
		return p.errAt(line, col, "undeclared namespace prefix %s", t.Name.Space)
	}
	if t.Name.Space == "xmlns" {
		return p.errAt(line, col, "element name with prefix xmlns")
	}
	p.b.StartElementAt(space, t.Name.Space, t.Name.Local, line, col)
	for _, d := range decls {
		p.b.Namespace(d.Prefix, d.URI)
	}
	cur := p.b.current()
	for _, a := range attrs {
		aspace := ""
		if a.prefix != "" {
			var ok bool
			aspace, ok = lookup(a.prefix)
			if !ok || aspace == "" {
				return p.errAt(line, col, "undeclared namespace prefix %s", a.prefix)
			}
		}
		if _, dup := cur.Attr(aspace, a.local); dup {
			return p.errAt(line, col, "duplicate attribute %s", joinRaw(a.prefix, a.local))
		}
		p.b.AttributeAt(aspace, a.prefix, a.local, a.value, line, col)
	}
	p.open = append(p.open, openElem{rawPrefix: t.Name.Space, rawLocal: t.Name.Local, node: cur})
	return nil
}
