// The rule IDs, objects and descriptions in this file are taken unchanged
// from the veraPDF validation profile PDF_A/PDFA-3B.xml
// (https://github.com/veraPDF/veraPDF-validation-profiles),
// Copyright (c) 2015 veraPDF Consortium, licensed under the Creative
// Commons Attribution 4.0 International licence
// (https://creativecommons.org/licenses/by/4.0/).

package pdfa

// Rule is a rule of the veraPDF PDF/A-3b validation profile (PDF_A/PDFA-3B.xml
// of https://github.com/veraPDF/veraPDF-validation-profiles).
type Rule struct {
	// ID is "<clause>-<testNumber>" as numbered by veraPDF, e.g. "6.1.2-1".
	ID string
	// Object is the veraPDF model object the rule applies to.
	Object string
	// Description is the rule description of the profile.
	Description string
}

// Coverage returns how far this package implements the rule.
func (r Rule) Coverage() Coverage { return coverageOf(r.ID) }

// Rules lists all 146 rules of the veraPDF PDF/A-3b profile in profile
// order.
var Rules = []Rule{
	{ID: "6.1.2-1", Object: "CosDocument", Description: "The file header shall begin at byte zero and shall consist of \"%PDF-1.n\" followed by a single EOL marker, where 'n' is a single digit number between 0 (30h) and 7 (37h)"},
	{ID: "6.1.2-2", Object: "CosDocument", Description: "The aforementioned EOL marker shall be immediately followed by a % (25h) character followed by at least four bytes, each of whose encoded byte values shall have a decimal value greater than 127"},
	{ID: "6.1.3-1", Object: "CosDocument", Description: "The file trailer dictionary shall contain the ID keyword whose value shall be File Identifiers as defined in ISO 32000-1:2008, 14.4"},
	{ID: "6.1.3-2", Object: "CosTrailer", Description: "The keyword Encrypt shall not be used in the trailer dictionary"},
	{ID: "6.1.3-3", Object: "CosDocument", Description: "No data can follow the last end-of-file marker except a single optional end-of-line marker as described in ISO 32000-1:2008, 7.5.5"},
	{ID: "6.1.4-2", Object: "CosXRef", Description: "The xref keyword and the cross-reference subsection header shall be separated by a single EOL marker"},
	{ID: "6.1.6-1", Object: "CosString", Description: "Hexadecimal strings shall contain an even number of non-white-space characters"},
	{ID: "6.1.6-2", Object: "CosString", Description: "A hexadecimal string is written as a sequence of hexadecimal digits (0–9 and either A–F or a–f)"},
	{ID: "6.1.7.1-1", Object: "CosStream", Description: "The value of the Length key specified in the stream dictionary shall match the number of bytes in the file following the LINE FEED (0Ah) character after the stream keyword and preceding the EOL marker before the endstream keyword"},
	{ID: "6.1.7.1-2", Object: "CosStream", Description: "The stream keyword shall be followed either by a CARRIAGE RETURN (0Dh) and LINE FEED (0Ah) character sequence or by a single LINE FEED (0Ah) character. The endstream keyword shall be preceded by an EOL marker"},
	{ID: "6.1.7.1-3", Object: "CosStream", Description: "A stream dictionary shall not contain the F, FFilter, or FDecodeParms keys"},
	{ID: "6.1.7.2-1", Object: "CosFilter", Description: "All standard stream filters listed in ISO 32000-1:2008, 7.4, Table 6 may be used, with the exception of LZWDecode. In addition, the Crypt filter shall not be used unless the value of the Name key in the decode parameters dictionary is Identity. Filters that are not listed in ISO 32000-1:2008, 7.4, Table 6 shall not be used"},
	{ID: "6.1.8-1", Object: "CosUnicodeName", Description: "Font names, names of colourants in Separation and DeviceN colour spaces, and structure type names, after expansion of character sequences escaped with a NUMBER SIGN (23h), if any, shall be valid UTF-8 character sequences"},
	{ID: "6.1.9-1", Object: "CosIndirect", Description: "The object number and generation number shall be separated by a single white-space character. The generation number and obj keyword shall be separated by a single white-space character. The object number and endobj keyword shall each be preceded by an EOL marker. The obj and endobj keywords shall each be followed by an EOL marker"},
	{ID: "6.1.10-1", Object: "CosIIFilter", Description: "The value of the F key in the Inline Image dictionary shall not be LZW, LZWDecode, Crypt, a value not listed in ISO 32000-1:2008, Table 6, or an array containing any such value"},
	{ID: "6.1.12-1", Object: "PDPerms", Description: "No keys other than UR3 and DocMDP shall be present in a permissions dictionary (ISO 32000-1:2008, 12.8.4, Table 258)"},
	{ID: "6.1.12-2", Object: "PDSigRef", Description: "If DocMDP is present, then the Signature References dictionary (ISO 32000-1:2008, 12.8.1, Table 253) shall not contain the keys DigestLocation, DigestMethod, and DigestValue"},
	{ID: "6.1.13-1", Object: "CosInteger", Description: "A conforming file shall not contain any integer greater than 2147483647. A conforming file shall not contain any integer less than -2147483648"},
	{ID: "6.1.13-2", Object: "CosReal", Description: "A conforming file shall not contain any real number outside the range of +/-3.403 x 10^38"},
	{ID: "6.1.13-3", Object: "CosString", Description: "A conforming file shall not contain any string longer than 32767 bytes"},
	{ID: "6.1.13-4", Object: "CosName", Description: "A conforming file shall not contain any name longer than 127 bytes"},
	{ID: "6.1.13-5", Object: "CosReal", Description: "A conforming file shall not contain any real number closer to zero than +/-1.175 x 10^(-38)"},
	{ID: "6.1.13-7", Object: "CosDocument", Description: "A conforming file shall not contain more than 8388607 indirect objects"},
	{ID: "6.1.13-8", Object: "Op_q_gsave", Description: "A conforming file shall not nest q/Q pairs by more than 28 nesting levels"},
	{ID: "6.1.13-9", Object: "PDDeviceN", Description: "A conforming file shall not contain a DeviceN colour space with more than 32 colourants"},
	{ID: "6.1.13-10", Object: "CMapFile", Description: "A conforming file shall not contain a CID value greater than 65535"},
	{ID: "6.1.13-11", Object: "CosBBox", Description: "The size of any of the page boundaries described in ISO 32000-1:2008, 14.11.2 shall not be less than 3 units in either direction, nor shall it be greater than 14 400 units in either direction"},
	{ID: "6.2.2-1", Object: "Op_Undefined", Description: "Content streams shall not contain any operators not defined in ISO 32000-1 even if such operators are bracketed by the BX/EX compatibility operators"},
	{ID: "6.2.2-2", Object: "PDContentStream", Description: "A content stream that references other objects, such as images and fonts that are necessary to fully render or process the stream, shall have an explicitly associated Resources dictionary as described in ISO 32000-1:2008, 7.8.3"},
	{ID: "6.2.3-1", Object: "ICCOutputProfile", Description: "The profile stream that is the value of the DestOutputProfile key shall either be an output profile (Device Class = \"prtr\") or a monitor profile (Device Class = \"mntr\"). The profiles shall have a colour space of either \"GRAY\", \"RGB\", or \"CMYK\""},
	{ID: "6.2.3-2", Object: "OutputIntents", Description: "If a file's OutputIntents array contains more than one entry, as might be the case where a file is compliant with this part of ISO 19005 and at the same time with PDF/X-4 or PDF/E-1, then all entries that contain a DestOutputProfile key shall have as the value of that key the same indirect object, which shall be a valid ICC profile stream"},
	{ID: "6.2.3-3", Object: "PDOutputIntent", Description: "In addition, the DestOutputProfileRef key, as defined in ISO 15930-7:2010, Annex A, shall not be present in any PDF/X OutputIntent"},
	{ID: "6.2.4.2-1", Object: "ICCInputProfile", Description: "The profile that forms the stream of an ICCBased colour space shall conform to ICC.1:1998-09, ICC.1:2001-12, ICC.1:2003-09 or ISO 15076-1"},
	{ID: "6.2.4.2-2", Object: "PDICCBasedCMYK", Description: "Overprint mode (as set by the OPM value in an ExtGState dictionary) shall not be one (1) when an ICCBased CMYK colour space is used for stroke and overprinting for stroke is set to true, or when ICCBased CMYK colour space is used for fill and overprinting for fill is set to true, or both"},
	{ID: "6.2.4.3-2", Object: "PDDeviceRGB", Description: "DeviceRGB shall only be used if a device independent DefaultRGB colour space has been set when the DeviceRGB colour space is used, or if the file has a PDF/A OutputIntent that contains an RGB destination profile"},
	{ID: "6.2.4.3-3", Object: "PDDeviceCMYK", Description: "DeviceCMYK shall only be used if a device independent DefaultCMYK colour space has been set or if a DeviceN-based DefaultCMYK colour space has been set when the DeviceCMYK colour space is used or the file has a PDF/A OutputIntent that contains a CMYK destination profile"},
	{ID: "6.2.4.3-4", Object: "PDDeviceGray", Description: "DeviceGray shall only be used if a device independent DefaultGray colour space has been set when the DeviceGray colour space is used, or if a PDF/A OutputIntent is present"},
	{ID: "6.2.4.4-1", Object: "PDDeviceN", Description: "For any spot colour used in a DeviceN or NChannel colour space, an entry in the Colorants dictionary shall be present"},
	{ID: "6.2.4.4-2", Object: "PDSeparation", Description: "All Separation arrays within a single PDF/A-3 file (including those in Colorants dictionaries) that have the same name shall have the same tintTransform and alternateSpace. In evaluating equivalence, the PDF objects shall be compared, rather than the computational result of the use of those PDF objects. Compression and whether or not an object is direct or indirect shall be ignored"},
	{ID: "6.2.5-1", Object: "PDExtGState", Description: "An ExtGState dictionary shall not contain the TR key"},
	{ID: "6.2.5-2", Object: "PDExtGState", Description: "An ExtGState dictionary shall not contain the TR2 key with a value other than Default"},
	{ID: "6.2.5-3", Object: "PDExtGState", Description: "An ExtGState dictionary shall not contain the HTP key"},
	{ID: "6.2.5-4", Object: "PDHalftone", Description: "All halftones in a conforming PDF/A-3 file shall have the value 1 or 5 for the HalftoneType key"},
	{ID: "6.2.5-5", Object: "PDHalftone", Description: "Halftones in a conforming PDF/A-3 file shall not contain a HalftoneName key"},
	{ID: "6.2.5-6", Object: "PDHalftone", Description: "The TransferFunction key in a halftone dictionary shall be used only as required by ISO 32000-1"},
	{ID: "6.2.6-1", Object: "CosRenderingIntent", Description: "Where a rendering intent is specified, its value shall be one of the four values defined in ISO 32000-1:2008, Table 70: RelativeColorimetric, AbsoluteColorimetric, Perceptual or Saturation"},
	{ID: "6.2.8-1", Object: "PDXImage", Description: "An Image dictionary shall not contain the Alternates key"},
	{ID: "6.2.8-2", Object: "PDXImage", Description: "An Image dictionary shall not contain the OPI key"},
	{ID: "6.2.8-3", Object: "PDXImage", Description: "If an Image dictionary contains the Interpolate key, its value shall be false. For an inline image, the I key shall have a value of false"},
	{ID: "6.2.8-4", Object: "PDXImage", Description: "If an Image dictionary contains the BitsPerComponent key, its value shall be 1, 2, 4, 8 or 16"},
	{ID: "6.2.8-5", Object: "PDMaskImage", Description: "If an image mask dictionary contains the BitsPerComponent key, its value shall be 1"},
	{ID: "6.2.8.3-1", Object: "JPEG2000", Description: "The number of colour channels in the JPEG2000 data shall be 1, 3 or 4"},
	{ID: "6.2.8.3-2", Object: "JPEG2000", Description: "If the number of colour space specifications in the JPEG2000 data is greater than 1, there shall be exactly one colour space specification that has the value 0x01 in the APPROX field"},
	{ID: "6.2.8.3-3", Object: "JPEG2000", Description: "The value of the METH entry in its 'colr' box shall be 0x01, 0x02 or 0x03. A conforming reader shall use only that colour space and shall ignore all other colour space specifications"},
	{ID: "6.2.8.3-4", Object: "JPEG2000", Description: "JPEG2000 enumerated colour space 19 (CIEJab) shall not be used"},
	{ID: "6.2.8.3-5", Object: "JPEG2000", Description: "The bit-depth of the JPEG2000 data shall have a value in the range 1 to 38. All colour channels in the JPEG2000 data shall have the same bit-depth"},
	{ID: "6.2.9-1", Object: "PDXForm", Description: "A form XObject dictionary shall not contain any of the following: - the OPI key; - the Subtype2 key with a value of PS; - the PS key"},
	{ID: "6.2.9-2", Object: "PDXForm", Description: "A conforming file shall not contain any reference XObjects"},
	{ID: "6.2.9-3", Object: "PDXObject", Description: "A conforming file shall not contain any PostScript XObjects"},
	{ID: "6.2.10-1", Object: "CosBM", Description: "Only blend modes that are specified in ISO 32000-1:2008 shall be used for the value of the BM key in an extended graphic state dictionary"},
	{ID: "6.2.10-2", Object: "PDPage", Description: "If the document does not contain a PDF/A OutputIntent, then all Page objects that contain transparency shall include the Group key, and the attribute dictionary that forms the value of that Group key shall include a CS entry whose value shall be used as the default blending colour space"},
	{ID: "6.2.11.2-1", Object: "PDFont", Description: "All fonts and font programs used in a conforming file, regardless of rendering mode usage, shall conform to the provisions in ISO 32000-1:2008, 9.6 and 9.7, as well as to the font specifications referenced by these provisions. Type - name - (Required) The type of PDF object that this dictionary describes; must be Font for a font dictionary"},
	{ID: "6.2.11.2-2", Object: "PDFont", Description: "All fonts and font programs used in a conforming file, regardless of rendering mode usage, shall conform to the provisions in ISO 32000-1:2008, 9.6 and 9.7, as well as to the font specifications referenced by these provisions. Subtype - name - (Required) The type of font; must be \"Type1\" for Type 1 fonts, \"MMType1\" for multiple master fonts, \"TrueType\" for TrueType fonts \"Type3\" for Type 3 fonts, \"Type0\" for Type 0 fonts and \"CIDFontType0\" or \"CIDFontType2\" for CID fonts"},
	{ID: "6.2.11.2-3", Object: "PDFont", Description: "All fonts and font programs used in a conforming file, regardless of rendering mode usage, shall conform to the provisions in ISO 32000-1:2008, 9.6 and 9.7, as well as to the font specifications referenced by these provisions. BaseFont - name - (Required) The PostScript name of the font"},
	{ID: "6.2.11.2-4", Object: "PDSimpleFont", Description: "All fonts and font programs used in a conforming file, regardless of rendering mode usage, shall conform to the provisions in ISO 32000-1:2008, 9.6 and 9.7, as well as to the font specifications referenced by these provisions. FirstChar - integer - (Required except for the standard 14 fonts) The first character code defined in the font's Widths array"},
	{ID: "6.2.11.2-5", Object: "PDSimpleFont", Description: "All fonts and font programs used in a conforming file, regardless of rendering mode usage, shall conform to the provisions in ISO 32000-1:2008, 9.6 and 9.7, as well as to the font specifications referenced by these provisions. LastChar - integer - (Required except for the standard 14 fonts) The last character code defined in the font's Widths array"},
	{ID: "6.2.11.2-6", Object: "PDSimpleFont", Description: "All fonts and font programs used in a conforming file, regardless of rendering mode usage, shall conform to the provisions in ISO 32000-1:2008, 9.6 and 9.7, as well as to the font specifications referenced by these provisions. Widths - array - (Required except for the standard 14 fonts; indirect reference preferred) An array of (LastChar − FirstChar + 1) widths"},
	{ID: "6.2.11.2-7", Object: "PDFont", Description: "All fonts used in a conforming file shall conform to the font specifications defined in PDF Reference 5.5. The subtype is the value of the Subtype key, if present, in the font file stream dictionary. The only valid values of this key in PDF 1.7 are Type1C - Type 1–equivalent font program represented in the Compact Font Format (CFF), CIDFontType0C - Type 0 CIDFont program represented in the Compact Font Format (CFF) and OpenType - OpenType® font program, as described in the OpenType Specification v.1.4"},
	{ID: "6.2.11.3.1-1", Object: "PDType0Font", Description: "For any given composite (Type 0) font within a conforming file, the CIDSystemInfo entry in its CIDFont dictionary and its Encoding dictionary shall have the following relationship: - If the Encoding key in the Type 0 font dictionary is Identity-H or Identity-V, any values of Registry, Ordering, and Supplement may be used in the CIDSystemInfo entry of the CIDFont. - Otherwise, the corresponding Registry and Ordering strings in both CIDSystemInfo dictionaries shall be identical, and the value of the Supplement key in the CIDSystemInfo dictionary of the CIDFont shall be less than or equal to the Supplement key in the CIDSystemInfo dictionary of the CMap"},
	{ID: "6.2.11.3.2-1", Object: "PDCIDFont", Description: "ISO 32000-1:2008, 9.7.4, Table 117 requires that all embedded Type 2 CIDFonts in the CIDFont dictionary shall contain a CIDToGIDMap entry that shall be a stream mapping from CIDs to glyph indices or the name Identity, as described in ISO 32000-1:2008, 9.7.4, Table 117"},
	{ID: "6.2.11.3.3-1", Object: "PDCMap", Description: "All CMaps used within a PDF/A-3 file, except those listed in ISO 32000-1:2008, 9.7.5.2, Table 118, shall be embedded in that file as described in ISO 32000-1:2008, 9.7.5"},
	{ID: "6.2.11.3.3-2", Object: "CMapFile", Description: "For those CMaps that are embedded, the integer value of the WMode entry in the CMap dictionary shall be identical to the WMode value in the embedded CMap stream"},
	{ID: "6.2.11.3.3-3", Object: "PDReferencedCMap", Description: "A CMap shall not reference any other CMap except those listed in ISO 32000-1:2008, 9.7.5.2, Table 118"},
	{ID: "6.2.11.4.1-1", Object: "PDFont", Description: "The font programs for all fonts used for rendering within a conforming file shall be embedded within that file, as defined in ISO 32000-1:2008, 9.9"},
	{ID: "6.2.11.4.1-2", Object: "Glyph", Description: "Embedded fonts shall define all glyphs referenced for rendering within the conforming file. A font referenced for use solely in rendering mode 3 is therefore not rendered and is thus exempt from the embedding requirement. In all cases for TrueType fonts that are to be rendered, character codes shall be able to be mapped to glyphs according to ISO 32000-1:2008, 9.6.6.4 without the use of a non-standard mapping chosen by the conforming processor"},
	{ID: "6.2.11.4.2-1", Object: "PDType1Font", Description: "If the FontDescriptor dictionary of an embedded Type 1 font contains a CharSet string, then it shall list the character names of all glyphs present in the font program, regardless of whether a glyph in the font is referenced or used by the PDF or not"},
	{ID: "6.2.11.4.2-2", Object: "PDCIDFont", Description: "If the FontDescriptor dictionary of an embedded CID font contains a CIDSet stream, then it shall identify all CIDs which are present in the font program, regardless of whether a CID in the font is referenced or used by the PDF or not"},
	{ID: "6.2.11.5-1", Object: "Glyph", Description: "For every font embedded in a conforming file and used for rendering, the glyph width information in the font dictionary and in the embedded font program shall be consistent"},
	{ID: "6.2.11.6-1", Object: "TrueTypeFontProgram", Description: "For all non-symbolic TrueType fonts used for rendering, the embedded TrueType font program shall contain one or several non-symbolic cmap entries such that all necessary glyph lookups can be carried out"},
	{ID: "6.2.11.6-2", Object: "PDTrueTypeFont", Description: "All non-symbolic TrueType fonts shall have either MacRomanEncoding or WinAnsiEncoding as the value for the Encoding key in the Font dictionary or as the value for the BaseEncoding key in the dictionary that is the value of the Encoding key in the Font dictionary. In addition, all non-symbolic TrueType fonts shall not define a Differences array unless all of the glyph names in the Differences array are listed in the Adobe Glyph List and, if the font program is embedded, it shall contain at least the Microsoft Unicode (3,1 – Platform ID = 3, Encoding ID = 1) encoding in the 'cmap' table"},
	{ID: "6.2.11.6-3", Object: "PDTrueTypeFont", Description: "Symbolic TrueType fonts shall not contain an Encoding entry in the font dictionary"},
	{ID: "6.2.11.6-4", Object: "TrueTypeFontProgram", Description: "The 'cmap' table in the embedded font program for a symbolic TrueType font shall contain either exactly one encoding or it shall contain, at least, the Microsoft Symbol (3,0 - Platform ID=3, Encoding ID=0) encoding"},
	{ID: "6.2.11.8-1", Object: "Glyph", Description: "A PDF/A-3 compliant document shall not contain a reference to the .notdef glyph from any of the text showing operators, regardless of text rendering mode, in any content stream"},
	{ID: "6.3.1-1", Object: "PDAnnot", Description: "Annotation types not defined in ISO 32000-1 shall not be permitted. Additionally, the 3D, Sound, Screen and Movie types shall not be permitted"},
	{ID: "6.3.2-1", Object: "PDAnnot", Description: "Except for annotation dictionaries whose Subtype value is Popup, all annotation dictionaries shall contain the F key"},
	{ID: "6.3.2-2", Object: "PDAnnot", Description: "If present, the F key's Print flag bit shall be set to 1 and its Hidden, Invisible, ToggleNoView, and NoView flag bits shall be set to 0"},
	{ID: "6.3.3-1", Object: "PDAnnot", Description: "Every annotation (including those whose Subtype value is Widget, as used for form fields), except for the two cases listed below, shall have at least one appearance dictionary: - annotations where the value of the Rect key consists of an array where value 1 is equal to value 3 and value 2 is equal to value 4; - annotations whose Subtype value is Popup or Link"},
	{ID: "6.3.3-2", Object: "PDAnnot", Description: "For all annotation dictionaries containing an AP key, the appearance dictionary that it defines as its value shall contain only the N key"},
	{ID: "6.3.3-3", Object: "PDAnnot", Description: "If an annotation dictionary's Subtype key has a value of Widget and its FT key has a value of Btn, the value of the N key shall be an appearance subdictionary"},
	{ID: "6.3.3-4", Object: "PDAnnot", Description: "If an annotation dictionary's Subtype key has value other than Widget, or if FT key associated with Widget annotation has value other than Btn, the value of the N key shall be an appearance stream"},
	{ID: "6.4.1-1", Object: "PDWidgetAnnot", Description: "A Widget annotation dictionary shall not contain the A or AA keys"},
	{ID: "6.4.1-2", Object: "PDFormField", Description: "A Field dictionary shall not contain the A or AA keys"},
	{ID: "6.4.1-3", Object: "PDAcroForm", Description: "The NeedAppearances flag of the interactive form dictionary shall either not be present or shall be false"},
	{ID: "6.4.2-1", Object: "PDAcroForm", Description: "The document's interactive form dictionary that forms the value of the AcroForm key in the document's Catalog of a PDF/A-3 file, if present, shall not contain the XFA key"},
	{ID: "6.4.2-2", Object: "CosDocument", Description: "A document's Catalog shall not contain the NeedsRendering key"},
	{ID: "6.4.3-1", Object: "PDSignature", Description: "When computing the digest for the file, it shall be computed over the entire file, including the signature dictionary but excluding the PDF Signature itself"},
	{ID: "6.4.3-2", Object: "PKCSDataObject", Description: "The PDF Signature (a DER-encoded PKCS#7 binary data object) shall be placed into the Contents entry of the signature dictionary. The PKCS#7 object shall conform to the PKCS#7 specification in RFC 2315. At minimum, it shall include the signer's X.509 signing certificate"},
	{ID: "6.4.3-3", Object: "PKCSDataObject", Description: "The PDF Signature (a DER-encoded PKCS#7 binary data object) shall be placed into the Contents entry of the signature dictionary. The PKCS#7 object shall conform to the PKCS#7 specification in RFC 2315. At minimum, there shall only be a single signer (e.g. a single \"SignerInfo\" structure) in the PDF Signature"},
	{ID: "6.5.1-1", Object: "PDAction", Description: "The Launch, Sound, Movie, ResetForm, ImportData, Hide, SetOCGState, Rendition, Trans, GoTo3DView and JavaScript actions shall not be permitted. Additionally, the deprecated set-state and no-op actions shall not be permitted"},
	{ID: "6.5.1-2", Object: "PDNamedAction", Description: "Named actions other than NextPage, PrevPage, FirstPage, and LastPage shall not be permitted"},
	{ID: "6.5.2-1", Object: "PDDocument", Description: "The document's Catalog shall not include an AA entry for an additional-actions dictionary"},
	{ID: "6.5.2-2", Object: "PDPage", Description: "The Page dictionary shall not include an AA entry for an additional-actions dictionary"},
	{ID: "6.6.2.1-1", Object: "PDDocument", Description: "The Catalog dictionary of a conforming file shall contain the Metadata key whose value is a metadata stream as defined in ISO 32000-1:2008, 14.3.2. The metadata stream dictionary shall contain entry Type with value /Metadata and entry Subtype with value /XML"},
	{ID: "6.6.2.1-2", Object: "XMPPackage", Description: "The bytes attribute shall not be used in the header of an XMP packet"},
	{ID: "6.6.2.1-3", Object: "XMPPackage", Description: "The encoding attribute shall not be used in the header of an XMP packet"},
	{ID: "6.6.2.1-4", Object: "XMPPackage", Description: "All metadata streams present in the PDF shall conform to the XMP Specification. All content of all XMP packets shall be well-formed, as defined by Extensible Markup Language (XML) 1.0 (Third Edition), 2.1, and the RDF/XML Syntax Specification (Revised)"},
	{ID: "6.6.2.1-5", Object: "XMPPackage", Description: "All metadata streams present in the PDF shall conform to the XMP Specification. The XMP package must be encoded as UTF-8"},
	{ID: "6.6.2.3.1-1", Object: "XMPProperty", Description: "All properties specified in XMP form shall use either the predefined schemas defined in the XMP Specification, ISO 19005-1 or this part of ISO 19005, or any extension schemas that comply with 6.6.2.3.2"},
	{ID: "6.6.2.3.1-2", Object: "XMPProperty", Description: "All properties specified in XMP form shall use either the predefined schemas defined in the XMP Specification, ISO 19005-1 or this part of ISO 19005, or any extension schemas that comply with 6.6.2.3.2"},
	{ID: "6.6.2.3.2-1", Object: "ExtensionSchemaObject", Description: "Extension schemas shall be specified using the PDF/A extension schema container schema defined in 6.6.2.3.3. All fields described in each of the tables in 6.6.2.3.3 shall be present in any extension schema container schema"},
	{ID: "6.6.2.3.3-1", Object: "ExtensionSchemasContainer", Description: "The extension schema container schema uses the namespace URI \"http://www.aiim.org/pdfa/ns/extension/\". The required schema namespace prefix is pdfaExtension. pdfaExtension:schemas - Bag Schema - Description of extension schemas"},
	{ID: "6.6.2.3.3-2", Object: "ExtensionSchemaDefinition", Description: "Field 'schema' of the PDF/A Schema value type in the PDF/A extension schema shall be present and shall have type Text and namespace prefix 'pdfaSchema'"},
	{ID: "6.6.2.3.3-3", Object: "ExtensionSchemaDefinition", Description: "Field 'namespaceURI' of the PDF/A Schema value type in the PDF/A extension schema shall be present and shall have type URI and namespace prefix 'pdfaSchema'"},
	{ID: "6.6.2.3.3-4", Object: "ExtensionSchemaDefinition", Description: "Field 'prefix' of the PDF/A Schema value type in the PDF/A extension schema shall be present and shall have type Text and namespace prefix 'pdfaSchema'"},
	{ID: "6.6.2.3.3-5", Object: "ExtensionSchemaDefinition", Description: "Field 'property' of the PDF/A Schema value type in the PDF/A extension schema shall have type Seq Property and namespace prefix 'pdfaSchema'"},
	{ID: "6.6.2.3.3-6", Object: "ExtensionSchemaDefinition", Description: "Field 'valueType' of the PDF/A Schema value type in the PDF/A extension schema shall have type Seq ValueType and namespace prefix 'pdfaSchema'"},
	{ID: "6.6.2.3.3-7", Object: "ExtensionSchemaProperty", Description: "Field 'name' of the PDF/A Property value type in the PDF/A extension schema shall be present and shall have type Text and namespace prefix 'pdfaProperty'"},
	{ID: "6.6.2.3.3-8", Object: "ExtensionSchemaProperty", Description: "Field 'valueType' of the PDF/A Property value type in the PDF/A extension schema shall be present and shall have type Text and namespace prefix 'pdfaProperty'. Value of valueType property shall be defined"},
	{ID: "6.6.2.3.3-9", Object: "ExtensionSchemaProperty", Description: "Field 'category' of the PDF/A Property value type in the PDF/A extension schema shall be present and shall have type Text, value external or internal and namespace prefix 'pdfaProperty'"},
	{ID: "6.6.2.3.3-10", Object: "ExtensionSchemaProperty", Description: "Field 'description' of the PDF/A Property value type in the PDF/A extension schema shall be present and shall have type Text and namespace prefix 'pdfaProperty'"},
	{ID: "6.6.2.3.3-11", Object: "ExtensionSchemaValueType", Description: "Field 'type' of the PDF/A ValueType value type in the PDF/A extension schema shall be present and shall have type Text and namespace prefix 'pdfaType'"},
	{ID: "6.6.2.3.3-12", Object: "ExtensionSchemaValueType", Description: "Field 'namespaceURI' of the PDF/A ValueType value type in the PDF/A extension schema shall be present and shall have type URI and namespace prefix 'pdfaType'"},
	{ID: "6.6.2.3.3-13", Object: "ExtensionSchemaValueType", Description: "Field 'prefix' of the PDF/A ValueType value type in the PDF/A extension schema shall be present and shall have type Text and namespace prefix 'pdfaType'"},
	{ID: "6.6.2.3.3-14", Object: "ExtensionSchemaValueType", Description: "Field 'description' of the PDF/A ValueType value type in the PDF/A extension schema shall be present and shall have type Text and namespace prefix 'pdfaType'"},
	{ID: "6.6.2.3.3-15", Object: "ExtensionSchemaValueType", Description: "Field 'field' of the PDF/A ValueType value type in the PDF/A extension schema shall have type Seq Field and namespace prefix 'pdfaType'"},
	{ID: "6.6.2.3.3-16", Object: "ExtensionSchemaField", Description: "Field 'name' of the PDF/A Field value type in the PDF/A extension schema shall have type Text and namespace prefix 'pdfaField'"},
	{ID: "6.6.2.3.3-17", Object: "ExtensionSchemaField", Description: "Field 'valueType' of the PDF/A Field value type in the PDF/A extension schema shall have type Text and namespace prefix 'pdfaField'. Value of valueType property shall be defined"},
	{ID: "6.6.2.3.3-18", Object: "ExtensionSchemaField", Description: "Field 'description' of the PDF/A Field value type in the PDF/A extension schema shall have type Text and namespace prefix 'pdfaField'"},
	{ID: "6.6.4-1", Object: "MainXMPPackage", Description: "The PDF/A version and conformance level of a file shall be specified using the PDF/A Identification extension schema"},
	{ID: "6.6.4-2", Object: "PDFAIdentification", Description: "The value of \"pdfaid:part\" shall be the part number of ISO 19005 to which the file conforms"},
	{ID: "6.6.4-3", Object: "PDFAIdentification", Description: "A Level A conforming file shall specify the value of pdfaid:conformance as A. A Level B conforming file shall specify the value of pdfaid:conformance as B. A Level U conforming file shall specify the value of pdfaid:conformance as U"},
	{ID: "6.6.4-4", Object: "PDFAIdentification", Description: "Property \"part\" of the PDF/A Identification Schema shall have namespace prefix \"pdfaid\""},
	{ID: "6.6.4-5", Object: "PDFAIdentification", Description: "Property \"conformance\" of the PDF/A Identification Schema shall have namespace prefix \"pdfaid\""},
	{ID: "6.6.4-6", Object: "PDFAIdentification", Description: "Property \"amd\" of the PDF/A Identification Schema shall have namespace prefix \"pdfaid\""},
	{ID: "6.6.4-7", Object: "PDFAIdentification", Description: "Property \"corr\" of the PDF/A Identification Schema shall have namespace prefix \"pdfaid\""},
	{ID: "6.8-1", Object: "EmbeddedFile", Description: "The MIME type of an embedded file, or a subset of a file, shall be specified using the Subtype key of the file specification dictionary. If the MIME type is not known, the \"application/octet-stream\" shall be used"},
	{ID: "6.8-2", Object: "CosFileSpecification", Description: "The file specification dictionary for an embedded file shall contain the F and UF keys"},
	{ID: "6.8-3", Object: "CosFileSpecification", Description: "The file specification dictionary shall contain key AFRelationship of type Name identifying the relationship between the embedded file and the content of the document"},
	{ID: "6.8-4", Object: "CosFileSpecification", Description: "The additional information provided for associated files as well as the usage requirements for associated files indicate the relationship between the embedded file and the PDF document or the part of the PDF document with which it is associated"},
	{ID: "6.9-1", Object: "PDOCConfig", Description: "Each optional content configuration dictionary that forms the value of the D key, or that is an element in the array that forms the value of the Configs key in the OCProperties dictionary, shall contain the Name key"},
	{ID: "6.9-2", Object: "PDOCConfig", Description: "Each optional content configuration dictionary shall contain the Name key, whose value shall be unique amongst all optional content configuration dictionaries within the PDF/A-3 file"},
	{ID: "6.9-3", Object: "PDOCConfig", Description: "If an optional content configuration dictionary contains the Order key, the array which is the value of this Order key shall contain references to all OCGs in the conforming file"},
	{ID: "6.9-4", Object: "PDOCConfig", Description: "The AS key shall not appear in any optional content configuration dictionary"},
	{ID: "6.10-1", Object: "PDDocument", Description: "There shall be no AlternatePresentations entry in the document's name dictionary"},
	{ID: "6.10-2", Object: "PDPage", Description: "There shall be no PresSteps entry in any Page dictionary"},
	{ID: "6.11-1", Object: "CosDocument", Description: "The document catalog shall not contain the Requirements key"},
}

// ruleByID indexes Rules.
var ruleByID = func() map[string]Rule {
	m := make(map[string]Rule, len(Rules))
	for _, r := range Rules {
		m[r.ID] = r
	}
	return m
}()

// RuleByID returns the rule with the given ID.
func RuleByID(id string) (Rule, bool) {
	r, ok := ruleByID[id]
	return r, ok
}
