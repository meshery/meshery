package perf

import (
	"strings"
	"testing"
)

// A new profile can take its URL from the --file configuration, so the
// --url help must not say the flag itself is always required.
func TestApplyURLHelpMentionsFile(t *testing.T) {
	flag := applyCmd.Flags().Lookup("url")
	if flag == nil {
		t.Fatal("--url flag is not registered")
	}
	if !strings.Contains(flag.Usage, "--file") {
		t.Fatalf("--url help does not mention --file: %q", flag.Usage)
	}
}
