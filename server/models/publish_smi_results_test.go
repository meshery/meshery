package models

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/logger"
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
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotAuths[r.Header.Get("Authorization")] = true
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

	mu.Lock()
	defer mu.Unlock()
	if len(gotAuths) != workers {
		t.Fatalf("got %d distinct auth headers, want %d (%v)", len(gotAuths), workers, gotAuths)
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
