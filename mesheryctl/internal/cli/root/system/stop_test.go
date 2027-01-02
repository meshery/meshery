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

package system

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	meshkitkube "github.com/meshery/meshkit/utils/kubernetes"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apiextension "k8s.io/apiextensions-apiserver/pkg/client/clientset/clientset"
	apiextensionfake "k8s.io/apiextensions-apiserver/pkg/client/clientset/clientset/fake"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	k8stesting "k8s.io/client-go/testing"
)

func TestStopCleanupTreatsNotFoundAsSuccess(t *testing.T) {
	var mu sync.Mutex
	var deletes []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodDelete {
			mu.Lock()
			deletes = append(deletes, r.URL.Path)
			mu.Unlock()
		}
		if r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/namespaces/meshery/brokers/meshery-broker") ||
			r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/customresourcedefinitions/brokers.meshery.io") {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"NotFound","code":404}`))
			return
		}
		_, _ = w.Write([]byte(`{"kind":"Status","apiVersion":"v1","status":"Success"}`))
	}))
	t.Cleanup(server.Close)

	cfg := &rest.Config{Host: server.URL}
	dynamicClient, err := dynamic.NewForConfig(cfg)
	require.NoError(t, err)
	meshkitClient := &meshkitkube.Client{DynamicKubeClient: dynamicClient}

	t.Run("missing broker CR does not stop meshsync CR cleanup", func(t *testing.T) {
		mu.Lock()
		deletes = nil
		mu.Unlock()

		require.NoError(t, invokeDeleteCRs(context.Background(), meshkitClient))

		mu.Lock()
		got := append([]string(nil), deletes...)
		mu.Unlock()
		require.Len(t, got, 2)
		assert.True(t, strings.HasSuffix(got[0], "/namespaces/meshery/brokers/meshery-broker"))
		assert.True(t, strings.HasSuffix(got[1], "/namespaces/meshery/meshsyncs/meshery-meshsync"))
	})

	t.Run("missing broker CRD does not stop meshsync CRD cleanup", func(t *testing.T) {
		kubeconfigPath := filepath.Join(t.TempDir(), "kubeconfig")
		kubeconfig := fmt.Sprintf(`apiVersion: v1
kind: Config
clusters:
- name: test
  cluster:
    server: %s
contexts:
- name: test
  context:
    cluster: test
    user: test
current-context: test
users:
- name: test
  user: {}
`, server.URL)
		require.NoError(t, os.WriteFile(kubeconfigPath, []byte(kubeconfig), 0o600))
		t.Setenv("KUBECONFIG", kubeconfigPath)
		t.Setenv("KUBERNETES_SERVICE_HOST", "")
		t.Setenv("KUBERNETES_SERVICE_PORT", "")

		mu.Lock()
		deletes = nil
		mu.Unlock()

		require.NoError(t, invokeDeleteCRDs(context.Background()))

		mu.Lock()
		got := append([]string(nil), deletes...)
		mu.Unlock()
		require.Len(t, got, 2)
		assert.True(t, strings.HasSuffix(got[0], "/customresourcedefinitions/brokers.meshery.io"))
		assert.True(t, strings.HasSuffix(got[1], "/customresourcedefinitions/meshsyncs.meshery.io"))
	})
}

func TestStopCleanupPreservesDeleteErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"InternalError","message":"delete failed","code":500}`))
	}))
	t.Cleanup(server.Close)

	cfg := &rest.Config{Host: server.URL}
	dynamicClient, err := dynamic.NewForConfig(cfg)
	require.NoError(t, err)
	crdClient, err := apiextension.NewForConfig(cfg)
	require.NoError(t, err)
	meshkitClient := &meshkitkube.Client{DynamicKubeClient: dynamicClient}

	require.Error(t, deleteCR(context.Background(), "brokers", "meshery-broker", meshkitClient))
	require.Error(t, deleteCRD(context.Background(), "brokers.meshery.io", crdClient))
}

func TestInvokeDeleteCRDsHandlesClientCreationError(t *testing.T) {
	origForceDelete, origLogger := forceDelete, utils.Log
	t.Cleanup(func() {
		forceDelete, utils.Log = origForceDelete, origLogger
	})
	utils.SetupMeshkitLoggerTesting(t, false)

	kubeconfigPath := filepath.Join(t.TempDir(), "kubeconfig")
	// The invalid certificate-authority-data below is what makes
	// apiextension.NewForConfig fail. The kubeconfig itself must still
	// parse, otherwise GetConfigOrDie logs and calls os.Exit(1) before this path is reached.
	kubeconfig := `apiVersion: v1
