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

// TestVersionRecoversTheConfigFileInUse pins that answering "y" to the
// "generate a new config file" prompt resets the file that failed to load:
// the one given with --config, the default one without it, and the default
// one when no file is in use at all. A file that is not the target, such as
// the default config next to a --config file, is left alone.
func TestVersionRecoversTheConfigFileInUse(t *testing.T) {
	const broken = "contexts: not-a-map\n"
	// loadFile loads path the way initConfig does for --config <path>.
	loadFile := func(t *testing.T, path string) {
		t.Helper()
		require.NoError(t, os.WriteFile(path, []byte(broken), 0o600))
		utils.CfgFile = path
		viper.SetConfigFile(path)
		require.NoError(t, viper.ReadInConfig())
	}
	tests := []struct {
		name string
		// load makes viper hold a config that config.GetMesheryCtl cannot
		// unmarshal, and returns the path the recovery must reset.
		load func(t *testing.T, defaultPath string) string
	}{
		{
			name: "--config file",
			load: func(t *testing.T, _ string) string {
				path := filepath.Join(t.TempDir(), "old-format.yaml")
				loadFile(t, path)
				return path
			},
		},
		{
			name: "--config file ending in .yml",
			load: func(t *testing.T, _ string) string {
				path := filepath.Join(t.TempDir(), "old-format.yml")
				loadFile(t, path)
				return path
			},
		},
		{
			name: "default config file",
			load: func(t *testing.T, defaultPath string) string {
				loadFile(t, defaultPath)
				return defaultPath
			},
		},
		{
			name: "no config file in use falls back to the default path",
			load: func(t *testing.T, defaultPath string) string {
				utils.CfgFile = ""
				viper.Reset()
				viper.SetConfigType("yaml")
				require.NoError(t, viper.ReadConfig(strings.NewReader(broken)))
				require.Empty(t, viper.ConfigFileUsed())
				return defaultPath
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setupVersionTest(t)
			defer utils.ResetCommandFlags(versionCmd, t)

			defaultPath := utils.DefaultConfigPath
			defaultBefore, err := os.ReadFile(defaultPath)
			require.NoError(t, err)
			target := tt.load(t, defaultPath)
			targetBefore, err := os.ReadFile(target)
			require.NoError(t, err)

			stdout, preRunErr := runVersionPreRunAnswering(t, "y")
			require.NoError(t, preRunErr)
			require.Contains(t, stdout, "[y/n]")

			// The target was backed up and regenerated into a usable config.
			backup, err := os.ReadFile(backupPathOf(target))
			require.NoError(t, err)
			require.Equal(t, string(targetBefore), string(backup))
			assertRecoveredConfig(t, target)

			// Any other default config is untouched and got no backup file.
			if target != defaultPath {
				defaultAfter, err := os.ReadFile(defaultPath)
				require.NoError(t, err)
				require.Equal(t, string(defaultBefore), string(defaultAfter))
				require.NoFileExists(t, backupPathOf(defaultPath))
			}
		})
	}
}

// TestVersionLeavesANonYAMLConfigFileAlone pins that a --config file in
// another format is refused before the prompt and before anything is
// changed, because the regenerated config can only be written as YAML.
func TestVersionLeavesANonYAMLConfigFileAlone(t *testing.T) {
	logs := setupVersionTest(t)
	defer utils.ResetCommandFlags(versionCmd, t)

	defaultPath := utils.DefaultConfigPath
	defaultBefore, err := os.ReadFile(defaultPath)
	require.NoError(t, err)

	custom := filepath.Join(t.TempDir(), "old-format.json")
	oldContent := `{"contexts": "not-a-map"}`
	require.NoError(t, os.WriteFile(custom, []byte(oldContent), 0o600))
	utils.CfgFile = custom
	viper.SetConfigFile(custom)
	require.NoError(t, viper.ReadInConfig())

	stdout, preRunErr := runVersionPreRunAnswering(t, "y")
	require.Error(t, preRunErr)
	require.Equal(t, ErrProcessingConfigCode, meshkiterrors.GetCode(preRunErr))
	description := meshkiterrors.GetLDescription(preRunErr)
	require.Contains(t, description, custom+" is not a YAML file")
	require.Contains(t, description, "contexts", "the parse error is part of the message")
	require.NotContains(t, stdout, "[y/n]", "a file that cannot be regenerated must not prompt")
	require.NotContains(t, logs.String(), "Error processing config", "the refusal is the only error")

	// Neither file was changed, and no backup was made.
	got, err := os.ReadFile(custom)
	require.NoError(t, err)
	require.Equal(t, oldContent, string(got))
	require.NoFileExists(t, backupPathOf(custom))
	defaultAfter, err := os.ReadFile(defaultPath)
	require.NoError(t, err)
	require.Equal(t, string(defaultBefore), string(defaultAfter))
}

// runVersionPreRunAnswering runs the version command's PreRunE with answer
// on stdin and returns what it printed and returned.
func runVersionPreRunAnswering(t *testing.T, answer string) (string, error) {
	t.Helper()

	origStdin := os.Stdin
	stdinReader, stdinWriter, err := os.Pipe()
	require.NoError(t, err)
	_, err = stdinWriter.WriteString(answer + "\n")
	require.NoError(t, err)
	require.NoError(t, stdinWriter.Close())
	os.Stdin = stdinReader
	t.Cleanup(func() {
		os.Stdin = origStdin
		_ = stdinReader.Close()
	})

	var preRunErr error
	stdout := captureVersionStdout(t, func() {
		preRunErr = versionCmd.PreRunE(versionCmd, nil)
	})
	return stdout, preRunErr
}

// backupPathOf is where utils.BackupConfigFile moves path.
func backupPathOf(path string) string {
	return strings.TrimSuffix(path, filepath.Ext(path)) + ".bak.yaml"
}

// assertRecoveredConfig loads path the way mesheryctl does on its next run
// and checks that the template token and the "local" context are in it and
// that "local" is the current context.
func assertRecoveredConfig(t *testing.T, path string) {
	t.Helper()

	v := viper.New()
	v.SetConfigFile(path)
	require.NoError(t, v.ReadInConfig())
	cfg, err := config.GetMesheryCtl(v)
	require.NoError(t, err)

	require.Equal(t, "local", cfg.CurrentContext)
	local, ok := cfg.Contexts["local"]
	require.True(t, ok, "the regenerated config has no local context")
	require.Equal(t, utils.TemplateContext.Endpoint, local.Endpoint)
	require.Equal(t, utils.TemplateContext.Platform, local.Platform)
	require.Equal(t, utils.TemplateContext.Token, local.Token)
	require.Contains(t, cfg.Tokens, utils.TemplateToken)

	current, err := cfg.GetCurrentContext()
	require.NoError(t, err)
	require.Equal(t, local.Endpoint, current.Endpoint)
}
