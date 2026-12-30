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

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// declineRestartOnCluster sets up a Kubernetes context whose cluster runs
// Meshery, and answers the prompts on stdin: answers up front, then "n" once
// the restart lists the deployments, which is just before it asks to delete
// them. It returns whether the cluster was asked for the deployments.
func declineRestartOnCluster(t *testing.T, answers string) *atomic.Bool {
	t.Helper()
	utils.SetupMeshkitLoggerTesting(t, false)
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
			_, _ = io.WriteString(input, "n\n")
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
	return &listed
}

func savedContextChannel(t *testing.T, contextName string) (string, string) {
	t.Helper()
	saved := viper.New()
	saved.SetConfigFile(viper.ConfigFileUsed())
	require.NoError(t, saved.ReadInConfig())
	return saved.GetString("contexts." + contextName + ".channel"), saved.GetString("contexts." + contextName + ".version")
}

func TestSwitchChannelKeepsChannelWhenRestartDeclined(t *testing.T) {
	// Confirm the switch, then decline deleting the running deployments.
	listed := declineRestartOnCluster(t, "y\n")

	err := switchCmd.RunE(switchCmd, []string{"edge"})

	require.Error(t, err)
	assert.Equal(t, ErrSwitchChannelResponseCode, meshkiterrors.GetCode(err))
	require.True(t, listed.Load(), "the restart never checked whether Meshery is running")
	channel, version := savedContextChannel(t, "local")
	assert.Equal(t, "stable", channel)
	assert.Equal(t, "latest", version)
}

func TestRestartDeclinedIsNotAnError(t *testing.T) {
	listed := declineRestartOnCluster(t, "")

	require.NoError(t, restartCmd.RunE(restartCmd, nil))
	require.True(t, listed.Load(), "the restart never checked whether Meshery is running")
}
