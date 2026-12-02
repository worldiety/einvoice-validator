// SPDX-License-Identifier: MPL-2.0 AND BSD-3-Clause
//
// This file is a Go port of parts of veraPDF Library core and veraPDF
// Validation (https://verapdf.org), Copyright (c) 2015-2026 veraPDF
// Consortium. veraPDF is licensed under the GPLv3+ or the MPLv2+; this port
// is licensed under the Mozilla Public License 2.0. Go port Copyright
// (c) 2026 worldiety GmbH.
//
// isXMPDate ports ISO8601Converter of veraPDF's fork of the Adobe XMP
// Toolkit, Copyright 2006 Adobe Systems Incorporated, which is licensed
// under the BSD 3-Clause licence in LICENSES/BSD-3-Clause.txt.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at https://mozilla.org/MPL/2.0/.

package pdfa

import (
	"maps"
	"regexp"
	"strings"
)

// The XMP value types follow veraPDF's org.verapdf.model.tools.xmp
// package for PDF/A-2 and PDF/A-3. veraPDF builds its XMP packages without
// the check of closed choice values (GFPDMetadata creates them with
// isClosedChoiceCheck false), so closed choices are validated as their
// base types (Text, Integer, ...).

// Namespaces of predefined schemas and structured value types.
const (
	nsXMPRights  = "http://ns.adobe.com/xap/1.0/rights/"
	nsXMPMM      = "http://ns.adobe.com/xap/1.0/mm/"
	nsXMPBJ      = "http://ns.adobe.com/xap/1.0/bj/"
	nsXMPTPg     = "http://ns.adobe.com/xap/1.0/t/pg/"
	nsPhotoshop  = "http://ns.adobe.com/photoshop/1.0/"
	nsTIFF       = "http://ns.adobe.com/tiff/1.0/"
	nsEXIF       = "http://ns.adobe.com/exif/1.0/"
	nsEXIFAux    = "http://ns.adobe.com/exif/1.0/aux/"
	nsDM         = "http://ns.adobe.com/xmp/1.0/DynamicMedia/"
	nsCameraRaw  = "http://ns.adobe.com/camera-raw-settings/1.0/"
	nsGraphics   = "http://ns.adobe.com/xap/1.0/g/"
	nsImage      = "http://ns.adobe.com/xap/1.0/g/img/"
	nsDimensions = "http://ns.adobe.com/xap/1.0/sType/Dimensions#"
	nsFont       = "http://ns.adobe.com/xap/1.0/sType/Font#"
	nsResEvent   = "http://ns.adobe.com/xap/1.0/sType/ResourceEvent#"
	nsResRef     = "http://ns.adobe.com/xap/1.0/sType/ResourceRef#"
	nsVersion    = "http://ns.adobe.com/xap/1.0/sType/Version#"
	nsJob        = "http://ns.adobe.com/xap/1.0/sType/Job#"
)

// typeValidator checks that a node matches a value type.
type typeValidator func(n *xmpNode) bool

// typeContainer mirrors veraPDF's ValidatorsContainer: simplified type
// names mapped to validators. Structured validators keep the container
// they were registered in, and arrays validate their items with the
// container that created the array validators (arrayOwner), as in Java
// where copies of a container share these validator objects.
type typeContainer struct {
	validators map[string]typeValidator
	arrayOwner *typeContainer
}

// newTypeContainer returns a container with the simple types of veraPDF's
// ValidatorsContainer constructor.
func newTypeContainer() *typeContainer {
	tc := &typeContainer{validators: map[string]typeValidator{
		"date":     isXMPDateNode,
		"lang alt": isLangAlt,
		"uri":      (*xmpNode).isSimple,
		"url":      (*xmpNode).isSimple,
		"xpath":    func(n *xmpNode) bool { return n.isSimple() && isXPath1(n.value) },
	}}
	tc.arrayOwner = tc
	for name, re := range map[string]string{
		"boolean":        `^True$|^False$`,
		"integer":        `^[+-]?\d+$`,
		"real":           `^[+-]?\d+\.?\d*|[+-]?\d*\.?\d+$`,
		"mimetype":       `^[-\w+\.]+/[-\w+\.]+$`,
		"propername":     ``,
		"text":           ``,
		"agentname":      ``,
		"rational":       ``,
		"renditionclass": ``,
	} {
		tc.validators[name] = simpleRE(re)
	}
	return tc
}

