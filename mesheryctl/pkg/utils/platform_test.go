// Copyright Meshery Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package utils

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sruntime "k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func TestSetKubeConfigHonorsKubeconfigEnv(t *testing.T) {
	originalKubeConfig, originalConfigPath := KubeConfig, ConfigPath
	t.Cleanup(func() { KubeConfig, ConfigPath = originalKubeConfig, originalConfigPath })

	dir := t.TempDir()
	existing, missing := filepath.Join(dir, "existing.yaml"), filepath.Join(dir, "missing.yaml")
	if err := os.WriteFile(existing, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("KUBECONFIG", "")
	SetKubeConfig()
	defaultPath := KubeConfig
	if want := filepath.Join(".kube", "config"); !strings.HasSuffix(defaultPath, want) {
		t.Fatalf("default KubeConfig = %q, want a path ending in %q", defaultPath, want)
	}

	for name, tt := range map[string]struct{ env, want string }{
		"single file":         {existing, existing},
		"single missing file": {missing, missing},
		"first existing file": {missing + string(os.PathListSeparator) + existing, existing},
		"unset":               {"", defaultPath},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("KUBECONFIG", tt.env)
			SetKubeConfig()
			if KubeConfig != tt.want {
				t.Errorf("KubeConfig = %q, want %q", KubeConfig, tt.want)
			}
		})
	}
}

func TestGetManifestTreeURL(t *testing.T) {
	t.Run("returns error on non-200 HTTP status code (e.g. 403 Rate Limit)", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message": "API rate limit exceeded"}`))
		}))
		defer server.Close()

		origURL := githubBaseURL
		githubBaseURL = server.URL
		defer func() { githubBaseURL = origURL }()

		_, err := GetManifestTreeURL("v0.6.0")
		expectedURL := githubBaseURL + "/repos/" + "meshery" + "/" + "meshery" + "/git/trees/" + "v0.6.0" + "?recursive=1"
		expectedErr := ErrGitHubAPIResponse(http.StatusForbidden, expectedURL, `{"message": "API rate limit exceeded"}`)
		AssertMeshkitErrorsEqual(t, err, expectedErr)
	})

	t.Run("happy path with valid ManifestList", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			respBody := `{
				"sha": "12345",
				"tree": [
					{
						"path": "install/deployment_yamls/k8s",
						"url": "https://api.github.com/repos/meshery/meshery/git/trees/k8s-tree-sha"
					}
				]
			}`
			_, _ = w.Write([]byte(respBody))
		}))
		defer server.Close()

		origURL := githubBaseURL
		githubBaseURL = server.URL
		defer func() { githubBaseURL = origURL }()

		treeURL, err := GetManifestTreeURL("v0.6.0")
		if err != nil {
			t.Fatalf("expected no error, got: %v", err)
		}
		expected := "https://api.github.com/repos/meshery/meshery/git/trees/k8s-tree-sha"
		if treeURL != expected {
			t.Errorf("expected treeURL %q, got %q", expected, treeURL)
		}
	})
}

func TestListManifests(t *testing.T) {
	t.Run("returns error on non-200 HTTP status code (e.g. 403 Rate Limit)", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message": "API rate limit exceeded"}`))
		}))
		defer server.Close()

		_, err := ListManifests(server.URL)
		expectedErr := ErrGitHubAPIResponse(http.StatusForbidden, server.URL, `{"message": "API rate limit exceeded"}`)
		AssertMeshkitErrorsEqual(t, err, expectedErr)
	})

	t.Run("happy path with valid ManifestList", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			respBody := `{
				"sha": "12345",
				"tree": [
					{
						"path": "install/deployment_yamls/k8s/meshery-deployment.yaml",
						"type": "blob"
					}
				]
			}`
			_, _ = w.Write([]byte(respBody))
		}))
		defer server.Close()

		manifests, err := ListManifests(server.URL)
		if err != nil {
			t.Fatalf("expected no error, got: %v", err)
		}
		if len(manifests) != 1 {
			t.Fatalf("expected 1 manifest, got %d", len(manifests))
		}
		expectedPath := "install/deployment_yamls/k8s/meshery-deployment.yaml"
		if manifests[0].Path != expectedPath {
			t.Errorf("expected manifest path %q, got %q", expectedPath, manifests[0].Path)
		}
	})
}

func TestGetCleanPodName(t *testing.T) {
	tests := []struct {
		name     string
		podName  string
		expected string
	}{
		{
			name:     "standard deployment pod name",
			podName:  "meshery-broker-7d9f8c9b47-x8vqp",
			expected: "meshery-broker",
		},
		{
			name:     "two segments, alphabetic second segment joins both",
			podName:  "brokerpod-abc",
			expected: "brokerpod-abc",
		},
		{
			name:     "statefulset pod name, numeric ordinal falls back to first segment",
			podName:  "broker-0",
			expected: "broker",
		},
		{
			name:     "single word pod name with no hyphen",
			podName:  "meshery",
			expected: "meshery",
		},
		{
			name:     "empty pod name",
			podName:  "",
			expected: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Names with fewer than two hyphen-separated segments used to panic with
			// "slice bounds out of range"; GetCleanPodName must now return cleanly.
			got := GetCleanPodName(tc.podName)
			if got != tc.expected {
				t.Errorf("GetCleanPodName(%q) = %q, want %q", tc.podName, got, tc.expected)
			}
		})
	}
}

