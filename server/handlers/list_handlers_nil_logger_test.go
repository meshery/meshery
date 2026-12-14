package handlers

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
)

// GetConnections and GetMesheryPatternsHandler guard h.log on every error
// path, so a Handler built without a logger answers with the error status
// instead of panicking.
func TestListHandlers_ErrorPathsWithNilLogger(t *testing.T) {
	user := &models.User{ID: uuid.Must(uuid.NewV4())}

	t.Run("connections: malformed query", func(t *testing.T) {
		h, provider := newDeleteConnectionFixture(t)
		h.log = nil
		rec := httptest.NewRecorder()
		h.GetConnections(rec, httptest.NewRequest(http.MethodGet, "/api/integrations/connections?search=%zz", nil), nil, user, provider)
		assertStatus(t, rec, http.StatusBadRequest)
	})

	t.Run("connections: provider failure", func(t *testing.T) {
		h, provider := newDeleteConnectionFixture(t)
		h.log = nil
		if err := provider.GenericPersister.Migrator().DropTable(&connections.Connection{}); err != nil {
			t.Fatalf("drop table: %v", err)
		}
		rec := httptest.NewRecorder()
		h.GetConnections(rec, httptest.NewRequest(http.MethodGet, "/api/integrations/connections", nil), nil, user, provider)
		assertStatus(t, rec, http.StatusInternalServerError)
	})

	t.Run("patterns: malformed query", func(t *testing.T) {
		f := newPatternPOSTFixture(t)
		f.h.log = nil
		rec := httptest.NewRecorder()
		f.h.GetMesheryPatternsHandler(rec, httptest.NewRequest(http.MethodGet, "/api/pattern?search=%zz", nil), nil, user, f.provider)
		assertStatus(t, rec, http.StatusBadRequest)
	})

	t.Run("patterns: visibility is not JSON", func(t *testing.T) {
		f := newPatternPOSTFixture(t)
		f.h.log = nil
		rec := httptest.NewRecorder()
		f.h.GetMesheryPatternsHandler(rec, httptest.NewRequest(http.MethodGet, "/api/pattern?visibility=public", nil), nil, user, f.provider)
		assertStatus(t, rec, http.StatusBadRequest)
	})
}

func assertStatus(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("status = %d, want %d; body: %s", rec.Code, want, rec.Body.String())
	}
}
