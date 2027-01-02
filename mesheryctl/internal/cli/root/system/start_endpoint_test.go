package system

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
)

// TestResolveDockerEndpointKeepsDialableHost verifies that the context endpoint
// system start waits on names the expected host and port, and that only a local
// or confirmed endpoint is rewritten to localhost.
func TestResolveDockerEndpointKeepsDialableHost(t *testing.T) {
	tests := []struct {
		name         string
		endpoint     string
		silent       bool
		answer       string
		wantAddress  string
		wantPort     int32 // 0 means 9081
		wantEndpoint string
	}{
		{
			name:         "localhost endpoint",
			endpoint:     "http://localhost:9081",
			silent:       true,
			wantAddress:  "localhost",
			wantEndpoint: "http://localhost:9081",
		},
		{
			name:         "remote endpoint kept when the change to localhost is declined",
			endpoint:     "http://meshery.example.com:9081",
			answer:       "n\n",
			wantAddress:  "meshery.example.com",
			wantEndpoint: "http://meshery.example.com:9081",
		},
		{
			name:         "remote endpoint stored without a scheme",
			endpoint:     "meshery.example.com:9081",
			answer:       "n\n",
			wantAddress:  "meshery.example.com",
			wantEndpoint: "meshery.example.com:9081",
		},
		{
			// A scheme-less endpoint is saved back with http:// added, so even a
			// localhost one asks first; declining keeps the stored endpoint.
			name:         "scheme-less localhost endpoint still asks before it is rewritten",
			endpoint:     "localhost:9081",
			answer:       "n\n",
			wantAddress:  "localhost",
			wantEndpoint: "localhost:9081",
		},
		{
			// Only localhost and *.localhost are local; a hostname that merely ends
			// in "localhost" must still ask before it is rewritten.
			name:         "a hostname that only ends in localhost still asks",
			endpoint:     "http://notlocalhost:9081",
			answer:       "n\n",
			wantAddress:  "notlocalhost",
			wantEndpoint: "http://notlocalhost:9081",
		},
		{
			// If this were wrongly treated as needing a prompt, the declining answer
			// would keep the stored endpoint and the case would fail.
			name:         "a .localhost subdomain is local and is rewritten without asking",
			endpoint:     "http://app.localhost:9081",
			answer:       "n\n",
			wantAddress:  "localhost",
			wantEndpoint: "http://localhost:9081",
		},
		{
			// A loopback IP is as local as localhost, so it is rewritten without
			// asking. If it were wrongly prompted, the declining answer would keep the
			// stored endpoint and the case would fail.
			name:         "an ipv4 loopback endpoint is local and is rewritten without asking",
			endpoint:     "http://127.0.0.1:9081",
			answer:       "n\n",
			wantAddress:  "localhost",
			wantEndpoint: "http://localhost:9081",
		},
		{
			name:         "an ipv6 loopback endpoint is local and is rewritten without asking",
			endpoint:     "http://[::1]:9081",
			answer:       "n\n",
			wantAddress:  "localhost",
			wantEndpoint: "http://localhost:9081",
		},
		{
			// Scheme-less endpoints are saved back with http:// added, so even a
			// loopback one still asks first.
			name:         "a scheme-less loopback endpoint still asks before it is rewritten",
			endpoint:     "127.0.0.1:9081",
			answer:       "n\n",
			wantAddress:  "127.0.0.1",
			wantEndpoint: "127.0.0.1:9081",
		},
		{
			name:         "ipv6 endpoint with a port is dialable",
			endpoint:     "http://[2001:db8::1]:9081",
			answer:       "n\n",
			wantAddress:  "2001:db8::1",
			wantEndpoint: "http://[2001:db8::1]:9081",
		},
		{
			name:         "ipv6 endpoint with no port uses the scheme default and is dialable",
			endpoint:     "http://[2001:db8::1]",
			answer:       "n\n",
			wantAddress:  "2001:db8::1",
			wantPort:     80,
			wantEndpoint: "http://[2001:db8::1]",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wantPort := tt.wantPort
			if wantPort == 0 {
				wantPort = 9081
			}
			setupContextTestEnv(t)
			t.Cleanup(BreakupFunc)
			prevSilent := utils.SilentFlag
			utils.SilentFlag = tt.silent
			t.Cleanup(func() { utils.SilentFlag = prevSilent })

			if tt.answer != "" {
				r, w, err := os.Pipe()
				if err != nil {
					t.Fatal(err)
				}
				_, _ = w.WriteString(tt.answer)
				_ = w.Close()
				stdin := os.Stdin
				os.Stdin = r
				t.Cleanup(func() {
					os.Stdin = stdin
					_ = r.Close()
				})
			}

			currCtx, err := mctlCfg.GetCurrentContext()
			if err != nil {
				t.Fatal(err)
			}
			currCtx.SetEndpoint(tt.endpoint)

			host, port, err := endpointHostPort(tt.endpoint)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if err := resolveDockerEndpoint(mctlCfg, currCtx, host, port); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			gotHost, gotPort, err := endpointHostPort(currCtx.GetEndpoint())
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			wantDial := net.JoinHostPort(tt.wantAddress, strconv.Itoa(int(wantPort)))
			if gotDial := net.JoinHostPort(gotHost, gotPort); gotDial != wantDial {
				t.Errorf("expected to wait on %s, got %s", wantDial, gotDial)
			}
			if got := currCtx.GetEndpoint(); got != tt.wantEndpoint {
				t.Errorf("expected the context endpoint %s, got %s", tt.wantEndpoint, got)
			}
		})
	}
}

