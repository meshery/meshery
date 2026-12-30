package system

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/iotest"

	"github.com/jarcoal/httpmock"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestViewProviderCmd(t *testing.T) {
	setupContextTestEnv(t)
	mesheryctlflags.InitValidators(SystemCmd)
	tests := []CmdTestInput{
		{
			Name:             "given provider context when provider view then display provided provider",
			Args:             []string{"provider", "view", "-c", "gke"},
			ExpectedResponse: PrintProviderToStdout(mctlCfg.Contexts["gke"], "gke") + "\n\n",
		},
		{
			Name:             "given no provider context when provider view then display default provider",
			Args:             []string{"provider", "view"},
			ExpectedResponse: PrintProviderToStdout(mctlCfg.Contexts["local"], "local") + "\n\n",
		},
		{
			Name: "given --all flag provided when provider view then display all providers",
			Args: []string{"provider", "view", "--all"},
			ExpectedResponse: func() string {
				output := strings.Builder{}
				keys := make([]string, 0, len(mctlCfg.Contexts))
				for k := range mctlCfg.Contexts {
					keys = append(keys, k)
				}

				// 2. Sort the slice alphabetically
				slices.Sort(keys)

				for _, contextName := range keys {
					context := mctlCfg.Contexts[contextName]
					output.WriteString(PrintProviderToStdout(context, contextName) + "\n\n")
				}

				output.WriteString("Current Context: local\n")
				return output.String()
			}(),
		},
	}

	for _, tt := range tests {
		t.Run(tt.Name, func(t *testing.T) {
			buf := setupSystemOutCmdTest(t)
			defer buf.Reset()
			SystemCmd.SetArgs(tt.Args)
			err = SystemCmd.Execute()
			if err != nil {
				t.Error(err)
			}

			actualResponse := buf.String()
			expectedResponse := tt.ExpectedResponse

			assert.Equal(t, expectedResponse, actualResponse)

			BreakupFunc()
		})
	}

	t.Run("given extra positional arguments when provider view then throw error", func(t *testing.T) {
		b := utils.SetupMeshkitLoggerTesting(t, false)
		SystemCmd.SetOut(b)
		SystemCmd.SetArgs([]string{"provider", "view", "extra-arg"})
		err := SystemCmd.Execute()

		if assert.Error(t, err) {
			assert.Contains(t, err.Error(), "too many arguments specified")
			assert.Contains(t, err.Error(), viewProviderUsageMsg)
		}
		BreakupFunc()
	})
}

func TestViewProviderCmd_AllContextValidation(t *testing.T) {
	tests := []struct {
		name               string
		overrideCurrentCtx bool
		currentContext     string
		args               []string
		wantErr            bool
		wantErrContains    string
		wantOutput         string
	}{
		{
			name:            "given nonexistent --context with --all when provider view then return set context error without listing contexts",
			args:            []string{"provider", "view", "--context", "missing", "--all"},
			wantErr:         true,
			wantErrContains: "current context missing does not exist",
		},
		{
			name:       "given valid --context with --all when provider view then list all contexts and report focused context",
			args:       []string{"provider", "view", "-c", "gke", "--all"},
			wantOutput: "Context: gke\nProvider: \n\nContext: local\nProvider: \n\nCurrent Context: gke\n",
		},
		{
			name:               "given nonexistent configured current-context with --all alone when provider view then return set context error",
			overrideCurrentCtx: true,
			currentContext:     "missing",
			args:               []string{"provider", "view", "--all"},
			wantErr:            true,
			wantErrContains:    "current context missing does not exist",
		},
		{
			name:               "given empty configured current-context with --all alone when provider view then return set context error",
			overrideCurrentCtx: true,
			currentContext:     "",
			args:               []string{"provider", "view", "--all"},
			wantErr:            true,
			wantErrContains:    "Valid context is not available in meshconfig",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setupContextTestEnv(t)
			t.Cleanup(BreakupFunc)
			if tt.overrideCurrentCtx {
				viper.Set("current-context", tt.currentContext)
				require.NoError(t, viper.WriteConfig())
			}

			buf := setupSystemOutCmdTest(t)
			defer buf.Reset()
			SystemCmd.SetArgs(tt.args)
			execErr := SystemCmd.Execute()

			if tt.wantErr {
				require.Error(t, execErr)
				assert.Equal(t, ErrSetCurrentContextCode, meshkiterrors.GetCode(execErr))
				assert.Contains(t, execErr.Error(), tt.wantErrContains)
				assert.NotContains(t, buf.String(), "Context: local")
				assert.NotContains(t, buf.String(), "Current Context:")
				return
			}

			require.NoError(t, execErr)
			assert.Equal(t, tt.wantOutput, buf.String())
		})
	}
}
func TestRunProviderWithNoCmdOrFlag(t *testing.T) {
	setupSystemOutCmdTest(t)
	SystemCmd.SetArgs([]string{"provider"})
	err = SystemCmd.Execute()

	actualResponse := err.Error()

	expectedResponse := "please specify a flag or subcommand. Use 'mesheryctl system provider --help' to display user guide." + "\n\n"
	expectedResponse += "See https://docs.meshery.io/reference/mesheryctl/system/provider for usage details\n"

	if expectedResponse != actualResponse {
		t.Errorf("expected response %v and actual response %v don't match", expectedResponse, actualResponse)
	}
	BreakupFunc()
}