func TestCreateManifestsFolder(t *testing.T) {
	// a manifests folder in the working directory belongs to the user, not mesheryctl
	t.Chdir(t.TempDir())
	if err := os.MkdirAll(filepath.Join(ManifestsFolder, "keep"), os.ModePerm); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	originalMesheryFolder := MesheryFolder
	defer func() { MesheryFolder = originalMesheryFolder }()
	MesheryFolder = t.TempDir()
	stale := filepath.Join(MesheryFolder, ManifestsFolder, "stale")
	if err := os.MkdirAll(stale, os.ModePerm); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if err := CreateManifestsFolder(); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if _, err := os.Stat(filepath.Join(ManifestsFolder, "keep")); err != nil {
		t.Errorf("expected ./%s in the working directory to be untouched, got: %v", ManifestsFolder, err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("expected stale files in %s to be removed, got: %v", filepath.Join(MesheryFolder, ManifestsFolder), err)
	}
	if _, err := os.Stat(filepath.Join(MesheryFolder, ManifestsFolder)); err != nil {
		t.Errorf("expected %s to exist, got: %v", filepath.Join(MesheryFolder, ManifestsFolder), err)
	}
}

type interceptingTransport struct {
	body    *trackingBody
	handler func(req *http.Request) (*http.Response, error)
}

func (t *interceptingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if t.handler != nil {
		resp, err := t.handler(req)
		if err == nil && resp != nil && resp.Body != nil {
			t.body = &trackingBody{ReadCloser: resp.Body}
			resp.Body = t.body
		}
		return resp, err
	}
	return http.DefaultTransport.RoundTrip(req)
}

func TestInstallprereqDocker_BodyClosed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("InstallprereqDocker shells out to uname, which is not available on Windows")
	}

	_ = SetupMeshkitLoggerTesting(t, false)

	tmpDir := t.TempDir()
	unameSh := filepath.Join(tmpDir, "uname")
	if err := os.WriteFile(unameSh, []byte("#!/bin/sh\necho test\n"), 0o755); err != nil {
		t.Fatalf("failed to create mock uname: %v", err)
	}
	t.Setenv("PATH", tmpDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	transport := &interceptingTransport{
		handler: func(req *http.Request) (*http.Response, error) {
			rec := httptest.NewRecorder()
			rec.WriteHeader(http.StatusOK)
			_, _ = rec.WriteString("invalid json")
			return rec.Result(), nil
		},
	}
	previousTransport := http.DefaultTransport
	http.DefaultTransport = transport
	t.Cleanup(func() { http.DefaultTransport = previousTransport })

	err := InstallprereqDocker()
	if err == nil {
		t.Fatal("expected error from unmarshal, got nil")
	}
	if transport.body == nil || !transport.body.closed {
		t.Fatal("expected response body to be closed in InstallprereqDocker")
	}
}

// mesheryOwnedMeta represents the Helm annotations on installed resources.
func mesheryOwnedMeta(name, namespace string) metav1.ObjectMeta {
	return metav1.ObjectMeta{
		Name:      name,
		Namespace: namespace,
		Annotations: map[string]string{
			"meta.helm.sh/release-name":      "meshery",
			"meta.helm.sh/release-namespace": MesheryNamespace,
		},
	}
}

func newDeploymentClientset(names ...string) *k8sfake.Clientset {
	objects := make([]k8sruntime.Object, 0, len(names))
	for _, name := range names {
		objects = append(objects, &appsv1.Deployment{
			ObjectMeta: mesheryOwnedMeta(name, MesheryNamespace),
		})
	}
	return k8sfake.NewSimpleClientset(objects...)
}

func forbiddenDeleteReactor(group, resource string) k8stesting.ReactionFunc {
	return func(action k8stesting.Action) (bool, k8sruntime.Object, error) {
		return true, nil, apierrors.NewForbidden(
			schema.GroupResource{Group: group, Resource: resource},
			action.(k8stesting.DeleteAction).GetName(),
			errors.New(resource+" is forbidden"),
		)
	}
}

func listErrorReactor(resource string) k8stesting.ReactionFunc {
	return func(action k8stesting.Action) (bool, k8sruntime.Object, error) {
		return true, nil, errors.New(resource + " list failed")
	}
}

