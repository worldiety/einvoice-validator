package xsd

import (
	"strings"
	"testing"
)

type nsMap map[string]string

func (m nsMap) LookupNamespace(prefix string) (string, bool) {
	if prefix == "xml" {
		return "http://www.w3.org/XML/1998/namespace", true
	}
	uri, ok := m[prefix]
	if !ok && prefix == "" {
		return "", true
	}
	return uri, ok
}

var testNS = nsMap{"p": "urn:p", "": "urn:default"}

func TestBuiltinLexical(t *testing.T) {
	cases := map[string]struct{ valid, invalid []string }{
		"string":             {[]string{"", " a\tb\n", "<&>"}, nil},
		"normalizedString":   {[]string{"a\tb", ""}, nil},
		"token":              {[]string{" a  b ", ""}, nil},
		"language":           {[]string{"de", "de-DE", "x-klingon", " en "}, []string{"", "de_DE", "123", "abcdefghi", "de--x", "de-"}},
		"NMTOKEN":            {[]string{"a", "-1.x", "a:b", " a "}, []string{"", "a b", "a@"}},
		"NMTOKENS":           {[]string{"a b", " a "}, []string{"", " ", "a @"}},
		"Name":               {[]string{"a", "_a", ":a", "a:b", "é1"}, []string{"", "1a", "-a", "a b"}},
		"NCName":             {[]string{"a", "_a.b-c", "ü"}, []string{"a:b", ":a", "1"}},
		"ID":                 {[]string{"x1"}, []string{"1x", "a:b"}},
		"IDREFS":             {[]string{"a b"}, []string{"", "a 1"}},
		"ENTITY":             {nil, []string{"logo"}},
		"QName":              {[]string{"a", "p:a", " p:a "}, []string{"q:a", "p:", ":a", "p:a:b", "1a"}},
		"boolean":            {[]string{"true", "false", "1", "0", " true "}, []string{"TRUE", "yes", "", "2"}},
		"decimal":            {[]string{"0", "-0", "+1", "1.", ".1", "-1.50", "0001234567890123456789012345678901234567890"}, []string{"", ".", "-", "+-1", "1e2", "1,5", "1 2", "INF"}},
		"integer":            {[]string{"0", "-0", "+12", "0012"}, []string{"1.", "1.0", "", "a"}},
		"nonPositiveInteger": {[]string{"0", "-0", "-5"}, []string{"1"}},
		"negativeInteger":    {[]string{"-1"}, []string{"0", "-0", "1"}},
		"long":               {[]string{"-9223372036854775808", "9223372036854775807"}, []string{"9223372036854775808", "-9223372036854775809"}},
		"int":                {[]string{"2147483647", "-2147483648"}, []string{"2147483648"}},
		"short":              {[]string{"-32768", "32767"}, []string{"32768"}},
		"byte":               {[]string{"-128", "127", "+000127"}, []string{"128", "-129"}},
		"nonNegativeInteger": {[]string{"0", "-0", "+7"}, []string{"-1"}},
		"unsignedLong":       {[]string{"18446744073709551615", "+1"}, []string{"18446744073709551616", "-1"}},
		"unsignedInt":        {[]string{"4294967295"}, []string{"4294967296"}},
		"unsignedShort":      {[]string{"65535"}, []string{"65536"}},
		"unsignedByte":       {[]string{"255", "-0"}, []string{"256"}},
		"positiveInteger":    {[]string{"1", "+1"}, []string{"0", "-1"}},
		"float":              {[]string{"1", "-1.5E3", "1e-2", ".5E+1", "INF", "-INF", "NaN", "1E40", " 1 "}, []string{"+INF", "inf", "nan", "1E", "E1", "1E2.5", "0x1p3", ""}},
		"double":             {[]string{"1e308", "-0", "4.9E-324"}, []string{"1.e", "--1"}},
		"duration":           {[]string{"P1Y", "P1M", "P1D", "PT1H", "PT1M", "PT1S", "PT1.5S", "-P1Y2M3DT4H5M6.7S", "P0D", " P1D ", "PT0.000S"}, []string{"P", "PT", "P1DT", "P1S", "P-1D", "P1.5D", "P1Y1Y", "P1D1Y", "1D", "P1H", "PT1D", "-P", "PT1.S"}},
		"dateTime":           {[]string{"2024-02-29T23:59:59", "2024-01-01T00:00:00.5Z", "2024-01-01T24:00:00", "-0044-03-15T12:00:00+14:00", "12024-01-01T00:00:00-14:00"}, []string{"2023-02-29T00:00:00", "2024-01-01", "2024-01-01T24:00:01", "2024-01-01T00:00", "2024-01-01T00:00:00+14:01", "2024-01-01T00:00:00+0100", "2024-01-01t00:00:00", "0000-01-01T00:00:00", "02024-01-01T00:00:00", "2024-1-01T00:00:00", "2024-01-01T00:00:00.", "2024-01-01T00:00:00 Z"}},
		"time":               {[]string{"00:00:00", "23:59:59.999", "24:00:00", "12:00:00Z", "12:00:00-05:30"}, []string{"24:00:00.1", "12:60:00", "12:00:60", "12:00", "1:00:00"}},
		"date":               {[]string{"2000-02-29", "1900-02-28", "2024-12-31Z", "-0001-01-01"}, []string{"1900-02-29", "2024-04-31", "2024-13-01", "2024-00-01", "2024-01-00", "24-01-01", "2024-01-01T00:00:00"}},
		"gYearMonth":         {[]string{"2024-02", "-0001-12Z"}, []string{"2024-13", "2024"}},
		"gYear":              {[]string{"2024", "-2024", "20240"}, []string{"24", "0000", "02024"}},
		"gMonthDay":          {[]string{"--02-29", "--12-31Z"}, []string{"--02-30", "--04-31", "--13-01", "-02-01"}},
		"gDay":               {[]string{"---01", "---31+01:00"}, []string{"---32", "---00", "--01"}},
		"gMonth":             {[]string{"--01", "--12Z"}, []string{"--13", "--12--", "-12"}},
		"hexBinary":          {[]string{"", "0aFF", " CAFE "}, []string{"abc", "0g", "0x00"}},
		"base64Binary":       {[]string{"", "QUJD", "QUJDRA==", "QUJD RA ==", "QUJDREU=", " QU JD "}, []string{"QUJD!", "QQ=", "QR==", "QUJDRE==", "Q===", "QUJD====", "QU=D", "-_-_"}},
		"anyURI":             {[]string{"", "http://example.com/a?b=c#d", "urn:isbn:1", "../a b/ü", "#frag", "mailto:a@b", "http://[::1]/", "http://[2001:db8::1.2.3.4]:80/", "file:///etc", "http://host:port/", "a:b[c", "http://h/a?x[1]=2", "http://h:/"}, []string{"%zz", "%2", "a#b#c", "##", ":a", "http:", "?q", "http://[::1/", "http://[fe80::1%25en0]/", "http://h/a[1]", "1a:b"}},
		"anySimpleType":      {[]string{"", " anything "}, nil},
	}
	for name, c := range cases {
		typ := builtinSimple[name]
		if typ == nil {
			t.Fatalf("no built-in %s", name)
		}
		for _, s := range c.valid {
			if _, err := typ.validate(s, testNS); err != nil {
				t.Errorf("%s: %q rejected: %s", name, s, err.msg)
			}
		}
		for _, s := range c.invalid {
			if _, err := typ.validate(s, testNS); err == nil {
				t.Errorf("%s: %q accepted", name, s)
			}
		}
	}
}

