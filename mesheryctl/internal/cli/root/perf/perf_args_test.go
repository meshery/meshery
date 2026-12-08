package perf

import (
	"io"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestPerfSubcommandsArgs verifies that perf apply and perf result enforce a single
// non-blank profile-name argument upfront in Cobra Args and set cmdUsed for error links.
func TestPerfSubcommandsArgs(t *testing.T) {
	prevCmdUsed := cmdUsed
	t.Cleanup(func() {
		cmdUsed = prevCmdUsed
	})

	cmds := []struct {
		name      string
		cmd       *cobra.Command
		refSuffix string
	}{
		{name: "apply", cmd: applyCmd, refSuffix: "/perf/apply"},
		{name: "result", cmd: resultCmd, refSuffix: "/perf/result"},
	}

	tests := []struct {
		name          string
		args          []string
		expectedErrFn func() error
	}{
		{
			name: "valid single profile name",
			args: []string{"my-profile"},
		},
		{
			name: "valid quoted multi-word profile name",
			args: []string{"saturday profile"},
		},
		{
			name:          "missing profile name",
			args:          []string{},
			expectedErrFn: ErrNoProfileName,
		},
		{
			name:          "empty profile name",
			args:          []string{""},
			expectedErrFn: ErrNoProfileName,
		},
		{
			name:          "whitespace-only profile name",
			args:          []string{"   "},
			expectedErrFn: ErrNoProfileName,
		},
		{
			name:          "tab and newline whitespace profile name",
			args:          []string{"\t \n"},
			expectedErrFn: ErrNoProfileName,
		},
		{
			name:          "extra positional argument",
			args:          []string{"profile1", "profile2"},
			expectedErrFn: ErrorArgumentOverflow,
		},
		{
			name:          "unquoted multi-word profile name",
			args:          []string{"saturday", "profile"},
			expectedErrFn: ErrorArgumentOverflow,
		},
		{
			name:          "whitespace first arg with trailing arg",
			args:          []string{"   ", "extra"},
			expectedErrFn: ErrorArgumentOverflow,
		},
	}

	for _, c := range cmds {
		for _, tt := range tests {
			t.Run(c.name+" "+tt.name, func(t *testing.T) {
				cmdUsed = ""
				err := c.cmd.Args(c.cmd, tt.args)
				if tt.expectedErrFn == nil {
					assert.NoError(t, err)
					return
				}

				require.Error(t, err)
				// Call expectedErrFn after c.cmd.Args so it uses the updated cmdUsed value.
				utils.AssertMeshkitErrorsEqual(t, err, tt.expectedErrFn())
				assert.Contains(t, err.Error(), c.refSuffix)
			})
		}
	}
}

// TestPerfArgsLifecyclePrecedence confirms Args runs before PreRunE flag checks and RunE file reads.
func TestPerfArgsLifecyclePrecedence(t *testing.T) {
	utils.SetupContextEnv(t)

	prevCmdUsed := cmdUsed
	prevFilePath := filePath
	prevPageNumber := pageNumber
	t.Cleanup(func() {
		cmdUsed = prevCmdUsed
		filePath = prevFilePath
		pageNumber = prevPageNumber
		PerfCmd.SetArgs(nil)
		PerfCmd.SetOut(nil)
		PerfCmd.SetErr(nil)
	})

	PerfCmd.SetOut(io.Discard)
	PerfCmd.SetErr(io.Discard)

	tests := []struct {
		name        string
		cliArgs     []string
		expectedCmd string
		expectedErr func() error
	}{
		{
			name:        "apply missing profile skips SMP file read",
			cliArgs:     []string{"apply", "-f", "/nonexistent/smp-config.yaml"},
			expectedCmd: "apply",
			expectedErr: ErrNoProfileName,
		},
		{
			name:        "apply whitespace profile skips SMP file read",
			cliArgs:     []string{"apply", "   ", "-f", "/nonexistent/smp-config.yaml"},
			expectedCmd: "apply",
			expectedErr: ErrNoProfileName,
		},
		{
			name:        "apply extra args skips SMP file read",
			cliArgs:     []string{"apply", "prof1", "prof2", "-f", "/nonexistent/smp-config.yaml"},
			expectedCmd: "apply",
			expectedErr: ErrorArgumentOverflow,
		},
		{
			name:        "result missing profile runs before PreRunE page check",
			cliArgs:     []string{"result", "--page", "0"},
			expectedCmd: "result",
			expectedErr: ErrNoProfileName,
		},
		{
			name:        "result whitespace profile runs before PreRunE page check",
			cliArgs:     []string{"result", "   ", "--page", "0"},
			expectedCmd: "result",
			expectedErr: ErrNoProfileName,
		},
		{
			name:        "result unquoted multi-word runs before PreRunE page check",
			cliArgs:     []string{"result", "my", "profile", "--page", "0"},
			expectedCmd: "result",
			expectedErr: ErrorArgumentOverflow,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			filePath = ""
			pageNumber = 1
			cmdUsed = ""
			PerfCmd.SetArgs(tt.cliArgs)

			err := PerfCmd.Execute()
			require.Error(t, err)

			cmdUsed = tt.expectedCmd
			utils.AssertMeshkitErrorsEqual(t, err, tt.expectedErr())
		})
	}
}

func TestCreatePerformanceProfile_RejectsWhitespaceName(t *testing.T) {
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	prevProfileName := profileName
	prevCmdUsed := cmdUsed
	t.Cleanup(func() {
		profileName = prevProfileName
		cmdUsed = prevCmdUsed
	})

	cmdUsed = "apply"
	profileName = "   "

	_, _, err := createPerformanceProfile(nil)
	require.Error(t, err)
	utils.AssertMeshkitErrorsEqual(t, err, ErrNoProfileName())
}
