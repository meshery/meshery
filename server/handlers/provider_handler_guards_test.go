package handlers

import (
	"encoding/json"
	"net/http"
	"testing"

	"net/http/httptest"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models"
)

type jsonErrorBody struct {
	Error string `json:"error"`
	Code  string `json:"code"`
}

func assertJSONErrorResponse(t *testing.T, rec *httptest.ResponseRecorder, wantStatus int, wantMsg, wantCode string) {
	t.Helper()
	if rec.Code != wantStatus {
		t.Fatalf("status = %d, want %d (body=%s)", rec.Code, wantStatus, rec.Body.String())
	}
	var body jsonErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("expected valid JSON error body, got %q: %v", rec.Body.String(), err)
	}
	if wantMsg != "" && body.Error != wantMsg {
		t.Fatalf("error message = %q, want %q", body.Error, wantMsg)
	}
	if wantCode != "" && body.Code != wantCode {
		t.Fatalf("error code = %q, want %q", body.Code, wantCode)
	}
}

func TestProviderHandlers_NilReceiverAndConfigReturn500(t *testing.T) {
	var nilHandler *Handler
	emptyHandler := &Handler{}

	for _, tc := range []struct {
		name string
		h    *Handler
	}{
		{name: "nil handler", h: nilHandler},
		{name: "nil config", h: emptyHandler},
	} {
		t.Run(tc.name+"/ProviderHandler", func(t *testing.T) {
			rec := httptest.NewRecorder()
			tc.h.ProviderHandler(rec, httptest.NewRequest(http.MethodGet, "/api/provider", nil))
			assertJSONErrorResponse(t, rec, http.StatusInternalServerError, "handler configuration not initialized", "")
		})

		t.Run(tc.name+"/ProvidersHandler", func(t *testing.T) {
			rec := httptest.NewRecorder()
			tc.h.ProvidersHandler(rec, httptest.NewRequest(http.MethodGet, "/api/providers", nil))
			assertJSONErrorResponse(t, rec, http.StatusInternalServerError, "handler configuration not initialized", "")
		})

		t.Run(tc.name+"/ProvidersStreamHandler", func(t *testing.T) {
			rec := httptest.NewRecorder()
			tc.h.ProvidersStreamHandler(rec, httptest.NewRequest(http.MethodGet, "/api/providers/stream", nil))
			assertJSONErrorResponse(t, rec, http.StatusInternalServerError, "provider tracker not initialized", "")
		})

		t.Run(tc.name+"/ProviderUIHandler", func(t *testing.T) {
			rec := httptest.NewRecorder()
			tc.h.ProviderUIHandler(rec, httptest.NewRequest(http.MethodGet, "/provider", nil))
			assertJSONErrorResponse(t, rec, http.StatusInternalServerError, "handler configuration not initialized", "")
		})

		t.Run(tc.name+"/ProviderComponentsHandler", func(t *testing.T) {
			rec := httptest.NewRecorder()
			tc.h.ProviderComponentsHandler(rec, httptest.NewRequest(http.MethodGet, "/api/provider/extension/server/test", nil), nil, nil, nil)
			assertJSONErrorResponse(t, rec, http.StatusInternalServerError, "handler configuration not initialized", "")
		})
	}
}

func TestProviderHandlers_NilRequestReturns400(t *testing.T) {
	h := &Handler{
		config: &models.HandlerConfig{
			Providers:       map[string]models.Provider{},
			ProviderTracker: models.NewProviderTracker(map[string]models.Provider{}, nil),
		},
	}

	t.Run("ProviderHandler", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.ProviderHandler(rec, nil)
		assertJSONErrorResponse(t, rec, http.StatusBadRequest, "request cannot be nil", "")
	})

	t.Run("ProvidersHandler", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.ProvidersHandler(rec, nil)
		assertJSONErrorResponse(t, rec, http.StatusBadRequest, "request cannot be nil", "")
	})

	t.Run("ProvidersStreamHandler", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.ProvidersStreamHandler(rec, nil)
		assertJSONErrorResponse(t, rec, http.StatusBadRequest, "request cannot be nil", "")
	})

	t.Run("ProviderUIHandler", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.ProviderUIHandler(rec, nil)
		assertJSONErrorResponse(t, rec, http.StatusBadRequest, "request cannot be nil", "")
	})

	t.Run("ProviderComponentsHandler", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.ProviderComponentsHandler(rec, nil, nil, nil, nil)
		assertJSONErrorResponse(t, rec, http.StatusBadRequest, "request cannot be nil", "")
	})
}

