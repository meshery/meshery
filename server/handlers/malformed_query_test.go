package handlers

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models"
)

// malformedQueries returns query strings that url.ParseQuery rejects: "%zz" is
// not a valid percent-encoding and a semicolon is no longer a separator
// (Go 1.17+). A malformed query is a client error, so the list handlers must
// answer 400, not 500. It returns a new slice on each call so no test can
// change the cases another test sees.
func malformedQueries() []string {
	return []string{"search=%zz", "page=0;x"}
}

func TestGetConnections_MalformedQuery_ReturnsBadRequest(t *testing.T) {
	for _, query := range malformedQueries() {
		t.Run(query, func(t *testing.T) {
			h, provider := newDeleteConnectionFixture(t)
			req := httptest.NewRequest(http.MethodGet, "/api/integrations/connections?"+query, nil)
			rec := httptest.NewRecorder()

			h.GetConnections(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, provider)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusBadRequest, rec.Body.String())
			}
			if got := decodeErrorBody(t, rec.Body.Bytes()).Code; got != ErrParseFormCode {
				t.Fatalf("error code = %s, want %s", got, ErrParseFormCode)
			}
			if got := rec.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
				t.Fatalf("Content-Type = %q, want a JSON error body", got)
			}
		})
	}
}

func TestGetMesheryPatternsHandler_MalformedQuery_ReturnsBadRequest(t *testing.T) {
	for _, query := range malformedQueries() {
		t.Run(query, func(t *testing.T) {
			f := newPatternPOSTFixture(t)
			req := httptest.NewRequest(http.MethodGet, "/api/pattern?"+query, nil)
			rec := httptest.NewRecorder()

			f.h.GetMesheryPatternsHandler(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, f.provider)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusBadRequest, rec.Body.String())
			}
			if got := decodeErrorBody(t, rec.Body.Bytes()).Code; got != ErrParseFormCode {
				t.Fatalf("error code = %s, want %s", got, ErrParseFormCode)
			}
			if got := rec.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
				t.Fatalf("Content-Type = %q, want a JSON error body", got)
			}
		})
	}
}
