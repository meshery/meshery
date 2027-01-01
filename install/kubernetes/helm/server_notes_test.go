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
	"regexp"
	"strings"
	"testing"
	"text/template"

	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
)

// TestServerLoadBalancerNotes runs the kubectl --template printed by the chart
// notes against the address shapes a LoadBalancer Service can report.
func TestServerLoadBalancerNotes(t *testing.T) {
	chart, err := loader.LoadDir("meshery")
	if err != nil {
		t.Fatal(err)
	}
	overrides := map[string]any{"service": map[string]any{"type": "LoadBalancer"}}
	values, err := chartutil.ToRenderValues(chart, overrides, chartutil.ReleaseOptions{Name: "demo", Namespace: "meshery"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := engine.Render(chart, values)
	if err != nil {
		t.Fatal(err)
	}
	match := regexp.MustCompile(`SERVICE_IP=.* --template "([^"]*)"\)`).FindStringSubmatch(rendered["meshery/templates/NOTES.txt"])
	if match == nil {
		t.Fatal("SERVICE_IP command not found in notes")
	}
	tmpl, err := template.New("address").Parse(match[1])
	if err != nil {
		t.Fatal(err)
	}
	ingress := func(entries ...any) map[string]any { return map[string]any{"ingress": entries} }
	for name, tc := range map[string]struct {
		loadBalancer map[string]any
		want         string
	}{
		"ip and ipMode": {ingress(map[string]any{"ip": "203.0.113.7", "ipMode": "VIP"}), "203.0.113.7"},
		"hostname":      {ingress(map[string]any{"hostname": "lb.example.com"}), "lb.example.com"},
		"neither":       {ingress(map[string]any{"ipMode": "VIP"}), ""},
		"pending":       {map[string]any{}, ""},
		"empty ingress": {ingress(), ""},
	} {
		t.Run(name, func(t *testing.T) {
			var out strings.Builder
			service := map[string]any{"status": map[string]any{"loadBalancer": tc.loadBalancer}}
			if err := tmpl.Execute(&out, service); err != nil {
				t.Fatal(err)
			}
			if out.String() != tc.want {
				t.Errorf("address = %q, want %q", out.String(), tc.want)
			}
		})
	}
}
