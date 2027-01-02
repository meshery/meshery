package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/schemas/models/core"
)

func TestGrafanaTelemetryQueryRangeBatchHandler_IsolatesInvalidUpstreamJSON(t *testing.T) {
	const okPayload = `{"status":"success","data":{"resultType":"matrix","result":[]}}`
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/datasources" {
			_, _ = w.Write([]byte(`[]`))
			return
		}
		switch r.URL.Query().Get("query") {
		case "up":
			_, _ = w.Write([]byte(okPayload))
		case "html_login":
			_, _ = w.Write([]byte("<html><body>Sign in</body></html>"))
		case "empty_200":
			w.WriteHeader(http.StatusOK)
		case "null_200":
			_, _ = w.Write([]byte("null"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()

	connID := uuid.Must(uuid.NewV4())
	provider := newTelemetrySpyProvider()
	provider.getConnectionFn = func(_ string, _ core.Uuid) (*connections.Connection, int, error) {
		return &connections.Connection{
			ID:       connID,
			Kind:     "grafana",
			Name:     "test-grafana",
			Status:   connections.CONNECTED,
			Metadata: core.Map{"url": upstream.URL},
		}, http.StatusOK, nil
	}

	h := &Handler{
		config: &models.HandlerConfig{EventBroadcaster: &models.Broadcast{}},
		log:    newTestLogger(t),
	}

	reqBody := `{"start":"1","end":"2","step":"15","queries":[{"id":"ok","ds":"prom","query":"up"},{"id":"html","ds":"prom","query":"html_login"},{"id":"empty","ds":"prom","query":"empty_200"},{"id":"null","ds":"prom","query":"null_200"}]}`
	req := httptest.NewRequest(http.MethodPost, "/api/telemetry/grafana/"+connID.String()+"/query_range_batch", strings.NewReader(reqBody))
	req = mux.SetURLVars(req, map[string]string{"connectionID": connID.String()})
	rec := httptest.NewRecorder()

	h.GrafanaTelemetryQueryRangeBatchHandler(rec, req, nil, &models.User{}, provider)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d (body=%q)", rec.Code, rec.Body.String())
	}
	var resp struct {
		Results []grafanaBatchResultItem `json:"results"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("batch response was not valid JSON: %v (raw=%q)", err, rec.Body.String())
	}
	if len(resp.Results) != 4 {
		t.Fatalf("expected 4 results, got %d", len(resp.Results))
	}
	if resp.Results[0].ID != "ok" || resp.Results[0].Error != "" || string(resp.Results[0].Response) != okPayload {
		t.Errorf("healthy query corrupted: %+v", resp.Results[0])
	}
	for _, item := range resp.Results[1:] {
		if !strings.Contains(item.Error, "invalid JSON") {
			t.Errorf("item %q: expected inline invalid JSON error, got %q (response=%q)", item.ID, item.Error, string(item.Response))
		}
		if len(item.Response) != 0 {
			t.Errorf("item %q: expected empty response on error, got %q", item.ID, string(item.Response))
		}
	}
}

func TestPrometheusTelemetryQueryRangeBatchHandler_IsolatesInvalidUpstreamJSON(t *testing.T) {
	const okPayload = `{"status":"success","data":{"resultType":"matrix","result":[]}}`
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("query") {
		case "up":
			_, _ = w.Write([]byte(okPayload))
		case "html_login":
			_, _ = w.Write([]byte("<html><body>Sign in</body></html>"))
		case "empty_200":
			w.WriteHeader(http.StatusOK)
		case "null_200":
			_, _ = w.Write([]byte("null"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()

	connID := uuid.Must(uuid.NewV4())
	provider := newTelemetrySpyProvider()
	provider.getConnectionFn = func(_ string, _ core.Uuid) (*connections.Connection, int, error) {
		return &connections.Connection{
			ID:       connID,
			Kind:     "prometheus",
			Name:     "test-prom",
			Status:   connections.CONNECTED,
			Metadata: core.Map{"url": upstream.URL},
		}, http.StatusOK, nil
	}

	h := &Handler{
		config: &models.HandlerConfig{EventBroadcaster: &models.Broadcast{}},
		log:    newTestLogger(t),
	}

	reqBody := `{"start":"1","end":"2","step":"15","queries":[{"id":"ok","query":"up"},{"id":"html","query":"html_login"},{"id":"empty","query":"empty_200"},{"id":"null","query":"null_200"}]}`
	req := httptest.NewRequest(http.MethodPost, "/api/telemetry/prometheus/"+connID.String()+"/query_range_batch", strings.NewReader(reqBody))
	req = mux.SetURLVars(req, map[string]string{"connectionID": connID.String()})
	rec := httptest.NewRecorder()

	h.PrometheusTelemetryQueryRangeBatchHandler(rec, req, nil, &models.User{}, provider)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d (body=%q)", rec.Code, rec.Body.String())
	}
	var resp struct {
		Results []prometheusBatchResultItem `json:"results"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("batch response was not valid JSON: %v (raw=%q)", err, rec.Body.String())
	}
	if len(resp.Results) != 4 {
		t.Fatalf("expected 4 results, got %d", len(resp.Results))
	}
	if resp.Results[0].ID != "ok" || resp.Results[0].Error != "" || string(resp.Results[0].Response) != okPayload {
		t.Errorf("healthy query corrupted: %+v", resp.Results[0])
	}
	for _, item := range resp.Results[1:] {
		if !strings.Contains(item.Error, "invalid JSON") {
			t.Errorf("item %q: expected inline invalid JSON error, got %q (response=%q)", item.ID, item.Error, string(item.Response))
		}
		if len(item.Response) != 0 {
			t.Errorf("item %q: expected empty response on error, got %q", item.ID, string(item.Response))
		}
	}
}

func TestPrometheusTelemetryQueryHandlers_ClassifyUpstreamErrors(t *testing.T) {
	cases := []struct {
		name       string
		status     int
		body       string
		wantStatus int
		wantCode   string
		wantError  string
	}{
		{
			name:       "invalid query",
			status:     http.StatusBadRequest,
			body:       `{"status":"error","errorType":"bad_data","error":"invalid parameter \"query\": 1:9: parse error: unclosed left parenthesis"}`,
			wantStatus: http.StatusBadRequest,
			wantCode:   ErrTelemetryPrometheusQueryCode,
			wantError:  `Prometheus rejected the query: invalid parameter "query": 1:9: parse error: unclosed left parenthesis`,
		},
		{
			name:       "query that cannot be executed",
			status:     http.StatusUnprocessableEntity,
			body:       `{"status":"error","errorType":"execution","error":"found duplicate series for the match group"}`,
			wantStatus: http.StatusBadRequest,
			wantCode:   ErrTelemetryPrometheusQueryCode,
			wantError:  "Prometheus rejected the query: found duplicate series for the match group",
		},
		{
			name:       "400 that is not from the query API",
			status:     http.StatusBadRequest,
			body:       "Client sent an HTTP request to an HTTPS server.",
			wantStatus: http.StatusBadGateway,
			wantCode:   ErrTelemetryPrometheusCode,
			wantError:  "Prometheus telemetry request failed during datasource query",
		},
		{
			name:       "400 from a gateway without an error type",
			status:     http.StatusBadRequest,
			body:       `{"status":"error","error":"bad request"}`,
			wantStatus: http.StatusBadGateway,
			wantCode:   ErrTelemetryPrometheusCode,
			wantError:  "Prometheus telemetry request failed during datasource query",
		},
		{
			name:       "422 from a gateway without an error type",
			status:     http.StatusUnprocessableEntity,
			body:       `{"status":"error","error":"unprocessable entity"}`,
			wantStatus: http.StatusBadGateway,
			wantCode:   ErrTelemetryPrometheusCode,
			wantError:  "Prometheus telemetry request failed during datasource query",
		},
		{
			name:       "rejected credential",
			status:     http.StatusUnauthorized,
			body:       "Unauthorized",
			wantStatus: http.StatusBadGateway,
			wantCode:   ErrTelemetryPrometheusAuthCode,
			wantError:  "Prometheus rejected the connection's credential",
		},
		{
			name:       "query timeout",
			status:     http.StatusServiceUnavailable,
			body:       `{"status":"error","errorType":"timeout","error":"query timed out in expression evaluation"}`,
			wantStatus: http.StatusBadGateway,
			wantCode:   ErrTelemetryPrometheusCode,
			wantError:  "Prometheus telemetry request failed during datasource query",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer upstream.Close()

			connID := uuid.Must(uuid.NewV4())
			provider := newTelemetrySpyProvider()
			provider.getConnectionFn = func(_ string, _ core.Uuid) (*connections.Connection, int, error) {
				return &connections.Connection{
					ID:       connID,
					Kind:     "prometheus",
					Name:     "test-prom",
					Status:   connections.CONNECTED,
					Metadata: core.Map{"url": upstream.URL},
				}, http.StatusOK, nil
			}
			h := &Handler{log: newTestLogger(t)}
			vars := map[string]string{"connectionID": connID.String()}

			for path, handle := range map[string]func(http.ResponseWriter, *http.Request, *models.Preference, *models.User, models.Provider){
				"query":       h.PrometheusTelemetryQueryHandler,
				"query_range": h.PrometheusTelemetryQueryRangeHandler,
			} {
				req := mux.SetURLVars(httptest.NewRequest(http.MethodGet, "/api/telemetry/prometheus/"+connID.String()+"/"+path+"?query=sum(up", nil), vars)
				rec := httptest.NewRecorder()
				handle(rec, req, nil, nil, provider)

				var resp struct {
					Code  string `json:"code"`
					Error string `json:"error"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
					t.Fatalf("%s: decode response: %v (body=%s)", path, err, rec.Body.String())
				}
				if rec.Code != tc.wantStatus || resp.Code != tc.wantCode {
					t.Errorf("%s: got %d %s, want %d %s", path, rec.Code, resp.Code, tc.wantStatus, tc.wantCode)
				}
				if resp.Error != tc.wantError {
					t.Errorf("%s: error = %q, want %q", path, resp.Error, tc.wantError)
				}
			}

			req := mux.SetURLVars(httptest.NewRequest(http.MethodPost, "/api/telemetry/prometheus/"+connID.String()+"/query_range_batch", strings.NewReader(`{"queries":[{"id":"a","query":"sum(up"}]}`)), vars)
			rec := httptest.NewRecorder()
			h.PrometheusTelemetryQueryRangeBatchHandler(rec, req, nil, nil, provider)

			var resp struct {
				Results []prometheusBatchResultItem `json:"results"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("query_range_batch: decode response: %v (body=%s)", err, rec.Body.String())
			}
			if rec.Code != http.StatusOK || len(resp.Results) != 1 || !strings.Contains(resp.Results[0].Error, tc.wantError) {
				t.Errorf("query_range_batch: got %d %+v, want one result with error %q", rec.Code, resp.Results, tc.wantError)
			}
		})
	}
}
