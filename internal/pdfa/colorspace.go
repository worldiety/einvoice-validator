package pdfa

import (
	"bytes"

	"github.com/worldiety/einvoice-validator/internal/pdf"
)

// colorSpace is a resolved colour space.
type colorSpace struct {
	family pdf.Name
	// iccCS is the colour space of the profile of an ICCBased space.
	iccCS string
	// n is the number of components of an ICCBased space.
	n int64
}

func (cs *colorSpace) isICCCMYK() bool {
	return cs.family == "ICCBased" && (cs.iccCS == "CMYK" || (cs.iccCS == "" && cs.n == 4))
}

// separation records the first Separation colour space with a colourant
// name.
type separation struct {
	alt, tint pdf.Object
	loc       string
}

var defaultSpaceFor = map[pdf.Name]pdf.Name{
	"DeviceGray": "DefaultGray",
	"DeviceRGB":  "DefaultRGB",
	"DeviceCMYK": "DefaultCMYK",
}

var inlineCSNames = map[pdf.Name]pdf.Name{"G": "DeviceGray", "RGB": "DeviceRGB", "CMYK": "DeviceCMYK", "I": "Indexed"}

// defaultSpace returns the Default colour space for a device family from
// the resources in effect for the stream: its own resources, or those of
// the enclosing streams if it has none.
func (s *contentScan) defaultSpace(family pdf.Name) pdf.Object {
	key, ok := defaultSpaceFor[family]
	if !ok {
		return nil
	}
	if s.ownResources {
		return s.c.dict(s.res.Get("ColorSpace")).Get(key)
	}
	obj, _ := s.lookup("ColorSpace", key)
	return obj
}

// useColorSpace checks a colour space used for painting an image.
func (s *contentScan) useColorSpace(o pdf.Object) *colorSpace {
	return s.c.checkColorSpace(o, s, s.loc, 0)
}

// csFamily returns the family name of a colour space object.
func (c *checker) csFamily(o pdf.Object) pdf.Name {
	switch v := c.resolve(o).(type) {
	case pdf.Name:
		return v
	case pdf.Array:
		if len(v) > 0 {
			return c.name(v[0])
		}
	}
	return ""
}

// checkColorSpace checks a colour space object (6.2.4) in the context of
// a content stream; s may be nil outside of content streams.
func (c *checker) checkColorSpace(o pdf.Object, s *contentScan, l string, depth int) *colorSpace {
	if depth > 8 || o == nil {
		return nil
	}
	ro := c.resolve(o)
	var family pdf.Name
	var arr pdf.Array
	switch v := ro.(type) {
	case pdf.Name:
		family = v
		if full, ok := inlineCSNames[v]; ok {
			family = full
		}
	case pdf.Array:
		if len(v) == 0 {
			return nil
		}
		arr = v
		family = c.name(v[0])
		if full, ok := inlineCSNames[family]; ok {
			family = full
		}
	default:
		return nil
	}
	cs := &colorSpace{family: family}
	switch family {
	case "DeviceGray", "DeviceRGB", "DeviceCMYK":
		if s != nil {
			if def := s.defaultSpace(family); def != nil {
				if d := c.checkColorSpace(def, s, l, depth+1); d != nil {
					return d
				}
			}
		}
		switch family {
		case "DeviceRGB":
			if c.outputCS != "RGB " {
				c.fail("6.2.4.3-2", l, "DeviceRGB used without an RGB PDF/A output intent or DefaultRGB")
			}
		case "DeviceCMYK":
			if c.outputCS != "CMYK" {
				c.fail("6.2.4.3-3", l, "DeviceCMYK used without a CMYK PDF/A output intent or DefaultCMYK")
			}
		case "DeviceGray":
			if !c.hasOutputIntent {
				c.fail("6.2.4.3-4", l, "DeviceGray used without a PDF/A output intent or DefaultGray")
			}
		}
	case "ICCBased":
		if len(arr) < 2 {
			return cs
		}
		st := c.stream(arr[1])
		if st != nil {
			cs.n, _ = pdf.AsInt(c.resolve(st.Dict.Get("N")))
		}
		h, err := c.iccProfile(arr[1])
		cs.iccCS = h.colorSpace
		first := true
		if r, ok := arr[1].(pdf.Ref); ok {
			first = !c.checkedCS[r]
			c.checkedCS[r] = true
		}
		if first {
			dc := h.deviceClass
			if err != nil || (dc != "prtr" && dc != "mntr" && dc != "scnr" && dc != "spac") ||
				(h.colorSpace != "RGB " && h.colorSpace != "CMYK" && h.colorSpace != "GRAY" && h.colorSpace != "Lab ") || h.version >= 5 {
				detail := "invalid profile"
				if err == nil {
					detail = "device class " + quote(dc) + ", colour space " + quote(h.colorSpace)
				}
				c.fail("6.2.4.2-1", loc(arr[1], l), "%s", detail)
			}
		}
	case "Indexed":
		if len(arr) >= 2 {
			c.checkColorSpace(arr[1], s, l, depth+1)
		}
	case "Pattern":
		if len(arr) >= 2 {
			c.checkColorSpace(arr[1], s, l, depth+1)
		}
	case "Separation":
		if len(arr) >= 4 {
			name := c.name(arr[1])
			c.checkSeparation(name, arr[2], arr[3], l)
			c.checkColorSpace(arr[2], s, l, depth+1)
		}
	case "DeviceN":
		if len(arr) >= 4 {
			names := c.array(arr[1])
			if len(names) > 32 {
				c.fail("6.1.13-9", l, "%d colourants", len(names))
			}
			c.checkColorSpace(arr[2], s, l, depth+1)
			var attrs pdf.Dict
			if len(arr) >= 5 {
				attrs = c.dict(arr[4])
			}
			c.checkDeviceNColorants(names, attrs, s, l, depth)
		}
	}
	return cs
}

