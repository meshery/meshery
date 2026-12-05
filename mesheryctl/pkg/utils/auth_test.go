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
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshkit/errors"
	"github.com/spf13/viper"
)

// testcases for auth.go
func TestAuth(t *testing.T) {
	handler := func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintln(w, "A simple server only for testing")
	}

	server := httptest.NewServer(http.HandlerFunc(handler))
	defer server.Close()

	req, err := http.NewRequest("GET", server.URL, nil)
	if err != nil {
		panic(err)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		panic(err)
	}
	defer func() { _ = resp.Body.Close() }()

	// testcases for GetTokenLocation(token config.Token) (string, error)
	t.Run("GetTokenLocation", func(t *testing.T) {
		token := config.Token{
			Name:     "test",
			Location: "test",
		}
		_, err := GetTokenLocation(token)
		if err != nil {
			t.Fatal(err)
		}
	})

	t.Run("MakeRequest", func(t *testing.T) {
		_, err := MakeRequest(req)
		if err != nil {
			t.Fatal(err)
		}
	})
	//@Aisuko Need a token file to do other testings
}

func TestProviderUnmarshalJSON(t *testing.T) {
	t.Run("Given canonical camelCase provider fields, When unmarshaled, Then it populates Provider correctly", func(t *testing.T) {
		payload := []byte(`{"providerUrl":"https://cloud.meshery.io","providerName":"Meshery"}`)
		provider := Provider{}

		if err := json.Unmarshal(payload, &provider); err != nil {
			t.Fatalf("failed to unmarshal provider payload: %v", err)
		}

		if provider.ProviderName != "Meshery" {
			t.Fatalf("expected provider name Meshery, got %q", provider.ProviderName)
		}
		if provider.ProviderURL != "https://cloud.meshery.io" {
			t.Fatalf("expected provider URL https://cloud.meshery.io, got %q", provider.ProviderURL)
		}
	})

	t.Run("Given legacy snake_case provider fields, When unmarshaled, Then it populates Provider correctly", func(t *testing.T) {
		payload := []byte(`{"provider_url":"https://cloud.meshery.io","provider_name":"Meshery"}`)
		provider := Provider{}

		if err := json.Unmarshal(payload, &provider); err != nil {
			t.Fatalf("failed to unmarshal provider payload: %v", err)
		}

		if provider.ProviderName != "Meshery" {
			t.Fatalf("expected provider name Meshery, got %q", provider.ProviderName)
		}
		if provider.ProviderURL != "https://cloud.meshery.io" {
			t.Fatalf("expected provider URL https://cloud.meshery.io, got %q", provider.ProviderURL)
		}
	})
}

func TestMakeRequest_Status302AndHTMLResponseHandling(t *testing.T) {
	_ = SetupMeshkitLoggerTesting(t, false)

	t.Run("MakeRequest returns ErrInvalidToken on 302 redirect and closes body", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusFound)
		}))
		defer server.Close()

		transport := &trackingTransport{base: http.DefaultTransport}
		previousTransport := http.DefaultTransport
		http.DefaultTransport = transport
		t.Cleanup(func() { http.DefaultTransport = previousTransport })

		req, err := http.NewRequest(http.MethodGet, server.URL, nil)
		if err != nil {
			t.Fatalf("unexpected error creating request: %v", err)
		}

		resp, err := MakeRequest(req)
		if resp != nil {
			t.Errorf("expected nil response on 302, got %v", resp)
		}
		if err == nil {
			t.Fatal("expected error on 302, got nil")
		}
		expectedErr := ErrInvalidToken()
		if errors.GetCode(err) != errors.GetCode(expectedErr) {
			t.Errorf("expected error code %s, got %s", errors.GetCode(expectedErr), errors.GetCode(err))
		}
		if transport.body == nil || !transport.body.closed {
			t.Fatal("expected response body to be closed on 302 redirect")
		}
	})

	t.Run("MakeRequest returns ErrUnauthenticated on HTML Content-Type and closes body", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprint(w, "<html><body>Login</body></html>")
		}))
		defer server.Close()

		transport := &trackingTransport{base: http.DefaultTransport}
		previousTransport := http.DefaultTransport
		http.DefaultTransport = transport
		t.Cleanup(func() { http.DefaultTransport = previousTransport })

		req, err := http.NewRequest(http.MethodGet, server.URL, nil)
		if err != nil {
			t.Fatalf("unexpected error creating request: %v", err)
		}

		resp, err := MakeRequest(req)
		if resp != nil {
			t.Errorf("expected nil response on HTML content, got %v", resp)
		}
		if err == nil {
			t.Fatal("expected error on HTML response, got nil")
		}
		expectedErr := ErrUnauthenticated()
		if errors.GetCode(err) != errors.GetCode(expectedErr) {
			t.Errorf("expected error code %s, got %s", errors.GetCode(expectedErr), errors.GetCode(err))
		}
		if transport.body == nil || !transport.body.closed {
			t.Fatal("expected response body to be closed on HTML content-type response")
		}
	})

	t.Run("MakeRequest returns ErrMesheryServerInternalError on HTML 500 response", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = fmt.Fprint(w, "<html><body>500 Internal Server Error</body></html>")
		}))
		defer server.Close()

		req, err := http.NewRequest(http.MethodGet, server.URL, nil)
		if err != nil {
			t.Fatalf("unexpected error creating request: %v", err)
		}

		resp, err := MakeRequest(req)
		if resp != nil {
			t.Errorf("expected nil response on 500, got %v", resp)
		}
		if err == nil {
			t.Fatal("expected error on 500, got nil")
		}
		if errors.GetCode(err) != ErrMesheryServerInternalErrorCode {
			t.Errorf("expected error code %s, got %s", ErrMesheryServerInternalErrorCode, errors.GetCode(err))
		}
	})
}

func newTestMctCfg(endpoint string) *config.MesheryCtlConfig {
	return &config.MesheryCtlConfig{
		CurrentContext: "test",
		Contexts:       map[string]config.Context{"test": {Endpoint: endpoint}},
	}
}

