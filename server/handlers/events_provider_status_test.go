package handlers

import (
	"context"
	stderrors "errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/httputil"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/schemas/models/core"
)

// failingEventsProvider fails every event call the handlers make with err, as
// a remote provider that refuses the request does.
type failingEventsProvider struct {
	*models.DefaultLocalProvider
	err error
}

func (p *failingEventsProvider) GetEvents(string, *events.EventsFilter, int, core.Uuid, core.Uuid) (*models.EventsResponse, error) {
	return nil, p.err
}

func (p *failingEventsProvider) GetEventTypes(string, core.Uuid, core.Uuid) (models.EventTypesResponse, error) {
	return models.EventTypesResponse{}, p.err
}

func (p *failingEventsProvider) UpdateEventStatus(string, core.Uuid, string) error {
	return p.err
}

func (p *failingEventsProvider) BulkUpdateEventStatus(string, []*core.Uuid, string) error {
	return p.err
}

func (p *failingEventsProvider) BulkDeleteEvent(string, []*core.Uuid) error {
	return p.err
}

func (p *failingEventsProvider) DeleteEvent(string, core.Uuid) error {
	return p.err
}

// eventRequest builds a request as the router hands it to an event handler:
// with the provider token in its context and, for the routes that have one,
// the event ID as the "id" path variable.
func eventRequest(method, target, body, eventID string) *http.Request {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req = req.WithContext(context.WithValue(req.Context(), models.TokenCtxKey, "test-token"))
	if eventID != "" {
		req = mux.SetURLVars(req, map[string]string{"id": eventID})
	}
	return req
}

// A remote provider that refuses an event request answers with a status that
// says why: the session ran out (401), the user may not touch the event (403),
// the event is gone (404), or it wants the client to slow down (429). The
// handlers must pass that status on instead of answering 500 for all of them,
// and keep the 500 for a failure that carries no provider status.
func TestEventHandlersKeepProviderStatus(t *testing.T) {
	eventID := uuid.Must(uuid.NewV4()).String()
	idsBody := `{"ids":["` + eventID + `"]}`

	handlers := []struct {
		name string
		call func(h *Handler, w http.ResponseWriter, user *models.User, provider models.Provider)
	}{
		{"GetAllEvents", func(h *Handler, w http.ResponseWriter, user *models.User, provider models.Provider) {
			h.GetAllEvents(w, eventRequest(http.MethodGet, "/api/system/events", "", ""), nil, user, provider)
		}},
		{"GetEventTypes", func(h *Handler, w http.ResponseWriter, user *models.User, provider models.Provider) {
			h.GetEventTypes(w, eventRequest(http.MethodGet, "/api/system/events/types", "", ""), nil, user, provider)
		}},
		{"UpdateEventStatus", func(h *Handler, w http.ResponseWriter, user *models.User, provider models.Provider) {
			req := eventRequest(http.MethodPut, "/api/system/events/status/"+eventID, `{"status":"read"}`, eventID)
			h.UpdateEventStatus(w, req, nil, user, provider)
		}},
		{"BulkUpdateEventStatus", func(h *Handler, w http.ResponseWriter, user *models.User, provider models.Provider) {
			req := eventRequest(http.MethodPut, "/api/system/events/status/bulk", `{"status":"read","ids":["`+eventID+`"]}`, "")
			h.BulkUpdateEventStatus(w, req, nil, user, provider)
		}},
		{"BulkDeleteEvent", func(h *Handler, w http.ResponseWriter, user *models.User, provider models.Provider) {
			h.BulkDeleteEvent(w, eventRequest(http.MethodDelete, "/api/system/events/bulk", idsBody, ""), nil, user, provider)
		}},
		{"DeleteEvent", func(h *Handler, w http.ResponseWriter, user *models.User, provider models.Provider) {
			h.DeleteEvent(w, eventRequest(http.MethodDelete, "/api/system/events/"+eventID, "", eventID), nil, user, provider)
		}},
	}

	refused := func(status int) error {
		return models.ErrPost(stderrors.New("refused by the remote provider"), "events", status)
	}
	failures := []struct {
		name           string
		err            error
		wantStatus     int
		wantRetryAfter string // expected Retry-After header, "" when none
	}{
		{"provider 401", refused(http.StatusUnauthorized), http.StatusUnauthorized, ""},
		{"provider 403", refused(http.StatusForbidden), http.StatusForbidden, ""},
		{"provider 404", models.ErrFetch(stderrors.New("no such event"), "events", http.StatusNotFound), http.StatusNotFound, ""},
		{"provider 429 with Retry-After", httputil.WithProviderRetryAfter(refused(http.StatusTooManyRequests), "17"), http.StatusTooManyRequests, "17"},
		// No delay from the provider: writeMeshkitError (utils.go,
		// forwardProviderRetryAfter) sends the 1-second default the API
		// contract requires on every 429.
		{"provider 429 without Retry-After", refused(http.StatusTooManyRequests), http.StatusTooManyRequests, "1"},
		{"provider 503", refused(http.StatusServiceUnavailable), http.StatusServiceUnavailable, ""},
		{"no provider status", stderrors.New("database is locked"), http.StatusInternalServerError, ""},
	}

	for _, handler := range handlers {
		for _, failure := range failures {
			t.Run(handler.name+"/"+failure.name, func(t *testing.T) {
				h := &Handler{log: newTestLogger(t)}
				provider := &failingEventsProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}, err: failure.err}
				user := &models.User{ID: uuid.Must(uuid.NewV4())}
				rec := httptest.NewRecorder()

				handler.call(h, rec, user, provider)

				if rec.Code != failure.wantStatus {
					t.Fatalf("status = %d, want %d; body=%s", rec.Code, failure.wantStatus, rec.Body.String())
				}
				if got := rec.Header().Get("Retry-After"); got != failure.wantRetryAfter {
					t.Fatalf("Retry-After = %q, want %q", got, failure.wantRetryAfter)
				}
			})
		}
	}
}
