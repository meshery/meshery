package system

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkitutils "github.com/meshery/meshkit/utils"
	"github.com/stretchr/testify/assert"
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

func TestResolveDashboardEndpoint(t *testing.T) {
	tests := []struct {
		name     string
		restHost string
		fallback string
		endpoint *meshkitutils.Endpoint
		tcpCheck func(*meshkitutils.HostPort) bool
		want     string
	}{
		{
			name:     "nil endpoint returns fallback without panicking",
			restHost: "https://127.0.0.1:6443",
			fallback: "http://localhost:9081",
			endpoint: nil,
			tcpCheck: func(*meshkitutils.HostPort) bool { return false },
			want:     "http://localhost:9081",
		},
		{
			name:     "reachable internal endpoint is preferred",
			restHost: "https://127.0.0.1:6443",
			fallback: "http://localhost:9081",
			endpoint: &meshkitutils.Endpoint{
				Internal: &meshkitutils.HostPort{Address: "10.96.0.10", Port: 9081},
				External: &meshkitutils.HostPort{Address: "203.0.113.5", Port: 30001},
			},
			tcpCheck: func(hp *meshkitutils.HostPort) bool {
				return hp.Address == "10.96.0.10"
			},
			want: "http://10.96.0.10:9081",
		},
		{
			name:     "unreachable internal with nil external does not panic",
			restHost: "https://127.0.0.1:6443",
			fallback: "http://localhost:9081",
			endpoint: &meshkitutils.Endpoint{
				Internal: &meshkitutils.HostPort{Address: "10.96.0.10", Port: 9081},
				External: nil,
			},
			tcpCheck: func(*meshkitutils.HostPort) bool { return false },
			want:     "http://10.96.0.10:9081",
		},
		{
			name:     "nil internal uses reachable external endpoint",
			restHost: "https://127.0.0.1:6443",
			fallback: "http://localhost:9081",
			endpoint: &meshkitutils.Endpoint{
				Internal: nil,
				External: &meshkitutils.HostPort{Address: "203.0.113.5", Port: 30001},
			},
			tcpCheck: func(hp *meshkitutils.HostPort) bool {
				return hp.Address == "203.0.113.5"
			},
			want: "http://203.0.113.5:30001",
		},
		{
			name:     "falls back to RestConfig hostname on external port when external address is unreachable",
			restHost: "https://192.168.49.2:8443",
			fallback: "http://localhost:9081",
			endpoint: &meshkitutils.Endpoint{
				Internal: &meshkitutils.HostPort{Address: "10.96.0.10", Port: 9081},
				External: &meshkitutils.HostPort{Address: "10.0.0.5", Port: 30001},
			},
			tcpCheck: func(hp *meshkitutils.HostPort) bool {
				return hp.Address == "192.168.49.2" && hp.Port == 30001
			},
			want: "http://192.168.49.2:30001",
		},
		{
			name:     "malformed RestConfig host does not panic when external is unreachable",
			restHost: "://bad-url",
			fallback: "http://localhost:9081",
			endpoint: &meshkitutils.Endpoint{
				Internal: &meshkitutils.HostPort{Address: "10.96.0.10", Port: 9081},
				External: &meshkitutils.HostPort{Address: "10.0.0.5", Port: 30001},
			},
			tcpCheck: func(*meshkitutils.HostPort) bool { return false },
			want:     "http://10.0.0.5:30001",
		},
		{
			name:     "unreachable internal with nil external preserves reachable fallback",
			restHost: "https://127.0.0.1:6443",
			fallback: "http://localhost:9081",
			endpoint: &meshkitutils.Endpoint{
				Internal: &meshkitutils.HostPort{Address: "10.96.0.10", Port: 9081},
				External: nil,
			},
			tcpCheck: func(hp *meshkitutils.HostPort) bool {
				return hp.Address == "localhost" && hp.Port == 9081
			},
			want: "http://localhost:9081",
		},
		{
			name:     "fallback with default HTTP port probes port 80",
			restHost: "https://127.0.0.1:6443",
			fallback: "http://meshery.example.com",
			endpoint: &meshkitutils.Endpoint{
				Internal: &meshkitutils.HostPort{Address: "10.96.0.10", Port: 9081},
				External: nil,
			},
			tcpCheck: func(hp *meshkitutils.HostPort) bool {
				return hp.Address == "meshery.example.com" && hp.Port == 80
			},
			want: "http://meshery.example.com",
		},
		{
			name:     "fallback with default HTTPS port probes port 443",
			restHost: "https://127.0.0.1:6443",
			fallback: "https://meshery.example.com",
			endpoint: &meshkitutils.Endpoint{
				Internal: &meshkitutils.HostPort{Address: "10.96.0.10", Port: 9081},
				External: nil,
			},
			tcpCheck: func(hp *meshkitutils.HostPort) bool {
				return hp.Address == "meshery.example.com" && hp.Port == 443
			},
			want: "https://meshery.example.com",
		},
		{
			name:     "bracketed IPv6 fallback brackets host for TcpCheck",
			restHost: "https://127.0.0.1:6443",
			fallback: "http://[::1]:9081",
			endpoint: &meshkitutils.Endpoint{
				Internal: &meshkitutils.HostPort{Address: "10.96.0.10", Port: 9081},
				External: nil,
			},
			tcpCheck: func(hp *meshkitutils.HostPort) bool {
				return hp.Address == "[::1]" && hp.Port == 9081
			},
			want: "http://[::1]:9081",
		},
		{
			name:     "scoped IPv6 RestConfig host percent-encodes zone delimiter in resolved URL",
			restHost: "https://[fe80::1%25eth0]:6443",
			fallback: "http://localhost:9081",
			endpoint: &meshkitutils.Endpoint{
				Internal: &meshkitutils.HostPort{Address: "10.96.0.10", Port: 9081},
				External: &meshkitutils.HostPort{Address: "10.0.0.5", Port: 30001},
			},
			tcpCheck: func(hp *meshkitutils.HostPort) bool {
				return hp.Address == "[fe80::1%eth0]" && hp.Port == 30001
			},
			want: "http://[fe80::1%25eth0]:30001",
		},
		{
			name:     "scoped IPv6 RestConfig host with zone starting with 25 keeps full encoding",
			restHost: "https://[fe80::1%2525eth0]:6443",
			fallback: "http://localhost:9081",
			endpoint: &meshkitutils.Endpoint{
				Internal: &meshkitutils.HostPort{Address: "10.96.0.10", Port: 9081},
				External: &meshkitutils.HostPort{Address: "10.0.0.5", Port: 30001},
			},
			tcpCheck: func(hp *meshkitutils.HostPort) bool {
				return hp.Address == "[fe80::1%25eth0]" && hp.Port == 30001
			},
			want: "http://[fe80::1%2525eth0]:30001",
		},
		{
			name:     "both endpoints nil returns fallback cleanly",
			restHost: "",
			fallback: "http://localhost:9081",
			endpoint: &meshkitutils.Endpoint{},
			tcpCheck: func(*meshkitutils.HostPort) bool { return false },
			want:     "http://localhost:9081",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := resolveDashboardEndpoint(tt.restHost, tt.fallback, tt.endpoint, tt.tcpCheck)
			assert.Equal(t, tt.want, got)
		})
	}
}
