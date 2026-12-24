package design

import (
	"strings"
	"testing"
)

func TestExportArgs(t *testing.T) {
	for _, args := range [][]string{[]string{}, []string{""}, []string{" "}} {
		err := exportCmd.Args(exportCmd, args)
		if err == nil || !strings.Contains(err.Error(), "Usage: mesheryctl design export [design-name | ID]") {
			t.Fatalf("args %v: expected usage error, got %v", args, err)
		}
	}

	for _, args := range [][]string{{"one"}, {"My", "Cool", "Design"}} {
		if err := exportCmd.Args(exportCmd, args); err != nil {
			t.Fatalf("args %v: unexpected error %v", args, err)
		}
	}
}
