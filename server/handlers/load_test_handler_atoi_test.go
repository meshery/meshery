package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
)

type stubLoadTestProvider struct {
	*models.DefaultLocalProvider
}

func (s *stubLoadTestProvider) GetPerformanceProfile(_ *http.Request, _ string) ([]byte, error) {
	return []byte(`{}`), nil
}

func TestLoadTestHandler_InvalidNumericParams(t *testing.T) {
	tests := []struct {
		name       string
		query      string
		wantInBody string
	}{
		{
			name:       "non-numeric t",
			query:      "?name=test&url=http://example.com&t=abc",
			wantInBody: "invalid t (duration) parameter",
		},
		{
			name:       "empty t",
			query:      "?name=test&url=http://example.com&t=",
			wantInBody: "invalid t (duration) parameter",
		},
		{
			name:       "zero t",
			query:      "?name=test&url=http://example.com&t=0",
			wantInBody: "invalid t (duration) parameter",
		},
		{
			name:       "negative t",
			query:      "?name=test&url=http://example.com&t=-5",
			wantInBody: "invalid t (duration) parameter",
		},
		{
			name:       "non-numeric c",
			query:      "?name=test&url=http://example.com&c=xyz",
			wantInBody: "invalid c (concurrency) parameter",
		},
		{
			name:       "empty c",
			query:      "?name=test&url=http://example.com&c=",
			wantInBody: "invalid c (concurrency) parameter",
		},
		{
			name:       "zero c",
			query:      "?name=test&url=http://example.com&c=0",
			wantInBody: "invalid c (concurrency) parameter",
		},
		{
			name:       "negative c",
			query:      "?name=test&url=http://example.com&c=-2",
			wantInBody: "invalid c (concurrency) parameter",
		},
	}

	h := &Handler{}
	provider := &stubLoadTestProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/perf/profile"+tc.query, nil)
			req = mux.SetURLVars(req, map[string]string{"id": "00000000-0000-0000-0000-000000000001"})
			rec := httptest.NewRecorder()

			h.LoadTestHandler(rec, req, &models.Preference{}, &models.User{}, provider)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected status %d, got %d (body: %s)", http.StatusBadRequest, rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), tc.wantInBody) {
				t.Fatalf("expected body to contain %q, got %q", tc.wantInBody, rec.Body.String())
			}
		})
	}
}