// a helper that builds a test MesheryCtlConfig with a configured token path.
func newTestMctCfgWithToken(endpoint, tokenPath string) *config.MesheryCtlConfig {
	return &config.MesheryCtlConfig{
		CurrentContext: "test",
		Contexts: map[string]config.Context{
			"test": {
				Endpoint: endpoint,
				Token:    "default",
			},
		},
		Tokens: []config.Token{
			{
				Name:     "default",
				Location: tokenPath,
			},
		},
	}
}
func TestTryExistingAuth_MissingContextToken(t *testing.T) {
	_ = SetupMeshkitLoggerTesting(t, false)

	mctCfg := newTestMctCfg("http://localhost:9081")

	data, valid, err := tryExistingAuth(
		mctCfg,
		Provider{ProviderName: "Meshery"},
		"cloud.meshery.io",
	)

	if err != nil {
		t.Fatalf("expected fallback without error, got: %v", err)
	}
	if valid {
		t.Fatal("expected no existing authentication to be reused")
	}
	if data != nil {
		t.Fatalf("expected nil token data, got: %s", data)
	}
}
func TestTryExistingAuth_MissingAuthFile(t *testing.T) {
	_ = SetupMeshkitLoggerTesting(t, false)

	mesheryDir := IsolateMesheryHome(t)
	tokenPath := filepath.Join(mesheryDir, "missing-auth.json")

	mctCfg := newTestMctCfgWithToken(
		"http://localhost:9081",
		tokenPath,
	)

	data, valid, err := tryExistingAuth(
		mctCfg,
		Provider{ProviderName: "Meshery"},
		"cloud.meshery.io",
	)

	if err != nil {
		t.Fatalf("expected fallback without error, got: %v", err)
	}
	if valid {
		t.Fatal("expected no existing authentication to be reused")
	}
	if data != nil {
		t.Fatalf("expected nil token data, got: %s", data)
	}
}
func TestTryExistingAuth_Non200Response(t *testing.T) {
	_ = SetupMeshkitLoggerTesting(t, false)

	statusCodes := []int{
		http.StatusUnauthorized,
		http.StatusForbidden,
		http.StatusFound,
		http.StatusInternalServerError,
		http.StatusServiceUnavailable,
		http.StatusBadGateway,
	}

	for _, status := range statusCodes {
		t.Run(fmt.Sprintf("HTTP_%d", status), func(t *testing.T) {
			mesheryDir := IsolateMesheryHome(t)
			tokenPath := filepath.Join(mesheryDir, "auth.json")

			tokenData := []byte(
				`{"token":"existing-token","meshery-provider":"Meshery"}`,
			)

			if err := os.WriteFile(tokenPath, tokenData, 0o600); err != nil {
				t.Fatal(err)
			}

			server := httptest.NewServer(http.HandlerFunc(
				func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path != "/api/token" {
						t.Errorf("unexpected request path: %s", r.URL.Path)
					}

					w.WriteHeader(status)
				},
			))
			defer server.Close()

			mctCfg := newTestMctCfgWithToken(server.URL, "auth.json")

			data, valid, err := tryExistingAuth(
				mctCfg,
				Provider{ProviderName: "Meshery"},
				"",
			)

			if err != nil {
				t.Fatalf("expected fallback without error, got: %v", err)
			}
			if valid {
				t.Fatal("expected existing authentication not to be reused")
			}
			if data != nil {
				t.Fatalf("expected nil token data, got: %s", data)
			}
		})
	}
}
func TestTryExistingAuth_NetworkFailure(t *testing.T) {
	_ = SetupMeshkitLoggerTesting(t, false)

	mesheryDir := IsolateMesheryHome(t)
	tokenPath := filepath.Join(mesheryDir, "auth.json")

	tokenData := []byte(
		`{"token":"existing-token","meshery-provider":"Meshery"}`,
	)

	if err := os.WriteFile(tokenPath, tokenData, 0o600); err != nil {
		t.Fatal(err)
	}

	server := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {},
	))
	server.Close()

	mctCfg := newTestMctCfgWithToken(server.URL, "auth.json")

	data, valid, err := tryExistingAuth(
		mctCfg,
		Provider{ProviderName: "Meshery"},
		"",
	)

	if err != nil {
		t.Fatalf("expected fallback without error, got: %v", err)
	}
	if valid {
		t.Fatal("expected existing authentication not to be reused")
	}
	if data != nil {
		t.Fatalf("expected nil token data, got: %s", data)
	}
}
func TestTryExistingAuth_InvalidTokenResponse(t *testing.T) {
	_ = SetupMeshkitLoggerTesting(t, false)

	responses := []struct {
		name string
		body string
	}{
		{
			name: "invalid JSON",
			body: `not-json`,
		},
		{
			name: "empty token",
			body: `{"meshery-provider":"Meshery","token":""}`,
		},
		{
			name: "missing token",
			body: `{"meshery-provider":"Meshery"}`,
		},
	}

	for _, tc := range responses {
		t.Run(tc.name, func(t *testing.T) {
			mesheryDir := IsolateMesheryHome(t)
			tokenPath := filepath.Join(mesheryDir, "auth.json")

			if err := os.WriteFile(
				tokenPath,
				[]byte(`{"token":"existing-token","meshery-provider":"Meshery"}`),
				0o600,
			); err != nil {
				t.Fatal(err)
			}

			server := httptest.NewServer(http.HandlerFunc(
				func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(http.StatusOK)
					_, _ = fmt.Fprint(w, tc.body)
				},
			))
			defer server.Close()

			mctCfg := newTestMctCfgWithToken(server.URL, "auth.json")

			data, valid, err := tryExistingAuth(
				mctCfg,
				Provider{ProviderName: "Meshery"},
				"",
			)

			if err != nil {
				t.Fatalf("expected fallback without error, got: %v", err)
			}
			if valid {
				t.Fatal("expected existing authentication not to be reused")
			}
			if data != nil {
				t.Fatalf("expected nil token data, got: %s", data)
			}
		})
	}
}

// TestTryExistingAuth_Success verifies that a valid pre-existing token is
// fetched from disk, validated against /api/token, and returned for reuse.
func TestTryExistingAuth_Success(t *testing.T) {
	_ = SetupMeshkitLoggerTesting(t, false)

	mesheryDir := IsolateMesheryHome(t)
	tokenPath := filepath.Join(mesheryDir, "auth.json")

	initialToken := []byte(`{"token":"existing-token","meshery-provider":"Meshery"}`)
	if err := os.WriteFile(tokenPath, initialToken, 0o600); err != nil {
		t.Fatal(err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/token" {
			t.Errorf("unexpected request path: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, `{"meshery-provider":"Meshery","token":"existing-token"}`)
	}))
	defer server.Close()

	mctCfg := newTestMctCfgWithToken(server.URL, "auth.json")

	data, valid, err := tryExistingAuth(
		mctCfg,
		Provider{ProviderName: "Meshery"},
		"",
	)

	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	if !valid {
		t.Fatal("expected existing authentication to be reused")
	}
	if string(data) != `{"meshery-provider":"Meshery","token":"existing-token"}` {
		t.Fatalf("unexpected token data returned: %s", data)
	}
}
func TestGetProviderInfo_BodyClosed(t *testing.T) {
	_ = SetupMeshkitLoggerTesting(t, false)

	t.Run("closes body on 200 OK success", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprint(w, `{"Local":{"provider_name":"Local","provider_type":"local"}}`)
		}))
		defer server.Close()

		transport := installTrackingTransport(t)
		mctCfg := newTestMctCfg(server.URL)
		providers, err := GetProviderInfo(mctCfg)
		if err != nil {
			t.Fatalf("expected no error, got: %v", err)
		}
		if _, ok := providers["Local"]; !ok {
			t.Fatalf("expected Local provider, got: %v", providers)
		}
		assertBodyClosed(t, transport, "expected response body to be closed on success")
	})

	t.Run("closes body on decode error", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprint(w, `invalid-json`)
		}))
		defer server.Close()

		transport := installTrackingTransport(t)
		mctCfg := newTestMctCfg(server.URL)

		_, err := GetProviderInfo(mctCfg)
		if err == nil {
			t.Fatal("expected error decoding invalid JSON, got nil")
		}
		assertBodyClosed(t, transport, "expected response body to be closed on decode error")
	})
}

