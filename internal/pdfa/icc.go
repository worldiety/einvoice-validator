package pdfa

import (
	"fmt"

	"github.com/worldiety/einvoice-validator/internal/pdf"
)

// iccHeader holds the ICC profile header fields PDF/A checks.
type iccHeader struct {
	deviceClass string
	colorSpace  string
	version     float64
	valid       bool
}

func parseICCHeader(data []byte) iccHeader {
	if len(data) < 128 {
		return iccHeader{}
	}
	major := float64(data[8])
	minor := float64(data[9]>>4) / 10
	return iccHeader{
		deviceClass: string(data[12:16]),
		colorSpace:  string(data[16:20]),
		version:     major + minor,
		valid:       true,
	}
}

type iccResult struct {
	h   iccHeader
	err error
}

// iccProfile returns the header of an ICC profile stream. Results are
// cached per object.
func (c *checker) iccProfile(o pdf.Object) (iccHeader, error) {
	r, isRef := o.(pdf.Ref)
	if isRef {
		if res, ok := c.icc[r]; ok {
			return res.h, res.err
		}
	}
	h, err := c.readICCProfile(o)
	if isRef {
		c.icc[r] = iccResult{h, err}
	}
	return h, err
}

func (c *checker) readICCProfile(o pdf.Object) (iccHeader, error) {
	s := c.stream(o)
	if s == nil {
		return iccHeader{}, fmt.Errorf("not a stream")
	}
	data, err := c.doc.Decode(s)
	if err != nil && len(data) < 128 {
		return iccHeader{}, err
	}
	h := parseICCHeader(data)
	if !h.valid {
		return h, fmt.Errorf("profile too short")
	}
	return h, nil
}

// checkOutputIntents checks the output intents (6.2.3) and records the
// colour space of the PDF/A output intent for the device colour checks.
func (c *checker) checkOutputIntents() {
	cat := c.doc.Catalog()
	intents := c.array(cat.Get("OutputIntents"))
	var firstProfile pdf.Object
	sameProfile := true
	for i, io := range intents {
		d := c.dict(io)
		if d == nil {
			continue
		}
		l := loc(io, fmt.Sprintf("output intent %d", i+1))
		s := c.name(d.Get("S"))
		if s == "GTS_PDFX" && d.Has("DestOutputProfileRef") {
			c.fail("6.2.3-3", l, "")
		}
		prof := d.Get("DestOutputProfile")
		if prof == nil {
			continue
		}
		if firstProfile == nil {
			firstProfile = prof
		} else if !sameRef(firstProfile, prof) {
			sameProfile = false
		}
		h, err := c.iccProfile(prof)
		cs := h.colorSpace
		if err != nil || (h.deviceClass != "prtr" && h.deviceClass != "mntr") ||
			(cs != "RGB " && cs != "CMYK" && cs != "GRAY") || h.version >= 5 {
			detail := fmt.Sprintf("device class %q, colour space %q, version %.1f", h.deviceClass, cs, h.version)
			if err != nil {
				detail = err.Error()
			}
			c.fail("6.2.3-1", loc(prof, l), "%s", detail)
		}
		if s == "GTS_PDFA1" && err == nil {
			c.hasOutputIntent = true
			c.outputCS = cs
		}
	}
	if len(intents) > 1 && !sameProfile {
		c.fail("6.2.3-2", loc(cat.Get("OutputIntents"), "OutputIntents"), "")
	}
}

// sameRef reports whether a and b denote the same indirect object.
func sameRef(a, b pdf.Object) bool {
	ra, ok1 := a.(pdf.Ref)
	rb, ok2 := b.(pdf.Ref)
	return ok1 && ok2 && ra == rb
}
