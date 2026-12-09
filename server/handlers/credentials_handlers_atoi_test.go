package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/meshery/meshery/server/models"
)

func TestGetUserCredentialsHandler_InvalidNumericParams(t *testing.T) {
	tests := []struct {
		name       string
		query      string
		wantInBody string
	}{
		{
			name:       "non-numeric page",
			query:      "?page=abc",
			wantInBody: "invalid page parameter",
		},
		{
			name:       "empty page",
			query:      "?page=",
			wantInBody: "invalid page parameter",
		},
		{
			name:       "non-numeric pageSize",
			query:      "?pageSize=xyz",
			wantInBody: "invalid pageSize parameter",
		},
		{
			name:       "empty pageSize",
			query:      "?pageSize=",
			wantInBody: "invalid pageSize parameter",
		},
		{
			name:       "non-numeric legacy page_size",
			query:      "?page_size=xyz",
			wantInBody: "invalid pageSize parameter",
		},
	}

	h := &Handler{}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/user/credentials"+tc.query, nil)
			rec := httptest.NewRecorder()

			h.GetUserCredentials(rec, req, &models.Preference{}, &models.User{}, &models.DefaultLocalProvider{})

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected status %d, got %d (body: %s)", http.StatusBadRequest, rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), tc.wantInBody) {
				t.Fatalf("expected body to contain %q, got %q", tc.wantInBody, rec.Body.String())
			}
		})
	}
}