func TestChooseDirectProvider(t *testing.T) {
	// A server pinned to one provider, reported under a key that differs from
	// its display name - the shape playground.meshery.io returns.
	single := map[string]Provider{
		"cloud.meshery.io": {ProviderName: "Meshery", ProviderURL: "https://cloud.meshery.io"},
	}

	t.Run("matches display name case-insensitively", func(t *testing.T) {
		got, key, err := chooseDirectProvider(single, "meshery")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if key != "cloud.meshery.io" {
			t.Fatalf("got key %q, want %q", key, "cloud.meshery.io")
		}
		if got.ProviderURL != "https://cloud.meshery.io" {
			t.Fatalf("got provider %+v", got)
		}
	})

	t.Run("matches the registry key", func(t *testing.T) {
		got, key, err := chooseDirectProvider(single, "cloud.meshery.io")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if key != "cloud.meshery.io" {
			t.Fatalf("got key %q, want %q", key, "cloud.meshery.io")
		}
		if got.ProviderName != "Meshery" {
			t.Fatalf("got provider %+v", got)
		}
	})

	// An exact key match must win over a display-name match, deterministically:
	// with key "cloud-a" named "Meshery" beside key "cloud-b" named "cloud-a",
	// --provider cloud-a selects cloud-a, not whichever entry a map traversal
	// happens to visit first.
	t.Run("exact key beats another entry's display name", func(t *testing.T) {
		provs := map[string]Provider{
			"cloud-a": {ProviderName: "Meshery", ProviderURL: "https://cloud-a.example"},
			"cloud-b": {ProviderName: "cloud-a", ProviderURL: "https://cloud-b.example"},
		}
		for i := 0; i < 20; i++ {
			got, key, err := chooseDirectProvider(provs, "cloud-a")
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if key != "cloud-a" || got.ProviderURL != "https://cloud-a.example" {
				t.Fatalf("attempt %d: got key %q provider %+v", i, key, got)
			}
		}
	})

	// Regression: two providers sharing a display name used to resolve to
	// whichever entry a map traversal visited first. --provider with that
	// display name must now fail and ask for a registration key.
	t.Run("ambiguous display name returns an error naming the keys", func(t *testing.T) {
		provs := map[string]Provider{
			"cloud-a": {ProviderName: "Acme", ProviderURL: "https://cloud-a.example"},
			"cloud-b": {ProviderName: "Acme", ProviderURL: "https://cloud-b.example"},
		}
		for i := 0; i < 20; i++ {
			got, key, err := chooseDirectProvider(provs, "Acme")
			if err == nil {
				t.Fatalf("attempt %d: expected an error, got key %q provider %+v", i, key, got)
			}
			if code := errors.GetCode(err); code != ErrProviderAmbiguousCode {
				t.Fatalf("attempt %d: got error code %q, want %q", i, code, ErrProviderAmbiguousCode)
			}
			if key != "" {
				t.Fatalf("attempt %d: expected empty key, got %q", i, key)
			}
			if got != (Provider{}) {
				t.Fatalf("attempt %d: expected empty provider, got %+v", i, got)
			}
		}
	})

	// A display name nobody else shares still resolves.
	t.Run("unique display name still resolves", func(t *testing.T) {
		provs := map[string]Provider{
			"cloud-a": {ProviderName: "Acme", ProviderURL: "https://cloud-a.example"},
			"cloud-b": {ProviderName: "Other", ProviderURL: "https://cloud-b.example"},
		}
		got, key, err := chooseDirectProvider(provs, "acme")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if key != "cloud-a" || got.ProviderURL != "https://cloud-a.example" {
			t.Fatalf("got key %q provider %+v", key, got)
		}
	})

	// Regression: an unmatched name used to return provArray[1], panicking
	// with "index out of range [1] with length 1" on a single-provider server.
	for name, provs := range map[string]map[string]Provider{
		"single provider": single,
		"no providers":    {},
	} {
		t.Run("unknown provider on "+name+" returns a structured error", func(t *testing.T) {
			got, key, err := chooseDirectProvider(provs, "does-not-exist")
			if err == nil {
				t.Fatal("expected an error")
			}
			if code := errors.GetCode(err); code != ErrProviderNotFoundCode {
				t.Fatalf("got error code %q, want %q", code, ErrProviderNotFoundCode)
			}
			if key != "" {
				t.Fatalf("expected empty key, got %q", key)
			}
			if got != (Provider{}) {
				t.Fatalf("expected zero Provider, got %+v", got)
			}
		})
	}
}

func TestInitiateLogin_PersistsRegistrationKey(t *testing.T) {
	_ = SetupMeshkitLoggerTesting(t, false)

	// Two providers share the display name "Meshery". The server answers
	// /api/token with that display name, as RemoteProvider.ExtractToken
	// does (meshery-provider is l.Name()), and login persists the response
	// unchanged for later requests. Login must persist the registration
	// key instead, or later requests would send the shared display name
	// and route nondeterministically. The providers carry no URL so the
	// test exercises the token exchange without the browser flow.
	var tokenCookie string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/providers":
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"cloud-a":{"providerName":"Meshery"},"cloud-b":{"providerName":"Meshery"}}`)
		case "/api/token":
			for _, c := range r.Cookies() {
				if c.Name == "meshery-provider" {
					tokenCookie = c.Value
				}
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"token":"tok","meshery-provider":"Meshery","meshery-token":"tok"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	mesheryDir := IsolateMesheryHome(t)
	configPath := filepath.Join(mesheryDir, "config.yaml")

	configContents := fmt.Sprintf(`contexts:
  test:
    endpoint: %q
    token: default
    platform: docker
current-context: test
tokens:
  - name: default
    location: auth.json
