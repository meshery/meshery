package system

import (
	"os"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkitutils "github.com/meshery/meshkit/utils"
)

// TestResolveDockerEndpointReturnsDialableHost verifies that the endpoint
// system start waits on is a host and port TcpCheck can dial, not a URL with a
// scheme, which no TCP dial can reach.
func TestResolveDockerEndpointReturnsDialableHost(t *testing.T) {
	tests := []struct {
		name         string
		endpoint     string
		silent       bool
		answer       string
		wantAddress  string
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
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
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
			endpoint, err := resolveDockerEndpoint(mctlCfg, currCtx, host, port)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if endpoint.Address != tt.wantAddress || endpoint.Port != 9081 {
				t.Errorf("expected endpoint %s:9081, got %s:%d", tt.wantAddress, endpoint.Address, endpoint.Port)
			}
			if !meshkitutils.TcpCheck(&endpoint, &meshkitutils.MockOptions{DesiredEndpoint: tt.wantAddress + ":9081"}) {
				t.Errorf("expected TcpCheck to dial %s:9081, got %s:%d", tt.wantAddress, endpoint.Address, endpoint.Port)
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
