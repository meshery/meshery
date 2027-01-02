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

package utils

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/meshery/meshkit/errors"
)

func TestIsLoopbackURL(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want bool
	}{
		{name: "localhost", raw: "http://localhost:9081", want: true},
		{name: "localhost trailing dot", raw: "http://localhost.:9081", want: true},
		{name: "localhost uppercase", raw: "HTTP://LOCALHOST:9081", want: true},
		{name: "ipv4 loopback", raw: "http://127.0.0.1:9081", want: true},
		{name: "ipv4 loopback range", raw: "http://127.0.0.2:9081", want: true},
		{name: "ipv6 loopback", raw: "http://[::1]:9081", want: true},
		{name: "https localhost", raw: "https://localhost:9081", want: true},
		{name: "remote host", raw: "http://meshery.example.com:9081", want: false},
		{name: "private address", raw: "http://10.0.0.5:9081", want: false},
		{name: "public address", raw: "http://203.0.113.10:9081", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u, err := url.Parse(tt.raw)
			if err != nil {
				t.Fatal(err)
			}
			if got := isLoopbackURL(u); got != tt.want {
				t.Errorf("isLoopbackURL(%q) = %v, want %v", tt.raw, got, tt.want)
			}
		})
	}
	if isLoopbackURL(nil) {
		t.Error("isLoopbackURL(nil) = true, want false")
	}
}

func TestPlaintextHTTPWarning(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		wantMsg bool
	}{
		{name: "non-loopback http", raw: "http://meshery.example.com:9081/api", wantMsg: true},
		{name: "private http", raw: "http://10.0.0.5:9081/api", wantMsg: true},
		{name: "loopback http", raw: "http://127.0.0.1:9081/api", wantMsg: false},
		{name: "localhost http", raw: "http://localhost:9081/api", wantMsg: false},
		{name: "https", raw: "https://meshery.example.com:9081/api", wantMsg: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u, err := url.Parse(tt.raw)
			if err != nil {
				t.Fatal(err)
			}
			got := plaintextHTTPWarning(u)
			if (got != "") != tt.wantMsg {
				t.Errorf("plaintextHTTPWarning(%q) = %q, wantMsg=%v", tt.raw, got, tt.wantMsg)
			}
			if tt.wantMsg {
				if !strings.Contains(got, "plaintext http://") || !strings.Contains(got, u.Host) {
					t.Errorf("warning %q must name plaintext http and host %q", got, u.Host)
				}
			}
		})
	}
	if got := plaintextHTTPWarning(nil); got != "" {
		t.Errorf("plaintextHTTPWarning(nil) = %q, want empty", got)
	}
}

func TestRefuseHTTPSDowngrade(t *testing.T) {
	req := func(raw string) *http.Request {
		t.Helper()
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		return &http.Request{URL: u}
	}

	tests := []struct {
		name    string
		via     []*http.Request
		next    *http.Request
		wantErr bool
	}{
		{
			name:    "https to http",
			via:     []*http.Request{req("https://meshery.example.com/api")},
			next:    req("http://meshery.example.com/api"),
			wantErr: true,
		},
		{
			name:    "https to https",
			via:     []*http.Request{req("https://meshery.example.com/api")},
			next:    req("https://meshery.example.com/api/next"),
			wantErr: false,
		},
		{
			name:    "http to http",
			via:     []*http.Request{req("http://meshery.example.com/api")},
			next:    req("http://meshery.example.com/api/next"),
			wantErr: false,
		},
		{
			name: "downgrade after an earlier http hop is still refused",
			via: []*http.Request{
				req("http://meshery.example.com/api"),
				req("https://meshery.example.com/api"),
			},
			next:    req("http://meshery.example.com/api/next"),
			wantErr: true,
		},
		{
			name:    "no previous hop",
			next:    req("http://meshery.example.com/api"),
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := refuseHTTPSDowngrade(tt.next, tt.via)
			if tt.wantErr && err == nil {
				t.Fatal("refuseHTTPSDowngrade() = nil, want error")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("refuseHTTPSDowngrade() error = %v, want nil", err)
			}
		})
	}
}

