package api

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/mux"
	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
)

// TestDeleteWithTrailingSlashEndpointReachesDeleteHandler guards issue #23389 end to end. With an
// endpoint ending in "/", requests went to "//api/...". Meshery Server's gorilla/mux router answers that
// with a 301 to "/api/...", and Go's client re-sends a redirected DELETE as a GET, so a GET handler on
// the same path ran instead and the delete was reported as successful. The fake server here uses
// gorilla/mux with default settings, as server/router/server.go does.
func TestDeleteWithTrailingSlashEndpointReachesDeleteHandler(t *testing.T) {
	var (
		mu  sync.Mutex
		ran []string
	)
	record := func(handler string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			ran = append(ran, handler+" "+r.URL.Path)
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{}`))
		}
	}
	router := mux.NewRouter()
	router.HandleFunc("/api/environments/{id}", record("GET")).Methods(http.MethodGet)
	router.HandleFunc("/api/environments/{id}", record("DELETE")).Methods(http.MethodDelete)
	server := httptest.NewServer(router)
	defer server.Close()

	useTrailingSlashEndpoint(t, server.URL)

	resp, err := Delete("api/environments/22222222-2222-2222-2222-222222222222")
	if err != nil {
		t.Fatalf("Delete returned error: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	mu.Lock()
	defer mu.Unlock()
	want := "DELETE /api/environments/22222222-2222-2222-2222-222222222222"
	if len(ran) != 1 || ran[0] != want {
		t.Fatalf("handlers that ran = %v, want only %q", ran, want)
	}
}

// TestConnectionErrorShowsTrimmedEndpoint checks that the "Unable to connect" message names the
// endpoint the request was actually sent to, without the trailing slash it was stored with.
func TestConnectionErrorShowsTrimmedEndpoint(t *testing.T) {
	// A server that is closed straight away gives an address nothing listens on.
	server := httptest.NewServer(http.NotFoundHandler())
	unreachable := server.URL
	server.Close()

	useTrailingSlashEndpoint(t, unreachable)

	_, err := Delete("api/environments/22222222-2222-2222-2222-222222222222")
	if err == nil {
		t.Fatal("expected a connection error, got nil")
	}
	want := fmt.Sprintf("Unable to connect to Meshery server at %s (current context).", unreachable)
	if !strings.Contains(err.Error(), want) {
		t.Errorf("error = %q, want it to contain %q", err.Error(), want)
	}
}

// useTrailingSlashEndpoint points mesheryctl at baseURL through a private config whose endpoint ends in
// "/", the form `system context create --url http://host:9081/` stores, and attaches the test token.
func useTrailingSlashEndpoint(t *testing.T, baseURL string) {
	t.Helper()

	// TestMakeRequest_Failures activates httpmock through utils.InitTestEnvironment and never
	// deactivates it, so when it runs first (as with -shuffle) httpmock would intercept these requests.
	httpmock.Deactivate()

	configPath := filepath.Join(t.TempDir(), "config.yaml")
	config := fmt.Sprintf(`contexts:
  local:
    endpoint: %s/
    token: default
    platform: docker
current-context: local
tokens:
- name: default
  location: auth.json
`, baseURL)
	if err := os.WriteFile(configPath, []byte(config), 0o600); err != nil {
		t.Fatalf("writing config: %v", err)
	}
	utils.SetupCustomContextEnv(t, configPath)
	utils.TokenFlag = utils.GetToken(t)
	t.Cleanup(func() { utils.TokenFlag = "Not Set" })
	_ = utils.SetupMeshkitLoggerTesting(t, false)
}

func TestAddWithContext_TimeoutOnStalledServer(t *testing.T) {
	unblock := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-unblock:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(func() {
		close(unblock)
		server.Close()
	})

	useTrailingSlashEndpoint(t, server.URL)

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	start := time.Now()
	resp, err := AddWithContext(ctx, "api/registry/relationships/evaluate", bytes.NewBufferString(`{}`), nil)
	elapsed := time.Since(start)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}

	if err == nil {
		t.Fatal("expected timeout error from stalled server, got nil")
	}
	if elapsed > 3*time.Second {
		t.Fatalf("AddWithContext took %v, expected prompt timeout", elapsed)
	}
	if !strings.Contains(strings.ToLower(err.Error()), "timed out") {
		t.Fatalf("expected timeout error message, got: %v", err)
	}
}

func TestAddWithContext_TimeoutOnStalledErrorResponseBody(t *testing.T) {
	unblock := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("partial error"))
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		select {
		case <-unblock:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(func() {
		close(unblock)
		server.Close()
	})

	useTrailingSlashEndpoint(t, server.URL)

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	resp, err := AddWithContext(ctx, "api/registry/relationships/evaluate", bytes.NewBufferString(`{}`), nil)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}

	if err == nil {
		t.Fatal("expected timeout error on stalled error body, got nil")
	}
	if got := meshkiterrors.GetCode(err); got != utils.ErrFailRequestCode {
		t.Fatalf("error code = %q, want %q (err: %v)", got, utils.ErrFailRequestCode, err)
	}
	if !strings.Contains(strings.ToLower(err.Error()), "timed out") {
		t.Fatalf("expected timeout error message, got: %v", err)
	}
}