func TestCleanupCluster(t *testing.T) {
	t.Run("continues after multiple deletion failures and aggregates them", func(t *testing.T) {
		client := k8sfake.NewSimpleClientset(
			&corev1.Service{ObjectMeta: mesheryOwnedMeta("meshery-svc", MesheryNamespace)},
			&corev1.Secret{ObjectMeta: mesheryOwnedMeta("meshery-secret", MesheryNamespace)},
			&corev1.ConfigMap{ObjectMeta: mesheryOwnedMeta("meshery-config", MesheryNamespace)},
			&rbacv1.ClusterRole{ObjectMeta: mesheryOwnedMeta("meshery-role", "")},
			&rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: "other-role"}},
		)
		client.PrependReactor("delete", "services", forbiddenDeleteReactor("", "services"))
		client.PrependReactor("delete", "secrets", forbiddenDeleteReactor("", "secrets"))

		err := cleanupCluster(client)
		if err == nil {
			t.Fatal("expected the deletion failures to be reported, got nil")
		}
		for _, want := range []string{"service meshery-svc", "secret meshery-secret"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("expected the aggregated error to contain %q, got %q", want, err.Error())
			}
		}

		// Resource kinds after the failures must still have been cleaned up.
		configMaps, listErr := client.CoreV1().ConfigMaps(MesheryNamespace).List(context.TODO(), metav1.ListOptions{})
		if listErr != nil {
			t.Fatalf("failed to list configmaps: %v", listErr)
		}
		if len(configMaps.Items) != 0 {
			t.Errorf("expected the configmap to be deleted after earlier failures, got %d remaining", len(configMaps.Items))
		}

		// Only Meshery cluster-scoped resources are removed.
		clusterRoles, listErr := client.RbacV1().ClusterRoles().List(context.TODO(), metav1.ListOptions{})
		if listErr != nil {
			t.Fatalf("failed to list clusterroles: %v", listErr)
		}
		if len(clusterRoles.Items) != 1 || clusterRoles.Items[0].GetName() != "other-role" {
			t.Errorf("expected only non-Meshery clusterroles to remain, got %+v", clusterRoles.Items)
		}
	})

	t.Run("a list failure does not prevent later kinds from being cleaned up", func(t *testing.T) {
		client := k8sfake.NewSimpleClientset(
			&corev1.Service{ObjectMeta: mesheryOwnedMeta("meshery-svc", MesheryNamespace)},
			&corev1.ConfigMap{ObjectMeta: mesheryOwnedMeta("meshery-config", MesheryNamespace)},
		)
		// Fail only the list performed by cleanupCluster so the assertions below
		// can still inspect the cluster state.
		listAttempts := 0
		client.PrependReactor("list", "services", func(action k8stesting.Action) (bool, k8sruntime.Object, error) {
			listAttempts++
			if listAttempts == 1 {
				return true, nil, errors.New("services list failed")
			}
			return false, nil, nil
		})

		err := cleanupCluster(client)
		if err == nil || !strings.Contains(err.Error(), "cannot list services") {
			t.Fatalf("expected the list failure to be reported with its resource kind, got %v", err)
		}

		// A kind that could still be listed must still be cleaned up.
		configMaps, listErr := client.CoreV1().ConfigMaps(MesheryNamespace).List(context.TODO(), metav1.ListOptions{})
		if listErr != nil {
			t.Fatalf("failed to list configmaps: %v", listErr)
		}
		if len(configMaps.Items) != 0 {
			t.Errorf("expected the configmap to be deleted after the service list failure, got %d remaining", len(configMaps.Items))
		}

		services, listErr := client.CoreV1().Services(MesheryNamespace).List(context.TODO(), metav1.ListOptions{})
		if listErr != nil {
			t.Fatalf("failed to list services: %v", listErr)
		}
		if len(services.Items) != 1 {
			t.Errorf("expected the unlistable service to be left untouched, got %d remaining", len(services.Items))
		}
	})

	t.Run("aggregates multiple list and deletion failures", func(t *testing.T) {
		client := k8sfake.NewSimpleClientset(
			&corev1.Service{ObjectMeta: mesheryOwnedMeta("meshery-svc", MesheryNamespace)},
			&corev1.Secret{ObjectMeta: mesheryOwnedMeta("meshery-secret", MesheryNamespace)},
			&rbacv1.Role{ObjectMeta: mesheryOwnedMeta("meshery-role", MesheryNamespace)},
			&corev1.ConfigMap{ObjectMeta: mesheryOwnedMeta("meshery-config", MesheryNamespace)},
		)
		client.PrependReactor("list", "services", listErrorReactor("services"))
		client.PrependReactor("delete", "secrets", forbiddenDeleteReactor("", "secrets"))
		client.PrependReactor("list", "roles", listErrorReactor("roles"))

		err := cleanupCluster(client)
		if err == nil {
			t.Fatal("expected the list and deletion failures to be reported, got nil")
		}
		for _, want := range []string{"cannot list services", "secret meshery-secret", "cannot list roles"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("expected the aggregated error to contain %q, got %q", want, err.Error())
			}
		}

		aggregate, ok := err.(interface{ Errors() []error })
		if !ok {
			t.Fatalf("expected an aggregated error, got %T: %v", err, err)
		}
		if len(aggregate.Errors()) != 3 {
			t.Errorf("expected 3 aggregated failures, got %d: %v", len(aggregate.Errors()), err)
		}

		// Kinds whose List and Delete succeed are still cleaned up.
		configMaps, listErr := client.CoreV1().ConfigMaps(MesheryNamespace).List(context.TODO(), metav1.ListOptions{})
		if listErr != nil {
			t.Fatalf("failed to list configmaps: %v", listErr)
		}
		if len(configMaps.Items) != 0 {
			t.Errorf("expected the configmap to be deleted, got %d remaining", len(configMaps.Items))
		}

		secrets, listErr := client.CoreV1().Secrets(MesheryNamespace).List(context.TODO(), metav1.ListOptions{})
		if listErr != nil {
			t.Fatalf("failed to list secrets: %v", listErr)
		}
		if len(secrets.Items) != 1 {
			t.Errorf("expected the forbidden secret to remain, got %d remaining", len(secrets.Items))
		}
	})

	t.Run("ignores resources that are already gone", func(t *testing.T) {
		client := k8sfake.NewSimpleClientset(
			&corev1.ConfigMap{ObjectMeta: mesheryOwnedMeta("meshery-config", MesheryNamespace)},
		)
		client.PrependReactor("delete", "configmaps", func(action k8stesting.Action) (bool, k8sruntime.Object, error) {
			return true, nil, apierrors.NewNotFound(
				schema.GroupResource{Resource: "configmaps"},
				action.(k8stesting.DeleteAction).GetName())
		})

		if err := cleanupCluster(client); err != nil {
			t.Fatalf("expected NotFound to be ignored, got %v", err)
		}
	})
}