`, server.URL)

	if err := os.WriteFile(configPath, []byte(configContents), 0o600); err != nil {
		t.Fatal(err)
	}

	origDefaultConfigPath, origCfgFile, origTokenFlag := DefaultConfigPath, CfgFile, TokenFlag

	t.Cleanup(func() {
		DefaultConfigPath = origDefaultConfigPath
		CfgFile = origCfgFile
		TokenFlag = origTokenFlag
		viper.Reset()
	})

	DefaultConfigPath = configPath
	CfgFile = configPath
	TokenFlag = ""

	viper.Reset()
	viper.SetConfigFile(configPath)

	if err := viper.ReadInConfig(); err != nil {
		t.Fatal(err)
	}

	mctCfg := newTestMctCfg(server.URL)
	data, err := InitiateLogin(mctCfg, "cloud-b")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if tokenCookie != "cloud-b" {
		t.Fatalf("/api/token got meshery-provider cookie %q, want %q", tokenCookie, "cloud-b")
	}

	var persisted map[string]string
	if err := json.Unmarshal(data, &persisted); err != nil {
		t.Fatalf("login returned invalid JSON: %v", err)
	}
	if persisted["meshery-provider"] != "cloud-b" {
		t.Fatalf("persisted meshery-provider %q, want %q", persisted["meshery-provider"], "cloud-b")
	}
	if persisted["meshery-token"] != "tok" {
		t.Fatalf("persisted meshery-token %q, want %q", persisted["meshery-token"], "tok")
	}

	// A later authenticated request built from the persisted token must
	// carry the registration key, not the shared display name.
	tokenPath := filepath.Join(t.TempDir(), "auth.json")
	if err := os.WriteFile(tokenPath, data, 0o600); err != nil {
		t.Fatalf("unexpected error writing token file: %v", err)
	}
	req, err := http.NewRequest(http.MethodGet, server.URL+"/api/user", nil)
	if err != nil {
		t.Fatalf("unexpected error creating request: %v", err)
	}
	if err := AddAuthDetails(req, tokenPath); err != nil {
		t.Fatalf("unexpected error adding auth details: %v", err)
	}
	var providerCookie string
	for _, c := range req.Cookies() {
		if c.Name == "meshery-provider" {
			providerCookie = c.Value
		}
	}
	if providerCookie != "cloud-b" {
		t.Fatalf("authenticated request got meshery-provider cookie %q, want %q", providerCookie, "cloud-b")
	}
}

func TestWriteTokenFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "auth.json")

	// On Unix, simulate a token file left world-readable by an older version.
	// Windows creates it with an explicit user owner for the ACL test.
	if runtime.GOOS == "windows" {
		if err := WriteTokenFile(path, []byte("old")); err != nil {
			t.Fatal(err)
		}
	} else if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteTokenFile(path, []byte(`{"token":"t"}`)); err != nil {
		t.Fatalf("WriteTokenFile: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// Windows only tracks the read-only attribute, so a mode check is
	// meaningless there; its ACL is checked in tokenfile_windows_test.go. The
	// content check below applies everywhere.
	if runtime.GOOS != "windows" {
		if mode := info.Mode().Perm(); mode != 0o600 {
			t.Fatalf("token file mode = %o, want 600", mode)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != `{"token":"t"}` {
		t.Fatalf("token file content = %q", data)
	}
}

func TestWriteTokenFileNewFileMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows access is controlled by a DACL")
	}
	path := filepath.Join(t.TempDir(), "auth.json")
	if err := WriteTokenFile(path, []byte("token")); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0600 {
		t.Fatalf("token file mode = %o, want 600", mode)
	}
}

// Requests must read a token from the file system login and logout write it
// to, which they find with config.Token.GetLocation.
func TestGetTokenLocationMatchesTokenGetLocation(t *testing.T) {
	mesheryDir := IsolateMesheryHome(t)
	home := filepath.Dir(mesheryDir)
	outside := filepath.Join(t.TempDir(), "meshery.json")
	inside := filepath.Join(home, "tok", "auth.json")

	tests := []struct {
		name     string
		location string
		want     string
	}{
		{"relative name", "auth.json", filepath.Join(mesheryDir, "auth.json")},
		{"absolute path outside home", outside, outside},
		{"home-relative path", "~/tok/auth.json", inside},
		{"absolute path inside home", inside, inside},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			token := config.Token{Name: "default", Location: tc.location}
			got, err := GetTokenLocation(token)
			if err != nil {
				t.Fatalf("GetTokenLocation(%q): %v", tc.location, err)
			}
			if got != tc.want {
				t.Errorf("GetTokenLocation(%q) = %q, want %q", tc.location, got, tc.want)
			}
			if login := token.GetLocation(); got != login {
				t.Errorf("requests read %q, but system login writes %q", got, login)
			}
		})
	}
}

// A token kept outside HOME, such as a secret mounted into a CI job or a
// container, must be the file a request attaches.
func TestNewRequestReadsTokenOutsideHome(t *testing.T) {
	mesheryDir := IsolateMesheryHome(t)

	tokenFile := filepath.Join(t.TempDir(), "meshery.json")
	if err := os.WriteFile(tokenFile, []byte(`{"token":"secret","meshery-provider":"Meshery"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgFile := filepath.Join(mesheryDir, "config.yaml")
	contents := fmt.Sprintf(`contexts:
  local:
    endpoint: http://127.0.0.1:19999
    token: default
    platform: docker
current-context: local
tokens:
- name: default
  location: %q
`, tokenFile)
	if err := os.WriteFile(cfgFile, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}

	origDefaultConfigPath, origCfgFile, origTokenFlag := DefaultConfigPath, CfgFile, TokenFlag
	t.Cleanup(func() {
		DefaultConfigPath, CfgFile, TokenFlag = origDefaultConfigPath, origCfgFile, origTokenFlag
		viper.Reset()
	})
	DefaultConfigPath, CfgFile, TokenFlag = cfgFile, cfgFile, ""

	viper.Reset()
	viper.SetConfigFile(cfgFile)
	if err := viper.ReadInConfig(); err != nil {
		t.Fatal(err)
	}
	mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
	if err != nil {
		t.Fatal(err)
	}
	token, err := mctlCfg.GetTokenForContext("local")
	if err != nil {
		t.Fatal(err)
	}
	if got := token.GetLocation(); got != tokenFile {
		t.Fatalf("system login would write %q, want %q", got, tokenFile)
	}

	req, err := NewRequest(http.MethodGet, "http://127.0.0.1:19999/api/system/version", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	cookie, err := req.Cookie(tokenName)
	if err != nil || cookie.Value != "secret" {
		t.Errorf("request token cookie = %v, %v; want the one in %s", cookie, err, tokenFile)
	}
}

// A context passed with --config that names a token its file does not define
// must get that token added to the same file, and later requests must keep
// using that file's server rather than the default meshconfig's.
func TestGetCurrentAuthTokenAddsMissingTokenToActiveConfig(t *testing.T) {
	mesheryDir := IsolateMesheryHome(t)

	defaultConfig := filepath.Join(mesheryDir, "config.yaml")
	defaultContents := []byte(`contexts:
  local:
    endpoint: http://127.0.0.1:19999
    token: default
    platform: docker
current-context: local
tokens:
- name: default
  location: auth.json
`)
	if err := os.WriteFile(defaultConfig, defaultContents, 0o600); err != nil {
		t.Fatal(err)
	}

	activeConfig := filepath.Join(t.TempDir(), "custom.yaml")
	if err := os.WriteFile(activeConfig, []byte(`contexts:
  staging:
    endpoint: http://127.0.0.1:19181
    token: missingtok
    platform: docker
current-context: staging
tokens:
- name: default
  location: auth.json
`), 0o600); err != nil {
		t.Fatal(err)
	}

	origDefaultConfigPath, origCfgFile, origAuthConfigFile := DefaultConfigPath, CfgFile, AuthConfigFile
	t.Cleanup(func() {
		DefaultConfigPath, CfgFile, AuthConfigFile = origDefaultConfigPath, origCfgFile, origAuthConfigFile
		viper.Reset()
	})
	DefaultConfigPath = defaultConfig
	CfgFile = activeConfig
	AuthConfigFile = filepath.Join(mesheryDir, "auth.json")

	viper.Reset()
	viper.SetConfigFile(activeConfig)
	if err := viper.ReadInConfig(); err != nil {
		t.Fatal(err)
	}

	location, err := GetCurrentAuthToken()
	if err != nil {
		t.Fatalf("GetCurrentAuthToken: %v", err)
	}
	if location != AuthConfigFile {
		t.Errorf("token location = %q, want %q", location, AuthConfigFile)
	}

	if got := viper.ConfigFileUsed(); got != activeConfig {
		t.Errorf("viper now reads %q, want the --config file %q: later requests would go to another server", got, activeConfig)
	}

	gotDefault, err := os.ReadFile(defaultConfig)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotDefault) != string(defaultContents) {
		t.Errorf("default meshconfig was rewritten:\n%s", gotDefault)
	}

	v := viper.New()
	v.SetConfigFile(activeConfig)
	if err := v.ReadInConfig(); err != nil {
		t.Fatal(err)
	}
	active, err := config.GetMesheryCtl(v)
	if err != nil {
		t.Fatal(err)
	}
	if token, err := active.GetTokenForContext("staging"); err != nil || token.Location != AuthConfigFile {
		t.Errorf("--config file token for context staging = %+v, %v; want location %q", token, err, AuthConfigFile)
	}

	// The entry now exists, so a second command, which starts by reading the
	// --config file afresh, must reuse it rather than fail on adding a duplicate.
	viper.Reset()
	viper.SetConfigFile(activeConfig)
	if err := viper.ReadInConfig(); err != nil {
		t.Fatal(err)
	}
	if _, err := GetCurrentAuthToken(); err != nil {
		t.Errorf("second GetCurrentAuthToken: %v", err)
	}
}

