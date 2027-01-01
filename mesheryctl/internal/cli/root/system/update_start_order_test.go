// Copyright Meshery Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package system

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const pinnedKubernetesConfig = `contexts:
  local:
    endpoint: http://localhost:9081
    token: default
    platform: kubernetes
    channel: stable
    version: v0.8.0
    provider: Meshery
current-context: local
tokens:
  - name: default
    location: auth.json
`

// setupPinnedKubernetesContext writes a config whose current context pins
// Meshery v0.8.0 on Kubernetes, and stubs out the running check and start.
func setupPinnedKubernetesContext(t *testing.T, running bool, startErr error) (*config.Context, *[]string) {
	t.Helper()
	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(cfgPath, []byte(pinnedKubernetesConfig), 0o600))
	utils.SetupCustomContextEnv(t, cfgPath)
	t.Cleanup(viper.Reset)

	mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
	require.NoError(t, err)
	currCtx, err := mctlCfg.GetCurrentContext()
	require.NoError(t, err)

	prevRunning, prevStart := areMesheryComponentsRunningFn, startMesheryFn
	t.Cleanup(func() {
		areMesheryComponentsRunningFn, startMesheryFn = prevRunning, prevStart
	})
	areMesheryComponentsRunningFn = func(string) (bool, error) { return running, nil }

	// Each start records the version it would deploy. start reads it from the
	// config, the same way prepareStartContext does.
	var startedVersions []string
	startMesheryFn = func() error {
		cfg, err := config.GetMesheryCtl(viper.GetViper())
		if err != nil {
			return err
		}
		ctx, err := cfg.GetCurrentContext()
		if err != nil {
			return err
		}
		startedVersions = append(startedVersions, ctx.GetVersion())
		return startErr
	}
	return currCtx, &startedVersions
}

func savedVersion(t *testing.T) string {
	t.Helper()
	saved := viper.New()
	saved.SetConfigFile(viper.ConfigFileUsed())
	require.NoError(t, saved.ReadInConfig())
	return saved.GetString("contexts.local.version")
}

func TestSaveLatestAndStartIfStopped(t *testing.T) {
	t.Run("stopped Meshery starts with the latest version, not the pinned one", func(t *testing.T) {
		currCtx, started := setupPinnedKubernetesContext(t, false, nil)

		require.NoError(t, saveLatestAndStartIfStopped(currCtx, "local"))

		assert.Equal(t, []string{"latest"}, *started)
		assert.Equal(t, "latest", savedVersion(t))
	})

	t.Run("running Meshery is not started again", func(t *testing.T) {
		currCtx, started := setupPinnedKubernetesContext(t, true, nil)

		require.NoError(t, saveLatestAndStartIfStopped(currCtx, "local"))

		assert.Empty(t, *started)
		assert.Equal(t, "latest", savedVersion(t))
	})

	t.Run("a failed running check keeps the latest version saved", func(t *testing.T) {
		currCtx, started := setupPinnedKubernetesContext(t, false, nil)
		checkErr := errors.New("running check failed")
		areMesheryComponentsRunningFn = func(string) (bool, error) { return false, checkErr }

		require.ErrorIs(t, saveLatestAndStartIfStopped(currCtx, "local"), checkErr)

		assert.Empty(t, *started)
		assert.Equal(t, "latest", savedVersion(t))
	})

	t.Run("a failed start is reported as a restart error", func(t *testing.T) {
		currCtx, _ := setupPinnedKubernetesContext(t, false, errors.New("helm install failed"))

		err := saveLatestAndStartIfStopped(currCtx, "local")

		require.Error(t, err)
		assert.Equal(t, ErrRestartMesheryCode, meshkiterrors.GetCode(err))
		assert.Equal(t, "latest", savedVersion(t))
	})
}
