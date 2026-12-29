package system

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	pkgconstants "github.com/meshery/meshery/mesheryctl/pkg/constants"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"gopkg.in/yaml.v2"
)

// buildAllowedDockerServices writes the services it builds back into the
// package-level utils.Services map. Restore the entries a test touches so the
// result does not depend on test order.
func restoreDockerServicesAfterTest(t *testing.T, names ...string) {
	t.Helper()
	saved := make(map[string]utils.Service, len(names))
	for _, name := range names {
		s := utils.Services[name]
		s.Environment = append([]string(nil), s.Environment...)
		s.Volumes = append([]string(nil), s.Volumes...)
		saved[name] = s
	}
	t.Cleanup(func() {
		for name, s := range saved {
			utils.Services[name] = s
		}
	})
}

// envMap splits "KEY=value" entries into a map of the last value seen per key.
func envMap(env []string) map[string]string {
	m := make(map[string]string, len(env))
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		m[k] = v
	}
	return m
}

// countEnv returns how many entries set key.
func countEnv(env []string, key string) int {
	n := 0
	for _, kv := range env {
		if k, _, _ := strings.Cut(kv, "="); k == key {
			n++
		}
	}
	return n
}

// publishedMesheryService returns the meshery service's environment and volumes
// from install/docker/docker-compose.yaml, failing if that service is absent.
func publishedMesheryService(t *testing.T) (env, volumes []string) {
	t.Helper()
	_, filename, _, _ := runtime.Caller(0)
	composePath := filepath.Join(filepath.Dir(filename), "..", "..", "..", "..", "..", "install", "docker", "docker-compose.yaml")
	raw, err := os.ReadFile(composePath)
	if err != nil {
		t.Fatalf("read published compose: %v", err)
	}
	var published struct {
		Services map[string]struct {
			Environment []string `yaml:"environment"`
			Volumes     []string `yaml:"volumes"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(raw, &published); err != nil {
		t.Fatalf("parse published compose: %v", err)
	}
	svc, ok := published.Services["meshery"]
	if !ok {
		t.Fatal("published compose has no meshery service to compare against")
	}
	return svc.Environment, svc.Volumes
}

// `mesheryctl system start` on Docker writes the meshery service from the
// built-in utils.Services map over the downloaded install/docker/docker-compose.yaml.
// With no adapter components selected, that service must match the published
// compose: the same environment (bar the provider and callback values injected
// at start) and volumes, with no ADAPTER_URLS pointing at adapters that are not
// started.
func TestDockerMesheryServiceMatchesPublishedCompose(t *testing.T) {
	restoreDockerServicesAfterTest(t, "meshery", "watchtower")

	wantEnv, wantVolumes := publishedMesheryService(t)

	ctx := &config.Context{Endpoint: "http://localhost:9081", Platform: "docker", Channel: "stable", Version: "latest"}
	services, err := buildAllowedDockerServices(ctx, "latest", "")
	if err != nil {
		t.Fatalf("buildAllowedDockerServices: %v", err)
	}
	got := services["meshery"]
	gotEnv := envMap(got.Environment)

	// The provider list is sourced from install/providers.env and the provider
	// name and callback URL are injected at start, so compare presence for those
	// and exact values for every other published env var.
	injected := map[string]bool{"PROVIDER_BASE_URLS": true}
	for _, kv := range wantEnv {
		k, v, _ := strings.Cut(kv, "=")
		gv, ok := gotEnv[k]
		if !ok {
			t.Errorf("built-in meshery service is missing env %q from the published compose", k)
			continue
		}
		if !injected[k] && gv != v {
			t.Errorf("env %q = %q, want %q (from published compose)", k, gv, v)
		}
	}

	// The comparison must also run the other way: a key the built-in service
	// still sets after the published compose dropped it would otherwise pass.
	// PROVIDER and MESHERY_SERVER_CALLBACK_URL are injected at start and are not
	// part of the published compose, so exclude them from the reverse check.
	runtimeInjected := map[string]bool{pkgconstants.ProviderENV: true, pkgconstants.CallbackURLENV: true}
	wantKeys := envMap(wantEnv)
	for k := range gotEnv {
		if runtimeInjected[k] {
			continue
		}
		if _, ok := wantKeys[k]; !ok {
			t.Errorf("built-in meshery service sets env %q that is not in the published compose", k)
		}
	}

	// No adapter components were selected, so ADAPTER_URLS must be unset, like
	// the published compose.
	if _, ok := gotEnv["ADAPTER_URLS"]; ok {
		t.Errorf("meshery service set ADAPTER_URLS with no adapter components started: %v", got.Environment)
	}

	// Volumes must match the published compose exactly.
	gotVols := append([]string(nil), got.Volumes...)
	wantVols := append([]string(nil), wantVolumes...)
	sort.Strings(gotVols)
	sort.Strings(wantVols)
	if !slices.Equal(gotVols, wantVols) {
		t.Errorf("meshery volumes = %v, want %v (from published compose)", got.Volumes, wantVolumes)
	}
}

// When adapter components are selected, ADAPTER_URLS must list exactly those
// adapters, in a single entry, so Meshery Server connects to what was started
// and nothing else.
func TestDockerMesheryServiceAdapterURLsFollowComponents(t *testing.T) {
	restoreDockerServicesAfterTest(t, "meshery", "watchtower", "meshery-istio")

	ctx := &config.Context{
		Endpoint:   "http://localhost:9081",
		Platform:   "docker",
		Channel:    "stable",
		Version:    "latest",
		Components: []string{"meshery-istio"},
	}
	services, err := buildAllowedDockerServices(ctx, "latest", "")
	if err != nil {
		t.Fatalf("buildAllowedDockerServices: %v", err)
	}
	if _, ok := services["meshery-istio"]; !ok {
		t.Fatalf("meshery-istio is not in the services to start: %v", services)
	}
	env := services["meshery"].Environment
	if n := countEnv(env, "ADAPTER_URLS"); n != 1 {
		t.Fatalf("want exactly one ADAPTER_URLS entry, got %d in %v", n, env)
	}
	if got := envMap(env)["ADAPTER_URLS"]; got != "meshery-istio:10000" {
		t.Errorf("ADAPTER_URLS = %q, want %q", got, "meshery-istio:10000")
	}
}

// meshery and watchtower are required services, not adapters, so selecting them
// as components must not register them in ADAPTER_URLS.
func TestDockerAdapterURLsExcludeRequiredServices(t *testing.T) {
	restoreDockerServicesAfterTest(t, "meshery", "watchtower")

	ctx := &config.Context{
		Endpoint:   "http://localhost:9081",
		Platform:   "docker",
		Channel:    "stable",
		Version:    "latest",
		Components: []string{"meshery", "watchtower"},
	}
	services, err := buildAllowedDockerServices(ctx, "latest", "")
	if err != nil {
		t.Fatalf("buildAllowedDockerServices: %v", err)
	}
	if _, ok := envMap(services["meshery"].Environment)["ADAPTER_URLS"]; ok {
		t.Errorf("ADAPTER_URLS set from required services: %v", services["meshery"].Environment)
	}
}

// buildAllowedDockerServices caches the meshery service in utils.Services, so a
// later call with no adapters must not keep an earlier call's ADAPTER_URLS.
func TestDockerAdapterURLsResetBetweenCalls(t *testing.T) {
	restoreDockerServicesAfterTest(t, "meshery", "watchtower", "meshery-istio")

	withIstio := &config.Context{
		Endpoint:   "http://localhost:9081",
		Platform:   "docker",
		Channel:    "stable",
		Version:    "latest",
		Components: []string{"meshery-istio"},
	}
	if _, err := buildAllowedDockerServices(withIstio, "latest", ""); err != nil {
		t.Fatalf("first call: %v", err)
	}

	noComponents := &config.Context{Endpoint: "http://localhost:9081", Platform: "docker", Channel: "stable", Version: "latest"}
	services, err := buildAllowedDockerServices(noComponents, "latest", "")
	if err != nil {
		t.Fatalf("second call: %v", err)
	}
	if _, ok := envMap(services["meshery"].Environment)["ADAPTER_URLS"]; ok {
		t.Errorf("second call with no components kept a stale ADAPTER_URLS: %v", services["meshery"].Environment)
	}
}

// A context env that sets adapter_urls must not produce a second ADAPTER_URLS
// entry: the value derived from the started adapters wins, in a single entry.
func TestDockerAdapterURLsFromContextEnvDoNotDuplicate(t *testing.T) {
	restoreDockerServicesAfterTest(t, "meshery", "watchtower", "meshery-istio")

	ctx := &config.Context{
		Endpoint:   "http://localhost:9081",
		Platform:   "docker",
		Channel:    "stable",
		Version:    "latest",
		Components: []string{"meshery-istio"},
		EnvVars:    map[string]any{"adapter_urls": "meshery-linkerd:10001"},
	}
	services, err := buildAllowedDockerServices(ctx, "latest", "")
	if err != nil {
		t.Fatalf("buildAllowedDockerServices: %v", err)
	}
	env := services["meshery"].Environment
	if n := countEnv(env, "ADAPTER_URLS"); n != 1 {
		t.Fatalf("want exactly one ADAPTER_URLS entry, got %d in %v", n, env)
	}
	if got := envMap(env)["ADAPTER_URLS"]; got != "meshery-istio:10000" {
		t.Errorf("ADAPTER_URLS = %q, want %q (derived from the started adapter)", got, "meshery-istio:10000")
	}
}

// meshery-consul and meshery-nsm only publish edge-latest images on Docker Hub,
// so buildAllowedDockerServices must keep edge-latest for them even on the
// stable channel while other adapters still follow the context channel.
func TestBuildAllowedDockerServicesEdgeOnlyAdapters(t *testing.T) {
	restoreDockerServicesAfterTest(t, "meshery", "watchtower", "meshery-consul", "meshery-nsm", "meshery-istio")

	if got := utils.Services["meshery-consul"].Image; got != "meshery/meshery-consul:edge-latest" {
		t.Errorf("default meshery-consul image = %q, want %q", got, "meshery/meshery-consul:edge-latest")
	}
	if got := utils.Services["meshery-nsm"].Image; got != "meshery/meshery-nsm:edge-latest" {
		t.Errorf("default meshery-nsm image = %q, want %q", got, "meshery/meshery-nsm:edge-latest")
	}

	ctx := &config.Context{
		Endpoint:   "http://localhost:9081",
		Platform:   "docker",
		Channel:    "stable",
		Version:    "latest",
		Components: []string{"meshery-consul", "meshery-nsm", "meshery-istio"},
	}
	services, err := buildAllowedDockerServices(ctx, "latest", "")
	if err != nil {
		t.Fatalf("buildAllowedDockerServices: %v", err)
	}

	wantImages := map[string]string{
		"meshery":        "meshery/meshery:stable-latest",
		"meshery-consul": "meshery/meshery-consul:edge-latest",
		"meshery-nsm":    "meshery/meshery-nsm:edge-latest",
		"meshery-istio":  "meshery/meshery-istio:stable-latest",
	}
	for name, want := range wantImages {
		if got := services[name].Image; got != want {
			t.Errorf("%s image = %q, want %q", name, got, want)
		}
	}
}
