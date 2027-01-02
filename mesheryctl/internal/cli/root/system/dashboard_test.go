package system

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	meshkitutils "github.com/meshery/meshkit/utils"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/httpstream"
	"k8s.io/apimachinery/pkg/util/httpstream/spdy"
)

// trackingBody wraps an io.ReadCloser to track when Close is called.
type trackingBody struct {
	io.ReadCloser
	closed *bool
}

// Close records that the body was closed and closes the underlying ReadCloser.
func (b *trackingBody) Close() error {
	*b.closed = true
	return b.ReadCloser.Close()
}

// trackingTransport wraps an http.RoundTripper to intercept responses and wrap their bodies with trackingBody.
type trackingTransport struct {
	base   http.RoundTripper
	closed *bool
}

// RoundTrip executes the HTTP request and wraps the response body with trackingBody.
func (t trackingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	resp.Body = &trackingBody{ReadCloser: resp.Body, closed: t.closed}
	return resp, nil
}

func TestKeepConnectionAlive_Success(t *testing.T) {
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	bodyClosed := false
	originalTransport := http.DefaultTransport
	http.DefaultTransport = trackingTransport{
		base:   originalTransport,
		closed: &bodyClosed,
	}
	defer func() {
		http.DefaultTransport = originalTransport
	}()

	var requestReceived atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestReceived.Store(true)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer server.Close()

	keepConnectionAlive(server.URL)

	if !requestReceived.Load() {
		t.Fatalf("expected request to be received by server, but it was not")
	}
	if !bodyClosed {
		t.Fatal("expected response body to be closed")
	}
}

func TestKeepConnectionAlive_Failure(t *testing.T) {
	buf := utils.SetupMeshkitLoggerTesting(t, true)

	// Point to a closed server URL that immediately refuses connection
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := server.URL
	server.Close() // close immediately so connection fails

	// keepConnectionAlive should log error and return without panicking or succeeding
	keepConnectionAlive(url)

	output := buf.String()
	if !strings.Contains(output, "connection request failed") {
		t.Fatal("expected connection failure to be logged")
	}
	if strings.Contains(output, "connection request success") {
		t.Fatal("did not expect success to be logged after connection failure")
	}
}

func TestKeepConnectionAlive_Timeout(t *testing.T) {
	buf := utils.SetupMeshkitLoggerTesting(t, true)

	const wantTimeout = 5 * time.Second
	if keepAliveClient == nil || keepAliveClient.Timeout != wantTimeout {
		t.Fatalf("expected default keepAliveClient timeout %v, got %v", wantTimeout, keepAliveClient)
	}

	origClient := keepAliveClient
	keepAliveClient = &http.Client{Timeout: 100 * time.Millisecond}
	defer func() {
		keepAliveClient = origClient
	}()

	unblock := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-unblock:
		case <-r.Context().Done():
		}
	}))
	defer func() {
		close(unblock)
		server.Close()
	}()

	start := time.Now()
	keepConnectionAlive(server.URL)
	elapsed := time.Since(start)

	if elapsed > 2*time.Second {
		t.Fatalf("expected keepConnectionAlive to time out promptly, took %v", elapsed)
	}
	output := buf.String()
	if !strings.Contains(output, "connection request failed") {
		t.Fatalf("expected timeout failure to be logged, got: %s", output)
	}
	if strings.Contains(output, "connection request success") {
		t.Fatalf("did not expect success to be logged on timeout, got: %s", output)
	}
}

type drainTrackingBody struct {
	io.ReadCloser
	bytesRead      *int64
	eofReached     *bool
	closed         *bool
	drainedAtClose *bool
}

func (b *drainTrackingBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	*b.bytesRead += int64(n)
	if errors.Is(err, io.EOF) {
		*b.eofReached = true
	}
	return n, err
}

func (b *drainTrackingBody) Close() error {
	*b.drainedAtClose = *b.eofReached
	*b.closed = true
	return b.ReadCloser.Close()
}

