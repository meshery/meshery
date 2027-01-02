package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
	meshkiterrors "github.com/meshery/meshkit/errors"
)

func TestTelemetryHandlers_NilAndTypedNilProvider(t *testing.T) {
	connID := uuid.Must(uuid.NewV4())
	h := &Handler{}

	var localNil *models.DefaultLocalProvider
	var remoteNil *models.RemoteProvider

	providerClasses := []struct {
		name     string
		provider models.Provider
	}{
		{name: "untyped nil", provider: nil},
		{name: "typed-nil DefaultLocalProvider", provider: localNil},
		{name: "typed-nil RemoteProvider", provider: remoteNil},
	}

	newReq := func(target string) *http.Request {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		return mux.SetURLVars(req, map[string]string{"connectionID": connID.String()})
	}

	for _, tc := range providerClasses {
		t.Run(tc.name, func(t *testing.T) {
			t.Run("grafanaClientForConnection", func(t *testing.T) {
				client, conn, status, err := h.grafanaClientForConnection("", connID, tc.provider)
				if client != nil || conn != nil {
					t.Fatalf("expected nil client and connection, got client=%v conn=%v", client, conn)
				}
				if status != http.StatusInternalServerError {
					t.Fatalf("expected status %d, got %d", http.StatusInternalServerError, status)
				}
				if err == nil || meshkiterrors.GetCode(err) != ErrNilProviderCode {
					t.Fatalf("expected error code %q, got %v", ErrNilProviderCode, err)
				}
				if !strings.Contains(err.Error(), "Provider not initialized") {
					t.Fatalf("expected error to contain %q, got %v", "Provider not initialized", err)
				}
			})

			t.Run("prometheusTelemetryClientForConnection", func(t *testing.T) {
				client, conn, status, err := h.prometheusTelemetryClientForConnection("", connID, tc.provider)
				if client != nil || conn != nil {
					t.Fatalf("expected nil client and connection, got client=%v conn=%v", client, conn)
				}
				if status != http.StatusInternalServerError {
					t.Fatalf("expected status %d, got %d", http.StatusInternalServerError, status)
				}
				if err == nil || meshkiterrors.GetCode(err) != ErrNilProviderCode {
					t.Fatalf("expected error code %q, got %v", ErrNilProviderCode, err)
				}
				if !strings.Contains(err.Error(), "Provider not initialized") {
					t.Fatalf("expected error to contain %q, got %v", "Provider not initialized", err)
				}
			})

			httpHandlers := []struct {
				name   string
				target string
				invoke func(w http.ResponseWriter, req *http.Request, p models.Provider)
			}{
				{
					name:   "GrafanaTelemetryPingHandler",
					target: "/api/telemetry/grafana/" + connID.String() + "/ping",
					invoke: func(w http.ResponseWriter, req *http.Request, p models.Provider) {
						h.GrafanaTelemetryPingHandler(w, req, nil, &models.User{}, p)
					},
				},
				{
					name:   "GrafanaTelemetryPinnedBoardsHandler",
					target: "/api/telemetry/grafana/" + connID.String() + "/pinned",
					invoke: func(w http.ResponseWriter, req *http.Request, p models.Provider) {
						h.GrafanaTelemetryPinnedBoardsHandler(w, req, nil, &models.User{}, p)
					},
				},
				{
					name:   "PrometheusTelemetryPingHandler",
					target: "/api/telemetry/prometheus/" + connID.String() + "/ping",
					invoke: func(w http.ResponseWriter, req *http.Request, p models.Provider) {
						h.PrometheusTelemetryPingHandler(w, req, nil, &models.User{}, p)
					},
				},
				{
					name:   "PrometheusTelemetryPanelsHandler",
					target: "/api/telemetry/prometheus/" + connID.String() + "/panels",
					invoke: func(w http.ResponseWriter, req *http.Request, p models.Provider) {
						h.PrometheusTelemetryPanelsHandler(w, req, nil, &models.User{}, p)
					},
				},
			}

			for _, hh := range httpHandlers {
				t.Run(hh.name, func(t *testing.T) {
					rr := httptest.NewRecorder()
					hh.invoke(rr, newReq(hh.target), tc.provider)
					if rr.Code != http.StatusInternalServerError {
						t.Fatalf("expected status %d, got %d (body: %s)", http.StatusInternalServerError, rr.Code, rr.Body.String())
					}
					if !strings.Contains(rr.Body.String(), ErrNilProviderCode) {
						t.Fatalf("expected body to contain %q, got %s", ErrNilProviderCode, rr.Body.String())
					}
					if !strings.Contains(rr.Body.String(), "Provider not initialized") {
						t.Fatalf("expected body to contain %q, got %s", "Provider not initialized", rr.Body.String())
					}
				})
			}
		})
	}
}

func TestTelemetryHandlers_TypedNilProviderPrecedence(t *testing.T) {
	h := &Handler{}
	var localNil *models.DefaultLocalProvider

	newReq := func(target, connID string) *http.Request {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		return mux.SetURLVars(req, map[string]string{"connectionID": connID})
	}

	t.Run("GrafanaTelemetryPingHandler nil user before provider", func(t *testing.T) {
		rr := httptest.NewRecorder()
		h.GrafanaTelemetryPingHandler(rr, newReq("/api/telemetry/grafana/"+uuid.Must(uuid.NewV4()).String()+"/ping", uuid.Must(uuid.NewV4()).String()), nil, nil, localNil)
		if rr.Code != http.StatusUnauthorized {
			t.Fatalf("expected status %d, got %d (body: %s)", http.StatusUnauthorized, rr.Code, rr.Body.String())
		}
	})

	t.Run("PrometheusTelemetryPingHandler nil user before provider", func(t *testing.T) {
		rr := httptest.NewRecorder()
		h.PrometheusTelemetryPingHandler(rr, newReq("/api/telemetry/prometheus/"+uuid.Must(uuid.NewV4()).String()+"/ping", uuid.Must(uuid.NewV4()).String()), nil, nil, localNil)
		if rr.Code != http.StatusUnauthorized {
			t.Fatalf("expected status %d, got %d (body: %s)", http.StatusUnauthorized, rr.Code, rr.Body.String())
		}
	})

	t.Run("GrafanaTelemetryPinnedBoardsHandler invalid connectionID before provider", func(t *testing.T) {
		rr := httptest.NewRecorder()
		h.GrafanaTelemetryPinnedBoardsHandler(rr, newReq("/api/telemetry/grafana/not-a-uuid/pinned", "not-a-uuid"), nil, &models.User{}, localNil)
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("expected status %d, got %d (body: %s)", http.StatusBadRequest, rr.Code, rr.Body.String())
		}
	})

	t.Run("PrometheusTelemetryPanelsHandler invalid connectionID before provider", func(t *testing.T) {
		rr := httptest.NewRecorder()
		h.PrometheusTelemetryPanelsHandler(rr, newReq("/api/telemetry/prometheus/not-a-uuid/panels", "not-a-uuid"), nil, &models.User{}, localNil)
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("expected status %d, got %d (body: %s)", http.StatusBadRequest, rr.Code, rr.Body.String())
		}
	})
}
