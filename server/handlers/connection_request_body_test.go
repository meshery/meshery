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

// The connection and controllers configuration write endpoints share
// readConnectionPayload, so every one of them is driven here: an endpoint that
// goes back to an unbounded io.ReadAll fails this table.
func TestConnectionWriteHandlers_RequestBodyErrors(t *testing.T) {
	id := uuid.Must(uuid.NewV4()).String()
	h := &Handler{config: &models.HandlerConfig{}, log: newTestLogger(t)}

	endpoints := []struct {
		name   string
		method string
		call   func(http.ResponseWriter, *http.Request, *models.Preference, *models.User, models.Provider)
	}{
		{"save connection", http.MethodPost, h.SaveConnection},
		{"update connection", http.MethodPut, h.UpdateConnectionById},
		{"connection action", http.MethodPost, h.PerformConnectionAction},
		{"default controllers config", http.MethodPut, h.UpdateControllersDefaultConfig},
		{"connection controllers config", http.MethodPut, h.UpdateConnectionControllersConfig},
	}
	bodies := []struct {
		name     string
		body     func() io.Reader
		want     int
		wantCode string
	}{
		{
			name: "over the limit",
			body: func() io.Reader {
				return strings.NewReader(strings.Repeat(" ", (4<<20)+1))
			},
			want:     http.StatusRequestEntityTooLarge,
			wantCode: ErrRequestBodyCode,
		},
		{
			name: "read error",
			body: func() io.Reader {
				return iotest.ErrReader(errors.New("connection reset"))
			},
			want:     http.StatusBadRequest,
			wantCode: ErrRequestBodyCode,
		},
		{
			// A body exactly at the limit is still read; it is rejected later,
			// as malformed JSON, with a 400.
			name: "at the limit",
			body: func() io.Reader {
				return strings.NewReader(strings.Repeat(" ", 4<<20))
			},
			want:     http.StatusBadRequest,
			wantCode: models.ErrUnmarshalCode,
		},
	}

	for _, endpoint := range endpoints {
		for _, body := range bodies {
			t.Run(endpoint.name+" "+body.name, func(t *testing.T) {
				req := httptest.NewRequest(endpoint.method, "/api/integrations/connections/"+id, body.body())
				req = mux.SetURLVars(req, map[string]string{"connectionId": id})
				rec := httptest.NewRecorder()

				// A rejected body must be answered before the provider is used.
				endpoint.call(rec, req, nil, &models.User{}, &models.DefaultLocalProvider{})

				if rec.Code != body.want {
					t.Fatalf("status = %d, want %d: %s", rec.Code, body.want, rec.Body.String())
				}
				assertMeshkitErrorBody(t, rec, body.wantCode)
			})
		}
	}
}
