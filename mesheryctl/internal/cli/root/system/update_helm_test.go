package system

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	c "github.com/meshery/meshery/mesheryctl/pkg/constants"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkitkube "github.com/meshery/meshkit/utils/kubernetes"
	"github.com/spf13/viper"
)

// TestUpgradeMesheryHelmChartsPassesCallbackURL verifies that system update on
// Kubernetes upgrades the Helm charts with the callback and provider URLs
// configured for Meshery, as system start installs them.
func TestUpgradeMesheryHelmChartsPassesCallbackURL(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.Set(c.CallbackURLENV, "https://meshery.example.com/api/user/token")
	viper.Set(c.ProviderURLsENV, "https://provider.example.com")

	type helmCall struct {
		version     string
		action      meshkitkube.HelmChartAction
		callbackURL string
		providerURL string
	}
	var calls []helmCall
	prev := applyHelmChartsFn
	applyHelmChartsFn = func(_ *meshkitkube.Client, _ *config.Context, version string, _ bool, act meshkitkube.HelmChartAction, callbackURL, providerURL string) error {
		calls = append(calls, helmCall{version, act, callbackURL, providerURL})
		return nil
	}
	t.Cleanup(func() { applyHelmChartsFn = prev })

	ctx := &config.Context{Platform: "kubernetes", Channel: "stable", Version: "latest"}
	if err := upgradeMesheryHelmCharts(nil, ctx, "latest"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	want := helmCall{"latest", meshkitkube.UPGRADE, "https://meshery.example.com/api/user/token", "https://provider.example.com"}
	if len(calls) != 1 || calls[0] != want {
		t.Errorf("expected one Helm call %+v, got %+v", want, calls)
	}
}

// TestUpdateKubernetesDeployment verifies that system update starts Meshery when
// it is not running, because Helm cannot upgrade a release that is not installed.
func TestUpdateKubernetesDeployment(t *testing.T) {
	tests := []struct {
		name      string
		running   bool
		skipReset bool
		want      []string
	}{
		{"running", true, false, []string{"upgrade latest"}},
		{"running with --skip-reset", true, true, nil},
		{"not running", false, false, []string{"start latest"}},
		{"not running with --skip-reset", false, true, []string{"start latest"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// The context is pinned until the user agrees to supersede the version.
			configPath := filepath.Join(t.TempDir(), "config.yaml")
			meshconfig := "contexts:\n  local:\n    platform: kubernetes\n    channel: stable\n    version: v1.0.80\ncurrent-context: local\n"
			if err := os.WriteFile(configPath, []byte(meshconfig), 0o600); err != nil {
				t.Fatal(err)
			}
			viper.Reset()
			t.Cleanup(viper.Reset)
			viper.SetConfigFile(configPath)
			if err := viper.ReadInConfig(); err != nil {
				t.Fatal(err)
			}

			prevFolder := utils.MesheryFolder
			t.Cleanup(func() { utils.MesheryFolder = prevFolder })
			utils.MesheryFolder = t.TempDir()

			var calls []string
			prevHelm, prevStart, prevSkipReset := applyHelmChartsFn, startFn, utils.SkipResetFlag
			t.Cleanup(func() { applyHelmChartsFn, startFn, utils.SkipResetFlag = prevHelm, prevStart, prevSkipReset })
			utils.SkipResetFlag = tt.skipReset
			applyHelmChartsFn = func(_ *meshkitkube.Client, _ *config.Context, version string, _ bool, _ meshkitkube.HelmChartAction, _, _ string) error {
				if _, err := os.Stat(filepath.Join(utils.MesheryFolder, utils.ManifestsFolder)); err != nil {
					t.Errorf("the charts cannot be downloaded: %v", err)
				}
				calls = append(calls, "upgrade "+version)
				return nil
			}
			startFn = func() error {
				// start reads the version to deploy from the meshconfig.
				cfg, err := config.GetMesheryCtl(viper.GetViper())
				if err != nil {
					return err
				}
				calls = append(calls, "start "+cfg.Contexts["local"].Version)
				return nil
			}

			ctx := &config.Context{Platform: "kubernetes", Channel: "stable", Version: "latest"}
			if err := updateKubernetesDeployment(nil, ctx, "local", tt.running); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !slices.Equal(calls, tt.want) {
				t.Errorf("expected calls %q, got %q", tt.want, calls)
			}
		})
	}
}
