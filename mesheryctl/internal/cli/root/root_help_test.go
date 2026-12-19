package root

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHelpRejectsUnknownTopic(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		wantErr  string
		wantCode string
	}{
		{name: "command", args: []string{"help", "model"}},
		{name: "subcommand", args: []string{"help", "model", "list"}},
		{name: "leaf command with an argument", args: []string{"help", "completion", "bash"}},
		{name: "unknown command", args: []string{"help", "modle"}, wantErr: `unknown command "modle" for "mesheryctl"`},
		{name: "unknown subcommand", args: []string{"help", "model", "lst"}, wantErr: `unknown command "lst" for "mesheryctl model". Did you mean "list"?`, wantCode: utils.ErrInvalidArgumentCode},
		{name: "unknown subcommand without a close match", args: []string{"help", "model", "zzzz"}, wantErr: `unknown command "zzzz" for "mesheryctl model" |`, wantCode: utils.ErrInvalidArgumentCode},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := &bytes.Buffer{}
			RootCmd.SetOut(out)
			RootCmd.SetErr(out)
			t.Cleanup(func() {
				RootCmd.SetOut(nil)
				RootCmd.SetErr(nil)
				RootCmd.SetArgs(nil)
				resetFlags()
				viper.Reset()
			})

			// An empty config file keeps the real meshconfig out of the test.
			configPath := filepath.Join(t.TempDir(), "config.yaml")
			require.NoError(t, os.WriteFile(configPath, nil, 0o600))
			RootCmd.SetArgs(append(tt.args, "--config", configPath))

			err := RootCmd.Execute()

			if tt.wantErr == "" {
				require.NoError(t, err)
				assert.Contains(t, out.String(), "Usage:")
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantErr)
			if tt.wantCode != "" {
				assert.Equal(t, tt.wantCode, meshkiterrors.GetCode(err))
			}
		})
	}
}

func TestErrUnknownSubcommandQuotesEachSuggestion(t *testing.T) {
	parent := &cobra.Command{Use: "parent"}
	parent.AddCommand(&cobra.Command{Use: "last", Run: func(*cobra.Command, []string) {}})
	parent.AddCommand(&cobra.Command{Use: "list", Run: func(*cobra.Command, []string) {}})

	err := errUnknownSubcommand(parent, "lst")

	assert.Contains(t, err.Error(), `unknown command "lst" for "parent". Did you mean "last" or "list"?`)
	assert.Equal(t, utils.ErrInvalidArgumentCode, meshkiterrors.GetCode(err))
}
