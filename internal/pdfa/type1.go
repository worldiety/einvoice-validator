package pdfa

import (
	"bytes"
	"regexp"
	"strconv"
	"strings"
)

// type1Font is the part of a Type 1 font program the checks need.
type type1Font struct {
	// encoding is the built-in encoding; nil means StandardEncoding.
	encoding map[int]string
	// widths maps glyph names to advance widths in 1000 units per em; a
	// negative width marks a glyph whose width is unknown.
	widths map[string]float64
}

var (
	fontMatrixRE = regexp.MustCompile(`/FontMatrix\s*\[\s*([-+0-9.eE]+)`)
	dupRE        = regexp.MustCompile(`dup\s+(\d+)\s*/([^\s/\[\]{}()<>]+)\s+put`)
	lenIVRE      = regexp.MustCompile(`/lenIV\s+(-?\d+)`)
)

// parseType1 parses a Type 1 font program (cleartext part followed by the
// eexec encrypted part, binary or hexadecimal).
func parseType1(data []byte) *type1Font {
	f := &type1Font{widths: map[string]float64{}}
	idx := bytes.Index(data, []byte("eexec"))
	if idx < 0 {
		return nil
	}
	cleartext := data[:idx]
	scale := 1.0
	if m := fontMatrixRE.FindSubmatch(cleartext); m != nil {
		if v, err := strconv.ParseFloat(string(m[1]), 64); err == nil && v != 0 {
			scale = v * 1000
		}
	}
	if !bytes.Contains(cleartext, []byte("StandardEncoding def")) {
		if m := dupRE.FindAllSubmatch(cleartext, -1); len(m) > 0 {
			f.encoding = map[int]string{}
			for _, x := range m {
				code, _ := strconv.Atoi(string(x[1]))
				f.encoding[code] = string(x[2])
			}
		}
	}
	enc := data[idx+5:]
	for len(enc) > 0 && (enc[0] == '\r' || enc[0] == '\n' || enc[0] == ' ' || enc[0] == '\t') {
		enc = enc[1:]
	}
	if isHexPrefix(enc) {
		enc = decodeHexLoose(enc)
	}
	plain := t1Decrypt(enc, 55665, 4)
	lenIV := 4
	if m := lenIVRE.FindSubmatch(plain); m != nil {
		lenIV, _ = strconv.Atoi(string(m[1]))
	}
	cs := bytes.Index(plain, []byte("/CharStrings"))
	if cs < 0 {
		return f
	}
	p := cs + len("/CharStrings")
	// skip "<n> dict dup begin"
	if b := bytes.Index(plain[p:], []byte("begin")); b >= 0 {
		p += b + len("begin")
	}
	for n := 0; n < 65536; n++ {
		for p < len(plain) && isPDFWhite(plain[p]) {
			p++
		}
		if p >= len(plain) || plain[p] != '/' {
			break
		}
		p++
		start := p
		for p < len(plain) && !isPDFWhite(plain[p]) && plain[p] != '/' {
			p++
		}
		name := string(plain[start:p])
		for p < len(plain) && isPDFWhite(plain[p]) {
			p++
		}
		start = p
		for p < len(plain) && plain[p] >= '0' && plain[p] <= '9' {
			p++
		}
		length, err := strconv.Atoi(string(plain[start:p]))
		if err != nil || length < 0 {
			break
		}
		for p < len(plain) && isPDFWhite(plain[p]) {
			p++
		}
		// RD or -| followed by one space
		for p < len(plain) && !isPDFWhite(plain[p]) {
			p++
		}
		p++
		if p+length > len(plain) {
			break
		}
		charString := plain[p : p+length]
		p += length
		// ND, |- or "noaccess def"
		for p < len(plain) && isPDFWhite(plain[p]) {
			p++
		}
		for p < len(plain) && plain[p] != '/' && !bytes.HasPrefix(plain[p:], []byte("end")) {
			p++
		}
		w := -1.0
		if lenIV >= 0 {
			if v, ok := t1Width(t1Decrypt(charString, 4330, lenIV)); ok {
				w = v * scale
			}
		}
		f.widths[name] = w
		if bytes.HasPrefix(plain[p:], []byte("end")) {
			break
		}
	}
	return f
}

func isHexPrefix(b []byte) bool {
	if len(b) < 4 {
		return false
	}
	for _, c := range b[:4] {
		if _, ok := hexDigit(c); !ok {
			return false
		}
	}
	return true
}

func decodeHexLoose(b []byte) []byte {
	out := make([]byte, 0, len(b)/2)
	var hi byte
	half := false
	for _, c := range b {
		var v byte
		switch {
		case c >= '0' && c <= '9':
			v = c - '0'
		case c >= 'a' && c <= 'f':
			v = c - 'a' + 10
		case c >= 'A' && c <= 'F':
			v = c - 'A' + 10
		case isPDFWhite(c):
			continue
		default:
			return out
		}
		if half {
			out = append(out, hi<<4|v)
		} else {
			hi = v
		}
		half = !half
	}
	return out
}

// t1Decrypt decrypts eexec or charstring data and drops the first skip
// bytes.
func t1Decrypt(data []byte, r uint16, skip int) []byte {
	const c1, c2 = 52845, 22719
	out := make([]byte, len(data))
	for i, c := range data {
		out[i] = c ^ byte(r>>8)
		r = (uint16(c)+r)*c1 + c2
	}
	if skip > len(out) {
		return nil
	}
	return out[skip:]
}

