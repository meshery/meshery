package root

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/spf13/viper"
)

func setupRootDashboardK8sEnv(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()
	utils.IsolateMesheryHome(t)
	prevLog := utils.Log
	utils.SetupMeshkitLoggerTesting(t, false)

	srv := httptest.NewServer(handler)
	t.Cleanup(func() {
		srv.CloseClientConnections()
		srv.Close()
	})

	dir := t.TempDir()
	kubeconfig := filepath.Join(dir, "kubeconfig")
	if err := os.WriteFile(kubeconfig, []byte(fmt.Sprintf(`apiVersion: v1
kind: Config
clusters:
- cluster:
    server: %s
  name: test
contexts:
- context:
    cluster: test
    user: test
  name: test
current-context: test
users:
- name: test
  user: {}
`, srv.URL)), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBECONFIG", kubeconfig)

	meshconfig := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(meshconfig, []byte(`contexts:
  local:
    endpoint: http://127.0.0.1:1
    platform: kubernetes
    token: default
    channel: stable
    version: latest
current-context: local
tokens:
  - name: default
    location: auth.json
`), 0o600); err != nil {
		t.Fatal(err)
	}

	origCfgFile := cfgFile
	origRootCtx := RootCmd.Context()
	dashCmd, _, findErr := RootCmd.Find([]string{"system", "dashboard"})
	var origDashCtx context.Context
	if findErr == nil && dashCmd != nil {
		origDashCtx = dashCmd.Context()
	}
	resetFlags()
	viper.Reset()

	t.Cleanup(func() {
		if findErr == nil && dashCmd != nil {
			_ = dashCmd.Flags().Set("skip-browser", "false")
			dashCmd.SetContext(origDashCtx)
		}
		RootCmd.SetContext(origRootCtx)
		RootCmd.SetArgs(nil)
		cfgFile = origCfgFile
		utils.Log = prevLog
		viper.Reset()
	})

	return meshconfig
}

// TestRootCmdDashboardContextPropagation verifies end-to-end through RootCmd.ExecuteContext
// that cancelling the caller context propagates through PersistentPreRunE and dashboardCmd.RunE
// into the Kubernetes service endpoint lookup.
func TestRootCmdDashboardContextPropagation(t *testing.T) {
	t.Run("cancelling RootCmd context cancels Kubernetes endpoint lookup", func(t *testing.T) {
		lookupStarted := make(chan struct{})
		var lookupOnce sync.Once
		lookupCanceled := make(chan error, 1)

		meshconfig := setupRootDashboardK8sEnv(t, func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/apis/apps/v1/namespaces/meshery/deployments":
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprint(w, `{"apiVersion":"apps/v1","kind":"DeploymentList","items":[{"metadata":{"name":"meshery","namespace":"meshery"}}]}`)
			case "/api/v1/namespaces/meshery/services/meshery":
				lookupOnce.Do(func() { close(lookupStarted) })
				<-r.Context().Done()
				select {
				case lookupCanceled <- r.Context().Err():
				default:
				}
			default:
				http.NotFound(w, r)
			}
		})

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		go func() {
			select {
			case <-lookupStarted:
				cancel()
			case <-ctx.Done():
			}
		}()

		RootCmd.SetArgs([]string{"system", "dashboard", "--skip-browser", "--config", meshconfig})
		done := make(chan error, 1)
		go func() {
			done <- RootCmd.ExecuteContext(ctx)
		}()

		select {
		case execErr := <-done:
			if execErr == nil || !strings.Contains(execErr.Error(), context.Canceled.Error()) {
				t.Fatalf("expected error containing %q, got: %v", context.Canceled.Error(), execErr)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("RootCmd.ExecuteContext did not return after context cancellation")
		}

		select {
		case srvErr := <-lookupCanceled:
			if !errors.Is(srvErr, context.Canceled) {
				t.Fatalf("expected server request context.Canceled, got: %v", srvErr)
			}
		case <-time.After(time.Second):
			t.Fatal("Kubernetes API server did not observe request context cancellation")
		}
	})

	t.Run("discovers Kubernetes endpoint and updates meshconfig when not cancelled", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = ln.Close() }()
		uiPort := ln.Addr().(*net.TCPAddr).Port
		go func() {
			for {
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				_ = conn.Close()
			}
		}()

		meshconfig := setupRootDashboardK8sEnv(t, func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/apis/apps/v1/namespaces/meshery/deployments":
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprint(w, `{"apiVersion":"apps/v1","kind":"DeploymentList","items":[{"metadata":{"name":"meshery","namespace":"meshery"}}]}`)
			case "/api/v1/namespaces/meshery/services/meshery":
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprintf(w, `{"apiVersion":"v1","kind":"Service","metadata":{"name":"meshery","namespace":"meshery"},"spec":{"clusterIP":"127.0.0.1","ports":[{"name":"http","port":%d,"nodePort":%d}]},"status":{"loadBalancer":{"ingress":[{"ip":"127.0.0.1"}]}}}`, uiPort, uiPort)
			default:
				http.NotFound(w, r)
			}
		})

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		RootCmd.SetArgs([]string{"system", "dashboard", "--skip-browser", "--config", meshconfig})
		if err := RootCmd.ExecuteContext(ctx); err != nil {
			t.Fatalf("expected ExecuteContext to succeed, got: %v", err)
		}

		updated, err := os.ReadFile(meshconfig)
		if err != nil {
			t.Fatal(err)
		}
		wantEndpoint := fmt.Sprintf("http://127.0.0.1:%d", uiPort)
		if !strings.Contains(string(updated), wantEndpoint) {
			t.Fatalf("expected updated meshconfig to contain %q, got:\n%s", wantEndpoint, string(updated))
		}
	})
}