kind: Config
clusters:
- name: test
  cluster:
    server: https://127.0.0.1:1
    certificate-authority-data: Zm9v
contexts:
- name: test
  context:
    cluster: test
    user: test
current-context: test
users:
- name: test
  user: {}
`
	require.NoError(t, os.WriteFile(kubeconfigPath, []byte(kubeconfig), 0o600))
	t.Setenv("KUBECONFIG", kubeconfigPath)
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	t.Setenv("KUBERNETES_SERVICE_PORT", "")

	t.Run("returns error when forceDelete is false", func(t *testing.T) {
		forceDelete = false
		err := invokeDeleteCRDs(context.Background())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "cannot invoke delete CRDs")
	})

	t.Run("returns nil without panicking when forceDelete is true", func(t *testing.T) {
		forceDelete = true
		require.NoError(t, invokeDeleteCRDs(context.Background()))
	})
}

func TestStopCmdArgs(t *testing.T) {
	tests := []struct {
		Name          string
		Args          []string
		ExpectError   bool
		ExpectedError error
	}{
		{
			Name:        "valid with no positional arguments",
			Args:        []string{},
			ExpectError: false,
		},
		{
			Name:          "invalid with unexpected positional argument",
			Args:          []string{"unexpected-arg"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", stopUsageMsg)),
		},
		{
			Name:          "invalid with multiple unexpected positional arguments",
			Args:          []string{"arg1", "arg2"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", stopUsageMsg)),
		},
	}

	for _, tt := range tests {
		t.Run(tt.Name, func(t *testing.T) {
			err := stopCmd.Args(stopCmd, tt.Args)
			if tt.ExpectError {
				assert.Error(t, err)
				utils.AssertMeshkitErrorsEqual(t, err, tt.ExpectedError)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func newStopTestKubeAPI(t *testing.T) (*rest.Config, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"kind":"Status","apiVersion":"v1","status":"Success"}`))
	}))
	t.Cleanup(server.Close)
	return &rest.Config{Host: server.URL}, &hits
}

func TestStopKubernetesDeletesHonorContext(t *testing.T) {
	cfg, hits := newStopTestKubeAPI(t)

	kubeClient, err := kubernetes.NewForConfig(cfg)
	require.NoError(t, err)
	crdClient, err := apiextension.NewForConfig(cfg)
	require.NoError(t, err)
	dynamicClient, err := dynamic.NewForConfig(cfg)
	require.NoError(t, err)
	meshkitClient := &meshkitkube.Client{KubeClient: kubeClient, DynamicKubeClient: dynamicClient}

	t.Run("live context reaches the API server", func(t *testing.T) {
		hits.Store(0)
		require.NoError(t, deleteNs(context.Background(), utils.MesheryNamespace, kubeClient))
		assert.Equal(t, int32(1), hits.Load())
	})

	t.Run("canceled context stops every delete before it is sent", func(t *testing.T) {
		hits.Store(0)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		assert.ErrorIs(t, deleteNs(ctx, utils.MesheryNamespace, kubeClient), context.Canceled)
		assert.ErrorIs(t, deleteCRD(ctx, "brokers.meshery.io", crdClient), context.Canceled)
		assert.ErrorIs(t, deleteCR(ctx, "brokers", "meshery-broker", meshkitClient), context.Canceled)

		prevForceDelete := forceDelete
		forceDelete = false
		t.Cleanup(func() { forceDelete = prevForceDelete })
		assert.Error(t, invokeDeleteCRs(ctx, meshkitClient))

		assert.Equal(t, int32(0), hits.Load(), "no request may reach the API server after cancellation")
	})

	t.Run("forced stop honors cancellation", func(t *testing.T) {
		utils.SetupMeshkitLoggerTesting(t, false)
		hits.Store(0)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		previous := forceDelete
		forceDelete = true
		t.Cleanup(func() { forceDelete = previous })

		assert.ErrorIs(t, invokeDeleteCRs(ctx, meshkitClient), context.Canceled)
		assert.Zero(t, hits.Load())
	})
}

