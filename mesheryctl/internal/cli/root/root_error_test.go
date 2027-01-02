package root

import (
	"bytes"
	stderrors "errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
)

const (
	testErrCode        = "mesheryctl-test-0001"
	testErrMessage     = "Unable to reach the widget service"
	testErrCause       = "The widget service is not running"
	testErrRemediation = "Start the widget service and retry"
)

func newTestMeshkitError() error {
	return meshkiterrors.New(
		testErrCode,
		meshkiterrors.Alert,
		[]string{testErrMessage},
		[]string{testErrMessage},
		[]string{testErrCause},
		[]string{testErrRemediation},
	)
}

// executeRoot runs Execute() with args against RootCmd, with a throwaway
// subcommand "error-probe" whose RunE returns runErr. It returns what cobra
// wrote to its error stream, what the mesheryctl logger wrote to its error
// stream, and the error Execute returned, restoring global state after.
func executeRoot(t *testing.T, runErr error, args ...string) (string, string, error) {
	t.Helper()

	probe := &cobra.Command{
		Use: "error-probe",
		RunE: func(*cobra.Command, []string) error {
			return runErr
		},
	}
	RootCmd.AddCommand(probe)

	cobraErr := &bytes.Buffer{}
	RootCmd.SetErr(cobraErr)
	RootCmd.SetOut(&bytes.Buffer{})

	previousLog := utils.Log
	utils.SetupMeshkitLoggerTesting(t, false)
	logErr := &bytes.Buffer{}
	utils.Log.UpdateErrorLogOutput(logErr)

	t.Cleanup(func() {
		RootCmd.RemoveCommand(probe)
		RootCmd.SetErr(nil)
		RootCmd.SetOut(nil)
		RootCmd.SetArgs(nil)
		utils.Log.UpdateErrorLogOutput(os.Stderr)
		utils.Log.UpdateLogOutput(os.Stdout)
		utils.Log = previousLog
		resetFlags()
		viper.Reset()
	})

	resetFlags()
	viper.Reset()
	// Point --config at an empty file so initConfig never creates or reads
	// the developer's real meshconfig.
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(configPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	RootCmd.SetArgs(append(args, "--config", configPath))

	err := Execute()
	return cobraErr.String(), logErr.String(), err
}

func TestExecuteRendersMeshkitErrorCodeOnce(t *testing.T) {
	meshkitErr := newTestMeshkitError()

	tests := []struct {
		name   string
		runErr error
	}{
		{
			name:   "given a command returning a MeshKit error when executed then its message, cause, remediation and code are each rendered once",
			runErr: meshkitErr,
		},
		{
			name:   "given a command returning a wrapped MeshKit error when executed then its code is still rendered once",
			runErr: fmt.Errorf("design apply: %w", meshkitErr),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cobraOut, logOut, err := executeRoot(t, tt.runErr, "error-probe")

			// The original error reaches the exit path untouched.
			assert.Same(t, tt.runErr, err)
			assert.True(t, stderrors.Is(err, meshkitErr))

			combined := cobraOut + logOut

			// Cobra keeps its "Error: " line, which carries message, cause and remediation.
			assert.Contains(t, cobraOut, "Error: "+tt.runErr.Error())
			for _, want := range []string{testErrMessage, testErrCause, testErrRemediation} {
				assert.Contains(t, combined, want)
			}

			// The code, which cobra drops, is rendered by the logger.
			assert.Contains(t, logOut, "Error code: "+testErrCode)

			// Nothing is printed twice: neither the message nor the code.
			assert.Equal(t, 1, strings.Count(combined, testErrRemediation), "remediation not rendered exactly once:\n%s", combined)
			assert.Equal(t, 1, strings.Count(combined, testErrCode), "code not rendered exactly once:\n%s", combined)
			assert.NotContains(t, logOut, testErrMessage, "logger repeated the message cobra already printed")
		})
	}
}

