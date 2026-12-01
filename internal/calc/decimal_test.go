package calc

import "testing"

func mustDec(t *testing.T, s string) dec {
	t.Helper()
	d, ok := parseDec(s)
	if !ok {
		t.Fatalf("parseDec(%q) failed", s)
	}
	return d
}

func TestParseDec(t *testing.T) {
	for in, want := range map[string]string{
		"0": "0", "12": "12", "-1.50": "-1.50", "+3.0": "3.0", ".5": "0.5", "5.": "5",
		"1E+3": "1000", "1.5e2": "150", "25E-3": "0.025", "-0.00": "0.00",
	} {
		if got := mustDec(t, in).String(); got != want {
			t.Errorf("parseDec(%q) = %s, want %s", in, got, want)
		}
	}
	for _, in := range []string{"", "-", ".", "1..2", "1.2.3", "1,5", " 1", "1e", "1e1234567", "0x10", "1e-2000"} {
		if _, ok := parseDec(in); ok {
			t.Errorf("parseDec(%q) succeeded", in)
		}
	}
}

func TestDecArithmetic(t *testing.T) {
	d := func(s string) dec { return mustDec(t, s) }
	for _, c := range []struct{ got, want string }{
		{d("1.005").setScale(2).String(), "1.01"},
		{d("-1.005").setScale(2).String(), "-1.01"},
		{d("1.0049").setScale(2).String(), "1.00"},
		{d("2").setScale(4).String(), "2.0000"},
		{d("0.004").setScale(2).String(), "0.00"},
		{d("10").div(d("3"), 18).String(), "3.333333333333333333"},
		{d("-2").div(d("3"), 2).String(), "-0.67"},
		{d("1").div(d("0.5"), 1).String(), "2.0"},
		{d("1.10").add(d("2.205")).String(), "3.305"},
		{d("1.10").sub(d("2.205")).String(), "-1.105"},
		{d("1.5").mul(d("-0.25")).String(), "-0.375"},
		{d("19").percent().String(), "0.19"},
		{d("7.5").percent().String(), "0.075"},
		{decOne.setScale(4).String(), "1.0000"},
	} {
		if c.got != c.want {
			t.Errorf("got %s, want %s", c.got, c.want)
		}
	}
	if d("1.10").cmp(d("1.1")) != 0 || d("-1").cmp(d("0.5")) >= 0 {
		t.Error("cmp")
	}
}
