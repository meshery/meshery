package handlers

import (
	"context"
	stderrors "errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/models/events"
)

type filterBodyLimitSpyProvider struct {
	*models.DefaultLocalProvider
	cloneCalled     bool
	publishCalled   bool
	unpublishCalled bool
	persistedEvents []events.Event
}

func (p *filterBodyLimitSpyProvider) GetProviderToken(_ *http.Request) (string, error) {
	return "test-token", nil
}

func (p *filterBodyLimitSpyProvider) PersistEvent(event events.Event, _ string) (models.PersistedEvent, error) {
	p.persistedEvents = append(p.persistedEvents, event)
	return models.PersistedEvent{Event: &event, Disposition: models.EventCreated}, nil
}

func (p *filterBodyLimitSpyProvider) CloneMesheryFilter(_ *http.Request, _ string, _ *models.MesheryCloneFilterRequestBody) ([]byte, error) {
	p.cloneCalled = true
	return []byte(`[{"name":"cloned"}]`), nil
}

func (p *filterBodyLimitSpyProvider) PublishCatalogFilter(_ *http.Request, _ *models.MesheryCatalogFilterRequestBody) ([]byte, error) {
	p.publishCalled = true
	return []byte(`{"content_name":"test-filter","status":"pending"}`), nil
}

func (p *filterBodyLimitSpyProvider) UnPublishCatalogFilter(_ *http.Request, _ *models.MesheryCatalogFilterRequestBody) ([]byte, error) {
	p.unpublishCalled = true
	return []byte(`{"content_name":"test-filter","status":"unpublished"}`), nil
}

