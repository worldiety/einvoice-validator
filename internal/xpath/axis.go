package xpath

import (
	"cmp"
	"slices"

	"github.com/worldiety/einvoice-validator/internal/dom"
)

type axis int

// minIndexedSubtree is the number of nodes of a subtree from which a
// descendant step with a name test uses the element index of the tree
// instead of walking the subtree.
const minIndexedSubtree = 256

const (
	axChild axis = iota
	axDescendant
	axAttribute
	axSelf
	axDescendantOrSelf
	axFollowingSibling
	axFollowing
	axNamespace
	axParent
	axAncestor
	axPrecedingSibling
	axPreceding
	axAncestorOrSelf
)

func (a axis) reverse() bool { return a >= axParent }

type testKind int

const (
	testName testKind = iota
	testAnyNode
	testText
	testComment
	testPI
	testElement
	testAttribute
	testDocument
)

type nodeTest struct {
	kind            testKind
	ns, local       string
	anyNS, anyLocal bool
	hasName         bool      // processing-instruction(name)
	inner           *nodeTest // document-node(element(...))
}

// matches tests a node; principal is the principal node kind of the axis.
func (t *nodeTest) matches(n *dom.Node, principal dom.Kind) bool {
	switch t.kind {
	case testAnyNode:
		return true
	case testName:
		if n.Kind() != principal {
			return false
		}
		return t.nameMatches(n)
	case testText:
		return n.Kind() == dom.TextNode
	case testComment:
		return n.Kind() == dom.CommentNode
	case testPI:
		return n.Kind() == dom.ProcessingInstructionNode && (!t.hasName || n.LocalName() == t.local)
	case testElement:
		return n.Kind() == dom.ElementNode && t.nameMatches(n)
	case testAttribute:
		return n.Kind() == dom.AttributeNode && t.nameMatches(n)
	case testDocument:
		if n.Kind() != dom.DocumentNode {
			return false
		}
		if t.inner == nil {
			return true
		}
		var elems []*dom.Node
		for e := range n.ChildElements() {
			elems = append(elems, e)
		}
		return len(elems) == 1 && t.inner.matches(elems[0], dom.ElementNode)
	}
	return false
}

func (t *nodeTest) nameMatches(n *dom.Node) bool {
	if !t.anyLocal && n.LocalName() != t.local {
		return false
	}
	if !t.anyNS && n.NamespaceURI() != t.ns {
		return false
	}
	return true
}

// axisNodes appends the nodes of the axis from n that pass the test, in
// axis order (reverse document order for reverse axes).
func axisNodes(n *dom.Node, a axis, t *nodeTest, out []*dom.Node) []*dom.Node {
	principal := dom.ElementNode
	switch a {
	case axAttribute:
		principal = dom.AttributeNode
	case axNamespace:
		principal = dom.NamespaceNode
	}
	add := func(c *dom.Node) {
		if t.matches(c, principal) {
			out = append(out, c)
		}
	}
	switch a {
	case axChild:
		for _, c := range n.Children() {
			add(c)
		}
	case axAttribute:
		for _, c := range n.Attributes() {
			add(c)
		}
	case axSelf:
		add(n)
	case axDescendant, axDescendantOrSelf:
		if a == axDescendantOrSelf {
			add(n)
		}
		if t.kind == testName && !t.anyLocal && principal == dom.ElementNode {
			// large subtrees: take the elements with the name from the
			// tree's index (paths like //ram:ApplicableTradeTax)
			if lo, hi := n.Order(), n.SubtreeEnd(); hi-lo > minIndexedSubtree {
				named := n.Tree().ElementsByLocalName(t.local)
				i, _ := slices.BinarySearchFunc(named, lo+1, func(e *dom.Node, o int) int { return cmp.Compare(e.Order(), o) })
				for ; i < len(named) && named[i].Order() <= hi; i++ {
					add(named[i])
				}
				return out
			}
		}
		var walk func(*dom.Node)
		walk = func(p *dom.Node) {
			for _, c := range p.Children() {
				add(c)
				if len(c.Children()) > 0 {
					walk(c)
				}
			}
		}
		walk(n)
	case axParent:
		if p := n.Parent(); p != nil && n.Kind() != dom.NamespaceNode {
			add(p)
		} else if p != nil {
			add(p)
		}
	case axAncestor, axAncestorOrSelf:
		if a == axAncestorOrSelf {
			add(n)
		}
		for p := n.Parent(); p != nil; p = p.Parent() {
			add(p)
		}
	case axFollowingSibling:
		if p := n.Parent(); p != nil && isChild(n) {
			for _, c := range p.Children()[n.Index()+1:] {
				add(c)
			}
		}
	case axPrecedingSibling:
		if p := n.Parent(); p != nil && isChild(n) {
			sibs := p.Children()[:n.Index()]
			for i := len(sibs) - 1; i >= 0; i-- {
				add(sibs[i])
			}
		}
	case axFollowing:
		cur := n
		if !isChild(n) {
			// attributes and namespaces: the descendants of their element follow
			if p := n.Parent(); p != nil {
				var walk func(*dom.Node)
				walk = func(e *dom.Node) {
					for _, c := range e.Children() {
						add(c)
						walk(c)
					}
				}
				walk(p)
				cur = p
			}
		}
		for ; cur != nil && cur.Parent() != nil; cur = cur.Parent() {
			if !isChild(cur) {
				continue
			}
			for _, s := range cur.Parent().Children()[cur.Index()+1:] {
				add(s)
				for d := range s.Descendants() {
					add(d)
				}
			}
		}
	case axPreceding:
		cur := n
		if !isChild(n) {
			cur = n.Parent()
		}
		for ; cur != nil && cur.Parent() != nil; cur = cur.Parent() {
			if !isChild(cur) {
				continue
			}
			sibs := cur.Parent().Children()[:cur.Index()]
			for i := len(sibs) - 1; i >= 0; i-- {
				var desc []*dom.Node
				for d := range sibs[i].Descendants() {
					desc = append(desc, d)
				}
				for j := len(desc) - 1; j >= 0; j-- {
					add(desc[j])
				}
				add(sibs[i])
			}
		}
	case axNamespace:
		if n.Kind() == dom.ElementNode {
			for _, d := range n.InScopeNamespaces() {
				add(dom.NewNamespaceNode(n, d.Prefix, d.URI))
			}
		}
	}
	return out
}

func isChild(n *dom.Node) bool {
	k := n.Kind()
	return k != dom.AttributeNode && k != dom.NamespaceNode && n.Parent() != nil
}

// sortNodes sorts nodes in document order and removes duplicates.
func sortNodes(nodes []*dom.Node) []*dom.Node {
	if len(nodes) < 2 {
		return nodes
	}
	sorted := true
	for i := 1; i < len(nodes); i++ {
		if dom.Compare(nodes[i-1], nodes[i]) >= 0 {
			sorted = false
			break
		}
	}
	if sorted {
		return nodes
	}
	slices.SortStableFunc(nodes, dom.Compare)
	return slices.CompactFunc(nodes, func(a, b *dom.Node) bool { return a == b })
}
