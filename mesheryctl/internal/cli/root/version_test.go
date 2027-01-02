package root

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ghodss/yaml"
	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/constants"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVersionCmdArgs(t *testing.T) {
	tests := []struct {
		Name          string
		Args          []string
		ExpectError   bool
		ExpectedError error
	}{
		{
			Name:        "valid with no positional arguments",
			Args:        []string{},
			ExpectError: false,
		},
		{
			Name:          "invalid with unexpected positional argument",
			Args:          []string{"unexpected-arg"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("this command does not accept positional arguments\n\n%s", versionUsageMsg)),
		},
		{
			Name:          "invalid with multiple unexpected positional arguments",
			Args:          []string{"arg1", "arg2"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("this command does not accept positional arguments\n\n%s", versionUsageMsg)),
		},
	}

	for _, tt := range tests {
		t.Run(tt.Name, func(t *testing.T) {
			err := versionCmd.Args(versionCmd, tt.Args)
			if tt.ExpectError {
				assert.Error(t, err)
				utils.AssertMeshkitErrorsEqual(t, err, tt.ExpectedError)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

const (
	// The local context in pkg/utils/TestConfig.yaml points at this endpoint.
	versionTestServerURL = "http://localhost:9081/api/system/version"
	// The default table checks for the latest mesheryctl release; keep it offline.
	versionTestLatestReleaseURL = "https://docs.meshery.io/project/releases/latest"
)

// setupVersionTest loads the shared test meshconfig into mctlCfg, activates
// HTTP mocking, and returns the buffer that log and error output is written to.
func setupVersionTest(t *testing.T) *bytes.Buffer {
	t.Helper()

	// utils.SetupContextEnv resolves the shared fixture four levels up, which
	// suits command groups such as root/design; this package is one level
	// higher, so point at the fixture directly. Copy it first so the command
	// under test never writes to the shared file.
	fixture := filepath.Join("..", "..", "..", "pkg", "utils", "TestConfig.yaml")
	utils.SetupCustomContextEnv(t, utils.CopyMeshconfigFixture(t, fixture))
	var err error
	mctlCfg, err = config.GetMesheryCtl(viper.GetViper())
	require.NoError(t, err)

	httpmock.Activate()
	t.Cleanup(httpmock.DeactivateAndReset)
	httpmock.RegisterResponder(http.MethodGet, versionTestLatestReleaseURL,
		httpmock.NewStringResponder(http.StatusOK, "v0.0.0"))

	// Warnings go to the logger's regular output and errors to its error
	// output (stderr by default), so collect both in one buffer.
	logs := utils.SetupMeshkitLoggerTesting(t, false)
	utils.Log.UpdateErrorLogOutput(logs)
	t.Cleanup(func() { utils.Log.UpdateErrorLogOutput(os.Stderr) })
	return logs
}

// captureVersionStdout returns what fn writes to stdout, where the version
// table is printed.
func captureVersionStdout(t *testing.T, fn func()) string {
	t.Helper()

	r, w, err := os.Pipe()
	require.NoError(t, err)

	stdout := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout = stdout }()

	out := make(chan string, 1)
	go func() {
		var buf bytes.Buffer
		_, _ = io.Copy(&buf, r)
		out <- buf.String()
	}()
	// Close the pipe writer even if fn panics, so the reader goroutine
	// finishes instead of hanging the test on <-out.
	defer func() { _ = w.Close() }()

	fn()
	_ = w.Close()
	got := <-out
	_ = r.Close()
	return got
}

func TestVersionCmd(t *testing.T) {
	tests := []struct {
		name        string
		responder   httpmock.Responder
		wantStdout  []string
		notInStdout []string
		wantLog     string
	}{
		{
			name: "given server returns its version when version then show server build and commit sha",
			responder: httpmock.NewStringResponder(http.StatusOK,
				`{"build":"v0.8.200","commitsha":"abc1234","release_channel":"stable"}`),
			wantStdout:  []string{"Client", "Server", "v0.8.200", "abc1234"},
			notInStdout: []string{"unavailable"},
		},
		{
			name:       "given server is unreachable when version then show server version as unavailable",
			responder:  httpmock.NewErrorResponder(errors.New("connection refused")),
			wantStdout: []string{"Client", "Server", "unavailable"},
			wantLog:    "Unable to communicate with Meshery server",
		},
		{
			name:       "given server returns invalid JSON when version then show server version as unavailable",
			responder:  httpmock.NewStringResponder(http.StatusOK, `not json`),
			wantStdout: []string{"Client", "Server", "unavailable"},
			wantLog:    "Error processing json API data",
		},
		{
			name:       "given server returns 500 Internal Server Error when version then show server version as unavailable and log status error",
			responder:  httpmock.NewStringResponder(http.StatusInternalServerError, `{"error":"internal error"}`),
			wantStdout: []string{"Client", "Server", "unavailable"},
			wantLog:    "Server returned with status code: 500",
		},
		{
			name:       "given server returns 502 Bad Gateway when version then show server version as unavailable and log status error",
			responder:  httpmock.NewStringResponder(http.StatusBadGateway, `<html>502 Bad Gateway</html>`),
			wantStdout: []string{"Client", "Server", "unavailable"},
			wantLog:    "Server returned with status code: 502",
		},
		{
			name:       "given server returns 401 Unauthorized when version then show server version as unavailable and log status error",
			responder:  httpmock.NewStringResponder(http.StatusUnauthorized, `{"message":"Unauthorized"}`),
			wantStdout: []string{"Client", "Server", "unavailable"},
			wantLog:    "Server returned with status code: 401",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := setupVersionTest(t)
			httpmock.RegisterResponder(http.MethodGet, versionTestServerURL, tt.responder)

			stdout := captureVersionStdout(t, func() {
				require.NoError(t, versionCmd.RunE(versionCmd, nil))
			})

			assert.Equal(t, 1, httpmock.GetCallCountInfo()["GET "+versionTestLatestReleaseURL])
			for _, want := range tt.wantStdout {
				assert.Contains(t, stdout, want)
			}
			for _, notWant := range tt.notInStdout {
				assert.NotContains(t, stdout, notWant)
			}
			if tt.wantLog != "" {
				assert.Contains(t, logs.String(), tt.wantLog)
			}
			assert.Equal(t, 1, httpmock.GetCallCountInfo()["GET "+versionTestServerURL],
				"version should query the server exactly once")
		})
	}
}

// A context with no endpoint still has a client version worth printing, so the
// endpoint error is reported after the output instead of replacing it.
func TestVersionWithoutEndpointStillShowsClientVersion(t *testing.T) {
	logs := setupVersionTest(t)

	ctx := mctlCfg.Contexts[mctlCfg.CurrentContext]
	ctx.Endpoint = ""
	mctlCfg.Contexts[mctlCfg.CurrentContext] = ctx

	var runErr error
	stdout := captureVersionStdout(t, func() {
		runErr = versionCmd.RunE(versionCmd, nil)
	})

	require.Error(t, runErr)
	assert.Contains(t, runErr.Error(), "no endpoint")
	assert.Contains(t, stdout, "Client")
	assert.Contains(t, stdout, "unavailable")
	assert.Equal(t, 0, httpmock.GetCallCountInfo()["GET "+versionTestServerURL],
		"version must not call the server without an endpoint")
	assert.NotContains(t, logs.String(), "Unable to communicate with Meshery server")
	assert.Equal(t, 0, httpmock.GetCallCountInfo()["GET "+versionTestLatestReleaseURL],
		"a broken context must not trigger the new-release check")
}

func TestVersionStructuredOutput(t *testing.T) {
	for _, tt := range []struct {
		name                 string
		args                 []string
		responder            httpmock.Responder
		wantVersion, wantSHA string
	}{
		{"json", []string{"-o", "json"}, httpmock.NewStringResponder(200, `{"build":"v1.0.0","commitsha":"abc1234"}`), "v1.0.0", "abc1234"},
		{"yaml", []string{"--output-format", "yaml"}, httpmock.NewStringResponder(200, `{"build":"v1.0.0","commitsha":"abc1234"}`), "v1.0.0", "abc1234"},
		{"unavailable", []string{"-o", "json"}, httpmock.NewErrorResponder(errors.New("offline")), "unavailable", "unavailable"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			setupVersionTest(t)
			defer utils.ResetCommandFlags(versionCmd, t)
			httpmock.RegisterResponder(http.MethodGet, versionTestServerURL, tt.responder)
			var out bytes.Buffer
			versionCmd.SetOut(&out)
			defer versionCmd.SetOut(nil)
			require.NoError(t, versionCmd.ParseFlags(tt.args))
			require.NoError(t, versionCmd.PreRunE(versionCmd, nil))
			require.NoError(t, versionCmd.RunE(versionCmd, nil))

			var got map[string]map[string]string
			if tt.name == "yaml" {
				require.NoError(t, yaml.Unmarshal(out.Bytes(), &got))
			} else {
				require.NoError(t, json.Unmarshal(out.Bytes(), &got))
			}
			require.Equal(t, map[string]map[string]string{
				"client": {"version": constants.GetMesheryctlVersion(), "git_sha": constants.GetMesheryctlCommitsha()},
				"server": {"version": tt.wantVersion, "git_sha": tt.wantSHA},
			}, got)
			require.Zero(t, httpmock.GetCallCountInfo()["GET "+versionTestLatestReleaseURL])
		})
	}
}

func TestVersionRejectsUnsupportedFormat(t *testing.T) {
	setupVersionTest(t)
	defer utils.ResetCommandFlags(versionCmd, t)
	require.NoError(t, versionCmd.ParseFlags([]string{"-o", "xml"}))
	require.ErrorContains(t, versionCmd.PreRunE(versionCmd, nil), "choose table, json, or yaml")
	require.Zero(t, httpmock.GetTotalCallCount())
}

// TestVersionStructuredOutputRejectsInvalidConfigWithoutPrompt pins the
// structured-output contract scripts rely on: an unreadable config must fail
// with the processing-config error instead of falling back to the interactive
// "generate a new config" prompt, which would hang a non-interactive run.
func TestVersionStructuredOutputRejectsInvalidConfigWithoutPrompt(t *testing.T) {
	setupVersionTest(t)
	defer utils.ResetCommandFlags(versionCmd, t)

	// Corrupt the loaded config so config.GetMesheryCtl fails to unmarshal.
	viper.Set("contexts", "not-a-map")

	// If the command regresses to prompting, it reads os.Stdin. Give it an
	// already-closed pipe so the regression fails fast instead of hanging,
	// and capture stdout to detect the prompt itself.
	origStdin := os.Stdin
	stdinReader, stdinWriter, err := os.Pipe()
	require.NoError(t, err)
	require.NoError(t, stdinWriter.Close())
	os.Stdin = stdinReader
	defer func() {
		os.Stdin = origStdin
		_ = stdinReader.Close()
	}()

	require.NoError(t, versionCmd.ParseFlags([]string{"-o", "json"}))

	var preRunErr error
	stdout := captureVersionStdout(t, func() {
		preRunErr = versionCmd.PreRunE(versionCmd, nil)
	})

	require.Error(t, preRunErr)
	require.Equal(t, ErrProcessingConfigCode, meshkiterrors.GetCode(preRunErr))
	require.NotContains(t, stdout, "[y/n]", "structured output must not prompt for input")
	require.Zero(t, httpmock.GetTotalCallCount())
}

// The prompt for an outdated config must regenerate the config file the
// command loaded: the --config file when one is given, otherwise the default.
// A valid default config must be left alone when --config names another file.
func TestVersionRegeneratesTheActiveConfigFile(t *testing.T) {
	const outdatedConfig = `contexts:
  - name: staging
    endpoint: http://staging.example:9081
current-context: staging
`
	const validDefaultConfig = `contexts:
    local:
        endpoint: http://localhost:9081
        token: default
        platform: kubernetes
        channel: stable
        version: latest
    production:
        endpoint: https://meshery.prod.example:9081
        token: default
        platform: kubernetes
        channel: stable
        version: latest
current-context: production
tokens:
    - name: default
      location: auth.json
`

	const outdatedJSONConfig = `{"contexts":[{"name":"staging","endpoint":"http://staging.example:9081"}],"current-context":"staging"}`

	tests := []struct {
		name           string
		withConfigFlag bool
		activeFile     string
		outdated       string
	}{
		{
			name:           "given --config names an outdated file when the user accepts then that file is regenerated and the default config is untouched",
			withConfigFlag: true,
			activeFile:     "old-format.yaml",
			outdated:       outdatedConfig,
		},
		{
			name:           "given --config names an outdated JSON file when the user accepts then that file is regenerated",
			withConfigFlag: true,
			activeFile:     "old-format.json",
			outdated:       outdatedJSONConfig,
		},
		{
			name:           "given the default config is outdated when the user accepts then the default config is regenerated",
			withConfigFlag: false,
			outdated:       outdatedConfig,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			origDefaultConfigPath := utils.DefaultConfigPath
			origCfgFile := utils.CfgFile
			origStdin := os.Stdin
			origMctlCfg := mctlCfg
			origOutputFormat := versionOutputFormat
			t.Cleanup(func() {
				utils.DefaultConfigPath = origDefaultConfigPath
				utils.CfgFile = origCfgFile
				os.Stdin = origStdin
				mctlCfg = origMctlCfg
				versionOutputFormat = origOutputFormat
				viper.Reset()
			})
			utils.SetupMeshkitLoggerTesting(t, false)

			defaultPath := filepath.Join(t.TempDir(), "config.yaml")
			activePath := defaultPath
			if tt.withConfigFlag {
				require.NoError(t, os.WriteFile(defaultPath, []byte(validDefaultConfig), 0o600))
				activePath = filepath.Join(t.TempDir(), tt.activeFile)
			}
			require.NoError(t, os.WriteFile(activePath, []byte(tt.outdated), 0o600))

			// What the root command does for `mesheryctl --config <activePath>`.
			utils.DefaultConfigPath = defaultPath
			utils.CfgFile = activePath
			viper.Reset()
			viper.SetConfigFile(activePath)
			require.NoError(t, viper.ReadInConfig())
			versionOutputFormat = "table"

			// Answer "y" to the prompt.
			stdinReader, stdinWriter, err := os.Pipe()
			require.NoError(t, err)
			_, err = stdinWriter.WriteString("y\n")
			require.NoError(t, err)
			require.NoError(t, stdinWriter.Close())
			os.Stdin = stdinReader
			t.Cleanup(func() { _ = stdinReader.Close() })

			var preRunErr error
			_ = captureVersionStdout(t, func() {
				preRunErr = versionCmd.PreRunE(versionCmd, nil)
			})
			require.NoError(t, preRunErr)

			// The active file now holds a valid default config.
			regenerated := viper.New()
			regenerated.SetConfigFile(activePath)
			require.NoError(t, regenerated.ReadInConfig())
			regeneratedCfg, err := config.GetMesheryCtl(regenerated)
			require.NoError(t, err)
			assert.Equal(t, "local", regeneratedCfg.CurrentContext)
			assert.Contains(t, regeneratedCfg.Contexts, "local")
			require.NotNil(t, mctlCfg)
			assert.Equal(t, "local", mctlCfg.CurrentContext)

			// The outdated content is kept next to it.
			backupPath := strings.TrimSuffix(activePath, filepath.Ext(activePath)) + ".bak.yaml"
			backup, err := os.ReadFile(backupPath)
			require.NoError(t, err)
			assert.Equal(t, tt.outdated, string(backup))

			if tt.withConfigFlag {
				defaultConfig, err := os.ReadFile(defaultPath)
				require.NoError(t, err)
				assert.Equal(t, validDefaultConfig, string(defaultConfig), "the default config must not change when --config names another file")
				_, err = os.Stat(strings.TrimSuffix(defaultPath, filepath.Ext(defaultPath)) + ".bak.yaml")
				assert.True(t, os.IsNotExist(err), "the default config must not be backed up when --config names another file")
			}
		})
	}
}
