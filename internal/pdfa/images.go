package pdfa

import (
	"encoding/binary"

	"github.com/worldiety/einvoice-validator/internal/pdf"
)

// checkImage checks an image XObject (6.2.8, 6.2.8.3) and its colour
// space, masks and alternates.
func (c *checker) checkImage(obj pdf.Object, l string, s *contentScan) {
	st := c.stream(obj)
	if st == nil {
		return
	}
	if r, ok := obj.(pdf.Ref); ok {
		if c.checkedImages[r] {
			if st.Dict.Has("SMask") && s != nil {
				s.page.transparency = true
			}
			return
		}
		c.checkedImages[r] = true
	}
	d := st.Dict
	if d.Has("Alternates") {
		c.fail("6.2.8-1", l, "")
	}
	if d.Has("OPI") {
		c.fail("6.2.8-2", l, "")
	}
	if b, ok := pdf.AsBool(c.resolve(d.Get("Interpolate"))); ok && b {
		c.fail("6.2.8-3", l, "")
	}
	isMask, _ := pdf.AsBool(c.resolve(d.Get("ImageMask")))
	if bpcObj := d.Get("BitsPerComponent"); bpcObj != nil {
		bpc, _ := pdf.AsInt(c.resolve(bpcObj))
		if isMask {
			if bpc != 1 {
				c.fail("6.2.8-5", l, "BitsPerComponent %d", bpc)
			}
		} else if bpc != 1 && bpc != 2 && bpc != 4 && bpc != 8 && bpc != 16 {
			c.fail("6.2.8-4", l, "BitsPerComponent %d", bpc)
		}
	}
	if intent := d.Get("Intent"); intent != nil {
		c.checkIntent(intent, l)
	}
	if !isMask {
		if cs := d.Get("ColorSpace"); cs != nil {
			if s != nil {
				s.useColorSpace(cs)
			} else {
				c.checkColorSpace(cs, nil, l, 0)
			}
		}
	}
	names, _ := pdf.Filters(d, "Filter", "DecodeParms", c.resolve)
	for _, n := range names {
		if n == "JPXDecode" {
			c.checkJPX(st, l)
			break
		}
	}
	if sm := d.Get("SMask"); sm != nil {
		if s != nil {
			s.page.transparency = true
		}
		c.checkImage(sm, loc(sm, l), s)
	}
	if m := d.Get("Mask"); m != nil {
		if c.stream(m) != nil {
			c.checkImage(m, loc(m, l), s)
		}
	}
}

// useInlineImage checks an inline image (6.1.10, 6.2.8).
func (s *contentScan) useInlineImage(img *pdf.InlineImage, gs *gstate) {
	c := s.c
	d := img.Dict
	l := s.loc
	get := func(long, short pdf.Name) pdf.Object {
		if v := d.Get(long); v != nil {
			return v
		}
		return d.Get(short)
	}
	var filters []pdf.Object
	switch f := get("Filter", "F").(type) {
	case pdf.Name:
		filters = []pdf.Object{f}
	case pdf.Array:
		filters = f
	}
	for _, f := range filters {
		n, _ := f.(pdf.Name)
		switch n {
		case "ASCIIHexDecode", "ASCII85Decode", "FlateDecode", "RunLengthDecode", "CCITTFaxDecode", "DCTDecode",
			"AHx", "A85", "Fl", "RL", "CCF", "DCT":
		default:
			c.fail("6.1.10-1", l, "inline image filter %s", pdf.Format(f))
		}
	}
	if b, ok := get("Interpolate", "I").(pdf.Bool); ok && bool(b) {
		c.fail("6.2.8-3", l, "inline image")
	}
	isMask, _ := get("ImageMask", "IM").(pdf.Bool)
	if bpcObj := get("BitsPerComponent", "BPC"); bpcObj != nil {
		bpc, _ := pdf.AsInt(bpcObj)
		if isMask {
			if bpc != 1 {
				c.fail("6.2.8-5", l, "inline image BitsPerComponent %d", bpc)
			}
		} else if bpc != 1 && bpc != 2 && bpc != 4 && bpc != 8 && bpc != 16 {
			c.fail("6.2.8-4", l, "inline image BitsPerComponent %d", bpc)
		}
	}
	if intent := get("Intent", "Intent"); intent != nil {
		c.checkIntent(intent, l)
	}
	if !isMask {
		if cs := get("ColorSpace", "CS"); cs != nil {
			if n, ok := cs.(pdf.Name); ok {
				if _, abbrev := inlineCSNames[n]; !abbrev {
					switch n {
					case "DeviceGray", "DeviceRGB", "DeviceCMYK":
					default:
						cs = s.resource("ColorSpace", n)
					}
				}
			}
			s.useColorSpace(cs)
		}
	}
}

