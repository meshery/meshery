package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMissingConfigFileFails(t *testing.T) {
	for _, tc := range []struct {
		name string
		path func(homeDir string) string
		args []string
	}{
		{name: "missing file, context list", path: missingConfig, args: []string{"system", "context", "list"}},
		{name: "missing file, design list", path: missingConfig, args: []string{"design", "list"}},
		{name: "directory", path: func(homeDir string) string { return homeDir }, args: []string{"system", "context", "list"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			homeDir := t.TempDir()
			path := tc.path(homeDir)

			output, err := runMesheryctlSubprocess(t, homeDir, append([]string{"--config", path}, tc.args...)...)

			var exitErr *exec.ExitError
			require.True(t, errors.As(err, &exitErr), "expected ExitError, got %v (output:\n%s)", err, string(output))
			require.Equal(t, 1, exitErr.ExitCode(), "output:\n%s", string(output))
			require.Contains(t, string(output), "Unable to read the meshconfig file from the specified path")
			require.Contains(t, string(output), path)
		})
	}
}

// Commands that do not read the meshconfig keep working with a bad --config.
func TestMissingConfigFileAllowsConfigFreeCommands(t *testing.T) {
	for name, args := range map[string][]string{
		"no subcommand":   {},
		"help":            {"help"},
		"completion":      {"completion", "bash"},
		"subcommand help": {"system", "context", "list", "--help"},
	} {
		t.Run(name, func(t *testing.T) {
			homeDir := t.TempDir()

			output, err := runMesheryctlSubprocess(t, homeDir, append([]string{"--config", missingConfig(homeDir)}, args...)...)

			require.NoError(t, err, "output:\n%s", string(output))
			_, statErr := os.Stat(missingConfig(homeDir))
			require.True(t, os.IsNotExist(statErr), "the missing config file must not be created")
		})
	}
}

func missingConfig(homeDir string) string {
	return filepath.Join(homeDir, "nosuch.yaml")
}
