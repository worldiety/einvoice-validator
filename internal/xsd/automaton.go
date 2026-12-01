package xsd

import (
	"fmt"
	"slices"
	"sort"
)

// A contentModel is a compiled particle.
//
// Sequences and choices are compiled into a Glushkov (position) automaton:
// its states are the element and wildcard particles (positions), and a
// transition leads from a position to every position that may follow it.
// Occurrence ranges other than 0..1, 1..1, 0..unbounded and 1..unbounded
// are not unfolded: the particle gets a counter, and transitions carry
// guards and updates for the counters they iterate, leave or enter. The
// automaton is simulated on a set of configurations (position and counter
// values); the Unique Particle Attribution constraint, which is checked at
// load time, keeps this set at a single configuration except for
// pathological nestings of counted particles. Matching an element costs a
// map lookup and a binary search per configuration, independent of the
// occurrence bounds.
//
// xs:all groups are matched with a set of seen positions.
type contentModel struct {
	positions []cmPos
	byName    map[qname][]int32
	wildPos   []int32

	counters []cmCounter
	active   [][]int32  // per position, the counters of the particles containing it
	start    []cmEdge   // transitions from the initial state, sorted by target
	follow   [][]cmEdge // transitions from each position, sorted by target
	final    []cmFinal  // whether the model may end at each position
	nullable bool       // the empty sequence matches

	all      bool
	allMin   int
	required []bool
}

type cmPos struct {
	elem *elementDecl
	wild *wildcard
}

func (p cmPos) matches(q qname) bool {
	if p.elem != nil {
		return p.elem.name == q
	}
	return p.wild.allows(q.ns)
}

func (p cmPos) String() string {
	if p.elem != nil {
		return p.elem.name.String()
	}
	return p.wild.String()
}

type cmCounter struct{ min, max int }

// cmEdge is a transition to position to. exits lists the counters of the
// particles left that must have reached their minimum, iter the counter of
// the particle that starts another iteration (-1 for none or an uncounted
// one), enters the counters of the particles entered.
type cmEdge struct {
	to     int32
	iter   int32
	exits  []int32
	enters []int32
}

type cmFinal struct {
	ok    bool
	exits []int32
}

// cmNode is a node of the normalized particle tree.
type cmNode struct {
	min, max     int
	leaf, choice bool
	pos          int32
	children     []*cmNode
	parent       *cmNode
	counter      int32
	nullable     bool // the particle may match nothing
	bodyNullable bool // one iteration of its term may match nothing
	first, last  []int32
}

// compileModel compiles a particle. It fails if the model violates Unique
// Particle Attribution or Element Declarations Consistent.
func compileModel(p *particle) (*contentModel, error) {
	cm, err := buildModel(p)
	if err != nil {
		return nil, err
	}
	if cm.all {
		return cm, nil
	}
	if err := cm.checkUPA(); err != nil {
		return nil, err
	}
	if err := cm.checkEDC(); err != nil {
		return nil, err
	}
	return cm, nil
}

// buildModel compiles a particle without the schema constraints on
// content models; the automaton is correct for any particle.
func buildModel(p *particle) (*contentModel, error) {
	cm := &contentModel{byName: map[qname][]int32{}}
	if p.kind == termAll {
		cm.all = true
		cm.allMin = p.min
		for _, c := range p.children {
			cm.addPos(cmPos{elem: c.elem})
			cm.required = append(cm.required, c.min > 0)
		}
		for name, ps := range cm.byName {
			if len(ps) > 1 {
				return nil, fmt.Errorf("element %s occurs twice in xs:all", name)
			}
		}
		return cm, nil
	}
	root := cm.build(p)
	var leaves []*cmNode
	cm.analyze(root, nil, &leaves)
	slices.SortFunc(leaves, func(a, b *cmNode) int { return int(a.pos - b.pos) })
	cm.follow = make([][]cmEdge, len(cm.positions))
	cm.final = make([]cmFinal, len(cm.positions))
	cm.active = make([][]int32, len(cm.positions))
	for i, leaf := range leaves {
		cm.active[i] = pathCounters(leaf, nil, false)
	}
	cm.edges(root, leaves)
	for _, q := range root.first {
		cm.start = append(cm.start, cmEdge{to: q, iter: -1, enters: pathCounters(leaves[q], nil, false)})
	}
	for _, p := range root.last {
		cm.final[p] = cmFinal{ok: true, exits: pathCounters(leaves[p], nil, true)}
	}
	cm.nullable = root.nullable
	cm.start = sortEdges(cm.start)
	for i := range cm.follow {
		cm.follow[i] = sortEdges(cm.follow[i])
	}
	return cm, nil
}

