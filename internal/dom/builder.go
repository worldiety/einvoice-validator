package dom

import "fmt"

// Builder constructs a single tree. The first node started or added becomes
// the root of the tree: a document node, an element, or a single text,
// comment, processing-instruction or attribute node.
//
// Adjacent text nodes are merged and empty text nodes are dropped, as the
// XSLT and XPath data model require.
type Builder struct {
	tree  *Tree
	stack []*Node
	err   error
}

// NewBuilder returns a builder for a new tree with the given base URI.
func NewBuilder(baseURI string) *Builder {
	return &Builder{tree: &Tree{id: treeIDs.Add(1), baseURI: baseURI}}
}

func (b *Builder) fail(format string, args ...any) {
	if b.err == nil {
		b.err = fmt.Errorf(format, args...)
	}
}

func (b *Builder) current() *Node {
	if len(b.stack) == 0 {
		return nil
	}
	return b.stack[len(b.stack)-1]
}

// add appends n to the current container, or makes it the root.
func (b *Builder) add(n *Node) {
	n.tree = b.tree
	if cur := b.current(); cur != nil {
		n.parent = cur
		cur.children = append(cur.children, n)
		return
	}
	if b.tree.root != nil {
		b.fail("dom: second root node %s", n.kind)
		return
	}
	b.tree.root = n
}

// StartDocument starts a document node. It must be the root.
func (b *Builder) StartDocument() {
	if b.tree.root != nil {
		b.fail("dom: document node must be the root")
		return
	}
	n := &Node{kind: DocumentNode}
	b.add(n)
	b.stack = append(b.stack, n)
}

// StartElement starts an element with the given expanded name and prefix.
func (b *Builder) StartElement(space, prefix, local string) {
	b.StartElementAt(space, prefix, local, 0, 0)
}

// StartElementAt is StartElement with a source position.
func (b *Builder) StartElementAt(space, prefix, local string, line, col int) {
	n := &Node{kind: ElementNode, space: space, prefix: prefix, local: local, line: line, col: col}
	b.add(n)
	b.stack = append(b.stack, n)
}

// Namespace adds a namespace declaration to the current element. A
// declaration for an already declared prefix replaces it.
func (b *Builder) Namespace(prefix, uri string) {
	cur := b.current()
	if cur == nil || cur.kind != ElementNode {
		b.fail("dom: namespace declaration outside an element")
		return
	}
	for i, d := range cur.nsDecls {
		if d.Prefix == prefix {
			cur.nsDecls[i].URI = uri
			return
		}
	}
	cur.nsDecls = append(cur.nsDecls, NSDecl{Prefix: prefix, URI: uri})
}

// Attribute adds an attribute to the current element, replacing an
// attribute of the same expanded name. Without a current element, the
// attribute becomes a parentless root node.
func (b *Builder) Attribute(space, prefix, local, value string) {
	b.AttributeAt(space, prefix, local, value, 0, 0)
}

// AttributeAt is Attribute with a source position.
func (b *Builder) AttributeAt(space, prefix, local, value string, line, col int) {
	cur := b.current()
	a := &Node{kind: AttributeNode, space: space, prefix: prefix, local: local, value: value, tree: b.tree, line: line, col: col}
	if cur == nil {
		if b.tree.root != nil {
			b.fail("dom: second root node attribute")
			return
		}
		b.tree.root = a
		return
	}
	if cur.kind != ElementNode {
		b.fail("dom: attribute %s added to a %s", local, cur.kind)
		return
	}
	if len(cur.children) > 0 {
		b.fail("dom: attribute %s added after children", local)
		return
	}
	a.parent = cur
	for i, old := range cur.attrs {
		if old.space == space && old.local == local {
			cur.attrs[i] = a
			return
		}
	}
	cur.attrs = append(cur.attrs, a)
}

// Text appends text, merging with a preceding text node.
func (b *Builder) Text(s string) {
	b.TextAt(s, 0, 0)
}

