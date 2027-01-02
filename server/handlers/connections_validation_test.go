package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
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

// A kind stored with surrounding spaces would be missed by the kind filter.
func TestSaveConnection_TrimsKind(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)
	req := httptest.NewRequest(http.MethodPost, "/api/integrations/connections", strings.NewReader(`{"name":"c","kind":" kubernetes "}`))
	req = req.WithContext(context.WithValue(req.Context(), models.TokenCtxKey, "test-token"))
	rec := httptest.NewRecorder()
	h.SaveConnection(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, provider)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	var saved connections.Connection
	if err := provider.ConnectionPersister.DB.Where("name = ?", "c").First(&saved).Error; err != nil {
		t.Fatal(err)
	}
	if saved.Kind != "kubernetes" {
		t.Errorf("saved kind = %q, want %q", saved.Kind, "kubernetes")
	}
}