func quote(s string) string { return "\"" + s + "\"" }

var processColorants = map[pdf.Name]bool{"Cyan": true, "Magenta": true, "Yellow": true, "Black": true, "None": true, "All": true}

// checkDeviceNColorants checks 6.2.4.4-1 and the Separation spaces of
// the Colorants dictionary.
func (c *checker) checkDeviceNColorants(names pdf.Array, attrs pdf.Dict, s *contentScan, l string, depth int) {
	colorants := c.dict(attrs.Get("Colorants"))
	process := map[pdf.Name]bool{}
	if p := c.dict(attrs.Get("Process")); p != nil {
		for _, n := range c.array(p.Get("Components")) {
			process[c.name(n)] = true
		}
	}
	for _, n := range names {
		name := c.name(n)
		if processColorants[name] || process[name] {
			continue
		}
		if _, ok := colorants[name]; !ok {
			c.fail("6.2.4.4-1", l, "colourant %s has no entry in the Colorants dictionary", name)
		}
	}
	for _, k := range colorants.Keys() {
		c.checkColorSpace(colorants[k], s, l, depth+1)
	}
}

// checkSeparation checks that Separation spaces of the same name agree
// (6.2.4.4-2).
func (c *checker) checkSeparation(name pdf.Name, alt, tint pdf.Object, l string) {
	if name == "" || name == "None" || name == "All" {
		return
	}
	prev, ok := c.separations[string(name)]
	if !ok {
		c.separations[string(name)] = separation{alt: alt, tint: tint, loc: l}
		return
	}
	if !c.equalObjects(prev.alt, alt, 0) || !c.equalObjects(prev.tint, tint, 0) {
		c.fail("6.2.4.4-2", l, "Separation %s differs from the one at %s", name, prev.loc)
	}
}

// equalObjects compares two objects ignoring whether they are direct or
// indirect and how streams are compressed.
func (c *checker) equalObjects(a, b pdf.Object, depth int) bool {
	if depth > 16 {
		return true
	}
	if ra, ok := a.(pdf.Ref); ok {
		if rb, ok := b.(pdf.Ref); ok && ra == rb {
			return true
		}
	}
	a, b = c.resolve(a), c.resolve(b)
	switch va := a.(type) {
	case pdf.Array:
		vb, ok := b.(pdf.Array)
		if !ok || len(va) != len(vb) {
			return false
		}
		for i := range va {
			if !c.equalObjects(va[i], vb[i], depth+1) {
				return false
			}
		}
		return true
	case pdf.Dict:
		vb, ok := b.(pdf.Dict)
		return ok && c.equalDicts(va, vb, depth)
	case *pdf.Stream:
		vb, ok := b.(*pdf.Stream)
		if !ok || !c.equalDicts(va.Dict, vb.Dict, depth) {
			return false
		}
		da, err1 := c.doc.Decode(va)
		db, err2 := c.doc.Decode(vb)
		return err1 == nil && err2 == nil && bytes.Equal(da, db)
	case pdf.String:
		vb, ok := b.(pdf.String)
		return ok && bytes.Equal(va.Value, vb.Value)
	case pdf.Integer, pdf.Real:
		x, _ := pdf.AsNumber(a)
		y, ok := pdf.AsNumber(b)
		return ok && x == y
	}
	return a == b
}

var streamKeys = map[pdf.Name]bool{"Length": true, "Filter": true, "DecodeParms": true}

func (c *checker) equalDicts(a, b pdf.Dict, depth int) bool {
	count := 0
	for k, v := range a {
		if streamKeys[k] {
			continue
		}
		count++
		w, ok := b[k]
		if !ok || !c.equalObjects(v, w, depth+1) {
			return false
		}
	}
	for k := range b {
		if !streamKeys[k] {
			count--
		}
	}
	return count == 0
}