func (cm *contentModel) addPos(p cmPos) int32 {
	i := int32(len(cm.positions))
	cm.positions = append(cm.positions, p)
	if p.elem != nil {
		cm.byName[p.elem.name] = append(cm.byName[p.elem.name], i)
	} else {
		cm.wildPos = append(cm.wildPos, i)
	}
	return i
}

// build converts a particle into a normalized tree: nested groups of the
// same kind that occur exactly once are flattened, and single-child groups
// are merged with their child where the occurrence ranges allow it.
func (cm *contentModel) build(p *particle) *cmNode {
	switch p.kind {
	case termElement:
		return &cmNode{min: p.min, max: p.max, leaf: true, pos: cm.addPos(cmPos{elem: p.elem})}
	case termWildcard:
		return &cmNode{min: p.min, max: p.max, leaf: true, pos: cm.addPos(cmPos{wild: p.wild})}
	}
	n := &cmNode{min: p.min, max: p.max, choice: p.kind == termChoice}
	for _, c := range p.children {
		cn := cm.build(c)
		if !cn.leaf && cn.choice == n.choice && cn.min == 1 && cn.max == 1 {
			n.children = append(n.children, cn.children...)
			continue
		}
		n.children = append(n.children, cn)
	}
	if len(n.children) == 1 {
		c := n.children[0]
		switch {
		case n.min == 1 && n.max == 1:
			return c
		case c.min == 1 && c.max == 1:
			c.min, c.max = n.min, n.max
			return c
		}
	}
	return n
}

func (cm *contentModel) analyze(n, parent *cmNode, leaves *[]*cmNode) {
	n.parent = parent
	n.counter = -1
	switch {
	case n.leaf:
		*leaves = append(*leaves, n)
		n.first, n.last = []int32{n.pos}, []int32{n.pos}
	case n.choice:
		for _, c := range n.children {
			cm.analyze(c, n, leaves)
			n.bodyNullable = n.bodyNullable || c.nullable
			n.first = append(n.first, c.first...)
			n.last = append(n.last, c.last...)
		}
	default:
		n.bodyNullable = true
		for _, c := range n.children {
			cm.analyze(c, n, leaves)
		}
		for _, c := range n.children {
			n.first = append(n.first, c.first...)
			if !c.nullable {
				n.bodyNullable = false
				break
			}
		}
		for i := len(n.children) - 1; i >= 0; i-- {
			c := n.children[i]
			n.last = append(n.last, c.last...)
			if !c.nullable {
				break
			}
		}
	}
	n.nullable = n.min == 0 || n.bodyNullable
	if !(n.min <= 1 && (n.max == 1 || n.max == unbounded)) {
		n.counter = int32(len(cm.counters))
		cm.counters = append(cm.counters, cmCounter{n.min, n.max})
	}
}

// pathCounters collects the counters on the path from leaf up to (not
// including) stop, or to the root if stop is nil. For exits, only counters
// whose minimum must be checked are collected.
func pathCounters(leaf, stop *cmNode, exits bool) []int32 {
	var res []int32
	for n := leaf; n != nil && n != stop; n = n.parent {
		if n.counter < 0 {
			continue
		}
		if exits && (n.min <= 1 || n.bodyNullable) {
			continue
		}
		res = append(res, n.counter)
	}
	return res
}

func (cm *contentModel) edges(n *cmNode, leaves []*cmNode) {
	add := func(p, q int32, at *cmNode, iter int32) {
		cm.follow[p] = append(cm.follow[p], cmEdge{
			to:     q,
			iter:   iter,
			exits:  pathCounters(leaves[p], at, true),
			enters: pathCounters(leaves[q], at, false),
		})
	}
	if !n.leaf && !n.choice {
		for i, ci := range n.children {
			for j := i + 1; j < len(n.children); j++ {
				cj := n.children[j]
				for _, p := range ci.last {
					for _, q := range cj.first {
						add(p, q, n, -1)
					}
				}
				if !cj.nullable {
					break
				}
			}
		}
	}
	if n.max > 1 || n.max == unbounded {
		for _, p := range n.last {
			for _, q := range n.first {
				add(p, q, n, n.counter)
			}
		}
	}
	for _, c := range n.children {
		cm.edges(c, leaves)
	}
}

