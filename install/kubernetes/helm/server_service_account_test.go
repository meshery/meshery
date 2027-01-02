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

	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"sigs.k8s.io/yaml"
)

// serverAccount is what the meshery chart renders for the Server's ServiceAccount.
type serverAccount struct {
	created            []string // ServiceAccount objects the release would create
	deployment         string   // the Server Deployment's serviceAccountName
	clusterRole        string
	clusterRoleBinding string
	bindingSubject     string
}

func renderServerAccountChart(t *testing.T, release string, values map[string]any, editChart func(*chart.Chart)) (serverAccount, error) {
	t.Helper()
	chrt, err := loader.LoadDir("meshery")
	if err != nil {
		t.Fatal(err)
	}
	if editChart != nil {
		editChart(chrt)
	}
	if err := chartutil.ProcessDependencies(chrt, values); err != nil {
		t.Fatal(err)
	}
	renderValues, err := chartutil.ToRenderValues(chrt, values, chartutil.ReleaseOptions{Name: release, Namespace: "meshery"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := engine.Render(chrt, renderValues)
	if err != nil {
		return serverAccount{}, err
	}

	var got serverAccount
	if manifest := strings.TrimSpace(rendered["meshery/templates/serviceaccount.yaml"]); manifest != "" {
		var sa corev1.ServiceAccount
		if err := yaml.Unmarshal([]byte(manifest), &sa); err != nil {
			t.Fatalf("ServiceAccount: %v\n%s", err, manifest)
		}
		got.created = append(got.created, sa.Name)
	}
	var deploy appsv1.Deployment
	if err := yaml.Unmarshal([]byte(rendered["meshery/templates/deployment.yaml"]), &deploy); err != nil {
		t.Fatalf("Deployment: %v", err)
	}
	got.deployment = deploy.Spec.Template.Spec.ServiceAccountName
	var role rbacv1.ClusterRole
	if err := yaml.Unmarshal([]byte(rendered["meshery/templates/clusterrole.yaml"]), &role); err != nil {
		t.Fatalf("ClusterRole: %v", err)
	}
	got.clusterRole = role.Name
	var binding rbacv1.ClusterRoleBinding
	if err := yaml.Unmarshal([]byte(rendered["meshery/templates/clusterrolebinding.yaml"]), &binding); err != nil {
		t.Fatalf("ClusterRoleBinding: %v", err)
	}
	got.clusterRoleBinding = binding.Name
	if len(binding.Subjects) != 1 {
		t.Fatalf("ClusterRoleBinding subjects = %+v, want one", binding.Subjects)
	}
	got.bindingSubject = binding.Subjects[0].Name
	return got, nil
}

func assertServerAccount(t *testing.T, got serverAccount, account string, created bool) {
	t.Helper()
	wantCreated := []string(nil)
	if created {
		wantCreated = []string{account}
	}
	if strings.Join(got.created, ",") != strings.Join(wantCreated, ",") {
		t.Errorf("ServiceAccounts created = %q, want %q", got.created, wantCreated)
	}
	for field, value := range map[string]string{
		"Deployment serviceAccountName": got.deployment,
		"ClusterRole name":              got.clusterRole,
		"ClusterRoleBinding name":       got.clusterRoleBinding,
		"ClusterRoleBinding subject":    got.bindingSubject,
	} {
		if value != account {
			t.Errorf("%s = %q, want %q", field, value, account)
		}
	}
}

func TestServerAccountDefaultsToMesheryServer(t *testing.T) {
	got, err := renderServerAccountChart(t, "meshery", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	assertServerAccount(t, got, "meshery-server", true)
}

// meshery/meshery#26568: create=false must use an existing account, not create it again.
// The string form comes from `--set-string` or a quoted value in a values file.
func TestServerAccountCreateFalseUsesExistingAccount(t *testing.T) {
	for name, create := range map[string]any{"bool": false, "string": "false"} {
		t.Run(name, func(t *testing.T) {
			got, err := renderServerAccountChart(t, "meshery", map[string]any{
				"serviceAccount": map[string]any{"create": create, "name": "my-existing-sa"},
			}, nil)
			if err != nil {
				t.Fatal(err)
			}
			assertServerAccount(t, got, "my-existing-sa", false)
		})
	}
}

// meshery/meshery#26568: an empty name is generated from the release, never the
// namespace's default ServiceAccount.
func TestServerAccountEmptyNameIsGenerated(t *testing.T) {
	for release, want := range map[string]string{"meshery": "meshery", "prod": "prod-meshery"} {
		t.Run(release, func(t *testing.T) {
			got, err := renderServerAccountChart(t, release, map[string]any{
				"serviceAccount": map[string]any{"name": ""},
			}, nil)
			if err != nil {
				t.Fatal(err)
			}
			assertServerAccount(t, got, want, true)
		})
	}
}

// Without create and without a name there is no account to use: binding the
// Server's ClusterRole to the namespace's default ServiceAccount would grant it
// to every pod there, so the chart refuses instead.
func TestServerAccountCreateFalseRequiresName(t *testing.T) {
	_, err := renderServerAccountChart(t, "meshery", map[string]any{
		"serviceAccount": map[string]any{"create": false, "name": ""},
	}, nil)
	if err == nil || !strings.Contains(err.Error(), "serviceAccount.name") {
		t.Fatalf("render error = %v, want one naming serviceAccount.name", err)
	}
}

// `helm upgrade --reuse-values` renders with the previous chart's defaults, which
// have no serviceAccount.create. The account must still be created, or the
// upgrade would delete it from running releases.
func TestServerAccountWithoutCreateKeyIsStillCreated(t *testing.T) {
	withoutCreate := func(c *chart.Chart) {
		account, ok := c.Values["serviceAccount"].(map[string]any)
		if !ok {
			t.Fatalf("values.yaml serviceAccount = %#v", c.Values["serviceAccount"])
		}
		delete(account, "create")
	}
	got, err := renderServerAccountChart(t, "meshery", nil, withoutCreate)
	if err != nil {
		t.Fatal(err)
	}
	assertServerAccount(t, got, "meshery-server", true)
}

// Adapters default to meshery-server. When that account already exists and the
// Server uses it with create=false, the adapters share it and nothing is created.
func TestAdaptersShareExistingMesheryServerAccount(t *testing.T) {
	values := map[string]any{"serviceAccount": map[string]any{"create": false, "name": "meshery-server"}}
	for _, adapter := range sharedAccountAdapters {
		values[adapter] = map[string]any{"enabled": true}
	}
	got, err := renderServerAccountChart(t, "meshery", values, nil)
	if err != nil {
		t.Fatal(err)
	}
	assertServerAccount(t, got, "meshery-server", false)

	rendered, err := renderAdapterAccountChart(t, values)
	if err != nil {
		t.Fatal(err)
	}
	for _, adapter := range sharedAccountAdapters {
		if got := renderedAdapterAccount(t, rendered, adapter); got != "meshery-server" {
			t.Errorf("%s serviceAccountName = %q, want meshery-server", adapter, got)
		}
	}
}
