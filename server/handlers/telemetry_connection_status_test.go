package handlers

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/schemas/models/core"
)

func TestTelemetryClientForConnection_RequiresConnectedStatus(t *testing.T) {
	statuses := []connections.ConnectionStatus{
		connections.REGISTERED,
		connections.DISCONNECTED,
		connections.MAINTENANCE,
		connections.IGNORED,
		connections.DISCOVERED,
		connections.DELETED,
		connections.NOTFOUND,
		connections.ConnectionStatus(""),
	}

	for _, kind := range []string{"grafana", "prometheus"} {
		for _, status := range statuses {
			label := string(status)
			if label == "" {
				label = "empty"
			}
			t.Run(fmt.Sprintf("%s/%s", kind, label), func(t *testing.T) {
				var upstreamHits atomic.Int32
				upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					upstreamHits.Add(1)
					w.WriteHeader(http.StatusOK)
				}))
				defer upstream.Close()

				connID := uuid.Must(uuid.NewV4())
				credID := uuid.Must(uuid.NewV4())
				provider := newTelemetrySpyProvider()
				provider.getConnectionFn = func(_ string, _ core.Uuid) (*connections.Connection, int, error) {
					return &connections.Connection{
						ID:           connID,
						Kind:         kind,
						Name:         kind + "-test",
						Status:       status,
						CredentialID: &credID,
						Metadata:     core.Map{"url": upstream.URL},
					}, http.StatusOK, nil
				}
				provider.getCredentialFn = func(_ string, _ core.Uuid) (*models.Credential, int, error) {
					t.Fatal("credential lookup must not run for a non-connected connection")
					return nil, http.StatusInternalServerError, nil
				}
				h := &Handler{log: newTestLogger(t)}

				var (
					client *struct{}
					code   int
					err    error
				)
				switch kind {
				case "grafana":
					gClient, _, gCode, gErr := h.grafanaClientForConnection("", connID, provider)
					if gClient != nil {
						client = &struct{}{}
					}
					code, err = gCode, gErr
				case "prometheus":
					pClient, _, pCode, pErr := h.prometheusTelemetryClientForConnection("", connID, provider)
					if pClient != nil {
						client = &struct{}{}
					}
					code, err = pCode, pErr
				}

				if client != nil {
					t.Fatal("expected nil client for non-connected connection")
				}
				if code != http.StatusConflict {
					t.Fatalf("status code = %d, want %d", code, http.StatusConflict)
				}
				if err == nil || meshkiterrors.GetCode(err) != ErrTelemetryConnectionNotConnectedCode {
					t.Fatalf("error = %v, want code %q", err, ErrTelemetryConnectionNotConnectedCode)
				}
				statusLabel := string(status)
				if statusLabel == "" {
					statusLabel = "unknown"
				}
				if !strings.Contains(err.Error(), statusLabel) {
					t.Fatalf("error %q does not name connection status %q", err, statusLabel)
				}
				if provider.credentialLookups != 0 {
					t.Fatalf("credential lookups = %d, want 0", provider.credentialLookups)
				}
				if got := upstreamHits.Load(); got != 0 {
					t.Fatalf("upstream received %d request(s), want 0", got)
				}
			})
		}
	}
}

func TestTelemetryClientForConnection_AllowsConnected(t *testing.T) {
	for _, kind := range []string{"grafana", "prometheus"} {
		t.Run(kind, func(t *testing.T) {
			connID := uuid.Must(uuid.NewV4())
			credID := uuid.Must(uuid.NewV4())
			provider := newTelemetrySpyProvider()
			provider.getConnectionFn = func(_ string, _ core.Uuid) (*connections.Connection, int, error) {
				return &connections.Connection{
					ID:           connID,
					Kind:         kind,
					Name:         kind + "-test",
					Status:       connections.CONNECTED,
					CredentialID: &credID,
					Metadata:     core.Map{"url": "http://127.0.0.1:1"},
				}, http.StatusOK, nil
			}
			provider.getCredentialFn = func(_ string, credentialID core.Uuid) (*models.Credential, int, error) {
				if credentialID != credID {
					t.Fatalf("credential lookup id = %s, want %s", credentialID, credID)
				}
				return &models.Credential{ID: credID, Secret: core.Map{"secret": "token"}}, http.StatusOK, nil
			}
			h := &Handler{log: newTestLogger(t)}

			if kind == "grafana" {
				client, _, code, err := h.grafanaClientForConnection("", connID, provider)
				if err != nil || code != http.StatusOK || client == nil {
					t.Fatalf("grafana resolver = (client=%v, code=%d, err=%v), want connected client", client, code, err)
				}
				if provider.credentialLookups != 1 {
					t.Fatalf("credential lookups = %d, want 1", provider.credentialLookups)
				}
				return
			}

			client, _, code, err := h.prometheusTelemetryClientForConnection("", connID, provider)
			if err != nil || code != http.StatusOK || client == nil {
				t.Fatalf("prometheus resolver = (client=%v, code=%d, err=%v), want connected client", client, code, err)
			}
			if provider.credentialLookups != 1 {
				t.Fatalf("credential lookups = %d, want 1", provider.credentialLookups)
			}
		})
	}
}