// clone mirrors the copy constructor of ValidatorsContainer.
func (tc *typeContainer) clone() *typeContainer {
	return &typeContainer{validators: maps.Clone(tc.validators), arrayOwner: tc.arrayOwner}
}

// simpleRE validates simple values matching re as a whole (like Java's
// Matcher.matches); an empty re accepts every simple value.
func simpleRE(re string) typeValidator {
	if re == "" {
		return (*xmpNode).isSimple
	}
	r := regexp.MustCompile(`^(?:` + re + `)$`)
	return func(n *xmpNode) bool { return n.isSimple() && r.MatchString(n.value) }
}

func (tc *typeContainer) registerStruct(name, ns string, fields map[string]string) {
	tc.validators[simplifyType(name)] = func(n *xmpNode) bool {
		if !n.isStruct() {
			return false
		}
		for _, f := range n.children {
			t, ok := fields[f.local]
			if !ok || f.ns != ns || !tc.validate(f, t) {
				return false
			}
		}
		return true
	}
}

// arrayKinds are the array types in the order of veraPDF's ArrayTypeEnum.
var arrayKinds = []struct {
	prefix string
	is     func(*xmpNode) bool
}{{"bag", (*xmpNode).isBag}, {"alt", (*xmpNode).isAlt}, {"seq", (*xmpNode).isSeq}}

// choiceRE is veraPDF's "(open |closed )?(choice |choice$)(of )?" with
// Java's '$', which also matches before a final line terminator; the
// terminator is kept by the replacement.
var choiceRE = regexp.MustCompile(`(open |closed )?(choice |choice((?:\r\n|[\n\r\x{85}\x{2028}\x{2029}])?)$)(of )?`)

// javaTrim mirrors java.lang.String.trim.
func javaTrim(s string) string {
	return strings.TrimFunc(s, func(r rune) bool { return r <= ' ' })
}

// simplifyType normalizes a value type name like veraPDF's
// ValidatorsContainer.getSimplifiedType.
func simplifyType(t string) string {
	res := javaTrim(choiceRE.ReplaceAllString(strings.ToLower(t), "$3"))
	switch {
	case res == "":
		return "text"
	case strings.HasSuffix(res, "lang alt"):
		return res
	}
	for _, k := range arrayKinds {
		if strings.HasSuffix(res, k.prefix) {
			return res + " text"
		}
	}
	return res
}

// validate checks node n against the type name t.
func (tc *typeContainer) validate(n *xmpNode, t string) bool {
	t = simplifyType(t)
	if t == "any" {
		return true
	}
	for _, k := range arrayKinds {
		if rest, ok := strings.CutPrefix(t, k.prefix+" "); ok {
			if !k.is(n) {
				return false
			}
			for _, c := range n.children {
				if !tc.arrayOwner.validate(c, rest) {
					return false
				}
			}
			return true
		}
	}
	v, ok := tc.validators[t]
	return ok && v(n)
}

// knownType reports whether the type name t can be validated.
func (tc *typeContainer) knownType(t string) bool {
	t = simplifyType(t)
	for again := true; again; {
		again = false
		for _, k := range arrayKinds {
			if rest, ok := strings.CutPrefix(t, k.prefix+" "); ok {
				t, again = rest, true
				break
			}
		}
	}
	_, ok := tc.validators[t]
	return ok
}

