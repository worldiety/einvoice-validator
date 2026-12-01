package xsd

import (
	"fmt"
	"math/rand/v2"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// elems are the element declarations of the random content models; their
// names are single letters, so that a sequence of children is a string.
var elems = func() map[byte]*elementDecl {
	m := map[byte]*elementDecl{}
	for _, c := range "abcd" {
		m[byte(c)] = &elementDecl{name: qname{"urn:t", string(c)}, typ: anyType}
	}
	return m
}()

// randomParticle builds a random particle and the equivalent regular
// expression over the element names.
func randomParticle(r *rand.Rand, depth int) (*particle, string) {
	lo := r.IntN(3)
	hi := lo + r.IntN(3)
	if hi == 0 {
		hi = 1
	}
	if r.IntN(4) == 0 {
		hi = unbounded
	}
	quant := func(re string) string {
		if hi == unbounded {
			return fmt.Sprintf("(?:%s){%d,}", re, lo)
		}
		return fmt.Sprintf("(?:%s){%d,%d}", re, lo, hi)
	}
	if depth == 0 || r.IntN(3) == 0 {
		c := "abcd"[r.IntN(4)]
		return &particle{min: lo, max: hi, kind: termElement, elem: elems[c]}, quant(string(c))
	}
	p := &particle{min: lo, max: hi, kind: termSequence}
	sep := ""
	if r.IntN(2) == 0 {
		p.kind = termChoice
		sep = "|"
	}
	var parts []string
	for range 1 + r.IntN(3) {
		c, re := randomParticle(r, depth-1)
		p.children = append(p.children, c)
		parts = append(parts, re)
	}
	return p, quant(strings.Join(parts, sep))
}

// accepts runs a compiled model over a string of element names.
func accepts(cm *contentModel, word string) bool {
	m := cm.newMatcher()
	for i := 0; i < len(word); i++ {
		if _, ok := m.step(qname{"urn:t", word[i : i+1]}); !ok {
			return false
		}
	}
	return m.accepting()
}

// TestModelAgainstRegexp compares the counter automaton with Go's regexp
// on random content models, deterministic or not, and random words.
func TestModelAgainstRegexp(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	checked := 0
	for range modelRuns() {
		p, src := randomParticle(r, 3)
		root := &particle{min: 1, max: 1, kind: termSequence, children: []*particle{p}}
		cm, err := buildModel(root)
		if err != nil {
			t.Fatal(err)
		}
		re := regexp.MustCompile("^(?:" + src + ")$")
		for range 40 {
			n := r.IntN(9)
			var sb strings.Builder
			for range n {
				sb.WriteByte("abcd"[r.IntN(4)])
			}
			word := sb.String()
			if got, want := accepts(cm, word), re.MatchString(word); got != want {
				t.Fatalf("model %s, word %q: got %v, want %v", src, word, got, want)
			}
			checked++
		}
		// words the expression accepts, to exercise the accepting paths
		for range 5 {
			word := sample(r, p, 0)
			if word == "" && !re.MatchString("") {
				continue
			}
			if !re.MatchString(word) {
				t.Fatalf("sampler bug: %s does not match %q", src, word)
			}
			if !accepts(cm, word) {
				t.Fatalf("model %s rejects %q", src, word)
			}
			checked++
		}
	}
	t.Logf("%d words checked", checked)
}

// sample returns a random word of a particle's language.
func sample(r *rand.Rand, p *particle, depth int) string {
	n := p.min
	extra := 2
	if p.max != unbounded {
		extra = p.max - p.min
	}
	if extra > 0 {
		n += r.IntN(extra + 1)
	}
	var sb strings.Builder
	for range n {
		switch p.kind {
		case termElement:
			sb.WriteString(p.elem.name.local)
		case termSequence:
			for _, c := range p.children {
				sb.WriteString(sample(r, c, depth+1))
			}
		case termChoice:
			if len(p.children) > 0 {
				sb.WriteString(sample(r, p.children[r.IntN(len(p.children))], depth+1))
			}
		}
	}
	return sb.String()
}

// modelRuns is the number of random models of TestModelAgainstRegexp,
// $XSD_MODEL_RUNS if set.
func modelRuns() int {
	if n, err := strconv.Atoi(os.Getenv("XSD_MODEL_RUNS")); err == nil {
		return n
	}
	return 3000
}

func TestModelLargeMaxOccurs(t *testing.T) {
	p := &particle{min: 1, max: 1, kind: termSequence, children: []*particle{
		{min: 3, max: 1_000_000, kind: termElement, elem: elems['a']},
		{min: 0, max: 1, kind: termElement, elem: elems['b']},
	}}
	cm, err := compileModel(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(cm.positions) != 2 {
		t.Fatalf("occurrences unfolded: %d positions", len(cm.positions))
	}
	start := time.Now()
	if !accepts(cm, strings.Repeat("a", 1_000_000)+"b") {
		t.Error("a{1000000}b rejected")
	}
	if accepts(cm, strings.Repeat("a", 1_000_001)) {
		t.Error("a{1000001} accepted")
	}
	if accepts(cm, "aab") {
		t.Error("aab accepted")
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("matching took %v", d)
	}
}

// TestModelNestedCounters checks a nesting of counted particles whose
// configuration sets grow (a{1,50}){1,50}: matching stays polynomial.
func TestModelNestedCounters(t *testing.T) {
	inner := &particle{min: 1, max: 50, kind: termElement, elem: elems['a']}
	p := &particle{min: 1, max: 50, kind: termSequence, children: []*particle{inner,
		{min: 0, max: 1, kind: termElement, elem: elems['b']}}}
	cm, err := compileModel(&particle{min: 1, max: 1, kind: termSequence, children: []*particle{p}})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		n    int
		want bool
	}{{1, true}, {50, true}, {2500, true}, {2501, false}} {
		if got := accepts(cm, strings.Repeat("a", c.n)); got != c.want {
			t.Errorf("a×%d: got %v", c.n, got)
		}
	}
}

func TestModelUPA(t *testing.T) {
	cases := []struct {
		name string
		p    *particle
	}{
		{"optional then same", &particle{min: 1, max: 1, kind: termSequence, children: []*particle{
			{min: 0, max: 1, kind: termElement, elem: elems['a']},
			{min: 1, max: 1, kind: termElement, elem: elems['a']}}}},
		{"choice of same", &particle{min: 1, max: 1, kind: termChoice, children: []*particle{
			{min: 1, max: 1, kind: termElement, elem: elems['a']},
			{min: 1, max: 1, kind: termSequence, children: []*particle{
				{min: 1, max: 1, kind: termElement, elem: elems['a']},
				{min: 1, max: 1, kind: termElement, elem: elems['b']}}}}}},
		{"wildcard and element", &particle{min: 1, max: 1, kind: termSequence, children: []*particle{
			{min: 0, max: 1, kind: termWildcard, wild: &wildcard{mode: nsAny}},
			{min: 1, max: 1, kind: termElement, elem: elems['a']}}}},
		{"two wildcards", &particle{min: 1, max: 1, kind: termSequence, children: []*particle{
			{min: 0, max: 1, kind: termWildcard, wild: &wildcard{mode: nsNot, ns: []string{"urn:x"}}},
			{min: 1, max: 1, kind: termWildcard, wild: &wildcard{mode: nsSet, ns: []string{"urn:t"}}}}}},
	}
	for _, c := range cases {
		if _, err := compileModel(c.p); err == nil || !strings.Contains(err.Error(), "Unique Particle Attribution") {
			t.Errorf("%s: got %v", c.name, err)
		}
	}
	// disjoint wildcard and element
	ok := &particle{min: 1, max: 1, kind: termSequence, children: []*particle{
		{min: 0, max: unbounded, kind: termWildcard, wild: &wildcard{mode: nsNot, ns: []string{"urn:t"}}},
		{min: 1, max: 1, kind: termElement, elem: elems['a']}}}
	if _, err := compileModel(ok); err != nil {
		t.Error(err)
	}
}

func TestModelAll(t *testing.T) {
	p := &particle{min: 1, max: 1, kind: termAll, children: []*particle{
		{min: 1, max: 1, kind: termElement, elem: elems['a']},
		{min: 0, max: 1, kind: termElement, elem: elems['b']},
		{min: 1, max: 1, kind: termElement, elem: elems['c']}}}
	cm, err := compileModel(p)
	if err != nil {
		t.Fatal(err)
	}
	for word, want := range map[string]bool{"ac": true, "ca": true, "bca": true, "abc": true, "a": false, "aac": false, "": false, "ad": false} {
		if got := accepts(cm, word); got != want {
			t.Errorf("%q: got %v", word, got)
		}
	}
	p.min = 0
	cm, _ = compileModel(p)
	if !accepts(cm, "") || accepts(cm, "b") {
		t.Error("optional xs:all")
	}
}
