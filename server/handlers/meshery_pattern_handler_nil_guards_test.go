package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/models/events"
)

func TestPatternPOST_NilUser_ReturnsUnauthorized(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)

	req := httptest.NewRequest(http.MethodPost, "/api/pattern", strings.NewReader(`{}`))
	rec := httptest.NewRecorder()

	h.handlePatternPOST(rec, req, nil, nil, provider)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized for nil user, got %d", rec.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshaling error response: %v", err)
	}
	if body["error"] != "user unauthorized" {
		t.Fatalf("expected 'user unauthorized', got %q", body["error"])
	}
}

func TestPatternPOST_NilProvider_ReturnsInternalServerError(t *testing.T) {
	h, _ := newDeleteConnectionFixture(t)
	authUser := &models.User{ID: uuid.Must(uuid.NewV4())}

	req := httptest.NewRequest(http.MethodPost, "/api/pattern", strings.NewReader(`{}`))
	rec := httptest.NewRecorder()

	h.handlePatternPOST(rec, req, nil, authUser, nil)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 InternalServerError for nil provider, got %d", rec.Code)
	}
	decoded := decodeErrorBody(t, rec.Body.Bytes())
	if decoded.Code != ErrNilProviderCode {
		t.Fatalf("expected %s, got %s", ErrNilProviderCode, decoded.Code)
	}
}

func TestPatternPOST_NilSystemID_DoesNotPanic(t *testing.T) {
	fixture := newPatternPOSTFixture(t)
	fixture.h.SystemID = nil
	authUser := &models.User{ID: uuid.Must(uuid.NewV4())}

	body := `{"name":"demo","pattern_file":"name: demo\nversion: 0.0.1\n"}`
	req := httptest.NewRequest(http.MethodPost, "/api/pattern", strings.NewReader(body))
	rec := httptest.NewRecorder()

	fixture.h.handlePatternPOST(rec, req, nil, authUser, fixture.provider)

	if rec.Code != http.StatusOK && rec.Code != http.StatusBadRequest && rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 200, 400, or 500, got %d", rec.Code)
	}
}

func TestGetMesheryPatternsHandler_NilProvider_ReturnsInternalServerError(t *testing.T) {
	h, _ := newDeleteConnectionFixture(t)

	req := httptest.NewRequest(http.MethodGet, "/api/pattern", nil)
	rec := httptest.NewRecorder()

	h.GetMesheryPatternsHandler(rec, req, nil, nil, nil)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 InternalServerError for nil provider, got %d", rec.Code)
	}
	decoded := decodeErrorBody(t, rec.Body.Bytes())
	if decoded.Code != ErrNilProviderCode {
		t.Fatalf("expected %s, got %s", ErrNilProviderCode, decoded.Code)
	}
}

func TestGetCatalogMesheryPatternsHandler_NilProvider_ReturnsInternalServerError(t *testing.T) {
	h, _ := newDeleteConnectionFixture(t)

	req := httptest.NewRequest(http.MethodGet, "/api/pattern/catalog", nil)
	rec := httptest.NewRecorder()

	h.GetCatalogMesheryPatternsHandler(rec, req, nil, nil, nil)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 InternalServerError for nil provider, got %d", rec.Code)
	}
	decoded := decodeErrorBody(t, rec.Body.Bytes())
	if decoded.Code != ErrNilProviderCode {
		t.Fatalf("expected %s, got %s", ErrNilProviderCode, decoded.Code)
	}
}

func TestDeleteMesheryPatternHandler_NilUser_ReturnsUnauthorized(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)
	patID := uuid.Must(uuid.NewV4())

	req := httptest.NewRequest(http.MethodDelete, "/api/pattern/"+patID.String(), nil)
	req = mux.SetURLVars(req, map[string]string{"id": patID.String()})
	rec := httptest.NewRecorder()

	h.DeleteMesheryPatternHandler(rec, req, nil, nil, provider)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized for nil user, got %d", rec.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshaling error response: %v", err)
	}
	if body["error"] != "user unauthorized" {
		t.Fatalf("expected 'user unauthorized', got %q", body["error"])
	}
}

func TestDeleteMesheryPatternHandler_NilProvider_ReturnsInternalServerError(t *testing.T) {
	h, _ := newDeleteConnectionFixture(t)
	patID := uuid.Must(uuid.NewV4())
	authUser := &models.User{ID: uuid.Must(uuid.NewV4())}

	req := httptest.NewRequest(http.MethodDelete, "/api/pattern/"+patID.String(), nil)
	req = mux.SetURLVars(req, map[string]string{"id": patID.String()})
	rec := httptest.NewRecorder()

	h.DeleteMesheryPatternHandler(rec, req, nil, authUser, nil)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 InternalServerError for nil provider, got %d", rec.Code)
	}
	decoded := decodeErrorBody(t, rec.Body.Bytes())
	if decoded.Code != ErrNilProviderCode {
		t.Fatalf("expected %s, got %s", ErrNilProviderCode, decoded.Code)
	}
}

