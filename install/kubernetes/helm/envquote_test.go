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
	"path/filepath"
	"runtime"
	"testing"

	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	"sigs.k8s.io/yaml"
)

// deployment is the subset of a rendered Deployment we assert on: the env
// entries of the first container in the pod template.
type deployment struct {
	Spec struct {
		Template struct {
			Spec struct {
				Containers []struct {
					Env []struct {
						Name  string `json:"name"`
						Value any    `json:"value"`
					} `json:"env"`
				} `json:"containers"`
			} `json:"spec"`
		} `json:"template"`
	} `json:"spec"`
}

// renderDeploymentEnv loads the chart at chartDir, renders it with the given
// container env map, and returns the env name->value pairs of the first
// container in the chart's templates/deployment.yaml.
func renderDeploymentEnv(t *testing.T, chartDir, renderedKey string, env map[string]any) map[string]any {
	t.Helper()

	chrt, err := loader.LoadDir(chartDir)
	if err != nil {
		t.Fatalf("load chart %s: %v", chartDir, err)
	}

	values := map[string]any{"env": env}
	renderVals, err := chartutil.ToRenderValues(chrt, values, chartutil.ReleaseOptions{Name: "release-test", Namespace: "default"}, nil)
	if err != nil {
		t.Fatalf("build render values for %s: %v", chartDir, err)
	}

	rendered, err := engine.Render(chrt, renderVals)
	if err != nil {
		t.Fatalf("render %s: %v", chartDir, err)
	}

	manifest, ok := rendered[renderedKey]
	if !ok {
		t.Fatalf("rendered output %q not found for chart %s", renderedKey, chartDir)
	}

	var dep deployment
	if err := yaml.Unmarshal([]byte(manifest), &dep); err != nil {
		t.Fatalf("parse rendered deployment %s: %v\n%s", renderedKey, err, manifest)
	}
	if len(dep.Spec.Template.Spec.Containers) == 0 {
		t.Fatalf("no containers in rendered deployment %s", renderedKey)
	}

	got := make(map[string]any)
	for _, e := range dep.Spec.Template.Spec.Containers[0].Env {
		got[e.Name] = e.Value
	}
	return got
}

// TestChartEnvValuesRenderAsQuotedStrings verifies that container env values in
// the meshery chart and every adapter subchart are rendered as quoted strings, so a
// user-supplied value that YAML would otherwise type as a bool or int, or that
// contains a colon-space or a hash, still produces a valid string env entry that
// the Kubernetes API accepts (env[].value must be a string). This guards the
// `value: {{ $val | quote }}` rendering against a future unquoted regression.
func TestChartEnvValuesRenderAsQuotedStrings(t *testing.T) {
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate test file path")
	}
	helmDir := filepath.Dir(thisFile)

	// Values YAML would otherwise type as non-strings or parse specially.
	env := map[string]any{
		"NM_BOOL":  true,
		"NM_INT":   123,
		"NM_COLON": "a: b # c",
		"NM_ZERO":  "0123",
	}
	want := map[string]string{
		"NM_BOOL":  "true",
		"NM_INT":   "123",
		"NM_COLON": "a: b # c",
		"NM_ZERO":  "0123",
	}

	charts := []struct {
		name       string
		dir        string
		renderedAt string
	}{
		{
			name:       "meshery",
			dir:        filepath.Join(helmDir, "meshery"),
			renderedAt: "meshery/templates/deployment.yaml",
		},
		{
			name:       "meshery-cilium",
			dir:        filepath.Join(helmDir, "meshery", "charts", "meshery-cilium"),
			renderedAt: "meshery-cilium/templates/deployment.yaml",
		},
	}

	for _, adapter := range []string{"consul", "istio", "kuma", "linkerd", "nsm", "traefik-mesh"} {
		c := charts[1]
		c.name = "meshery-" + adapter
		c.dir = filepath.Join(helmDir, "meshery", "charts", c.name)
		c.renderedAt = c.name + "/templates/deployment.yaml"
		charts = append(charts, c)
	}

	for _, c := range charts {
		t.Run(c.name, func(t *testing.T) {
			got := renderDeploymentEnv(t, c.dir, c.renderedAt, env)
			for name, wantVal := range want {
				raw, ok := got[name]
				if !ok {
					t.Fatalf("%s: env %q missing from rendered deployment", c.name, name)
				}
				strVal, ok := raw.(string)
				if !ok {
					t.Errorf("%s: env %q rendered as %T (%v), want a quoted string", c.name, name, raw, raw)
					continue
				}
				if strVal != wantVal {
					t.Errorf("%s: env %q = %q, want %q", c.name, name, strVal, wantVal)
				}
			}
		})
	}
}
