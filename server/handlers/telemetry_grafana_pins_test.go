package handlers

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshery/server/models/telemetry/grafana"
	"github.com/meshery/schemas/models/core"
)

type pinSaveProvider struct {
	*telemetrySpyProvider
	updates   int
	lastField string
	lastValue any
	updateFn  func(field string, value any) (bool, *connections.Connection, error)
}

func (p *pinSaveProvider) UpdateConnectionMetadataFieldIfConnected(_ string, _ core.Uuid, _ time.Time, field string, value any) (bool, *connections.Connection, error) {
	p.updates++
	p.lastField = field
	p.lastValue = value
	if p.updateFn != nil {
		return p.updateFn(field, value)
	}
	metadata := core.Map{}
	if value != nil {
		metadata[field] = value
	}
	return true, &connections.Connection{Status: connections.CONNECTED, Metadata: metadata}, nil
}

func TestGrafanaPinnedBoardsRejectsConnectionDisconnectedDuringSave(t *testing.T) {
	id := uuid.Must(uuid.NewV4())
	original := []grafana.PinnedBoard{{UID: "first", Title: "First"}}
	conn := &connections.Connection{ID: id, Kind: "grafana", Status: connections.CONNECTED, Metadata: core.Map{grafana.MetadataPinnedBoardsKey: original, "url": "https://grafana.example"}}
	provider := &pinSaveProvider{telemetrySpyProvider: newTelemetrySpyProvider()}
	provider.getConnectionFn = func(string, core.Uuid) (*connections.Connection, int, error) { return conn, 200, nil }
	provider.updateFn = func(string, any) (bool, *connections.Connection, error) {
		return false, &connections.Connection{ID: id, Kind: "grafana", Status: connections.DISCONNECTED}, nil
	}
	h := &Handler{log: newTestLogger(t)}
	req := mux.SetURLVars(httptest.NewRequest(http.MethodPost, "/pinned", strings.NewReader(`[{"uid":"new","title":"New"}]`)), map[string]string{"connectionID": id.String()})
	rec := httptest.NewRecorder()
	h.GrafanaTelemetryPinnedBoardsHandler(rec, req, nil, &models.User{}, provider)

	if rec.Code != http.StatusConflict {
		t.Fatalf("status=%d body=%s, want 409", rec.Code, rec.Body.String())
	}
	if decoded := decodeErrorBody(t, rec.Body.Bytes()); decoded.Code != ErrTelemetryConnectionNotConnectedCode {
		t.Fatalf("error code=%q, want %q", decoded.Code, ErrTelemetryConnectionNotConnectedCode)
	}
	if provider.updates != 1 {
		t.Fatalf("metadata update attempts=%d, want 1", provider.updates)
	}
	if !reflect.DeepEqual(conn.Metadata[grafana.MetadataPinnedBoardsKey], original) {
		t.Fatal("stale save mutated saved pins")
	}
	if conn.Metadata["url"] != "https://grafana.example" {
		t.Fatal("stale save mutated unrelated metadata")
	}
}

func TestGrafanaPinnedBoardsRejectsConnectionRepointedDuringSave(t *testing.T) {
	id := uuid.Must(uuid.NewV4())
	loadedAt := time.Date(2026, 12, 28, 20, 0, 0, 0, time.UTC)
	repointedAt := loadedAt.Add(time.Second)
	original := []grafana.PinnedBoard{{UID: "first", Title: "First"}}
	conn := &connections.Connection{ID: id, Kind: "grafana", Status: connections.CONNECTED, UpdatedAt: loadedAt, Metadata: core.Map{grafana.MetadataPinnedBoardsKey: original, "url": "https://grafana-old.example"}}
	provider := &pinSaveProvider{telemetrySpyProvider: newTelemetrySpyProvider()}
	provider.getConnectionFn = func(string, core.Uuid) (*connections.Connection, int, error) { return conn, 200, nil }
	provider.updateFn = func(string, any) (bool, *connections.Connection, error) {
		return false, &connections.Connection{ID: id, Kind: "grafana", Status: connections.CONNECTED, UpdatedAt: repointedAt, Metadata: core.Map{"url": "https://grafana-new.example"}}, nil
	}
	h := &Handler{log: newTestLogger(t)}
	req := mux.SetURLVars(httptest.NewRequest(http.MethodPost, "/pinned", strings.NewReader(`[{"uid":"new","title":"New"}]`)), map[string]string{"connectionID": id.String()})
	rec := httptest.NewRecorder()
	h.GrafanaTelemetryPinnedBoardsHandler(rec, req, nil, &models.User{}, provider)

	if rec.Code != http.StatusConflict {
		t.Fatalf("status=%d body=%s, want 409", rec.Code, rec.Body.String())
	}
	if decoded := decodeErrorBody(t, rec.Body.Bytes()); decoded.Code != ErrUpdateConnectionCode {
		t.Fatalf("error code=%q, want %q", decoded.Code, ErrUpdateConnectionCode)
	}
	if provider.updates != 1 {
		t.Fatalf("metadata update attempts=%d, want 1", provider.updates)
	}
	if !reflect.DeepEqual(conn.Metadata[grafana.MetadataPinnedBoardsKey], original) {
		t.Fatal("stale save mutated saved pins")
	}
	if conn.Metadata["url"] != "https://grafana-old.example" {
		t.Fatal("stale save mutated unrelated metadata")
	}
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
				if provider.lastField != grafana.MetadataPinnedBoardsKey {
					t.Fatalf("saved metadata field = %q, want %q", provider.lastField, grafana.MetadataPinnedBoardsKey)
				}
				if len(tc.wantBoards) == 0 {
					if provider.lastValue != nil {
						t.Fatalf("empty replacement sent value %v, want delete", provider.lastValue)
					}
					if _, ok := conn.Metadata[grafana.MetadataPinnedBoardsKey]; ok {
						t.Fatal("empty replacement did not clear pins")
					}
				} else {
					if !reflect.DeepEqual(provider.lastValue, tc.wantBoards) {
						t.Fatalf("saved pinned boards = %v, want %v", provider.lastValue, tc.wantBoards)
					}
					if !reflect.DeepEqual(conn.Metadata[grafana.MetadataPinnedBoardsKey], tc.wantBoards) {
						t.Fatal("valid pins changed or reordered")
					}
				}
			}
		})
	}
}
