package system

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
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

// `mesheryctl system start` on Docker writes the meshery service from the
// built-in utils.Services map over the downloaded install/docker/docker-compose.yaml.
// With no adapter components selected, that service must match the published
// compose: no ADAPTER_URLS pointing at adapters that are not started, and the
// Docker socket mounted.
func TestDockerMesheryServiceMatchesPublishedCompose(t *testing.T) {
	restoreDockerServicesAfterTest(t, "meshery", "watchtower")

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
	want := published.Services["meshery"]

	ctx := &config.Context{Endpoint: "http://localhost:9081", Platform: "docker", Channel: "stable", Version: "latest"}
	services, err := buildAllowedDockerServices(ctx, "latest", "")
	if err != nil {
		t.Fatalf("buildAllowedDockerServices: %v", err)
	}
	got := services["meshery"]

	hasPrefix := func(list []string, prefix string) bool {
		for _, v := range list {
			if strings.HasPrefix(v, prefix) {
				return true
			}
		}
		return false
	}
	if hasPrefix(got.Environment, "ADAPTER_URLS=") && !hasPrefix(want.Environment, "ADAPTER_URLS=") {
		t.Errorf("meshery service sets ADAPTER_URLS with no adapter components started; published compose does not: %v", got.Environment)
	}
	for _, v := range want.Volumes {
		if strings.Contains(v, "docker.sock") && !hasPrefix(got.Volumes, v) {
			t.Errorf("meshery service is missing volume %q from the published compose; got %v", v, got.Volumes)
		}
	}
}

// When adapter components are selected, ADAPTER_URLS must list exactly those
// adapters, so Meshery Server connects to what was started and nothing else.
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
	const want = "ADAPTER_URLS=meshery-istio:10000"
	if env := services["meshery"].Environment; !slices.Contains(env, want) {
		t.Errorf("meshery service environment = %v, want it to contain %q", env, want)
	}
}