// TestSwitchProviderCmdValidatesProviderBeforeConfirmation checks that
// `system provider switch` rejects a provider the server does not offer before
// asking to replace the deployment, and still asks for an available one.
func TestSwitchProviderCmdValidatesProviderBeforeConfirmation(t *testing.T) {
	setupContextTestEnv(t)
	t.Cleanup(BreakupFunc)

	httpmock.Activate()
	t.Cleanup(httpmock.DeactivateAndReset)
	httpmock.RegisterResponder(http.MethodGet, "http://localhost:9081/api/providers",
		httpmock.NewStringResponder(http.StatusOK, `{"Local":{"providerName":"Local"}}`))

	tests := []struct {
		name          string
		provider      string
		expectedError string
	}{
		{
			name:          "given unknown provider when provider switch then fail before asking for confirmation",
			provider:      "bogus",
			expectedError: "Invalid provider",
		},
		{
			name:          "given available provider when provider switch then ask for confirmation",
			provider:      "Local",
			expectedError: "provider switch aborted",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Decline the confirmation prompt, so a prompt shown before the
			// provider is checked ends the switch as aborted.
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			_, _ = w.WriteString("n\n")
			_ = w.Close()
			stdin := os.Stdin
			os.Stdin = r
			defer func() {
				os.Stdin = stdin
				_ = r.Close()
			}()

			err = switchProviderCmd.RunE(switchProviderCmd, []string{tt.provider})
			if assert.Error(t, err) {
				assert.Contains(t, err.Error(), tt.expectedError)
			}
		})
	}
}

// TestSwitchProviderCmdValidatesProviderOnContextInFocus checks that
// `system provider switch --context X` asks X's Meshery server for its
// providers, not the server of the current context.
func TestSwitchProviderCmdValidatesProviderOnContextInFocus(t *testing.T) {
	setupContextTestEnv(t)
	t.Cleanup(BreakupFunc)
	viper.Set("contexts.gke.endpoint", "http://gke.example.com:9081")
	tempContext = "gke"

	httpmock.Activate()
	t.Cleanup(httpmock.DeactivateAndReset)
	// The current context's server offers no providers, so validating against
	// it would reject Local.
	httpmock.RegisterResponder(http.MethodGet, "http://localhost:9081/api/providers",
		httpmock.NewStringResponder(http.StatusOK, `{}`))
	httpmock.RegisterResponder(http.MethodGet, "http://gke.example.com:9081/api/providers",
		httpmock.NewStringResponder(http.StatusOK, `{"Local":{"providerName":"Local"}}`))

	// Decline the confirmation prompt that follows a successful validation.
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.WriteString("n\n")
	_ = w.Close()
	stdin := os.Stdin
	os.Stdin = r
	t.Cleanup(func() {
		os.Stdin = stdin
		_ = r.Close()
	})

	err = switchProviderCmd.RunE(switchProviderCmd, []string{"Local"})
	if assert.Error(t, err) {
		assert.Contains(t, err.Error(), "provider switch aborted")
	}
	assert.Equal(t, 1, httpmock.GetCallCountInfo()["GET http://gke.example.com:9081/api/providers"])
	assert.Equal(t, 0, httpmock.GetCallCountInfo()["GET http://localhost:9081/api/providers"])

	// The switch to gke is only for this command: current-context stays local,
	// both in the loaded config and in the meshconfig file on disk.
	assert.Equal(t, "local", viper.GetString("current-context"))
	saved := viper.New()
	saved.SetConfigFile(viper.ConfigFileUsed())
	if err := saved.ReadInConfig(); err != nil {
		t.Fatal(err)
	}
	assert.Equal(t, "local", saved.GetString("current-context"))
}

