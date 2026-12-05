package handlers

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models"
)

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
			if rec.Code != http.StatusInternalServerError {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
			}
		})

		t.Run(tc.name+"/ProvidersHandler", func(t *testing.T) {
			rec := httptest.NewRecorder()
			tc.h.ProvidersHandler(rec, httptest.NewRequest(http.MethodGet, "/api/providers", nil))
			if rec.Code != http.StatusInternalServerError {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
			}
		})

		t.Run(tc.name+"/ProvidersStreamHandler", func(t *testing.T) {
			rec := httptest.NewRecorder()
			tc.h.ProvidersStreamHandler(rec, httptest.NewRequest(http.MethodGet, "/api/providers/stream", nil))
			if rec.Code != http.StatusInternalServerError {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
			}
		})

		t.Run(tc.name+"/ProviderUIHandler", func(t *testing.T) {
			rec := httptest.NewRecorder()
			tc.h.ProviderUIHandler(rec, httptest.NewRequest(http.MethodGet, "/provider", nil))
			if rec.Code != http.StatusInternalServerError {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
			}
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
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
		}
	})

	t.Run("ProvidersStreamHandler", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.ProvidersStreamHandler(rec, nil)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
		}
	})

	t.Run("ProviderUIHandler", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.ProviderUIHandler(rec, nil)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
		}
	})

	t.Run("ProviderComponentsHandler", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.ProviderComponentsHandler(rec, nil, nil, nil, nil)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
		}
	})
}

func TestProviderCapabilityHandler_NilUserAndProviderAndLogger(t *testing.T) {
	h := &Handler{} // nil log
	user := &models.User{ID: uuid.Must(uuid.NewV4())}

	t.Run("nil user returns 401", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/provider/capabilities", nil)
		h.ProviderCapabilityHandler(rec, req, nil, nil, &models.DefaultLocalProvider{})
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
		}
	})

	t.Run("nil provider returns 500", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/provider/capabilities", nil)
		h.ProviderCapabilityHandler(rec, req, nil, user, nil)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
		}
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