func mustValue(t *testing.T, typ, s string) value {
	t.Helper()
	v, err := builtinSimple[typ].validate(s, testNS)
	if err != nil {
		t.Fatalf("%s %q: %s", typ, s, err.msg)
	}
	return v
}

func TestValueOrder(t *testing.T) {
	// c is the expected order: -1, 0, 1, or 2 for indeterminate
	cases := []struct {
		typ, a, b string
		c         int
	}{
		{"decimal", "1.0", "1", 0},
		{"decimal", "-0.5", "0", -1},
		{"decimal", "10", "9.999999999999999999999999", 1},
		{"decimal", "-10", "-9", -1},
		{"decimal", "0.10", ".1", 0},
		{"float", "1", "1.0E0", 0},
		{"float", "-INF", "-1E30", -1},
		{"float", "NaN", "1", 2},
		{"double", "0", "-0", 0},
		{"dateTime", "2024-01-01T00:00:00Z", "2024-01-01T01:00:00+01:00", 0},
		{"dateTime", "2023-12-31T24:00:00Z", "2024-01-01T00:00:00Z", 0},
		{"dateTime", "2024-01-01T00:00:00.5Z", "2024-01-01T00:00:00.25Z", 1},
		{"dateTime", "2024-01-01T00:00:00", "2024-01-01T00:00:00Z", 2},
		{"dateTime", "2024-01-01T00:00:00", "2024-01-02T00:00:00Z", -1},
		{"dateTime", "2024-01-02T00:00:00Z", "2024-01-01T00:00:00", 1},
		{"dateTime", "-0001-01-01T00:00:00Z", "0001-01-01T00:00:00Z", -1},
		{"date", "2000-01-01", "2000-01-01Z", 2},
		{"date", "2000-01-02Z", "2000-01-01", 1},
		{"date", "2000-01-03Z", "2000-01-01", 1},
		{"time", "24:00:00", "00:00:00", 0},
		{"time", "12:00:00+01:00", "11:00:00Z", 0},
		{"gYear", "2024", "2025", -1},
		{"duration", "P1Y", "P12M", 0},
		{"duration", "PT1H", "PT60M", 0},
		{"duration", "P1D", "PT24H", 0},
		{"duration", "P1M", "P30D", 2},
		{"duration", "P1M", "P27D", 1},
		{"duration", "P1M", "P32D", -1},
		{"duration", "P1Y", "P365D", 2},
		{"duration", "P1Y", "P364D", 1},
		{"duration", "-P1D", "P0D", -1},
		{"duration", "-PT0.5S", "-PT1S", 1},
		{"duration", "PT0.5S", "PT1S", -1},
	}
	for _, c := range cases {
		a, b := mustValue(t, c.typ, c.a), mustValue(t, c.typ, c.b)
		got, ok := a.compare(b)
		if !ok {
			got = 2
		}
		if got != c.c {
			t.Errorf("%s: compare(%s, %s) = %d, want %d", c.typ, c.a, c.b, got, c.c)
		}
		if eq := a.equal(b); eq != (c.c == 0) {
			t.Errorf("%s: equal(%s, %s) = %v", c.typ, c.a, c.b, eq)
		}
	}
	// equality of other primitives
	for _, c := range []struct {
		typ, a, b string
		eq        bool
	}{
		{"boolean", "1", "true", true},
		{"hexBinary", "cafe", "CAFE", true},
		{"base64Binary", "QU JD", "QUJD", true},
		{"QName", "p:a", "a", false},
		{"QName", "p:a", " p:a", true},
		{"float", "NaN", "NaN", true},
		{"NMTOKENS", "a  b", "a b", true},
		{"anyURI", "a", "a ", true},
		{"anyURI", "a", "b", false},
		{"string", "a", "a ", false},
		{"token", "a", "a ", true},
	} {
		if got := mustValue(t, c.typ, c.a).equal(mustValue(t, c.typ, c.b)); got != c.eq {
			t.Errorf("%s: equal(%q, %q) = %v", c.typ, c.a, c.b, got)
		}
	}
	// values of different primitives are never equal
	if mustValue(t, "string", "1").equal(mustValue(t, "decimal", "1")) {
		t.Error("string 1 equals decimal 1")
	}
}

