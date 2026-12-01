package xsd

// Namespace URIs of XML Schema.
const (
	xsdNS = "http://www.w3.org/2001/XMLSchema"
	xsiNS = "http://www.w3.org/2001/XMLSchema-instance"
)

// qname is an expanded name.
type qname struct {
	ns, local string
}

// String returns the name in the {namespace}local notation of libxml2.
func (q qname) String() string {
	if q.ns == "" {
		return q.local
	}
	return "{" + q.ns + "}" + q.local
}

// nsResolver resolves namespace prefixes; *dom.Node implements it.
type nsResolver interface {
	LookupNamespace(prefix string) (string, bool)
}

// derivSet is a set of derivation methods (block and final values).
type derivSet uint8

const (
	derivExtension derivSet = 1 << iota
	derivRestriction
	derivSubstitution
	derivList
	derivUnion
)

type resolveState uint8

const (
	unresolved resolveState = iota
	resolving
	resolved
)

// occurrence bound for maxOccurs="unbounded".
const unbounded = -1
