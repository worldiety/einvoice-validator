package pdfa

// Status tells how far a rule of the veraPDF profile is implemented.
type Status int

const (
	// NotImplemented rules are never reported.
	NotImplemented Status = iota
	// Partial rules are checked for the common cases; the note says what
	// is not covered.
	Partial
	// Implemented rules are checked as described by the veraPDF profile.
	Implemented
)

func (s Status) String() string {
	switch s {
	case Implemented:
		return "implemented"
	case Partial:
		return "partial"
	}
	return "not implemented"
}

// Coverage describes the implementation status of a rule.
type Coverage struct {
	Status Status
	// Note explains partial coverage or why a rule is not implemented.
	Note string
}

// coverageNotes lists the rules that are partially implemented or not
// implemented. All other rules of [Rules] that a check group reports are
// implemented; a test keeps this table consistent with the check groups.
var coverageNotes = map[string]Coverage{
	"6.2.2-2":      {Partial, "detects named resources that are used by a content stream without own Resources and resolve only through inheritance: page resources from the page tree, and resources of the enclosing stream for form XObjects, patterns, Type 3 glyphs and appearance streams; unused resources are not considered"},
	"6.2.10-2":     {Partial, "transparency is detected from the content actually painted (ExtGState CA/ca/SMask/BM, images with SMask, transparency groups), not from unused resources"},
	"6.2.11.4.1-2": {Partial, "glyph lookup in Type 1 (CharStrings), CFF (charset; name-keyed fonts only if all glyph names are ISOAdobe or custom strings) and TrueType programs (cmap per ISO 32000-1, 9.6.6.4, glyph index below numGlyphs); empty TrueType outlines count as present; OpenType fonts with CFF outlines in simple fonts use the CFF charset"},
	"6.2.11.4.2-1": {Partial, "CharSet strings are compared with Type 1 CharStrings and name-keyed CFF charsets; CFF fonts using expert standard strings are skipped"},
	"6.2.11.4.2-2": {Partial, "CIDSet streams are compared with CID-keyed CFF charsets and, for CIDFontType2, with the glyphs selected by CIDToGIDMap (all glyphs of the program for Identity, as veraPDF does); CIDFontType0 fonts with bare (not CID-keyed) CFF programs are not checked"},
	"6.2.11.5-1":   {Partial, "widths are compared for TrueType (hmtx), CFF (Type 2 charstring widths), Type 1 (hsbw/sbw) programs and Type 3 glyph procedures (d0/d1); charstrings that start with a subroutine call before the width are skipped"},
	"6.2.11.6-2":   {Partial, "glyph names of Differences arrays are checked against the Latin subset of the Adobe Glyph List and uniXXXX/uXXXX names only"},
	"6.2.11.8-1":   {Partial, "a code refers to .notdef if its glyph name (Differences, base encoding or the built-in encoding of Type 1 and CFF programs) is .notdef or undefined, or if a CIDFont selects CID 0; symbolic TrueType fonts are resolved through the cmap"},
	"6.4.3-2":      {Partial, "checks that the PKCS#7 object can be parsed and contains a certificate; it is not verified that the certificate belongs to the signer"},
	"6.4.3-1":      {Partial, "the byte range must start at 0, leave out exactly the hexadecimal Contents string and end at the end of the file or of an earlier revision (a %%EOF marker); veraPDF's exact treatment of later incremental updates was not verified"},
	"6.6.2.1-4":    {Partial, "XML well-formedness comes from the shared XML parser (which rejects DTD internal subsets); RDF is checked for the subset the Adobe XMP toolkit accepts (node and property elements, arrays, parseType Resource, rdf:value, duplicate properties, mismatched rdf:about), not for every error the toolkit reports"},
	"6.6.2.3.1-2":  {Partial, "the value types of veraPDF's predefined schemas (XMP 2005, without closed choice checks) and of extension schemas are validated; Date uses an ISO 8601 pattern mimicking the XMP toolkit and XPath values are only checked to be simple values"},
	"6.2.11.3.1-1": {Partial, "for predefined CMaps the character collection and supplement come from a built-in table of ISO 32000-1, Table 118"},
}

func coverageOf(id string) Coverage {
	if cov, ok := coverageNotes[id]; ok {
		return cov
	}
	for _, g := range checkGroups {
		for _, r := range g.rules {
			if r == id {
				return Coverage{Status: Implemented}
			}
		}
	}
	return Coverage{Status: NotImplemented, Note: "not implemented"}
}
