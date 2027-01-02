package handlers

import (
	"context"
	stderrors "errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/httputil"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/schemas/models/core"
)

// failingEventsProvider fails the event list with err, as a remote provider
// that refuses the request does.
type failingEventsProvider struct {
	*models.DefaultLocalProvider
	err error
}

func (p *failingEventsProvider) GetEvents(string, *events.EventsFilter, int, core.Uuid, core.Uuid) (*models.EventsResponse, error) {
	return nil, p.err
}

// A remote provider that refuses the event list answers with a status that says
// why: the session ran out (401), the user may not see the events (403), or it
// wants the client to slow down (429). The handler must pass that status on
// instead of answering 500 for all of them, and keep the 500 for a failure that
// carries no provider status.
func TestGetAllEventsKeepsProviderStatus(t *testing.T) {
	refused := func(status int) error {
		return models.ErrFetch(stderrors.New("refused by the remote provider"), "events", status)
	}
	failures := []struct {
		name           string
		err            error
		wantStatus     int
		wantRetryAfter string // expected Retry-After header, "" when none
	}{
		{"provider 401", refused(http.StatusUnauthorized), http.StatusUnauthorized, ""},
		{"provider 403", refused(http.StatusForbidden), http.StatusForbidden, ""},
		{"provider 404", refused(http.StatusNotFound), http.StatusNotFound, ""},
		{"provider 429 with Retry-After", httputil.WithProviderRetryAfter(refused(http.StatusTooManyRequests), "17"), http.StatusTooManyRequests, "17"},
		// No delay from the provider: writeMeshkitError (utils.go,
		// forwardProviderRetryAfter) sends the 1-second default the API
		// contract requires on every 429.
		{"provider 429 without Retry-After", refused(http.StatusTooManyRequests), http.StatusTooManyRequests, "1"},
		{"provider 503", refused(http.StatusServiceUnavailable), http.StatusServiceUnavailable, ""},
		{"no provider status", stderrors.New("database is locked"), http.StatusInternalServerError, ""},
	}

	for _, failure := range failures {
		t.Run(failure.name, func(t *testing.T) {
			h := &Handler{log: newTestLogger(t)}
			provider := &failingEventsProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}, err: failure.err}
			req := httptest.NewRequest(http.MethodGet, "/api/system/events", nil)
			req = req.WithContext(context.WithValue(req.Context(), models.TokenCtxKey, "test-token"))
			rec := httptest.NewRecorder()

			h.GetAllEvents(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, provider)

			if rec.Code != failure.wantStatus {
				t.Fatalf("status = %d, want %d; body=%s", rec.Code, failure.wantStatus, rec.Body.String())
			}
			if got := rec.Header().Get("Retry-After"); got != failure.wantRetryAfter {
				t.Fatalf("Retry-After = %q, want %q", got, failure.wantRetryAfter)
			}
		})
	}
}
