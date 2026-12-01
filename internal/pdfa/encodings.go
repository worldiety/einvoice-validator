package pdfa

import "strings"

// Glyph names of the simple font encodings WinAnsiEncoding and
// MacRomanEncoding (ISO 32000-1, Annex D) and the Unicode values of these
// names from the Adobe Glyph List. Only this subset of the Adobe Glyph
// List is known to the checks.

var asciiNames = strings.Fields(`space exclam quotedbl numbersign dollar percent ampersand quotesingle
	parenleft parenright asterisk plus comma hyphen period slash zero one two three four five six seven
	eight nine colon semicolon less equal greater question at A B C D E F G H I J K L M N O P Q R S T U V
	W X Y Z bracketleft backslash bracketright asciicircum underscore grave a b c d e f g h i j k l m n o
	p q r s t u v w x y z braceleft bar braceright asciitilde`)

var latin1Names = strings.Fields(`space exclamdown cent sterling currency yen brokenbar section dieresis
	copyright ordfeminine guillemotleft logicalnot hyphen registered macron degree plusminus twosuperior
	threesuperior acute mu paragraph periodcentered cedilla onesuperior ordmasculine guillemotright
	onequarter onehalf threequarters questiondown Agrave Aacute Acircumflex Atilde Adieresis Aring AE
	Ccedilla Egrave Eacute Ecircumflex Edieresis Igrave Iacute Icircumflex Idieresis Eth Ntilde Ograve
	Oacute Ocircumflex Otilde Odieresis multiply Oslash Ugrave Uacute Ucircumflex Udieresis Yacute Thorn
	germandbls agrave aacute acircumflex atilde adieresis aring ae ccedilla egrave eacute ecircumflex
	edieresis igrave iacute icircumflex idieresis eth ntilde ograve oacute ocircumflex otilde odieresis
	divide oslash ugrave uacute ucircumflex udieresis yacute thorn ydieresis`)

var win128Names = strings.Fields(`Euro bullet quotesinglbase florin quotedblbase ellipsis dagger daggerdbl
	circumflex perthousand Scaron guilsinglleft OE bullet Zcaron bullet bullet quoteleft quoteright
	quotedblleft quotedblright bullet endash emdash tilde trademark scaron guilsinglright oe bullet zcaron
	Ydieresis`)

var win128Runes = []rune{0x20AC, 0x2022, 0x201A, 0x0192, 0x201E, 0x2026, 0x2020, 0x2021, 0x02C6, 0x2030,
	0x0160, 0x2039, 0x0152, 0x2022, 0x017D, 0x2022, 0x2022, 0x2018, 0x2019, 0x201C, 0x201D, 0x2022, 0x2013,
	0x2014, 0x02DC, 0x2122, 0x0161, 0x203A, 0x0153, 0x2022, 0x017E, 0x0178}

var mac128Names = strings.Fields(`Adieresis Aring Ccedilla Eacute Ntilde Odieresis Udieresis aacute agrave
	acircumflex adieresis atilde aring ccedilla eacute egrave ecircumflex edieresis iacute igrave icircumflex
	idieresis ntilde oacute ograve ocircumflex odieresis otilde uacute ugrave ucircumflex udieresis dagger
	degree cent sterling section bullet paragraph germandbls registered copyright trademark acute dieresis
	notequal AE Oslash infinity plusminus lessequal greaterequal yen mu partialdiff summation product pi
	integral ordfeminine ordmasculine Omega ae oslash questiondown exclamdown logicalnot radical florin
	approxequal Delta guillemotleft guillemotright ellipsis space Agrave Atilde Otilde OE oe endash emdash
	quotedblleft quotedblright quoteleft quoteright divide lozenge ydieresis Ydieresis fraction currency
	guilsinglleft guilsinglright fi fl daggerdbl periodcentered quotesinglbase quotedblbase perthousand
	Acircumflex Ecircumflex Aacute Edieresis Egrave Iacute Icircumflex Idieresis Igrave Oacute Ocircumflex
	apple Ograve Uacute Ucircumflex Ugrave dotlessi circumflex tilde macron breve dotaccent ring cedilla
	hungarumlaut ogonek caron`)

// runes of names that occur only in MacRomanEncoding
var macOnlyRunes = map[string]rune{
	"notequal": 0x2260, "infinity": 0x221E, "lessequal": 0x2264, "greaterequal": 0x2265, "partialdiff": 0x2202,
	"summation": 0x2211, "product": 0x220F, "pi": 0x03C0, "integral": 0x222B, "Omega": 0x2126, "radical": 0x221A,
	"approxequal": 0x2248, "Delta": 0x2206, "lozenge": 0x25CA, "fraction": 0x2044, "fi": 0xFB01, "fl": 0xFB02,
	"apple": 0xF8FF, "dotlessi": 0x0131, "breve": 0x02D8, "dotaccent": 0x02D9, "ring": 0x02DA,
	"hungarumlaut": 0x02DD, "ogonek": 0x02DB, "caron": 0x02C7, "circumflex": 0x02C6, "tilde": 0x02DC,
}

var (
	winAnsiNames  [256]string
	macRomanNames [256]string
	glyphRunes    = map[string]rune{}
)

func init() {
	for i, n := range asciiNames {
		winAnsiNames[32+i] = n
		macRomanNames[32+i] = n
		glyphRunes[n] = rune(32 + i)
	}
	winAnsiNames[127] = "bullet"
	for i, n := range win128Names {
		winAnsiNames[128+i] = n
		if _, ok := glyphRunes[n]; !ok {
			glyphRunes[n] = win128Runes[i]
		}
	}
	for i, n := range latin1Names {
		winAnsiNames[160+i] = n
		if _, ok := glyphRunes[n]; !ok {
			glyphRunes[n] = rune(160 + i)
		}
	}
	for i, n := range mac128Names {
		macRomanNames[128+i] = n
	}
	for n, r := range macOnlyRunes {
		if _, ok := glyphRunes[n]; !ok {
			glyphRunes[n] = r
		}
	}
	glyphRunes["nbspace"] = 0xA0
	glyphRunes["sfthyphen"] = 0xAD
	glyphRunes["middot"] = 0xB7
	glyphRunes["Lslash"] = 0x0141
	glyphRunes["lslash"] = 0x0142
	glyphRunes["minus"] = 0x2212
	glyphRunes["Ydieresis"] = 0x0178
}
