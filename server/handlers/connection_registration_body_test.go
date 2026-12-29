package handlers

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/meshery/meshery/server/models"
)

// ProcessConnectionRegistration decodes the registration event on POST and the
// deprecated body-based cancel on DELETE. Both read the body through
// decodeConnectionJSON, so both are driven here: a path that goes back to an
// unbounded json.NewDecoder(req.Body) fails this table.
func TestProcessConnectionRegistration_RequestBodyErrors(t *testing.T) {
	h := &Handler{config: &models.HandlerConfig{}, log: newTestLogger(t)}

	paths := []struct {
		name   string
		method string
	}{
		{"register", http.MethodPost},
		{"legacy cancel", http.MethodDelete},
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
			name: "over the limit with trailing bytes",
			body: func() io.Reader {
				prefix := `{"id":"00000000-0000-0000-0000-000000000000"}`
				return strings.NewReader(prefix + strings.Repeat(" ", (4<<20)-len(prefix)+1))
			},
			want:     http.StatusRequestEntityTooLarge,
			wantCode: ErrRequestBodyCode,
		},
		{
			name: "over the limit after boundary JSON",
			body: func() io.Reader {
				doc := `{"id":"00000000-0000-0000-0000-000000000000"}`
				return strings.NewReader(strings.Repeat(" ", (4<<20)-len(doc)) + doc + " ")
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
			wantCode: models.ErrUnmarshalCode,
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

	for _, path := range paths {
		for _, body := range bodies {
			t.Run(path.name+" "+body.name, func(t *testing.T) {
				req := httptest.NewRequest(path.method, "/api/integrations/connections/register", body.body())
				rec := httptest.NewRecorder()

				// A rejected body must be answered before the state machine is used.
				h.ProcessConnectionRegistration(rec, req, nil, &models.User{}, &models.DefaultLocalProvider{})

				if rec.Code != body.want {
					t.Fatalf("status = %d, want %d: %s", rec.Code, body.want, rec.Body.String())
				}
				assertMeshkitErrorBody(t, rec, body.wantCode)
			})
		}
	}
}
