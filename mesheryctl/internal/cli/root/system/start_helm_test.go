package system

import (
	"errors"
	"testing"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkitkube "github.com/meshery/meshkit/utils/kubernetes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	helmrelease "helm.sh/helm/v3/pkg/release"
	helmstorage "helm.sh/helm/v3/pkg/storage"
	helmdriver "helm.sh/helm/v3/pkg/storage/driver"
	"k8s.io/client-go/kubernetes/fake"
)

func TestReleaseDeployed(t *testing.T) {
	tests := []struct {
		name      string
		revisions []helmrelease.Status
		want      bool
	}{
		{name: "not installed"},
		{name: "deployed", revisions: []helmrelease.Status{helmrelease.StatusDeployed}, want: true},
		{name: "failed install", revisions: []helmrelease.Status{helmrelease.StatusFailed}},
		{name: "failed upgrade", revisions: []helmrelease.Status{helmrelease.StatusDeployed, helmrelease.StatusFailed}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := fake.NewSimpleClientset()
			store := helmstorage.Init(helmdriver.NewSecrets(client.CoreV1().Secrets(utils.MesheryNamespace)))
			for i, status := range tt.revisions {
				require.NoError(t, store.Create(&helmrelease.Release{
					Name:      "meshery",
					Namespace: utils.MesheryNamespace,
					Version:   i + 1,
					Info:      &helmrelease.Info{Status: status},
				}))
			}
			assert.Equal(t, tt.want, releaseDeployed(client, utils.MesheryNamespace, "meshery"))
		})
	}
}

func TestApplyHelmChartsSkipsDeployedReleases(t *testing.T) {
	originalDeployed, originalApply := isReleaseDeployed, applyHelmChartFn
	t.Cleanup(func() { isReleaseDeployed, applyHelmChartFn = originalDeployed, originalApply })
	utils.SetupMeshkitLoggerTesting(t, false)

	tests := []struct {
		name     string
		action   meshkitkube.HelmChartAction
		deployed []string
		dryRun   bool
		want     []string
	}{
		{name: "nothing installed", action: meshkitkube.INSTALL, want: []string{"meshery", "meshery-operator"}},
		{name: "both installed", action: meshkitkube.INSTALL, deployed: []string{"meshery", "meshery-operator"}},
		{name: "only the operator installed", action: meshkitkube.INSTALL, deployed: []string{"meshery-operator"}, want: []string{"meshery"}},
		{name: "only the server installed", action: meshkitkube.INSTALL, deployed: []string{"meshery"}, want: []string{"meshery-operator"}},
		{name: "dry run renders deployed releases", action: meshkitkube.INSTALL, dryRun: true, deployed: []string{"meshery", "meshery-operator"}, want: []string{"meshery", "meshery-operator"}},
		{name: "upgrade applies both", action: meshkitkube.UPGRADE, deployed: []string{"meshery", "meshery-operator"}, want: []string{"meshery", "meshery-operator"}},
		{name: "uninstall removes both", action: meshkitkube.UNINSTALL, deployed: []string{"meshery", "meshery-operator"}, want: []string{"meshery", "meshery-operator"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deployed := map[string]bool{}
			for _, name := range tt.deployed {
				deployed[name] = true
			}
			isReleaseDeployed = func(_ *meshkitkube.Client, name string) bool { return deployed[name] }
			var applied []string
			applyHelmChartFn = func(_ *meshkitkube.Client, cfg meshkitkube.ApplyHelmChartConfig) error {
				applied = append(applied, cfg.ReleaseName)
				if deployed[cfg.ReleaseName] && cfg.Action == meshkitkube.INSTALL && !cfg.DryRun {
					return errors.New("cannot re-use a name that is still in use")
				}
				return nil
			}

			err := applyHelmCharts(&meshkitkube.Client{}, &config.Context{}, "latest", tt.dryRun, tt.action, "", "")

			require.NoError(t, err)
			assert.Equal(t, tt.want, applied)
		})
	}
}
