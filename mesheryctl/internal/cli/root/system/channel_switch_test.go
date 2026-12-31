package system

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeCluster changes how the cluster of restartOnCluster answers.
type fakeCluster struct {
	// onList runs when the restart lists the deployments.
	onList func()
}

// restartOnCluster sets up a Kubernetes context whose cluster runs Meshery,
// and answers the prompts on stdin: answers up front, then restartAnswer once
// the restart lists the deployments, which is just before it asks to delete
// them. stdin ends after that. It returns whether the cluster was asked for
// the deployments, and the log output.
func restartOnCluster(t *testing.T, answers, restartAnswer string, cluster fakeCluster) (*atomic.Bool, *bytes.Buffer) {
	t.Helper()
	logs := utils.SetupMeshkitLoggerTesting(t, false)
	setupContextTestEnv(t)
	t.Cleanup(BreakupFunc)

	require.NoError(t, os.WriteFile(viper.ConfigFileUsed(), []byte(`contexts:
  local:
    endpoint: http://localhost:9081
    token: Default
    platform: kubernetes
    channel: stable
    version: latest
current-context: local
tokens:
  - name: Default
    location: auth.json
`), 0o600))
	require.NoError(t, viper.ReadInConfig())

	stdin, input, err := os.Pipe()
	require.NoError(t, err)
	origStdin, origSilent := os.Stdin, utils.SilentFlag
	os.Stdin, utils.SilentFlag = stdin, false
	t.Cleanup(func() {
		os.Stdin, utils.SilentFlag = origStdin, origSilent
		_ = stdin.Close()
	})

	var once sync.Once
	var listed atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() {
			listed.Store(true)
			if cluster.onList != nil {
				cluster.onList()
			}
			_, _ = io.WriteString(input, restartAnswer)
			_ = input.Close()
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

	_, err = io.WriteString(input, answers)
	require.NoError(t, err)
	return &listed, logs
}

func savedContextChannel(t *testing.T, contextName string) (string, string) {
	t.Helper()
	saved := viper.New()
	saved.SetConfigFile(viper.ConfigFileUsed())
	require.NoError(t, saved.ReadInConfig())
	return saved.GetString("contexts." + contextName + ".channel"), saved.GetString("contexts." + contextName + ".version")
}

func assertSavedChannel(t *testing.T, channel, version string) {
	t.Helper()
	savedChannel, savedVersion := savedContextChannel(t, "local")
	assert.Equal(t, channel, savedChannel)
	assert.Equal(t, version, savedVersion)
}

// When the channel cannot be set back, the switch says the config and the
// cluster now disagree, and keeps why the restart did not run.
func TestSwitchChannelReportsChannelItCannotKeep(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write a read-only file")
	}
	listed, logs := restartOnCluster(t, "y\n", "n\n", fakeCluster{onList: func() {
		// The new channel is saved by now; make the config read-only
		// before the switch tries to put the old one back.
		// This runs on the fake cluster's goroutine, so no require here.
		if err := os.Chmod(viper.ConfigFileUsed(), 0o400); err != nil {
			t.Errorf("make the config read-only: %v", err)
		}
	}})
	t.Cleanup(func() { _ = os.Chmod(viper.ConfigFileUsed(), 0o600) })

	err := switchCmd.RunE(switchCmd, []string{"edge"})

	require.Error(t, err)
	assert.Equal(t, ErrWriteConfigCode, meshkiterrors.GetCode(err))
	assert.Contains(t, err.Error(), errRestartAborted.Error(), "the reason the restart did not run is lost")
	require.True(t, listed.Load(), "the restart never checked whether Meshery is running")
	assertSavedChannel(t, "edge", "latest")
	assert.Contains(t, logs.String(), "could not be set back to stable-latest")
	assert.Contains(t, logs.String(), "mesheryctl system channel set stable -c local")
	assert.NotContains(t, logs.String(), "Channel restored to")
}

// The restart prompt can stay open while something else edits the config.
// Putting the channel back must keep those edits: only the channel and the
// version go back.
func TestSwitchChannelKeepsConfigEditsMadeDuringThePrompt(t *testing.T) {
	listed, _ := restartOnCluster(t, "y\n", "n\n", fakeCluster{onList: func() {
		// This runs on the fake cluster's goroutine, so no require here.
		edit := viper.New()
		edit.SetConfigFile(viper.ConfigFileUsed())
		if err := edit.ReadInConfig(); err != nil {
			t.Errorf("read the config: %v", err)
			return
		}
		edit.Set("contexts.local.endpoint", "http://changed:9081")
		edit.Set("contexts.other", map[string]interface{}{"endpoint": "http://other:9081", "token": "Default", "platform": "docker", "channel": "edge", "version": "latest"})
		if err := edit.WriteConfig(); err != nil {
			t.Errorf("write the config: %v", err)
		}
	}})

	require.NoError(t, switchCmd.RunE(switchCmd, []string{"edge"}))
	require.True(t, listed.Load(), "the restart never checked whether Meshery is running")
	assertSavedChannel(t, "stable", "latest")
	saved := viper.New()
	saved.SetConfigFile(viper.ConfigFileUsed())
	require.NoError(t, saved.ReadInConfig())
	assert.Equal(t, "http://changed:9081", saved.GetString("contexts.local.endpoint"), "the rollback undid an edit to the endpoint")
	assert.Equal(t, "http://other:9081", saved.GetString("contexts.other.endpoint"), "the rollback dropped a context added meanwhile")
}

