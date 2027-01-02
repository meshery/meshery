package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gorilla/mux"
	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshkit/errors"
)

// A redirect that would re-send a DELETE as a GET must reach the caller as
// its own error, not be followed into the GET handler and not be reported as
// "Unable to connect to Meshery server".
func TestDeleteReportsMethodChangingRedirect(t *testing.T) {
	// TestMakeRequest_Failures activates httpmock through utils.InitTestEnvironment
	// and never deactivates it, so when it runs first httpmock would intercept
	// this test's requests.
	httpmock.Deactivate()

	var getHits, deleteHits atomic.Int32
	r := mux.NewRouter()
	r.HandleFunc("/api/items/{id}", func(w http.ResponseWriter, _ *http.Request) {
		getHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"id":"1"}`)
	}).Methods(http.MethodGet)
	r.HandleFunc("/api/items/{id}", func(w http.ResponseWriter, _ *http.Request) {
		deleteHits.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}).Methods(http.MethodDelete)
	server := httptest.NewServer(r)
	t.Cleanup(server.Close)

	configPath := filepath.Join(t.TempDir(), "config.yaml")
	meshconfig := fmt.Sprintf(`contexts:
  local:
    endpoint: %s
    token: default
    platform: docker
current-context: local
tokens:
- name: default
  location: auth.json
`, server.URL)
	if err := os.WriteFile(configPath, []byte(meshconfig), 0o600); err != nil {
		t.Fatal(err)
	}
	utils.SetupCustomContextEnv(t, configPath)
	utils.TokenFlag = utils.GetToken(t)
	t.Cleanup(func() { utils.TokenFlag = "Not Set" })
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	// The leading slash makes the request URL "<endpoint>//api/items/1", which
	// gorilla/mux answers with 301 to "/api/items/1".
	resp, err := Delete("/api/items/1")
	if resp != nil {
		_ = resp.Body.Close()
		t.Errorf("got response %d, want nil", resp.StatusCode)
	}
	if got := errors.GetCode(err); got != utils.ErrRedirectChangesMethodCode {
		t.Errorf("error code = %q (err: %v), want %q", got, err, utils.ErrRedirectChangesMethodCode)
	}
	if got := getHits.Load(); got != 0 {
		t.Errorf("the DELETE was re-sent as a GET and ran the GET handler %d time(s)", got)
	}
	if got := deleteHits.Load(); got != 0 {
		t.Errorf("DELETE handler ran %d time(s), want 0", got)
	}
}

// An HTTPS->HTTP redirect refusal must reach API callers as the refusal, not be
// rewritten into "Unable to connect to Meshery server".
func TestAddPreservesHTTPSDowngradeRefusal(t *testing.T) {
	httpmock.Deactivate()

	var plainHits atomic.Int32
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		plainHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"ok":true}`)
	}))
	t.Cleanup(plain.Close)

	tlsServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, plain.URL+"/api/registry/relationships/evaluate", http.StatusTemporaryRedirect)
	}))
	t.Cleanup(tlsServer.Close)

	previousTransport := http.DefaultTransport
	http.DefaultTransport = tlsServer.Client().Transport
	t.Cleanup(func() { http.DefaultTransport = previousTransport })

	configPath := filepath.Join(t.TempDir(), "config.yaml")
	meshconfig := fmt.Sprintf(`contexts:
  local:
    endpoint: %s
    token: default
    platform: docker
current-context: local
tokens:
- name: default
  location: auth.json
`, tlsServer.URL)
	if err := os.WriteFile(configPath, []byte(meshconfig), 0o600); err != nil {
		t.Fatal(err)
	}
	utils.SetupCustomContextEnv(t, configPath)
	utils.TokenFlag = utils.GetToken(t)
	t.Cleanup(func() { utils.TokenFlag = "Not Set" })
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	resp, err := Add("api/registry/relationships/evaluate", strings.NewReader(`{"design":{}}`), nil)
	if resp != nil {
		_ = resp.Body.Close()
		t.Errorf("got response %d, want nil", resp.StatusCode)
	}
	if err == nil {
		t.Fatal("Add() error = nil, want HTTPS downgrade refusal")
	}
	if got := errors.GetCode(err); got != utils.ErrHTTPSDowngradeRedirectCode {
		t.Errorf("error code = %q (err: %v), want %q", got, err, utils.ErrHTTPSDowngradeRedirectCode)
	}
	if strings.Contains(err.Error(), "Unable to connect to Meshery server") {
		t.Errorf("error %q was rewritten as a connection failure", err.Error())
	}
	if !strings.Contains(err.Error(), "redirect downgrade") {
		t.Errorf("error %q does not explain the redirect refusal", err.Error())
	}
	if got := plainHits.Load(); got != 0 {
		t.Errorf("plaintext target received %d request(s), want 0", got)
	}
}