func TestDecimalDigits(t *testing.T) {
	for _, c := range []struct {
		s           string
		total, frac int
	}{
		{"0", 0, 0}, {"0.00", 0, 0}, {"123.450", 5, 2}, {"0.05", 2, 2}, {"100", 3, 0}, {"-007.10", 2, 1},
	} {
		d, ok := parseDecimal(c.s)
		if !ok || d.totalDigits() != c.total || d.fractionDigits() != c.frac {
			t.Errorf("%s: %v total %d frac %d", c.s, ok, d.totalDigits(), d.fractionDigits())
		}
	}
	if d, _ := parseDecimal("-0.0"); d.String() != "0" {
		t.Errorf("-0.0 is %s", d)
	}
}

func TestLengthCountsCharacters(t *testing.T) {
	for s, n := range map[string]int{"abc": 3, "äöü": 3, "a😀b": 3, "": 0} {
		if got := mustValue(t, "string", s).length(); got != n {
			t.Errorf("length(%q) = %d", s, got)
		}
	}
	if got := mustValue(t, "base64Binary", "QUJDRA==").length(); got != 4 {
		t.Errorf("base64 length %d", got)
	}
	if got := mustValue(t, "hexBinary", "00ff").length(); got != 2 {
		t.Errorf("hex length %d", got)
	}
}

func TestWhitespace(t *testing.T) {
	for in, want := range map[string]string{
		"": "", " ": "", "a": "a", " a ": "a", "a  b": "a b", "\ta\r\nb\n": "a b", "a b": "a b",
	} {
		if got := collapse(in); got != want {
			t.Errorf("collapse(%q) = %q", in, got)
		}
	}
	if got := normalizeSpace("a\tb\nc", wsReplace); got != "a b c" {
		t.Errorf("replace: %q", got)
	}
}

func TestErrorMessages(t *testing.T) {
	_, err := builtinSimple["date"].validate("2024-13-01", nil)
	if err == nil || err.rule != "cvc-datatype-valid.1.2.1" || !strings.Contains(err.msg, "'2024-13-01' is not a valid value of the atomic type 'xs:date'") {
		t.Errorf("date: %+v", err)
	}
	_, err = builtinSimple["NMTOKENS"].validate("a @", nil)
	if err == nil || err.rule != "cvc-datatype-valid.1.2.2" || !strings.Contains(err.msg, "list type 'xs:NMTOKENS'") {
		t.Errorf("NMTOKENS: %+v", err)
	}
	_, err = builtinSimple["byte"].validate("200", nil)
	if err == nil || err.rule != "cvc-maxInclusive-valid" {
		t.Errorf("byte: %+v", err)
	}
}
