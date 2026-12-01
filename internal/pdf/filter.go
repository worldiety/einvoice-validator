package pdf

import (
	"bytes"
	"compress/flate"
	"compress/zlib"
	"errors"
	"fmt"
	"io"
)

// ErrUnsupportedFilter is wrapped by errors for streams that use a filter
// this package does not decode, such as the image filters DCTDecode,
// JPXDecode, CCITTFaxDecode and JBIG2Decode.
var ErrUnsupportedFilter = errors.New("unsupported filter")

// FilterName expands the abbreviated filter names allowed in inline images
// to their full names. Unknown names are returned unchanged.
func FilterName(n Name) Name {
	switch n {
	case "AHx":
		return "ASCIIHexDecode"
	case "A85":
		return "ASCII85Decode"
	case "LZW":
		return "LZWDecode"
	case "Fl":
		return "FlateDecode"
	case "RL":
		return "RunLengthDecode"
	case "CCF":
		return "CCITTFaxDecode"
	case "DCT":
		return "DCTDecode"
	}
	return n
}

// IsImageFilter reports filters that produce image samples and are not
// decoded by this package.
func IsImageFilter(n Name) bool {
	switch FilterName(n) {
	case "DCTDecode", "JPXDecode", "CCITTFaxDecode", "JBIG2Decode":
		return true
	}
	return false
}

// Filters returns the filter names and decode parameter dictionaries of a
// stream or inline image dictionary. keyF and keyP name the entries,
// usually Filter and DecodeParms (F and DP for inline images). Resolution
// of indirect references is done with resolve, which may be nil.
func Filters(d Dict, keyF, keyP Name, resolve func(Object) Object) ([]Name, []Dict) {
	if resolve == nil {
		resolve = func(o Object) Object { return o }
	}
	var names []Name
	var params []Dict
	switch f := resolve(d.Get(keyF)).(type) {
	case Name:
		names = []Name{f}
	case Array:
		for _, e := range f {
			if n, ok := resolve(e).(Name); ok {
				names = append(names, n)
			} else {
				names = append(names, "")
			}
		}
	}
	switch p := resolve(d.Get(keyP)).(type) {
	case Dict:
		params = []Dict{p}
	case Array:
		for _, e := range p {
			dp, _ := resolve(e).(Dict)
			params = append(params, dp)
		}
	}
	for len(params) < len(names) {
		params = append(params, nil)
	}
	return names, params[:len(names)]
}

// decodeOne applies a single filter.
func decodeOne(name Name, params Dict, data []byte, limit int64, resolve func(Object) Object) ([]byte, error) {
	switch FilterName(name) {
	case "FlateDecode":
		out, err := inflate(data, limit)
		if err != nil && len(out) == 0 {
			return nil, err
		}
		out2, err2 := applyPredictor(out, params, limit, resolve)
		if err2 != nil {
			return nil, err2
		}
		return out2, err
	case "LZWDecode":
		early := int64(1)
		if params != nil {
			if v, ok := AsInt(resolve(params.Get("EarlyChange"))); ok {
				early = v
			}
		}
		out, err := lzwDecode(data, early != 0, limit)
		if err != nil && len(out) == 0 {
			return nil, err
		}
		out2, err2 := applyPredictor(out, params, limit, resolve)
		if err2 != nil {
			return nil, err2
		}
		return out2, err
	case "ASCIIHexDecode":
		return asciiHexDecode(data, limit)
	case "ASCII85Decode":
		return ascii85Decode(data, limit)
	case "RunLengthDecode":
		return runLengthDecode(data, limit)
	case "Crypt":
		if params != nil {
			if n, ok := resolve(params.Get("Name")).(Name); ok && n != "Identity" {
				return nil, fmt.Errorf("crypt filter %s: %w", n, ErrUnsupportedFilter)
			}
		}
		return data, nil
	}
	return nil, fmt.Errorf("%s: %w", name, ErrUnsupportedFilter)
}

func checkLimit(n int, limit int64) error {
	if limit > 0 && int64(n) > limit {
		return &LimitError{Msg: fmt.Sprintf("decoded stream larger than %d bytes", limit)}
	}
	return nil
}