type drainTrackingTransport struct {
	base           http.RoundTripper
	bytesRead      *int64
	eofReached     *bool
	closed         *bool
	drainedAtClose *bool
}

func (t drainTrackingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	resp.Body = &drainTrackingBody{
		ReadCloser:     resp.Body,
		bytesRead:      t.bytesRead,
		eofReached:     t.eofReached,
		closed:         t.closed,
		drainedAtClose: t.drainedAtClose,
	}
	return resp, nil
}

func TestKeepConnectionAlive_DrainsBody(t *testing.T) {
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	t.Run("drains small body before closing", func(t *testing.T) {
		var bytesRead int64
		var eofReached, closed, drainedAtClose bool

		origTransport := http.DefaultTransport
		http.DefaultTransport = drainTrackingTransport{
			base:           origTransport,
			bytesRead:      &bytesRead,
			eofReached:     &eofReached,
			closed:         &closed,
			drainedAtClose: &drainedAtClose,
		}
		defer func() { http.DefaultTransport = origTransport }()

		payload := "meshery-dashboard-ok"
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(payload))
		}))
		defer server.Close()

		keepConnectionAlive(server.URL)

		if !closed {
			t.Fatal("expected response body to be closed")
		}
		if !drainedAtClose {
			t.Fatal("expected response body to be drained to EOF before Close")
		}
		if bytesRead != int64(len(payload)) {
			t.Fatalf("expected %d bytes drained, got %d", len(payload), bytesRead)
		}
	})

	t.Run("caps drain on oversized body", func(t *testing.T) {
		var bytesRead int64
		var eofReached, closed, drainedAtClose bool

		origTransport := http.DefaultTransport
		http.DefaultTransport = drainTrackingTransport{
			base:           origTransport,
			bytesRead:      &bytesRead,
			eofReached:     &eofReached,
			closed:         &closed,
			drainedAtClose: &drainedAtClose,
		}
		defer func() { http.DefaultTransport = origTransport }()

		const wantMaxDrainBytes = 64 * 1024
		oversized := strings.Repeat("x", wantMaxDrainBytes+4096)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(oversized))
		}))
		defer server.Close()

		keepConnectionAlive(server.URL)

		if !closed {
			t.Fatal("expected response body to be closed")
		}
		if bytesRead != wantMaxDrainBytes {
			t.Fatalf("expected drain to stop at %d bytes, got %d", wantMaxDrainBytes, bytesRead)
		}
	})
}

// TestOpenMesheryUI verifies that --skip-browser keeps the browser closed, and
// that the user is always pointed to the given URL.
func TestOpenMesheryUI(t *testing.T) {
	const mesheryURL = "http://localhost:9081"

	tests := []struct {
		name        string
		skipBrowser bool
		browserErr  error
		wantOpened  bool
		wantLog     string
	}{
		{name: "opens the browser", wantOpened: true, wantLog: "Opening Meshery UI in browser at " + mesheryURL},
		{name: "skip-browser leaves it closed", skipBrowser: true, wantLog: "Meshery UI available at: " + mesheryURL},
		{name: "browser fails to open", browserErr: errors.New("no browser"), wantOpened: true, wantLog: "please point your browser to " + mesheryURL},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			buf := utils.SetupMeshkitLoggerTesting(t, true)

			originalNavigate, originalSkip := navigateToBrowser, dashboardCmdFlags.SkipBrowser
			t.Cleanup(func() { navigateToBrowser, dashboardCmdFlags.SkipBrowser = originalNavigate, originalSkip })

			var opened []string
			navigateToBrowser = func(url string) error {
				opened = append(opened, url)
				return tt.browserErr
			}
			dashboardCmdFlags.SkipBrowser = tt.skipBrowser

			openMesheryUI(mesheryURL, "")

			if tt.wantOpened && (len(opened) != 1 || opened[0] != mesheryURL) {
				t.Errorf("expected the browser to open %s, got %v", mesheryURL, opened)
			}
			if !tt.wantOpened && len(opened) != 0 {
				t.Errorf("expected the browser to stay closed, got %v", opened)
			}
			if !strings.Contains(buf.String(), tt.wantLog) {
				t.Errorf("expected output to contain %q, got %q", tt.wantLog, buf.String())
			}
		})
	}
}

