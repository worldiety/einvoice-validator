package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

const valid = "../../testdata/xrechnung-testsuite/instances/standard/01.01a-INVOICE_uncefact.xml"

func TestRun(t *testing.T) {
	cases := []struct {
		name   string
		args   []string
		stdin  string
		status int
		out    string
	}{
		{"valid", []string{valid}, "", 0, "valid [XML, UN/CEFACT CII, XRECHNUNG, EN16931 XRechnung (CII)]"},
		{"invalid from stdin", []string{"-"}, "<x/>", 1, "-: invalid"},
		{"missing file", []string{"does-not-exist.xml"}, "", 2, ""},
		{"no args", nil, "", 2, ""},
		{"bad format", []string{"-format", "yaml", valid}, "", 2, ""},
		{"min severity filters", []string{"-min-severity", "error", valid}, "", 0, "valid"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			status := run(c.args, strings.NewReader(c.stdin), &stdout, &stderr)
			if status != c.status {
				t.Errorf("status %d, want %d; stderr %s", status, c.status, stderr.String())
			}
			if !strings.Contains(stdout.String(), c.out) {
				t.Errorf("output %q does not contain %q", stdout.String(), c.out)
			}
			if c.name == "min severity filters" && strings.Contains(stdout.String(), "information") {
				t.Errorf("information printed: %s", stdout.String())
			}
		})
	}
}

func TestRunJSON(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if status := run([]string{"-format", "json", valid}, nil, &stdout, &stderr); status != 0 {
		t.Fatalf("status %d: %s", status, stderr.String())
	}
	var reports []jsonReport
	if err := json.Unmarshal(stdout.Bytes(), &reports); err != nil {
		t.Fatal(err)
	}
	if len(reports) != 1 || !reports[0].Valid || reports[0].RuleSet != "EN16931 XRechnung (CII)" {
		t.Fatalf("unexpected report %+v", reports)
	}
}
