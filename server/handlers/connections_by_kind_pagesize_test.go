package handlers

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
)

type pageSizeCaptureProvider struct {
	models.Provider
	gotPage     int
	gotPageSize int
	gotKind     []string
}

func (p *pageSizeCaptureProvider) GetConnections(_ *http.Request, _ string, page, pageSize int, _, _, _ string, _, kind, _ []string, _ string) (*connections.ConnectionPage, error) {
	p.gotPage = page
	p.gotPageSize = pageSize
	p.gotKind = kind
	return &connections.ConnectionPage{Page: page, PageSize: pageSize}, nil
}

// GetConnectionsByKind backs the kind-filtered integrations lists (for example
// the Grafana and Prometheus config screens). Modern callers send the canonical
// camelCase `pageSize`, which GetConnections already accepts; both spellings
// must work here too, with camelCase taking precedence when both are present.
func TestGetConnectionsByKindAcceptsPageSize(t *testing.T) {
	tests := []struct {
		name         string
		query        string
		wantPage     int
		wantPageSize int
	}{
		{name: "canonical pageSize", query: "pageSize=25", wantPage: 0, wantPageSize: 25},
		{name: "legacy pagesize", query: "pagesize=15", wantPage: 0, wantPageSize: 15},
		{name: "canonical wins over legacy", query: "pageSize=25&pagesize=5", wantPage: 0, wantPageSize: 25},
		// A non-empty canonical value wins even when it does not parse; the
		// resulting zero falls back to the default 10 instead of consulting the
		// legacy spelling, matching GetConnections via the shared pageSizeParam helper.
		{name: "invalid canonical wins over valid legacy", query: "pageSize=abc&pagesize=15", wantPage: 0, wantPageSize: 10},
		{name: "default when omitted", query: "", wantPage: 0, wantPageSize: 10},
		{name: "cap above 25", query: "pageSize=100", wantPage: 0, wantPageSize: 25},
		{name: "page is forwarded", query: "page=2&pageSize=20", wantPage: 2, wantPageSize: 20},
	}

	h := &Handler{config: &models.HandlerConfig{}, log: newTestLogger(t)}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			provider := &pageSizeCaptureProvider{}
			req := httptest.NewRequest(http.MethodGet, "/api/connections/kind/prometheus?"+tc.query, nil)
			req = mux.SetURLVars(req, map[string]string{"connectionKind": "prometheus"})
			rec := httptest.NewRecorder()

			h.GetConnectionsByKind(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, provider)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusOK, rec.Body.String())
			}
			if provider.gotPageSize != tc.wantPageSize {
				t.Fatalf("provider pageSize = %d, want %d", provider.gotPageSize, tc.wantPageSize)
			}
			if provider.gotPage != tc.wantPage {
				t.Fatalf("provider page = %d, want %d", provider.gotPage, tc.wantPage)
			}
			if len(provider.gotKind) != 1 || provider.gotKind[0] != "prometheus" {
				t.Fatalf("provider kind filter = %v, want [prometheus]", provider.gotKind)
			}
		})
	}
}
