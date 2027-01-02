package dev

import (
	"bytes"
	"strings"
	"testing"
)

// A bad flag fails before RunE runs, so cobra has to print it.
func TestCheckPrintsFlagErrors(t *testing.T) {
	// DevCmd is shared, so reset it even if Execute panics.
	t.Cleanup(func() {
		DevCmd.SetOut(nil)
		DevCmd.SetErr(nil)
		DevCmd.SetArgs(nil)
	})
	for _, args := range [][]string{{"check", "--bogus"}, {"check", "--only"}} {
		var out bytes.Buffer
		DevCmd.SetOut(&out)
		DevCmd.SetErr(&out)
		DevCmd.SetArgs(args)
		err := DevCmd.Execute()
		if err == nil {
			t.Fatalf("%v: expected an error", args)
		}
		if !strings.Contains(out.String(), err.Error()) {
			t.Errorf("%v: error %q was not printed, output %q", args, err, out.String())
		}
	}
}