func TestDashboardCmdArgs(t *testing.T) {
	expectedUsage := "Usage: mesheryctl system dashboard [flags]\nRun 'mesheryctl system dashboard --help' to see detailed help message"
	expectedErr := utils.ErrInvalidArgument(fmt.Errorf("unexpected argument(s)\n\n%s", expectedUsage))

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
			ExpectedError: expectedErr,
		},
		{
			Name:          "invalid with multiple unexpected positional arguments",
			Args:          []string{"arg1", "arg2"},
			ExpectError:   true,
			ExpectedError: expectedErr,
		},
	}

	for _, tt := range tests {
		t.Run(tt.Name, func(t *testing.T) {
			err := dashboardCmd.Args(dashboardCmd, tt.Args)
			if tt.ExpectError {
				assert.Error(t, err)
				utils.AssertMeshkitErrorsEqual(t, err, tt.ExpectedError)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func setupK8sDashboardTestEnv(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()
	utils.IsolateMesheryHome(t)
	utils.SetupMeshkitLoggerTesting(t, false)
	viper.Reset()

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
	viper.SetConfigFile(meshconfig)
	if err := viper.ReadInConfig(); err != nil {
		t.Fatal(err)
	}
	origDefault := utils.DefaultConfigPath
	utils.DefaultConfigPath = meshconfig
	origTemp := tempContext
	tempContext = ""
	origFlags := dashboardCmdFlags
	dashboardCmdFlags = cmdDashboardFlags{SkipBrowser: true}
	t.Cleanup(func() {
		utils.DefaultConfigPath = origDefault
		tempContext = origTemp
		dashboardCmdFlags = origFlags
		viper.Reset()
	})

	return meshconfig
}

func TestDashboardPortForward(t *testing.T) {
	const podPath = "/api/v1/namespaces/meshery/pods"
	const selectedPod = "meshery-79bc88f9d6-abcde"
	const payload = "Meshery dashboard"

	for _, tc := range []struct {
		name     string
		busy     bool
		upgrades int32
	}{
		{name: "initial listener", upgrades: 1},
		{name: "retry with an ephemeral listener", busy: true, upgrades: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var upgrades atomic.Int32
			setupK8sDashboardTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodGet && r.URL.Path == podPath:
					w.Header().Set("Content-Type", "application/json")
					_, _ = fmt.Fprintf(w, `{"apiVersion":"v1","kind":"PodList","items":[
						{"metadata":{"name":"meshery-79bc88f9d6-other"},"status":{"phase":"Pending"}},
						{"metadata":{"name":"meshery-operator-79bc88f9d6-abcde"},"status":{"phase":"Running"}},
						{"metadata":{"name":%q},"status":{"phase":"Running"},"spec":{"containers":[
							{"name":"sidecar","ports":[{"name":"http","containerPort":15000,"protocol":"TCP"}]},
							{"name":"meshery","env":[{"name":"PORT","value":"9090"}],"ports":[{"containerPort":9090,"protocol":"TCP"}]}
						]}}
					]}`, selectedPod)
				case r.Method == http.MethodPost && r.URL.Path == podPath+"/"+selectedPod+"/portforward":
					upgrades.Add(1)
					if _, err := httpstream.Handshake(r, w, []string{"portforward.k8s.io"}); err != nil {
						t.Error(err)
						return
					}
					conn := spdy.NewResponseUpgrader().UpgradeResponse(w, r, func(stream httpstream.Stream, replied <-chan struct{}) error {
						if stream.Headers().Get(corev1.PortHeader) != "9090" {
							return fmt.Errorf("unexpected forwarded port %q, want 9090", stream.Headers().Get(corev1.PortHeader))
						}
						go func() {
							<-replied
							defer func() { _ = stream.Close() }()
							if stream.Headers().Get(corev1.StreamType) == corev1.StreamTypeData {
								request, err := http.ReadRequest(bufio.NewReader(stream))
								if err != nil {
									t.Error(err)
									return
								}
								defer func() { _ = request.Body.Close() }()
								_, _ = fmt.Fprintf(stream, "HTTP/1.1 200 OK\r\nContent-Length: %d\r\n\r\n%s", len(payload), payload)
							}
						}()
						return nil
					})
					if conn != nil {
						<-conn.CloseChan()
					}
				default:
					t.Errorf("unexpected Kubernetes request %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
				}
			})

			listener, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defaultPort := listener.Addr().(*net.TCPAddr).Port
			if tc.busy {
				defer func() { _ = listener.Close() }()
				if ipv6, err := net.Listen("tcp6", net.JoinHostPort("::1", strconv.Itoa(defaultPort))); err == nil {
					defer func() { _ = ipv6.Close() }()
				}
			} else if err := listener.Close(); err != nil {
				t.Fatal(err)
			}
			dashboardCmdFlags = cmdDashboardFlags{PortForward: true, Port: defaultPort}

			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			origCtx, origNavigate := dashboardCmd.Context(), navigateToBrowser
			dashboardCmd.SetContext(ctx)
			t.Cleanup(func() {
				dashboardCmd.SetContext(origCtx)
				navigateToBrowser = origNavigate
			})

			var opened bool
			navigateToBrowser = func(endpoint string) error {
				defer cancel()
				opened = true
				parsed, err := url.Parse(endpoint)
				if !assert.NoError(t, err) {
					return err
				}
				localPort, err := strconv.Atoi(parsed.Port())
				assert.NoError(t, err)
				assert.Positive(t, localPort)
				assert.Equal(t, !tc.busy, localPort == defaultPort)
				client := &http.Client{Timeout: 3 * time.Second}
				resp, err := client.Get(endpoint)
				if !assert.NoError(t, err) {
					return err
				}
				defer func() { _ = resp.Body.Close() }()
				body, err := io.ReadAll(resp.Body)
				assert.NoError(t, err)
				assert.Equal(t, http.StatusOK, resp.StatusCode)
				assert.Equal(t, payload, string(body))
				return nil
			}

			assert.NoError(t, dashboardCmd.RunE(dashboardCmd, nil))
			assert.True(t, opened, "dashboard did not open the forwarded URL")
			assert.Equal(t, tc.upgrades, upgrades.Load(), "port-forward requests to the selected pod")
		})
	}
}

// TestDashboardEndpointLookupContext verifies that cancelling cmd.Context()
// aborts the Kubernetes endpoint lookup in dashboardCmd.RunE, and that calling
// dashboardCmd.RunE(nil, nil) (as system start does) does not panic.
func TestDashboardEndpointLookupContext(t *testing.T) {
	t.Run("cancelling command context cancels Kubernetes service lookup", func(t *testing.T) {
		lookupStarted := make(chan struct{})
		var lookupOnce sync.Once
		lookupCanceled := make(chan error, 1)

		setupK8sDashboardTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/namespaces/meshery/services/meshery" {
				lookupOnce.Do(func() { close(lookupStarted) })
				<-r.Context().Done()
				select {
				case lookupCanceled <- r.Context().Err():
				default:
				}
				return
			}
			http.NotFound(w, r)
		})

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		origCtx := dashboardCmd.Context()
		dashboardCmd.SetContext(ctx)
		t.Cleanup(func() { dashboardCmd.SetContext(origCtx) })

		go func() {
			select {
			case <-lookupStarted:
				cancel()
			case <-ctx.Done():
			}
		}()

		err := dashboardCmd.RunE(dashboardCmd, nil)
		if err == nil || !strings.Contains(err.Error(), context.Canceled.Error()) {
			t.Fatalf("expected error containing %q, got: %v", context.Canceled.Error(), err)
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

	t.Run("nil command falls back safely without panicking", func(t *testing.T) {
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

		meshconfig := setupK8sDashboardTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/namespaces/meshery/services/meshery" {
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprintf(w, `{"apiVersion":"v1","kind":"Service","metadata":{"name":"meshery","namespace":"meshery"},"spec":{"clusterIP":"127.0.0.1","ports":[{"name":"http","port":%d,"nodePort":%d}]},"status":{"loadBalancer":{"ingress":[{"ip":"127.0.0.1"}]}}}`, uiPort, uiPort)
				return
			}
			http.NotFound(w, r)
		})

		if err := dashboardCmd.RunE(nil, nil); err != nil {
			t.Fatalf("expected RunE(nil, nil) to succeed without panicking, got: %v", err)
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

func TestResolveMesheryEndpoint(t *testing.T) {
	origTCPCheck := tcpCheck
	t.Cleanup(func() { tcpCheck = origTCPCheck })

	tests := []struct {
		name               string
		endpoint           *meshkitutils.Endpoint
		restConfigHost     string
		reachable          map[string]bool
		wantURL            string
		wantAttempted      []string
		wantErr            bool
		wantErrContains    []string
		wantErrNotContains []string
	}{
		{
			name: "internal endpoint reachable",
			endpoint: &meshkitutils.Endpoint{
				Internal: &meshkitutils.HostPort{Address: "10.0.0.1", Port: 9081},
				External: &meshkitutils.HostPort{Address: "203.0.113.10", Port: 9081},
			},
			reachable: map[string]bool{"10.0.0.1:9081": true},
			wantURL:   "http://10.0.0.1:9081",
		},
		{
			name: "internal unreachable, external reachable",
			endpoint: &meshkitutils.Endpoint{
				Internal: &meshkitutils.HostPort{Address: "10.0.0.1", Port: 9081},
				External: &meshkitutils.HostPort{Address: "203.0.113.10", Port: 9081},
			},
			reachable: map[string]bool{"203.0.113.10:9081": true},
			wantURL:   "http://203.0.113.10:9081",
		},
		{
			name: "internal unreachable and empty external address, restConfigHost fallback reachable",
			endpoint: &meshkitutils.Endpoint{
				Internal: &meshkitutils.HostPort{Address: "10.0.0.1", Port: 9081},
				External: &meshkitutils.HostPort{Address: "", Port: 30081},
			},
			restConfigHost: "https://192.168.49.2:8443",
			reachable:      map[string]bool{"192.168.49.2:30081": true},
			wantURL:        "http://192.168.49.2:30081",
		},
		{
			name: "internal and non-empty external unreachable, restConfigHost fallback reachable",
			endpoint: &meshkitutils.Endpoint{
				Internal: &meshkitutils.HostPort{Address: "10.0.0.1", Port: 9081},
				External: &meshkitutils.HostPort{Address: "203.0.113.10", Port: 30081},
			},
			restConfigHost: "https://192.168.49.2:8443",
			reachable:      map[string]bool{"192.168.49.2:30081": true},
			wantAttempted:  []string{"10.0.0.1:9081", "203.0.113.10:30081", "192.168.49.2:30081"},
			wantURL:        "http://192.168.49.2:30081",
		},
		{
			name: "IPv6 internal endpoint reachable",
			endpoint: &meshkitutils.Endpoint{
				Internal: &meshkitutils.HostPort{Address: "::1", Port: 9081},
			},
			reachable: map[string]bool{"[::1]:9081": true},
			wantURL:   "http://[::1]:9081",
		},
		{
			name: "IPv6 external endpoint reachable",
			endpoint: &meshkitutils.Endpoint{
				Internal: &meshkitutils.HostPort{Address: "fd00::1", Port: 9081},
				External: &meshkitutils.HostPort{Address: "2001:db8::1", Port: 9081},
			},
			reachable: map[string]bool{"[2001:db8::1]:9081": true},
			wantURL:   "http://[2001:db8::1]:9081",
		},
		{
			name: "IPv6 API host fallback reachable",
			endpoint: &meshkitutils.Endpoint{
				Internal: &meshkitutils.HostPort{Address: "fd00::1", Port: 9081},
				External: &meshkitutils.HostPort{Address: "2001:db8::1", Port: 30081},
			},
			restConfigHost: "https://[::1]:6443",
			reachable:      map[string]bool{"[::1]:30081": true},
			wantURL:        "http://[::1]:30081",
		},
		{
			name:            "endpoint is nil",
			endpoint:        nil,
			restConfigHost:  "https://192.168.49.2:8443",
			reachable:       map[string]bool{},
			wantErr:         true,
			wantErrContains: []string{"Meshery endpoint is nil"},
		},
		{
			name: "internal and external endpoints are nil",
			endpoint: &meshkitutils.Endpoint{
				Internal: nil,
				External: nil,
			},
			restConfigHost:  "https://192.168.49.2:8443",
			reachable:       map[string]bool{},
			wantErr:         true,
			wantErrContains: []string{"No internal or external endpoint is available"},
		},
		{
			name: "internal unreachable and external endpoint is nil",
			endpoint: &meshkitutils.Endpoint{
				Internal: &meshkitutils.HostPort{Address: "10.0.0.1", Port: 9081},
				External: nil,
			},
			restConfigHost:  "https://192.168.49.2:8443",
			reachable:       map[string]bool{},
			wantErr:         true,
			wantErrContains: []string{"internal 10.0.0.1:9081", "no external endpoint is available"},
		},
		{
			name: "internal unreachable and populated external endpoint and restConfigHost unreachable",
			endpoint: &meshkitutils.Endpoint{
				Internal: &meshkitutils.HostPort{Address: "10.0.0.1", Port: 9081},
				External: &meshkitutils.HostPort{Address: "203.0.113.10", Port: 9081},
			},
			restConfigHost:     "https://192.168.49.2:8443",
			reachable:          map[string]bool{},
			wantErr:            true,
			wantErrContains:    []string{"internal 10.0.0.1:9081", "external 203.0.113.10:9081", "API host 192.168.49.2:9081"},
			wantErrNotContains: []string{"no external endpoint is available"},
		},
		{
			name: "internal unreachable and no external endpoint available",
			endpoint: &meshkitutils.Endpoint{
				Internal: &meshkitutils.HostPort{Address: "10.0.0.1", Port: 9081},
				External: &meshkitutils.HostPort{},
			},
			restConfigHost:  "https://192.168.49.2:8443",
			reachable:       map[string]bool{},
			wantErr:         true,
			wantErrContains: []string{"internal 10.0.0.1:9081", "no external endpoint is available"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var attempted []string
			tcpCheck = func(addr string) bool {
				attempted = append(attempted, addr)
				return tt.reachable[addr]
			}

			got, err := resolveMesheryEndpoint(tt.endpoint, tt.restConfigHost)
			if len(tt.wantAttempted) > 0 {
				assert.Equal(t, tt.wantAttempted, attempted)
			}
			if tt.wantErr {
				assert.Error(t, err)
				assert.Equal(t, ErrMesheryEndpointUnreachableCode, meshkiterrors.GetCode(err))
				assert.ErrorContains(t, err, "mesheryctl system dashboard --port-forward")
				assert.Contains(t, meshkiterrors.GetRemedy(err), "mesheryctl system dashboard --port-forward")
				assert.NotEmpty(t, meshkiterrors.GetCause(err))
				for _, substr := range tt.wantErrContains {
					assert.ErrorContains(t, err, substr)
				}
				for _, substr := range tt.wantErrNotContains {
					assert.NotContains(t, err.Error(), substr)
				}
				assert.Empty(t, got)
			} else {
				assert.NoError(t, err)
				assert.Equal(t, tt.wantURL, got)
			}
		})
	}
}