func TestStopCmdCancelsInFlightKubernetesDelete(t *testing.T) {
	started := make(chan struct{})
	canceled := make(chan struct{})
	release := make(chan struct{})
	var requests, deletes atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method == http.MethodDelete {
			deletes.Add(1)
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/apis/apps/v1/namespaces/meshery/deployments":
			_, _ = io.WriteString(w, `{"apiVersion":"apps/v1","kind":"DeploymentList","items":[{"metadata":{"name":"meshery"}}]}`)
		case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/namespaces/meshery/brokers/meshery-broker"):
			_, _ = io.Copy(io.Discard, r.Body)
			close(started)
			select {
			case <-r.Context().Done():
				close(canceled)
			case <-release:
				w.WriteHeader(http.StatusInternalServerError)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	kubeconfig := filepath.Join(t.TempDir(), "kubeconfig")
	require.NoError(t, os.WriteFile(kubeconfig, []byte(fmt.Sprintf(`apiVersion: v1
kind: Config
clusters:
- name: test
  cluster:
    server: %s
contexts:
- name: test
  context:
    cluster: test
    user: test
current-context: test
users:
- name: test
  user: {}
`, server.URL)), 0600))
	t.Setenv("KUBECONFIG", kubeconfig)
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	t.Setenv("KUBERNETES_SERVICE_PORT", "")

	oldCurrentContext, oldContexts := viper.Get("current-context"), viper.Get("contexts")
	oldSilent, oldForce, oldTemp, oldLogger := utils.SilentFlag, forceDelete, tempContext, utils.Log
	t.Cleanup(func() {
		viper.Set("current-context", oldCurrentContext)
		viper.Set("contexts", oldContexts)
		utils.SilentFlag, forceDelete, tempContext, utils.Log = oldSilent, oldForce, oldTemp, oldLogger
	})
	viper.Set("current-context", "test")
	viper.Set("contexts", map[string]any{"test": map[string]string{"platform": platformKubernetes}})
	utils.SilentFlag, forceDelete, tempContext = true, false, ""
	utils.SetupMeshkitLoggerTesting(t, false)

	t.Run("canceled before checking Kubernetes", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		cmd := &cobra.Command{}
		cmd.SetContext(ctx)

		assert.ErrorIs(t, stopCmd.RunE(cmd, nil), context.Canceled)
		assert.Zero(t, requests.Load())
	})

	t.Run("canceled while waiting for confirmation", func(t *testing.T) {
		stdinR, stdinW, err := os.Pipe()
		require.NoError(t, err)
		stdoutR, stdoutW, err := os.Pipe()
		require.NoError(t, err)
		prompted := make(chan struct{})
		drained := make(chan struct{})
		go func() {
			defer close(drained)
			reader := bufio.NewReader(stdoutR)
			for {
				line, err := reader.ReadString('?')
				if strings.Contains(line, "Are you sure you want to continue [y/n]?") {
					close(prompted)
					_, _ = io.Copy(io.Discard, reader)
					return
				}
				if err != nil {
					return
				}
			}
		}()

		oldStdin, oldStdout := os.Stdin, os.Stdout
		os.Stdin, os.Stdout, utils.SilentFlag = stdinR, stdoutW, false
		ctx, cancel := context.WithCancel(context.Background())
		cmd := &cobra.Command{}
		cmd.SetContext(ctx)
		finished := make(chan error, 1)
		done := make(chan struct{})
		go func() {
			defer close(done)
			finished <- stopCmd.RunE(cmd, nil)
		}()
		defer func() {
			cancel()
			_ = stdinW.Close()
			<-done
			os.Stdin, os.Stdout, utils.SilentFlag = oldStdin, oldStdout, true
			_ = stdoutW.Close()
			<-drained
			_ = stdinR.Close()
			_ = stdoutR.Close()
		}()

		select {
		case <-prompted:
		case err := <-finished:
			t.Fatalf("system stop returned before asking for confirmation: %v", err)
		case <-time.After(3 * time.Second):
			t.Fatal("system stop did not ask for confirmation")
		}

		cancel()
		select {
		case err := <-finished:
			require.ErrorIs(t, err, context.Canceled)
		case <-time.After(3 * time.Second):
			t.Fatal("system stop kept waiting for confirmation after its caller canceled")
		}
		assert.Zero(t, deletes.Load(), "no DELETE may reach the API server after cancellation")
	})

	ctx, cancel := context.WithCancel(context.Background())
	cmd := &cobra.Command{}
	cmd.SetContext(ctx)
	finished := make(chan error, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		finished <- stopCmd.RunE(cmd, nil)
	}()
	defer func() {
		cancel()
		close(release)
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("system stop did not exit during cleanup")
		}
	}()

	select {
	case <-started:
	case err := <-finished:
		t.Fatalf("system stop returned before starting the DELETE: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("system stop did not start the DELETE")
	}

	cancel()
	select {
	case err := <-finished:
		require.ErrorContains(t, err, context.Canceled.Error())
	case <-time.After(3 * time.Second):
		t.Fatal("system stop did not return after its caller canceled")
	}
	select {
	case <-canceled:
	case <-time.After(3 * time.Second):
		t.Fatal("the Kubernetes API did not observe the canceled request")
	}
}

// TestStopResetWhenMesheryIsNotRunning verifies that --reset still resets the
// meshconfig when there is nothing to stop, and that without --reset the
// meshconfig is left as it is.
// This test changes package-level state (utils.CfgFile, utils.DefaultConfigPath,
// utils.ResetFlag, utils.SilentFlag, utils.KeepNamespace, forceDelete,
// fetchManifestsFunc and the global viper instance), so it must not run in
// parallel with other tests.
func TestStopResetWhenMesheryIsNotRunning(t *testing.T) {
	// A Kubernetes API with no Meshery resources, so Meshery is not running:
	// every list is empty and every delete finds nothing.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"NotFound","code":404}`))
			return
		}
		_, _ = w.Write([]byte(`{"metadata":{},"items":[]}`))
	}))
	t.Cleanup(server.Close)
	kubeconfigPath := filepath.Join(t.TempDir(), "kubeconfig")
	kubeconfig := fmt.Sprintf(`apiVersion: v1
kind: Config
clusters:
- name: test
  cluster:
    server: %s
contexts:
- name: test
  context:
    cluster: test
    user: test
current-context: test
users:
- name: test
  user: {}
`, server.URL)
	require.NoError(t, os.WriteFile(kubeconfigPath, []byte(kubeconfig), 0o600))
	t.Setenv("KUBECONFIG", kubeconfigPath)
	// MeshKit tries the in-cluster config before KUBECONFIG.
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	t.Setenv("KUBERNETES_SERVICE_PORT", "")

	tests := []struct {
		name      string
		reset     bool
		force     bool
		wantReset bool
	}{
		{name: "with --reset the meshconfig is reset", reset: true, wantReset: true},
		{name: "without --reset the meshconfig is unchanged", reset: false, wantReset: false},
		// --force skips the not-running early return and runs the forced
		// cleanup, which finds nothing to delete, then resets.
		{name: "with --force --reset the meshconfig is reset", reset: true, force: true, wantReset: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			configPath := filepath.Join(t.TempDir(), "config.yaml")
			meshconfig := `contexts:
    local:
        endpoint: http://custom-local:9081
        token: default
        platform: kubernetes
        channel: edge
        version: v0.8.0
current-context: local
tokens:
    - location: auth.json
      name: default
`
			require.NoError(t, os.WriteFile(configPath, []byte(meshconfig), 0o600))

			prevCfgFile, prevDefaultPath := utils.CfgFile, utils.DefaultConfigPath
			utils.CfgFile, utils.DefaultConfigPath = configPath, configPath
			prevReset, prevSilent := utils.ResetFlag, utils.SilentFlag
			utils.ResetFlag, utils.SilentFlag = tt.reset, true
			prevForce, prevKeepNs := forceDelete, utils.KeepNamespace
			// Keeping the namespace skips the wait for its deletion.
			forceDelete, utils.KeepNamespace = tt.force, true
			fetched := false
			prevFetch := fetchManifestsFunc
			fetchManifestsFunc = func(*config.MesheryCtlConfig) error {
				fetched = true
				return nil
			}
			t.Cleanup(func() {
				utils.CfgFile, utils.DefaultConfigPath = prevCfgFile, prevDefaultPath
				utils.ResetFlag, utils.SilentFlag = prevReset, prevSilent
				forceDelete, utils.KeepNamespace = prevForce, prevKeepNs
				fetchManifestsFunc = prevFetch
				viper.Reset()
			})
			viper.Reset()
			viper.SetConfigFile(configPath)
			require.NoError(t, viper.ReadInConfig())

			buf := utils.SetupMeshkitLoggerTesting(t, false)
			require.NoError(t, stopContext(context.Background()))
			if tt.force {
				assert.Contains(t, buf.String(), "Stopping Meshery resources")
			} else {
				assert.Contains(t, buf.String(), "Nothing to stop")
			}
			// The user is told when the meshconfig is reset. The final
			// "reset to default settings" line comes from fetchManifests,
			// which is stubbed here.
			if tt.wantReset {
				assert.Contains(t, buf.String(), "Meshery resetting")
			} else {
				assert.NotContains(t, buf.String(), "Meshery resetting")
			}

			v := viper.New()
			v.SetConfigFile(configPath)
			require.NoError(t, v.ReadInConfig())
			persisted, err := config.GetMesheryCtl(v)
			require.NoError(t, err)
			local := persisted.Contexts["local"]
			if tt.wantReset {
				assert.Equal(t, utils.TemplateContext.Endpoint, local.Endpoint)
				assert.Equal(t, utils.TemplateContext.Channel, local.Channel)
				assert.Equal(t, utils.TemplateContext.Version, local.Version)
				assert.Equal(t, "kubernetes", local.Platform)
			} else {
				assert.Equal(t, "http://custom-local:9081", local.Endpoint)
				assert.Equal(t, "edge", local.Channel)
				assert.Equal(t, "v0.8.0", local.Version)
			}
			assert.Equal(t, tt.wantReset, fetched, "manifests are fetched only by a reset")
		})
	}
}

