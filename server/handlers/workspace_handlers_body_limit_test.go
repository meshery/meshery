package handlers

import (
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
			return strings.NewReader(strings.Repeat("a", maxWorkspacePayloadSize+1))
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
			})
		}
	}
}