// isXMPDate mirrors veraPDF's DateTypeValidator, which accepts what
// ISO8601Converter.parse of the XMP toolkit parses: out of range values
// are clamped, not rejected, and the empty string is a date.
func isXMPDate(s string) bool {
	i := 0
	ch := func() byte {
		if i < len(s) {
			return s[i]
		}
		return 0
	}
	more := func() bool { return i < len(s) }
	digits := func() bool {
		start := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		return i > start
	}
	if s == "" {
		return true
	}
	if s[0] == '-' {
		i++
	}
	if !digits() || more() && ch() != '-' { // year
		return false
	}
	if !more() {
		return true
	}
	i++
	if !digits() || more() && ch() != '-' { // month
		return false
	}
	if !more() {
		return true
	}
	i++
	if !digits() || more() && ch() != 'T' { // day
		return false
	}
	if !more() {
		return true
	}
	i++
	if !digits() { // hour
		return false
	}
	if !more() {
		return true
	}
	if ch() == ':' {
		i++
		if !digits() || more() && strings.IndexByte(":Z+-", ch()) < 0 { // minute
			return false
		}
	}
	switch {
	case !more():
		return true
	case ch() == ':':
		i++
		if !digits() || more() && strings.IndexByte(".Z+-", ch()) < 0 { // seconds
			return false
		}
		if ch() == '.' {
			i++
			if !digits() || more() && strings.IndexByte("Z+-", ch()) < 0 {
				return false
			}
		}
	case strings.IndexByte("Z+-", ch()) < 0:
		return false
	}
	switch {
	case !more():
		return true
	case ch() == 'Z':
		i++
	default:
		i++ // '+' or '-'
		if !digits() {
			return false
		}
		if more() {
			if ch() != ':' {
				return false
			}
			i++
			if !digits() {
				return false
			}
		}
	}
	return !more()
}

func isXMPDateNode(n *xmpNode) bool { return n.isSimple() && isXMPDate(n.value) }

// isLangAlt mirrors LangAltValidator: an alternative array of language
// qualified items, or an empty alternative array.
func isLangAlt(n *xmpNode) bool {
	return n.opts&optArrayAltText != 0 || (len(n.children) == 0 && n.isAlternate())
}

// structFields turns a list of name, type pairs into a map.
func structFields(kv ...string) map[string]string {
	m := map[string]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i]] = kv[i+1]
	}
	return m
}

// newPredefinedContainer mirrors ValidatorsContainerCreator.
// createValidatorsContainerPredefinedForPDFA_2_3 without closed choice
// checks. Every call returns a new container whose structured types refer
// to it, as in Java.
func newPredefinedContainer() *typeContainer {
	tc := newTypeContainer()
	tc.registerStruct("dimensions", nsDimensions, structFields("w", "real", "h", "real", "unit", "text"))
	tc.registerStruct("thumbnail", nsImage, structFields("height", "integer", "width", "integer", "image", "text", "format", "text"))
	tc.registerStruct("resourceevent", nsResEvent, structFields("action", "text", "instanceID", "uri", "parameters", "text",
		"softwareAgent", "agentname", "when", "date"))
	tc.registerStruct("resourceref", nsResRef, structFields("instanceID", "uri", "documentID", "uri", "versionID", "text",
		"renditionClass", "renditionclass", "renditionParams", "text", "manager", "agentname", "managerVariant", "text",
		"manageTo", "uri", "manageUI", "uri"))
	tc.registerStruct("version", nsVersion, structFields("comments", "text", "event", "resourceevent", "modifyDate", "date",
		"modifier", "propername", "version", "text"))
	tc.registerStruct("job", nsJob, structFields("name", "text", "id", "text", "url", "url"))
	tc.registerStruct("flash", nsEXIF, structFields("Fired", "boolean", "Function", "boolean", "RedEyeMode", "boolean",
		"Return", "text", "Mode", "text"))
	tc.registerStruct("oecf/sfr", nsEXIF, structFields("Columns", "integer", "Rows", "integer", "Names", "seq text", "Values", "seq rational"))
	tc.registerStruct("cfapattern", nsEXIF, structFields("Columns", "integer", "Rows", "integer", "Values", "seq integer"))
	tc.registerStruct("devicesettings", nsEXIF, structFields("Columns", "integer", "Rows", "integer", "Settings", "seq text"))
	tc.validators["gpscoordinate"] = simpleRE(`^\d{1,3},\d{1,2}(,\d{1,2}|\.\d+)[NSEW]$`)
	tc.validators["locale"] = simpleRE(``)
	tc.registerStruct("colorant", nsGraphics, structFields("swatchName", "text", "mode", "text", "type", "text",
		"cyan", "real", "magenta", "real", "yellow", "real", "black", "real", "red", "integer", "green", "integer",
		"blue", "integer", "L", "real", "A", "integer", "B", "integer"))
	tc.registerStruct("font", nsFont, structFields("fontName", "text", "fontFamily", "text", "fontFace", "text",
		"fontType", "text", "versionString", "text", "composite", "boolean", "fontFileName", "text", "childFontFiles", "seq text"))
	tc.registerStruct("beatsplicestretch", nsDM, structFields("useFileBeatsMarker", "boolean", "riseInDecibel", "real",
		"riseInTimeDuration", "time"))
	tc.registerStruct("marker", nsDM, structFields("startTime", "any", "duration", "any", "comment", "text", "name", "text",
		"location", "uri", "target", "text", "type", "text"))
	tc.registerStruct("media", nsDM, structFields("path", "uri", "track", "text", "startTime", "time", "duration", "time",
		"managed", "boolean", "webStatement", "uri"))
	tc.registerStruct("projectlink", nsDM, structFields("path", "uri", "type", "text"))
	tc.registerStruct("resamplestretch", nsDM, structFields("quality", "text"))
	tc.registerStruct("time", nsDM, structFields("value", "integer", "scale", "rational"))
	tc.registerStruct("timecode", nsDM, structFields("timeValue", "text", "timeFormat", "text"))
	tc.registerStruct("timescalestretch", nsDM, structFields("frameSize", "real", "frameOverlappingPercentage", "real",
		"quality", "text"))
	return tc
}

