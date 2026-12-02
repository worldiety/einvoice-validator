package xslt

import (
	"github.com/worldiety/einvoice-validator/internal/dom"
	"github.com/worldiety/einvoice-validator/internal/xpath"
)

// Schematron stylesheets compiled by the ISO skeleton have a mode per
// pattern, and each mode walks the whole document with a rule like
//
//	<xsl:template match="@*|node()" mode="M7" priority="-2">
//	  <xsl:apply-templates mode="M7" select="@*|*"/>
//	</xsl:template>
//
// although its other rules match a few element names only. A mode is
// prunable if every template rule is either silent (an empty body, or an
// apply-templates in the same mode that selects children, descendants or
// attributes, without parameters and with a pattern without predicates) or
// matches document nodes or elements or attributes with a fixed local name,
// and if text nodes (and attributes, where silent rules select them) are
// matched by silent rules. Applying templates in a prunable mode to a node
// whose subtree contains no node a non-silent rule can match produces
// nothing and raises no error, so the node is skipped.

// maxPruneWords bounds the number of target keys of a stylesheet (64 per
// word) for which pruning is used.
const maxPruneWords = 8

type pruneSet = [maxPruneWords]uint64

type pruning struct {
	targets    pruneSet
	textSilent bool
	attrSilent bool
}

// targetKey is the key of a target in the key table; nodes are described
// by the same keys (see subtreeIndex).
func targetKey(t xpath.Target) string {
	switch t.Kind {
	case dom.DocumentNode:
		return "d"
	case dom.AttributeNode:
		if t.Parent != "" {
			return "a:" + t.Parent + "/" + t.Local
		}
		return "a:" + t.Local
	}
	if t.Parent != "" {
		return "e:" + t.Parent + "/" + t.Local
	}
	return "e:" + t.Local
}

// analyzePruning computes the pruning of the modes.
func (s *Stylesheet) analyzePruning() {
	keys := map[string]int{}
	targets := map[*mode][]string{}
	for name, m := range s.modes {
		if name == "#all" {
			continue
		}
		p, ts := modePruning(name, m)
		if p == nil {
			continue
		}
		for _, k := range ts {
			if _, ok := keys[k]; !ok {
				keys[k] = len(keys)
			}
		}
		m.prune = p
		targets[m] = ts
	}
	if len(keys) > maxPruneWords*64 {
		for m := range targets {
			m.prune = nil
		}
		return
	}
	for m, ts := range targets {
		for _, k := range ts {
			b := keys[k]
			m.prune.targets[b/64] |= 1 << (b % 64)
		}
	}
	s.pruneKeys = keys
}

// modePruning returns the pruning of a prunable mode and its target keys,
// or nil.
func modePruning(name string, m *mode) (*pruning, []string) {
	p := &pruning{}
	var keys []string
	attrsReached := false
	for _, r := range m.rules {
		if ok, attrs := silentRule(name, r); ok {
			attrsReached = attrsReached || attrs
			p.textSilent = p.textSilent || r.pat.MatchesAll(dom.TextNode)
			p.attrSilent = p.attrSilent || r.pat.MatchesAll(dom.AttributeNode)
			continue
		}
		ts, ok := r.pat.Targets()
		if !ok {
			return nil, nil
		}
		for _, t := range ts {
			keys = append(keys, targetKey(t))
		}
	}
	if !p.textSilent || attrsReached && !p.attrSilent {
		return nil, nil
	}
	return p, keys
}

// silentRule reports whether r produces nothing but applying templates in
// its own mode to nodes below the matched node; attrs tells whether these
// may be attributes.
func silentRule(modeName string, r *rule) (ok, attrs bool) {
	t := r.t
	if len(t.params) > 0 || r.pat.HasPredicates() {
		return false, false
	}
	switch len(t.body) {
	case 0:
		return true, false
	case 1:
		a, isApply := t.body[0].(*applyTemplatesInstr)
		if !isApply || len(a.params) > 0 || !a.current && a.mode != modeName {
			return false, false
		}
		if a.sel == nil {
			return true, false
		}
		return a.sel.Downward()
	}
	return false, false
}