// TestCleanupClusterOwnership covers every resource kind that force cleanup
// lists. The tracker is inspected after cleanup to verify actual object state.
func TestCleanupClusterOwnership(t *testing.T) {
	for _, tc := range []struct {
		resource schema.GroupVersionResource
		new      func(metav1.ObjectMeta) k8sruntime.Object
		scoped   bool
	}{
		{
			resource: appsv1.SchemeGroupVersion.WithResource("deployments"),
			new: func(m metav1.ObjectMeta) k8sruntime.Object {
				return &appsv1.Deployment{ObjectMeta: m}
			},
			scoped: true,
		},
		{
			resource: corev1.SchemeGroupVersion.WithResource("services"),
			new: func(m metav1.ObjectMeta) k8sruntime.Object {
				return &corev1.Service{ObjectMeta: m}
			},
			scoped: true,
		},
		{
			resource: appsv1.SchemeGroupVersion.WithResource("statefulsets"),
			new: func(m metav1.ObjectMeta) k8sruntime.Object {
				return &appsv1.StatefulSet{ObjectMeta: m}
			},
			scoped: true,
		},
		{
			resource: corev1.SchemeGroupVersion.WithResource("serviceaccounts"),
			new: func(m metav1.ObjectMeta) k8sruntime.Object {
				return &corev1.ServiceAccount{ObjectMeta: m}
			},
			scoped: true,
		},
		{
			resource: corev1.SchemeGroupVersion.WithResource("secrets"),
			new: func(m metav1.ObjectMeta) k8sruntime.Object {
				return &corev1.Secret{ObjectMeta: m}
			},
			scoped: true,
		},
		{
			resource: corev1.SchemeGroupVersion.WithResource("configmaps"),
			new: func(m metav1.ObjectMeta) k8sruntime.Object {
				return &corev1.ConfigMap{ObjectMeta: m}
			},
			scoped: true,
		},
		{
			resource: rbacv1.SchemeGroupVersion.WithResource("roles"),
			new: func(m metav1.ObjectMeta) k8sruntime.Object {
				return &rbacv1.Role{ObjectMeta: m}
			},
			scoped: true,
		},
		{
			resource: rbacv1.SchemeGroupVersion.WithResource("rolebindings"),
			new: func(m metav1.ObjectMeta) k8sruntime.Object {
				return &rbacv1.RoleBinding{ObjectMeta: m}
			},
			scoped: true,
		},
		{
			resource: rbacv1.SchemeGroupVersion.WithResource("clusterroles"),
			new: func(m metav1.ObjectMeta) k8sruntime.Object {
				return &rbacv1.ClusterRole{ObjectMeta: m}
			},
			scoped: false,
		},
		{
			resource: rbacv1.SchemeGroupVersion.WithResource("clusterrolebindings"),
			new: func(m metav1.ObjectMeta) k8sruntime.Object {
				return &rbacv1.ClusterRoleBinding{ObjectMeta: m}
			},
			scoped: false,
		},
	} {
		t.Run(tc.resource.Resource, func(t *testing.T) {
			namespace := ""
			if tc.scoped {
				namespace = MesheryNamespace
			}
			owned := mesheryOwnedMeta("owned", namespace)
			operator := mesheryOwnedMeta("operator-owned", namespace)
			operator.Annotations["meta.helm.sh/release-name"] = "meshery-operator"
			foreign := mesheryOwnedMeta("meshery-reporting", namespace)
			foreign.Annotations["meta.helm.sh/release-name"] = "reports"
			foreign.Labels = map[string]string{"app.kubernetes.io/instance": "reports"}
			unowned := metav1.ObjectMeta{Name: "meshery-unowned", Namespace: namespace}
			otherReleaseNamespace := mesheryOwnedMeta("other-installation", namespace)
			otherReleaseNamespace.Annotations["meta.helm.sh/release-namespace"] = "other"
			partial := mesheryOwnedMeta("partial", namespace)
			delete(partial.Annotations, "meta.helm.sh/release-namespace")

			labelOnly := metav1.ObjectMeta{
				Name: "label-only", Namespace: namespace,
				Labels: map[string]string{"app.kubernetes.io/instance": "meshery"},
			}

			kept := []metav1.ObjectMeta{foreign, unowned, otherReleaseNamespace, partial, labelOnly}
			objects := []k8sruntime.Object{tc.new(owned), tc.new(operator)}
			for _, meta := range kept {
				objects = append(objects, tc.new(meta))
			}
			client := k8sfake.NewSimpleClientset(objects...)

			if err := cleanupCluster(client); err != nil {
				t.Fatal(err)
			}
			for _, meta := range []metav1.ObjectMeta{owned, operator} {
				if _, err := client.Tracker().Get(tc.resource, namespace, meta.Name); !apierrors.IsNotFound(err) {
					t.Errorf("expected owned resource %s to be deleted, got %v", meta.Name, err)
				}
			}
			for _, meta := range kept {
				got, err := client.Tracker().Get(tc.resource, namespace, meta.Name)
				if err != nil || !reflect.DeepEqual(got, tc.new(meta)) {
					t.Errorf("expected unrelated resource %s to remain unchanged, got %v (%v)", meta.Name, got, err)
				}
			}

			if err := cleanupCluster(client); err != nil {
				t.Fatalf("repeated cleanup failed: %v", err)
			}
		})
	}
}