func inflate(data []byte, limit int64) ([]byte, error) {
	var r io.ReadCloser
	zr, err := zlib.NewReader(bytes.NewReader(data))
	if err == nil {
		r = zr
	} else {
		r = flate.NewReader(bytes.NewReader(data))
	}
	defer r.Close()
	var buf bytes.Buffer
	lr := io.Reader(r)
	if limit > 0 {
		lr = io.LimitReader(r, limit+1)
	}
	_, err = buf.ReadFrom(lr)
	if lerr := checkLimit(buf.Len(), limit); lerr != nil {
		return nil, lerr
	}
	if err != nil {
		// a missing zlib checksum or a truncated stream still yields data
		if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, zlib.ErrChecksum) {
			return buf.Bytes(), nil
		}
		return buf.Bytes(), fmt.Errorf("FlateDecode: %w", err)
	}
	return buf.Bytes(), nil
}

func applyPredictor(data []byte, params Dict, limit int64, resolve func(Object) Object) ([]byte, error) {
	if params == nil {
		return data, nil
	}
	get := func(key Name, def int64) int64 {
		if v, ok := AsInt(resolve(params.Get(key))); ok {
			return v
		}
		return def
	}
	pred := get("Predictor", 1)
	if pred <= 1 {
		return data, nil
	}
	colors := get("Colors", 1)
	bpc := get("BitsPerComponent", 8)
	columns := get("Columns", 1)
	if colors < 1 || colors > 64 || bpc < 1 || bpc > 16 || columns < 1 || columns > 1<<24 {
		return nil, fmt.Errorf("invalid predictor parameters")
	}
	bpp := int((colors*bpc + 7) / 8)
	rowLen := int((colors*bpc*columns + 7) / 8)
	// rows longer than the data only produce one partial row; do not
	// allocate for the declared size
	rowLen = min(rowLen, len(data))
	if rowLen < 1 {
		return data, nil
	}
	if pred == 2 {
		if bpc != 8 {
			// only the common 8 bit case is supported for TIFF predictors
			return data, nil
		}
		out := bytes.Clone(data)
		for row := 0; row+rowLen <= len(out); row += rowLen {
			for i := bpp; i < rowLen; i++ {
				out[row+i] += out[row+i-bpp]
			}
		}
		return out, nil
	}
	// PNG predictors: each row is prefixed by a filter type byte.
	out := make([]byte, 0, len(data))
	prev := make([]byte, rowLen)
	cur := make([]byte, rowLen)
	for pos := 0; pos < len(data); {
		ft := data[pos]
		pos++
		n := copy(cur, data[pos:min(pos+rowLen, len(data))])
		pos += n
		clear(cur[n:])
		switch ft {
		case 0:
		case 1:
			for i := bpp; i < rowLen; i++ {
				cur[i] += cur[i-bpp]
			}
		case 2:
			for i := range rowLen {
				cur[i] += prev[i]
			}
		case 3:
			for i := range rowLen {
				var left byte
				if i >= bpp {
					left = cur[i-bpp]
				}
				cur[i] += byte((int(left) + int(prev[i])) / 2)
			}
		case 4:
			for i := range rowLen {
				var a, c byte
				if i >= bpp {
					a = cur[i-bpp]
					c = prev[i-bpp]
				}
				cur[i] += paeth(a, prev[i], c)
			}
		default:
			return out, fmt.Errorf("invalid PNG predictor type %d", ft)
		}
		out = append(out, cur[:n]...)
		if err := checkLimit(len(out), limit); err != nil {
			return nil, err
		}
		prev, cur = cur, prev
	}
	return out, nil
}

