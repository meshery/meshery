package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshery/server/models/connections"
)

type connectionsByKindSpyProvider struct {
	models.Provider
	gotPageSize int
	gotKinds    []string
}

func (s *connectionsByKindSpyProvider) GetConnections(_ *http.Request, _ string, _ int, pageSize int, _, _, _ string, _ []string, kinds []string, _ []string, _ string) (*connections.ConnectionPage, error) {
	s.gotPageSize = pageSize
	s.gotKinds = kinds
	return &connections.ConnectionPage{}, nil
}

func TestGetConnectionsByKind_PageSize(t *testing.T) {
	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	h := &Handler{log: log}
	user := &models.User{ID: uuid.Must(uuid.NewV4())}

	cases := []struct {
		name     string
		query    string
		wantSize int
	}{
		{name: "canonical camelCase pageSize", query: "?pageSize=15", wantSize: 15},
		{name: "legacy lowercase pagesize fallback", query: "?pagesize=12", wantSize: 12},
		{name: "canonical pageSize takes precedence over legacy pagesize", query: "?pageSize=20&pagesize=5", wantSize: 20},
		{name: "default pageSize when omitted", query: "", wantSize: 10},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spy := &connectionsByKindSpyProvider{}
			req := httptest.NewRequest(http.MethodGet, "/api/integrations/connections/kubernetes"+tc.query, nil)
			req = mux.SetURLVars(req, map[string]string{"connectionKind": "kubernetes"})
			rec := httptest.NewRecorder()

			h.GetConnectionsByKind(rec, req, nil, user, spy)

			if rec.Code != http.StatusOK {
				t.Fatalf("expected status 200, got %d: %s", rec.Code, rec.Body.String())
			}
			if spy.gotPageSize != tc.wantSize {
				t.Fatalf("expected pageSize %d, got %d", tc.wantSize, spy.gotPageSize)
			}
		})
	}

	t.Run("invalid non-numeric pageSize returns 400", func(t *testing.T) {
		spy := &connectionsByKindSpyProvider{}
		req := httptest.NewRequest(http.MethodGet, "/api/integrations/connections/kubernetes?pageSize=abc", nil)
		req = mux.SetURLVars(req, map[string]string{"connectionKind": "kubernetes"})
		rec := httptest.NewRecorder()

		h.GetConnectionsByKind(rec, req, nil, user, spy)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected status 400, got %d: %s", rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
			t.Fatalf("expected Content-Type application/json, got %q", ct)
		}
	})
}
