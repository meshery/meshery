package system

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/spf13/viper"
)

// loadMalformedConfig points viper at a meshconfig that exists but is not valid YAML,
// the same state initConfig leaves behind when it only logs the read error.
func loadMalformedConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("contexts: [unclosed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	viper.Reset()
	viper.SetConfigFile(path)
	_ = viper.ReadInConfig()
	configuration = nil
}

// assertReadConfigFileError checks that err is the meshconfig read error
// (mesheryctl-1105) and not some other failure.
func assertReadConfigFileError(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("expected an error for a malformed meshconfig, got nil")
	}
	// meshkit's Error() text does not include the code, so read it with GetCode,
	// the same way the token and config check tests do.
	if got := meshkiterrors.GetCode(err); got != utils.ErrReadConfigFileCode {
		t.Fatalf("expected %s for a malformed meshconfig, got %s (%v)", utils.ErrReadConfigFileCode, got, err)
	}
}

// setViewFlags sets the view flags for one test and restores them afterwards,
// so the malformed-config tests stay independent of each other and of run order.
func setViewFlags(t *testing.T, all bool, context string) {
	t.Helper()
	orig := contextViewFlags
	contextViewFlags.All = all
	contextViewFlags.Context = context
	t.Cleanup(func() { contextViewFlags = orig })
}

func TestContextListCmdMalformedConfig(t *testing.T) {
	resetVariables()
	loadMalformedConfig(t)
	defer viper.Reset()

	_ = utils.SetupMeshkitLoggerTesting(t, false)
	assertReadConfigFileError(t, listContextCmd.RunE(listContextCmd, []string{}))
}

func TestContextViewAllCmdMalformedConfig(t *testing.T) {
	resetVariables()
	loadMalformedConfig(t)
	defer viper.Reset()
	setViewFlags(t, true, "")

	_ = utils.SetupMeshkitLoggerTesting(t, false)
	assertReadConfigFileError(t, viewContextCmd.RunE(viewContextCmd, []string{}))
}

func TestContextViewNamedCmdMalformedConfig(t *testing.T) {
	resetVariables()
	loadMalformedConfig(t)
	defer viper.Reset()
	setViewFlags(t, false, "")

	_ = utils.SetupMeshkitLoggerTesting(t, false)
	assertReadConfigFileError(t, viewContextCmd.RunE(viewContextCmd, []string{"local"}))
}

func TestContextViewCmdMalformedConfig(t *testing.T) {
	resetVariables()
	loadMalformedConfig(t)
	defer viper.Reset()
	setViewFlags(t, false, "")

	_ = utils.SetupMeshkitLoggerTesting(t, false)
	assertReadConfigFileError(t, viewContextCmd.RunE(viewContextCmd, []string{}))
}
