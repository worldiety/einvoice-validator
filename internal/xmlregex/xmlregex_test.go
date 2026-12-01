package xmlregex

import "testing"

func TestXSD(t *testing.T) {
	cases := []struct {
		pattern, input string
		match          bool
	}{
		{`[0-9]{8}`, "20240101", true},
		{`[0-9]{8}`, "2024010", false},
		{`[0-9]{8}`, "x20240101", false},
		{`\d+`, "١٢٣", true},
		{`\w+`, "Grüße", true},
		{`\w`, "-", false},
		{`[a-z-[aeiou]]+`, "bcd", true},
		{`[a-z-[aeiou]]+`, "bad", false},
		{`[^\s]+`, "ab", true},
		{`a$b`, "a$b", true}, // $ is a normal character in XSD
		{`.+`, "a\nb", false},
		{`\i\c*`, "ram:ID", true},
		{`\p{Lu}\P{Lu}`, "Ab", true},
		{`\p{IsBasicLatin}+`, "abc", true},
		{`[\-+]?[0-9]+`, "-12", true},
	}
	for _, c := range cases {
		re, err := CompileXSD(c.pattern)
		if err != nil {
			t.Errorf("%s: %v", c.pattern, err)
			continue
		}
		if got := re.MatchString(c.input); got != c.match {
			t.Errorf("%s ~ %q = %v, want %v", c.pattern, c.input, got, c.match)
		}
	}
}

func TestXPath(t *testing.T) {
	cases := []struct {
		pattern, flags, input string
		match                 bool
	}{
		{`^[A-Z]{2}[0-9]{2}[a-zA-Z0-9]{0,30}$`, "", "DE02120300000000202051", true},
		{`^[^@\s]+@([^@.\s]+\.)+[^@.\s]+$`, "", "a@b.de", true},
		{`^[^@\s]+@([^@.\s]+\.)+[^@.\s]+$`, "", "a@b", false},
		{`(^|\r?\n)#(SKONTO)#TAGE=([0-9]+#PROZENT=[0-9]+\.[0-9]{2})(#BASISBETRAG=-?[0-9]+\.[0-9]{2})?#$`, "", "#SKONTO#TAGE=14#PROZENT=2.00#", true},
		{`abc`, "i", "xABCx", true},
		{`a b c`, "x", "abc", true},
		{`^a.b$`, "s", "a\nb", true},
		{`^a.b$`, "", "a\nb", false},
		{`.*([0-9].*){3,}.*`, "", "+49 123", true},
	}
	for _, c := range cases {
		re, err := CompileXPath(c.pattern, c.flags)
		if err != nil {
			t.Errorf("%s: %v", c.pattern, err)
			continue
		}
		if got := re.MatchString(c.input); got != c.match {
			t.Errorf("%s ~ %q = %v, want %v", c.pattern, c.input, got, c.match)
		}
	}
	for _, bad := range []string{`(a`, `a)`, `\1`, `[a`, `a{2,1}`, `*a`} {
		if _, err := CompileXPath(bad, ""); err == nil {
			t.Errorf("%s: expected error", bad)
		}
	}
}