type waitOnCloseReadCloser struct {
	io.ReadCloser
	waitCh <-chan struct{}
}

func (w *waitOnCloseReadCloser) Close() error {
	<-w.waitCh
	return w.ReadCloser.Close()
}

func TestAddWithContext_PreservesHTTPErrorWhenDeadlineExpires(t *testing.T) {
	const baseURL = "http://meshery.local"
	useTrailingSlashEndpoint(t, baseURL)

	httpmock.Activate()
	t.Cleanup(httpmock.DeactivateAndReset)

	httpmock.RegisterResponder(http.MethodPost, baseURL+"/api/registry/relationships/evaluate",
		func(req *http.Request) (*http.Response, error) {
			resp := httpmock.NewStringResponse(http.StatusNotFound, "design not found")
			resp.Body = &waitOnCloseReadCloser{
				ReadCloser: resp.Body,
				waitCh:     req.Context().Done(),
			}
			return resp, nil
		})

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	resp, err := AddWithContext(ctx, "api/registry/relationships/evaluate", bytes.NewBufferString(`{}`), nil)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}

	if ctx.Err() != context.DeadlineExceeded {
		t.Fatalf("expected context deadline to have expired before AddWithContext returned, got: %v", ctx.Err())
	}
	if err == nil {
		t.Fatal("expected 404 error, got nil")
	}
	if got := meshkiterrors.GetCode(err); got != utils.ErrNotFoundCode {
		t.Fatalf("error code = %q, want %q (err: %v)", got, utils.ErrNotFoundCode, err)
	}
	if strings.Contains(strings.ToLower(err.Error()), "timed out") {
		t.Fatalf("expected HTTP 404 error to be preserved, got timeout: %v", err)
	}
}

func TestAddWithContext_CanceledContextNotRewrittenAsConnectionError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)

	useTrailingSlashEndpoint(t, server.URL)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	resp, err := AddWithContext(ctx, "api/registry/relationships/evaluate", bytes.NewBufferString(`{}`), nil)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}

	if err == nil {
		t.Fatal("expected cancellation error, got nil")
	}
	if got := meshkiterrors.GetCode(err); got != utils.ErrFailRequestCode {
		t.Fatalf("error code = %q, want %q (err: %v)", got, utils.ErrFailRequestCode, err)
	}
	if strings.Contains(err.Error(), "Unable to connect to Meshery server") {
		t.Fatalf("canceled context should not be rewritten as connection error, got: %v", err)
	}
	if strings.Contains(strings.ToLower(err.Error()), "timed out") {
		t.Fatalf("canceled context should not be reported as timeout, got: %v", err)
	}
	if !strings.Contains(strings.ToLower(err.Error()), "context canceled") {
		t.Fatalf("expected context canceled error, got: %v", err)
	}
}
