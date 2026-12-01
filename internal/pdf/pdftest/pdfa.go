package pdftest

import (
	"encoding/binary"
	"fmt"
	"strings"
)

// Doc is a minimal PDF/A-3b document: catalog, page tree with one page,
// a content stream, XMP metadata and an sRGB-like output intent. The
// fields can be changed before calling [Doc.Bytes]; further objects are
// added with the methods of the embedded [File].
type Doc struct {
	File
	// Object numbers of the predefined objects.
	Catalog, Pages, Page, Contents, Metadata, OutputIntent, Profile int

	// CatalogExtra are additional catalog entries.
	CatalogExtra string
	// PageExtra are additional page entries.
	PageExtra string
	// MediaBox of the page.
	MediaBox string
	// Resources is the page resource dictionary (without << >>).
	Resources string
	// Content is the page content.
	Content string
	// NoMetadata omits the Metadata entry of the catalog.
	NoMetadata bool
	// XMP replaces the whole metadata stream content if not empty.
	XMP string
	// XMPProperties are additional XML inside the rdf:RDF element.
	XMPProperties string
	// Part and Conformance of the PDF/A identification ("3", "B").
	Part, Conformance string
	// NoOutputIntent omits the output intent.
	NoOutputIntent bool
	// OutputIntentExtra are additional output intent entries.
	OutputIntentExtra string
	// ProfileClass and ProfileSpace of the output profile.
	ProfileClass, ProfileSpace string
}

// NewDoc creates a minimal valid PDF/A-3b document.
func NewDoc() *Doc {
	d := &Doc{Part: "3", Conformance: "B", MediaBox: "[0 0 595 842]", ProfileClass: "mntr", ProfileSpace: "RGB "}
	d.Catalog = d.Add("")
	d.Pages = d.Add("")
	d.Page = d.Add("")
	d.Contents = d.AddStream("<<>>", nil)
	d.Metadata = d.AddStream("<</Type /Metadata /Subtype /XML>>", nil)
	d.OutputIntent = d.Add("")
	d.Profile = d.AddStream("<</N 3>>", nil)
	return d
}

// XMPPacket returns an XMP packet with the PDF/A identification and the
// given additional rdf:RDF content.
func XMPPacket(part, conformance, extra string) string {
	return `<?xpacket begin="` + "\uFEFF" + `" id="W5M0MpCehiHzreSzNTczkc9d"?>
<x:xmpmeta xmlns:x="adobe:ns:meta/">
 <rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">
  <rdf:Description rdf:about="" xmlns:pdfaid="http://www.aiim.org/pdfa/ns/id/">
   <pdfaid:part>` + part + `</pdfaid:part>
   <pdfaid:conformance>` + conformance + `</pdfaid:conformance>
  </rdf:Description>
` + extra + `
 </rdf:RDF>
</x:xmpmeta>
<?xpacket end="w"?>`
}

// ICCProfile returns a minimal ICC profile: a header and an empty tag
// table.
func ICCProfile(class, space string, major byte) []byte {
	p := make([]byte, 132)
	binary.BigEndian.PutUint32(p[0:], 132)
	p[8] = major
	p[9] = 0x10
	copy(p[12:16], class)
	copy(p[16:20], space)
	copy(p[20:24], "XYZ ")
	copy(p[36:40], "acsp")
	return p
}

// Bytes writes the document.
func (d *Doc) Bytes() []byte {
	cat := fmt.Sprintf("<</Type /Catalog /Pages %d 0 R", d.Pages)
	if !d.NoMetadata {
		cat += fmt.Sprintf(" /Metadata %d 0 R", d.Metadata)
	}
	if !d.NoOutputIntent {
		cat += fmt.Sprintf(" /OutputIntents [%d 0 R]", d.OutputIntent)
	}
	d.Set(d.Catalog, cat+" "+d.CatalogExtra+">>")
	d.Set(d.Pages, fmt.Sprintf("<</Type /Pages /Kids [%d 0 R] /Count 1>>", d.Page))
	d.Set(d.Page, fmt.Sprintf("<</Type /Page /Parent %d 0 R /MediaBox %s /Resources <<%s>> /Contents %d 0 R %s>>",
		d.Pages, d.MediaBox, d.Resources, d.Contents, d.PageExtra))
	d.Object(d.Contents).Stream = []byte(d.Content)
	xmp := d.XMP
	if xmp == "" {
		xmp = XMPPacket(d.Part, d.Conformance, d.XMPProperties)
	}
	d.Object(d.Metadata).Stream = []byte(xmp)
	d.Set(d.OutputIntent, fmt.Sprintf("<</Type /OutputIntent /S /GTS_PDFA1 /OutputConditionIdentifier (sRGB) /DestOutputProfile %d 0 R %s>>",
		d.Profile, d.OutputIntentExtra))
	d.Object(d.Profile).Stream = ICCProfile(d.ProfileClass, d.ProfileSpace, 2)
	if strings.TrimSpace(d.Trailer) == "" || !strings.Contains(d.Trailer, "/Root") {
		d.Trailer = fmt.Sprintf("/Root %d 0 R ", d.Catalog) + d.Trailer
	}
	return d.File.Bytes()
}
