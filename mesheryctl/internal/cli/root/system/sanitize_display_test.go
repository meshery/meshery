package system

import (
	"strings"
	"testing"
)

func TestSanitizeForDisplayStripsFormatRunes(t *testing.T) {
	in := "safe\u202Eevil\u2066x\u2069\u200Btext" // RLO, LRI, PDI, ZWSP
	out := sanitizeForDisplay(in)
	if out != "safeevilxtext" {
		t.Errorf("sanitizeForDisplay output = %q, want %q", out, "safeevilxtext")
	}
	for _, bad := range []rune{0x202E, 0x2066, 0x2069, 0x200B} {
		if strings.ContainsRune(out, bad) {
			t.Errorf("sanitizeForDisplay left %U in output: %q", bad, out)
		}
	}
}

func TestUnexpectedBodyRedactsBeforeDisplay(t *testing.T) {
	const password = "pass\u200Bword"
	for _, tc := range []struct{ body, secret, want string }{
		{`{"error":"invalid pass\u200Bword"}`, password, "invalid [redacted]"},
		{`{"error":"invalid pass\u200Bword"}`, "password", "invalid [redacted]"},
		{`{"error":"invalid pass\u202Eword"}`, password, "invalid [redacted]"},
		{`{"detail":"invalid ` + password + `"}`, password, "unexpected JSON body omitted"},
		{`{"detail":"invalid pass\u200Bword"}`, password, "unexpected JSON body omitted"},
		{`{"error":"` + strings.Repeat("x", 196) + password + `"}`, "password", strings.Repeat("x", 196) + "[red..."},
	} {
		if got := describeUnexpectedBody([]byte(tc.body), "application/json", tc.secret); got != tc.want {
			t.Errorf("unexpected response detail = %q, want %q", got, tc.want)
		}
	}
}

func TestSignupRedactsVerifierAndCodeAfterFiltering(t *testing.T) {
	got := redactSignupSecrets("veri\u2066fier rejected 123\n456", "verifier", "123456")
	if got != "[redacted] rejected [redacted]" {
		t.Errorf("signup refusal = %q", got)
	}
}
