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
	"strings"
	"testing"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkitkube "github.com/meshery/meshkit/utils/kubernetes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/chart"
	helmrelease "helm.sh/helm/v3/pkg/release"
	helmstorage "helm.sh/helm/v3/pkg/storage"
	helmdriver "helm.sh/helm/v3/pkg/storage/driver"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func newTestHelmRelease(name string, revision int, version string, status helmrelease.Status, cfg map[string]interface{}) *helmrelease.Release {
	return &helmrelease.Release{
		Name:    name,
		Version: revision,
		Info:    &helmrelease.Info{Status: status},
		Chart: &chart.Chart{
			Metadata: &chart.Metadata{
				Name:    name,
				Version: version,
			},
		},
		Config: cfg,
	}
}

// TestApplyHelmCharts verifies applyHelmCharts across install, upgrade, and
// uninstall actions. Its subtests mutate the package-level applyHelmChart and
// installedHelmRelease seams, so they must not run in parallel with each
// other or with other tests in this package that use those seams.
func TestApplyHelmCharts(t *testing.T) {
	previousApply := applyHelmChart
	previousLookup := installedHelmRelease
	t.Cleanup(func() {
		applyHelmChart = previousApply
		installedHelmRelease = previousLookup
	})

	stubApply := func(t *testing.T, failures map[string]error) *[]meshkitkube.ApplyHelmChartConfig {
		t.Helper()
		var calls []meshkitkube.ApplyHelmChartConfig
		applyHelmChart = func(_ *meshkitkube.Client, cfg meshkitkube.ApplyHelmChartConfig) error {
			calls = append(calls, cfg)
			return failures[cfg.ReleaseName]
		}
		installedHelmRelease = func(_ *meshkitkube.Client, _, _ string) (*helmrelease.Release, error) {
			return nil, nil
		}
		t.Cleanup(func() {
			applyHelmChart = previousApply
			installedHelmRelease = previousLookup
		})
		return &calls
	}

	stubReleases := func(t *testing.T, releases map[string]*helmrelease.Release, errs map[string]error) {
		t.Helper()
		installedHelmRelease = func(_ *meshkitkube.Client, namespace, releaseName string) (*helmrelease.Release, error) {
			assert.Equal(t, utils.MesheryNamespace, namespace)
			if err := errs[releaseName]; err != nil {
				return nil, err
			}
			return releases[releaseName], nil
		}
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
		assert.NotContains(t, serverCfg.OverrideValues, "persistence")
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

	t.Run("install preserves stored server values beneath context overrides", func(t *testing.T) {
		calls := stubApply(t, nil)
		storedConfig := map[string]interface{}{
			"persistence": map[string]interface{}{
				"enabled": true,
			},
			"service": map[string]interface{}{
				"port": 80,
			},
			"image": map[string]interface{}{
				"repository": "custom/meshery",
				"tag":        "stable-v1.0.50",
			},
			"env": map[string]interface{}{
				"CUSTOM_VAR": "keep",
				"PROVIDER":   "OldProvider",
			},
			"meshery-istio": map[string]interface{}{
				"enabled": true,
			},
		}
		stubReleases(t, map[string]*helmrelease.Release{
			mesheryReleaseName: newTestHelmRelease(mesheryReleaseName, 1, "v1.0.50", helmrelease.StatusDeployed, storedConfig),
		}, nil)
		currCtx := &config.Context{
			Platform: "kubernetes",
			Channel:  "stable",
			Version:  "v1.0.88",
			Provider: "Meshery",
		}

		err := applyHelmCharts(nil, currCtx, "v1.0.88", false, meshkitkube.INSTALL, "https://meshery.example.com/callback", "https://provider.example.com")
		require.NoError(t, err)
		require.Len(t, *calls, 2)

		serverOverrides := (*calls)[0].OverrideValues
		persistence, ok := serverOverrides["persistence"].(map[string]interface{})
		require.True(t, ok, "persistence map must be preserved")
		assert.Equal(t, true, persistence["enabled"])

		service, ok := serverOverrides["service"].(map[string]interface{})
		require.True(t, ok, "service map must be preserved")
		assert.Equal(t, 80, service["port"])

		image, ok := serverOverrides["image"].(map[string]interface{})
		require.True(t, ok, "image map must be preserved")
		assert.Equal(t, "custom/meshery", image["repository"])
		assert.Equal(t, "stable-v1.0.88", image["tag"])

		env, ok := serverOverrides["env"].(map[string]interface{})
		require.True(t, ok, "env map must be preserved")
		assert.Equal(t, "keep", env["CUSTOM_VAR"])
		assert.Equal(t, "Meshery", env["PROVIDER"])
		assert.Equal(t, "https://meshery.example.com/callback", env["MESHERY_SERVER_CALLBACK_URL"])
		assert.Equal(t, "https://provider.example.com", env["PROVIDER_BASE_URLS"])

		istio, ok := serverOverrides["meshery-istio"].(map[string]interface{})
		require.True(t, ok, "meshery-istio map must exist")
		assert.Equal(t, false, istio["enabled"])

		// Verify stored release config was not mutated.
		assert.Equal(t, "stable-v1.0.50", storedConfig["image"].(map[string]interface{})["tag"])
		assert.Equal(t, "OldProvider", storedConfig["env"].(map[string]interface{})["PROVIDER"])
		assert.Equal(t, true, storedConfig["meshery-istio"].(map[string]interface{})["enabled"])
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

	t.Run("warns on server downgrade and still applies pinned server chart", func(t *testing.T) {
		logs := utils.SetupMeshkitLoggerTesting(t, false)
		calls := stubApply(t, nil)
		stubReleases(t, map[string]*helmrelease.Release{
			mesheryReleaseName: newTestHelmRelease(mesheryReleaseName, 1, "v1.0.88", helmrelease.StatusDeployed, nil),
		}, nil)
		currCtx := &config.Context{
			Platform: "kubernetes",
			Channel:  "stable",
			Version:  "v1.0.50",
		}

		err := applyHelmCharts(nil, currCtx, "v1.0.50", false, meshkitkube.INSTALL, "", "")
		require.NoError(t, err)
		require.Len(t, *calls, 2)
		assert.Equal(t, mesheryReleaseName, (*calls)[0].ReleaseName)
		assert.Equal(t, "v1.0.50", (*calls)[0].ChartLocation.Version)

		logged := logs.String()
		assert.Contains(t, logged, "Downgrading meshery")
		assert.Contains(t, logged, "v1.0.88")
		assert.Contains(t, logged, "v1.0.50")
	})

	t.Run("skips operator downgrade on install with warning naming both versions", func(t *testing.T) {
		logs := utils.SetupMeshkitLoggerTesting(t, false)
		calls := stubApply(t, nil)
		stubReleases(t, map[string]*helmrelease.Release{
			mesheryOperatorReleaseName: newTestHelmRelease(mesheryOperatorReleaseName, 1, "v1.0.88", helmrelease.StatusDeployed, nil),
		}, nil)
		currCtx := &config.Context{
			Platform: "kubernetes",
			Channel:  "stable",
			Version:  "v1.0.50",
		}

		err := applyHelmCharts(nil, currCtx, "v1.0.50", false, meshkitkube.INSTALL, "", "")
		require.NoError(t, err)
		require.Len(t, *calls, 1)
		assert.Equal(t, mesheryReleaseName, (*calls)[0].ReleaseName)
		assert.Equal(t, "v1.0.50", (*calls)[0].ChartLocation.Version)

		logged := logs.String()
		assert.Contains(t, logged, "v1.0.50")
		assert.Contains(t, logged, "v1.0.88")
		assert.Contains(t, logged, "left meshery-operator untouched")
	})

	t.Run("reports skipped operator when server fails and operator downgrade is skipped", func(t *testing.T) {
		_ = utils.SetupMeshkitLoggerTesting(t, false)
		calls := stubApply(t, map[string]error{
			mesheryReleaseName: errors.New("server boom"),
		})
		stubReleases(t, map[string]*helmrelease.Release{
			mesheryOperatorReleaseName: newTestHelmRelease(mesheryOperatorReleaseName, 1, "v1.0.88", helmrelease.StatusDeployed, nil),
		}, nil)
		currCtx := &config.Context{
			Platform: "kubernetes",
			Channel:  "stable",
			Version:  "v1.0.50",
		}

		err := applyHelmCharts(nil, currCtx, "v1.0.50", false, meshkitkube.INSTALL, "", "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "could not install Meshery Server: server boom (skipped meshery-operator)")
		assert.NotContains(t, err.Error(), "install success for Meshery Operator")
		require.Len(t, *calls, 1)
	})

	t.Run("applies both charts when installed operator is older, equal, or context is latest", func(t *testing.T) {
		cases := []struct {
			name         string
			installedVer string
			requestedVer string
		}{
			{name: "older installed operator", installedVer: "v1.0.50", requestedVer: "v1.0.88"},
			{name: "equal installed operator", installedVer: "v1.0.88", requestedVer: "v1.0.88"},
			{name: "latest context", installedVer: "v1.0.88", requestedVer: "latest"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				calls := stubApply(t, nil)
				stubReleases(t, map[string]*helmrelease.Release{
					mesheryOperatorReleaseName: newTestHelmRelease(mesheryOperatorReleaseName, 1, tc.installedVer, helmrelease.StatusDeployed, nil),
				}, nil)
				currCtx := &config.Context{
					Platform: "kubernetes",
					Channel:  "stable",
					Version:  tc.requestedVer,
				}

				err := applyHelmCharts(nil, currCtx, tc.requestedVer, false, meshkitkube.INSTALL, "", "")
				require.NoError(t, err)
				require.Len(t, *calls, 2)
				assert.Equal(t, mesheryReleaseName, (*calls)[0].ReleaseName)
				assert.Equal(t, mesheryOperatorReleaseName, (*calls)[1].ReleaseName)
			})
		}
	})

	t.Run("explicit upgrade still applies lower pinned operator version without release lookup", func(t *testing.T) {
		calls := stubApply(t, nil)
		installedHelmRelease = func(_ *meshkitkube.Client, _, _ string) (*helmrelease.Release, error) {
			t.Fatal("installedHelmRelease must not be called for explicit UPGRADE")
			return nil, nil
		}
		currCtx := &config.Context{
			Platform: "kubernetes",
			Channel:  "stable",
			Version:  "v1.0.50",
		}

		err := applyHelmCharts(nil, currCtx, "v1.0.50", false, meshkitkube.UPGRADE, "", "")
		require.NoError(t, err)
		require.Len(t, *calls, 2)
	})

	t.Run("surfaces server release lookup error before applying either chart", func(t *testing.T) {
		calls := stubApply(t, nil)
		stubReleases(t, nil, map[string]error{
			mesheryReleaseName: errors.New("secrets forbidden"),
		})
		currCtx := &config.Context{
			Platform: "kubernetes",
			Channel:  "stable",
			Version:  "v1.0.50",
		}

		err := applyHelmCharts(nil, currCtx, "v1.0.50", false, meshkitkube.INSTALL, "", "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "cannot check installed meshery release")
		assert.Contains(t, err.Error(), "secrets forbidden")
		assert.Empty(t, *calls)
	})

	t.Run("surfaces operator version lookup error before applying either chart", func(t *testing.T) {
		calls := stubApply(t, nil)
		stubReleases(t, nil, map[string]error{
			mesheryOperatorReleaseName: errors.New("secrets forbidden"),
		})
		currCtx := &config.Context{
			Platform: "kubernetes",
			Channel:  "stable",
			Version:  "v1.0.50",
		}

		err := applyHelmCharts(nil, currCtx, "v1.0.50", false, meshkitkube.INSTALL, "", "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "cannot check installed meshery-operator chart version")
		assert.Contains(t, err.Error(), "secrets forbidden")
		assert.Empty(t, *calls)
	})
}

func TestMergeHelmValues(t *testing.T) {
	base := map[string]interface{}{
		"persistence": map[string]interface{}{"enabled": true},
		"items":       []interface{}{"a", "b"},
		"nested":      map[string]interface{}{"keep": "yes", "replace": "old"},
	}
	override := map[string]interface{}{
		"nested": map[string]interface{}{"replace": "new", "added": true},
		"fresh":  1,
	}

	got := mergeHelmValues(base, override)
	assert.Equal(t, map[string]interface{}{
		"persistence": map[string]interface{}{"enabled": true},
		"items":       []interface{}{"a", "b"},
		"nested":      map[string]interface{}{"keep": "yes", "replace": "new", "added": true},
		"fresh":       1,
	}, got)

	// Mutating the merged result must not affect base.
	got["persistence"].(map[string]interface{})["enabled"] = false
	got["items"].([]interface{})[0] = "changed"
	assert.Equal(t, true, base["persistence"].(map[string]interface{})["enabled"])
	assert.Equal(t, "a", base["items"].([]interface{})[0])
}

func TestHelmActiveRelease(t *testing.T) {
	t.Run("nil client returns nil without error", func(t *testing.T) {
		got, err := helmActiveRelease(nil, utils.MesheryNamespace, mesheryOperatorReleaseName)
		require.NoError(t, err)
		assert.Nil(t, got)
	})

	t.Run("no secrets returns nil without error", func(t *testing.T) {
		got, err := helmActiveRelease(fake.NewSimpleClientset(), utils.MesheryNamespace, mesheryOperatorReleaseName)
		require.NoError(t, err)
		assert.Nil(t, got)
	})

	t.Run("returns latest deployed revision with config", func(t *testing.T) {
		cs := fake.NewSimpleClientset()
		store := helmstorage.Init(helmdriver.NewSecrets(cs.CoreV1().Secrets(utils.MesheryNamespace)))
		require.NoError(t, store.Create(newTestHelmRelease(mesheryReleaseName, 1, "v1.0.50", helmrelease.StatusSuperseded, nil)))
		require.NoError(t, store.Create(newTestHelmRelease(mesheryReleaseName, 2, "v1.0.88", helmrelease.StatusDeployed, map[string]interface{}{
			"persistence": map[string]interface{}{"enabled": true},
		})))

		got, err := helmActiveRelease(cs, utils.MesheryNamespace, mesheryReleaseName)
		require.NoError(t, err)
		require.NotNil(t, got)
		assert.Equal(t, "v1.0.88", releaseChartVersion(got))
		assert.Equal(t, true, got.Config["persistence"].(map[string]interface{})["enabled"])
	})

	t.Run("returns standalone failed revision", func(t *testing.T) {
		cs := fake.NewSimpleClientset()
		store := helmstorage.Init(helmdriver.NewSecrets(cs.CoreV1().Secrets(utils.MesheryNamespace)))
		require.NoError(t, store.Create(newTestHelmRelease(mesheryOperatorReleaseName, 1, "v1.0.88", helmrelease.StatusFailed, nil)))

		got, err := helmActiveRelease(cs, utils.MesheryNamespace, mesheryOperatorReleaseName)
		require.NoError(t, err)
		assert.Equal(t, "v1.0.88", releaseChartVersion(got))
	})

	t.Run("prefers active deployed revision over later failed revision", func(t *testing.T) {
		cases := []struct {
			name     string
			releases []*helmrelease.Release
			want     string
		}{
			{
				name: "older failed revision after newer deployed revision",
				releases: []*helmrelease.Release{
					newTestHelmRelease(mesheryOperatorReleaseName, 1, "v1.0.88", helmrelease.StatusDeployed, nil),
					newTestHelmRelease(mesheryOperatorReleaseName, 2, "v1.0.50", helmrelease.StatusFailed, nil),
				},
				want: "v1.0.88",
			},
			{
				name: "newer failed revision after older deployed revision",
				releases: []*helmrelease.Release{
					newTestHelmRelease(mesheryOperatorReleaseName, 1, "v1.0.50", helmrelease.StatusDeployed, nil),
					newTestHelmRelease(mesheryOperatorReleaseName, 2, "v1.0.90", helmrelease.StatusFailed, nil),
				},
				want: "v1.0.50",
			},
			{
				name: "superseded history before active deployed and later failed revision",
				releases: []*helmrelease.Release{
					newTestHelmRelease(mesheryOperatorReleaseName, 1, "v1.0.40", helmrelease.StatusSuperseded, nil),
					newTestHelmRelease(mesheryOperatorReleaseName, 2, "v1.0.70", helmrelease.StatusDeployed, nil),
					newTestHelmRelease(mesheryOperatorReleaseName, 3, "v1.0.90", helmrelease.StatusFailed, nil),
				},
				want: "v1.0.70",
			},
			{
				name: "failed revision without chart metadata still resolves active deployed revision",
				releases: []*helmrelease.Release{
					newTestHelmRelease(mesheryOperatorReleaseName, 1, "v1.0.88", helmrelease.StatusDeployed, nil),
					{
						Name:    mesheryOperatorReleaseName,
						Version: 2,
						Info:    &helmrelease.Info{Status: helmrelease.StatusFailed},
					},
				},
				want: "v1.0.88",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				cs := fake.NewSimpleClientset()
				store := helmstorage.Init(helmdriver.NewSecrets(cs.CoreV1().Secrets(utils.MesheryNamespace)))
				for _, rel := range tc.releases {
					require.NoError(t, store.Create(rel))
				}

				got, err := helmActiveRelease(cs, utils.MesheryNamespace, mesheryOperatorReleaseName)
				require.NoError(t, err)
				assert.Equal(t, tc.want, releaseChartVersion(got))
			})
		}
	})

	t.Run("propagates error when deployed lookup fails after failed latest revision", func(t *testing.T) {
		cs := fake.NewSimpleClientset()
		store := helmstorage.Init(helmdriver.NewSecrets(cs.CoreV1().Secrets(utils.MesheryNamespace)))
		require.NoError(t, store.Create(newTestHelmRelease(mesheryOperatorReleaseName, 1, "v1.0.88", helmrelease.StatusDeployed, nil)))
		require.NoError(t, store.Create(newTestHelmRelease(mesheryOperatorReleaseName, 2, "v1.0.50", helmrelease.StatusFailed, nil)))

		cs.PrependReactor("list", "secrets", func(action k8stesting.Action) (bool, runtime.Object, error) {
			listAction, ok := action.(k8stesting.ListAction)
			if ok && strings.Contains(listAction.GetListRestrictions().Labels.String(), "status=deployed") {
				return true, nil, errors.New("deployed secrets forbidden")
			}
			return false, nil, nil
		})

		got, err := helmActiveRelease(cs, utils.MesheryNamespace, mesheryOperatorReleaseName)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "deployed secrets forbidden")
		assert.Nil(t, got)
	})

	t.Run("preserves persistence and enforces operator downgrade guard with fake secrets", func(t *testing.T) {
		previousApply := applyHelmChart
		previousLookup := installedHelmRelease
		t.Cleanup(func() {
			applyHelmChart = previousApply
			installedHelmRelease = previousLookup
		})

		t.Run("skips operator downgrade and keeps server persistence", func(t *testing.T) {
			logs := utils.SetupMeshkitLoggerTesting(t, false)
			cs := fake.NewSimpleClientset()
			store := helmstorage.Init(helmdriver.NewSecrets(cs.CoreV1().Secrets(utils.MesheryNamespace)))
			require.NoError(t, store.Create(newTestHelmRelease(mesheryReleaseName, 1, "v1.0.88", helmrelease.StatusDeployed, map[string]interface{}{
				"persistence": map[string]interface{}{"enabled": true},
			})))
			require.NoError(t, store.Create(newTestHelmRelease(mesheryOperatorReleaseName, 1, "v1.0.88", helmrelease.StatusDeployed, nil)))
			require.NoError(t, store.Create(newTestHelmRelease(mesheryOperatorReleaseName, 2, "v1.0.50", helmrelease.StatusFailed, nil)))

			var calls []meshkitkube.ApplyHelmChartConfig
			applyHelmChart = func(_ *meshkitkube.Client, cfg meshkitkube.ApplyHelmChartConfig) error {
				calls = append(calls, cfg)
				return nil
			}
			installedHelmRelease = func(_ *meshkitkube.Client, namespace, releaseName string) (*helmrelease.Release, error) {
				return helmActiveRelease(cs, namespace, releaseName)
			}

			currCtx := &config.Context{
				Platform: "kubernetes",
				Channel:  "stable",
				Version:  "v1.0.60",
			}
			err := applyHelmCharts(nil, currCtx, "v1.0.60", false, meshkitkube.INSTALL, "", "")
			require.NoError(t, err)
			require.Len(t, calls, 1)
			assert.Equal(t, mesheryReleaseName, calls[0].ReleaseName)
			assert.Equal(t, true, calls[0].OverrideValues["persistence"].(map[string]interface{})["enabled"])

			logged := logs.String()
			assert.Contains(t, logged, "Downgrading meshery")
			assert.Contains(t, logged, "v1.0.60")
			assert.Contains(t, logged, "v1.0.88")
			assert.Contains(t, logged, "left meshery-operator untouched")
		})

		t.Run("upgrades live older deployed operator despite newer failed revision", func(t *testing.T) {
			cs := fake.NewSimpleClientset()
			store := helmstorage.Init(helmdriver.NewSecrets(cs.CoreV1().Secrets(utils.MesheryNamespace)))
			require.NoError(t, store.Create(newTestHelmRelease(mesheryOperatorReleaseName, 1, "v1.0.50", helmrelease.StatusDeployed, nil)))
			require.NoError(t, store.Create(newTestHelmRelease(mesheryOperatorReleaseName, 2, "v1.0.90", helmrelease.StatusFailed, nil)))

			var calls []meshkitkube.ApplyHelmChartConfig
			applyHelmChart = func(_ *meshkitkube.Client, cfg meshkitkube.ApplyHelmChartConfig) error {
				calls = append(calls, cfg)
				return nil
			}
			installedHelmRelease = func(_ *meshkitkube.Client, namespace, releaseName string) (*helmrelease.Release, error) {
				return helmActiveRelease(cs, namespace, releaseName)
			}

			currCtx := &config.Context{
				Platform: "kubernetes",
				Channel:  "stable",
				Version:  "v1.0.88",
			}
			err := applyHelmCharts(nil, currCtx, "v1.0.88", false, meshkitkube.INSTALL, "", "")
			require.NoError(t, err)
			require.Len(t, calls, 2)
			assert.Equal(t, mesheryReleaseName, calls[0].ReleaseName)
			assert.Equal(t, mesheryOperatorReleaseName, calls[1].ReleaseName)
			assert.Equal(t, "v1.0.88", calls[1].ChartLocation.Version)
		})
	})

	t.Run("ignores uninstalled and pending-install latest revisions", func(t *testing.T) {
		for _, status := range []helmrelease.Status{helmrelease.StatusUninstalled, helmrelease.StatusPendingInstall} {
			t.Run(string(status), func(t *testing.T) {
				cs := fake.NewSimpleClientset()
				store := helmstorage.Init(helmdriver.NewSecrets(cs.CoreV1().Secrets(utils.MesheryNamespace)))
				require.NoError(t, store.Create(newTestHelmRelease(mesheryOperatorReleaseName, 1, "v1.0.88", status, nil)))

				got, err := helmActiveRelease(cs, utils.MesheryNamespace, mesheryOperatorReleaseName)
				require.NoError(t, err)
				assert.Nil(t, got)
			})
		}
	})
}
