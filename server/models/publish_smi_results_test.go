package models

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models/httputil"
	"github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/logger"
	"golang.org/x/oauth2"
)

func newTestRemoteSMIProvider(t *testing.T, baseURL string) *RemoteProvider {
	t.Helper()
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}
	return &RemoteProvider{
		Log:               log,
		RemoteProviderURL: baseURL,
		ProviderProperties: ProviderProperties{
			ProviderName: "test-remote",
			Capabilities: Capabilities{
				{
					Feature:  PersistSMIResults,
					Endpoint: "/api/smi/results",
				},
			},
		},
	}
}

func TestRemoteProviderPublishSmiResults_UsesRequestScopedToken(t *testing.T) {
	expectedID := uuid.Must(uuid.NewV4()).String()
	var (
		mu       sync.Mutex
		gotAuths = map[string]bool{}
		gotReqs  []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotAuths[r.Header.Get("Authorization")] = true
		gotReqs = append(gotReqs, r.Method+" "+r.URL.Path)
		mu.Unlock()
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]string{"id": expectedID})
	}))
	defer srv.Close()

	p := newTestRemoteSMIProvider(t, srv.URL)

	// Run concurrently with distinct tokens to confirm no cross-user leakage or races.
	const workers = 8
	tokens := make([]string, workers)
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		tokens[i] = uuid.Must(uuid.NewV4()).String()
		wg.Add(1)
		go func(token string) {
			defer wg.Done()
			gotID, err := p.PublishSmiResults(token, &SmiResult{MeshName: "istio"})
			if err != nil {
				errs <- err
				return
			}
			if gotID != expectedID {
				errs <- fmt.Errorf("got ID %q, want %q", gotID, expectedID)
			}
		}(tokens[i])
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("unexpected error publishing SMI result: %v", err)
		}
	}

	wantAuths := make(map[string]bool, workers)
	for _, tok := range tokens {
		wantAuths["bearer "+tok] = true
	}

	mu.Lock()
	defer mu.Unlock()
	if len(gotReqs) != workers {
		t.Fatalf("got %d requests, want %d", len(gotReqs), workers)
	}
	wantReq := http.MethodPost + " /api/smi/results"
	for _, req := range gotReqs {
		if req != wantReq {
			t.Fatalf("got request %q, want %q", req, wantReq)
		}
	}
	if !maps.Equal(gotAuths, wantAuths) {
		t.Fatalf("got auth headers %v, want %v", gotAuths, wantAuths)
	}
}

func TestRemoteProviderPublishSmiResults_RejectsEmptyToken(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()

	p := newTestRemoteSMIProvider(t, srv.URL)
	_, err := p.PublishSmiResults("   ", &SmiResult{})
	if err == nil {
		t.Fatal("expected error for blank token, got nil")
	}
	if got := errors.GetCode(err); got != ErrGetTokenCode {
		t.Fatalf("error code = %q, want %q (err=%v)", got, ErrGetTokenCode, err)
	}
	if got := hits.Load(); got != 0 {
		t.Fatalf("expected no outbound HTTP request for blank token, got %d", got)
	}
}

func TestRemoteProviderPublishSmiResults_NonCreatedStatusReturnsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte("upstream error"))
	}))
	defer srv.Close()

	p := newTestRemoteSMIProvider(t, srv.URL)
	_, err := p.PublishSmiResults("valid-token", &SmiResult{})
	if err == nil {
		t.Fatal("expected error on HTTP 502, got nil")
	}
	if got := errors.GetCode(err); got != ErrPostCode {
		t.Fatalf("error code = %q, want %q (err=%v)", got, ErrPostCode, err)
	}
}

func TestRemoteProviderPublishSmiResults_PreservesRefreshMetadata(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/smi/results":
			w.WriteHeader(http.StatusUnauthorized)
		case "/refresh":
			w.Header().Set("Retry-After", "29")
			w.WriteHeader(http.StatusTooManyRequests)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	p := newTestRemoteProvider(t, srv.URL)
	p.Capabilities = Capabilities{{Feature: PersistSMIResults, Endpoint: "/api/smi/results"}}
	token := encodeTestToken(t, oauth2.Token{AccessToken: "expired", RefreshToken: "refreshable"})

	_, err := p.PublishSmiResults(token, &SmiResult{})
	if err == nil {
		t.Fatal("expected error on refresh failure, got nil")
	}
	if got := httputil.StatusForProviderError(err, 0); got != http.StatusTooManyRequests {
		t.Fatalf("provider status = %d, want %d", got, http.StatusTooManyRequests)
	}
	if got, ok := httputil.ProviderRetryAfterSeconds(err); !ok || got != "29" {
		t.Fatalf("provider Retry-After = %q, %v; want %q, true", got, ok, "29")
	}
}