func TestDownloadMesheryPatternHandler_NilUser_ReturnsUnauthorized(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)
	patID := uuid.Must(uuid.NewV4())

	req := httptest.NewRequest(http.MethodGet, "/api/pattern/download/"+patID.String(), nil)
	req = mux.SetURLVars(req, map[string]string{"id": patID.String()})
	rec := httptest.NewRecorder()

	h.DownloadMesheryPatternHandler(rec, req, nil, nil, provider)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized for nil user, got %d", rec.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshaling error response: %v", err)
	}
	if body["error"] != "user unauthorized" {
		t.Fatalf("expected 'user unauthorized', got %q", body["error"])
	}
}

func TestDownloadMesheryPatternHandler_NilProvider_ReturnsInternalServerError(t *testing.T) {
	h, _ := newDeleteConnectionFixture(t)
	patID := uuid.Must(uuid.NewV4())
	authUser := &models.User{ID: uuid.Must(uuid.NewV4())}

	req := httptest.NewRequest(http.MethodGet, "/api/pattern/download/"+patID.String(), nil)
	req = mux.SetURLVars(req, map[string]string{"id": patID.String()})
	rec := httptest.NewRecorder()

	h.DownloadMesheryPatternHandler(rec, req, nil, authUser, nil)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 InternalServerError for nil provider, got %d", rec.Code)
	}
	decoded := decodeErrorBody(t, rec.Body.Bytes())
	if decoded.Code != ErrNilProviderCode {
		t.Fatalf("expected %s, got %s", ErrNilProviderCode, decoded.Code)
	}
}

func TestPublishCatalogPatternHandler_NilUser_ReturnsUnauthorized(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)

	req := httptest.NewRequest(http.MethodPost, "/api/pattern/catalog/publish", strings.NewReader(`{}`))
	rec := httptest.NewRecorder()

	h.PublishCatalogPatternHandler(rec, req, nil, nil, provider)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized for nil user, got %d", rec.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshaling error response: %v", err)
	}
	if body["error"] != "user unauthorized" {
		t.Fatalf("expected 'user unauthorized', got %q", body["error"])
	}
}

func TestPublishCatalogPatternHandler_NilProvider_ReturnsInternalServerError(t *testing.T) {
	h, _ := newDeleteConnectionFixture(t)
	authUser := &models.User{ID: uuid.Must(uuid.NewV4())}

	req := httptest.NewRequest(http.MethodPost, "/api/pattern/catalog/publish", strings.NewReader(`{}`))
	rec := httptest.NewRecorder()

	h.PublishCatalogPatternHandler(rec, req, nil, authUser, nil)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 InternalServerError for nil provider, got %d", rec.Code)
	}
	decoded := decodeErrorBody(t, rec.Body.Bytes())
	if decoded.Code != ErrNilProviderCode {
		t.Fatalf("expected %s, got %s", ErrNilProviderCode, decoded.Code)
	}
}

func TestUnPublishCatalogPatternHandler_NilUser_ReturnsUnauthorized(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)

	req := httptest.NewRequest(http.MethodPost, "/api/pattern/catalog/unpublish", strings.NewReader(`{}`))
	rec := httptest.NewRecorder()

	h.UnPublishCatalogPatternHandler(rec, req, nil, nil, provider)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized for nil user, got %d", rec.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshaling error response: %v", err)
	}
	if body["error"] != "user unauthorized" {
		t.Fatalf("expected 'user unauthorized', got %q", body["error"])
	}
}

func TestUnPublishCatalogPatternHandler_NilProvider_ReturnsInternalServerError(t *testing.T) {
	h, _ := newDeleteConnectionFixture(t)
	authUser := &models.User{ID: uuid.Must(uuid.NewV4())}

	req := httptest.NewRequest(http.MethodPost, "/api/pattern/catalog/unpublish", strings.NewReader(`{}`))
	rec := httptest.NewRecorder()

	h.UnPublishCatalogPatternHandler(rec, req, nil, authUser, nil)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 InternalServerError for nil provider, got %d", rec.Code)
	}
	decoded := decodeErrorBody(t, rec.Body.Bytes())
	if decoded.Code != ErrNilProviderCode {
		t.Fatalf("expected %s, got %s", ErrNilProviderCode, decoded.Code)
	}
}

func TestDeleteMultiMesheryPatternsHandler_NilProvider_ReturnsInternalServerError(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")
	authUser := &models.User{ID: uuid.Must(uuid.NewV4())}

	req := httptest.NewRequest(http.MethodDelete, "/api/pattern/delete", strings.NewReader(`{}`))
	rec := httptest.NewRecorder()

	h.DeleteMultiMesheryPatternsHandler(rec, req, nil, authUser, nil)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 InternalServerError for nil provider, got %d", rec.Code)
	}
	decoded := decodeErrorBody(t, rec.Body.Bytes())
	if decoded.Code != ErrNilProviderCode {
		t.Fatalf("expected %s, got %s", ErrNilProviderCode, decoded.Code)
	}
}