func paeth(a, b, c byte) byte {
	p := int(a) + int(b) - int(c)
	pa, pb, pc := abs(p-int(a)), abs(p-int(b)), abs(p-int(c))
	switch {
	case pa <= pb && pa <= pc:
		return a
	case pb <= pc:
		return b
	}
	return c
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func asciiHexDecode(data []byte, limit int64) ([]byte, error) {
	out := make([]byte, 0, len(data)/2)
	var hi byte
	half := false
	for _, c := range data {
		if c == '>' {
			break
		}
		if isWhite(c) {
			continue
		}
		v, ok := hexVal(c)
		if !ok {
			return out, fmt.Errorf("ASCIIHexDecode: invalid character %q", c)
		}
		if half {
			out = append(out, hi<<4|v)
		} else {
			hi = v
		}
		half = !half
	}
	if half {
		out = append(out, hi<<4)
	}
	return out, checkLimit(len(out), limit)
}

func ascii85Decode(data []byte, limit int64) ([]byte, error) {
	out := make([]byte, 0, len(data))
	var group [5]byte
	n := 0
	flush := func(count int) {
		var v uint32
		for i := range 5 {
			c := byte('u')
			if i < count {
				c = group[i]
			}
			v = v*85 + uint32(c-'!')
		}
		b := []byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)}
		out = append(out, b[:count-1]...)
	}
	for i := 0; i < len(data); i++ {
		c := data[i]
		switch {
		case isWhite(c):
			continue
		case c == '~':
			if n > 1 {
				flush(n)
			}
			return out, checkLimit(len(out), limit)
		case c == 'z' && n == 0:
			out = append(out, 0, 0, 0, 0)
		case c >= '!' && c <= 'u':
			group[n] = c
			n++
			if n == 5 {
				flush(5)
				n = 0
			}
		default:
			return out, fmt.Errorf("ASCII85Decode: invalid character %q", c)
		}
		if err := checkLimit(len(out), limit); err != nil {
			return nil, err
		}
	}
	if n > 1 {
		flush(n)
	}
	return out, checkLimit(len(out), limit)
}

func runLengthDecode(data []byte, limit int64) ([]byte, error) {
	out := make([]byte, 0, len(data))
	for i := 0; i < len(data); {
		l := int(data[i])
		i++
		switch {
		case l == 128:
			return out, nil
		case l < 128:
			end := min(i+l+1, len(data))
			out = append(out, data[i:end]...)
			i = end
		default:
			if i >= len(data) {
				return out, nil
			}
			for range 257 - l {
				out = append(out, data[i])
			}
			i++
		}
		if err := checkLimit(len(out), limit); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// lzwDecode implements the LZW variant of PDF (MSB first, 9 to 12 bit
// codes, optional early change).
func lzwDecode(data []byte, early bool, limit int64) ([]byte, error) {
	const (
		clearCode = 256
		eodCode   = 257
	)
	type entry struct {
		prefix int
		suffix byte
		length int
	}
	table := make([]entry, 4096)
	for i := range 256 {
		table[i] = entry{prefix: -1, suffix: byte(i), length: 1}
	}
	next := 258
	width := 9
	prev := -1
	var bitBuf uint32
	bits := 0
	pos := 0
	out := make([]byte, 0, len(data)*2)
	emit := func(code int) byte {
		l := table[code].length
		start := len(out)
		out = append(out, make([]byte, l)...)
		c := code
		for i := l - 1; i >= 0; i-- {
			out[start+i] = table[c].suffix
			c = table[c].prefix
			if c < 0 && i > 0 {
				break
			}
		}
		return out[start]
	}
	for {
		for bits < width && pos < len(data) {
			bitBuf = bitBuf<<8 | uint32(data[pos])
			pos++
			bits += 8
		}
		if bits < width {
			return out, nil
		}
		code := int(bitBuf>>(bits-width)) & (1<<width - 1)
		bits -= width
		switch {
		case code == clearCode:
			next = 258
			width = 9
			prev = -1
			continue
		case code == eodCode:
			return out, nil
		}
		if prev == -1 {
			if code > 255 {
				return out, fmt.Errorf("LZWDecode: invalid first code %d", code)
			}
			emit(code)
			prev = code
			continue
		}
		var first byte
		switch {
		case code < next:
			first = emit(code)
			if next < 4096 {
				table[next] = entry{prefix: prev, suffix: first, length: table[prev].length + 1}
				next++
			}
		case code == next && next < 4096:
			// KwKwK case
			pf := emit(prev)
			out = append(out, pf)
			table[next] = entry{prefix: prev, suffix: pf, length: table[prev].length + 1}
			next++
		default:
			return out, fmt.Errorf("LZWDecode: invalid code %d", code)
		}
		prev = code
		e := 0
		if early {
			e = 1
		}
		switch {
		case next+e >= 4096:
			width = 12
		case next+e >= 2048:
			width = 12
		case next+e >= 1024:
			width = 11
		case next+e >= 512:
			width = 10
		}
		if err := checkLimit(len(out), limit); err != nil {
			return nil, err
		}
	}
}
