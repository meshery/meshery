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

	for _, body := range []string{`{}`, `{"kind":" "}`, `{"kind":"kubernetes","status":"bogus"}`} {
		rec := httptest.NewRecorder()
		h.SaveConnection(rec, httptest.NewRequest(http.MethodPost, "/api/integrations/connections", strings.NewReader(body)), nil, user, provider)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("create %s = %d, want 400", body, rec.Code)
		}
	}

	req := httptest.NewRequest(http.MethodPut, "/api/integrations/connections/"+id, strings.NewReader(`{"status":"bogus"}`))
	rec := httptest.NewRecorder()
	h.UpdateConnectionById(rec, mux.SetURLVars(req, map[string]string{"connectionId": id}), nil, user, provider)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("update with unknown status = %d, want 400", rec.Code)
	}
}