func TestGetMesheryPatternHandler_NilUser_ReturnsUnauthorized(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)
	patID := uuid.Must(uuid.NewV4())

	req := httptest.NewRequest(http.MethodGet, "/api/pattern/"+patID.String(), nil)
	req = mux.SetURLVars(req, map[string]string{"id": patID.String()})
	rec := httptest.NewRecorder()

	h.GetMesheryPatternHandler(rec, req, nil, nil, provider)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized for nil user, got %d", rec.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshaling error response: %v", err)
	}
	if body["error"] != "user unauthorized" {
		t.Fatalf("expected 'user unauthorized', got %q", body["error"])
	}
}

func TestGetMesheryPatternHandler_NilProvider_ReturnsInternalServerError(t *testing.T) {
	h, _ := newDeleteConnectionFixture(t)
	patID := uuid.Must(uuid.NewV4())
	authUser := &models.User{ID: uuid.Must(uuid.NewV4())}

	req := httptest.NewRequest(http.MethodGet, "/api/pattern/"+patID.String(), nil)
	req = mux.SetURLVars(req, map[string]string{"id": patID.String()})
	rec := httptest.NewRecorder()

	h.GetMesheryPatternHandler(rec, req, nil, authUser, nil)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 InternalServerError for nil provider, got %d", rec.Code)
	}
	decoded := decodeErrorBody(t, rec.Body.Bytes())
	if decoded.Code != ErrNilProviderCode {
		t.Fatalf("expected %s, got %s", ErrNilProviderCode, decoded.Code)
	}
}

func TestHandlePatternUpdate_NilUser_ReturnsUnauthorized(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)

	req := httptest.NewRequest(http.MethodPut, "/api/pattern", strings.NewReader(`{}`))
	rec := httptest.NewRecorder()

	h.handlePatternUpdate(rec, req, nil, nil, provider)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized for nil user, got %d", rec.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshaling error response: %v", err)
	}
	if body["error"] != "user unauthorized" {
		t.Fatalf("expected 'user unauthorized', got %q", body["error"])
	}
}

func TestHandlePatternUpdate_NilProvider_ReturnsInternalServerError(t *testing.T) {
	h, _ := newDeleteConnectionFixture(t)
	authUser := &models.User{ID: uuid.Must(uuid.NewV4())}

	req := httptest.NewRequest(http.MethodPut, "/api/pattern", strings.NewReader(`{}`))
	rec := httptest.NewRecorder()

	h.handlePatternUpdate(rec, req, nil, authUser, nil)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 InternalServerError for nil provider, got %d", rec.Code)
	}
	decoded := decodeErrorBody(t, rec.Body.Bytes())
	if decoded.Code != ErrNilProviderCode {
		t.Fatalf("expected %s, got %s", ErrNilProviderCode, decoded.Code)
	}
}

func TestHandlePatternUpdate_NilSystemID_DoesNotPanic(t *testing.T) {
	fixture := newPatternPOSTFixture(t)
	fixture.h.SystemID = nil
	authUser := &models.User{ID: uuid.Must(uuid.NewV4())}

	req := httptest.NewRequest(http.MethodPut, "/api/pattern", strings.NewReader(`{}`))
	rec := httptest.NewRecorder()

	fixture.h.handlePatternUpdate(rec, req, nil, authUser, fixture.provider)

	// Token retrieval fails without token, but must not panic on nil SystemID
	if rec.Code != http.StatusOK && rec.Code != http.StatusBadRequest && rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 200, 400, or 500, got %d", rec.Code)
	}
}

func TestDownloadMesheryPatternHandler_NilSystemID_DoesNotPanic(t *testing.T) {
	fixture := newPatternPOSTFixture(t)
	fixture.h.SystemID = nil
	authUser := &models.User{ID: uuid.Must(uuid.NewV4())}

	patID := uuid.Must(uuid.NewV4())

	req := httptest.NewRequest(http.MethodGet, "/api/pattern/download/"+patID.String(), nil)
	req = mux.SetURLVars(req, map[string]string{"id": patID.String()})
	rec := httptest.NewRecorder()

	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("DownloadMesheryPatternHandler panicked with nil SystemID: %v", r)
		}
	}()

	fixture.h.DownloadMesheryPatternHandler(rec, req, nil, authUser, fixture.provider)

	if rec.Code == http.StatusBadRequest {
		t.Fatalf("expected the handler to reach the nil-SystemID path, got 400 Bad Request (route id not set?)")
	}
}

