package handlers

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
)

type connectionsPagingSpyProvider struct {
	models.Provider
	calls    int
	page     int
	pageSize int
	order    string
}

func (p *connectionsPagingSpyProvider) GetConnections(_ *http.Request, _ string, page, pageSize int, _, order, _ string, _, _, _ []string, _ string) (*connections.ConnectionPage, error) {
	p.calls++
	p.page = page
	p.pageSize = pageSize
	p.order = order
	return &connections.ConnectionPage{
		Connections: []*connections.Connection{},
		TotalCount:  0,
		Page:        page,
		PageSize:    pageSize,
	}, nil
}

func TestGetConnectionsPagingRejectsNonNumeric(t *testing.T) {
	cases := []struct {
		name      string
		query     string
		wantParam string
		wantValue string
	}{
		{"non-numeric page", "page=abc", "page", "abc"},
		{"non-numeric page=all", "page=all", "page", "all"},
		{"non-numeric pageSize", "pageSize=xyz", "pageSize", "xyz"},
		{"non-numeric pagesize", "pagesize=xyz", "pagesize", "xyz"},
		{"non-numeric pagesize next to pageSize=all", "pageSize=all&pagesize=oops", "pagesize", "oops"},
		{"non-numeric pagesize next to numeric pageSize", "pageSize=20&pagesize=oops", "pagesize", "oops"},
		{"non-numeric page with pageSize=all", "page=abc&pageSize=all", "page", "abc"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := &Handler{config: &models.HandlerConfig{}, log: newTestLogger(t)}
			provider := &connectionsPagingSpyProvider{}

			req := httptest.NewRequest(http.MethodGet, "/api/integrations/connections?"+tc.query, nil)
			rec := httptest.NewRecorder()

			h.GetConnections(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, provider)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d (body=%q)", rec.Code, http.StatusBadRequest, rec.Body.String())
			}
			if provider.calls != 0 {
				t.Fatalf("provider GetConnections called %d time(s) with page=%d pageSize=%d, want 0 calls", provider.calls, provider.page, provider.pageSize)
			}
			body := decodeErrorBody(t, rec.Body.Bytes())
			if body.Code != ErrInvalidPagingParamCode {
				t.Fatalf("error code = %q, want %q (body=%q)", body.Code, ErrInvalidPagingParamCode, rec.Body.String())
			}
			wantLong := fmt.Sprintf("query parameter %q must be an integer, got %q", tc.wantParam, tc.wantValue)
			if len(body.LongDescription) != 1 || body.LongDescription[0] != wantLong {
				t.Fatalf("longDescription = %q, want [%q] (body=%q)", body.LongDescription, wantLong, rec.Body.String())
			}
		})
	}
}

func TestGetConnectionsPagingValidAndDefaults(t *testing.T) {
	cases := []struct {
		name         string
		query        string
		wantPage     int
		wantPageSize int
		wantOrder    string
	}{
		{"valid page and pageSize", "page=2&pageSize=25", 2, 25, "updated_at desc"},
		{"omitted paging uses defaults", "", 0, 10, "updated_at desc"},
		{"pageSize above cap is clamped to 100", "pageSize=200", 0, 100, "updated_at desc"},
		{"zero pageSize defaults to 10", "pageSize=0", 0, 10, "updated_at desc"},
		{"negative pageSize defaults to 10", "pageSize=-5", 0, 10, "updated_at desc"},
		{"negative page is clamped to 0", "page=-1", 0, 10, "updated_at desc"},
		{"pageSize=all uses getAllConnections walk", "pageSize=all", 0, 100, "created_at asc"},
		{"pagesize=all uses getAllConnections walk", "pagesize=all", 0, 100, "created_at asc"},
		{"canonical numeric pageSize wins over pagesize=all", "pageSize=20&pagesize=all", 0, 20, "updated_at desc"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := &Handler{config: &models.HandlerConfig{}, log: newTestLogger(t)}
			provider := &connectionsPagingSpyProvider{}

			target := "/api/integrations/connections"
			if tc.query != "" {
				target += "?" + tc.query
			}
			req := httptest.NewRequest(http.MethodGet, target, nil)
			rec := httptest.NewRecorder()

			h.GetConnections(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, provider)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d (body=%q)", rec.Code, http.StatusOK, rec.Body.String())
			}
			if provider.calls != 1 {
				t.Fatalf("provider GetConnections called %d time(s), want 1", provider.calls)
			}
			if provider.page != tc.wantPage || provider.pageSize != tc.wantPageSize || provider.order != tc.wantOrder {
				t.Fatalf("provider saw page=%d pageSize=%d order=%q, want page=%d pageSize=%d order=%q",
					provider.page, provider.pageSize, provider.order, tc.wantPage, tc.wantPageSize, tc.wantOrder)
			}
		})
	}
}