func TestListProviderCmd(t *testing.T) {
	setupContextTestEnv(t)
	t.Cleanup(BreakupFunc)

	httpmock.Activate()
	t.Cleanup(httpmock.DeactivateAndReset)
	httpmock.RegisterResponder(http.MethodGet, "http://localhost:9081/api/providers",
		httpmock.NewStringResponder(http.StatusOK, `{"Local":{"providerName":"Local"}}`))

	tests := []struct {
		name          string
		args          []string
		expectedError string
		expectError   bool
	}{
		{
			name:        "given no arguments when provider list then succeed",
			args:        []string{"provider", "list"},
			expectError: false,
		},
		{
			name:          "given extra positional arguments when provider list then throw error",
			args:          []string{"provider", "list", "extra-arg"},
			expectError:   true,
			expectedError: "too many arguments specified",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := utils.SetupMeshkitLoggerTesting(t, false)
			SystemCmd.SetOut(b)
			SystemCmd.SetArgs(tt.args)
			err := SystemCmd.Execute()

			if tt.expectError {
				if assert.Error(t, err) {
					assert.Contains(t, err.Error(), tt.expectedError)
					assert.Contains(t, err.Error(), listProviderUsageMsg)
				}
			} else {
				assert.NoError(t, err)
			}
			BreakupFunc()
		})
	}
}

// bodyTimeoutError is a net.Error like the one a client timeout gives while
// the body is being read.
type bodyTimeoutError struct{}

func (bodyTimeoutError) Error() string   { return "body read timed out" }
func (bodyTimeoutError) Timeout() bool   { return true }
func (bodyTimeoutError) Temporary() bool { return true }

func TestListProviderCmdServerErrors(t *testing.T) {
	tests := map[string]struct {
		responder httpmock.Responder
		code      string
		message   string
	}{
		"unreachable server":   {httpmock.NewErrorResponder(errors.New("connection refused")), utils.ErrFailRequestCode, "connection refused"},
		"response is not JSON": {httpmock.NewStringResponder(http.StatusOK, "<html>"), utils.ErrUnmarshalCode, "Unable to process JSON response"},
		"error page":           {httpmock.NewStringResponder(http.StatusServiceUnavailable, "<html>503 Service Temporarily Unavailable</html>"), utils.ErrFailReqStatusCode, "Response Status Code 503"},
		"body read times out": {func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(iotest.ErrReader(bodyTimeoutError{})), Header: http.Header{}}, nil
		}, utils.ErrFailRequestCode, "body read timed out"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			setupContextTestEnv(t)
			t.Cleanup(BreakupFunc)

			httpmock.Activate()
			t.Cleanup(httpmock.DeactivateAndReset)
			httpmock.RegisterResponder(http.MethodGet, "http://localhost:9081/api/providers", tt.responder)

			_ = utils.SetupMeshkitLoggerTesting(t, false)
			SystemCmd.SetArgs([]string{"provider", "list"})
			err := SystemCmd.Execute()

			require.Error(t, err)
			assert.Equal(t, tt.code, meshkiterrors.GetCode(err))
			assert.Contains(t, err.Error(), tt.message)
		})
	}
}

