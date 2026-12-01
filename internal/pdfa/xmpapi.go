package pdfa

// XMP is a parsed XMP packet, exposed for container checks such as
// Factur-X that need the metadata properties.
type XMP struct {
	p *xmpPacket
}

// ParseXMP parses an XMP packet with the same RDF rules as the PDF/A
// checks. The error describes why the packet is not valid XMP.
func ParseXMP(data []byte) (*XMP, error) {
	p := parseXMP(data)
	if p.err != nil {
		return nil, p.err
	}
	return &XMP{p: p}, nil
}

// Property returns the value and the prefix of the top-level property
// ns:local. ok is false if the property is missing; simple reports
// whether the value is a simple (text) value.
func (x *XMP) Property(ns, local string) (value, prefix string, simple, ok bool) {
	for _, n := range x.p.props {
		if n.ns == ns && n.local == local {
			return n.value, n.prefix, n.kind == xmpSimple, true
		}
	}
	return "", "", false, false
}

// HasNamespace reports whether a top-level property uses namespace ns.
func (x *XMP) HasNamespace(ns string) bool {
	for _, n := range x.p.props {
		if n.ns == ns {
			return true
		}
	}
	return false
}

// ExtensionProperties returns the properties (name → value type) that the
// PDF/A extension schema container of the packet declares for namespace
// ns, and whether a schema for ns with a property list exists.
func (x *XMP) ExtensionProperties(ns string) (map[string]string, bool) {
	defs := buildExtensionDefs(nil, x.p.schemas)
	d, ok := defs[ns]
	if !ok {
		return nil, false
	}
	res := map[string]string{}
	for k, t := range d.props {
		if k[0] == ns {
			res[k[1]] = t
		}
	}
	return res, true
}

// ExtensionPrefix returns the prefix declared for namespace ns by the PDF/A
// extension schema container.
func (x *XMP) ExtensionPrefix(ns string) (string, bool) {
	if x.p.schemas == nil {
		return "", false
	}
	for _, s := range x.p.schemas.children {
		uri := s.child(nsPDFASchema, "namespaceURI")
		if uri == nil || uri.value != ns {
			continue
		}
		if p := s.child(nsPDFASchema, "prefix"); p != nil {
			return p.value, true
		}
	}
	return "", false
}