// A context that does not exist names no token, so there is nothing to add:
// EnsureContextToken must return GetTokenForContext's error and leave the
// meshconfig untouched instead of appending a token with an empty name.
func TestEnsureContextTokenRejectsUnknownContext(t *testing.T) {
	mesheryDir := IsolateMesheryHome(t)

	activeConfig := filepath.Join(mesheryDir, "config.yaml")
	contents := []byte(`contexts:
  local:
    endpoint: http://127.0.0.1:19999
    token: default
    platform: docker
current-context: local
tokens:
- name: default
  location: auth.json
`)
	if err := os.WriteFile(activeConfig, contents, 0o600); err != nil {
		t.Fatal(err)
	}

	origDefaultConfigPath, origCfgFile, origAuthConfigFile := DefaultConfigPath, CfgFile, AuthConfigFile
	t.Cleanup(func() {
		DefaultConfigPath, CfgFile, AuthConfigFile = origDefaultConfigPath, origCfgFile, origAuthConfigFile
		viper.Reset()
	})
	DefaultConfigPath = activeConfig
	CfgFile = activeConfig
	AuthConfigFile = filepath.Join(mesheryDir, "auth.json")

	viper.Reset()
	viper.SetConfigFile(activeConfig)
	if err := viper.ReadInConfig(); err != nil {
		t.Fatal(err)
	}
	mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
	if err != nil {
		t.Fatal(err)
	}

	token, err := EnsureContextToken(mctlCfg, "no-such-context")
	if err == nil {
		t.Errorf("EnsureContextToken(no-such-context) = %+v, nil; want an error", token)
	} else if want := "no token is associated with context: no-such-context"; err.Error() != want {
		t.Errorf("error = %q, want %q", err, want)
	}
	if token != (config.Token{}) {
		t.Errorf("token = %+v, want the zero Token", token)
	}

	got, err := os.ReadFile(activeConfig)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(contents) {
		t.Errorf("meshconfig was rewritten:\n%s", got)
	}
}

func TestAddAuthDetails_EmptyTokenFileReturnsUnauthenticated(t *testing.T) {
	tokenPath := filepath.Join(t.TempDir(), "auth.json")

	if err := os.WriteFile(tokenPath, []byte{}, 0600); err != nil {
		t.Fatalf("failed to create token file: %v", err)
	}

	req, err := http.NewRequest(http.MethodGet, "http://localhost", nil)
	if err != nil {
		t.Fatalf("failed to create request: %v", err)
	}

	err = AddAuthDetails(req, tokenPath)
	if err == nil {
		t.Fatal("expected unauthenticated error for empty token file")
	}

	if got := errors.GetCode(err); got != ErrUnauthenticatedCode {
		t.Fatalf("expected error code %s, got %s", ErrUnauthenticatedCode, got)
	}
}

func TestAddAuthDetails_EmptyTokenForRemoteProviderReturnsUnauthenticated(t *testing.T) {
	tokenPath := filepath.Join(t.TempDir(), "auth.json")
	if err := os.WriteFile(tokenPath, []byte(`{"token":"  ","meshery-provider":"Meshery"}`), 0600); err != nil {
		t.Fatalf("failed to create token file: %v", err)
	}

	req, err := http.NewRequest(http.MethodGet, "http://localhost", nil)
	if err != nil {
		t.Fatalf("failed to create request: %v", err)
	}

	err = AddAuthDetails(req, tokenPath)
	if err == nil {
		t.Fatal("expected unauthenticated error for remote provider with empty token")
	}
	if got := errors.GetCode(err); got != ErrUnauthenticatedCode {
		t.Fatalf("expected error code %s, got %s", ErrUnauthenticatedCode, got)
	}
}

func TestAddAuthDetails_AllowsEmptyTokenFileForLocalProvider(t *testing.T) {
	tokenPath := filepath.Join(t.TempDir(), "auth.json")
	if err := os.WriteFile(tokenPath, nil, 0600); err != nil {
		t.Fatalf("failed to create token file: %v", err)
	}

	viper.Reset()
	viper.Set("current-context", "local")
	viper.Set("contexts.local.provider", "Local")
	t.Cleanup(viper.Reset)

	req, err := http.NewRequest(http.MethodGet, "http://localhost", nil)
	if err != nil {
		t.Fatalf("failed to create request: %v", err)
	}

	if err := AddAuthDetails(req, tokenPath); err != nil {
		t.Fatalf("expected Local provider with empty token file to be allowed, got: %v", err)
	}

	tokenCookie, err := req.Cookie(tokenName)
	if err != nil || tokenCookie.Value != "" {
		t.Fatalf("expected empty token cookie, got cookie=%v err=%v", tokenCookie, err)
	}
	providerCookie, err := req.Cookie(providerName)
	if err != nil || providerCookie.Value != "Local" {
		t.Fatalf("expected Local provider cookie, got cookie=%v err=%v", providerCookie, err)
	}
}

func TestAddAuthDetails_AllowsEmptyTokenForLocalProvider(t *testing.T) {
	tokenPath := filepath.Join(t.TempDir(), "auth.json")
	tokenData := []byte(`{"token":"","meshery-provider":"Local"}`)

	if err := os.WriteFile(tokenPath, tokenData, 0600); err != nil {
		t.Fatalf("failed to create token file: %v", err)
	}

	viper.Reset()
	viper.Set("current-context", "local")
	viper.Set("contexts.local.provider", "Local")
	t.Cleanup(viper.Reset)

	req, err := http.NewRequest(http.MethodGet, "http://localhost", nil)
	if err != nil {
		t.Fatalf("failed to create request: %v", err)
	}

	if err := AddAuthDetails(req, tokenPath); err != nil {
		t.Fatalf("expected Local provider with empty token to be allowed, got: %v", err)
	}

	tokenCookie, err := req.Cookie(tokenName)
	if err != nil {
		t.Fatalf("expected token cookie, got: %v", err)
	}
	if tokenCookie.Value != "" {
		t.Fatalf("expected empty token value, got %q", tokenCookie.Value)
	}

	providerCookie, err := req.Cookie(providerName)
	if err != nil {
		t.Fatalf("expected provider cookie, got: %v", err)
	}
	if providerCookie.Value != "Local" {
		t.Fatalf("expected provider Local, got %q", providerCookie.Value)
	}
}