func TestProviderArgsValidation(t *testing.T) {
	tests := []struct {
		name            string
		args            []string
		wantErrContains string
	}{
		{
			name:            "missing argument",
			args:            []string{},
			wantErrContains: "provider not specified",
		},
		{
			name:            "empty argument",
			args:            []string{""},
			wantErrContains: "provider not specified",
		},
		{
			name:            "single space argument",
			args:            []string{" "},
			wantErrContains: "provider not specified",
		},
		{
			name:            "multiple spaces argument",
			args:            []string{"   "},
			wantErrContains: "provider not specified",
		},
		{
			name:            "mixed whitespace argument",
			args:            []string{" \t\n "},
			wantErrContains: "provider not specified",
		},
		{
			name:            "too many arguments",
			args:            []string{"Local", "extra"},
			wantErrContains: "too many arguments",
		},
		{
			name:            "empty argument with extra argument",
			args:            []string{"", "extra"},
			wantErrContains: "too many arguments",
		},
		{
			name: "valid unpadded argument",
			args: []string{"Local"},
		},
		{
			name: "valid whitespace-padded argument",
			args: []string{"  Local  "},
		},
	}

	for _, sub := range []struct {
		name string
		cmd  *cobra.Command
	}{
		{name: "set", cmd: setProviderCmd},
		{name: "switch", cmd: switchProviderCmd},
	} {
		for _, tt := range tests {
			t.Run(sub.name+"/"+tt.name, func(t *testing.T) {
				err := sub.cmd.Args(sub.cmd, tt.args)
				if tt.wantErrContains != "" {
					require.Error(t, err)
					assert.Contains(t, err.Error(), tt.wantErrContains)
					assert.Contains(t, err.Error(), "Usage: mesheryctl system provider "+sub.name+" [provider]")
					return
				}
				assert.NoError(t, err)
			})
		}
	}
}

func assertSavedContextProvider(t *testing.T, contextName, expected string) {
	t.Helper()
	saved := viper.New()
	saved.SetConfigFile(viper.ConfigFileUsed())
	require.NoError(t, saved.ReadInConfig())
	assert.Equal(t, expected, saved.GetString("contexts."+contextName+".provider"))
}

func TestSetProviderCmdWhitespaceAndTrimming(t *testing.T) {
	resetSetFlags := func(t *testing.T) {
		t.Helper()
		providerSetFlags.Force = false
		_ = setProviderCmd.Flags().Set("force", "false")
		t.Cleanup(func() {
			providerSetFlags.Force = false
			_ = setProviderCmd.Flags().Set("force", "false")
			BreakupFunc()
		})
	}

	t.Run("rejects missing, extra, empty, and whitespace-only arguments without network calls or config mutation", func(t *testing.T) {
		for _, tc := range []struct {
			name            string
			args            []string
			wantErrContains string
		}{
			{name: "missing", args: []string{"provider", "set"}, wantErrContains: "provider not specified"},
			{name: "missing with --force", args: []string{"provider", "set", "--force"}, wantErrContains: "provider not specified"},
			{name: "extra", args: []string{"provider", "set", "Local", "extra"}, wantErrContains: "too many arguments"},
			{name: "extra with --force", args: []string{"provider", "set", "Local", "extra", "--force"}, wantErrContains: "too many arguments"},
			{name: "empty", args: []string{"provider", "set", ""}, wantErrContains: "provider not specified"},
			{name: "single space", args: []string{"provider", "set", " "}, wantErrContains: "provider not specified"},
			{name: "multiple spaces", args: []string{"provider", "set", "   "}, wantErrContains: "provider not specified"},
			{name: "mixed whitespace", args: []string{"provider", "set", " \t\n "}, wantErrContains: "provider not specified"},
			{name: "empty with --force", args: []string{"provider", "set", "", "--force"}, wantErrContains: "provider not specified"},
			{name: "single space with --force", args: []string{"provider", "set", " ", "--force"}, wantErrContains: "provider not specified"},
			{name: "multiple spaces with --force", args: []string{"provider", "set", "   ", "--force"}, wantErrContains: "provider not specified"},
			{name: "mixed whitespace with --force", args: []string{"provider", "set", " \t\n ", "--force"}, wantErrContains: "provider not specified"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				setupContextTestEnv(t)
				resetSetFlags(t)

				initialProvider := viper.GetString("contexts.local.provider")

				httpmock.Activate()
				t.Cleanup(httpmock.DeactivateAndReset)
				httpmock.RegisterResponder(http.MethodGet, "http://localhost:9081/api/providers",
					httpmock.NewStringResponder(http.StatusOK, `{"Local":{"providerName":"Local"}}`))

				b := setupSystemOutCmdTest(t)
				defer b.Reset()
				SystemCmd.SetArgs(tc.args)
				err := SystemCmd.Execute()

				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErrContains)
				assert.Equal(t, 0, httpmock.GetCallCountInfo()["GET http://localhost:9081/api/providers"])
				assertSavedContextProvider(t, "local", initialProvider)
			})
		}
	})

	t.Run("trims padded provider before validation and persistence", func(t *testing.T) {
		for _, tc := range []struct {
			name         string
			args         []string
			wantProvider string
			wantAPICalls int
		}{
			{
				name:         "padded valid provider without --force",
				args:         []string{"provider", "set", " Local "},
				wantProvider: "Local",
				wantAPICalls: 1,
			},
			{
				name:         "tab and newline padded valid provider without --force",
				args:         []string{"provider", "set", "\tLocal\n"},
				wantProvider: "Local",
				wantAPICalls: 1,
			},
			{
				name:         "padded provider with --force",
				args:         []string{"provider", "set", " Local ", "--force"},
				wantProvider: "Local",
				wantAPICalls: 0,
			},
			{
				name:         "padded provider with tabs and newlines with --force",
				args:         []string{"provider", "set", "\tMeshery\n", "--force"},
				wantProvider: "Meshery",
				wantAPICalls: 0,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				setupContextTestEnv(t)
				resetSetFlags(t)

				httpmock.Activate()
				t.Cleanup(httpmock.DeactivateAndReset)
				httpmock.RegisterResponder(http.MethodGet, "http://localhost:9081/api/providers",
					httpmock.NewStringResponder(http.StatusOK, `{"Local":{"providerName":"Local"}}`))

				b := setupSystemOutCmdTest(t)
				defer b.Reset()
				SystemCmd.SetArgs(tc.args)
				err := SystemCmd.Execute()

				require.NoError(t, err)
				assert.Equal(t, tc.wantAPICalls, httpmock.GetCallCountInfo()["GET http://localhost:9081/api/providers"])
				assertSavedContextProvider(t, "local", tc.wantProvider)
			})
		}
	})
}

