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
				if err == nil || !strings.Contains(err.Error(), "provider not initialized") {
					t.Fatalf("expected 'provider not initialized' error, got %v", err)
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
				if err == nil || !strings.Contains(err.Error(), "provider not initialized") {
					t.Fatalf("expected 'provider not initialized' error, got %v", err)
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
					if !strings.Contains(rr.Body.String(), "provider not initialized") {
						t.Fatalf("expected body to contain 'provider not initialized', got %s", rr.Body.String())
					}
				})
			}
		})
	}
}