func TestNewRequestWarnsForNonLoopbackHTTP(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	tokenPath := filepath.Join(t.TempDir(), "auth.json")
	if err := os.WriteFile(tokenPath, []byte(`{"token":"secret","meshery-provider":"Meshery"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	previousTokenFlag := TokenFlag
	TokenFlag = tokenPath
	t.Cleanup(func() { TokenFlag = previousTokenFlag })

	tests := []struct {
		name     string
		raw      string
		wantWarn bool
	}{
		{name: "non-loopback http warns", raw: "http://meshery.example.com:9081/api/registry/relationships/evaluate", wantWarn: true},
		{name: "loopback http is silent", raw: "http://127.0.0.1:9081/api/registry/relationships/evaluate", wantWarn: false},
		{name: "https is silent", raw: "https://meshery.example.com:9081/api/registry/relationships/evaluate", wantWarn: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stderr bytes.Buffer
			read, write, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			origStderr := os.Stderr
			os.Stderr = write
			_, err = NewRequest(http.MethodPost, tt.raw, strings.NewReader(`{"name":"design"}`))
			os.Stderr = origStderr
			_ = write.Close()
			_, _ = io.Copy(&stderr, read)
			_ = read.Close()
			if err != nil {
				t.Fatalf("NewRequest: %v", err)
			}
			got := stderr.String()
			if tt.wantWarn && !strings.Contains(got, "plaintext http://") {
				t.Errorf("stderr = %q, want plaintext warning", got)
			}
			if !tt.wantWarn && strings.Contains(got, "plaintext http://") {
				t.Errorf("stderr = %q, want no plaintext warning", got)
			}
		})
	}
}

func TestMakeRequestAllowsHTTPSRedirect(t *testing.T) {
	_ = SetupMeshkitLoggerTesting(t, false)

	tlsServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/start" {
			http.Redirect(w, r, "/target", http.StatusTemporaryRedirect)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"ok":true}`)
	}))
	t.Cleanup(tlsServer.Close)

	previousTransport := http.DefaultTransport
	http.DefaultTransport = tlsServer.Client().Transport
	t.Cleanup(func() { http.DefaultTransport = previousTransport })

	req, err := http.NewRequest(http.MethodGet, tlsServer.URL+"/start", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := MakeRequest(req)
	if err != nil {
		t.Fatalf("MakeRequest: %v", err)
	}
	SafeClose(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}
}