func TestSwitchProviderCmdWhitespaceAndTrimming(t *testing.T) {
	t.Run("rejects missing, extra, empty, and whitespace-only arguments via CLI before PreRunE or API calls", func(t *testing.T) {
		for _, tc := range []struct {
			name            string
			args            []string
			wantErrContains string
		}{
			{name: "missing", args: []string{"provider", "switch"}, wantErrContains: "provider not specified"},
			{name: "extra", args: []string{"provider", "switch", "Local", "extra"}, wantErrContains: "too many arguments"},
			{name: "empty", args: []string{"provider", "switch", ""}, wantErrContains: "provider not specified"},
			{name: "single space", args: []string{"provider", "switch", " "}, wantErrContains: "provider not specified"},
			{name: "multiple spaces", args: []string{"provider", "switch", "   "}, wantErrContains: "provider not specified"},
			{name: "mixed whitespace", args: []string{"provider", "switch", " \t\n "}, wantErrContains: "provider not specified"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				setupContextTestEnv(t)
				t.Cleanup(BreakupFunc)

				initialProvider := viper.GetString("contexts.local.provider")

				httpmock.Activate()
				t.Cleanup(httpmock.DeactivateAndReset)
				httpmock.RegisterResponder(http.MethodGet, "http://localhost:9081/api/providers",
					httpmock.NewStringResponder(http.StatusOK, `{"Local":{"providerName":"Local"}}`))

				b := setupSystemOutCmdTest(t)
				defer b.Reset()
				SystemCmd.SetArgs(tc.args)
				err := SystemCmd.Execute()

				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErrContains)
				assert.Equal(t, 0, httpmock.GetCallCountInfo()["GET http://localhost:9081/api/providers"])
				assertSavedContextProvider(t, "local", initialProvider)
			})
		}
	})

	t.Run("RunE rejects blank input and trims padded valid provider", func(t *testing.T) {
		utils.SetupMeshkitLoggerTesting(t, false)
		setupContextTestEnv(t)
		t.Cleanup(BreakupFunc)

		initialProvider := viper.GetString("contexts.local.provider")

		httpmock.Activate()
		t.Cleanup(httpmock.DeactivateAndReset)
		httpmock.RegisterResponder(http.MethodGet, "http://localhost:9081/api/providers",
			httpmock.NewStringResponder(http.StatusOK, `{"Local":{"providerName":"Local"}}`))

		for _, blank := range []string{"", " ", "   ", " \t\n "} {
			err := switchProviderCmd.RunE(switchProviderCmd, []string{blank})
			require.Error(t, err)
			assert.Contains(t, err.Error(), "provider not specified")
			assertSavedContextProvider(t, "local", initialProvider)
		}
		assert.Equal(t, 0, httpmock.GetCallCountInfo()["GET http://localhost:9081/api/providers"])

		captureSwitchCall := func(t *testing.T, stdinInput string, provideStdin bool, arg string) (string, error) {
			t.Helper()
			if provideStdin {
				inR, inW, err := os.Pipe()
				require.NoError(t, err)
				_, err = inW.WriteString(stdinInput)
				require.NoError(t, err)
				require.NoError(t, inW.Close())
				origStdin := os.Stdin
				os.Stdin = inR
				t.Cleanup(func() {
					os.Stdin = origStdin
					_ = inR.Close()
				})
			}

			outR, outW, err := os.Pipe()
			require.NoError(t, err)
			origStdout := os.Stdout
			os.Stdout = outW
			outCh := make(chan string, 1)
			go func() {
				var buf bytes.Buffer
				_, _ = io.Copy(&buf, outR)
				outCh <- buf.String()
			}()
			t.Cleanup(func() {
				os.Stdout = origStdout
				_ = outW.Close()
				_ = outR.Close()
			})

			runErr := switchProviderCmd.RunE(switchProviderCmd, []string{arg})
			_ = outW.Close()
			os.Stdout = origStdout
			return <-outCh, runErr
		}

		for _, tc := range []struct {
			name string
			arg  string
		}{
			{name: "space padded", arg: " Local "},
			{name: "tab and newline padded", arg: "\tLocal\n"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				httpmock.Reset()
				httpmock.RegisterResponder(http.MethodGet, "http://localhost:9081/api/providers",
					httpmock.NewStringResponder(http.StatusOK, `{"Local":{"providerName":"Local"}}`))

				promptOut, err := captureSwitchCall(t, "n\n", true, tc.arg)

				require.Error(t, err)
				assert.Contains(t, err.Error(), "provider switch aborted")
				assert.Contains(t, promptOut, "with provider set to 'Local'.")
				assert.NotContains(t, promptOut, tc.arg)
				assert.Equal(t, 1, httpmock.GetCallCountInfo()["GET http://localhost:9081/api/providers"])
				assertSavedContextProvider(t, "local", initialProvider)
			})
		}

		for _, tc := range []struct {
			name string
			arg  string
		}{
			{name: "padded unknown with spaces", arg: "  bogus  "},
			{name: "padded unknown with tabs and newlines", arg: "\tbogus\n"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				httpmock.Reset()
				httpmock.RegisterResponder(http.MethodGet, "http://localhost:9081/api/providers",
					httpmock.NewStringResponder(http.StatusOK, `{"Local":{"providerName":"Local"}}`))

				promptOut, err := captureSwitchCall(t, "y\n", true, tc.arg)

				require.Error(t, err)
				assert.Contains(t, err.Error(), "Invalid provider")
				assert.Empty(t, promptOut)
				assert.Equal(t, 1, httpmock.GetCallCountInfo()["GET http://localhost:9081/api/providers"])
				assertSavedContextProvider(t, "local", initialProvider)
			})
		}

		for _, tc := range []struct {
			name       string
			arg        string
			silent     bool
			wantPrompt bool
		}{
			{name: "confirmed via stdin persists trimmed provider", arg: " Local ", silent: false, wantPrompt: true},
			{name: "confirmed via --yes persists tab and newline trimmed provider", arg: "\tLocal\n", silent: true, wantPrompt: false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				utils.SetupMeshkitLoggerTesting(t, false)
				setupContextTestEnv(t)
				t.Cleanup(BreakupFunc)

				viper.Set("contexts.local.provider", "None")
				require.NoError(t, viper.WriteConfig())
				assertSavedContextProvider(t, "local", "None")

				origRestart := runSwitchRestart
				restartCalled := false
				restartProvider := ""
				runSwitchRestart = func(_ *cobra.Command, provider string) error {
					restartCalled = true
					restartProvider = provider
					return nil
				}
				t.Cleanup(func() {
					runSwitchRestart = origRestart
				})

				origSilent := utils.SilentFlag
				utils.SilentFlag = tc.silent
				t.Cleanup(func() {
					utils.SilentFlag = origSilent
				})

				httpmock.Reset()
				httpmock.RegisterResponder(http.MethodGet, "http://localhost:9081/api/providers",
					httpmock.NewStringResponder(http.StatusOK, `{"Local":{"providerName":"Local"}}`))

				promptOut, err := captureSwitchCall(t, "y\n", !tc.silent, tc.arg)

				require.NoError(t, err)
				assert.True(t, restartCalled)
				assert.Equal(t, "Local", restartProvider, "the trimmed provider is handed to the restart")
				if tc.wantPrompt {
					assert.Contains(t, promptOut, "with provider set to 'Local'.")
					assert.NotContains(t, promptOut, tc.arg)
				} else {
					assert.Empty(t, promptOut)
				}
				assert.Equal(t, 1, httpmock.GetCallCountInfo()["GET http://localhost:9081/api/providers"])
				// start saves the provider when it starts Meshery; the stubbed
				// restart never starts it.
				assertSavedContextProvider(t, "local", "None")
			})
		}
	})
}

