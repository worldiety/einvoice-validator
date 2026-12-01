package pdfa

import (
	"maps"
	"regexp"
	"strconv"
	"strings"
)

// The XMP value type system follows the predefined schemas of the XMP
// Specification 2005 as used by veraPDF for PDF/A-2 and PDF/A-3 (without
// the optional check of closed choice values).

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
type typeValidator func(n *xmpNode, tc *typeContainer) bool

// typeContainer maps simplified type names to validators.
type typeContainer struct {
	validators map[string]typeValidator
}

func (tc *typeContainer) clone() *typeContainer {
	return &typeContainer{validators: maps.Clone(tc.validators)}
}

// simpleRE validates simple values matching re as a whole (like Java's
// Matcher.matches).
func simpleRE(re string) typeValidator {
	r := regexp.MustCompile(`^(?:` + re + `)$`)
	return func(n *xmpNode, _ *typeContainer) bool { return n.kind == xmpSimple && r.MatchString(n.value) }
}

func isSimple(n *xmpNode, _ *typeContainer) bool { return n.kind == xmpSimple }

// structValidator checks a struct whose fields are in ns and have the
// given types.
func structValidator(ns string, fields map[string]string) typeValidator {
	return func(n *xmpNode, tc *typeContainer) bool {
		if n.kind != xmpStruct {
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

var arrayPrefixes = []struct {
	prefix string
	kind   xmpKind
}{{"bag", xmpBag}, {"seq", xmpSeq}, {"alt", xmpAlt}}

var choiceRE = regexp.MustCompile(`(open |closed )?(choice |choice$)(of )?`)

// simplifyType normalizes a value type name like veraPDF: lower case,
// without "open/closed choice of", and with "text" as the default item
// type of arrays.
func simplifyType(t string) string {
	res := strings.TrimSpace(choiceRE.ReplaceAllString(strings.ToLower(t), ""))
	if res == "" {
		return "text"
	}
	if strings.HasSuffix(res, "lang alt") {
		return res
	}
	for _, p := range arrayPrefixes {
		if strings.HasSuffix(res, p.prefix) {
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
	for _, p := range arrayPrefixes {
		if rest, ok := strings.CutPrefix(t, p.prefix+" "); ok {
			if n.kind != p.kind {
				return false
			}
			for _, c := range n.children {
				if !tc.validate(c, rest) {
					return false
				}
			}
			return true
		}
	}
	v, ok := tc.validators[t]
	return ok && v(n, tc)
}

// knownType reports whether the type name t can be validated.
func (tc *typeContainer) knownType(t string) bool {
	t = simplifyType(t)
	for again := true; again; {
		again = false
		for _, p := range arrayPrefixes {
			if rest, ok := strings.CutPrefix(t, p.prefix+" "); ok {
				t = rest
				again = true
				break
			}
		}
	}
	_, ok := tc.validators[t]
	return ok
}

var (
	xmpDateRE = regexp.MustCompile(`^-?(\d{4})(?:-(\d{2})(?:-(\d{2})(?:T(\d{2}):(\d{2})(?::(\d{2})(?:[.,]\d+)?)?(Z|[+-]\d{2}:\d{2})?)?)?)?$`)
)

// isXMPDate checks an ISO 8601 date as accepted by the XMP toolkit.
func isXMPDate(n *xmpNode, _ *typeContainer) bool {
	if n.kind != xmpSimple {
		return false
	}
	m := xmpDateRE.FindStringSubmatch(strings.TrimSpace(n.value))
	if m == nil {
		return false
	}
	check := func(s string, lo, hi int) bool {
		if s == "" {
			return true
		}
		v, _ := strconv.Atoi(s)
		return v >= lo && v <= hi
	}
	return check(m[2], 1, 12) && check(m[3], 1, 31) && check(m[4], 0, 23) && check(m[5], 0, 59) && check(m[6], 0, 59)
}

func isLangAlt(n *xmpNode, _ *typeContainer) bool {
	return n.isAltText() || (n.kind == xmpAlt && len(n.children) == 0)
}

// baseContainer has the simple types every container knows.
func baseContainer() *typeContainer {
	tc := &typeContainer{validators: map[string]typeValidator{
		"date":           isXMPDate,
		"lang alt":       isLangAlt,
		"uri":            isSimple,
		"url":            isSimple,
		"xpath":          isSimple,
		"boolean":        simpleRE(`^True$|^False$`),
		"integer":        simpleRE(`^[+-]?\d+$`),
		"real":           simpleRE(`^[+-]?\d+\.?\d*|[+-]?\d*\.?\d+$`),
		"mimetype":       simpleRE(`^[-\w+\.]+/[-\w+\.]+$`),
		"propername":     isSimple,
		"text":           isSimple,
		"agentname":      isSimple,
		"rational":       isSimple,
		"renditionclass": isSimple,
	}}
	return tc
}

func addStruct(tc *typeContainer, name, ns string, fields ...string) {
	m := map[string]string{}
	for i := 0; i+1 < len(fields); i += 2 {
		m[fields[i]] = fields[i+1]
	}
	tc.validators[name] = structValidator(ns, m)
}

// predefinedContainer returns the types of the predefined schemas for
// PDF/A-2 and PDF/A-3.
var predefinedContainer = func() *typeContainer {
	tc := baseContainer()
	addStruct(tc, "dimensions", nsDimensions, "w", "real", "h", "real", "unit", "text")
	addStruct(tc, "thumbnail", nsImage, "height", "integer", "width", "integer", "image", "text", "format", "text")
	addStruct(tc, "resourceevent", nsResEvent, "action", "text", "instanceID", "uri", "parameters", "text", "softwareAgent", "agentname", "when", "date")
	addStruct(tc, "resourceref", nsResRef, "instanceID", "uri", "documentID", "uri", "versionID", "text", "renditionClass", "renditionclass",
		"renditionParams", "text", "manager", "agentname", "managerVariant", "text", "manageTo", "uri", "manageUI", "uri")
	addStruct(tc, "version", nsVersion, "comments", "text", "event", "resourceevent", "modifyDate", "date", "modifier", "propername", "version", "text")
	addStruct(tc, "job", nsJob, "name", "text", "id", "text", "url", "url")
	addStruct(tc, "flash", nsEXIF, "Fired", "boolean", "Function", "boolean", "RedEyeMode", "boolean", "Return", "text", "Mode", "text")
	addStruct(tc, "oecf/sfr", nsEXIF, "Columns", "integer", "Rows", "integer", "Names", "seq text", "Values", "seq rational")
	addStruct(tc, "cfapattern", nsEXIF, "Columns", "integer", "Rows", "integer", "Values", "seq integer")
	addStruct(tc, "devicesettings", nsEXIF, "Columns", "integer", "Rows", "integer", "Settings", "seq text")
	tc.validators["gpscoordinate"] = simpleRE(`^\d{1,3},\d{1,2}(,\d{1,2}|\.\d+)[NSEW]$`)
	tc.validators["locale"] = isSimple
	addStruct(tc, "colorant", nsGraphics, "swatchName", "text", "mode", "text", "type", "text", "cyan", "real", "magenta", "real",
		"yellow", "real", "black", "real", "red", "integer", "green", "integer", "blue", "integer", "L", "real", "A", "integer", "B", "integer")
	addStruct(tc, "font", nsFont, "fontName", "text", "fontFamily", "text", "fontFace", "text", "fontType", "text", "versionString", "text",
		"composite", "boolean", "fontFileName", "text", "childFontFiles", "seq text")
	addStruct(tc, "beatsplicestretch", nsDM, "useFileBeatsMarker", "boolean", "riseInDecibel", "real", "riseInTimeDuration", "time")
	addStruct(tc, "marker", nsDM, "startTime", "any", "duration", "any", "comment", "text", "name", "text", "location", "uri", "target", "text", "type", "text")
	addStruct(tc, "media", nsDM, "path", "uri", "track", "text", "startTime", "time", "duration", "time", "managed", "boolean", "webStatement", "uri")
	addStruct(tc, "projectlink", nsDM, "path", "uri", "type", "text")
	addStruct(tc, "resamplestretch", nsDM, "quality", "text")
	addStruct(tc, "time", nsDM, "value", "integer", "scale", "rational")
	addStruct(tc, "timecode", nsDM, "timeValue", "text", "timeFormat", "text")
	addStruct(tc, "timescalestretch", nsDM, "frameSize", "real", "frameOverlappingPercentage", "real", "quality", "text")
	return tc
}()

// schemaDefs maps property names (namespace, local name) to value types.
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
// PDF/A-2 and PDF/A-3: the XMP Specification 2005 schemas and the PDF/A
// identification schema.
var predefinedSchemas = func() *schemaDefs {
	s := &schemaDefs{props: map[[2]string]string{}, tc: predefinedContainer}
	s.register(nsPDFAID, "part", "integer", "amd", "text", "corr", "text", "conformance", "text")
	s.register(nsDC, "contributor", "bag propername", "coverage", "text", "creator", "seq propername", "date", "seq date",
		"description", "lang alt", "format", "mimetype", "identifier", "text", "language", "bag locale", "publisher", "bag propername",
		"relation", "bag text", "rights", "lang alt", "source", "text", "subject", "bag text", "title", "lang alt", "type", "bag text")
	s.register(nsXMP, "Advisory", "bag text", "BaseURL", "url", "CreateDate", "date", "CreatorTool", "agentname", "Identifier", "bag text",
		"MetadataDate", "date", "ModifyDate", "date", "Nickname", "text", "Thumbnails", "alt thumbnail", "Label", "text", "Rating", "real")
	s.register(nsXMPRights, "Certificate", "url", "Marked", "boolean", "Owner", "bag propername", "UsageTerms", "lang alt", "WebStatement", "url")
	s.register(nsXMPMM, "DerivedFrom", "resourceref", "DocumentID", "uri", "History", "seq resourceevent", "InstanceID", "uri",
		"ManagedFrom", "resourceref", "Manager", "agentname", "ManageTo", "uri", "ManageUI", "uri", "ManagerVariant", "text",
		"RenditionClass", "renditionclass", "RenditionParams", "text", "VersionID", "text", "Versions", "seq version",
		"LastURL", "url", "RenditionOf", "resourceref", "SaveID", "integer")
	s.register(nsXMPBJ, "JobRef", "bag job")
	s.register(nsXMPTPg, "MaxPageSize", "dimensions", "NPages", "integer", "Fonts", "bag font", "Colorants", "seq colorant", "PlateNames", "seq text")
	s.register(nsPDF, "Keywords", "text", "PDFVersion", "text", "Producer", "agentname")
	s.register(nsPhotoshop, "AuthorsPosition", "text", "CaptionWriter", "propername", "Category", "text", "City", "text", "Country", "text",
		"Credit", "text", "DateCreated", "date", "Headline", "text", "Instructions", "text", "Source", "text", "State", "text",
		"TransmissionReference", "text", "Urgency", "integer", "SupplementalCategories", "bag text")
	s.register(nsTIFF, "ImageWidth", "integer", "ImageLength", "integer", "BitsPerSample", "seq integer", "SamplesPerPixel", "integer",
		"XResolution", "rational", "YResolution", "rational", "TransferFunction", "seq integer", "WhitePoint", "seq rational",
		"PrimaryChromaticities", "seq rational", "YCbCrCoefficients", "seq rational", "ReferenceBlackWhite", "seq rational",
		"DateTime", "date", "ImageDescription", "lang alt", "Make", "propername", "Model", "propername", "Software", "agentname",
		"Artist", "propername", "Copyright", "lang alt", "Compression", "integer", "PhotometricInterpretation", "integer",
		"Orientation", "integer", "PlanarConfiguration", "integer", "YCbCrPositioning", "integer", "ResolutionUnit", "integer",
		"YCbCrSubSampling", "seq integer")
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
		"GPSDestDistance", "rational", "GPSProcessingMethod", "text", "GPSAreaInformation", "text",
		"ExposureProgram", "integer", "MeteringMode", "integer", "FocalPlaneResolutionUnit", "integer", "SensingMethod", "integer",
		"FileSource", "integer", "SceneType", "integer", "CustomRendered", "integer", "ExposureMode", "integer", "WhiteBalance", "integer",
		"SceneCaptureType", "integer", "GainControl", "integer", "Contrast", "integer", "Saturation", "integer", "Sharpness", "integer",
		"SubjectDistanceRange", "integer", "GPSAltitudeRef", "integer", "GPSStatus", "text", "GPSSpeedRef", "text", "GPSTrackRef", "text",
		"GPSImgDirectionRef", "text", "GPSDestBearingRef", "text", "GPSDestDistanceRef", "text", "GPSDifferential", "integer",
		"ComponentsConfiguration", "seq integer", "ExifVersion", "text", "FlashpixVersion", "text", "GPSMeasureMode", "text",
		"ColorSpace", "integer", "LightSource", "integer")
	s.register(nsDM, "projectRef", "projectlink", "videoFrameRate", "text", "videoFrameSize", "dimensions", "videoPixelAspectRatio", "rational",
		"videoAlphaUnityIsTransparent", "boolean", "videoAlphaPremultipleColor", "colorant", "videoCompressor", "text",
		"audioSampleRate", "integer", "audioCompressor", "text", "speakerPlacement", "text", "fileDataRate", "rational",
		"tapeName", "text", "altTapeName", "text", "startTimecode", "timecode", "altTimecode", "timecode", "duration", "time",
		"scene", "text", "shotName", "text", "shotDate", "date", "shotLocation", "text", "logComment", "text", "markers", "seq marker",
		"contributedMedia", "bag media", "absPeakAudioFilePath", "uri", "relativePeakAudioFilePath", "uri", "videoModDate", "date",
		"audioModDate", "date", "metadataModDate", "date", "artist", "text", "album", "text", "trackNumber", "integer", "genre", "text",
		"copyright", "text", "releaseDate", "date", "composer", "text", "engineer", "text", "tempo", "real", "instrument", "text",
		"introTime", "time", "outCue", "time", "relativeTimestamp", "time", "loop", "boolean", "numberOfBeats", "real",
		"timeScaleParams", "timescalestretch", "resampleParams", "resamplestretch", "beatSpliceParams", "beatsplicestretch",
		"videoPixelDepth", "text", "videoColorSpace", "text", "videoAlphaMode", "text", "videoFieldOrder", "text", "pullDown", "text",
		"audioSampleType", "text", "audioChannelType", "text", "key", "text", "stretchMode", "text", "timeSignature", "text", "scaleType", "text")
	s.register(nsCameraRaw, "AutoBrightness", "boolean", "AutoContrast", "boolean", "AutoExposure", "boolean", "AutoShadows", "boolean",
		"BlueHue", "integer", "BlueSaturation", "integer", "Brightness", "integer", "CameraProfile", "text", "ChromaticAberrationB", "integer",
		"ChromaticAberrationR", "integer", "ColorNoiseReduction", "integer", "Contrast", "integer", "CropTop", "real", "CropLeft", "real",
		"CropBottom", "real", "CropRight", "real", "CropAngle", "real", "CropWidth", "real", "CropHeight", "real", "CropUnits", "integer",
		"Exposure", "real", "GreenHue", "integer", "GreenSaturation", "integer", "HasCrop", "boolean", "HasSettings", "boolean",
		"LuminanceSmoothing", "integer", "RawFileName", "text", "RedHue", "integer", "RedSaturation", "integer", "Saturation", "integer",
		"Shadows", "integer", "ShadowTint", "integer", "Sharpness", "integer", "Temperature", "integer", "Tint", "integer",
		"ToneCurveName", "text", "Version", "text", "VignetteAmount", "integer", "VignetteMidpoint", "integer", "WhiteBalance", "text",
		"ToneCurve", "seq text")
	s.register(nsEXIFAux, "Lens", "text", "SerialNumber", "text")
	return s
}()

// extension schema field names per namespace
var extensionFieldNames = map[string][]string{
	nsPDFASchema:   {"namespaceURI", "prefix", "property", "schema", "valueType"},
	nsPDFAProperty: {"category", "description", "name", "valueType"},
	nsPDFAType:     {"namespaceURI", "prefix", "field", "description", "type"},
	nsPDFAField:    {"description", "name", "valueType"},
}

// buildExtensionDefs creates the schema definitions declared by a
// pdfaExtension:schemas node, keyed by namespace. Value types and
// properties of an earlier definition set (base) are inherited.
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
			tc = predefinedContainer.clone()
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
		key := simplifyType(name)
		switch {
		case len(fields) == 0:
			tc.validators[key] = isSimple
		case hasNS:
			tc.validators[key] = structValidator(ns, fields)
		}
	}
}
