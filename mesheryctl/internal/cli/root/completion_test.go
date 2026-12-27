package root

import (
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