func TestGetMesheryPatternHandler_NilSystemID_DoesNotPanic(t *testing.T) {
	fixture := newPatternPOSTFixture(t)
	fixture.h.SystemID = nil
	authUser := &models.User{ID: uuid.Must(uuid.NewV4())}

	patID := uuid.Must(uuid.NewV4())

	req := httptest.NewRequest(http.MethodGet, "/api/pattern/"+patID.String(), nil)
	req = mux.SetURLVars(req, map[string]string{"id": patID.String()})
	rec := httptest.NewRecorder()

	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("GetMesheryPatternHandler panicked with nil SystemID: %v", r)
		}
	}()

	fixture.h.GetMesheryPatternHandler(rec, req, nil, authUser, fixture.provider)

	if rec.Code == http.StatusBadRequest {
		t.Fatalf("expected the handler to reach the nil-SystemID path, got 400 Bad Request (route id not set?)")
	}
}

func TestCloneMesheryPatternHandler_NilProvider_ReturnsInternalServerError(t *testing.T) {
	h, _ := newDeleteConnectionFixture(t)
	patID := uuid.Must(uuid.NewV4())
	authUser := &models.User{ID: uuid.Must(uuid.NewV4())}

	req := httptest.NewRequest(http.MethodPost, "/api/pattern/clone/"+patID.String(), strings.NewReader(`{"name":"cloned"}`))
	req = mux.SetURLVars(req, map[string]string{"id": patID.String()})
	rec := httptest.NewRecorder()

	h.CloneMesheryPatternHandler(rec, req, nil, authUser, nil)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 InternalServerError for nil provider, got %d", rec.Code)
	}
	decoded := decodeErrorBody(t, rec.Body.Bytes())
	if decoded.Code != ErrNilProviderCode {
		t.Fatalf("expected %s, got %s", ErrNilProviderCode, decoded.Code)
	}
}

func TestGetMesheryPatternSourceHandler_NilUser_ReturnsUnauthorized(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)
	patID := uuid.Must(uuid.NewV4())

	req := httptest.NewRequest(http.MethodGet, "/api/pattern/download/"+patID.String()+"/k8smanifest", nil)
	req = mux.SetURLVars(req, map[string]string{"id": patID.String(), "sourcetype": "k8smanifest"})
	rec := httptest.NewRecorder()

	h.GetMesheryPatternSourceHandler(rec, req, nil, nil, provider)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized for nil user, got %d", rec.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshaling error response: %v", err)
	}
	if body["error"] != "user unauthorized" {
		t.Fatalf("expected 'user unauthorized', got %q", body["error"])
	}
}

func TestGetMesheryPatternSourceHandler_NilProvider_ReturnsInternalServerError(t *testing.T) {
	h, _ := newDeleteConnectionFixture(t)
	patID := uuid.Must(uuid.NewV4())
	authUser := &models.User{ID: uuid.Must(uuid.NewV4())}

	req := httptest.NewRequest(http.MethodGet, "/api/pattern/download/"+patID.String()+"/k8smanifest", nil)
	req = mux.SetURLVars(req, map[string]string{"id": patID.String(), "sourcetype": "k8smanifest"})
	rec := httptest.NewRecorder()

	h.GetMesheryPatternSourceHandler(rec, req, nil, authUser, nil)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 InternalServerError for nil provider, got %d", rec.Code)
	}
	decoded := decodeErrorBody(t, rec.Body.Bytes())
	if decoded.Code != ErrNilProviderCode {
		t.Fatalf("expected %s, got %s", ErrNilProviderCode, decoded.Code)
	}
}

func TestPublishCatalogPatternHandler_NullBody_ReturnsBadRequest(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)
	authUser := &models.User{ID: uuid.Must(uuid.NewV4())}

	ctx := context.WithValue(context.Background(), models.TokenCtxKey, "fake-token")
	req := httptest.NewRequest(http.MethodPost, "/api/pattern/catalog/publish", strings.NewReader("null")).WithContext(ctx)
	rec := httptest.NewRecorder()

	h.PublishCatalogPatternHandler(rec, req, nil, authUser, provider)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 Bad Request, got %d", rec.Code)
	}
}

func TestUnPublishCatalogPatternHandler_NullBody_ReturnsBadRequest(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)
	authUser := &models.User{ID: uuid.Must(uuid.NewV4())}

	ctx := context.WithValue(context.Background(), models.TokenCtxKey, "fake-token")
	req := httptest.NewRequest(http.MethodDelete, "/api/pattern/catalog/unpublish", strings.NewReader("null")).WithContext(ctx)
	rec := httptest.NewRecorder()

	h.UnPublishCatalogPatternHandler(rec, req, nil, authUser, provider)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 Bad Request, got %d", rec.Code)
	}
}

type stubRawPatternProvider struct {
	*models.DefaultLocalProvider
	resp            []byte
	saveErr         error
	persistedEvents []events.Event
}

func (s *stubRawPatternProvider) GetProviderToken(*http.Request) (string, error) {
	return "test-token", nil
}

func (s *stubRawPatternProvider) GetMesheryPattern(*http.Request, string, string) ([]byte, error) {
	return s.resp, nil
}

func (s *stubRawPatternProvider) SaveMesheryPattern(string, *models.MesheryPattern) ([]byte, error) {
	return s.resp, s.saveErr
}