// TestFilterMetadataHandlers_BoundedRequestBody verifies that
// CloneMesheryFilterHandler, PublishCatalogFilterHandler, and
// UnPublishCatalogFilterHandler bound request-body reads to
// maxFilterMetadataPayloadSize: an exact-limit payload is read in full and
// accepted, an oversized payload is rejected with 413, and a body read error
// returns 400.
func TestFilterMetadataHandlers_BoundedRequestBody(t *testing.T) {
	const maxBytes = maxFilterMetadataPayloadSize
	authUser := &models.User{ID: uuid.Must(uuid.NewV4())}
	filterID := uuid.Must(uuid.NewV4()).String()
	readErr := stderrors.New("read failed")

	clonePrefix := `{"name":"`
	cloneSuffix := `"}`
	cloneExact := clonePrefix + strings.Repeat("a", maxBytes-len(clonePrefix)-len(cloneSuffix)) + cloneSuffix

	catalogPrefix := `{"id":"` + filterID + `","catalogData":{"note":"`
	catalogSuffix := `"}}`
	catalogExact := catalogPrefix + strings.Repeat("a", maxBytes-len(catalogPrefix)-len(catalogSuffix)) + catalogSuffix

	cases := []struct {
		name         string
		method       string
		path         string
		exactLimit   string
		success      int
		withPathVar  bool
		expectEvent  bool
		invoke       func(h *Handler, rec *httptest.ResponseRecorder, req *http.Request, p *filterBodyLimitSpyProvider)
		providerUsed func(p *filterBodyLimitSpyProvider) bool
	}{
		{
			name:        "CloneMesheryFilterHandler",
			method:      http.MethodPost,
			path:        "/api/filter/clone/" + filterID,
			exactLimit:  cloneExact,
			success:     http.StatusOK,
			withPathVar: true,
			invoke: func(h *Handler, rec *httptest.ResponseRecorder, req *http.Request, p *filterBodyLimitSpyProvider) {
				h.CloneMesheryFilterHandler(rec, req, nil, authUser, p)
			},
			providerUsed: func(p *filterBodyLimitSpyProvider) bool { return p.cloneCalled },
		},
		{
			name:        "PublishCatalogFilterHandler",
			method:      http.MethodPost,
			path:        "/api/filter/catalog/publish",
			exactLimit:  catalogExact,
			success:     http.StatusAccepted,
			expectEvent: true,
			invoke: func(h *Handler, rec *httptest.ResponseRecorder, req *http.Request, p *filterBodyLimitSpyProvider) {
				h.PublishCatalogFilterHandler(rec, req, nil, authUser, p)
			},
			providerUsed: func(p *filterBodyLimitSpyProvider) bool { return p.publishCalled },
		},
		{
			name:        "UnPublishCatalogFilterHandler",
			method:      http.MethodDelete,
			path:        "/api/filter/catalog/unpublish",
			exactLimit:  catalogExact,
			success:     http.StatusOK,
			expectEvent: true,
			invoke: func(h *Handler, rec *httptest.ResponseRecorder, req *http.Request, p *filterBodyLimitSpyProvider) {
				h.UnPublishCatalogFilterHandler(rec, req, nil, authUser, p)
			},
			providerUsed: func(p *filterBodyLimitSpyProvider) bool { return p.unpublishCalled },
		},
	}

	for _, tc := range cases {
		t.Run(tc.name+" accepts payload at exact limit", func(t *testing.T) {
			h := newTestHandler(t, map[string]models.Provider{}, "")
			p := &filterBodyLimitSpyProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}}
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.exactLimit))
			req = req.WithContext(context.WithValue(req.Context(), models.TokenCtxKey, "test-token"))
			if tc.withPathVar {
				req = mux.SetURLVars(req, map[string]string{"id": filterID})
			}
			rec := httptest.NewRecorder()

			tc.invoke(h, rec, req, p)

			if rec.Code != tc.success {
				t.Fatalf("expected status %d, got %d (body=%q)", tc.success, rec.Code, rec.Body.String())
			}
			if !tc.providerUsed(p) {
				t.Fatalf("provider was not invoked for exact-limit payload")
			}
		})

		t.Run(tc.name+" rejects oversized payload with 413", func(t *testing.T) {
			h := newTestHandler(t, map[string]models.Provider{}, "")
			p := &filterBodyLimitSpyProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}}
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.exactLimit+"a"))
			req = req.WithContext(context.WithValue(req.Context(), models.TokenCtxKey, "test-token"))
			if tc.withPathVar {
				req = mux.SetURLVars(req, map[string]string{"id": filterID})
			}
			rec := httptest.NewRecorder()

			tc.invoke(h, rec, req, p)

			if rec.Code != http.StatusRequestEntityTooLarge {
				t.Fatalf("expected status %d, got %d (body=%q)", http.StatusRequestEntityTooLarge, rec.Code, rec.Body.String())
			}
			assertMeshkitErrorBody(t, rec, ErrRequestBodyCode)
			if tc.providerUsed(p) {
				t.Fatalf("provider must not be invoked for oversized payload")
			}
			if tc.expectEvent && len(p.persistedEvents) == 0 {
				t.Fatalf("expected an error event to be persisted for oversized payload")
			}
		})

		t.Run(tc.name+" returns 400 on body read error", func(t *testing.T) {
			h := newTestHandler(t, map[string]models.Provider{}, "")
			p := &filterBodyLimitSpyProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}}
			req := httptest.NewRequest(tc.method, tc.path, failingReadCloser{err: readErr})
			req = req.WithContext(context.WithValue(req.Context(), models.TokenCtxKey, "test-token"))
			if tc.withPathVar {
				req = mux.SetURLVars(req, map[string]string{"id": filterID})
			}
			rec := httptest.NewRecorder()

			tc.invoke(h, rec, req, p)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected status %d, got %d (body=%q)", http.StatusBadRequest, rec.Code, rec.Body.String())
			}
			assertMeshkitErrorBody(t, rec, ErrRequestBodyCode)
			if tc.providerUsed(p) {
				t.Fatalf("provider must not be invoked on body read error")
			}
		})

		t.Run(tc.name+" returns 400 on malformed JSON", func(t *testing.T) {
			h := newTestHandler(t, map[string]models.Provider{}, "")
			p := &filterBodyLimitSpyProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}}
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{"invalid"`))
			req = req.WithContext(context.WithValue(req.Context(), models.TokenCtxKey, "test-token"))
			if tc.withPathVar {
				req = mux.SetURLVars(req, map[string]string{"id": filterID})
			}
			rec := httptest.NewRecorder()

			tc.invoke(h, rec, req, p)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected status %d, got %d (body=%q)", http.StatusBadRequest, rec.Code, rec.Body.String())
			}
			assertMeshkitErrorBody(t, rec, ErrRequestBodyCode)
			if tc.providerUsed(p) {
				t.Fatalf("provider must not be invoked on malformed JSON")
			}
		})
	}
}