// t1Width returns the advance width of a decrypted Type 1 charstring from
// its hsbw or sbw operator.
func t1Width(cs []byte) (float64, bool) {
	var stack []float64
	for i := 0; i < len(cs); {
		v := cs[i]
		switch {
		case v >= 32 && v <= 246:
			stack = append(stack, float64(int(v)-139))
			i++
		case v >= 247 && v <= 250:
			if i+1 >= len(cs) {
				return 0, false
			}
			stack = append(stack, float64((int(v)-247)*256+int(cs[i+1])+108))
			i += 2
		case v >= 251 && v <= 254:
			if i+1 >= len(cs) {
				return 0, false
			}
			stack = append(stack, float64(-(int(v)-251)*256-int(cs[i+1])-108))
			i += 2
		case v == 255:
			if i+4 >= len(cs) {
				return 0, false
			}
			n := int32(uint32(cs[i+1])<<24 | uint32(cs[i+2])<<16 | uint32(cs[i+3])<<8 | uint32(cs[i+4]))
			stack = append(stack, float64(n))
			i += 5
		case v == 13: // hsbw
			if len(stack) < 2 {
				return 0, false
			}
			return stack[1], true
		case v == 12:
			if i+1 < len(cs) && cs[i+1] == 7 && len(stack) >= 4 { // sbw
				return stack[2], true
			}
			if i+1 < len(cs) && cs[i+1] == 12 && len(stack) >= 2 { // div
				a, b := stack[len(stack)-2], stack[len(stack)-1]
				stack = stack[:len(stack)-2]
				if b != 0 {
					stack = append(stack, a/b)
				}
				i += 2
				continue
			}
			return 0, false
		default:
			return 0, false
		}
		if len(stack) > 24 {
			return 0, false
		}
	}
	return 0, false
}

// standardEncodingNames maps codes of the Adobe StandardEncoding that
// differ from the ASCII glyph names.
var standardEncodingNames = func() [256]string {
	var t [256]string
	for i, n := range asciiNames {
		t[32+i] = n
	}
	t[39] = "quoteright"
	t[96] = "quoteleft"
	upper := strings.Fields(`161 exclamdown 162 cent 163 sterling 164 fraction 165 yen 166 florin 167 section
		168 currency 169 quotesingle 170 quotedblleft 171 guillemotleft 172 guilsinglleft 173 guilsinglright
		174 fi 175 fl 177 endash 178 dagger 179 daggerdbl 180 periodcentered 182 paragraph 183 bullet
		184 quotesinglbase 185 quotedblbase 186 quotedblright 187 guillemotright 188 ellipsis 189 perthousand
		191 questiondown 193 grave 194 acute 195 circumflex 196 tilde 197 macron 198 breve 199 dotaccent
		200 dieresis 202 ring 203 cedilla 205 hungarumlaut 206 ogonek 207 caron 208 emdash 225 AE
		227 ordfeminine 232 Lslash 233 Oslash 234 OE 235 ordmasculine 241 ae 245 dotlessi 248 lslash
		249 oslash 250 oe 251 germandbls`)
	for i := 0; i+1 < len(upper); i += 2 {
		code, _ := strconv.Atoi(upper[i])
		t[code] = upper[i+1]
	}
	return t
}()

// cffStandardStrings are the CFF standard strings 0 to 228 (the ISOAdobe
// charset) and 379 to 390; the expert strings in between are not known.
var cffStandardStrings = func() map[int]string {
	iso := strings.Fields(`.notdef space exclam quotedbl numbersign dollar percent ampersand quoteright
		parenleft parenright asterisk plus comma hyphen period slash zero one two three four five six seven
		eight nine colon semicolon less equal greater question at A B C D E F G H I J K L M N O P Q R S T U V W
		X Y Z bracketleft backslash bracketright asciicircum underscore quoteleft a b c d e f g h i j k l m n o
		p q r s t u v w x y z braceleft bar braceright asciitilde exclamdown cent sterling fraction yen florin
		section currency quotesingle quotedblleft guillemotleft guilsinglleft guilsinglright fi fl endash
		dagger daggerdbl periodcentered paragraph bullet quotesinglbase quotedblbase quotedblright
		guillemotright ellipsis perthousand questiondown grave acute circumflex tilde macron breve dotaccent
		dieresis ring cedilla hungarumlaut ogonek caron emdash AE ordfeminine Lslash Oslash OE ordmasculine ae
		dotlessi lslash oslash oe germandbls onesuperior logicalnot mu trademark Eth onehalf plusminus Thorn
		onequarter divide brokenbar degree thorn threequarters twosuperior registered minus eth multiply
		threesuperior copyright Aacute Acircumflex Adieresis Agrave Aring Atilde Ccedilla Eacute Ecircumflex
		Edieresis Egrave Iacute Icircumflex Idieresis Igrave Ntilde Oacute Ocircumflex Odieresis Ograve Otilde
		Scaron Uacute Ucircumflex Udieresis Ugrave Yacute Ydieresis Zcaron aacute acircumflex adieresis agrave
		aring atilde ccedilla eacute ecircumflex edieresis egrave iacute icircumflex idieresis igrave ntilde
		oacute ocircumflex odieresis ograve otilde scaron uacute ucircumflex udieresis ugrave yacute ydieresis
		zcaron`)
	m := map[int]string{}
	for i, n := range iso {
		m[i] = n
	}
	for i, n := range strings.Fields("001.000 001.001 001.002 001.003 Black Bold Book Light Medium Regular Roman Semibold") {
		m[379+i] = n
	}
	return m
}()