// start saves the provider only after the restart has stopped Meshery. An
// unwritable meshconfig must fail the switch before that, while Meshery still
// runs.
func TestSwitchProviderRejectsUnwritableConfigBeforeRestart(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write a read-only file")
	}
	utils.SetupMeshkitLoggerTesting(t, false)
	setupContextTestEnv(t)
	t.Cleanup(BreakupFunc)

	httpmock.Activate()
	t.Cleanup(httpmock.DeactivateAndReset)
	httpmock.RegisterResponder(http.MethodGet, "http://localhost:9081/api/providers",
		httpmock.NewStringResponder(http.StatusOK, `{"Local":{"providerName":"Local"}}`))

	origRestart := runSwitchRestart
	restartCalled := false
	runSwitchRestart = func(_ *cobra.Command, _ string) error {
		restartCalled = true
		return nil
	}
	t.Cleanup(func() { runSwitchRestart = origRestart })

	origSilent := utils.SilentFlag
	utils.SilentFlag = true
	t.Cleanup(func() { utils.SilentFlag = origSilent })

	require.NoError(t, os.Chmod(viper.ConfigFileUsed(), 0o400))
	t.Cleanup(func() { _ = os.Chmod(viper.ConfigFileUsed(), 0o600) })

	err := switchProviderCmd.RunE(switchProviderCmd, []string{"Local"})

	require.Error(t, err)
	assert.Equal(t, ErrWriteConfigCode, meshkiterrors.GetCode(err))
	assert.False(t, restartCalled, "Meshery was restarted with a meshconfig the provider cannot be saved to")
}

