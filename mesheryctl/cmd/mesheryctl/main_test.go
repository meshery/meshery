package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

const mainSubprocessEnv = "MESHERYCTL_TEST_MAIN_SUBPROCESS"

const testSeededMeshConfig = `contexts:
  local:
    endpoint: http://localhost:9081
    platform: docker
    provider: Meshery
current-context: local
tokens:
  - name: Default
    location: auth.json
`

// TestMainProcessHelper executes the real CLI main() entrypoint inside a child test process.
func TestMainProcessHelper(t *testing.T) {
	if os.Getenv(mainSubprocessEnv) != "1" {
		return
	}

	sep := slices.Index(os.Args, "--")
	if sep == -1 {
		t.Fatal("missing -- argument separator for subprocess helper")
	}

	os.Args = append([]string{"mesheryctl"}, os.Args[sep+1:]...)
	main()
}

func runMesheryctlSubprocess(t *testing.T, homeDir string, args ...string) ([]byte, error) {
	t.Helper()

	cmdArgs := append([]string{"-test.run=^TestMainProcessHelper$", "--"}, args...)
	cmd := exec.Command(os.Args[0], cmdArgs...)

	env := make([]string, 0, len(os.Environ())+3)
	for _, entry := range os.Environ() {
		if strings.HasPrefix(entry, "HOME=") || strings.HasPrefix(entry, "KUBECONFIG=") || strings.HasPrefix(entry, mainSubprocessEnv+"=") {
			continue
		}
		env = append(env, entry)
	}
	env = append(env,
		"HOME="+homeDir,
		"KUBECONFIG="+filepath.Join(homeDir, "kubeconfig"),
		mainSubprocessEnv+"=1",
	)
	cmd.Env = env

	return cmd.CombinedOutput()
}

func readProviderFromConfig(t *testing.T, cfgPath, contextName string) string {
	t.Helper()

	v := viper.New()
	v.SetConfigFile(cfgPath)
	require.NoError(t, v.ReadInConfig())

	cfg, err := config.GetMesheryCtl(v)
	require.NoError(t, err)

	ctx, ok := cfg.Contexts[contextName]
	require.True(t, ok, "expected context %q in config", contextName)
	return ctx.Provider
}

func TestSystemProviderResetExitCodes(t *testing.T) {
	tests := []struct {
		name             string
		cmdArgs          []string
		wantExitCode     int
		wantProvider     string
		wantOutputSubstr string
	}{
		{
			name:             "valid reset exits 0 and clears provider",
			cmdArgs:          []string{"system", "provider", "reset"},
			wantExitCode:     0,
			wantProvider:     "",
			wantOutputSubstr: "Provider has been reset.",
		},
		{
			name:             "extra argument exits 1 and preserves provider",
			cmdArgs:          []string{"system", "provider", "reset", "extra-arg"},
			wantExitCode:     1,
			wantProvider:     "Meshery",
			wantOutputSubstr: "too many arguments specified",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			homeDir := t.TempDir()
			cfgPath := filepath.Join(homeDir, "config.yaml")
			require.NoError(t, os.WriteFile(cfgPath, []byte(testSeededMeshConfig), 0o600))

			args := append([]string{"--config", cfgPath}, tc.cmdArgs...)
			output, err := runMesheryctlSubprocess(t, homeDir, args...)

			if tc.wantExitCode == 0 {
				require.NoError(t, err, "output:\n%s", string(output))
			} else {
				var exitErr *exec.ExitError
				require.True(t, errors.As(err, &exitErr), "expected ExitError, got %v (output:\n%s)", err, string(output))
				require.Equal(t, tc.wantExitCode, exitErr.ExitCode(), "output:\n%s", string(output))
			}

			require.Contains(t, string(output), tc.wantOutputSubstr)
			require.Equal(t, tc.wantProvider, readProviderFromConfig(t, cfgPath, "local"))
		})
	}
}
