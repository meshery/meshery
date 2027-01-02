package models

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models/httputil"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/logger"
	"golang.org/x/oauth2"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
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

func TestRemoteProviderPublishSmiResults_RetriesAfterTokenRefreshWithSameBody(t *testing.T) {
	expectedID := uuid.Must(uuid.NewV4()).String()
	expiredToken := encodeTestToken(t, oauth2.Token{AccessToken: "expired", RefreshToken: "refreshable"})
	refreshedToken := encodeTestToken(t, oauth2.Token{AccessToken: "fresh", RefreshToken: "refreshable-2"})

	var (
		mu          sync.Mutex
		gotAuths    []string
		gotBodies   [][]byte
		gotMethods  []string
		refreshHits int
		refreshTok  string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/smi/results":
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read request body: %v", err)
			}
			mu.Lock()
			gotMethods = append(gotMethods, r.Method)
			gotAuths = append(gotAuths, r.Header.Get("Authorization"))
			gotBodies = append(gotBodies, body)
			attempt := len(gotBodies)
			mu.Unlock()
			if attempt == 1 {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]string{"id": expectedID})
		case "/refresh":
			var reqBody map[string]string
			if err := json.NewDecoder(r.Body).Decode(&reqBody); err != nil {
				t.Errorf("decode refresh body: %v", err)
			}
			mu.Lock()
			refreshHits++
			refreshTok = reqBody[TokenCookieName]
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]string{TokenCookieName: refreshedToken})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	p := newTestRemoteProvider(t, srv.URL)
	p.Capabilities = Capabilities{{Feature: PersistSMIResults, Endpoint: "/api/smi/results"}}

	input := &SmiResult{
		MeshName:          "istio",
		MeshVersion:       "1.20",
		CasesPassed:       "10",
		PassingPercentage: "100",
		Status:            "passed",
	}
	gotID, err := p.PublishSmiResults(expiredToken, input)
	if err != nil {
		t.Fatalf("unexpected error after refresh retry: %v", err)
	}
	if gotID != expectedID {
		t.Fatalf("got ID %q, want %q", gotID, expectedID)
	}

	mu.Lock()
	defer mu.Unlock()
	if refreshHits != 1 {
		t.Fatalf("got %d refresh calls, want 1", refreshHits)
	}
	if refreshTok != expiredToken {
		t.Fatalf("refresh sent token %q, want %q", refreshTok, expiredToken)
	}
	if len(gotBodies) != 2 {
		t.Fatalf("got %d POST attempts, want 2", len(gotBodies))
	}
	for i, method := range gotMethods {
		if method != http.MethodPost {
			t.Fatalf("attempt %d method = %q, want %q", i+1, method, http.MethodPost)
		}
	}
	if gotAuths[0] != "bearer "+expiredToken {
		t.Fatalf("attempt 1 Authorization = %q, want %q", gotAuths[0], "bearer "+expiredToken)
	}
	if gotAuths[1] != "bearer "+refreshedToken {
		t.Fatalf("attempt 2 Authorization = %q, want %q", gotAuths[1], "bearer "+refreshedToken)
	}
	if len(gotBodies[0]) == 0 || !bytes.Equal(gotBodies[0], gotBodies[1]) {
		t.Fatalf("retried body mismatch: attempt1=%q attempt2=%q", gotBodies[0], gotBodies[1])
	}
	var decoded SmiResult
	if err := json.Unmarshal(gotBodies[1], &decoded); err != nil {
		t.Fatalf("unmarshal retried body %q: %v", gotBodies[1], err)
	}
	if decoded.MeshName != input.MeshName ||
		decoded.MeshVersion != input.MeshVersion ||
		decoded.CasesPassed != input.CasesPassed ||
		decoded.PassingPercentage != input.PassingPercentage ||
		decoded.Status != input.Status {
		t.Fatalf("retried body decoded to %+v, want fields from %+v", decoded, *input)
	}
}

func TestDefaultLocalProviderPublishSmiResults_PersistsWithGeneratedUUID(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&SmiResultWithID{}); err != nil {
		t.Fatalf("automigrate SmiResultWithID: %v", err)
	}

	p := &DefaultLocalProvider{
		SmiResultPersister: &SMIResultsPersister{DB: &database.Handler{DB: db}},
	}

	seen := map[uuid.UUID]bool{}
	for _, tc := range []struct {
		name  string
		token string
		mesh  string
	}{
		{name: "arbitrary token ignored", token: "unused-token", mesh: "linkerd"},
		{name: "blank token ignored", token: "", mesh: "istio"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := &SmiResult{
				MeshName:          tc.mesh,
				MeshVersion:       "1.20",
				CasesPassed:       "5",
				PassingPercentage: "100",
				Status:            "passed",
			}
			gotID, err := p.PublishSmiResults(tc.token, input)
			if err != nil {
				t.Fatalf("PublishSmiResults failed: %v", err)
			}
			parsedID, err := uuid.FromString(gotID)
			if err != nil || parsedID == uuid.Nil {
				t.Fatalf("expected valid non-nil UUID, got %q (err=%v)", gotID, err)
			}
			if seen[parsedID] {
				t.Fatalf("expected distinct generated UUID, got duplicate %s", parsedID)
			}
			seen[parsedID] = true
			if input.ID != parsedID {
				t.Fatalf("input.ID = %s, want %s", input.ID, parsedID)
			}

			var stored SmiResultWithID
			if err := db.Model(&SmiResultWithID{}).Where("id = ?", parsedID).First(&stored).Error; err != nil {
				t.Fatalf("load persisted SMI result %s: %v", parsedID, err)
			}
			if stored.ID != parsedID ||
				stored.MeshName != input.MeshName ||
				stored.MeshVersion != input.MeshVersion ||
				stored.CasesPassed != input.CasesPassed ||
				stored.PassingPercentage != input.PassingPercentage ||
				stored.Status != input.Status {
				t.Fatalf("persisted row = %+v, want ID=%s and fields from %+v", stored, parsedID, *input)
			}
		})
	}
}