func (s *stubRawPatternProvider) PersistEvent(event events.Event, _ string) (models.PersistedEvent, error) {
	s.persistedEvents = append(s.persistedEvents, event)
	return models.PersistedEvent{}, nil
}

func TestDownloadMesheryPatternHandler_NullAndMissingID(t *testing.T) {
	t.Run("json null returns 404 without panic", func(t *testing.T) {
		h, base := newDeleteConnectionFixture(t)
		prov := &stubRawPatternProvider{DefaultLocalProvider: base, resp: []byte("null")}
		authUser := &models.User{ID: uuid.Must(uuid.NewV4())}
		patID := uuid.Must(uuid.NewV4())

		req := httptest.NewRequest(http.MethodGet, "/api/pattern/download/"+patID.String(), nil)
		req = mux.SetURLVars(req, map[string]string{"id": patID.String()})
		rec := httptest.NewRecorder()

		h.DownloadMesheryPatternHandler(rec, req, nil, authUser, prov)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404 Not Found for null pattern, got %d (body: %s)", rec.Code, rec.Body.String())
		}
		decoded := decodeErrorBody(t, rec.Body.Bytes())
		if decoded.Code != ErrGetPatternCode {
			t.Fatalf("expected %s, got %s", ErrGetPatternCode, decoded.Code)
		}
		if len(prov.persistedEvents) != 0 {
			t.Fatalf("expected no persisted events on early 404, got %d", len(prov.persistedEvents))
		}
	})

	t.Run("json null with nil logger returns 404 without panic", func(t *testing.T) {
		h, base := newDeleteConnectionFixture(t)
		h.log = nil
		prov := &stubRawPatternProvider{DefaultLocalProvider: base, resp: []byte("null")}
		authUser := &models.User{ID: uuid.Must(uuid.NewV4())}
		patID := uuid.Must(uuid.NewV4())

		req := httptest.NewRequest(http.MethodGet, "/api/pattern/download/"+patID.String(), nil)
		req = mux.SetURLVars(req, map[string]string{"id": patID.String()})
		rec := httptest.NewRecorder()

		h.DownloadMesheryPatternHandler(rec, req, nil, authUser, prov)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404 Not Found for null pattern with nil logger, got %d (body: %s)", rec.Code, rec.Body.String())
		}
		decoded := decodeErrorBody(t, rec.Body.Bytes())
		if decoded.Code != ErrGetPatternCode {
			t.Fatalf("expected %s, got %s", ErrGetPatternCode, decoded.Code)
		}
	})

	t.Run("empty object missing id falls back to path uuid", func(t *testing.T) {
		h, base := newDeleteConnectionFixture(t)
		prov := &stubRawPatternProvider{DefaultLocalProvider: base, resp: []byte("{}")}
		authUser := &models.User{ID: uuid.Must(uuid.NewV4())}
		patID := uuid.Must(uuid.NewV4())

		req := httptest.NewRequest(http.MethodGet, "/api/pattern/download/"+patID.String(), nil)
		req = mux.SetURLVars(req, map[string]string{"id": patID.String()})
		rec := httptest.NewRecorder()

		h.DownloadMesheryPatternHandler(rec, req, nil, authUser, prov)

		if len(prov.persistedEvents) == 0 {
			t.Fatalf("expected download event to be persisted using fallback path UUID")
		}
		if prov.persistedEvents[0].ActedUpon != patID {
			t.Fatalf("expected download event ActedUpon to fall back to %s, got %s", patID, prov.persistedEvents[0].ActedUpon)
		}
	})
}

