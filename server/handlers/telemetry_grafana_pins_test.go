package handlers

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshery/server/models/telemetry/grafana"
	"github.com/meshery/schemas/models/core"
)

type pinSaveProvider struct {
	*telemetrySpyProvider
	updates int
}

func (p *pinSaveProvider) UpdateConnectionById(_ string, _ *connections.ConnectionPayload, _ string) (*connections.Connection, error) {
	p.updates++
	return &connections.Connection{}, nil
}

func TestGrafanaPinnedBoardsValidateBeforeSaving(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		wantStatus int
		wantBoards []grafana.PinnedBoard
	}{
		{name: "empty UID", body: `[{"uid":"","title":"Invalid"}]`, wantStatus: 400},
		{name: "whitespace UID", body: `[{"uid":" \t","title":"Invalid"}]`, wantStatus: 400},
		{name: "missing UID", body: `[{"title":"Invalid"}]`, wantStatus: 400},
		{name: "null entry", body: `[null]`, wantStatus: 400},
		{name: "valid followed by invalid", body: `[{"uid":"good","title":"Good"},{"uid":""}]`, wantStatus: 400},
		{name: "valid repair", body: `[{"uid":"second","title":"Second"},{"uid":"first","title":""}]`, wantStatus: 200, wantBoards: []grafana.PinnedBoard{{UID: "second", Title: "Second"}, {UID: "first", Title: ""}}},
		{name: "clear list", body: `[]`, wantStatus: 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := uuid.Must(uuid.NewV4())
			original := []grafana.PinnedBoard{{UID: "", Title: "Old invalid"}, {UID: "first", Title: "First"}}
			conn := &connections.Connection{Kind: "grafana", Status: connections.CONNECTED, Metadata: core.Map{grafana.MetadataPinnedBoardsKey: original, "url": "https://grafana.example"}}
			provider := &pinSaveProvider{telemetrySpyProvider: newTelemetrySpyProvider()}
			provider.getConnectionFn = func(string, core.Uuid) (*connections.Connection, int, error) { return conn, 200, nil }
			h := &Handler{log: newTestLogger(t)}
			req := mux.SetURLVars(httptest.NewRequest(http.MethodPost, "/pinned", strings.NewReader(tc.body)), map[string]string{"connectionID": id.String()})
			rec := httptest.NewRecorder()
			h.GrafanaTelemetryPinnedBoardsHandler(rec, req, nil, &models.User{}, provider)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			if conn.Metadata["url"] != "https://grafana.example" {
				t.Fatal("unrelated metadata changed")
			}
			if tc.wantStatus == 400 {
				if provider.updates != 0 || !reflect.DeepEqual(conn.Metadata[grafana.MetadataPinnedBoardsKey], original) {
					t.Fatal("invalid request mutated saved pins")
				}
			} else {
				if provider.updates != 1 {
					t.Fatal("valid replacement was not saved")
				}
				if len(tc.wantBoards) == 0 {
					if _, ok := conn.Metadata[grafana.MetadataPinnedBoardsKey]; ok {
						t.Fatal("empty replacement did not clear pins")
					}
				} else if !reflect.DeepEqual(conn.Metadata[grafana.MetadataPinnedBoardsKey], tc.wantBoards) {
					t.Fatal("valid pins changed or reordered")
				}
			}
		})
	}
}
