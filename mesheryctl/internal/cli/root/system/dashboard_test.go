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

func TestResolveMesheryEndpoint(t *testing.T) {
	origTCPCheck := tcpCheck
	t.Cleanup(func() { tcpCheck = origTCPCheck })

	tests := []struct {
		name           string
		endpoint       *meshkitutils.Endpoint
		restConfigHost string
		reachable      map[string]bool
		wantURL        string
		wantErr        bool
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
			name: "internal and external unreachable, restConfigHost fallback reachable",
			endpoint: &meshkitutils.Endpoint{
				Internal: &meshkitutils.HostPort{Address: "10.0.0.1", Port: 9081},
				External: &meshkitutils.HostPort{Address: "", Port: 30081},
			},
			restConfigHost: "https://192.168.49.2:8443",
			reachable:      map[string]bool{"192.168.49.2:30081": true},
			wantURL:        "http://192.168.49.2:30081",
		},
		{
			name: "internal unreachable and external endpoint is nil",
			endpoint: &meshkitutils.Endpoint{
				Internal: &meshkitutils.HostPort{Address: "10.0.0.1", Port: 9081},
				External: nil,
			},
			restConfigHost: "https://192.168.49.2:8443",
			reachable:      map[string]bool{},
			wantErr:        true,
		},
		{
			name: "internal unreachable and populated external endpoint and restConfigHost unreachable",
			endpoint: &meshkitutils.Endpoint{
				Internal: &meshkitutils.HostPort{Address: "10.0.0.1", Port: 9081},
				External: &meshkitutils.HostPort{Address: "203.0.113.10", Port: 9081},
			},
			restConfigHost: "https://192.168.49.2:8443",
			reachable:      map[string]bool{},
			wantErr:        true,
		},
		{
			name: "internal unreachable and no external endpoint available",
			endpoint: &meshkitutils.Endpoint{
				Internal: &meshkitutils.HostPort{Address: "10.0.0.1", Port: 9081},
				External: &meshkitutils.HostPort{},
			},
			restConfigHost: "https://192.168.49.2:8443",
			reachable:      map[string]bool{},
			wantErr:        true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tcpCheck = func(hp *meshkitutils.HostPort, _ *meshkitutils.MockOptions) bool {
				return tt.reachable[fmt.Sprintf("%s:%d", hp.Address, hp.Port)]
			}

			got, err := resolveMesheryEndpoint(tt.endpoint, tt.restConfigHost)
			if tt.wantErr {
				assert.Error(t, err)
				assert.ErrorContains(t, err, "mesheryctl system dashboard --port-forward")
				assert.ErrorContains(t, err, fmt.Sprintf("%s:%d", tt.endpoint.Internal.Address, tt.endpoint.Internal.Port))
				assert.Empty(t, got)
			} else {
				assert.NoError(t, err)
				assert.Equal(t, tt.wantURL, got)
			}
		})
	}
}
