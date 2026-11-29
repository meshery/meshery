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
