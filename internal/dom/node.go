// Package dom provides an immutable XML tree whose node model follows the
// XPath 2.0 data model: document, element, attribute, text, comment and
// processing-instruction nodes, each with a stable document order.
//
// Trees are built by [Parse] from serialized XML or programmatically by a
// [Builder]. Once built, a tree is never modified and may be shared between
// goroutines.
package dom

import (
	"iter"
	"strings"
	"sync"
	"sync/atomic"
)

// Kind is the kind of a node.
type Kind uint8

const (
	DocumentNode Kind = iota + 1
	ElementNode
	AttributeNode
	TextNode
	CommentNode
	ProcessingInstructionNode
	NamespaceNode
)

func (k Kind) String() string {
	switch k {
	case DocumentNode:
		return "document-node"
	case ElementNode:
		return "element"
	case AttributeNode:
		return "attribute"
	case TextNode:
		return "text"
	case CommentNode:
		return "comment"
	case ProcessingInstructionNode:
		return "processing-instruction"
	case NamespaceNode:
		return "namespace"
	default:
		return "unknown"
	}
}

// Well known namespace URIs.
const (
	XMLNamespace   = "http://www.w3.org/XML/1998/namespace"
	XMLNSNamespace = "http://www.w3.org/2000/xmlns/"
)

// NSDecl is a namespace declaration on an element. An empty Prefix declares
// the default namespace; an empty URI undeclares it.
type NSDecl struct {
	Prefix string
	URI    string
}

// Tree holds the nodes of one XML tree. Its root is a document node for
// parsed documents, but may be a parentless element (or any other node) for
// trees constructed by a [Builder].
type Tree struct {
	id      uint64
	root    *Node
	baseURI string

	byNameOnce sync.Once
	byName     map[string][]*Node
}

var treeIDs atomic.Uint64

// ID returns a process-wide unique number of the tree. Trees created
// earlier have smaller numbers, which gives a stable order between nodes
// of different trees.
func (t *Tree) ID() uint64 { return t.id }

// Root returns the root node of the tree.
func (t *Tree) Root() *Node { return t.root }

// BaseURI returns the base URI the tree was created with, if any.
func (t *Tree) BaseURI() string { return t.baseURI }

// ElementsByLocalName returns the elements of the completed tree with the
// given local name in document order. The index is built at the first
// call; the result must not be modified.
func (t *Tree) ElementsByLocalName(local string) []*Node {
	t.byNameOnce.Do(func() {
		t.byName = map[string][]*Node{}
		var walk func(*Node)
		walk = func(n *Node) {
			if n.kind == ElementNode {
				t.byName[n.local] = append(t.byName[n.local], n)
			}
			for _, c := range n.children {
				walk(c)
			}
		}
		walk(t.root)
	})
	return t.byName[local]
}

// SubtreeEnd returns the order of the last node (in document order) of the
// subtree rooted at n, which is n itself, its attributes and its
// descendants with their attributes.
func (n *Node) SubtreeEnd() int {
	last := n
	for len(last.children) > 0 {
		last = last.children[len(last.children)-1]
	}
	if len(last.attrs) > 0 {
		return last.attrs[len(last.attrs)-1].order
	}
	return last.order
}

// Node is a node of a [Tree].
type Node struct {
	kind     Kind
	tree     *Tree
	parent   *Node
	children []*Node
	attrs    []*Node
	nsDecls  []NSDecl
	index    int // position in the parent's children or attributes
	order    int // pre-order position within the tree

	space  string // namespace URI of an element or attribute
	prefix string // prefix of an element or attribute
	local  string // local name; the target of a processing instruction; the prefix of a namespace node
	value  string // text, comment and PI content; attribute value; namespace URI of a namespace node

	line, col int
}

// Kind returns the node kind.
func (n *Node) Kind() Kind { return n.kind }

// Tree returns the tree the node belongs to.
func (n *Node) Tree() *Tree { return n.tree }

// Parent returns the parent node, or nil. The parent of an attribute is
// its element.
func (n *Node) Parent() *Node { return n.parent }

// Children returns the child nodes of a document or element node. The
// returned slice must not be modified.
func (n *Node) Children() []*Node { return n.children }

// Attributes returns the attribute nodes of an element, without namespace
// declarations. The returned slice must not be modified.
func (n *Node) Attributes() []*Node { return n.attrs }

// NamespaceDecls returns the namespace declarations written on an element.
func (n *Node) NamespaceDecls() []NSDecl { return n.nsDecls }

// Index returns the position (0-based) of the node among its parent's
// children, or among its element's attributes for an attribute node.
func (n *Node) Index() int { return n.index }

// Order returns the pre-order position of the node within its tree. Within
// one tree, a node with a smaller order precedes in document order.
func (n *Node) Order() int { return n.order }

// NamespaceURI returns the namespace URI of an element or attribute name.
func (n *Node) NamespaceURI() string { return n.space }

// Prefix returns the prefix of an element or attribute name as written.
func (n *Node) Prefix() string { return n.prefix }

// LocalName returns the local name of an element or attribute, the target of
// a processing instruction, the prefix of a namespace node, or "".
func (n *Node) LocalName() string { return n.local }

// Name returns the lexical QName (prefix:local) of an element or attribute,
// the target of a processing instruction, the prefix of a namespace node,
// or "".
func (n *Node) Name() string {
	if n.prefix != "" && (n.kind == ElementNode || n.kind == AttributeNode) {
		return n.prefix + ":" + n.local
	}
	return n.local
}