func TestCleanupClusterHelmReleaseSecrets(t *testing.T) {
	revision := func(name, release string, secretType corev1.SecretType) *corev1.Secret {
		return &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Name: name, Namespace: MesheryNamespace,
				Labels: map[string]string{"owner": "helm", "name": release},
			},
			Type: secretType,
		}
	}
	owned := revision("sh.helm.release.v1.meshery.v1", "meshery", "helm.sh/release.v1")
	operator := revision("sh.helm.release.v1.meshery-operator.v1", "meshery-operator", "helm.sh/release.v1")
	foreign := revision("sh.helm.release.v1.reports.v1", "reports", "helm.sh/release.v1")
	ordinary := revision("ordinary", "meshery", corev1.SecretTypeOpaque)
	client := k8sfake.NewSimpleClientset(owned, operator, foreign, ordinary)

	if err := cleanupCluster(client); err != nil {
		t.Fatal(err)
	}
	for _, secret := range []*corev1.Secret{owned, operator} {
		if _, err := client.CoreV1().Secrets(MesheryNamespace).Get(context.TODO(), secret.Name, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
			t.Errorf("expected Meshery revision %s to be deleted, got %v", secret.Name, err)
		}
	}
	for _, secret := range []*corev1.Secret{foreign, ordinary} {
		got, err := client.CoreV1().Secrets(MesheryNamespace).Get(context.TODO(), secret.Name, metav1.GetOptions{})
		if err != nil || !reflect.DeepEqual(got, secret) {
			t.Errorf("expected Secret %s to remain unchanged, got %v (%v)", secret.Name, got, err)
		}
	}
}

// TestForceCleanupClusterWithClient verifies that the client-taking cleanup
// helper deletes the Meshery resources visible through the supplied client,
// so callers that resolved their configuration once can clean up without
// re-reading the kubeconfig.
func TestForceCleanupClusterWithClient(t *testing.T) {
	client := k8sfake.NewSimpleClientset(
		&appsv1.Deployment{ObjectMeta: mesheryOwnedMeta("meshery", MesheryNamespace)},
		&corev1.Service{ObjectMeta: mesheryOwnedMeta("meshery", MesheryNamespace)},
	)

	if err := ForceCleanupClusterWithClient(client); err != nil {
		t.Fatalf("expected the cleanup through the supplied client to succeed, got %v", err)
	}

	deployments, err := client.AppsV1().Deployments(MesheryNamespace).List(context.TODO(), metav1.ListOptions{})
	if err != nil {
		t.Fatalf("failed to list deployments: %v", err)
	}
	if len(deployments.Items) != 0 {
		t.Errorf("expected the deployment to be deleted through the supplied client, got %d remaining", len(deployments.Items))
	}
}

func TestDeleteDeployments(t *testing.T) {
	t.Run("wraps list failures with the resource kind", func(t *testing.T) {
		client := newDeploymentClientset("meshery")
		client.PrependReactor("list", "deployments", listErrorReactor("deployments"))

		err := deleteDeployments(context.TODO(), client.AppsV1().Deployments(MesheryNamespace))
		if err == nil {
			t.Fatal("expected a list failure to be reported, got nil")
		}
		if !strings.Contains(err.Error(), "cannot list deployments") {
			t.Errorf("expected the list failure to name the resource kind, got %v", err)
		}
		if !strings.Contains(err.Error(), "deployments list failed") {
			t.Errorf("expected the underlying list error to be preserved, got %v", err)
		}
	})

	t.Run("returns error when a deletion is forbidden", func(t *testing.T) {
		client := newDeploymentClientset("meshery")
		client.PrependReactor("delete", "deployments", forbiddenDeleteReactor("apps", "deployments"))

		err := deleteDeployments(context.TODO(), client.AppsV1().Deployments(MesheryNamespace))
		if err == nil {
			t.Fatal("expected a forbidden deletion to be reported, got nil")
		}
		if !strings.Contains(err.Error(), "forbidden") || !strings.Contains(err.Error(), "meshery") {
			t.Fatalf("expected the forbidden failure to name the deployment, got %v", err)
		}
	})

	t.Run("aggregates multiple deletion failures and tries every deployment", func(t *testing.T) {
		client := newDeploymentClientset("meshery-a", "meshery-b", "meshery-c")
		attempted := 0
		client.PrependReactor("delete", "deployments", func(action k8stesting.Action) (bool, k8sruntime.Object, error) {
			attempted++
			name := action.(k8stesting.DeleteAction).GetName()
			if name == "meshery-c" {
				return true, nil, nil
			}
			return true, nil, apierrors.NewForbidden(
				schema.GroupResource{Group: "apps", Resource: "deployments"}, name, errors.New("forbidden"))
		})

		err := deleteDeployments(context.TODO(), client.AppsV1().Deployments(MesheryNamespace))
		if err == nil {
			t.Fatal("expected aggregated deletion failures, got nil")
		}
		if attempted != 3 {
			t.Fatalf("expected all 3 deployments to be attempted, got %d", attempted)
		}

		aggregate, ok := err.(interface{ Errors() []error })
		if !ok {
			t.Fatalf("expected an aggregated error, got %T: %v", err, err)
		}
		if len(aggregate.Errors()) != 2 {
			t.Fatalf("expected 2 aggregated failures, got %d: %v", len(aggregate.Errors()), err)
		}
		for _, want := range []string{"meshery-a", "meshery-b"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("expected aggregated error to name %q, got %q", want, err.Error())
			}
		}
	})

	t.Run("ignores deployments that are already gone", func(t *testing.T) {
		client := newDeploymentClientset("meshery")
		client.PrependReactor("delete", "deployments", func(action k8stesting.Action) (bool, k8sruntime.Object, error) {
			return true, nil, apierrors.NewNotFound(
				schema.GroupResource{Group: "apps", Resource: "deployments"},
				action.(k8stesting.DeleteAction).GetName())
		})

		if err := deleteDeployments(context.TODO(), client.AppsV1().Deployments(MesheryNamespace)); err != nil {
			t.Fatalf("expected NotFound to be ignored, got %v", err)
		}
	})

	t.Run("deletes every deployment on success", func(t *testing.T) {
		client := newDeploymentClientset("meshery-a", "meshery-b")
		deployments := client.AppsV1().Deployments(MesheryNamespace)

		if err := deleteDeployments(context.TODO(), deployments); err != nil {
			t.Fatalf("expected cleanup to succeed, got %v", err)
		}

		remaining, err := deployments.List(context.TODO(), metav1.ListOptions{})
		if err != nil {
			t.Fatalf("failed to list deployments: %v", err)
		}
		if len(remaining.Items) != 0 {
			t.Fatalf("expected no deployments to remain, got %d", len(remaining.Items))
		}
	})
}