func TestGetMesheryPatternHandler_NullAndMissingID(t *testing.T) {
	t.Run("json null returns 404 without panic", func(t *testing.T) {
		h, base := newDeleteConnectionFixture(t)
		prov := &stubRawPatternProvider{DefaultLocalProvider: base, resp: []byte("null")}
		authUser := &models.User{ID: uuid.Must(uuid.NewV4())}
		patID := uuid.Must(uuid.NewV4())

		req := httptest.NewRequest(http.MethodGet, "/api/pattern/"+patID.String(), nil)
		req = mux.SetURLVars(req, map[string]string{"id": patID.String()})
		rec := httptest.NewRecorder()

		h.GetMesheryPatternHandler(rec, req, nil, authUser, prov)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404 Not Found for null pattern, got %d (body: %s)", rec.Code, rec.Body.String())
		}
		decoded := decodeErrorBody(t, rec.Body.Bytes())
		if decoded.Code != ErrGetPatternCode {
			t.Fatalf("expected %s, got %s", ErrGetPatternCode, decoded.Code)
		}
		if len(prov.persistedEvents) != 0 {
			t.Fatalf("expected no persisted events on early 404, got %d", len(prov.persistedEvents))
		}
	})

	t.Run("json null with nil logger returns 404 without panic", func(t *testing.T) {
		h, base := newDeleteConnectionFixture(t)
		h.log = nil
		prov := &stubRawPatternProvider{DefaultLocalProvider: base, resp: []byte("null")}
		authUser := &models.User{ID: uuid.Must(uuid.NewV4())}
		patID := uuid.Must(uuid.NewV4())

		req := httptest.NewRequest(http.MethodGet, "/api/pattern/"+patID.String(), nil)
		req = mux.SetURLVars(req, map[string]string{"id": patID.String()})
		rec := httptest.NewRecorder()

		h.GetMesheryPatternHandler(rec, req, nil, authUser, prov)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404 Not Found for null pattern with nil logger, got %d (body: %s)", rec.Code, rec.Body.String())
		}
		decoded := decodeErrorBody(t, rec.Body.Bytes())
		if decoded.Code != ErrGetPatternCode {
			t.Fatalf("expected %s, got %s", ErrGetPatternCode, decoded.Code)
		}
	})

	t.Run("empty object missing id falls back to path uuid", func(t *testing.T) {
		h, base := newDeleteConnectionFixture(t)
		prov := &stubRawPatternProvider{DefaultLocalProvider: base, resp: []byte("{}")}
		authUser := &models.User{ID: uuid.Must(uuid.NewV4())}
		patID := uuid.Must(uuid.NewV4())

		req := httptest.NewRequest(http.MethodGet, "/api/pattern/"+patID.String(), nil)
		req = mux.SetURLVars(req, map[string]string{"id": patID.String()})
		rec := httptest.NewRecorder()

		h.GetMesheryPatternHandler(rec, req, nil, authUser, prov)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK for empty pattern object, got %d (body: %s)", rec.Code, rec.Body.String())
		}
		var got models.MesheryPattern
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("unmarshaling response body: %v", err)
		}
		if got.ID == nil || *got.ID != patID {
			t.Fatalf("expected response pattern ID to fall back to %s, got %v", patID, got.ID)
		}
	})
}