func TestAddAuthDetailsRejectsEmptyLocalTokenForRemoteContext(t *testing.T) {
	tokenPath := filepath.Join(t.TempDir(), "auth.json")
	tokenData := []byte(`{"token":"","meshery-provider":"Local"}`)

	if err := os.WriteFile(tokenPath, tokenData, 0600); err != nil {
		t.Fatalf("failed to create token file: %v", err)
	}

	viper.Reset()
	viper.Set("current-context", "remote")
	viper.Set("contexts.remote.provider", "Meshery")
	t.Cleanup(viper.Reset)

	req, err := http.NewRequest(http.MethodGet, "http://localhost", nil)
	if err != nil {
		t.Fatalf("failed to create request: %v", err)
	}

	err = AddAuthDetails(req, tokenPath)
	if err == nil {
		t.Fatal("expected unauthenticated error for empty Local token in remote context")
	}
	if got := errors.GetCode(err); got != ErrUnauthenticatedCode {
		t.Fatalf("expected error code %s, got %s", ErrUnauthenticatedCode, got)
	}
}

func TestNewRequestWithEmptyTokenFileReturnsUnauthenticatedError(t *testing.T) {
	tokenPath := filepath.Join(t.TempDir(), "auth.json")

	if err := os.WriteFile(tokenPath, []byte{}, 0o600); err != nil {
		t.Fatalf("failed to create empty token file: %v", err)
	}

	originalTokenFlag := TokenFlag
	TokenFlag = tokenPath
	t.Cleanup(func() {
		TokenFlag = originalTokenFlag
	})

	_, err := NewRequest(http.MethodGet, "http://localhost", nil)
	if err == nil {
		t.Fatal("expected authentication error for empty token file")
	}

	if got := errors.GetCode(err); got != ErrUnauthenticatedCode {
		t.Fatalf("expected error code %s, got %s", ErrUnauthenticatedCode, got)
	}
}

func TestReadTokenEmptyAndWhitespaceFilesReturnUnauthenticated(t *testing.T) {
	for _, test := range []struct {
		name string
		data []byte
	}{
		{name: "empty", data: []byte{}},
		{name: "whitespace", data: []byte(" \n\t")},
		{name: "remote provider empty token", data: []byte(`{"token":"","meshery-provider":"Meshery"}`)},
		{name: "remote provider whitespace token", data: []byte(`{"token":"  ","meshery-provider":"Meshery"}`)},
	} {
		t.Run(test.name, func(t *testing.T) {
			tokenPath := filepath.Join(t.TempDir(), "auth.json")
			if err := os.WriteFile(tokenPath, test.data, 0600); err != nil {
				t.Fatalf("failed to create token file: %v", err)
			}

			_, err := ReadToken(tokenPath)
			if err == nil {
				t.Fatal("expected unauthenticated error")
			}
			if got := errors.GetCode(err); got != ErrUnauthenticatedCode {
				t.Fatalf("expected error code %s, got %s", ErrUnauthenticatedCode, got)
			}
		})
	}
}

func TestReadTokenAllowsEmptyTokenForLocalProvider(t *testing.T) {
	tokenPath := filepath.Join(t.TempDir(), "auth.json")
	if err := os.WriteFile(tokenPath, []byte(`{"token":"","meshery-provider":"Local"}`), 0600); err != nil {
		t.Fatalf("failed to create token file: %v", err)
	}

	viper.Reset()
	viper.Set("current-context", "local")
	viper.Set("contexts.local.provider", "Local")
	t.Cleanup(viper.Reset)

	tokenObj, err := ReadToken(tokenPath)
	if err != nil {
		t.Fatalf("expected Local provider with empty token to be allowed, got: %v", err)
	}
	if tokenObj[tokenName] != "" {
		t.Fatalf("expected empty token value, got %q", tokenObj[tokenName])
	}
	if tokenObj[providerName] != "Local" {
		t.Fatalf("expected provider Local, got %q", tokenObj[providerName])
	}
}

func TestReadTokenRejectsEmptyLocalTokenForRemoteContext(t *testing.T) {
	tokenPath := filepath.Join(t.TempDir(), "auth.json")
	if err := os.WriteFile(tokenPath, []byte(`{"token":"","meshery-provider":"Local"}`), 0600); err != nil {
		t.Fatalf("failed to create token file: %v", err)
	}

	viper.Reset()
	viper.Set("current-context", "remote")
	viper.Set("contexts.remote.provider", "Meshery")
	t.Cleanup(viper.Reset)

	_, err := ReadToken(tokenPath)
	if err == nil {
		t.Fatal("expected unauthenticated error for empty Local token in remote context")
	}
	if got := errors.GetCode(err); got != ErrUnauthenticatedCode {
		t.Fatalf("expected error code %s, got %s", ErrUnauthenticatedCode, got)
	}
}

func TestReadTokenAllowsEmptyTokenFileForLocalProvider(t *testing.T) {
	tokenPath := filepath.Join(t.TempDir(), "auth.json")
	if err := os.WriteFile(tokenPath, nil, 0600); err != nil {
		t.Fatalf("failed to create token file: %v", err)
	}

	viper.Reset()
	viper.Set("current-context", "local")
	viper.Set("contexts.local.provider", "Local")
	t.Cleanup(viper.Reset)

	tokenObj, err := ReadToken(tokenPath)
	if err != nil {
		t.Fatalf("expected Local provider with empty token file to be allowed, got: %v", err)
	}
	if tokenObj[tokenName] != "" {
		t.Fatalf("expected empty token value, got %q", tokenObj[tokenName])
	}
	if tokenObj[providerName] != "Local" {
		t.Fatalf("expected provider Local, got %q", tokenObj[providerName])
	}
}