func TestGetDeploymentVersion(t *testing.T) {
	tests := []struct {
		name        string
		content     string
		wantVersion string
		wantErr     bool
		errContains string
	}{
		{
			name: "channel and version tag (stable-v0.7.0)",
			content: `
apiVersion: apps/v1
kind: Deployment
metadata:
  name: meshery
spec:
  template:
    spec:
      containers:
        - name: meshery
          image: meshery/meshery:stable-v0.7.0
`,
			wantVersion: "v0.7.0",
		},
		{
			name: "edge channel latest tag (edge-latest)",
			content: `
apiVersion: apps/v1
kind: Deployment
metadata:
  name: meshery
spec:
  template:
    spec:
      containers:
        - name: meshery
          image: meshery/meshery:edge-latest
`,
			wantVersion: "latest",
		},
		{
			name: "plain semver tag without channel (v0.7.0)",
			content: `
apiVersion: apps/v1
kind: Deployment
metadata:
  name: meshery
spec:
  template:
    spec:
      containers:
        - name: meshery
          image: meshery/meshery:v0.7.0
`,
			wantVersion: "v0.7.0",
		},
		{
			name: "plain latest tag without channel",
			content: `
apiVersion: apps/v1
kind: Deployment
metadata:
  name: meshery
spec:
  template:
    spec:
      containers:
        - name: meshery
          image: meshery/meshery:latest
`,
			wantVersion: "latest",
		},
		{
			name: "multi-hyphen tag (edge-2024-01-15)",
			content: `
apiVersion: apps/v1
kind: Deployment
metadata:
  name: meshery
spec:
  template:
    spec:
      containers:
        - name: meshery
          image: meshery/meshery:edge-2024-01-15
`,
			wantVersion: "2024-01-15",
		},
		{
			name: "prerelease semver tag without channel (v0.7.0-beta.1)",
			content: `
apiVersion: apps/v1
kind: Deployment
metadata:
  name: meshery
spec:
  template:
    spec:
      containers:
        - name: meshery
          image: meshery/meshery:v0.7.0-beta.1
`,
			wantVersion: "v0.7.0-beta.1",
		},
		{
			name: "channel with prerelease semver tag (stable-v0.7.0-rc.1)",
			content: `
apiVersion: apps/v1
kind: Deployment
metadata:
  name: meshery
spec:
  template:
    spec:
      containers:
        - name: meshery
          image: meshery/meshery:stable-v0.7.0-rc.1
`,
			wantVersion: "v0.7.0-rc.1",
		},
		{
			name: "missing tag on image (no colon)",
			content: `
apiVersion: apps/v1
kind: Deployment
metadata:
  name: meshery
spec:
  template:
    spec:
      containers:
        - name: meshery
          image: meshery/meshery
`,
			wantErr:     true,
			errContains: "missing tag",
		},
		{
			name: "empty containers slice",
			content: `
apiVersion: apps/v1
kind: Deployment
metadata:
  name: meshery
spec:
  template:
    spec:
      containers: []
`,
			wantErr:     true,
			errContains: "no containers",
		},
		{
			name: "invalid yaml",
			content: `
:::invalid yaml
`,
			wantErr: true,
		},
		{
			name: "port-qualified image with channel (localhost:5000/meshery/meshery:stable-v0.7.0)",
			content: `
apiVersion: apps/v1
kind: Deployment
metadata:
  name: meshery
spec:
  template:
    spec:
      containers:
        - name: meshery
          image: localhost:5000/meshery/meshery:stable-v0.7.0
`,
			wantVersion: "v0.7.0",
		},
		{
			name: "port-qualified image without tag (localhost:5000/meshery/meshery)",
			content: `
apiVersion: apps/v1
kind: Deployment
metadata:
  name: meshery
spec:
  template:
    spec:
      containers:
        - name: meshery
          image: localhost:5000/meshery/meshery
`,
			wantErr:     true,
			errContains: "missing tag",
		},
		{
			name: "digest-only image without tag (meshery/meshery@sha256:abc)",
			content: `
apiVersion: apps/v1
kind: Deployment
metadata:
  name: meshery
spec:
  template:
    spec:
      containers:
        - name: meshery
          image: meshery/meshery@sha256:abc123def456
`,
			wantErr:     true,
			errContains: "missing tag",
		},
		{
			name: "unprefixed semver with prerelease (meshery/meshery:0.7.0-rc1)",
			content: `
apiVersion: apps/v1
kind: Deployment
metadata:
  name: meshery
spec:
  template:
    spec:
      containers:
        - name: meshery
          image: meshery/meshery:0.7.0-rc1
`,
			wantVersion: "0.7.0-rc1",
		},
		{
			name: "channel tag with trailing hyphen and empty version (meshery/meshery:stable-)",
			content: `
apiVersion: apps/v1
kind: Deployment
metadata:
  name: meshery
spec:
  template:
    spec:
      containers:
        - name: meshery
          image: meshery/meshery:stable-
`,
			wantErr:     true,
			errContains: "empty version",
		},
		{
			name: "prerelease tag with non-channel prefix (meshery/meshery:beta-1)",
			content: `
apiVersion: apps/v1
kind: Deployment
metadata:
  name: meshery
spec:
  template:
    spec:
      containers:
        - name: meshery
          image: meshery/meshery:beta-1
`,
			wantVersion: "beta-1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			filePath := filepath.Join(tmpDir, "meshery-deployment.yaml")
			if err := os.WriteFile(filePath, []byte(strings.TrimSpace(tt.content)), 0644); err != nil {
				t.Fatalf("failed to write test deployment file: %v", err)
			}

			gotVersion, err := GetDeploymentVersion(filePath)
			if (err != nil) != tt.wantErr {
				t.Fatalf("GetDeploymentVersion() error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				if tt.errContains != "" && !strings.Contains(err.Error(), tt.errContains) {
					t.Errorf("GetDeploymentVersion() error = %v, want error containing %q", err, tt.errContains)
				}
				return
			}
			if gotVersion != tt.wantVersion {
				t.Errorf("GetDeploymentVersion() = %q, want %q", gotVersion, tt.wantVersion)
			}
		})
	}

	t.Run("non-existent file", func(t *testing.T) {
		_, err := GetDeploymentVersion("/non/existent/path/file.yaml")
		if err == nil {
			t.Errorf("expected error for non-existent file, got nil")
		}
	})
}