func TestMakeRequestRefusesHTTPSDowngradeRedirect(t *testing.T) {
	_ = SetupMeshkitLoggerTesting(t, false)

	var plainHits atomic.Int32
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		plainHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"ok":true}`)
	}))
	t.Cleanup(plain.Close)

	tlsServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, plain.URL+"/api/items/1", http.StatusTemporaryRedirect)
	}))
	t.Cleanup(tlsServer.Close)

	previousTransport := http.DefaultTransport
	http.DefaultTransport = tlsServer.Client().Transport
	t.Cleanup(func() { http.DefaultTransport = previousTransport })

	req, err := http.NewRequest(http.MethodGet, tlsServer.URL+"/api/items/1", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := MakeRequest(req)
	if resp != nil {
		SafeClose(resp.Body)
		t.Errorf("got response %d, want nil", resp.StatusCode)
	}
	if err == nil {
		t.Fatal("err = nil, want redirect downgrade refusal")
	}
	if got := errors.GetCode(err); got != ErrHTTPSDowngradeRedirectCode {
		t.Errorf("error code = %q (err: %v), want %q", got, err, ErrHTTPSDowngradeRedirectCode)
	}
	if !strings.Contains(err.Error(), "redirect downgrade") {
		t.Errorf("err = %v, want redirect downgrade refusal", err)
	}
	if got := plainHits.Load(); got != 0 {
		t.Errorf("plaintext target received %d request(s), want 0", got)
	}
}

// rewriteHostTransport sends requests for any host to the given local address,
// so a test can exercise a redirect to a non-loopback hostname without network.
type rewriteHostTransport struct {
	base http.RoundTripper
	host string
}

func (t *rewriteHostTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.URL.Host = t.host
	clone.Host = t.host
	return t.base.RoundTrip(clone)
}

func TestMakeRequestWarnsOnRedirectToNonLoopbackHTTP(t *testing.T) {
	_ = SetupMeshkitLoggerTesting(t, false)
	previousTransport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previousTransport })

	for _, status := range []int{http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		t.Run(fmt.Sprintf("%d", status), func(t *testing.T) {
			var targetHits atomic.Int32
			bodies := make(chan string, 1)
			var server *httptest.Server
			server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/start" {
					u, err := url.Parse(server.URL)
					if err != nil {
						t.Errorf("parse test server URL: %v", err)
						w.WriteHeader(http.StatusInternalServerError)
						return
					}
					http.Redirect(w, r, "http://meshery.example.com:"+u.Port()+"/target", status)
					return
				}
				targetHits.Add(1)
				body, _ := io.ReadAll(r.Body)
				bodies <- string(body)
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprint(w, `{"ok":true}`)
			}))
			t.Cleanup(server.Close)

			serverURL, err := url.Parse(server.URL)
			if err != nil {
				t.Fatal(err)
			}
			http.DefaultTransport = &rewriteHostTransport{base: previousTransport, host: serverURL.Host}

			req, err := http.NewRequest(http.MethodPost, server.URL+"/start", strings.NewReader(`{"design":"secret"}`))
			if err != nil {
				t.Fatal(err)
			}

			var stderr bytes.Buffer
			read, write, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			origStderr := os.Stderr
			os.Stderr = write
			resp, err := MakeRequest(req)
			os.Stderr = origStderr
			_ = write.Close()
			_, _ = io.Copy(&stderr, read)
			_ = read.Close()

			if err != nil {
				t.Fatalf("MakeRequest: %v", err)
			}
			SafeClose(resp.Body)
			if resp.StatusCode != http.StatusOK {
				t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusOK)
			}
			if got := targetHits.Load(); got != 1 {
				t.Fatalf("redirect target received %d request(s), want 1", got)
			}
			if got := <-bodies; got != `{"design":"secret"}` {
				t.Errorf("redirect target body = %q, want the original request body", got)
			}
			warning := stderr.String()
			if !strings.Contains(warning, "plaintext http://") || !strings.Contains(warning, "meshery.example.com") {
				t.Errorf("stderr = %q, want plaintext warning naming meshery.example.com", warning)
			}
		})
	}
}

func TestMakeRequestDoesNotWarnOnLoopbackRedirect(t *testing.T) {
	_ = SetupMeshkitLoggerTesting(t, false)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/start" {
			http.Redirect(w, r, "/target", http.StatusTemporaryRedirect)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"ok":true}`)
	}))
	t.Cleanup(server.Close)

	req, err := http.NewRequest(http.MethodGet, server.URL+"/start", nil)
	if err != nil {
		t.Fatal(err)
	}

	var stderr bytes.Buffer
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	origStderr := os.Stderr
	os.Stderr = write
	resp, err := MakeRequest(req)
	os.Stderr = origStderr
	_ = write.Close()
	_, _ = io.Copy(&stderr, read)
	_ = read.Close()

	if err != nil {
		t.Fatalf("MakeRequest: %v", err)
	}
	SafeClose(resp.Body)
	if got := stderr.String(); strings.Contains(got, "plaintext http://") {
		t.Errorf("stderr = %q, want no plaintext warning for loopback redirect", got)
	}
}