// emptyContainer is ValidatorsContainerCreator.EMPTY_VALIDATORS_CONTAINER.
var emptyContainer = newTypeContainer()

// schemaDefs mirrors veraPDF's SchemasDefinition: property names
// (namespace, local name) mapped to value types.
type schemaDefs struct {
	props map[[2]string]string
	tc    *typeContainer
}

func (s *schemaDefs) has(ns, local string) bool {
	if s == nil {
		return false
	}
	_, ok := s.props[[2]string{ns, local}]
	return ok
}

func (s *schemaDefs) typeOf(ns, local string) (string, bool) {
	if s == nil {
		return "", false
	}
	t, ok := s.props[[2]string{ns, local}]
	return t, ok
}

// register mirrors SchemasDefinition.registerProperty: unknown types are
// not registered, and the first registration wins.
func (s *schemaDefs) register(ns string, kv ...string) {
	for i := 0; i+1 < len(kv); i += 2 {
		if !s.tc.knownType(kv[i+1]) {
			continue
		}
		key := [2]string{ns, kv[i]}
		if _, dup := s.props[key]; !dup {
			s.props[key] = kv[i+1]
		}
	}
}

// predefinedSchemas are the properties of the schemas predefined for
// PDF/A-2 and PDF/A-3 (SchemasDefinitionCreator.
// createPredefinedPDFA_2_3SchemasDefinition without closed choice checks),
// registered in veraPDF's order.
var predefinedSchemas = func() *schemaDefs {
	s := &schemaDefs{props: map[[2]string]string{}, tc: newPredefinedContainer()}
	// common to PDF/A-1, -2 and -3
	s.register(nsPDFAID, "part", "integer", "amd", "text")
	s.register(nsDC, "contributor", "bag propername", "coverage", "text", "creator", "seq propername", "date", "seq date",
		"description", "lang alt", "format", "mimetype", "identifier", "text", "language", "bag locale", "publisher", "bag propername",
		"relation", "bag text", "rights", "lang alt", "source", "text", "subject", "bag text", "title", "lang alt", "type", "bag text")
	s.register(nsXMP, "Advisory", "bag text", "BaseURL", "url", "CreateDate", "date", "CreatorTool", "agentname", "Identifier", "bag text",
		"MetadataDate", "date", "ModifyDate", "date", "Nickname", "text", "Thumbnails", "alt thumbnail")
	s.register(nsXMPRights, "Certificate", "url", "Marked", "boolean", "Owner", "bag propername", "UsageTerms", "lang alt", "WebStatement", "url")
	s.register(nsXMPMM, "DerivedFrom", "resourceref", "DocumentID", "uri", "History", "seq resourceevent", "InstanceID", "uri",
		"ManagedFrom", "resourceref", "Manager", "agentname", "ManageTo", "uri", "ManageUI", "uri", "ManagerVariant", "text",
		"RenditionClass", "renditionclass", "RenditionParams", "text", "VersionID", "text", "Versions", "seq version",
		"LastURL", "url", "RenditionOf", "resourceref", "SaveID", "integer")
	s.register(nsXMPBJ, "JobRef", "bag job")
	s.register(nsXMPTPg, "MaxPageSize", "dimensions", "NPages", "integer")
	s.register(nsPDF, "Keywords", "text", "PDFVersion", "text", "Producer", "agentname")
	s.register(nsPhotoshop, "AuthorsPosition", "text", "CaptionWriter", "propername", "Category", "text", "City", "text", "Country", "text",
		"Credit", "text", "DateCreated", "date", "Headline", "text", "Instructions", "text", "Source", "text", "State", "text",
		"TransmissionReference", "text", "Urgency", "integer")
	s.register(nsTIFF, "ImageWidth", "integer", "ImageLength", "integer", "BitsPerSample", "seq integer", "SamplesPerPixel", "integer",
		"XResolution", "rational", "YResolution", "rational", "TransferFunction", "seq integer", "WhitePoint", "seq rational",
		"PrimaryChromaticities", "seq rational", "YCbCrCoefficients", "seq rational", "ReferenceBlackWhite", "seq rational",
		"DateTime", "date", "ImageDescription", "lang alt", "Make", "propername", "Model", "propername", "Software", "agentname",
		"Artist", "propername", "Copyright", "lang alt")
	s.register(nsEXIF, "CompressedBitsPerPixel", "rational", "PixelXDimension", "integer", "PixelYDimension", "integer",
		"UserComment", "lang alt", "RelatedSoundFile", "text", "DateTimeOriginal", "date", "DateTimeDigitized", "date",
		"ExposureTime", "rational", "FNumber", "rational", "SpectralSensitivity", "text", "ISOSpeedRatings", "seq integer",
		"OECF", "oecf/sfr", "ShutterSpeedValue", "rational", "ApertureValue", "rational", "BrightnessValue", "rational",
		"ExposureBiasValue", "rational", "MaxApertureValue", "rational", "SubjectDistance", "rational", "Flash", "flash",
		"FocalLength", "rational", "SubjectArea", "seq integer", "FlashEnergy", "rational", "SpatialFrequencyResponse", "oecf/sfr",
		"FocalPlaneXResolution", "rational", "FocalPlaneYResolution", "rational", "SubjectLocation", "seq integer",
		"ExposureIndex", "rational", "CFAPattern", "cfapattern", "DigitalZoomRatio", "rational", "FocalLengthIn35mmFilm", "integer",
		"DeviceSettingDescription", "devicesettings", "ImageUniqueID", "text", "GPSVersionID", "text", "GPSLatitude", "gpscoordinate",
		"GPSLongitude", "gpscoordinate", "GPSAltitude", "rational", "GPSTimeStamp", "date", "GPSSatellites", "text", "GPSDOP", "rational",
		"GPSSpeed", "rational", "GPSTrack", "rational", "GPSImgDirection", "rational", "GPSMapDatum", "text",
		"GPSDestLatitude", "gpscoordinate", "GPSDestLongitude", "gpscoordinate", "GPSDestBearing", "rational",
		"GPSDestDistance", "rational", "GPSProcessingMethod", "text", "GPSAreaInformation", "text")
	s.register(nsTIFF, "Compression", "integer", "PhotometricInterpretation", "integer", "Orientation", "integer",
		"PlanarConfiguration", "integer", "YCbCrPositioning", "integer", "ResolutionUnit", "integer")
	s.register(nsEXIF, "ExposureProgram", "integer", "MeteringMode", "integer", "FocalPlaneResolutionUnit", "integer",
		"SensingMethod", "integer", "FileSource", "integer", "SceneType", "integer", "CustomRendered", "integer",
		"ExposureMode", "integer", "WhiteBalance", "integer", "SceneCaptureType", "integer", "GainControl", "integer",
		"Contrast", "integer", "Saturation", "integer", "Sharpness", "integer", "SubjectDistanceRange", "integer",
		"GPSAltitudeRef", "integer", "GPSStatus", "text", "GPSSpeedRef", "text", "GPSTrackRef", "text",
		"GPSImgDirectionRef", "text", "GPSDestBearingRef", "text", "GPSDestDistanceRef", "text", "GPSDifferential", "integer")
	s.register(nsTIFF, "YCbCrSubSampling", "seq integer")
	s.register(nsEXIF, "ComponentsConfiguration", "seq integer")
	// specified for PDF/A-2 and -3
	s.register(nsPDFAID, "corr", "text")
	s.register(nsXMP, "Label", "text", "Rating", "real")
	s.register(nsXMPTPg, "Fonts", "bag font", "Colorants", "seq colorant", "PlateNames", "seq text")
	s.register(nsDM, "projectRef", "projectlink", "videoFrameRate", "text", "videoFrameSize", "dimensions", "videoPixelAspectRatio", "rational",
		"videoAlphaUnityIsTransparent", "boolean", "videoAlphaPremultipleColor", "colorant", "videoCompressor", "text",
		"audioSampleRate", "integer", "audioCompressor", "text", "speakerPlacement", "text", "fileDataRate", "rational",
		"tapeName", "text", "altTapeName", "text", "startTimecode", "timecode", "altTimecode", "timecode", "duration", "time",
		"scene", "text", "shotName", "text", "shotDate", "date", "shotLocation", "text", "logComment", "text", "markers", "seq marker",
		"contributedMedia", "bag media", "absPeakAudioFilePath", "uri", "relativePeakAudioFilePath", "uri", "videoModDate", "date",
		"audioModDate", "date", "metadataModDate", "date", "artist", "text", "album", "text", "trackNumber", "integer", "genre", "text",
		"copyright", "text", "releaseDate", "date", "composer", "text", "engineer", "text", "tempo", "real", "instrument", "text",
		"introTime", "time", "outCue", "time", "relativeTimestamp", "time", "loop", "boolean", "numberOfBeats", "real",
		"timeScaleParams", "timescalestretch", "resampleParams", "resamplestretch", "beatSpliceParams", "beatsplicestretch")
	s.register(nsPhotoshop, "SupplementalCategories", "bag text")
	s.register(nsCameraRaw, "AutoBrightness", "boolean", "AutoContrast", "boolean", "AutoExposure", "boolean", "AutoShadows", "boolean",
		"BlueHue", "integer", "BlueSaturation", "integer", "Brightness", "integer", "CameraProfile", "text", "ChromaticAberrationB", "integer",
		"ChromaticAberrationR", "integer", "ColorNoiseReduction", "integer", "Contrast", "integer", "CropTop", "real", "CropLeft", "real",
		"CropBottom", "real", "CropRight", "real", "CropAngle", "real", "CropWidth", "real", "CropHeight", "real", "CropUnits", "integer",
		"Exposure", "real", "GreenHue", "integer", "GreenSaturation", "integer", "HasCrop", "boolean", "HasSettings", "boolean",
		"LuminanceSmoothing", "integer", "RawFileName", "text", "RedHue", "integer", "RedSaturation", "integer", "Saturation", "integer",
		"Shadows", "integer", "ShadowTint", "integer", "Sharpness", "integer", "Temperature", "integer", "Tint", "integer",
		"ToneCurveName", "text", "Version", "text", "VignetteAmount", "integer", "VignetteMidpoint", "integer")
	s.register(nsEXIF, "ExifVersion", "text", "FlashpixVersion", "text", "GPSMeasureMode", "text")
	s.register(nsEXIFAux, "Lens", "text", "SerialNumber", "text")
	s.register(nsPDFAID, "conformance", "text")
	s.register(nsDM, "videoPixelDepth", "text", "videoColorSpace", "text", "videoAlphaMode", "text", "videoFieldOrder", "text",
		"pullDown", "text", "audioSampleType", "text", "audioChannelType", "text", "key", "text", "stretchMode", "text",
		"timeSignature", "text", "scaleType", "text")
	s.register(nsCameraRaw, "WhiteBalance", "text")
	s.register(nsEXIF, "ColorSpace", "integer", "LightSource", "integer")
	s.register(nsCameraRaw, "ToneCurve", "seq text")
	return s
}()