// The provider reaches start through the restart's --provider flag, which
// start saves to the context when it starts Meshery.
func TestSwitchProviderRestartHandsProviderToStart(t *testing.T) {
	origRunE := restartCmd.RunE
	t.Cleanup(func() { restartCmd.RunE = origRunE })
	startProvider := ""
	restartCmd.RunE = func(cmd *cobra.Command, args []string) error {
		return withRestartStartFlags(func() error {
			startProvider = systemStart.Provider
			return nil
		})
	}
	systemRestartFlags.Provider = "Meshery"
	t.Cleanup(func() { systemRestartFlags.Provider = "" })

	require.NoError(t, runSwitchRestart(switchProviderCmd, "Local"))

	assert.Equal(t, "Local", startProvider)
	assert.Equal(t, "Meshery", systemRestartFlags.Provider, "the restart's own --provider is put back")
}

// On a running Kubernetes deployment the restart asks again. Declining it must
// keep the provider the deployment runs with.
func TestSwitchProviderKeepsProviderWhenRestartDeclined(t *testing.T) {
	utils.SetupMeshkitLoggerTesting(t, false)
	setupContextTestEnv(t)
	t.Cleanup(BreakupFunc)

	require.NoError(t, os.WriteFile(viper.ConfigFileUsed(), []byte(`contexts:
  local:
    endpoint: http://localhost:9081
    token: Default
    platform: kubernetes
    provider: Meshery
current-context: local
tokens:
  - name: Default
    location: auth.json
`), 0o600))
	require.NoError(t, viper.ReadInConfig())

	httpmock.Activate()
	t.Cleanup(httpmock.DeactivateAndReset)
	httpmock.RegisterResponder(http.MethodGet, "http://localhost:9081/api/providers",
		httpmock.NewStringResponder(http.StatusOK, `{"Local":{"providerName":"Local"},"Meshery":{"providerName":"Meshery"}}`))
	// The fake cluster below is a real server; let its requests through.
	httpmock.RegisterNoResponder(httpmock.InitialTransport.RoundTrip)

	stdin, answers, err := os.Pipe()
	require.NoError(t, err)
	origStdin, origSilent := os.Stdin, utils.SilentFlag
	os.Stdin, utils.SilentFlag = stdin, false
	t.Cleanup(func() {
		os.Stdin, utils.SilentFlag = origStdin, origSilent
		_ = stdin.Close()
	})

	// A cluster where Meshery is running. The restart lists the deployments
	// between the two prompts, so that is when the second answer is typed.
	var once sync.Once
	var listed atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() {
			listed.Store(true)
			_, _ = io.WriteString(answers, "n\n")
			_ = answers.Close()
		})
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"kind":"DeploymentList","apiVersion":"apps/v1","items":[{"metadata":{"name":"meshery"}}]}`)
	}))
	t.Cleanup(server.Close)

	home := t.TempDir()
	kubeconfig := filepath.Join(home, ".kube", "config")
	require.NoError(t, os.MkdirAll(filepath.Dir(kubeconfig), 0o700))
	require.NoError(t, os.WriteFile(kubeconfig, []byte(`apiVersion: v1
