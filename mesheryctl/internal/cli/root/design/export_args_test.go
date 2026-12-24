package design

import (
	"strings"
	"testing"
)

func TestExportArgs(t *testing.T) {
	err := exportCmd.Args(exportCmd, []string{})
	if err == nil || !strings.Contains(err.Error(), "Usage: mesheryctl design export [design-name | ID]") {
		t.Fatalf("expected usage error, got %v", err)
	}

	for _, args := range [][]string{{"one"}, {"My", "Cool", "Design"}} {
		if err := exportCmd.Args(exportCmd, args); err != nil {
			t.Fatalf("args %v: unexpected error %v", args, err)
		}
	}
}
