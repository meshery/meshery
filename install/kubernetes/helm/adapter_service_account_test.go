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

package helm

import (
	"strings"
	"testing"

	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	appsv1 "k8s.io/api/apps/v1"
	"sigs.k8s.io/yaml"
)

// Adapters whose parent values default serviceAccountNameOverride to meshery-server.
// meshery-cilium has its own guard (install/scripts/test_cilium_service_account.py).
var sharedAccountAdapters = []string{
	"meshery-istio", "meshery-linkerd", "meshery-consul",
	"meshery-kuma", "meshery-nsm", "meshery-traefik-mesh",
}

func renderAdapterAccountChart(t *testing.T, values map[string]any) (map[string]string, error) {
	t.Helper()
	chart, err := loader.LoadDir("meshery")
	if err != nil {
		t.Fatal(err)
	}
	if err := chartutil.ProcessDependencies(chart, values); err != nil {
		t.Fatal(err)
	}
	renderValues, err := chartutil.ToRenderValues(chart, values, chartutil.ReleaseOptions{Name: "meshery", Namespace: "meshery"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return engine.Render(chart, renderValues)
}

func renderedAdapterAccount(t *testing.T, rendered map[string]string, adapter string) string {
	t.Helper()
	manifest := rendered["meshery/charts/"+adapter+"/templates/deployment.yaml"]
	if manifest == "" {
		t.Fatalf("%s Deployment was not rendered", adapter)
	}
	var deploy appsv1.Deployment
	if err := yaml.Unmarshal([]byte(manifest), &deploy); err != nil {
		t.Fatalf("%s Deployment: %v", adapter, err)
	}
	return deploy.Spec.Template.Spec.ServiceAccountName
}

func TestAdaptersShareTheDefaultServerAccount(t *testing.T) {
	for _, adapter := range sharedAccountAdapters {
		t.Run(adapter, func(t *testing.T) {
			rendered, err := renderAdapterAccountChart(t, map[string]any{adapter: map[string]any{"enabled": true}})
			if err != nil {
				t.Fatal(err)
			}
			if got := renderedAdapterAccount(t, rendered, adapter); got != "meshery-server" {
				t.Fatalf("serviceAccountName = %q, want meshery-server", got)
			}
		})
	}
}

func TestAdapterOverrideFollowsCustomServerAccount(t *testing.T) {
	for _, adapter := range sharedAccountAdapters {
		t.Run(adapter, func(t *testing.T) {
			rendered, err := renderAdapterAccountChart(t, map[string]any{
				"serviceAccount": map[string]any{"name": "team-server"},
				adapter:          map[string]any{"enabled": true, "serviceAccountNameOverride": "team-server"},
			})
			if err != nil {
				t.Fatal(err)
			}
			if got := renderedAdapterAccount(t, rendered, adapter); got != "team-server" {
				t.Fatalf("serviceAccountName = %q, want team-server", got)
			}
		})
	}
}

// Clearing the override lets the adapter use its own serviceAccount settings instead.
func TestClearedOverrideUsesDedicatedAdapterAccount(t *testing.T) {
	for _, adapter := range sharedAccountAdapters {
		t.Run(adapter, func(t *testing.T) {
			rendered, err := renderAdapterAccountChart(t, map[string]any{
				"serviceAccount": map[string]any{"name": "team-server"},
				adapter: map[string]any{
					"enabled":                    true,
					"serviceAccountNameOverride": "",
					"serviceAccount":             map[string]any{"create": true, "name": adapter + "-sa"},
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			if got := renderedAdapterAccount(t, rendered, adapter); got != adapter+"-sa" {
				t.Fatalf("serviceAccountName = %q, want %s-sa", got, adapter)
			}
			if !strings.Contains(rendered["meshery/charts/"+adapter+"/templates/serviceaccount.yaml"], "name: "+adapter+"-sa") {
				t.Fatalf("%s did not render its dedicated ServiceAccount", adapter)
			}
		})
	}
}

// With only serviceAccount.name changed, the release creates team-server, yet each adapter still
// references meshery-server, which no longer exists, so Kubernetes refuses to create the adapter
// Pods. The render must fail and say what to set, as it already does for meshery-cilium.
func TestCustomServerAccountRequiresAdapterSelection(t *testing.T) {
	for _, adapter := range sharedAccountAdapters {
		t.Run(adapter, func(t *testing.T) {
			rendered, err := renderAdapterAccountChart(t, map[string]any{
				"serviceAccount": map[string]any{"name": "team-server"},
				adapter:          map[string]any{"enabled": true},
			})
			if err == nil {
				t.Fatalf("rendered %s with serviceAccountName %q, a ServiceAccount this release does not create",
					adapter, renderedAdapterAccount(t, rendered, adapter))
			}
			for _, want := range []string{`Meshery Server uses ServiceAccount "team-server"`, "Set " + adapter + ".serviceAccountNameOverride", "clear it to use " + adapter + ".serviceAccount"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not contain %q", err, want)
				}
			}
		})
	}
}

func TestDisabledAdaptersAllowCustomServerAccount(t *testing.T) {
	if _, err := renderAdapterAccountChart(t, map[string]any{"serviceAccount": map[string]any{"name": "team-server"}}); err != nil {
		t.Fatal(err)
	}
}
