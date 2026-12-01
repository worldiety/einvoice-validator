package xslt

import (
	"github.com/worldiety/einvoice-validator/internal/dom"
	"github.com/worldiety/einvoice-validator/internal/xpath"
)

// sink receives the output of a sequence constructor.
type sink interface {
	startElement(space, prefix, local string)
	endElement()
	attribute(space, prefix, local, value string) error
	text(s string)
	comment(s string)
	pi(target, data string)
	// item adds an item as xsl:sequence does.
	item(it xpath.Item) error
	// copyItem adds a copy of an item as xsl:copy-of does.
	copyItem(it xpath.Item) error
}

// treeSink builds a tree: atomic values become text, nodes are copied.
type treeSink struct {
	b          *dom.Builder
	lastAtomic bool
}

func newTreeSink() *treeSink { return &treeSink{b: dom.NewBuilder("")} }

func declare(b *dom.Builder, space, prefix string) {
	if prefix == "xml" {
		return
	}
	if space != "" || prefix == "" {
		b.Namespace(prefix, space)
	}
}

func (t *treeSink) startElement(space, prefix, local string) {
	t.lastAtomic = false
	t.b.StartElement(space, prefix, local)
	declare(t.b, space, prefix)
}

func (t *treeSink) endElement() {
	t.lastAtomic = false
	t.b.EndElement()
}

func (t *treeSink) attribute(space, prefix, local, value string) error {
	t.lastAtomic = false
	if space != "" && prefix == "" {
		prefix = "ns0"
	}
	if prefix != "" {
		declare(t.b, space, prefix)
	}
	t.b.Attribute(space, prefix, local, value)
	return nil
}

func (t *treeSink) text(s string) {
	if s == "" {
		return
	}
	t.lastAtomic = false
	t.b.Text(s)
}

func (t *treeSink) comment(s string) {
	t.lastAtomic = false
	t.b.Comment(s)
}

func (t *treeSink) pi(target, data string) {
	t.lastAtomic = false
	t.b.ProcessingInstruction(target, data)
}

func (t *treeSink) item(it xpath.Item) error {
	switch v := it.(type) {
	case *dom.Node:
		return t.copyItem(v)
	case xpath.Atomic:
		if t.lastAtomic {
			t.b.Text(" ")
		}
		t.b.Text(v.String())
		t.lastAtomic = true
	}
	return nil
}

func (t *treeSink) copyItem(it xpath.Item) error {
	switch v := it.(type) {
	case *dom.Node:
		t.lastAtomic = false
		t.b.CopyOf(v, false)
		return nil
	default:
		return t.item(it)
	}
}

// seqSink collects a sequence; constructed nodes become parentless trees.
type seqSink struct {
	items xpath.Sequence
	open  *dom.Builder
	inner *treeSink
}

func (s *seqSink) finishIfDone() {
	if s.open.Depth() > 0 {
		return
	}
	tree, err := s.open.Finish()
	if err == nil {
		s.items = append(s.items, tree.Root())
	}
	s.open, s.inner = nil, nil
}

func (s *seqSink) startElement(space, prefix, local string) {
	if s.open == nil {
		s.open = dom.NewBuilder("")
		s.inner = &treeSink{b: s.open}
	}
	s.inner.startElement(space, prefix, local)
}

func (s *seqSink) endElement() {
	s.inner.endElement()
	s.finishIfDone()
}

func (s *seqSink) single(build func(b *dom.Builder)) {
	b := dom.NewBuilder("")
	build(b)
	if tree, err := b.Finish(); err == nil {
		s.items = append(s.items, tree.Root())
	}
}

func (s *seqSink) attribute(space, prefix, local, value string) error {
	if s.open != nil {
		return s.inner.attribute(space, prefix, local, value)
	}
	s.single(func(b *dom.Builder) { b.Attribute(space, prefix, local, value) })
	return nil
}

func (s *seqSink) text(v string) {
	if s.open != nil {
		s.inner.text(v)
		return
	}
	if v == "" {
		return
	}
	s.single(func(b *dom.Builder) { b.Text(v) })
}

func (s *seqSink) comment(v string) {
	if s.open != nil {
		s.inner.comment(v)
		return
	}
	s.single(func(b *dom.Builder) { b.Comment(v) })
}

func (s *seqSink) pi(target, data string) {
	if s.open != nil {
		s.inner.pi(target, data)
		return
	}
	s.single(func(b *dom.Builder) { b.ProcessingInstruction(target, data) })
}

func (s *seqSink) item(it xpath.Item) error {
	if s.open != nil {
		return s.inner.item(it)
	}
	s.items = append(s.items, it)
	return nil
}

func (s *seqSink) copyItem(it xpath.Item) error {
	if s.open != nil {
		return s.inner.copyItem(it)
	}
	n, ok := it.(*dom.Node)
	if !ok {
		s.items = append(s.items, it)
		return nil
	}
	s.single(func(b *dom.Builder) {
		if n.Kind() == dom.DocumentNode {
			b.StartDocument()
			b.CopyOf(n, false)
			b.EndDocument()
			return
		}
		b.CopyOf(n, false)
	})
	return nil
}