// subtreeIndex describes the nodes of a tree by the target keys of the
// stylesheet: for an element or the document node, the keys of all nodes
// in its subtree (including attributes); for an attribute, its own keys.
type subtreeIndex struct {
	slot []int32 // by dom.Node.Order(); -1 for other nodes
	sets []pruneSet
}

func (x *executor) subtreeIndex(t *dom.Tree) *subtreeIndex {
	if st, ok := x.subtrees[t]; ok {
		return st
	}
	b := &indexBuilder{keys: x.s.pruneKeys, intern: map[pruneSet]int32{}, st: &subtreeIndex{}, bits: map[nameKey]pruneSet{}}
	b.walk(t.Root(), "")
	if x.subtrees == nil {
		x.subtrees = map[*dom.Tree]*subtreeIndex{}
	}
	x.subtrees[t] = b.st
	return b.st
}

type indexBuilder struct {
	keys   map[string]int
	intern map[pruneSet]int32
	st     *subtreeIndex
	// bits memoizes the key bits of a name and parent name.
	bits map[nameKey]pruneSet
}

type nameKey struct {
	attr          bool
	parent, local string
}

// add adds the keys of an element or attribute (attr) with a local name
// and the local name of its parent element.
func (b *indexBuilder) add(set *pruneSet, attr bool, parent, local string) {
	k := nameKey{attr, parent, local}
	own, ok := b.bits[k]
	if !ok {
		prefix := "e:"
		if attr {
			prefix = "a:"
		}
		b.set(&own, prefix+local)
		b.set(&own, prefix+parent+"/"+local)
		b.bits[k] = own
	}
	for i := range set {
		set[i] |= own[i]
	}
}

func (b *indexBuilder) set(set *pruneSet, key string) {
	if k, ok := b.keys[key]; ok {
		set[k/64] |= 1 << (k % 64)
	}
}

func (b *indexBuilder) store(n *dom.Node, set pruneSet) {
	id, ok := b.intern[set]
	if !ok {
		id = int32(len(b.st.sets))
		b.st.sets = append(b.st.sets, set)
		b.intern[set] = id
	}
	o := n.Order()
	for len(b.st.slot) <= o {
		b.st.slot = append(b.st.slot, -1)
	}
	b.st.slot[o] = id
}

// walk computes the set of n, whose parent has the local name parent.
func (b *indexBuilder) walk(n *dom.Node, parent string) pruneSet {
	var set pruneSet
	switch n.Kind() {
	case dom.DocumentNode:
		b.set(&set, "d")
	case dom.ElementNode:
		local := n.LocalName()
		b.add(&set, false, parent, local)
		for _, a := range n.Attributes() {
			var own pruneSet
			b.add(&own, true, local, a.LocalName())
			b.store(a, own)
			for i := range set {
				set[i] |= own[i]
			}
		}
	default:
		return set
	}
	for _, c := range n.Children() {
		if k := c.Kind(); k != dom.ElementNode {
			continue
		}
		cs := b.walk(c, n.LocalName())
		for i := range set {
			set[i] |= cs[i]
		}
	}
	b.store(n, set)
	return set
}

// skip reports whether applying templates of a prunable mode to n
// produces nothing.
func (x *executor) skip(p *pruning, n *dom.Node) bool {
	switch n.Kind() {
	case dom.TextNode:
		return p.textSilent
	case dom.CommentNode, dom.ProcessingInstructionNode:
		return true
	case dom.AttributeNode:
		if !p.attrSilent {
			return false
		}
	case dom.ElementNode, dom.DocumentNode:
	default:
		return false
	}
	st := x.subtreeIndex(n.Tree())
	o := n.Order()
	if o >= len(st.slot) || st.slot[o] < 0 {
		return false
	}
	set := &st.sets[st.slot[o]]
	for i := range set {
		if set[i]&p.targets[i] != 0 {
			return false
		}
	}
	return true
}
