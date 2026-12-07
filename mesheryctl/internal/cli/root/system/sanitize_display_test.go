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