// TestEmptyTokenProviderValidation pins which token objects pass validation
// against the active context. The "default context" cases reproduce #24740:
// `mesheryctl system start` writes a context without a provider, and
// `mesheryctl system login` with Local writes an empty token.
func TestEmptyTokenProviderValidation(t *testing.T) {
	// setDefaultContext mirrors the meshconfig written by `system start`.
	setDefaultContext := func(provider string) func() {
		return func() {
			viper.Set("current-context", "local")
			viper.Set("contexts.local.endpoint", "http://localhost:9081")
			viper.Set("contexts.local.token", "default")
			viper.Set("contexts.local.platform", "docker")
			if provider != "" {
				viper.Set("contexts.local.provider", provider)
			}
		}
	}

	for _, test := range []struct {
		name         string
		tokenFile    string
		setup        func()
		wantErr      bool
		wantToken    string
		wantProvider string
	}{
		{
			name:         "issue 24740: empty Local token with default context lacking provider",
			tokenFile:    `{"meshery-provider":"Local","token":""}`,
			setup:        setDefaultContext(""),
			wantProvider: "Local",
		},
		{
			name:         "empty Local token with explicit Local context",
			tokenFile:    `{"meshery-provider":"Local","token":""}`,
			setup:        setDefaultContext("Local"),
			wantProvider: "Local",
		},
		{
			name:         "empty Local token with legacy None context",
			tokenFile:    `{"meshery-provider":"Local","token":""}`,
			setup:        setDefaultContext("None"),
			wantProvider: "Local",
		},
		{
			name:         "empty legacy None token with unset context provider",
			tokenFile:    `{"meshery-provider":"None","token":""}`,
			setup:        setDefaultContext(""),
			wantProvider: "None",
		},
		{
			name:         "non-empty token is accepted regardless of context provider",
			tokenFile:    `{"meshery-provider":"Meshery","token":"abc123"}`,
			setup:        setDefaultContext(""),
			wantToken:    "abc123",
			wantProvider: "Meshery",
		},
		{
			name:      "empty token for remote auth provider with unset context provider",
			tokenFile: `{"meshery-provider":"Meshery","token":""}`,
			setup:     setDefaultContext(""),
			wantErr:   true,
		},
		{
			name:      "empty Local token with explicit remote context provider",
			tokenFile: `{"meshery-provider":"Local","token":""}`,
			setup:     setDefaultContext("Meshery"),
			wantErr:   true,
		},
		{
			name:      "empty token for unknown auth provider",
			tokenFile: `{"meshery-provider":"Bogus","token":""}`,
			setup:     setDefaultContext(""),
			wantErr:   true,
		},
		{
			name:      "empty token without auth provider",
			tokenFile: `{"token":""}`,
			setup:     setDefaultContext(""),
			wantErr:   true,
		},
		{
			name:      "empty Local token with unknown context provider",
			tokenFile: `{"meshery-provider":"Local","token":""}`,
			setup:     setDefaultContext("Bogus"),
			wantErr:   true,
		},
		{
			name:      "blank token file with unset context provider",
			tokenFile: "",
			setup:     setDefaultContext(""),
			wantErr:   true,
		},
		{
			name:      "empty Local token when current context is missing",
			tokenFile: `{"meshery-provider":"Local","token":""}`,
			setup: func() {
				setDefaultContext("")()
				viper.Set("current-context", "missing")
			},
			wantErr: true,
		},
		{
			name:      "empty Local token without any meshconfig",
			tokenFile: `{"meshery-provider":"Local","token":""}`,
			setup:     func() {},
			wantErr:   true,
		},
		{
			name:      "empty Local token with malformed meshconfig",
			tokenFile: `{"meshery-provider":"Local","token":""}`,
			setup: func() {
				viper.Set("current-context", "local")
				viper.Set("contexts", "not-a-map")
			},
			wantErr: true,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			tokenPath := filepath.Join(t.TempDir(), "auth.json")
			if err := os.WriteFile(tokenPath, []byte(test.tokenFile), 0600); err != nil {
				t.Fatalf("failed to create token file: %v", err)
			}

			viper.Reset()
			t.Cleanup(viper.Reset)
			test.setup()

			req, err := http.NewRequest(http.MethodGet, "http://localhost", nil)
			if err != nil {
				t.Fatalf("failed to create request: %v", err)
			}
			addErr := AddAuthDetails(req, tokenPath)
			tokenObj, readErr := ReadToken(tokenPath)

			if test.wantErr {
				for fn, err := range map[string]error{"AddAuthDetails": addErr, "ReadToken": readErr} {
					if err == nil {
						t.Fatalf("%s: expected unauthenticated error", fn)
					}
					if got := errors.GetCode(err); got != ErrUnauthenticatedCode {
						t.Fatalf("%s: expected error code %s, got %s (%v)", fn, ErrUnauthenticatedCode, got, err)
					}
				}
				return
			}

			if addErr != nil {
				t.Fatalf("AddAuthDetails: expected success, got: %v", addErr)
			}
			if readErr != nil {
				t.Fatalf("ReadToken: expected success, got: %v", readErr)
			}
			for name, want := range map[string]string{tokenName: test.wantToken, providerName: test.wantProvider} {
				cookie, err := req.Cookie(name)
				if err != nil || cookie.Value != want {
					t.Fatalf("expected %s cookie %q, got cookie=%v err=%v", name, want, cookie, err)
				}
				if tokenObj[name] != want {
					t.Fatalf("ReadToken: expected %s %q, got %q", name, want, tokenObj[name])
				}
			}
		})
	}
}

// TestNonEmptyTokenProviderMismatch verifies that non-empty token files are
// rejected when both the active context and token file explicitly specify
// differing providers, while preserving Local/None and missing-provider
// compatibility.
func TestNonEmptyTokenProviderMismatch(t *testing.T) {
	tests := []struct {
		name          string
		contextName   string
		contextProv   string
		tokenProvider string
		wantSuccess   bool
	}{
		{name: "matching A/A", contextName: "ctx", contextProv: "cloud-a", tokenProvider: "cloud-a", wantSuccess: true},
		{name: "matching padded token provider", contextName: "ctx", contextProv: "cloud-a", tokenProvider: " cloud-a ", wantSuccess: true},
		{name: "matching padded context provider", contextName: "ctx", contextProv: " cloud-a ", tokenProvider: "cloud-a", wantSuccess: true},
		{name: "mismatch A/B", contextName: "ctx", contextProv: "cloud-a", tokenProvider: "cloud-b", wantSuccess: false},
		{name: "reverse mismatch B/A", contextName: "ctx", contextProv: "cloud-b", tokenProvider: "cloud-a", wantSuccess: false},
		{name: "local context with None token", contextName: "ctx", contextProv: "Local", tokenProvider: "None", wantSuccess: true},
		{name: "None context with Local token", contextName: "ctx", contextProv: "None", tokenProvider: "Local", wantSuccess: true},
		{name: "unset context provider with Local token", contextName: "ctx", contextProv: "", tokenProvider: "Local", wantSuccess: true},
		{name: "missing token provider", contextName: "ctx", contextProv: "cloud-a", tokenProvider: "", wantSuccess: true},
		{name: "empty Local token in remote context", contextName: "ctx", contextProv: "cloud-a", tokenProvider: "Local", wantSuccess: false},
		{name: "missing context with explicit token override", contextName: "", contextProv: "", tokenProvider: "cloud-b", wantSuccess: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			viper.Reset()
			t.Cleanup(viper.Reset)
			if tt.contextName != "" {
				viper.Set("current-context", tt.contextName)
				viper.Set("contexts."+tt.contextName+".provider", tt.contextProv)
			}

			token := "synthetic-token"
			if tt.name == "empty Local token in remote context" {
				token = ""
			}
			file := filepath.Join(t.TempDir(), "auth.json")
			data, err := json.Marshal(map[string]string{tokenName: token, providerName: tt.tokenProvider})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, data, 0o600); err != nil {
				t.Fatal(err)
			}
			readToken, readErr := ReadToken(file)
			if tt.wantSuccess && readErr != nil {
				t.Fatalf("ReadToken: %v", readErr)
			}
			if !tt.wantSuccess && readErr == nil {
				t.Fatal("ReadToken succeeded for empty Local token in a remote context")
			}
			wantProvider := strings.TrimSpace(tt.tokenProvider)
			if tt.wantSuccess && (readToken[tokenName] != token || readToken[providerName] != wantProvider) {
				t.Fatalf("ReadToken returned token=%q provider=%q", readToken[tokenName], readToken[providerName])
			}

			originalTokenFlag := TokenFlag
			TokenFlag = file // models an explicit --token file override
			t.Cleanup(func() { TokenFlag = originalTokenFlag })

			var receivedToken, receivedProvider string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if c, err := r.Cookie(tokenName); err == nil {
					receivedToken = c.Value
				}
				if c, err := r.Cookie(providerName); err == nil {
					receivedProvider = c.Value
				}
				w.WriteHeader(http.StatusNoContent)
			}))
			defer server.Close()

			req, err := NewRequest(http.MethodGet, server.URL, nil)
			if !tt.wantSuccess {
				if err == nil {
					t.Fatalf("NewRequest succeeded; server received token=%q provider=%q", receivedToken, receivedProvider)
				}
				return
			}
			if err != nil {
				t.Fatalf("NewRequest: %v", err)
			}
			if req.URL.String() != server.URL {
				t.Fatalf("request URL = %q, want %q", req.URL, server.URL)
			}
			resp, err := MakeRequest(req)
			if err != nil {
				t.Fatalf("MakeRequest: %v", err)
			}
			_ = resp.Body.Close()
			if receivedToken != token || receivedProvider != wantProvider {
				t.Fatalf("server got token=%q provider=%q, want token=%q provider=%q", receivedToken, receivedProvider, token, wantProvider)
			}
			t.Logf("server received token=%q; meshery-provider=%q", receivedToken, receivedProvider)
		})
	}
}

