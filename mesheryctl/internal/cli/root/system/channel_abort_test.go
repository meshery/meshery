package system

import (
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
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSwitchKeepsChannelWhenRestartDeclined(t *testing.T) {
	setupContextTestEnv(t)
	t.Cleanup(BreakupFunc)
	utils.SetupMeshkitLoggerTesting(t, false)

	// A meshconfig with one Kubernetes context on the stable channel.
	require.NoError(t, os.WriteFile(viper.ConfigFileUsed(), []byte(`contexts:
  local:
    endpoint: http://localhost:9081
    token: Default
    platform: kubernetes
    channel: stable
    version: v0.8.0
current-context: local
tokens:
  - name: Default
    location: auth.json
`), 0600))
	require.NoError(t, viper.ReadInConfig())

	stdin, answers, err := os.Pipe()
	require.NoError(t, err)
	oldStdin, oldSilent := os.Stdin, utils.SilentFlag
	os.Stdin, utils.SilentFlag = stdin, false
	t.Cleanup(func() { os.Stdin, utils.SilentFlag = oldStdin, oldSilent })

	// Fake cluster where Meshery is running. It is queried between the two
	// prompts, so that is when the "no" gets typed.
	var once sync.Once
	var asked atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() {
			asked.Store(true)
			_, _ = io.WriteString(answers, "n\n")
			_ = answers.Close()
		})
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"kind":"DeploymentList","apiVersion":"apps/v1","items":[{"metadata":{"name":"meshery"}}]}`)
	}))
	t.Cleanup(server.Close)

	home := t.TempDir()
	kubeconfig := filepath.Join(home, ".kube", "config")
	require.NoError(t, os.MkdirAll(filepath.Dir(kubeconfig), 0700))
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
`), 0600))
	t.Setenv("KUBECONFIG", kubeconfig)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	_, err = io.WriteString(answers, "y\n")
	require.NoError(t, err)

	require.NoError(t, switchCmd.RunE(switchCmd, []string{"edge"}))
	require.True(t, asked.Load(), "the fake cluster was never queried")

	saved := viper.New()
	saved.SetConfigFile(viper.ConfigFileUsed())
	require.NoError(t, saved.ReadInConfig())
	cfg, err := config.GetMesheryCtl(saved)
	require.NoError(t, err)
	assert.Equal(t, "stable", cfg.Contexts["local"].Channel)
	assert.Equal(t, "v0.8.0", cfg.Contexts["local"].Version)
}

func TestSwitchKeepsChannelWhenPromptUnanswered(t *testing.T) {
	setupContextTestEnv(t)
	t.Cleanup(BreakupFunc)
	utils.SetupMeshkitLoggerTesting(t, false)

	// A meshconfig with one Kubernetes context on the stable channel.
	require.NoError(t, os.WriteFile(viper.ConfigFileUsed(), []byte(`contexts:
  local:
    endpoint: http://localhost:9081
    token: Default
    platform: kubernetes
    channel: stable
    version: v0.8.0
current-context: local
tokens:
  - name: Default
    location: auth.json
`), 0600))
	require.NoError(t, viper.ReadInConfig())

	stdin, answers, err := os.Pipe()
	require.NoError(t, err)
	oldStdin, oldSilent := os.Stdin, utils.SilentFlag
	os.Stdin, utils.SilentFlag = stdin, false
	t.Cleanup(func() { os.Stdin, utils.SilentFlag = oldStdin, oldSilent })

	// Fake cluster where Meshery is running. It is queried between the two
	// prompts, so that is when the "no" gets typed.
	var once sync.Once
	var asked atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() {
			asked.Store(true)

			_ = answers.Close()
		})
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"kind":"DeploymentList","apiVersion":"apps/v1","items":[{"metadata":{"name":"meshery"}}]}`)
	}))
	t.Cleanup(server.Close)

	home := t.TempDir()
	kubeconfig := filepath.Join(home, ".kube", "config")
	require.NoError(t, os.MkdirAll(filepath.Dir(kubeconfig), 0700))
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
`), 0600))
	t.Setenv("KUBECONFIG", kubeconfig)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	_, err = io.WriteString(answers, "y\n")
	require.NoError(t, err)

	require.Error(t, switchCmd.RunE(switchCmd, []string{"edge"}))
	require.True(t, asked.Load(), "the fake cluster was never queried")

	saved := viper.New()
	saved.SetConfigFile(viper.ConfigFileUsed())
	require.NoError(t, saved.ReadInConfig())
	cfg, err := config.GetMesheryCtl(saved)
	require.NoError(t, err)
	assert.Equal(t, "stable", cfg.Contexts["local"].Channel)
	assert.Equal(t, "v0.8.0", cfg.Contexts["local"].Version)
}

func TestSwitchRestartFailureIncludesContextRetryHint(t *testing.T) {
	setupContextTestEnv(t)
	t.Cleanup(BreakupFunc)
	logOutput := utils.SetupMeshkitLoggerTesting(t, false)

	require.NoError(t, os.WriteFile(viper.ConfigFileUsed(), []byte(`contexts:
  local:
    endpoint: http://localhost:9081
    token: Default
    platform: kubernetes
    channel: stable
    version: v0.8.0
current-context: local
tokens:
  - name: Default
    location: auth.json
`), 0600))
	require.NoError(t, viper.ReadInConfig())

	stdin, answers, err := os.Pipe()
	require.NoError(t, err)
	oldStdin, oldSilent := os.Stdin, utils.SilentFlag
	os.Stdin, utils.SilentFlag = stdin, false
	t.Cleanup(func() { os.Stdin, utils.SilentFlag = oldStdin, oldSilent })

	_, err = io.WriteString(answers, "y\n")
	require.NoError(t, err)
	require.NoError(t, answers.Close())

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"InternalError","code":500}`)
	}))
	t.Cleanup(server.Close)

	home := t.TempDir()
	kubeconfig := filepath.Join(home, ".kube", "config")
	require.NoError(t, os.MkdirAll(filepath.Dir(kubeconfig), 0700))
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
`), 0600))
	t.Setenv("KUBECONFIG", kubeconfig)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	require.Error(t, switchCmd.RunE(switchCmd, []string{"edge"}))
	assert.Contains(t, logOutput.String(), "mesheryctl system start --context local")
	assert.Contains(t, logOutput.String(), "The new channel is kept")

	saved := viper.New()
	saved.SetConfigFile(viper.ConfigFileUsed())
	require.NoError(t, saved.ReadInConfig())
	cfg, err := config.GetMesheryCtl(saved)
	require.NoError(t, err)
	assert.Equal(t, "edge", cfg.Contexts["local"].Channel)
}