// extension schema field names per namespace
var extensionFieldNames = map[string][]string{
	nsPDFASchema:   {"namespaceURI", "prefix", "property", "schema", "valueType"},
	nsPDFAProperty: {"category", "description", "name", "valueType"},
	nsPDFAType:     {"namespaceURI", "prefix", "field", "description", "type"},
	nsPDFAField:    {"description", "name", "valueType"},
}

// buildExtensionDefs mirrors SchemasDefinitionCreator.
// createExtendedSchemasDefinition for PDF/A-2 and -3: the schema
// definitions declared by a pdfaExtension:schemas node, keyed by
// namespace. The value types of a definition of the same namespace in
// base (the main packet) are inherited.
func buildExtensionDefs(base map[string]*schemaDefs, schemas *xmpNode) map[string]*schemaDefs {
	res := map[string]*schemaDefs{}
	if schemas == nil || !schemas.isArray() {
		return res
	}
	for _, schema := range schemas.children {
		var propNode, typeNode *xmpNode
		ns := ""
		hasNS := false
		for _, f := range schema.children {
			if f.ns != nsPDFASchema {
				continue
			}
			switch f.local {
			case "property":
				if f.isArray() {
					propNode = f
				}
			case "valueType":
				if f.isArray() {
					typeNode = f
				}
			case "namespaceURI":
				ns, hasNS = f.value, true
			}
		}
		if !hasNS || propNode == nil {
			continue
		}
		var tc *typeContainer
		if b, ok := base[ns]; ok {
			tc = b.tc.clone()
		} else {
			tc = newPredefinedContainer()
		}
		registerValueTypes(tc, typeNode)
		defs := &schemaDefs{props: map[[2]string]string{}, tc: tc}
		for _, p := range propNode.children {
			name, vt := "", ""
			hasName, hasType := false, false
			for _, f := range p.children {
				if f.ns != nsPDFAProperty {
					continue
				}
				switch f.local {
				case "name":
					name, hasName = f.value, true
				case "valueType":
					vt, hasType = f.value, true
				}
			}
			if hasName && hasType {
				defs.register(ns, name, vt)
			}
		}
		res[ns] = defs
	}
	return res
}