func TestHandlePatternUpdate_MissingRequestID(t *testing.T) {
	t.Run("uses persisted ID from response when provider does not mutate input", func(t *testing.T) {
		h, base := newDeleteConnectionFixture(t)
		savedID := uuid.Must(uuid.NewV4())
		respBody := `[{"id":"` + savedID.String() + `","name":"test","patternFile":"name: test\n"}]`
		prov := &stubRawPatternProvider{DefaultLocalProvider: base, resp: []byte(respBody)}
		authUser := &models.User{ID: uuid.Must(uuid.NewV4())}

		body := `{"patternData":{"name":"test","patternFile":"name: test\n"}}`
		req := httptest.NewRequest(http.MethodPut, "/api/pattern/Design", strings.NewReader(body))
		req = mux.SetURLVars(req, map[string]string{"sourcetype": "Design"})
		rec := httptest.NewRecorder()

		h.DesignFileRequestHandlerWithSourceType(rec, req, nil, authUser, prov)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d (body: %s)", rec.Code, rec.Body.String())
		}
		if len(prov.persistedEvents) == 0 {
			t.Fatalf("expected update event to be persisted")
		}
		if prov.persistedEvents[0].ActedUpon != savedID {
			t.Fatalf("expected update event ActedUpon %s, got %s", savedID, prov.persistedEvents[0].ActedUpon)
		}
	})

	t.Run("falls back to userID when neither request nor response carries an ID", func(t *testing.T) {
		h, base := newDeleteConnectionFixture(t)
		respBody := `[{"name":"test","patternFile":"name: test\n"}]`
		prov := &stubRawPatternProvider{DefaultLocalProvider: base, resp: []byte(respBody)}
		authUser := &models.User{ID: uuid.Must(uuid.NewV4())}

		body := `{"patternData":{"name":"test","patternFile":"name: test\n"}}`
		req := httptest.NewRequest(http.MethodPut, "/api/pattern/Design", strings.NewReader(body))
		req = mux.SetURLVars(req, map[string]string{"sourcetype": "Design"})
		rec := httptest.NewRecorder()

		h.DesignFileRequestHandlerWithSourceType(rec, req, nil, authUser, prov)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d (body: %s)", rec.Code, rec.Body.String())
		}
		if len(prov.persistedEvents) == 0 {
			t.Fatalf("expected update event to be persisted")
		}
		if prov.persistedEvents[0].ActedUpon != authUser.ID {
			t.Fatalf("expected update event ActedUpon to fall back to userID %s, got %s", authUser.ID, prov.persistedEvents[0].ActedUpon)
		}
	})

	t.Run("falls back to userID when request carries zero UUID and response has no ID", func(t *testing.T) {
		h, base := newDeleteConnectionFixture(t)
		respBody := `[{"name":"test","patternFile":"name: test\n"}]`
		prov := &stubRawPatternProvider{DefaultLocalProvider: base, resp: []byte(respBody)}
		authUser := &models.User{ID: uuid.Must(uuid.NewV4())}

		body := `{"patternData":{"id":"` + uuid.Nil.String() + `","name":"test","patternFile":"name: test\n"}}`
		req := httptest.NewRequest(http.MethodPut, "/api/pattern/Design", strings.NewReader(body))
		req = mux.SetURLVars(req, map[string]string{"sourcetype": "Design"})
		rec := httptest.NewRecorder()

		h.DesignFileRequestHandlerWithSourceType(rec, req, nil, authUser, prov)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d (body: %s)", rec.Code, rec.Body.String())
		}
		if len(prov.persistedEvents) == 0 {
			t.Fatalf("expected update event to be persisted")
		}
		if prov.persistedEvents[0].ActedUpon != authUser.ID {
			t.Fatalf("expected update event ActedUpon to fall back to userID %s, got %s", authUser.ID, prov.persistedEvents[0].ActedUpon)
		}
	})

	t.Run("falls back to userID when request and response carry zero UUID", func(t *testing.T) {
		h, base := newDeleteConnectionFixture(t)
		respBody := `[{"id":"` + uuid.Nil.String() + `","name":"test","patternFile":"name: test\n"}]`
		prov := &stubRawPatternProvider{DefaultLocalProvider: base, resp: []byte(respBody)}
		authUser := &models.User{ID: uuid.Must(uuid.NewV4())}

		body := `{"patternData":{"id":"` + uuid.Nil.String() + `","name":"test","patternFile":"name: test\n"}}`
		req := httptest.NewRequest(http.MethodPut, "/api/pattern/Design", strings.NewReader(body))
		req = mux.SetURLVars(req, map[string]string{"sourcetype": "Design"})
		rec := httptest.NewRecorder()

		h.DesignFileRequestHandlerWithSourceType(rec, req, nil, authUser, prov)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d (body: %s)", rec.Code, rec.Body.String())
		}
		if len(prov.persistedEvents) == 0 {
			t.Fatalf("expected update event to be persisted")
		}
		if prov.persistedEvents[0].ActedUpon != authUser.ID {
			t.Fatalf("expected update event ActedUpon to fall back to userID %s, got %s", authUser.ID, prov.persistedEvents[0].ActedUpon)
		}
	})

	t.Run("keeps request ID when response carries zero UUID", func(t *testing.T) {
		h, base := newDeleteConnectionFixture(t)
		reqID := uuid.Must(uuid.NewV4())
		respBody := `[{"id":"` + uuid.Nil.String() + `","name":"test","patternFile":"name: test\n"}]`
		prov := &stubRawPatternProvider{DefaultLocalProvider: base, resp: []byte(respBody)}
		authUser := &models.User{ID: uuid.Must(uuid.NewV4())}

		body := `{"patternData":{"id":"` + reqID.String() + `","name":"test","patternFile":"name: test\n"}}`
		req := httptest.NewRequest(http.MethodPut, "/api/pattern/Design", strings.NewReader(body))
		req = mux.SetURLVars(req, map[string]string{"sourcetype": "Design"})
		rec := httptest.NewRecorder()

		h.DesignFileRequestHandlerWithSourceType(rec, req, nil, authUser, prov)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d (body: %s)", rec.Code, rec.Body.String())
		}
		if len(prov.persistedEvents) == 0 {
			t.Fatalf("expected update event to be persisted")
		}
		if prov.persistedEvents[0].ActedUpon != reqID {
			t.Fatalf("expected update event ActedUpon %s, got %s", reqID, prov.persistedEvents[0].ActedUpon)
		}
	})

	t.Run("falls back to userID on save error when request carries zero UUID", func(t *testing.T) {
		h, base := newDeleteConnectionFixture(t)
		prov := &stubRawPatternProvider{
			DefaultLocalProvider: base,
			saveErr:              errors.New("save failed"),
		}
		authUser := &models.User{ID: uuid.Must(uuid.NewV4())}

		body := `{"patternData":{"id":"` + uuid.Nil.String() + `","name":"test","patternFile":"name: test\n"}}`
		req := httptest.NewRequest(http.MethodPut, "/api/pattern/Design", strings.NewReader(body))
		req = mux.SetURLVars(req, map[string]string{"sourcetype": "Design"})
		rec := httptest.NewRecorder()

		h.DesignFileRequestHandlerWithSourceType(rec, req, nil, authUser, prov)

		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("expected 500 Internal Server Error, got %d (body: %s)", rec.Code, rec.Body.String())
		}
		if len(prov.persistedEvents) == 0 {
			t.Fatalf("expected error event to be persisted")
		}
		if prov.persistedEvents[0].ActedUpon != authUser.ID {
			t.Fatalf("expected error event ActedUpon to fall back to userID %s, got %s", authUser.ID, prov.persistedEvents[0].ActedUpon)
		}
	})
}

