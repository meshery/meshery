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
	"slices"
	"strings"
	"testing"

	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	"helm.sh/helm/v3/pkg/releaseutil"
	rbacv1 "k8s.io/api/rbac/v1"
	"sigs.k8s.io/yaml"
)

const serverServiceAccount = "meshery-server"

// Check every ClusterRole bound to the server. A second binding can grant
// access even if the server's own role leaves nodes out.
func serverRules(t *testing.T, rbac map[string]any, servedAPIs ...string) []rbacv1.PolicyRule {
	t.Helper()

	chrt, err := loader.LoadDir("meshery")
	if err != nil {
		t.Fatalf("load chart: %v", err)
	}
	values := map[string]any{"meshery-operator": map[string]any{"enabled": true}}
	if rbac != nil {
		values["rbac"] = rbac
	}
	if err := chartutil.ProcessDependencies(chrt, values); err != nil {
		t.Fatalf("process dependencies: %v", err)
	}
	caps := chartutil.DefaultCapabilities.Copy()
	caps.APIVersions = append(slices.Clone(caps.APIVersions), servedAPIs...)
	renderVals, err := chartutil.ToRenderValues(chrt, values, chartutil.ReleaseOptions{Name: "meshery", Namespace: "meshery"}, caps)
	if err != nil {
		t.Fatalf("build render values: %v", err)
	}
	rendered, err := engine.Render(chrt, renderVals)
	if err != nil {
		t.Fatalf("render chart: %v", err)
	}

	roles := map[string][]rbacv1.PolicyRule{}
	var bound []string
	for path, content := range rendered {
		if !strings.HasSuffix(path, ".yaml") {
			continue
		}
		for _, manifest := range releaseutil.SplitManifests(content) {
			var object struct {
				Kind     string                `json:"kind"`
				Metadata struct{ Name string } `json:"metadata"`
				Rules    []rbacv1.PolicyRule   `json:"rules"`
				RoleRef  rbacv1.RoleRef        `json:"roleRef"`
				Subjects []rbacv1.Subject      `json:"subjects"`
			}
			if err := yaml.Unmarshal([]byte(manifest), &object); err != nil {
				t.Fatalf("parse %s: %v\n%s", path, err, manifest)
			}
			switch object.Kind {
			case "ClusterRole":
				roles[object.Kind+"/"+object.Metadata.Name] = object.Rules
			case "ClusterRoleBinding":
				for _, subject := range object.Subjects {
					if subject.Kind == "ServiceAccount" && subject.Name == serverServiceAccount && subject.Namespace == "meshery" {
						bound = append(bound, object.RoleRef.Kind+"/"+object.RoleRef.Name)
					}
				}
			}
		}
	}

	var rules []rbacv1.PolicyRule
	for _, role := range bound {
		rules = append(rules, roles[role]...)
	}
	if len(rules) == 0 {
		t.Fatalf("no rules bound to ServiceAccount %s", serverServiceAccount)
	}
	return rules
}

func allows(rules []rbacv1.PolicyRule, verb, group, resource string) bool {
	matches := func(granted []string, want string) bool {
		return slices.Contains(granted, "*") || slices.Contains(granted, want)
	}
	_, subresource, isSubresource := strings.Cut(resource, "/")
	return slices.ContainsFunc(rules, func(rule rbacv1.PolicyRule) bool {
		return matches(rule.Verbs, verb) && matches(rule.APIGroups, group) &&
			(matches(rule.Resources, resource) || isSubresource && slices.Contains(rule.Resources, "*/"+subresource))
	})
}

func TestServerNodeAccess(t *testing.T) {
	for _, tt := range []struct {
		name string
		rbac map[string]any
		read bool
	}{
		{"default", nil, false},
		{"disabled", map[string]any{"nodes": false}, false},
		{"enabled", map[string]any{"nodes": true}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rules := serverRules(t, tt.rbac, "metrics.k8s.io/v1beta1", "metrics.k8s.io/v1beta1/NodeMetrics", "v1/Node")
			for _, r := range []struct{ group, resource string }{
				{"", "nodes"}, {"", "nodes/proxy"}, {"", "nodes/status"}, {"", "nodes/metrics"}, {"metrics.k8s.io", "nodes"},
			} {
				for _, verb := range []string{"get", "list", "watch", "create", "update", "patch", "delete", "deletecollection", "*"} {
					want := tt.read && r.group == "" && r.resource == "nodes" && (verb == "get" || verb == "list" || verb == "watch")
					if got := allows(rules, verb, r.group, r.resource); got != want {
						t.Errorf("%s %s in group %q: allowed = %v, want %v", verb, r.resource, r.group, got, want)
					}
				}
			}
		})
	}
}

func TestServerKeepsNonNodeAccess(t *testing.T) {
	rules := serverRules(t, nil, "networking.istio.io/v1", "networking.istio.io/v1/VirtualService", "metrics.k8s.io/v1beta1")
	for _, r := range []struct{ verb, group, resource string }{
		{"get", "", "pods/log"},
		{"create", "", "pods/portforward"},
		{"list", "", "namespaces"},
		{"create", "", "serviceaccounts/token"},
		{"get", "metrics.k8s.io", "pods"},
		{"watch", "apps", "deployments"},
		{"patch", "apps", "deployments/scale"},
		{"create", "apiextensions.k8s.io", "customresourcedefinitions"},
		{"list", "networking.istio.io", "virtualservices"},
		{"get", "meshery.io", "meshsyncs"},
		{"list", "monitoring.coreos.com", "prometheuses"},
		{"list", "grafana.integreatly.org", "grafanas"},
		{"watch", "storage.k8s.io", "csinodes"},
	} {
		if !allows(rules, r.verb, r.group, r.resource) {
			t.Errorf("missing %s on %s in group %q", r.verb, r.resource, r.group)
		}
	}
}
