package system

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	c "github.com/meshery/meshery/mesheryctl/pkg/constants"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	meshkitkube "github.com/meshery/meshkit/utils/kubernetes"
	"github.com/spf13/viper"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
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

// updateFixture replaces the cluster calls of updateKubernetesDeployment, with a
// meshconfig that is pinned to v1.0.80 until the user agrees to supersede it.
type updateFixture struct {
	running    bool
	runningErr error
	deployed   bool
	startErr   error
	calls      []string
}

func (f *updateFixture) install(t *testing.T) {
	t.Helper()
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	meshconfig := "contexts:\n  local:\n    platform: kubernetes\n    channel: stable\n    version: v1.0.80\n    endpoint: " + pinnedEndpoint + "\ncurrent-context: local\n"
	if err := os.WriteFile(configPath, []byte(meshconfig), 0o600); err != nil {
		t.Fatal(err)
	}
	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.SetConfigFile(configPath)
	if err := viper.ReadInConfig(); err != nil {
		t.Fatal(err)
	}

	prevFolder, prevSkipReset := utils.MesheryFolder, utils.SkipResetFlag
	prevHelm, prevStart, prevRunning, prevUpgradable := applyHelmChartsFn, startFn, componentsRunningFn, helmReleasesUpgradableFn
	t.Cleanup(func() {
		utils.MesheryFolder, utils.SkipResetFlag = prevFolder, prevSkipReset
		applyHelmChartsFn, startFn, componentsRunningFn, helmReleasesUpgradableFn = prevHelm, prevStart, prevRunning, prevUpgradable
	})
	utils.MesheryFolder = t.TempDir()

	componentsRunningFn = func(string) (bool, error) { return f.running, f.runningErr }
	helmReleasesUpgradableFn = func(*meshkitkube.Client) (bool, error) { return f.deployed, nil }
	applyHelmChartsFn = func(_ *meshkitkube.Client, _ *config.Context, version string, _ bool, _ meshkitkube.HelmChartAction, _, _ string) error {
		if _, err := os.Stat(filepath.Join(utils.MesheryFolder, utils.ManifestsFolder)); err != nil {
			t.Errorf("the charts cannot be downloaded: %v", err)
		}
		f.calls = append(f.calls, "upgrade "+version)
		return nil
	}
	// start reads the version to deploy from the meshconfig, and saves the
	// endpoint that it finds for Meshery Server.
	startFn = func() error {
		f.calls = append(f.calls, "start "+savedSetting(t, "version"))
		cfg, err := config.GetMesheryCtl(viper.GetViper())
		if err != nil {
			t.Fatal(err)
		}
		ctx := cfg.Contexts["local"]
		ctx.SetEndpoint(startedEndpoint)
		if err := config.UpdateContextInConfig(&ctx, "local"); err != nil {
			t.Fatal(err)
		}
		return f.startErr
	}
}

const (
	pinnedEndpoint  = "http://localhost:9081"
	startedEndpoint = "http://10.0.0.7:30081"
)

// savedSetting returns a setting of the context in the meshconfig file.
func savedSetting(t *testing.T, key string) string {
	t.Helper()
	v := viper.New()
	v.SetConfigFile(viper.ConfigFileUsed())
	if err := v.ReadInConfig(); err != nil {
		t.Fatal(err)
	}
	return v.GetString("contexts.local." + key)
}