kind: Config
clusters:
- name: fake
  cluster:
    server: `+server.URL+`
users:
- name: fake
  user: {}
contexts:
- name: fake
  context:
    cluster: fake
    user: fake
current-context: fake
`), 0o600))
	t.Setenv("KUBECONFIG", kubeconfig)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	_, err = io.WriteString(answers, "y\n")
	require.NoError(t, err)

	require.NoError(t, switchProviderCmd.RunE(switchProviderCmd, []string{"Local"}))
	require.True(t, listed.Load(), "the restart never checked whether Meshery is running")
	assertSavedContextProvider(t, "local", "Meshery")
}

func TestResetProviderCmd(t *testing.T) {
	setupContextTestEnv(t)
	t.Cleanup(BreakupFunc)

	tests := []struct {
		name          string
		args          []string
		expectedError string
		expectError   bool
	}{
		{
			name:        "given no arguments when provider reset then succeed",
			args:        []string{"provider", "reset"},
			expectError: false,
		},
		{
			name:          "given extra positional arguments when provider reset then throw error",
			args:          []string{"provider", "reset", "extra-arg"},
			expectError:   true,
			expectedError: "too many arguments specified",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := utils.SetupMeshkitLoggerTesting(t, false)
			SystemCmd.SetOut(b)
			if !tt.expectError {
				viper.Set("contexts.local.provider", "Meshery")
				require.NoError(t, viper.WriteConfig())
				assertSavedContextProvider(t, "local", "Meshery")
			}
			SystemCmd.SetArgs(tt.args)
			err := SystemCmd.Execute()

			if tt.expectError {
				if assert.Error(t, err) {
					assert.Contains(t, err.Error(), tt.expectedError)
				}
			} else {
				assert.NoError(t, err)
				assertSavedContextProvider(t, "local", "")
			}
			BreakupFunc()
		})
	}
}
