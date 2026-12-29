package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"

	"github.com/meshery/meshery/server/models"
)

// Both handlers accepted any status, and create accepted an empty body
// (meshery#26911). The nil provider embed panics if a request gets through.
func TestConnectionHandlers_RejectInvalidPayload(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")
	provider := &struct{ models.Provider }{}
	user := &models.User{}
	id := uuid.Must(uuid.NewV4()).String()
	assertRejected := func(name string, rec *httptest.ResponseRecorder) {
		t.Helper()
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", name, rec.Code)
			return
		}
		if got := decodeErrorBody(t, rec.Body.Bytes()); got.Code != ErrInvalidRequestObjectCode {
			t.Errorf("%s: error code = %q, want %q", name, got.Code, ErrInvalidRequestObjectCode)
		}
	}

	for _, body := range []string{`{}`, `{"kind":" "}`, `{"kind":"kubernetes","status":"bogus"}`} {
		rec := httptest.NewRecorder()
		h.SaveConnection(rec, httptest.NewRequest(http.MethodPost, "/api/integrations/connections", strings.NewReader(body)), nil, user, provider)
		assertRejected("create "+body, rec)
	}

	req := httptest.NewRequest(http.MethodPut, "/api/integrations/connections/"+id, strings.NewReader(`{"status":"bogus"}`))
	rec := httptest.NewRecorder()
	h.UpdateConnectionById(rec, mux.SetURLVars(req, map[string]string{"connectionId": id}), nil, user, provider)
	assertRejected("update with unknown status", rec)
}