// TestEndpointHostPort checks the host and port read from a context endpoint.
// Oracle: URL syntax (RFC 3986) for the host and port, and the standard default
// ports of the http (80) and https (443) schemes when none is given.
func TestEndpointHostPort(t *testing.T) {
	tests := []struct {
		name     string
		endpoint string
		host     string
		port     string
		wantErr  bool
	}{
		{name: "scheme, host and port", endpoint: "http://localhost:9081", host: "localhost", port: "9081"},
		{name: "https with a port", endpoint: "https://meshery.example.com:8443", host: "meshery.example.com", port: "8443"},
		{name: "no scheme, with a port", endpoint: "meshery.example.com:9081", host: "meshery.example.com", port: "9081"},
		{name: "http with no port uses 80", endpoint: "http://localhost", host: "localhost", port: "80"},
		{name: "https with no port uses 443", endpoint: "https://meshery.example.com", host: "meshery.example.com", port: "443"},
		{name: "path after the port is not part of the port", endpoint: "http://localhost:9081/ui", host: "localhost", port: "9081"},
		{name: "path with no port", endpoint: "http://localhost/ui", host: "localhost", port: "80"},
		{name: "ipv6 host with a port", endpoint: "http://[::1]:9081", host: "::1", port: "9081"},
		{name: "empty endpoint is rejected", endpoint: "", wantErr: true},
		{name: "the lowest valid port is accepted", endpoint: "http://localhost:1", host: "localhost", port: "1"},
		{name: "the highest valid port is accepted", endpoint: "http://localhost:65535", host: "localhost", port: "65535"},
		{name: "port 0 is rejected", endpoint: "http://localhost:0", wantErr: true},
		{name: "port 65536 is rejected", endpoint: "http://localhost:65536", wantErr: true},
		{name: "a five digit port above the range is rejected", endpoint: "http://localhost:99999", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			host, port, err := endpointHostPort(tt.endpoint)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected an error for %q, got host %q port %q", tt.endpoint, host, port)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if host != tt.host || port != tt.port {
				t.Errorf("endpointHostPort(%q) = (%q, %q), want (%q, %q)", tt.endpoint, host, port, tt.host, tt.port)
			}
		})
	}
}

// TestIsMesheryReady checks that only an HTTP answer from Meshery counts as
// ready. Docker accepts connections on a published port before the server
// listens on it, so an open port alone must not.
func TestIsMesheryReady(t *testing.T) {
	serve := func(t *testing.T, path string, status int) string {
		t.Helper()
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != path {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			w.WriteHeader(status)
		}))
		t.Cleanup(server.Close)
		return server.URL
	}

	statuses := []struct {
		name   string
		status int
		want   bool
	}{
		{"ready", http.StatusOK, true},
		{"proxy that requires a login", http.StatusUnauthorized, false},
		{"proxy that refuses access", http.StatusForbidden, false},
		{"unrelated service without the route", http.StatusNotFound, false},
		{"server not ready yet", http.StatusServiceUnavailable, false},
		{"proxy without a server behind it", http.StatusBadGateway, false},
	}
	for _, tt := range statuses {
		t.Run(tt.name, func(t *testing.T) {
			if got := isMesheryReady(context.Background(), serve(t, "/healthz/ready", tt.status)); got != tt.want {
				t.Errorf("isMesheryReady() = %t for status %d, want %t", got, tt.status, tt.want)
			}
		})
	}

	t.Run("endpoint stored without a scheme", func(t *testing.T) {
		endpoint := strings.TrimPrefix(serve(t, "/healthz/ready", http.StatusOK), "http://")
		if !isMesheryReady(context.Background(), endpoint) {
			t.Errorf("expected %s to be ready", endpoint)
		}
	})

	t.Run("endpoint with a path", func(t *testing.T) {
		if !isMesheryReady(context.Background(), serve(t, "/meshery/healthz/ready", http.StatusOK)+"/meshery") {
			t.Error("expected the path of the endpoint to be kept")
		}
	})

	t.Run("endpoint with a trailing slash", func(t *testing.T) {
		for _, suffix := range []string{"/", "/meshery/"} {
			path := strings.TrimSuffix(suffix, "/") + "/healthz/ready"
			if !isMesheryReady(context.Background(), serve(t, path, http.StatusOK)+suffix) {
				t.Errorf("expected an endpoint ending in %s to request %s", suffix, path)
			}
		}
	})

	t.Run("release without the health endpoint", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/provider" {
				http.Redirect(w, r, "/provider", http.StatusFound)
			}
		}))
		t.Cleanup(server.Close)
		if !isMesheryReady(context.Background(), server.URL) {
			t.Error("expected the redirect to the provider page to count as ready")
		}
	})

	t.Run("open port that does not answer", func(t *testing.T) {
		if isMesheryReady(context.Background(), unansweredEndpoint(t)) {
			t.Error("expected an open port without an HTTP answer not to be ready")
		}
	})

	t.Run("closed port", func(t *testing.T) {
		server := httptest.NewServer(http.NotFoundHandler())
		server.Close()
		if isMesheryReady(context.Background(), server.URL) {
			t.Error("expected a closed port not to be ready")
		}
	})
}

// unansweredEndpoint returns an endpoint that accepts connections and closes
// them without an answer, as Docker does for a published port while nothing
// listens on it in the container.
func unansweredEndpoint(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	return "http://" + listener.Addr().String()
}
