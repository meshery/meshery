package root

import (
	"bytes"
	"path/filepath"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/spf13/viper"
)

// The --config check uses the command cobra runs, so it also applies to
// in-process callers and to commands with their own pre-run hook.
func TestExplicitConfigCheckUsesResolvedCommand(t *testing.T) {
	for name, args := range map[string][]string{
		"plain subcommand":       {"system", "context", "list"},
		"subcommand with a hook": {"registry"},
	} {
		t.Run(name, func(t *testing.T) {
			utils.SetupMeshkitLoggerTesting(t, false)
			resetFlags()
			viper.Reset()
			RootCmd.SetOut(&bytes.Buffer{})
			RootCmd.SetErr(&bytes.Buffer{})
			t.Cleanup(func() {
				RootCmd.SetArgs(nil)
				RootCmd.SetOut(nil)
				RootCmd.SetErr(nil)
				resetFlags()
				viper.Reset()
			})

			missing := filepath.Join(t.TempDir(), "nosuch.yaml")
			RootCmd.SetArgs(append(args, "--config", missing))

			err := RootCmd.Execute()
			if got := meshkiterrors.GetCode(err); got != utils.ErrReadConfigFileCode {
				t.Fatalf("error code = %q, want %q (err: %v)", got, utils.ErrReadConfigFileCode, err)
			}
		})
	}
}