// Value returns the content of a text, comment or processing-instruction
// node, the value of an attribute or the URI of a namespace node. For
// documents and elements it returns "", use [Node.StringValue].
func (n *Node) Value() string { return n.value }

// Line returns the 1-based line where the node starts in the parsed source,
// or 0 if unknown.
func (n *Node) Line() int { return n.line }

// Column returns the 1-based column where the node starts in the parsed
// source, or 0 if unknown.
func (n *Node) Column() int { return n.col }

// Root returns the root of the node's tree.
func (n *Node) Root() *Node { return n.tree.root }

// StringValue returns the string value as defined by the XPath data model:
// the concatenated descendant text for documents and elements, the content
// for all other kinds.
func (n *Node) StringValue() string {
	switch n.kind {
	case DocumentNode, ElementNode:
		// fast path: a single text child
		if len(n.children) == 1 && n.children[0].kind == TextNode {
			return n.children[0].value
		}
		var sb strings.Builder
		n.appendText(&sb)
		return sb.String()
	default:
		return n.value
	}
}

func (n *Node) appendText(sb *strings.Builder) {
	for _, c := range n.children {
		switch c.kind {
		case TextNode:
			sb.WriteString(c.value)
		case ElementNode:
			c.appendText(sb)
		}
	}
}

// Attr returns the attribute with the given namespace URI and local name.
func (n *Node) Attr(space, local string) (*Node, bool) {
	for _, a := range n.attrs {
		if a.local == local && a.space == space {
			return a, true
		}
	}
	return nil, false
}

// AttrValue returns the value of the attribute with the given namespace URI
// and local name, or "" if absent.
func (n *Node) AttrValue(space, local string) string {
	if a, ok := n.Attr(space, local); ok {
		return a.value
	}
	return ""
}

// LookupNamespace returns the namespace URI bound to prefix in the scope of
// an element. The prefix "xml" is always bound. The empty prefix returns the
// default namespace.
func (n *Node) LookupNamespace(prefix string) (string, bool) {
	if prefix == "xml" {
		return XMLNamespace, true
	}
	for e := n; e != nil; e = e.parent {
		if e.kind != ElementNode {
			continue
		}
		for _, d := range e.nsDecls {
			if d.Prefix == prefix {
				if d.URI == "" {
					return "", prefix == ""
				}
				return d.URI, true
			}
		}
	}
	return "", prefix == ""
}

// InScopeNamespaces returns the namespace bindings in scope for an element,
// innermost first, without undeclarations. The xml prefix is included.
func (n *Node) InScopeNamespaces() []NSDecl {
	seen := map[string]bool{}
	var res []NSDecl
	for e := n; e != nil; e = e.parent {
		if e.kind != ElementNode {
			continue
		}
		for _, d := range e.nsDecls {
			if seen[d.Prefix] {
				continue
			}
			seen[d.Prefix] = true
			if d.URI != "" {
				res = append(res, d)
			}
		}
	}
	if !seen["xml"] {
		res = append(res, NSDecl{Prefix: "xml", URI: XMLNamespace})
	}
	return res
}

// FirstChildElement returns the first child element, or nil.
func (n *Node) FirstChildElement() *Node {
	for _, c := range n.children {
		if c.kind == ElementNode {
			return c
		}
	}
	return nil
}

// ChildElements iterates the child elements of n.
func (n *Node) ChildElements() iter.Seq[*Node] {
	return func(yield func(*Node) bool) {
		for _, c := range n.children {
			if c.kind == ElementNode && !yield(c) {
				return
			}
		}
	}
}

// Descendants iterates the descendants of n in document order, without
// attributes.
func (n *Node) Descendants() iter.Seq[*Node] {
	return func(yield func(*Node) bool) {
		n.walk(yield)
	}
}

func (n *Node) walk(yield func(*Node) bool) bool {
	for _, c := range n.children {
		if !yield(c) || !c.walk(yield) {
			return false
		}
	}
	return true
}

// DocumentElement returns the single element child of a document node, or
// nil.
func (n *Node) DocumentElement() *Node {
	if n.kind != DocumentNode {
		return nil
	}
	return n.FirstChildElement()
}

// Compare returns -1, 0 or +1 when a precedes, is or follows b in document
// order. Nodes of different trees are ordered by tree creation.
func Compare(a, b *Node) int {
	if a == b {
		return 0
	}
	if a.tree != b.tree {
		if a.tree.id < b.tree.id {
			return -1
		}
		return 1
	}
	switch {
	case a.order < b.order:
		return -1
	case a.order > b.order:
		return 1
	}
	return 0
}

// IsAncestorOf reports whether a is a proper ancestor of b.
func (a *Node) IsAncestorOf(b *Node) bool {
	for p := b.parent; p != nil; p = p.parent {
		if p == a {
			return true
		}
	}
	return false
}

// lastOrder returns the largest order of n and its descendants and
// attributes.
func (n *Node) lastOrder() int {
	last := n
	for {
		if len(last.children) > 0 {
			last = last.children[len(last.children)-1]
			continue
		}
		if len(last.attrs) > 0 {
			return last.attrs[len(last.attrs)-1].order
		}
		return last.order
	}
}

// Contains reports whether b is a or lies within the subtree of a (its
// attributes included), by comparing document order positions.
func (a *Node) Contains(b *Node) bool {
	if a.tree != b.tree {
		return false
	}
	return b.order >= a.order && b.order <= a.lastOrder()
}
