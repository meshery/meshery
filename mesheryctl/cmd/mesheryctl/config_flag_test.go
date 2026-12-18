package main

import (
	"errors"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMissingConfigFileFails(t *testing.T) {
	for _, args := range [][]string{
		{"system", "context", "list"},
		{"design", "list"},
	} {
		t.Run(args[0], func(t *testing.T) {
			homeDir := t.TempDir()
			missing := filepath.Join(homeDir, "nosuch.yaml")

			output, err := runMesheryctlSubprocess(t, homeDir, append([]string{"--config", missing}, args...)...)

			var exitErr *exec.ExitError
			require.True(t, errors.As(err, &exitErr), "expected ExitError, got %v (output:\n%s)", err, string(output))
			require.Equal(t, 1, exitErr.ExitCode(), "output:\n%s", string(output))
			require.Contains(t, string(output), "Unable to read the meshconfig file from the specified path")
			require.Contains(t, string(output), missing)
		})
	}
}
