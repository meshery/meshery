package root

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/viper"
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
	// Each case asserts the first and the last line cobra emits for that
	// shell. A shared "mesheryctl" substring appears in the first few lines of
	// every script, so it would also pass on a truncated one.
	for _, tt := range []struct {
		shell      string
		openMarker string
		endMarker  string
	}{
		{"bash", "# bash completion for mesheryctl                           -*- shell-script -*-", "# ex: ts=4 sw=4 et filetype=sh"},
		{"zsh", "#compdef mesheryctl", "    _mesheryctl\nfi"},
		{"fish", "# fish completion for mesheryctl                           -*- shell-script -*-", "complete -k -c mesheryctl -n '__mesheryctl_requires_order_preservation && __mesheryctl_prepare_completions' -f -a '$__mesheryctl_comp_results'"},
	} {
		t.Run(tt.shell, func(t *testing.T) {
			resetFlags()
			viper.Reset()

			var out, errOut strings.Builder
			RootCmd.SetOut(&out)
			RootCmd.SetErr(&errOut)
			// Point --config at a file that does not exist so initConfig never
			// reads or writes the developer's real meshconfig.
			configPath := filepath.Join(t.TempDir(), "config.yaml")
			RootCmd.SetArgs([]string{"completion", tt.shell, "--config", configPath})
			t.Cleanup(func() {
				RootCmd.SetOut(nil)
				RootCmd.SetErr(nil)
				RootCmd.SetArgs(nil)
				resetFlags()
				viper.Reset()
			})

			// Run through the root command so the writer has to propagate the
			// way it does for `mesheryctl completion <shell>`, not just when
			// RunE is invoked directly.
			if err := RootCmd.Execute(); err != nil {
				t.Fatalf("unexpected error: %v; stderr: %s", err, errOut.String())
			}

			script := out.String()
			lines := strings.Split(strings.TrimSuffix(script, "\n"), "\n")
			if len(lines) == 0 || lines[0] != tt.openMarker {
				t.Fatalf("%s script: expected first line %q, wrote %d bytes", tt.shell, tt.openMarker, len(script))
			}
			endLines := len(strings.Split(tt.endMarker, "\n"))
			if len(lines) < endLines || strings.Join(lines[len(lines)-endLines:], "\n") != tt.endMarker {
				t.Fatalf("%s script: expected ending %q, wrote %d bytes", tt.shell, tt.endMarker, len(script))
			}
			if errOut.Len() != 0 {
				t.Fatalf("completion script leaked to the error stream: %s", errOut.String())
			}
		})
	}
}