// registerValueTypes mirrors ValidatorsContainerCreator.registerTypeNode:
// a value type without fields is a Text type, one with fields and a
// namespace a structured type.
func registerValueTypes(tc *typeContainer, types *xmpNode) {
	if types == nil {
		return
	}
	for _, vt := range types.children {
		name, ns := "", ""
		hasName, hasNS := false, false
		var fields map[string]string
		for _, f := range vt.children {
			if f.ns != nsPDFAType {
				continue
			}
			switch f.local {
			case "type":
				name, hasName = f.value, true
			case "namespaceURI":
				ns, hasNS = f.value, true
			case "field":
				if f.isArray() {
					fields = map[string]string{}
					for _, fd := range f.children {
						fn, ft := "", ""
						hn, ht := false, false
						for _, x := range fd.children {
							if x.ns != nsPDFAField {
								continue
							}
							switch x.local {
							case "name":
								fn, hn = x.value, true
							case "valueType":
								ft, ht = x.value, true
							}
						}
						if hn && ht {
							fields[fn] = ft
						}
					}
				}
			}
		}
		if !hasName {
			continue
		}
		switch {
		case len(fields) == 0:
			tc.validators[simplifyType(name)] = simpleRE(``)
		case hasNS:
			tc.registerStruct(name, ns, fields)
		}
	}
}