// TestUpdateKubernetesDeployment verifies that system update starts Meshery when
// it is not installed, because Helm cannot upgrade a release that is not
// installed, and upgrades it otherwise.
func TestUpdateKubernetesDeployment(t *testing.T) {
	tests := []struct {
		name      string
		running   bool
		deployed  bool
		skipReset bool
		want      []string
		endpoint  string
	}{
		{"running", true, true, false, []string{"upgrade latest"}, pinnedEndpoint},
		{"running with --skip-reset", true, true, true, nil, pinnedEndpoint},
		{"not installed", false, false, false, []string{"start latest"}, startedEndpoint},
		{"not installed with --skip-reset", false, false, true, []string{"start latest"}, startedEndpoint},
		{"deployments deleted", false, true, false, []string{"upgrade latest"}, pinnedEndpoint},
		{"deployments deleted with --skip-reset", false, true, true, []string{"upgrade latest"}, pinnedEndpoint},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &updateFixture{running: tt.running, deployed: tt.deployed}
			f.install(t)
			utils.SkipResetFlag = tt.skipReset

			ctx := &config.Context{Platform: "kubernetes", Channel: "stable", Version: "latest"}
			if err := updateKubernetesDeployment(nil, ctx, "local"); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !slices.Equal(f.calls, tt.want) {
				t.Errorf("expected calls %q, got %q", tt.want, f.calls)
			}
			if got := savedSetting(t, "version"); got != "latest" {
				t.Errorf("expected the meshconfig to have latest, got %q", got)
			}
			if got := savedSetting(t, "endpoint"); got != tt.endpoint {
				t.Errorf("expected the meshconfig to have endpoint %q, got %q", tt.endpoint, got)
			}
		})
	}
}

// TestUpdateKubernetesDeploymentStartFails verifies that a failed start keeps
// the version that the context was pinned to, since the update did not complete.
func TestUpdateKubernetesDeploymentStartFails(t *testing.T) {
	f := &updateFixture{startErr: errors.New("image pull failed")}
	f.install(t)
	logs := utils.SetupMeshkitLoggerTesting(t, false)

	ctx := &config.Context{Platform: "kubernetes", Channel: "stable", Version: "latest"}
	err := updateKubernetesDeployment(nil, ctx, "local")
	if code := meshkiterrors.GetCode(err); code != ErrRestartMesheryCode {
		t.Errorf("expected error code %s, got %s: %v", ErrRestartMesheryCode, code, err)
	}
	if err == nil || !strings.Contains(meshkiterrors.GetLDescription(err), "image pull failed") {
		t.Errorf("the error does not give the cause: %v", err)
	}
	if !strings.Contains(logs.String(), "mesheryctl system dashboard") {
		t.Errorf("the log does not say how to save the endpoint: %q", logs.String())
	}
	if want := []string{"start latest"}; !slices.Equal(f.calls, want) {
		t.Errorf("expected calls %q, got %q", want, f.calls)
	}
	if got := savedSetting(t, "version"); got != "v1.0.80" {
		t.Errorf("expected the meshconfig to keep v1.0.80, got %q", got)
	}
	if got := savedSetting(t, "endpoint"); got != startedEndpoint {
		t.Errorf("expected the meshconfig to have endpoint %q, got %q", startedEndpoint, got)
	}
}

// TestUpdateKubernetesDeploymentFollowsHelmHistory verifies that a release which
// Helm still knows is upgraded, because Helm refuses to install it again.
func TestUpdateKubernetesDeploymentFollowsHelmHistory(t *testing.T) {
	for status, want := range map[string]string{
		"deployed":    "upgrade latest",
		"failed":      "upgrade latest",
		"superseded":  "upgrade latest",
		"uninstalled": "start latest",
	} {
		t.Run(status, func(t *testing.T) {
			f := &updateFixture{}
			f.install(t)
			client := k8sfake.NewSimpleClientset(
				helmRevision(utils.MesheryNamespace, "meshery", 1, status),
				helmRevision(utils.MesheryNamespace, "meshery-operator", 1, status),
			)
			helmReleasesUpgradableFn = func(*meshkitkube.Client) (bool, error) { return helmReleasesUpgradable(client) }

			ctx := &config.Context{Platform: "kubernetes", Channel: "stable", Version: "latest"}
			if err := updateKubernetesDeployment(nil, ctx, "local"); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !slices.Equal(f.calls, []string{want}) {
				t.Errorf("expected call %q, got %q", want, f.calls)
			}
		})
	}
}

