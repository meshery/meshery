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
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/labels"
	"sigs.k8s.io/yaml"
)

var adapterCharts = []string{
	"meshery-istio", "meshery-linkerd", "meshery-consul", "meshery-kuma",
	"meshery-nsm", "meshery-traefik-mesh", "meshery-cilium",
}

// Adapters serve gRPC, so an HTTP request to them is reset. The connection
// test checks that the adapter Service accepts a TCP connection, and its Pod
// stays out of that Service.
func TestAdapterConnectionTestChecksServiceWithoutJoiningIt(t *testing.T) {
	overrides := map[string]any{"fullnameOverride": "custom-adapter", "service": map[string]any{"port": 19081}}
	for _, adapter := range adapterCharts {
		for scenario, extra := range map[string]map[string]any{"default": nil, "overrides": overrides} {
			t.Run(adapter+"/"+scenario, func(t *testing.T) {
				chart, err := loader.LoadDir(filepath.Join("meshery", "charts", adapter))
				if err != nil {
					t.Fatal(err)
				}
				values := map[string]any{"testCase": map[string]any{"enabled": true}}
				maps.Copy(values, extra)
				renderValues, err := chartutil.ToRenderValues(chart, values, chartutil.ReleaseOptions{Name: "demo", Namespace: "adapters"}, nil)
				if err != nil {
					t.Fatal(err)
				}
				rendered, err := engine.Render(chart, renderValues)
				if err != nil {
					t.Fatal(err)
				}

				var svc corev1.Service
				var deploy appsv1.Deployment
				var hook corev1.Pod
				for name, obj := range map[string]any{
					"service.yaml": &svc, "deployment.yaml": &deploy, "tests/test-connection.yaml": &hook,
				} {
					manifest := rendered[adapter+"/templates/"+name]
					if manifest == "" {
						t.Fatalf("missing %s", name)
					}
					if err := yaml.Unmarshal([]byte(manifest), obj); err != nil {
						t.Fatalf("%s: %v", name, err)
					}
				}

				if len(svc.Spec.Ports) != 1 || len(hook.Spec.Containers) != 1 {
					t.Fatalf("expected one Service port and one test container, got %v and %d", svc.Spec.Ports, len(hook.Spec.Containers))
				}
				if scenario == "overrides" && (svc.Name != "custom-adapter" || svc.Spec.Ports[0].Port != 19081) {
					t.Fatalf("Service is %s:%d, want the overrides custom-adapter:19081", svc.Name, svc.Spec.Ports[0].Port)
				}
				container := hook.Spec.Containers[0]
				got := slices.Concat(container.Command, container.Args)
				want := []string{"nc", "-z", "-w", "5", svc.Name, strconv.Itoa(int(svc.Spec.Ports[0].Port))}
				if !slices.Equal(got, want) {
					t.Errorf("test runs %q, want a TCP check %q", got, want)
				}

				if got := hook.Labels["app.kubernetes.io/instance"]; got != "demo" {
					t.Errorf("test Pod release label = %q, want demo", got)
				}
				selector := labels.SelectorFromSet(svc.Spec.Selector)
				if selector.Empty() || !selector.Matches(labels.Set(deploy.Spec.Template.Labels)) {
					t.Fatalf("Service selector %q does not select the adapter Pod template", selector)
				}
				if selector.Matches(labels.Set(hook.Labels)) {
					t.Errorf("Service selector %q also selects test Pod %s", selector, hook.Name)
				}
			})
		}
	}
}

func TestAdapterDeploymentProbes(t *testing.T) {
	for _, tc := range []struct {
		name                string
		liveness, readiness bool
	}{
		{name: "defaults"},
		{name: "liveness", liveness: true},
		{name: "readiness", readiness: true},
		{name: "both", liveness: true, readiness: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			values := map[string]any{}
			for _, adapter := range adapterCharts {
				settings := map[string]any{"enabled": true}
				if tc.liveness || tc.readiness {
					settings["probe"] = map[string]any{
						"livenessProbe":  map[string]any{"enabled": tc.liveness},
						"readinessProbe": map[string]any{"enabled": tc.readiness},
					}
				}
				values[adapter] = settings
			}
			rendered, err := renderAdapterAccountChart(t, values)
			if err != nil {
				t.Fatal(err)
			}
			for _, adapter := range adapterCharts {
				t.Run(adapter, func(t *testing.T) {
					var deploy appsv1.Deployment
					if err := yaml.Unmarshal([]byte(rendered["meshery/charts/"+adapter+"/templates/deployment.yaml"]), &deploy); err != nil {
						t.Fatal(err)
					}
					containers := deploy.Spec.Template.Spec.Containers
					if len(containers) != 1 || len(containers[0].Ports) != 1 {
						t.Fatalf("expected one adapter container with one listener, got %+v", containers)
					}
					container := containers[0]
					check := func(name string, probe *corev1.Probe, enabled bool) {
						t.Helper()
						if !enabled {
							if probe != nil {
								t.Errorf("%s unexpectedly enabled", name)
							}
							return
						}
						if probe == nil || probe.TCPSocket == nil || probe.TCPSocket.Port.StrVal != container.Ports[0].Name || probe.HTTPGet != nil {
							t.Errorf("%s = %+v, want a TCP probe on listener %q", name, probe, container.Ports[0].Name)
						}
					}
					check("liveness", container.LivenessProbe, tc.liveness)
					check("readiness", container.ReadinessProbe, tc.readiness)
				})
			}
		})
	}
}