func TestChangeManifestVersion(t *testing.T) {
	t.Run("empty containers returns error", func(t *testing.T) {
		tmpDir := t.TempDir()
		filePath := filepath.Join(tmpDir, "deployment.yaml")
		content := `
apiVersion: apps/v1
kind: Deployment
metadata:
  name: meshery
spec:
  template:
    spec:
      containers: []
`
		if err := os.WriteFile(filePath, []byte(strings.TrimSpace(content)), 0644); err != nil {
			t.Fatalf("failed to write test file: %v", err)
		}

		err := ChangeManifestVersion("edge", "latest", filePath)
		if err == nil || !strings.Contains(err.Error(), "no containers") {
			t.Errorf("expected no-containers error, got %v", err)
		}
	})

	t.Run("successfully updates manifest image", func(t *testing.T) {
		tmpDir := t.TempDir()
		filePath := filepath.Join(tmpDir, "deployment.yaml")
		content := `
apiVersion: apps/v1
kind: Deployment
metadata:
  name: meshery
spec:
  template:
    spec:
      containers:
        - name: meshery
          image: meshery/meshery:stable-v0.6.0
`
		if err := os.WriteFile(filePath, []byte(strings.TrimSpace(content)), 0644); err != nil {
			t.Fatalf("failed to write test file: %v", err)
		}

		err := ChangeManifestVersion("stable", "v0.7.0", filePath)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		gotVersion, err := GetDeploymentVersion(filePath)
		if err != nil {
			t.Fatalf("GetDeploymentVersion failed on updated manifest: %v", err)
		}
		if gotVersion != "v0.7.0" {
			t.Errorf("expected updated version %q, got %q", "v0.7.0", gotVersion)
		}
	})

	t.Run("edge channel sets version to latest", func(t *testing.T) {
		tmpDir := t.TempDir()
		filePath := filepath.Join(tmpDir, "deployment.yaml")
		content := `
apiVersion: apps/v1
kind: Deployment
metadata:
  name: meshery
spec:
  template:
    spec:
      containers:
        - name: meshery
          image: meshery/meshery:stable-v0.6.0
`
		if err := os.WriteFile(filePath, []byte(strings.TrimSpace(content)), 0644); err != nil {
			t.Fatalf("failed to write test file: %v", err)
		}

		err := ChangeManifestVersion("edge", "v0.7.0", filePath)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		gotVersion, err := GetDeploymentVersion(filePath)
		if err != nil {
			t.Fatalf("GetDeploymentVersion failed on updated manifest: %v", err)
		}
		if gotVersion != "latest" {
			t.Errorf("expected updated version %q, got %q", "latest", gotVersion)
		}
	})

	t.Run("port-qualified image preserves repository on update", func(t *testing.T) {
		tmpDir := t.TempDir()
		filePath := filepath.Join(tmpDir, "deployment.yaml")
		content := `
apiVersion: apps/v1
kind: Deployment
metadata:
  name: meshery
spec:
  template:
    spec:
      containers:
        - name: meshery
          image: localhost:5000/meshery/meshery:stable-v0.6.0
`
		if err := os.WriteFile(filePath, []byte(strings.TrimSpace(content)), 0644); err != nil {
			t.Fatalf("failed to write test file: %v", err)
		}

		err := ChangeManifestVersion("stable", "v0.7.0", filePath)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		updatedContent, err := os.ReadFile(filePath)
		if err != nil {
			t.Fatalf("failed to read updated file: %v", err)
		}
		wantImage := "localhost:5000/meshery/meshery:stable-v0.7.0"
		if !strings.Contains(string(updatedContent), wantImage) {
			t.Errorf("expected updated file to contain %q, got:\n%s", wantImage, string(updatedContent))
		}

		gotVersion, err := GetDeploymentVersion(filePath)
		if err != nil {
			t.Fatalf("GetDeploymentVersion failed on updated manifest: %v", err)
		}
		if gotVersion != "v0.7.0" {
			t.Errorf("expected updated version %q, got %q", "v0.7.0", gotVersion)
		}
	})

	t.Run("digest-pinned image replaces digest with channel tag on update", func(t *testing.T) {
		tmpDir := t.TempDir()
		filePath := filepath.Join(tmpDir, "deployment.yaml")
		content := `
apiVersion: apps/v1
kind: Deployment
metadata:
  name: meshery
spec:
  template:
    spec:
      containers:
        - name: meshery
          image: meshery/meshery@sha256:abc123def456
`
		if err := os.WriteFile(filePath, []byte(strings.TrimSpace(content)), 0644); err != nil {
			t.Fatalf("failed to write test file: %v", err)
		}

		err := ChangeManifestVersion("stable", "v0.7.0", filePath)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		updatedContent, err := os.ReadFile(filePath)
		if err != nil {
			t.Fatalf("failed to read updated file: %v", err)
		}
		wantImage := "meshery/meshery:stable-v0.7.0"
		if !strings.Contains(string(updatedContent), wantImage) {
			t.Errorf("expected updated file to contain %q, got:\n%s", wantImage, string(updatedContent))
		}

		gotVersion, err := GetDeploymentVersion(filePath)
		if err != nil {
			t.Fatalf("GetDeploymentVersion failed on updated manifest: %v", err)
		}
		if gotVersion != "v0.7.0" {
			t.Errorf("expected updated version %q, got %q", "v0.7.0", gotVersion)
		}
	})

	t.Run("empty image returns error", func(t *testing.T) {
		tmpDir := t.TempDir()
		filePath := filepath.Join(tmpDir, "deployment.yaml")
		content := `
apiVersion: apps/v1
kind: Deployment
metadata:
  name: meshery
spec:
  template:
    spec:
      containers:
        - name: meshery
          image: ""
`
		if err := os.WriteFile(filePath, []byte(strings.TrimSpace(content)), 0644); err != nil {
			t.Fatalf("failed to write test file: %v", err)
		}

		err := ChangeManifestVersion("stable", "v0.7.0", filePath)
		if err == nil || !strings.Contains(err.Error(), "repository is empty") {
			t.Errorf("expected repository is empty error, got %v", err)
		}
	})

	t.Run("empty channel returns error", func(t *testing.T) {
		tmpDir := t.TempDir()
		filePath := filepath.Join(tmpDir, "deployment.yaml")
		content := `
apiVersion: apps/v1
kind: Deployment
metadata:
  name: meshery
spec:
  template:
    spec:
      containers:
        - name: meshery
          image: meshery/meshery:stable-v0.6.0
`
		if err := os.WriteFile(filePath, []byte(strings.TrimSpace(content)), 0644); err != nil {
			t.Fatalf("failed to write test file: %v", err)
		}

		err := ChangeManifestVersion("", "v0.7.0", filePath)
		if err == nil || !strings.Contains(err.Error(), "invalid channel") {
			t.Errorf("expected invalid channel error, got %v", err)
		}
	})

	t.Run("empty version returns error", func(t *testing.T) {
		tmpDir := t.TempDir()
		filePath := filepath.Join(tmpDir, "deployment.yaml")
		content := `
apiVersion: apps/v1
kind: Deployment
metadata:
  name: meshery
spec:
  template:
    spec:
      containers:
        - name: meshery
          image: meshery/meshery:stable-v0.6.0
`
		if err := os.WriteFile(filePath, []byte(strings.TrimSpace(content)), 0644); err != nil {
			t.Fatalf("failed to write test file: %v", err)
		}

		err := ChangeManifestVersion("stable", "", filePath)
		if err == nil || !strings.Contains(err.Error(), "invalid channel") {
			t.Errorf("expected invalid channel error, got %v", err)
		}
	})
}

func TestDeleteResourceIgnoresConflict(t *testing.T) {
	resource := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "meshery",
			Namespace: MesheryNamespace,
			UID:       "original-uid",
			Annotations: map[string]string{
				"meta.helm.sh/release-name":      "meshery",
				"meta.helm.sh/release-namespace": MesheryNamespace,
			},
		},
	}

	conflict := apierrors.NewConflict(
		schema.GroupResource{Resource: "configmaps"},
		resource.Name,
		errors.New("object was recreated"),
	)

	err := deleteResource(
		context.Background(),
		"configmap",
		resource,
		func(_ context.Context, _ string, options metav1.DeleteOptions) error {
			if options.Preconditions == nil || options.Preconditions.UID == nil {
				t.Fatal("expected UID precondition")
			}
			if *options.Preconditions.UID != "original-uid" {
				t.Fatalf("unexpected UID precondition: %s", *options.Preconditions.UID)
			}
			return conflict
		},
	)

	if err != nil {
		t.Fatalf("expected conflict to be non-fatal, got: %v", err)
	}
}
