package handlers

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
)

func TestWorkspaceHandlers_RequestBodyErrors(t *testing.T) {
	id := uuid.Must(uuid.NewV4()).String()
	h := &Handler{config: &models.HandlerConfig{}, log: newTestLogger(t)}

	handlers := []struct {
		name   string
		method string
		call   func(http.ResponseWriter, *http.Request, *models.Preference, *models.User, models.Provider)
	}{
		{"save", http.MethodPost, h.SaveWorkspaceHandler},
		{"update", http.MethodPut, h.UpdateWorkspaceHandler},
	}
	bodies := []struct {
		name string
		body func() io.Reader
		want int
	}{
		{"too large", func() io.Reader {
			return strings.NewReader(strings.Repeat("a", (4<<20)+1))
		}, http.StatusRequestEntityTooLarge},
		{"read error", func() io.Reader {
			return iotest.ErrReader(errors.New("connection reset"))
		}, http.StatusBadRequest},
	}

	for _, handler := range handlers {
		for _, body := range bodies {
			t.Run(handler.name+" "+body.name, func(t *testing.T) {
				req := httptest.NewRequest(handler.method, "/api/workspaces/"+id, body.body())
				req = mux.SetURLVars(req, map[string]string{"id": id})
				rec := httptest.NewRecorder()

				// A rejected body must be answered before the provider is used.
				handler.call(rec, req, nil, &models.User{}, &workspaceFailingProvider{})

				if rec.Code != body.want {
					t.Fatalf("status = %d, want %d: %s", rec.Code, body.want, rec.Body.String())
				}

				if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
					t.Fatalf("Content-Type = %q, want JSON", ct)
				}
				var got struct {
					Code        string   `json:"code"`
					Error       string   `json:"error"`
					Remediation []string `json:"suggestedRemediation"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
					t.Fatalf("decode error body: %v: %s", err, rec.Body.String())
				}
				if got.Code != ErrRequestBodyCode || got.Error == "" || len(got.Remediation) == 0 {
					t.Fatalf("unexpected error body: %s", rec.Body.String())
				}
			})
		}
	}
}

func TestSaveWorkspaceHandler_AcceptsBodyAtSizeLimit(t *testing.T) {
	h := &Handler{config: &models.HandlerConfig{}, log: newTestLogger(t)}
	provider := newWorkspaceSpyProvider()

	// Trailing spaces keep the JSON valid while filling it to exactly 4 MiB.
	body := `{"name":"ws","organizationId":"` + uuid.Must(uuid.NewV4()).String() + `"}`
	body += strings.Repeat(" ", (4<<20)-len(body))

	req := httptest.NewRequest(http.MethodPost, "/api/workspaces", strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.SaveWorkspaceHandler(rec, req, nil, &models.User{}, provider)

	if rec.Code != http.StatusCreated || !provider.called {
		t.Fatalf("status = %d, provider called = %v: %s", rec.Code, provider.called, rec.Body.String())
	}
}
