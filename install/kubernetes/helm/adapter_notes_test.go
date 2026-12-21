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
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/yaml"
)

func TestAdapterClusterIPPortForwardNotes(t *testing.T) {
	for _, adapter := range []string{"meshery-cilium", "meshery-traefik-mesh"} {
		for _, tc := range []struct {
			name   string
			values map[string]any
		}{
			{"default", nil},
			{"overrides", map[string]any{"fullnameOverride": "custom-adapter", "service": map[string]any{"port": 19081}}},
		} {
			t.Run(adapter+"/"+tc.name, func(t *testing.T) {
				chart, err := loader.LoadDir(filepath.Join("meshery", "charts", adapter))
				if err != nil {
					t.Fatal(err)
				}
				release := chartutil.ReleaseOptions{Name: "demo", Namespace: "adapters"}
				values, err := chartutil.ToRenderValues(chart, tc.values, release, nil)
				if err != nil {
					t.Fatal(err)
				}
				rendered, err := engine.Render(chart, values)
				if err != nil {
					t.Fatal(err)
				}
				var svc corev1.Service
				base := adapter + "/templates/"
				if err := yaml.Unmarshal([]byte(rendered[base+"service.yaml"]), &svc); err != nil {
					t.Fatal(err)
				}
				if len(svc.Spec.Ports) != 1 {
					t.Fatalf("expected one Service port, got %v", svc.Spec.Ports)
				}
				want := fmt.Sprintf("kubectl --namespace %s port-forward svc/%s 9081:%d", svc.Namespace, svc.Name, svc.Spec.Ports[0].Port)
				notes := rendered[base+"NOTES.txt"]
				for line := range strings.SplitSeq(notes, "\n") {
					if strings.TrimSpace(line) == want {
						return
					}
				}
				t.Errorf("expected command %q in notes:\n%s", want, notes)
			})
		}
	}
}