func TestInvokeDeleteCRDsWith(t *testing.T) {
	utils.SetupMeshkitLoggerTesting(t, false)

	makeCRD := func(name string) *apiextensionsv1.CustomResourceDefinition {
		return &apiextensionsv1.CustomResourceDefinition{
			ObjectMeta: metav1.ObjectMeta{Name: name},
		}
	}

	tests := []struct {
		name            string
		force           bool
		getConfig       func() (*rest.Config, error)
		setupClient     func() apiextension.Interface
		clientErr       error
		wantErr         bool
		wantErrContains string
		verifyClient    func(t *testing.T, client apiextension.Interface)
	}{
		{
			name:  "config error without force returns error",
			force: false,
			getConfig: func() (*rest.Config, error) {
				return nil, errors.New("no kubeconfig")
			},
			wantErr:         true,
			wantErrContains: "cannot invoke delete CRDs",
		},
		{
			name:  "config error with force returns nil",
			force: true,
			getConfig: func() (*rest.Config, error) {
				return nil, errors.New("no kubeconfig")
			},
			wantErr: false,
		},
		{
			name:  "client error without force returns error",
			force: false,
			getConfig: func() (*rest.Config, error) {
				return &rest.Config{}, nil
			},
			clientErr:       errors.New("client init failed"),
			wantErr:         true,
			wantErrContains: "cannot invoke delete CRDs",
		},
		{
			name:  "client error with force returns nil without nil-pointer panic",
			force: true,
			getConfig: func() (*rest.Config, error) {
				return &rest.Config{}, nil
			},
			clientErr: errors.New("client init failed"),
			wantErr:   false,
		},
		{
			name:  "nil config without error and without force returns error",
			force: false,
			getConfig: func() (*rest.Config, error) {
				return nil, nil
			},
			wantErr:         true,
			wantErrContains: "kubeconfig is nil",
		},
		{
			name:  "nil config without error and with force returns nil",
			force: true,
			getConfig: func() (*rest.Config, error) {
				return nil, nil
			},
			wantErr: false,
		},
		{
			name:  "nil client without error and without force returns error",
			force: false,
			getConfig: func() (*rest.Config, error) {
				return &rest.Config{}, nil
			},
			wantErr:         true,
			wantErrContains: "apiextensions client is nil",
		},
		{
			name:  "nil client without error and with force returns nil",
			force: true,
			getConfig: func() (*rest.Config, error) {
				return &rest.Config{}, nil
			},
			wantErr: false,
		},
		{
			name:  "already-absent CRDs succeed idempotently",
			force: false,
			getConfig: func() (*rest.Config, error) {
				return &rest.Config{}, nil
			},
			setupClient: func() apiextension.Interface {
				return apiextensionfake.NewClientset()
			},
			wantErr: false,
		},
		{
			name:  "delete CRD error without force returns error",
			force: false,
			getConfig: func() (*rest.Config, error) {
				return &rest.Config{}, nil
			},
			setupClient: func() apiextension.Interface {
				fc := apiextensionfake.NewClientset(
					makeCRD("brokers.meshery.io"),
					makeCRD("meshsyncs.meshery.io"),
				)
				fc.PrependReactor("delete", "customresourcedefinitions", func(action k8stesting.Action) (bool, runtime.Object, error) {
					return true, nil, errors.New("simulated delete error")
				})
				return fc
			},
			wantErr:         true,
			wantErrContains: "cannot delete CRD brokers.meshery.io",
		},
		{
			name:  "delete CRD error with force continues to delete remaining CRD",
			force: true,
			getConfig: func() (*rest.Config, error) {
				return &rest.Config{}, nil
			},
			setupClient: func() apiextension.Interface {
				fc := apiextensionfake.NewClientset(makeCRD("meshsyncs.meshery.io"))
				fc.PrependReactor("delete", "customresourcedefinitions", func(action k8stesting.Action) (bool, runtime.Object, error) {
					delAction := action.(k8stesting.DeleteAction)
					if delAction.GetName() == "brokers.meshery.io" {
						return true, nil, errors.New("simulated delete error")
					}
					return false, nil, nil
				})
				return fc
			},
			wantErr: false,
			verifyClient: func(t *testing.T, client apiextension.Interface) {
				list, err := client.ApiextensionsV1().CustomResourceDefinitions().List(context.Background(), metav1.ListOptions{})
				require.NoError(t, err)
				assert.Empty(t, list.Items)
			},
		},
		{
			name:  "deletes both broker and meshsync CRDs",
			force: false,
			getConfig: func() (*rest.Config, error) {
				return &rest.Config{}, nil
			},
			setupClient: func() apiextension.Interface {
				return apiextensionfake.NewClientset(
					makeCRD("brokers.meshery.io"),
					makeCRD("meshsyncs.meshery.io"),
				)
			},
			wantErr: false,
			verifyClient: func(t *testing.T, client apiextension.Interface) {
				list, err := client.ApiextensionsV1().CustomResourceDefinitions().List(context.Background(), metav1.ListOptions{})
				require.NoError(t, err)
				assert.Empty(t, list.Items)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			origForce := forceDelete
			forceDelete = tt.force
			t.Cleanup(func() { forceDelete = origForce })

			var fakeClient apiextension.Interface
			if tt.setupClient != nil {
				fakeClient = tt.setupClient()
			}

			err := invokeDeleteCRDsWith(context.Background(),
				tt.getConfig,
				func(_ *rest.Config) (apiextension.Interface, error) {
					return fakeClient, tt.clientErr
				},
			)

			if tt.wantErr {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErrContains)
				return
			}
			require.NoError(t, err)
			if tt.verifyClient != nil {
				tt.verifyClient(t, fakeClient)
			}
		})
	}
}

func TestDeleteCRDNilClient(t *testing.T) {
	err := deleteCRD(context.Background(), "brokers.meshery.io", nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "apiextensions client is nil")
}

func TestNilClientErrorsCarryMeshKitCode(t *testing.T) {
	tests := []struct {
		name string
		run  func() error
	}{
		{"invokeDeleteCRs", func() error { return invokeDeleteCRs(context.Background(), nil) }},
		{"deleteNs", func() error { return deleteNs(context.Background(), "meshery", nil) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.run()
			require.Error(t, err)
			assert.Equal(t, ErrStopMesheryCode, meshkiterrors.GetCode(err))
			assert.Contains(t, err.Error(), "client is nil")
		})
	}
}