// TestNewRequestActiveContextProviderMismatch verifies the ordinary path
// (without --token): when the active context provider differs from the token
// file provider, NewRequest rejects the mismatch before sending any request.
func TestNewRequestActiveContextProviderMismatch(t *testing.T) {
	var receivedToken, receivedProvider string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie(tokenName); err == nil {
			receivedToken = c.Value
		}
		if c, err := r.Cookie(providerName); err == nil {
			receivedProvider = c.Value
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	mesheryDir := IsolateMesheryHome(t)
	tokenFile := filepath.Join(t.TempDir(), "auth.json")
	if err := os.WriteFile(tokenFile, []byte(`{"token":"synthetic-token","meshery-provider":"cloud-b"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgFile := filepath.Join(mesheryDir, "config.yaml")
	configContents := fmt.Sprintf(`contexts:
  context-a:
    endpoint: %s
    token: default
    provider: cloud-a
current-context: context-a
tokens:
- name: default
  location: %q
`, server.URL, tokenFile)
	if err := os.WriteFile(cfgFile, []byte(configContents), 0o600); err != nil {
		t.Fatal(err)
	}

	oldDefaultConfigPath, oldCfgFile, oldTokenFlag := DefaultConfigPath, CfgFile, TokenFlag
	DefaultConfigPath, CfgFile, TokenFlag = cfgFile, cfgFile, ""
	t.Cleanup(func() {
		DefaultConfigPath, CfgFile, TokenFlag = oldDefaultConfigPath, oldCfgFile, oldTokenFlag
		viper.Reset()
	})
	viper.Reset()
	viper.SetConfigFile(cfgFile)
	if err := viper.ReadInConfig(); err != nil {
		t.Fatal(err)
	}

	activeConfig, err := config.GetMesheryCtl(viper.GetViper())
	if err != nil {
		t.Fatal(err)
	}
	activeContext, ok := activeConfig.Contexts[activeConfig.CurrentContext]
	if !ok || activeContext.GetProvider() != "cloud-a" || activeContext.GetEndpoint() != server.URL {
		t.Fatalf("active context = %+v; want provider cloud-a at %s", activeContext, server.URL)
	}

	req, err := NewRequest(http.MethodGet, activeContext.GetEndpoint(), nil)
	if err == nil {
		t.Fatalf("NewRequest unexpectedly succeeded; req=%v", req)
	}
	if !strings.Contains(err.Error(), "cloud-b") || !strings.Contains(err.Error(), "cloud-a") {
		t.Fatalf("expected mismatch error naming both providers, got: %v", err)
	}
	if strings.Contains(err.Error(), "synthetic-token") {
		t.Fatalf("error leaked token value: %v", err)
	}
	if receivedToken != "" || receivedProvider != "" {
		t.Fatalf("server should not have received any request, got token=%q provider=%q", receivedToken, receivedProvider)
	}
}

func TestProviderPromptEntriesKeepRegistrationKeys(t *testing.T) {
	// A display name that equals another registration's key must still map
	// to the key of the entry the user picked.
	provs := map[string]Provider{
		"cloud-a": {ProviderName: "Meshery", ProviderURL: "https://cloud-a.example"},
		"cloud-b": {ProviderName: "cloud-a", ProviderURL: "https://cloud-b.example"},
	}
	keys, providers, names := providerPromptEntries(provs)
	if len(keys) != 2 || len(providers) != 2 || len(names) != 2 {
		t.Fatalf("entries = %v %v %v", keys, providers, names)
	}
	for i := range keys {
		if providers[i] != provs[keys[i]] || names[i] != provs[keys[i]].ProviderName {
			t.Fatalf("entry %d misaligned: key %q provider %+v name %q", i, keys[i], providers[i], names[i])
		}
	}
	// The entry displayed as "cloud-a" is registered under "cloud-b".
	found := false
	for i, name := range names {
		if name == "cloud-a" {
			found = true
			if keys[i] != "cloud-b" {
				t.Fatalf("display name cloud-a maps to key %q, want cloud-b", keys[i])
			}
		}
	}
	if !found {
		t.Fatal("display name cloud-a missing from prompt entries")
	}
}

func TestGetProviderInfoContextBoundsHangingEndpoint(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := GetProviderInfoContext(ctx, newTestMctCfg(server.URL)); err == nil {
		t.Fatal("expected an error from a hanging provider endpoint")
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("provider info request took %v, want it bounded by the context", elapsed)
	}
}

func TestValidateTokenProviderRegistrationResolution(t *testing.T) {
	tests := []struct {
		name          string
		providersJSON string
		ctxProvider   string
		tokenProvider string
		wantErr       bool
	}{
		{
			name:          "unique display name matches registration key",
			providersJSON: `{"reg-a":{"provider_name":"Meshery Cloud"}}`,
			ctxProvider:   "reg-a",
			tokenProvider: "Meshery Cloud",
			wantErr:       false,
		},
		{
			name:          "shared display name across registrations is rejected",
			providersJSON: `{"reg-a":{"provider_name":"Meshery"},"reg-b":{"provider_name":"Meshery"}}`,
			ctxProvider:   "reg-a",
			tokenProvider: "Meshery",
			wantErr:       true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/providers" {
					http.NotFound(w, r)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.providersJSON))
			}))
			defer server.Close()

			viper.Reset()
			t.Cleanup(viper.Reset)

			tmpDir := t.TempDir()
			cfgPath := filepath.Join(tmpDir, "config.yaml")
			cfg := fmt.Sprintf(`contexts:
  local:
    endpoint: %s
    provider: %s
    token: default
current-context: local
tokens:
  - name: default
    location: %s
`, server.URL, tc.ctxProvider, filepath.Join(tmpDir, "auth.json"))
			if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
				t.Fatalf("write meshconfig: %v", err)
			}
			viper.SetConfigFile(cfgPath)
			if err := viper.ReadInConfig(); err != nil {
				t.Fatalf("read meshconfig: %v", err)
			}

			err := validateTokenProvider(map[string]string{
				tokenName:    "test-token",
				providerName: tc.tokenProvider,
			})
			if tc.wantErr && err == nil {
				t.Fatalf("expected error for ctxProvider=%q tokenProvider=%q, got nil", tc.ctxProvider, tc.tokenProvider)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error for ctxProvider=%q tokenProvider=%q: %v", tc.ctxProvider, tc.tokenProvider, err)
			}
		})
	}
}

func TestValidateTokenProviderCanonicalizesWhitespaceOnly(t *testing.T) {
	tokenObj := map[string]string{
		tokenName:    "test-token",
		providerName: "   \t\n ",
	}
	if err := validateTokenProvider(tokenObj); err != nil {
		t.Fatalf("unexpected error for whitespace-only provider: %v", err)
	}
	if got := tokenObj[providerName]; got != "" {
		t.Fatalf("tokenObj[%q] = %q, want empty string", providerName, got)
	}
}