func TestTelemetryHandlers_RejectNonConnectedConnection(t *testing.T) {
	for _, status := range []connections.ConnectionStatus{
		connections.REGISTERED,
		connections.DISCONNECTED,
		connections.MAINTENANCE,
	} {
		t.Run(string(status), func(t *testing.T) {
			var upstreamHits atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				upstreamHits.Add(1)
				w.WriteHeader(http.StatusOK)
			}))
			defer upstream.Close()

			connID := uuid.Must(uuid.NewV4())
			provider := newTelemetrySpyProvider()
			provider.getConnectionFn = func(_ string, _ core.Uuid) (*connections.Connection, int, error) {
				return &connections.Connection{
					ID:       connID,
					Kind:     "grafana",
					Name:     "grafana-test",
					Status:   status,
					Metadata: core.Map{"url": upstream.URL},
				}, http.StatusOK, nil
			}
			promProvider := newTelemetrySpyProvider()
			promProvider.getConnectionFn = func(_ string, _ core.Uuid) (*connections.Connection, int, error) {
				return &connections.Connection{
					ID:       connID,
					Kind:     "prometheus",
					Name:     "prometheus-test",
					Status:   status,
					Metadata: core.Map{"url": upstream.URL},
				}, http.StatusOK, nil
			}
			h := &Handler{
				config: &models.HandlerConfig{EventBroadcaster: &models.Broadcast{}},
				log:    newTestLogger(t),
			}
			user := &models.User{ID: uuid.Must(uuid.NewV4())}

			handlers := []struct {
				name   string
				method string
				kind   string
				path   string
				body   string
				p      models.Provider
				invoke func(http.ResponseWriter, *http.Request)
			}{
				{
					name: "Grafana ping", method: http.MethodGet, kind: "grafana", path: "/ping", p: provider,
					invoke: func(w http.ResponseWriter, req *http.Request) {
						h.GrafanaTelemetryPingHandler(w, req, nil, user, provider)
					},
				},
				{
					name: "Grafana boards", method: http.MethodGet, kind: "grafana", path: "/boards", p: provider,
					invoke: func(w http.ResponseWriter, req *http.Request) {
						h.GrafanaTelemetryBoardsHandler(w, req, nil, user, provider)
					},
				},
				{
					name: "Grafana board", method: http.MethodGet, kind: "grafana", path: "/boards/uid-1", p: provider,
					invoke: func(w http.ResponseWriter, req *http.Request) {
						h.GrafanaTelemetryBoardHandler(w, req, nil, user, provider)
					},
				},
				{
					name: "Grafana datasources", method: http.MethodGet, kind: "grafana", path: "/datasources", p: provider,
					invoke: func(w http.ResponseWriter, req *http.Request) {
						h.GrafanaTelemetryDatasourcesHandler(w, req, nil, user, provider)
					},
				},
				{
					name: "Grafana query_range", method: http.MethodGet, kind: "grafana", path: "/query_range?ds=dev&query=up&start=1&end=2&step=15", p: provider,
					invoke: func(w http.ResponseWriter, req *http.Request) {
						h.GrafanaTelemetryQueryRangeHandler(w, req, nil, user, provider)
					},
				},
				{
					name: "Grafana query_range_batch", method: http.MethodPost, kind: "grafana", path: "/query_range_batch", p: provider,
					body: `{"start":"1","end":"2","step":"15","queries":[{"id":"1:A","ds":"dev","query":"up"}]}`,
					invoke: func(w http.ResponseWriter, req *http.Request) {
						h.GrafanaTelemetryQueryRangeBatchHandler(w, req, nil, user, provider)
					},
				},
				{
					name: "Grafana pinned boards", method: http.MethodGet, kind: "grafana", path: "/pinned", p: provider,
					invoke: func(w http.ResponseWriter, req *http.Request) {
						h.GrafanaTelemetryPinnedBoardsHandler(w, req, nil, user, provider)
					},
				},
				{
					name: "Prometheus ping", method: http.MethodGet, kind: "prometheus", path: "/ping", p: promProvider,
					invoke: func(w http.ResponseWriter, req *http.Request) {
						h.PrometheusTelemetryPingHandler(w, req, nil, user, promProvider)
					},
				},
				{
					name: "Prometheus metrics", method: http.MethodGet, kind: "prometheus", path: "/metrics", p: promProvider,
					invoke: func(w http.ResponseWriter, req *http.Request) {
						h.PrometheusTelemetryMetricsHandler(w, req, nil, user, promProvider)
					},
				},
				{
					name: "Prometheus labels", method: http.MethodGet, kind: "prometheus", path: "/labels", p: promProvider,
					invoke: func(w http.ResponseWriter, req *http.Request) {
						h.PrometheusTelemetryLabelsHandler(w, req, nil, user, promProvider)
					},
				},
				{
					name: "Prometheus label_values", method: http.MethodGet, kind: "prometheus", path: "/label_values?label=job", p: promProvider,
					invoke: func(w http.ResponseWriter, req *http.Request) {
						h.PrometheusTelemetryLabelValuesHandler(w, req, nil, user, promProvider)
					},
				},
				{
					name: "Prometheus metadata", method: http.MethodGet, kind: "prometheus", path: "/metadata?metric=up", p: promProvider,
					invoke: func(w http.ResponseWriter, req *http.Request) {
						h.PrometheusTelemetryMetadataHandler(w, req, nil, user, promProvider)
					},
				},
				{
					name: "Prometheus query", method: http.MethodGet, kind: "prometheus", path: "/query?query=up", p: promProvider,
					invoke: func(w http.ResponseWriter, req *http.Request) {
						h.PrometheusTelemetryQueryHandler(w, req, nil, user, promProvider)
					},
				},
				{
					name: "Prometheus query_range", method: http.MethodGet, kind: "prometheus", path: "/query_range?query=up&start=1&end=2&step=15", p: promProvider,
					invoke: func(w http.ResponseWriter, req *http.Request) {
						h.PrometheusTelemetryQueryRangeHandler(w, req, nil, user, promProvider)
					},
				},
				{
					name: "Prometheus query_range_batch", method: http.MethodPost, kind: "prometheus", path: "/query_range_batch", p: promProvider,
					body: `{"start":"1","end":"2","step":"15","queries":[{"id":"a","query":"up"}]}`,
					invoke: func(w http.ResponseWriter, req *http.Request) {
						h.PrometheusTelemetryQueryRangeBatchHandler(w, req, nil, user, promProvider)
					},
				},
				{
					name: "Prometheus panels", method: http.MethodGet, kind: "prometheus", path: "/panels", p: promProvider,
					invoke: func(w http.ResponseWriter, req *http.Request) {
						h.PrometheusTelemetryPanelsHandler(w, req, nil, user, promProvider)
					},
				},
			}

			for _, tc := range handlers {
				t.Run(tc.name, func(t *testing.T) {
					var body *strings.Reader
					if tc.body != "" {
						body = strings.NewReader(tc.body)
					}
					var req *http.Request
					if body != nil {
						req = httptest.NewRequest(tc.method, "/api/telemetry/"+tc.kind+"/"+connID.String()+tc.path, body)
					} else {
						req = httptest.NewRequest(tc.method, "/api/telemetry/"+tc.kind+"/"+connID.String()+tc.path, nil)
					}
					req = mux.SetURLVars(req, map[string]string{"connectionID": connID.String(), "uid": "uid-1"})
					rec := httptest.NewRecorder()

					tc.invoke(rec, req)

					if rec.Code != http.StatusConflict {
						t.Fatalf("status = %d, want %d (body=%q)", rec.Code, http.StatusConflict, rec.Body.String())
					}
					decoded := decodeErrorBody(t, rec.Body.Bytes())
					if decoded.Code != ErrTelemetryConnectionNotConnectedCode {
						t.Fatalf("error code = %q, want %q (body=%q)", decoded.Code, ErrTelemetryConnectionNotConnectedCode, rec.Body.String())
					}
					if !strings.Contains(decoded.Error, string(status)) {
						t.Fatalf("error %q does not name connection status %q", decoded.Error, status)
					}
					if got := upstreamHits.Load(); got != 0 {
						t.Fatalf("upstream received %d request(s), want 0", got)
					}
					if spy, ok := tc.p.(*telemetrySpyProvider); ok {
						if len(spy.persistedEvents) != 0 {
							t.Fatalf("unexpected events persisted for non-connected connection: %+v", spy.persistedEvents)
						}
					}
				})
			}
		})
	}
}