// TestUpdateKubernetesDeploymentHelmLookupFails verifies that nothing is changed
// when the Helm releases cannot be read, and that the error says why.
func TestUpdateKubernetesDeploymentHelmLookupFails(t *testing.T) {
	f := &updateFixture{}
	f.install(t)
	client := k8sfake.NewSimpleClientset()
	client.PrependReactor("list", "secrets", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("secrets is forbidden")
	})
	helmReleasesUpgradableFn = func(*meshkitkube.Client) (bool, error) { return helmReleasesUpgradable(client) }

	ctx := &config.Context{Platform: "kubernetes", Channel: "stable", Version: "latest"}
	err := updateKubernetesDeployment(nil, ctx, "local")
	if code := meshkiterrors.GetCode(err); code != ErrK8sQueryCode {
		t.Errorf("expected error code %s, got %s: %v", ErrK8sQueryCode, code, err)
	}
	if err == nil || !strings.Contains(meshkiterrors.GetLDescription(err), "secrets is forbidden") {
		t.Errorf("the error does not give the cause: %v", err)
	}
	if len(f.calls) != 0 {
		t.Errorf("expected no calls, got %q", f.calls)
	}
	if got := savedSetting(t, "version"); got != "v1.0.80" {
		t.Errorf("expected the meshconfig to keep v1.0.80, got %q", got)
	}
}

// TestUpdateKubernetesDeploymentRunningCheckFails verifies that nothing is
// changed when it is not known whether Meshery is running.
func TestUpdateKubernetesDeploymentRunningCheckFails(t *testing.T) {
	f := &updateFixture{runningErr: errors.New("forbidden")}
	f.install(t)

	ctx := &config.Context{Platform: "kubernetes", Channel: "stable", Version: "latest"}
	if err := updateKubernetesDeployment(nil, ctx, "local"); !errors.Is(err, f.runningErr) {
		t.Errorf("expected %v, got %v", f.runningErr, err)
	}
	if len(f.calls) != 0 {
		t.Errorf("expected no calls, got %q", f.calls)
	}
	if got := savedSetting(t, "version"); got != "v1.0.80" {
		t.Errorf("expected the meshconfig to keep v1.0.80, got %q", got)
	}
}

// helmRevision returns the secret in which Helm keeps a revision of a release.
func helmRevision(namespace, release string, version int, status string) *corev1.Secret {
	return &corev1.Secret{ObjectMeta: metav1.ObjectMeta{
		Namespace: namespace,
		Name:      fmt.Sprintf("sh.helm.release.v1.%s.v%d", release, version),
		Labels:    map[string]string{"owner": "helm", "name": release, "version": strconv.Itoa(version), "status": status},
	}}
}

// TestHelmReleasesUpgradable verifies that both Meshery releases need a revision
// that Helm can upgrade: a deployed one, or a latest one that failed or was superseded.
func TestHelmReleasesUpgradable(t *testing.T) {
	revision := helmRevision
	ns := utils.MesheryNamespace
	operator := revision(ns, "meshery-operator", 1, "deployed")
	tests := []struct {
		name    string
		secrets []runtime.Object
		want    bool
	}{
		{"none", nil, false},
		{"both", []runtime.Object{revision(ns, "meshery", 1, "deployed"), operator}, true},
		{"server only", []runtime.Object{revision(ns, "meshery", 1, "deployed")}, false},
		{"operator only", []runtime.Object{operator}, false},
		{"only a failed revision", []runtime.Object{revision(ns, "meshery", 1, "failed"), operator}, true},
		{"only a superseded revision", []runtime.Object{revision(ns, "meshery", 1, "superseded"), operator}, true},
		{"failed after deployed", []runtime.Object{revision(ns, "meshery", 1, "deployed"), revision(ns, "meshery", 2, "failed"), operator}, true},
		{"uninstalled after failed", []runtime.Object{revision(ns, "meshery", 9, "failed"), revision(ns, "meshery", 10, "uninstalled"), operator}, false},
		{"pending", []runtime.Object{revision(ns, "meshery", 1, "pending-install"), operator}, false},
		{"other namespace", []runtime.Object{revision("default", "meshery", 1, "deployed"), revision("default", "meshery-operator", 1, "deployed")}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := helmReleasesUpgradable(k8sfake.NewSimpleClientset(tt.secrets...))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Errorf("expected %v, got %v", tt.want, got)
			}
		})
	}
}
