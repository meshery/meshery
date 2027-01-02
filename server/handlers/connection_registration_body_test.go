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
			// The decode fails on the first value, long before the cap is
			// reached; the oversized body must still be reported as too large.
			name: "type error over the limit",
			body: func() io.Reader {
				prefix := `{"id":1}`
				return strings.NewReader(prefix + strings.Repeat(" ", (4<<20)-len(prefix)+1))
			},
			want:     http.StatusRequestEntityTooLarge,
			wantCode: ErrRequestBodyCode,
		},
		{
			name: "syntax error over the limit",
			body: func() io.Reader {
				prefix := `{"id":}`
				return strings.NewReader(prefix + strings.Repeat(" ", (4<<20)-len(prefix)+1))
			},
			want:     http.StatusRequestEntityTooLarge,
			wantCode: ErrRequestBodyCode,
		},
		{
			name: "syntax error within the limit",
			body: func() io.Reader {
				return strings.NewReader(`{"id":}`)
			},
			want:     http.StatusBadRequest,
			wantCode: models.ErrUnmarshalCode,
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

// decodeConnectionJSON is driven directly for the boundary: a valid body of
// exactly 4 MiB is accepted, and one byte more is rejected with 413.
func TestDecodeConnectionJSON_Boundary(t *testing.T) {
	h := &Handler{config: &models.HandlerConfig{}, log: newTestLogger(t)}
	doc := `{"id":"00000000-0000-0000-0000-000000000000"}`

	cases := []struct {
		name     string
		body     string
		wantOK   bool
		want     int
		wantCode string
	}{
		{
			name:   "valid JSON exactly at the limit",
			body:   doc + strings.Repeat(" ", (4<<20)-len(doc)),
			wantOK: true,
		},
		{
			name:     "valid JSON one byte over the limit",
			body:     doc + strings.Repeat(" ", (4<<20)-len(doc)+1),
			want:     http.StatusRequestEntityTooLarge,
			wantCode: ErrRequestBodyCode,
		},
		{
			name:     "type error one byte over the limit",
			body:     `{"id":1}` + strings.Repeat(" ", (4<<20)-len(`{"id":1}`)+1),
			want:     http.StatusRequestEntityTooLarge,
			wantCode: ErrRequestBodyCode,
		},
		{
			name:     "type error at the limit",
			body:     `{"id":1}` + strings.Repeat(" ", (4<<20)-len(`{"id":1}`)),
			want:     http.StatusBadRequest,
			wantCode: models.ErrUnmarshalCode,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodDelete, "/api/integrations/connections/register", strings.NewReader(tc.body))
			rec := httptest.NewRecorder()
			body := map[string]string{}

			ok := h.decodeConnectionJSON(rec, req, &body, "request body")

			if ok != tc.wantOK {
				t.Fatalf("decodeConnectionJSON = %v, want %v (status %d: %s)", ok, tc.wantOK, rec.Code, rec.Body.String())
			}
			if tc.wantOK {
				if body["id"] == "" {
					t.Fatalf("body was not decoded: %v", body)
				}
				return
			}
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tc.want, rec.Body.String())
			}
			assertMeshkitErrorBody(t, rec, tc.wantCode)
		})
	}
}