func sortEdges(es []cmEdge) []cmEdge {
	sort.SliceStable(es, func(i, j int) bool { return es[i].to < es[j].to })
	// remove duplicates
	out := es[:0]
	for _, e := range es {
		dup := false
		for k := len(out) - 1; k >= 0 && out[k].to == e.to; k-- {
			if out[k].iter == e.iter && slices.Equal(out[k].exits, e.exits) && slices.Equal(out[k].enters, e.enters) {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, e)
		}
	}
	return slices.Clip(out)
}

// checkUPA verifies that from every state, no two different positions
// compete for the same element (Unique Particle Attribution).
func (cm *contentModel) checkUPA() error {
	check := func(es []cmEdge) error {
		var targets []int32
		for _, e := range es {
			if len(targets) == 0 || targets[len(targets)-1] != e.to {
				targets = append(targets, e.to)
			}
		}
		for i, a := range targets {
			for _, b := range targets[i+1:] {
				if overlap(cm.positions[a], cm.positions[b]) {
					return fmt.Errorf("the content model is not deterministic: %s and %s compete (Unique Particle Attribution)", cm.positions[a], cm.positions[b])
				}
			}
		}
		return nil
	}
	if err := check(cm.start); err != nil {
		return err
	}
	for _, es := range cm.follow {
		if err := check(es); err != nil {
			return err
		}
	}
	return nil
}

func overlap(a, b cmPos) bool {
	switch {
	case a.elem != nil && b.elem != nil:
		return a.elem.name == b.elem.name
	case a.elem != nil:
		return b.wild.allows(a.elem.name.ns)
	case b.elem != nil:
		return a.wild.allows(b.elem.name.ns)
	}
	wa, wb := a.wild, b.wild
	switch {
	case wa.mode == nsAny || wb.mode == nsAny:
		return !(wa.mode == nsSet && len(wa.ns) == 0) && !(wb.mode == nsSet && len(wb.ns) == 0)
	case wa.mode == nsSet:
		for _, n := range wa.ns {
			if wb.allows(n) {
				return true
			}
		}
		return false
	case wb.mode == nsSet:
		return overlap(b, a)
	case wa.mode == nsNot && wb.mode == nsNot:
		return true
	}
	return false
}

// checkEDC verifies that element particles with the same name have the
// same type (Element Declarations Consistent).
func (cm *contentModel) checkEDC() error {
	for name, ps := range cm.byName {
		for _, p := range ps[1:] {
			if cm.positions[p].elem.typ != cm.positions[ps[0]].elem.typ {
				return fmt.Errorf("element %s is declared twice with different types", name)
			}
		}
	}
	return nil
}

// lookup returns the first position matching q in the whole model, for
// the validation of children after a content model error.
func (cm *contentModel) lookup(q qname) (cmPos, bool) {
	if ps := cm.byName[q]; len(ps) > 0 {
		return cm.positions[ps[0]], true
	}
	for _, p := range cm.wildPos {
		if cm.positions[p].wild.allows(q.ns) {
			return cm.positions[p], true
		}
	}
	return cmPos{}, false
}

// cmConfig is a configuration of the automaton.
type cmConfig struct {
	pos int32 // -1 initial state
	ctr []int32
}

// maxConfigs bounds the configuration set. Under Unique Particle
// Attribution all configurations share one position and differ in counter
// values only; the set exceeds a few entries only for nestings of counted
// particles such as (a{1,50}){1,50}, whose configurations are bounded by
// the product of the counter ranges. Beyond the bound, configurations are
// dropped, which may reject a valid sequence of such a model.
const maxConfigs = 1 << 16

// matcher runs a content model over the children of one element.
type matcher struct {
	cm   *contentModel
	cur  []cmConfig
	next []cmConfig
	set  map[string]struct{} // deduplicates large configuration sets
	key  []byte
	seen []bool
	nall int
}

func (cm *contentModel) newMatcher() *matcher {
	m := &matcher{}
	m.reset(cm)
	return m
}

// reset prepares m for a new run of cm, reusing its buffers.
func (m *matcher) reset(cm *contentModel) {
	m.cm = cm
	m.cur, m.next = m.cur[:0], m.next[:0]
	clear(m.set)
	m.nall = 0
	if cm.all {
		m.seen = slices.Grow(m.seen[:0], len(cm.positions))[:len(cm.positions)]
		clear(m.seen)
		return
	}
	var ctr []int32
	if len(cm.counters) > 0 {
		ctr = make([]int32, len(cm.counters))
	}
	m.cur = append(m.cur, cmConfig{pos: -1, ctr: ctr})
}

func (m *matcher) edgesFrom(pos int32) []cmEdge {
	if pos < 0 {
		return m.cm.start
	}
	return m.cm.follow[pos]
}