func TestProviderComponentsHandler_NilProviderReturns500(t *testing.T) {
	h := &Handler{
		config: &models.HandlerConfig{
			Providers: map[string]models.Provider{},
		},
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/provider/extension/server/test", nil)
	h.ProviderComponentsHandler(rec, req, nil, nil, nil)
	assertJSONErrorResponse(t, rec, http.StatusInternalServerError, "", ErrNilProviderCode)
}

type cachedCapabilitiesProvider struct {
	models.DefaultLocalProvider
	props *models.ProviderProperties
}

func (c *cachedCapabilitiesProvider) ReadCapabilitiesForUser(string) (*models.ProviderProperties, error) {
	return c.props, nil
}

func TestProviderCapabilityHandler_NilUserAndProviderAndLogger(t *testing.T) {
	h := &Handler{config: &models.HandlerConfig{}} // nil log
	var nilHandler *Handler
	emptyHandler := &Handler{} // nil config
	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	cachedProvider := &cachedCapabilitiesProvider{
		props: &models.ProviderProperties{ProviderName: "Cached"},
	}

	t.Run("nil user returns 401", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/provider/capabilities", nil)
		h.ProviderCapabilityHandler(rec, req, nil, nil, &models.DefaultLocalProvider{})
		assertJSONErrorResponse(t, rec, http.StatusUnauthorized, "user unauthorized", "")
	})

	t.Run("nil handler on cached capabilities returns 500", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/provider/capabilities", nil)
		nilHandler.ProviderCapabilityHandler(rec, req, nil, user, cachedProvider)
		assertJSONErrorResponse(t, rec, http.StatusInternalServerError, "handler configuration not initialized", "")
	})

	t.Run("nil config on cached capabilities returns 500", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/provider/capabilities", nil)
		emptyHandler.ProviderCapabilityHandler(rec, req, nil, user, cachedProvider)
		assertJSONErrorResponse(t, rec, http.StatusInternalServerError, "handler configuration not initialized", "")
	})

	t.Run("nil request on cached capabilities returns 400", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.ProviderCapabilityHandler(rec, nil, nil, user, cachedProvider)
		assertJSONErrorResponse(t, rec, http.StatusBadRequest, "request cannot be nil", "")
	})

	t.Run("valid request on cached capabilities returns 200", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/provider/capabilities", nil)
		h.ProviderCapabilityHandler(rec, req, nil, user, cachedProvider)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
		}
	})

	t.Run("nil provider returns 500", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/provider/capabilities", nil)
		h.ProviderCapabilityHandler(rec, req, nil, user, nil)
		assertJSONErrorResponse(t, rec, http.StatusInternalServerError, "", ErrNilProviderCode)
	})

	t.Run("nil request on missing capabilities returns 400 without panicking", func(t *testing.T) {
		rec := httptest.NewRecorder()
		remote := &models.RemoteProvider{}
		h.ProviderCapabilityHandler(rec, nil, nil, user, remote)
		assertJSONErrorResponse(t, rec, http.StatusBadRequest, "request cannot be nil", "")
	})

	t.Run("nil logger does not panic on missing user capabilities", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/provider/capabilities", nil)
		lp := &models.DefaultLocalProvider{
			ProviderProperties: models.ProviderProperties{ProviderName: "None"},
		}
		h.ProviderCapabilityHandler(rec, req, nil, user, lp)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
		}
	})
}

func TestProviderHandler_NilLoggerDoesNotPanicOnEnforcedSwitch(t *testing.T) {
	lp := &models.DefaultLocalProvider{
		ProviderProperties: models.ProviderProperties{ProviderName: "None"},
	}
	h := &Handler{
		Provider: "None",
		config: &models.HandlerConfig{
			ProviderCookieName: "meshery-provider",
			Providers:          map[string]models.Provider{"None": lp},
		},
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/provider?provider=Meshery", nil)
	h.ProviderHandler(rec, req)
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusFound)
	}
}
