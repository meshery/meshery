package adapter

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestAdapterSubcommandsArgs(t *testing.T) {
	cmds := map[string]*cobra.Command{
		"deploy":   deployCmd,
		"remove":   removeCmd,
		"validate": validateCmd,
	}
	for name, cmd := range cmds {
		t.Run(name+"/valid zero args", func(t *testing.T) {
			if err := cmd.Args(cmd, []string{}); err != nil {
				t.Fatalf("expected no error, got %v", err)
			}
		})
		t.Run(name+"/valid one arg", func(t *testing.T) {
			if err := cmd.Args(cmd, []string{"linkerd"}); err != nil {
				t.Fatalf("expected no error, got %v", err)
			}
		})
		t.Run(name+"/rejects extra args", func(t *testing.T) {
			err := cmd.Args(cmd, []string{"linkerd", "istio"})
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			if !strings.Contains(err.Error(), "accepts at most 1 arg") {
				t.Fatalf("unexpected error message: %v", err)
			}
		})
	}
}