func (m *matcher) guard(c cmConfig, e *cmEdge) bool {
	for _, x := range e.exits {
		if int(c.ctr[x]) < m.cm.counters[x].min {
			return false
		}
	}
	if e.iter >= 0 {
		if max := m.cm.counters[e.iter].max; max != unbounded && int(c.ctr[e.iter]) >= max {
			return false
		}
	}
	return true
}

// apply returns the configuration after an edge. Only the counters of the
// particles containing the new position are kept, so that configurations
// differing in counters that no longer matter are merged.
func (m *matcher) apply(c cmConfig, e *cmEdge) cmConfig {
	nc := cmConfig{pos: e.to}
	if c.ctr == nil {
		return nc
	}
	nc.ctr = make([]int32, len(c.ctr))
	for _, x := range m.cm.active[e.to] {
		nc.ctr[x] = c.ctr[x]
	}
	if e.iter >= 0 {
		k := m.cm.counters[e.iter]
		if k.max != unbounded || int(nc.ctr[e.iter]) < k.min {
			nc.ctr[e.iter]++ // saturates at min for unbounded maxima
		}
	}
	for _, x := range e.enters {
		nc.ctr[x] = 1
	}
	return nc
}

func (m *matcher) addNext(c cmConfig) {
	if len(m.next) < 8 {
		for _, o := range m.next {
			if o.pos == c.pos && slices.Equal(o.ctr, c.ctr) {
				return
			}
		}
	} else {
		if m.set == nil {
			m.set = map[string]struct{}{}
		}
		if len(m.set) == 0 {
			for _, o := range m.next {
				m.set[string(m.encode(o))] = struct{}{}
			}
		}
		k := m.encode(c)
		if _, dup := m.set[string(k)]; dup {
			return
		}
		m.set[string(k)] = struct{}{}
	}
	if len(m.next) < maxConfigs {
		m.next = append(m.next, c)
	}
}

func (m *matcher) encode(c cmConfig) []byte {
	m.key = m.key[:0]
	for _, v := range append([]int32{c.pos}, c.ctr...) {
		m.key = append(m.key, byte(v), byte(v>>8), byte(v>>16), byte(v>>24))
	}
	return m.key
}

// step consumes an element and returns the matched position.
func (m *matcher) step(q qname) (int32, bool) {
	cm := m.cm
	if cm.all {
		for _, p := range cm.byName[q] {
			if !m.seen[p] {
				m.seen[p] = true
				m.nall++
				return p, true
			}
		}
		return -1, false
	}
	matched := int32(-1)
	m.next = m.next[:0]
	clear(m.set)
	for _, x := range cm.byName[q] {
		m.try(x, &matched)
	}
	for _, x := range cm.wildPos {
		if cm.positions[x].wild.allows(q.ns) {
			m.try(x, &matched)
		}
	}
	if matched < 0 {
		return -1, false
	}
	m.cur, m.next = m.next, m.cur[:0]
	return matched, true
}

// try follows the edges to position x from every configuration.
func (m *matcher) try(x int32, matched *int32) {
	for _, c := range m.cur {
		es := m.edgesFrom(c.pos)
		i, _ := slices.BinarySearchFunc(es, x, func(e cmEdge, x int32) int { return int(e.to - x) })
		for ; i < len(es) && es[i].to == x; i++ {
			if m.guard(c, &es[i]) {
				m.addNext(m.apply(c, &es[i]))
				if *matched < 0 {
					*matched = x
				}
			}
		}
	}
}

// accepting reports whether the children seen so far complete the model.
func (m *matcher) accepting() bool {
	cm := m.cm
	if cm.all {
		if m.nall == 0 && cm.allMin == 0 {
			return true
		}
		for i, r := range cm.required {
			if r && !m.seen[i] {
				return false
			}
		}
		return true
	}
	for _, c := range m.cur {
		if c.pos < 0 {
			if cm.nullable {
				return true
			}
			continue
		}
		f := cm.final[c.pos]
		if !f.ok {
			continue
		}
		ok := true
		for _, x := range f.exits {
			if int(c.ctr[x]) < cm.counters[x].min {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

// expected returns the positions that may come next, in schema order.
func (m *matcher) expected() []int32 {
	cm := m.cm
	var res []int32
	if cm.all {
		for i, s := range m.seen {
			if !s {
				res = append(res, int32(i))
			}
		}
		return res
	}
	for _, c := range m.cur {
		es := m.edgesFrom(c.pos)
		for i := range es {
			if m.guard(c, &es[i]) {
				res = append(res, es[i].to)
			}
		}
	}
	slices.Sort(res)
	return slices.Compact(res)
}