func TestExecuteLeavesNonMeshkitErrorOutputUnchanged(t *testing.T) {
	tests := []struct {
		name          string
		runErr        error
		args          []string
		wantCobraOut  string
		wantErrString string
	}{
		{
			name:          "given a command returning a plain Go error when executed then only cobra's error line is printed",
			runErr:        stderrors.New("plain failure"),
			args:          []string{"error-probe"},
			wantCobraOut:  "Error: plain failure\n",
			wantErrString: "plain failure",
		},
		{
			name:          "given an unknown command when executed then cobra's error and usage hint are kept",
			args:          []string{"no-such-command"},
			wantCobraOut:  "Error: unknown command \"no-such-command\" for \"mesheryctl\"\nRun 'mesheryctl --help' for usage.\n",
			wantErrString: "unknown command \"no-such-command\" for \"mesheryctl\"",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cobraOut, logOut, err := executeRoot(t, tt.runErr, tt.args...)

			assert.EqualError(t, err, tt.wantErrString)
			if tt.runErr != nil {
				assert.Same(t, tt.runErr, err)
			}
			assert.Equal(t, tt.wantCobraOut, cobraOut)
			assert.Empty(t, logOut, "a non-MeshKit error must not produce MeshKit output")
		})
	}
}

func TestExecuteSucceedsSilently(t *testing.T) {
	cobraOut, logOut, err := executeRoot(t, nil, "error-probe")

	assert.NoError(t, err)
	assert.Empty(t, cobraOut)
	assert.Empty(t, logOut)
}

func TestLogErrorCodeWithoutLogger(t *testing.T) {
	previousLog := utils.Log
	utils.Log = nil
	t.Cleanup(func() { utils.Log = previousLog })

	// Flag-parse and unknown-command errors are returned before cobra runs
	// setupLogger, so logErrorCode must tolerate an unset logger.
	assert.NotPanics(t, func() { logErrorCode(newTestMeshkitError()) })
}

// MeshKit joins the parts of a long description with "." and no space, so
// ErrConnectingToServer keeps its message in one part to read as a sentence.
func TestErrConnectingToServerReadsAsOneSentence(t *testing.T) {
	msg := ErrConnectingToServer(stderrors.New("dial tcp 127.0.0.1:9081: connect: connection refused")).Error()

	assert.True(t, strings.HasPrefix(msg, "Unable to communicate with Meshery server: dial tcp 127.0.0.1:9081: connect: connection refused |"), msg)
	assert.NotContains(t, msg, "refused.See")
	assert.Contains(t, msg, "https://docs.meshery.io")
}

// The cause joins the description with ": ", not with MeshKit's "." join.
func TestRootErrorsKeepCauseApart(t *testing.T) {
	cause := stderrors.New("invalid character 'x'")
	for want, err := range map[string]error{
		"Error processing config: invalid character 'x' |":        ErrProcessingConfig(cause),
		"Unable to get request context: invalid character 'x' |":  ErrGettingRequestContext(cause),
		"Error processing json API data: invalid character 'x' |": ErrUnmarshallingAPIData(cause),
	} {
		assert.True(t, strings.HasPrefix(err.Error(), want), err.Error())
	}
}

// Each error must tell the user why it happened and what to do next.
func TestRootErrorsHaveCauseAndRemedy(t *testing.T) {
	cause := stderrors.New("boom")
	for name, err := range map[string]error{
		"ErrAddingTokenToConfig":     ErrAddingTokenToConfig,
		"ErrAddingContextToConfig":   ErrAddingContextToConfig,
		"ErrUnmarshallingConfigFile": ErrUnmarshallingConfigFile,
		"ErrProcessingConfig":        ErrProcessingConfig(cause),
		"ErrConnectingToServer":      ErrConnectingToServer(cause),
		"ErrGettingRequestContext":   ErrGettingRequestContext(cause),
		"ErrUnmarshallingAPIData":    ErrUnmarshallingAPIData(cause),
	} {
		t.Run(name, func(t *testing.T) {
			assert.NotEmpty(t, meshkiterrors.GetCause(err))
			assert.NotEmpty(t, meshkiterrors.GetRemedy(err))
		})
	}
}
