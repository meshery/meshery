package perf

import (
	"bytes"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPerfCmd(t *testing.T) {
	utils.SetupContextEnv(t)

	tests := []struct {
		Name               string
		Args               []string
		ExpectError        bool
		WantErrCode        string
		WantErrContains    string
		WantOutputContains string
	}{
		{
			Name:               "No arguments prints help",
			Args:               []string{},
			ExpectError:        false,
			WantOutputContains: "Usage:",
		},
		{
			Name:            "Invalid command",
			Args:            []string{"invalid"},
			ExpectError:     true,
			WantErrContains: "invalid",
		},
		{
			Name:            "Empty command argument",
			Args:            []string{""},
			ExpectError:     true,
			WantErrCode:     utils.ErrInvalidArgumentCode,
			WantErrContains: "invalid",
		},
		{
			Name:            "Typo subcommand suggests closest match",
			Args:            []string{"aply"},
			ExpectError:     true,
			WantErrContains: "apply",
		},
	}

	for _, tt := range tests {
		t.Run(tt.Name, func(t *testing.T) {
			utils.ResetCommandFlags(PerfCmd, t)
			var out bytes.Buffer
			var errOut bytes.Buffer
			PerfCmd.SetOut(&out)
			PerfCmd.SetErr(&errOut)
			PerfCmd.SetArgs(tt.Args)
			t.Cleanup(func() {
				PerfCmd.SetOut(nil)
				PerfCmd.SetErr(nil)
				PerfCmd.SetArgs(nil)
				utils.ResetCommandFlags(PerfCmd, t)
			})

			err := PerfCmd.Execute()
			if tt.ExpectError {
				require.Error(t, err)
				if tt.WantErrCode != "" {
					assert.Equal(t, tt.WantErrCode, meshkiterrors.GetCode(err))
				}
				assert.Contains(t, err.Error(), tt.WantErrContains)
				return
			}

			require.NoError(t, err)
			assert.Contains(t, out.String(), tt.WantOutputContains)
		})
	}
}
