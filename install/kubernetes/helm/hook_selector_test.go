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
	"testing"

	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/labels"
	"sigs.k8s.io/yaml"
)

func TestMesheryServiceExcludesConnectionTestPod(t *testing.T) {
	chart, err := loader.LoadDir("meshery")
	if err != nil {
		t.Fatal(err)
	}
	values := map[string]any{"testCase": map[string]any{"enabled": true}}
	if err := chartutil.ProcessDependencies(chart, values); err != nil {
		t.Fatal(err)
	}
	renderValues, err := chartutil.ToRenderValues(chart, values, chartutil.ReleaseOptions{Name: "meshery", Namespace: "meshery"}, nil)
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
		manifest := rendered["meshery/templates/"+name]
		if manifest == "" {
			t.Fatalf("missing %s", name)
		}
		if err := yaml.Unmarshal([]byte(manifest), obj); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if got := hook.Labels["app.kubernetes.io/instance"]; got != "meshery" {
		t.Fatalf("hook release label = %q, want meshery", got)
	}
	selector := labels.SelectorFromSet(svc.Spec.Selector)
	if selector.Empty() || !selector.Matches(labels.Set(deploy.Spec.Template.Labels)) {
		t.Fatalf("Service selector %q does not select the server Pod template", selector)
	}
	if selector.Matches(labels.Set(hook.Labels)) {
		t.Fatalf("Service selector %q also selects test Pod %s", selector, hook.Name)
	}
}
