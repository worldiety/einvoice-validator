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
	"6.2.11.4.1-2": {Partial, predefinedCMapNote},
	"6.2.11.5-1":   {Partial, predefinedCMapNote},
	"6.2.11.8-1":   {Partial, predefinedCMapNote},
	"6.6.2.1-4":    {Partial, "the XMP toolkit's parsing (Xerces without DOCTYPE, its Latin-1 and control character fallback, ParseRDF) is ported; packets in encodings that Xerces decodes with other Java charsets than UTF-8, UTF-16, UCS-4, US-ASCII, ISO-8859-1, ISO-8859-15 and windows-1252 are read with the toolkit's UTF-8/Latin-1 fallback, which gives veraPDF's verdict for ASCII based encodings as long as element and attribute names are ASCII, but not for EBCDIC, ISO-2022 or UTF-7 packets (porting the JDK charsets is out of scope); elements nested deeper than 3000 levels are rejected"},
}

// predefinedCMapNote explains the gap of the glyph rules.
const predefinedCMapNote = "glyphs are checked like veraPDF's GFGlyph, with ports of its TrueType, CFF, Type 1 and Type 3 readers " +
	"and of its CMap parser; text shown with a Type 0 font whose CMap is a predefined CJK CMap (by name, or used by an embedded " +
	"CMap through usecmap or UseCMap) is not checked, because veraPDF reads these CMaps from the 74 Adobe CMap files it bundles " +
	"(about 1 MB compressed), which are not included here; Identity-H and Identity-V are built in"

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
