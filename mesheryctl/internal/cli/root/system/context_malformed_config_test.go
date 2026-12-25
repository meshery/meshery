package system

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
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

func TestContextListCmdMalformedConfig(t *testing.T) {
	resetVariables()
	loadMalformedConfig(t)
	defer viper.Reset()

	_ = utils.SetupMeshkitLoggerTesting(t, false)
	if err := listContextCmd.RunE(listContextCmd, []string{}); err == nil {
		t.Fatal("expected an error for a malformed meshconfig, got nil")
	}
}

func TestContextViewAllCmdMalformedConfig(t *testing.T) {
	resetVariables()
	loadMalformedConfig(t)
	defer viper.Reset()

	origAll := contextViewFlags.All
	contextViewFlags.All = true
	defer func() { contextViewFlags.All = origAll }()

	_ = utils.SetupMeshkitLoggerTesting(t, false)
	if err := viewContextCmd.RunE(viewContextCmd, []string{}); err == nil {
		t.Fatal("expected an error for a malformed meshconfig, got nil")
	}
}
