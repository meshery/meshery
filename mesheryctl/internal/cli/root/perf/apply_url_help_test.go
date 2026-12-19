package perf

import (
	"strings"
	"testing"
)

// A new profile can take its URL from the --file configuration, so the
// --url help must not say the flag itself is always required.
func TestApplyURLHelpMentionsFile(t *testing.T) {
	usage := applyCmd.Flags().Lookup("url").Usage
	if !strings.Contains(usage, "--file") {
		t.Fatalf("--url help does not mention --file: %q", usage)
	}
}