func TestHandlePatternPOST_ActedUponZeroAndMissingID(t *testing.T) {
	t.Run("falls back to userID when request carries zero UUID", func(t *testing.T) {
		h, base := newDeleteConnectionFixture(t)
		respBody := `[{"id":"` + uuid.Nil.String() + `","name":"test","patternFile":"name: test\n"}]`
		prov := &stubRawPatternProvider{DefaultLocalProvider: base, resp: []byte(respBody)}
		authUser := &models.User{ID: uuid.Must(uuid.NewV4())}

		body := `{"id":"` + uuid.Nil.String() + `","name":"test","designFile":{"name":"test","version":"0.0.1"}}`
		req := httptest.NewRequest(http.MethodPost, "/api/pattern/Design", strings.NewReader(body))
		req = mux.SetURLVars(req, map[string]string{"sourcetype": "Design"})
		rec := httptest.NewRecorder()

		h.DesignFileRequestHandlerWithSourceType(rec, req, nil, authUser, prov)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d (body: %s)", rec.Code, rec.Body.String())
		}
		if len(prov.persistedEvents) == 0 {
			t.Fatalf("expected create event to be persisted")
		}
		if prov.persistedEvents[0].ActedUpon != authUser.ID {
			t.Fatalf("expected event ActedUpon to fall back to userID %s, got %s", authUser.ID, prov.persistedEvents[0].ActedUpon)
		}
	})

	t.Run("falls back to userID when request omits ID", func(t *testing.T) {
		h, base := newDeleteConnectionFixture(t)
		respBody := `[{"id":"` + uuid.Nil.String() + `","name":"test","patternFile":"name: test\n"}]`
		prov := &stubRawPatternProvider{DefaultLocalProvider: base, resp: []byte(respBody)}
		authUser := &models.User{ID: uuid.Must(uuid.NewV4())}

		body := `{"name":"test","designFile":{"name":"test","version":"0.0.1"}}`
		req := httptest.NewRequest(http.MethodPost, "/api/pattern/Design", strings.NewReader(body))
		req = mux.SetURLVars(req, map[string]string{"sourcetype": "Design"})
		rec := httptest.NewRecorder()

		h.DesignFileRequestHandlerWithSourceType(rec, req, nil, authUser, prov)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d (body: %s)", rec.Code, rec.Body.String())
		}
		if len(prov.persistedEvents) == 0 {
			t.Fatalf("expected create event to be persisted")
		}
		if prov.persistedEvents[0].ActedUpon != authUser.ID {
			t.Fatalf("expected event ActedUpon to fall back to userID %s, got %s", authUser.ID, prov.persistedEvents[0].ActedUpon)
		}
	})

	t.Run("keeps valid non-zero request ID", func(t *testing.T) {
		h, base := newDeleteConnectionFixture(t)
		reqID := uuid.Must(uuid.NewV4())
		respBody := `[{"id":"` + reqID.String() + `","name":"test","patternFile":"name: test\n"}]`
		prov := &stubRawPatternProvider{DefaultLocalProvider: base, resp: []byte(respBody)}
		authUser := &models.User{ID: uuid.Must(uuid.NewV4())}

		body := `{"id":"` + reqID.String() + `","name":"test","designFile":{"name":"test","version":"0.0.1"}}`
		req := httptest.NewRequest(http.MethodPost, "/api/pattern/Design", strings.NewReader(body))
		req = mux.SetURLVars(req, map[string]string{"sourcetype": "Design"})
		rec := httptest.NewRecorder()

		h.DesignFileRequestHandlerWithSourceType(rec, req, nil, authUser, prov)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d (body: %s)", rec.Code, rec.Body.String())
		}
		if len(prov.persistedEvents) == 0 {
			t.Fatalf("expected create event to be persisted")
		}
		if prov.persistedEvents[0].ActedUpon != reqID {
			t.Fatalf("expected event ActedUpon %s, got %s", reqID, prov.persistedEvents[0].ActedUpon)
		}
	})

	t.Run("falls back to userID on save error when request carries zero UUID", func(t *testing.T) {
		h, base := newDeleteConnectionFixture(t)
		prov := &stubRawPatternProvider{
			DefaultLocalProvider: base,
			saveErr:              errors.New("save failed"),
		}
		authUser := &models.User{ID: uuid.Must(uuid.NewV4())}

		body := `{"id":"` + uuid.Nil.String() + `","name":"test","designFile":{"name":"test","version":"0.0.1"}}`
		req := httptest.NewRequest(http.MethodPost, "/api/pattern/Design", strings.NewReader(body))
		req = mux.SetURLVars(req, map[string]string{"sourcetype": "Design"})
		rec := httptest.NewRecorder()

		h.DesignFileRequestHandlerWithSourceType(rec, req, nil, authUser, prov)

		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("expected 500 Internal Server Error, got %d (body: %s)", rec.Code, rec.Body.String())
		}
		if len(prov.persistedEvents) == 0 {
			t.Fatalf("expected error event to be persisted")
		}
		if prov.persistedEvents[0].ActedUpon != authUser.ID {
			t.Fatalf("expected error event ActedUpon to fall back to userID %s, got %s", authUser.ID, prov.persistedEvents[0].ActedUpon)
		}
	})
}