// checkJPX checks the header boxes of JPEG 2000 image data (6.2.8.3).
func (c *checker) checkJPX(st *pdf.Stream, l string) {
	data, rest, err := c.doc.DecodeUntilImage(st)
	if err != nil || len(rest) == 0 {
		return
	}
	info, ok := parseJP2(data)
	if !ok {
		return
	}
	hasCS := st.Dict.Has("ColorSpace")
	if info.nc != 1 && info.nc != 3 && info.nc != 4 {
		c.fail("6.2.8.3-1", l, "%d colour channels", info.nc)
	}
	if !hasCS && len(info.colr) > 1 {
		approx := 0
		for _, cl := range info.colr {
			if cl.approx == 1 {
				approx++
			}
		}
		if approx != 1 {
			c.fail("6.2.8.3-2", l, "%d colour specifications, %d with APPROX 1", len(info.colr), approx)
		}
	}
	if !hasCS && len(info.colr) > 0 {
		first := info.colr[0]
		for _, cl := range info.colr {
			if cl.approx == 1 {
				first = cl
				break
			}
		}
		if first.meth != 1 && first.meth != 2 && first.meth != 3 {
			c.fail("6.2.8.3-3", l, "METH %d", first.meth)
		}
		if first.meth == 1 && first.enumCS == 19 {
			c.fail("6.2.8.3-4", l, "")
		}
	}
	if info.bpccPresent || info.bitDepth < 1 || info.bitDepth > 38 {
		c.fail("6.2.8.3-5", l, "bit depth %d", info.bitDepth)
	}
}

type jp2Colr struct {
	meth, approx int
	enumCS       uint32
}

type jp2Info struct {
	nc          int
	bitDepth    int
	bpccPresent bool
	colr        []jp2Colr
}

// parseJP2 reads the JP2 header box (ihdr, bpcc, colr). Raw codestreams
// without the JP2 wrapper are read from their SIZ marker.
func parseJP2(data []byte) (jp2Info, bool) {
	var info jp2Info
	if len(data) >= 4 && data[0] == 0xFF && data[1] == 0x4F && data[2] == 0xFF && data[3] == 0x51 {
		// codestream: SIZ marker segment
		if len(data) < 4+38 {
			return info, false
		}
		siz := data[4:]
		csiz := int(binary.BigEndian.Uint16(siz[36:38]))
		info.nc = csiz
		depth := -1
		for i := 0; i < csiz && 38+3*i+2 < len(siz); i++ {
			ssiz := int(siz[38+3*i]&0x7F) + 1
			if depth == -1 {
				depth = ssiz
			} else if depth != ssiz {
				info.bpccPresent = true
			}
		}
		info.bitDepth = depth
		return info, true
	}
	found := false
	var walk func(b []byte, depth int)
	walk = func(b []byte, depth int) {
		for len(b) >= 8 && depth < 4 {
			size := uint64(binary.BigEndian.Uint32(b[0:4]))
			typ := string(b[4:8])
			hdr := uint64(8)
			if size == 1 {
				if len(b) < 16 {
					return
				}
				size = binary.BigEndian.Uint64(b[8:16])
				hdr = 16
			} else if size == 0 {
				size = uint64(len(b))
			}
			if size < hdr || size > uint64(len(b)) {
				return
			}
			body := b[hdr:size]
			switch typ {
			case "jp2h":
				walk(body, depth+1)
			case "ihdr":
				if len(body) >= 14 {
					found = true
					info.nc = int(binary.BigEndian.Uint16(body[8:10]))
					bpc := body[10]
					if bpc == 0xFF {
						info.bpccPresent = true
					} else {
						info.bitDepth = int(bpc&0x7F) + 1
					}
				}
			case "bpcc":
				info.bpccPresent = true
			case "colr":
				if len(body) >= 3 {
					cl := jp2Colr{meth: int(body[0]), approx: int(body[2])}
					if cl.meth == 1 && len(body) >= 7 {
						cl.enumCS = binary.BigEndian.Uint32(body[3:7])
					}
					info.colr = append(info.colr, cl)
				}
			case "jp2c":
				return
			}
			b = b[size:]
		}
	}
	walk(data, 0)
	return info, found
}
