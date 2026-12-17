package root

import (
	"bytes"
	"strings"
	"testing"
)

func TestCompletionArgs(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		wantErr string
	}{
		{"no args", nil, "shell type not provided"},
		{"one valid arg", []string{"bash"}, ""},
		{"two args", []string{"bash", "fish"}, "too many arguments"},
		{"three args", []string{"bash", "zsh", "fish"}, "too many arguments"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := completionCmd.Args(completionCmd, tt.args)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("expected error containing %q, got %v", tt.wantErr, err)
			}
		})
	}
}

// TestCompletionWritesToCommandOutput checks that every generator honours
// cmd.SetOut instead of writing to the process stdout. The oracle is the
// shell-specific marker each cobra generator emits in its script.
func TestCompletionWritesToCommandOutput(t *testing.T) {
	tests := []struct {
		shell  string
		marker string
	}{
		{"bash", "bash completion"},
		{"zsh", "#compdef"},
		{"fish", "fish completion"},
	}
	for _, tt := range tests {
		t.Run(tt.shell, func(t *testing.T) {
			var out bytes.Buffer
			completionCmd.SetOut(&out)
			t.Cleanup(func() { completionCmd.SetOut(nil) })
			if err := completionCmd.RunE(completionCmd, []string{tt.shell}); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !strings.Contains(out.String(), tt.marker) {
				t.Fatalf("expected %s script containing %q in the command output writer, got %d bytes", tt.shell, tt.marker, out.Len())
			}
		})
	}
}

func TestCompletionWritesToConfiguredWriter(t *testing.T) {
	for _, shell := range []string{"bash", "zsh", "fish"} {
		t.Run(shell, func(t *testing.T) {
			var out strings.Builder
			completionCmd.SetOut(&out)
			t.Cleanup(func() { completionCmd.SetOut(nil) })
			if err := completionCmd.RunE(completionCmd, []string{shell}); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !strings.Contains(out.String(), "mesheryctl") {
				t.Fatalf("expected %s completion script on the configured writer, got %d bytes", shell, out.Len())
			}
		})
	}
}
