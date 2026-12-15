package webexec

import "testing"

// TestNO_SANDBOXSemantics pins the CODVIAN_WEBEXEC_NO_SANDBOX boolean
// grammar: "1", "true", "yes", "on" opt the capture-only headless driver
// into --no-sandbox (case-insensitive, trimmed); anything else leaves the
// sandbox on. The driver is capture-only and never touches live providers,
// so the trade-off is the operator's explicit opt-in, not a silent escape.
func TestNO_SANDBOXSemantics(t *testing.T) {
	cases := []struct {
		v    string
		want bool
	}{
		{"1", true},
		{"true", true},
		{"TRUE", true},
		{"  TRUE  ", true},
		{"yes", true},
		{"Yes", true},
		{"on", true},
		{"ON", true},
		{"0", false},
		{"false", false},
		{"off", false},
		{"no", false},
		{"", false},
		{"   ", false},
		{"maybe", false},
		{"1extra", false},
		{"truex", false},
	}
	for _, tc := range cases {
		if got := noSandboxEnabled(tc.v); got != tc.want {
			t.Errorf("noSandboxEnabled(%q) = %v, want %v", tc.v, got, tc.want)
		}
	}
}