// A config passed with --config can be in any format the CLI reads, which it
// picks from the file extension.
func TestSwitchChannelRestoresTOMLConfig(t *testing.T) {
	listed, _ := restartOnCluster(t, "y\n", "n\n", fakeCluster{})
	configFile := filepath.Join(t.TempDir(), "mesh.toml")
	require.NoError(t, os.WriteFile(configFile, []byte(`current-context = "local"

[contexts.local]
endpoint = "http://localhost:9081"
token = "Default"
platform = "kubernetes"
channel = "stable"
version = "latest"

[[tokens]]
name = "Default"
location = "auth.json"
`), 0o600))
	viper.SetConfigFile(configFile)
	require.NoError(t, viper.ReadInConfig())

	require.NoError(t, switchCmd.RunE(switchCmd, []string{"edge"}))
	require.True(t, listed.Load(), "the restart never checked whether Meshery is running")
	assertSavedChannel(t, "stable", "latest")
}

// If the context was deleted while the prompt was open, there is nothing to
// set back, and printing a set-back command would change another context.
func TestSwitchChannelDoesNotSuggestSetBackForDeletedContext(t *testing.T) {
	listed, logs := restartOnCluster(t, "y\n", "n\n", fakeCluster{onList: func() {
		// This runs on the fake cluster's goroutine, so no require here.
		// Another command deleted the context and moved to another one.
		if err := os.WriteFile(viper.ConfigFileUsed(), []byte(`contexts:
  other:
    endpoint: http://other:9081
    token: Default
    platform: docker
    channel: edge
    version: latest
current-context: other
tokens:
  - name: Default
    location: auth.json
`), 0o600); err != nil {
			t.Errorf("write the config: %v", err)
		}
	}})

	err := switchCmd.RunE(switchCmd, []string{"edge"})

	require.Error(t, err)
	assert.Equal(t, ErrWriteConfigCode, meshkiterrors.GetCode(err))
	assert.Contains(t, err.Error(), "no longer in the config")
	require.True(t, listed.Load(), "the restart never checked whether Meshery is running")
	assert.NotContains(t, logs.String(), "mesheryctl system channel set")
	saved := viper.New()
	saved.SetConfigFile(viper.ConfigFileUsed())
	require.NoError(t, saved.ReadInConfig())
	assert.Equal(t, "edge", saved.GetString("contexts.other.channel"), "the rollback changed another context")
}

func TestRestartDeclinedIsNotAnError(t *testing.T) {
	listed, _ := restartOnCluster(t, "", "n\n", fakeCluster{})

	require.NoError(t, restartCmd.RunE(restartCmd, nil))
	require.True(t, listed.Load(), "the restart never checked whether Meshery is running")
}

func TestRestartPromptWithoutAnswerKeepsItsError(t *testing.T) {
	listed, _ := restartOnCluster(t, "", "", fakeCluster{})

	err := restartCmd.RunE(restartCmd, nil)

	require.Error(t, err)
	assert.Equal(t, utils.ErrReadInputCode, meshkiterrors.GetCode(err))
	require.True(t, listed.Load(), "the restart never checked whether Meshery is running")
}

// The set-back command must name the config file the switch used, so that
// copying it does not change the default config instead.
func TestChannelSetBackCommand(t *testing.T) {
	origDefault, origTemp := utils.DefaultConfigPath, tempContext
	t.Cleanup(func() {
		utils.DefaultConfigPath, tempContext = origDefault, origTemp
		viper.Reset()
	})
	stable := config.Context{Channel: "stable", Version: "latest"}
	pinned := config.Context{Channel: "stable", Version: "v0.8.1"}

	for _, tc := range []struct {
		name, configFile, temp string
		ctx                    config.Context
		want                   string
	}{
		{name: "default config", configFile: "/home/u/.meshery/config.yaml", ctx: stable, want: "mesheryctl system channel set stable -c local"},
		{name: "pinned version", configFile: "/home/u/.meshery/config.yaml", ctx: pinned, want: "mesheryctl system channel set stable-v0.8.1 -c local"},
		{name: "other context", configFile: "/home/u/.meshery/config.yaml", temp: "staging cluster", ctx: stable, want: "mesheryctl system channel set stable -c " + utils.ShellQuote("staging cluster")},
		{name: "other config file", configFile: "/tmp/my configs/meshery.yaml", ctx: stable, want: "mesheryctl system channel set stable -c local --config " + utils.ShellQuote("/tmp/my configs/meshery.yaml")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			utils.DefaultConfigPath = "/home/u/.meshery/config.yaml"
			viper.Reset()
			viper.SetConfigFile(tc.configFile)
			tempContext = tc.temp
			name := "local"
			if tc.temp != "" {
				name = tc.temp
			}
			assert.Equal(t, tc.want, channelSetBackCommand(tc.ctx, name))
		})
	}
}

// The retry hint is printed for the user to copy, so it names the config
// file the switch used and keeps the context name one word.
func TestStartRetryCommand(t *testing.T) {
	origDefault := utils.DefaultConfigPath
	t.Cleanup(func() {
		utils.DefaultConfigPath = origDefault
		viper.Reset()
	})
	utils.DefaultConfigPath = "/home/u/.meshery/config.yaml"

	viper.Reset()
	viper.SetConfigFile("/home/u/.meshery/config.yaml")
	assert.Equal(t, "mesheryctl system start --context "+utils.ShellQuote("staging cluster"), startRetryCommand("staging cluster"))

	viper.Reset()
	viper.SetConfigFile("/tmp/my configs/meshery.yaml")
	assert.Equal(t, "mesheryctl system start --context local --config "+utils.ShellQuote("/tmp/my configs/meshery.yaml"), startRetryCommand("local"))
}