// TextAt is Text with a source position (used if a new node is created).
func (b *Builder) TextAt(s string, line, col int) {
	if s == "" {
		return
	}
	if cur := b.current(); cur != nil && len(cur.children) > 0 {
		if last := cur.children[len(cur.children)-1]; last.kind == TextNode {
			last.value += s
			return
		}
	}
	b.add(&Node{kind: TextNode, value: s, line: line, col: col})
}

// Comment appends a comment node.
func (b *Builder) Comment(s string) {
	b.add(&Node{kind: CommentNode, value: s})
}

// ProcessingInstruction appends a processing-instruction node.
func (b *Builder) ProcessingInstruction(target, data string) {
	b.add(&Node{kind: ProcessingInstructionNode, local: target, value: data})
}

// EndElement ends the current element.
func (b *Builder) EndElement() {
	cur := b.current()
	if cur == nil || cur.kind != ElementNode {
		b.fail("dom: EndElement without element")
		return
	}
	b.stack = b.stack[:len(b.stack)-1]
}

// EndDocument ends the document node.
func (b *Builder) EndDocument() {
	cur := b.current()
	if cur == nil || cur.kind != DocumentNode {
		b.fail("dom: EndDocument without document")
		return
	}
	b.stack = b.stack[:len(b.stack)-1]
}

// Depth returns the number of open document and element nodes.
func (b *Builder) Depth() int { return len(b.stack) }

// CopyOf appends a deep copy of n. Copying a document node appends copies of
// its children. Copying an attribute adds it to the current element.
// Copying an element copies its in-scope namespaces as declarations when
// copyNamespaces is true, otherwise only the namespace of its name and of
// its attributes.
func (b *Builder) CopyOf(n *Node, copyNamespaces bool) {
	switch n.kind {
	case DocumentNode:
		for _, c := range n.children {
			b.CopyOf(c, copyNamespaces)
		}
	case ElementNode:
		b.StartElementAt(n.space, n.prefix, n.local, n.line, n.col)
		if copyNamespaces {
			decls := n.InScopeNamespaces()
			for i := len(decls) - 1; i >= 0; i-- {
				if decls[i].Prefix != "xml" {
					b.Namespace(decls[i].Prefix, decls[i].URI)
				}
			}
		} else {
			if n.space != "" || n.prefix == "" {
				b.Namespace(n.prefix, n.space)
			}
			for _, a := range n.attrs {
				if a.prefix != "" && a.prefix != "xml" {
					b.Namespace(a.prefix, a.space)
				}
			}
		}
		for _, a := range n.attrs {
			b.AttributeAt(a.space, a.prefix, a.local, a.value, a.line, a.col)
		}
		for _, c := range n.children {
			b.CopyOf(c, copyNamespaces)
		}
		b.EndElement()
	case AttributeNode:
		b.AttributeAt(n.space, n.prefix, n.local, n.value, n.line, n.col)
	case TextNode:
		b.TextAt(n.value, n.line, n.col)
	case CommentNode:
		b.Comment(n.value)
	case ProcessingInstructionNode:
		b.ProcessingInstruction(n.local, n.value)
	case NamespaceNode:
		if cur := b.current(); cur != nil && cur.kind == ElementNode {
			b.Namespace(n.local, n.value)
		}
	}
}

// Finish completes the tree and returns it. Open nodes are closed.
func (b *Builder) Finish() (*Tree, error) {
	if b.err != nil {
		return nil, b.err
	}
	b.stack = nil
	if b.tree.root == nil {
		return nil, fmt.Errorf("dom: empty tree")
	}
	order := 0
	number(b.tree.root, &order)
	return b.tree, nil
}

func number(n *Node, order *int) {
	n.order = *order
	*order++
	for i, a := range n.attrs {
		a.index = i
		a.order = *order
		*order++
	}
	for i, c := range n.children {
		c.index = i
		number(c, order)
	}
}

// NewNamespaceNode returns a parentless namespace node binding prefix to
// uri, as returned by the namespace axis.
func NewNamespaceNode(parent *Node, prefix, uri string) *Node {
	t := &Tree{id: treeIDs.Add(1)}
	n := &Node{kind: NamespaceNode, tree: t, parent: parent, local: prefix, value: uri}
	t.root = n
	return n
}
