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
	"path"
	"testing"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkitkube "github.com/meshery/meshkit/utils/kubernetes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestApplyHelmCharts verifies applyHelmCharts across install, upgrade, and
// uninstall actions. Its subtests mutate the package-level applyHelmChart seam,
// so they must not run in parallel with each other or with other tests in this
// package that use the same seam.
func TestApplyHelmCharts(t *testing.T) {
	previousApply := applyHelmChart
	t.Cleanup(func() { applyHelmChart = previousApply })

	stubApply := func(t *testing.T, failures map[string]error) *[]meshkitkube.ApplyHelmChartConfig {
		t.Helper()
		var calls []meshkitkube.ApplyHelmChartConfig
		applyHelmChart = func(_ *meshkitkube.Client, cfg meshkitkube.ApplyHelmChartConfig) error {
			calls = append(calls, cfg)
			return failures[cfg.ReleaseName]
		}
		t.Cleanup(func() { applyHelmChart = previousApply })
		return &calls
	}

	wantDownloadLocation := path.Join(utils.MesheryFolder, utils.ManifestsFolder)

	t.Run("install enables UpgradeIfInstalled for latest version", func(t *testing.T) {
		calls := stubApply(t, nil)
		currCtx := &config.Context{
			Platform: "kubernetes",
			Channel:  "stable",
			Version:  "latest",
		}

		err := applyHelmCharts(nil, currCtx, "latest", true, meshkitkube.INSTALL, "https://meshery.example.com/callback", "https://provider.example.com")
		require.NoError(t, err)
		require.Len(t, *calls, 2)

		serverCfg, operatorCfg := (*calls)[0], (*calls)[1]
		assert.Equal(t, utils.MesheryNamespace, serverCfg.Namespace)
		assert.Equal(t, mesheryReleaseName, serverCfg.ReleaseName)
		assert.True(t, serverCfg.CreateNamespace)
		assert.Equal(t, utils.HelmChartURL, serverCfg.ChartLocation.Repository)
		assert.Equal(t, utils.HelmChartName, serverCfg.ChartLocation.Chart)
		assert.Empty(t, serverCfg.ChartLocation.Version)
		assert.Equal(t, meshkitkube.INSTALL, serverCfg.Action)
		assert.True(t, serverCfg.UpgradeIfInstalled)
		assert.True(t, serverCfg.DryRun)
		assert.Equal(t, wantDownloadLocation, serverCfg.DownloadLocation)
		assert.Equal(t, utils.SetOverrideValues(currCtx, "latest", "https://meshery.example.com/callback", "https://provider.example.com"), serverCfg.OverrideValues)
		envOverrides, ok := serverCfg.OverrideValues["env"].(map[string]any)
		require.True(t, ok, "server override values must contain env map")
		assert.Equal(t, "https://meshery.example.com/callback", envOverrides["MESHERY_SERVER_CALLBACK_URL"])
		assert.Equal(t, "https://provider.example.com", envOverrides["PROVIDER_BASE_URLS"])

		assert.Equal(t, utils.MesheryNamespace, operatorCfg.Namespace)
		assert.Equal(t, mesheryOperatorReleaseName, operatorCfg.ReleaseName)
		assert.True(t, operatorCfg.CreateNamespace)
		assert.Equal(t, utils.HelmChartURL, operatorCfg.ChartLocation.Repository)
		assert.Equal(t, utils.HelmChartOperatorName, operatorCfg.ChartLocation.Chart)
		assert.Empty(t, operatorCfg.ChartLocation.Version)
		assert.Equal(t, meshkitkube.INSTALL, operatorCfg.Action)
		assert.True(t, operatorCfg.UpgradeIfInstalled)
		assert.True(t, operatorCfg.DryRun)
		assert.Equal(t, wantDownloadLocation, operatorCfg.DownloadLocation)
	})

	t.Run("install forwards pinned chart version and UpgradeIfInstalled", func(t *testing.T) {
		calls := stubApply(t, nil)
		currCtx := &config.Context{
			Platform: "kubernetes",
			Channel:  "stable",
			Version:  "v1.0.88",
		}

		err := applyHelmCharts(nil, currCtx, "v1.0.88", false, meshkitkube.INSTALL, "", "")
		require.NoError(t, err)
		require.Len(t, *calls, 2)

		for _, cfg := range *calls {
			assert.Equal(t, "v1.0.88", cfg.ChartLocation.Version)
			assert.Equal(t, meshkitkube.INSTALL, cfg.Action)
			assert.True(t, cfg.UpgradeIfInstalled)
			assert.False(t, cfg.DryRun)
		}
	})

	t.Run("upgrade leaves UpgradeIfInstalled false and reports upgrade on error", func(t *testing.T) {
		calls := stubApply(t, map[string]error{
			mesheryReleaseName: errors.New("server boom"),
		})
		currCtx := &config.Context{
			Platform: "kubernetes",
			Channel:  "stable",
			Version:  "latest",
		}

		err := applyHelmCharts(nil, currCtx, "latest", false, meshkitkube.UPGRADE, "", "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "upgrade success for Meshery Operator, but failed for Meshery Server: server boom")
		assert.NotContains(t, err.Error(), "install")

		require.Len(t, *calls, 2)
		for _, cfg := range *calls {
			assert.Equal(t, meshkitkube.UPGRADE, cfg.Action)
			assert.False(t, cfg.UpgradeIfInstalled)
		}
	})

	t.Run("uninstall skips component validation, leaves UpgradeIfInstalled false, and reports uninstall on error", func(t *testing.T) {
		calls := stubApply(t, map[string]error{
			mesheryOperatorReleaseName: errors.New("operator boom"),
		})
		currCtx := &config.Context{
			Platform:   "kubernetes",
			Channel:    "stable",
			Version:    "latest",
			Components: []string{"nonexistent-component"},
		}

		err := applyHelmCharts(nil, currCtx, "latest", false, meshkitkube.UNINSTALL, "", "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "uninstall success for Meshery Server, but failed for Meshery Operator: operator boom")

		require.Len(t, *calls, 2)
		for _, cfg := range *calls {
			assert.Equal(t, meshkitkube.UNINSTALL, cfg.Action)
			assert.False(t, cfg.UpgradeIfInstalled)
		}
	})

	t.Run("reports both server and operator failures", func(t *testing.T) {
		calls := stubApply(t, map[string]error{
			mesheryReleaseName:         errors.New("server failed"),
			mesheryOperatorReleaseName: errors.New("operator failed"),
		})
		currCtx := &config.Context{
			Platform: "kubernetes",
			Channel:  "stable",
			Version:  "latest",
		}

		err := applyHelmCharts(nil, currCtx, "latest", false, meshkitkube.INSTALL, "", "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "could not install Meshery Server: server failed")
		assert.Contains(t, err.Error(), "could not install meshery-operator: operator failed")
		assert.Len(t, *calls, 2)
	})

	t.Run("rejects invalid component on install without calling applyHelmChart", func(t *testing.T) {
		calls := stubApply(t, nil)
		currCtx := &config.Context{
			Platform:   "kubernetes",
			Channel:    "stable",
			Version:    "latest",
			Components: []string{"nonexistent-component"},
		}

		err := applyHelmCharts(nil, currCtx, "latest", false, meshkitkube.INSTALL, "", "")
		require.Error(t, err)
		assert.Empty(t, *calls)
	})
}
