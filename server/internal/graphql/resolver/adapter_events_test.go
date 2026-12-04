package resolver

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/internal/graphql/model"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/models/events"
)

// failingAdaptersTracker fails every deploy and undeploy.
type failingAdaptersTracker struct{ err error }

func (f failingAdaptersTracker) AddAdapter(context.Context, models.Adapter)    {}
func (f failingAdaptersTracker) RemoveAdapter(context.Context, models.Adapter) {}
func (f failingAdaptersTracker) GetAdapters(context.Context) []models.Adapter  { return nil }
func (f failingAdaptersTracker) DeployAdapter(context.Context, models.Adapter) error {
	return f.err
}
func (f failingAdaptersTracker) UndeployAdapter(context.Context, models.Adapter) error {
	return f.err
}

// adapterEventsProvider records persisted events. Only PersistEvent is implemented;
// any other call panics on the nil embedded Provider.
type adapterEventsProvider struct {
	models.Provider
	persisted []events.Event
}

func (p *adapterEventsProvider) PersistEvent(event events.Event, _ string) (models.PersistedEvent, error) {
	p.persisted = append(p.persisted, event)
	return models.PersistedEvent{Event: &event, Disposition: models.EventCreated}, nil
}

// TestChangeAdapterStatusRecordsFailureEvent verifies that a failed deploy or undeploy is
// recorded as an error event for the requesting user, so it shows in the notification center.
func TestChangeAdapterStatusRecordsFailureEvent(t *testing.T) {
	for _, tc := range []struct {
		status model.Status
		action string
	}{
		{model.StatusEnabled, "deploy"},
		{model.StatusDisabled, "undeploy"},
	} {
		t.Run(tc.action, func(t *testing.T) {
			deployErr := errors.New("platform local is not supported")
			r := &Resolver{Config: &models.HandlerConfig{AdapterTracker: failingAdaptersTracker{err: deployErr}}}
			provider := &adapterEventsProvider{}
			user := &models.User{ID: uuid.Must(uuid.NewV4())}
			ctx := context.WithValue(context.Background(), models.UserCtxKey, user)
			ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")

			status, err := r.changeAdapterStatus(ctx, provider, tc.status, "meshery-istio", "10003")
			if !errors.Is(err, deployErr) || status != model.StatusUnknown {
				t.Fatalf("expected the tracker error and status Unknown, got %v, %v", status, err)
			}
			if len(provider.persisted) != 1 {
				t.Fatalf("expected 1 persisted event, got %d", len(provider.persisted))
			}
			event := provider.persisted[0]
			if event.Category != "adapter" || event.Action != tc.action || event.Severity != events.Error {
				t.Errorf("unexpected event category/action/severity: %q/%q/%q", event.Category, event.Action, event.Severity)
			}
			if event.Owner == nil || fmt.Sprint(*event.Owner) != user.ID.String() {
				t.Errorf("expected event owned by %s, got %v", user.ID, event.Owner)
			}
			if !strings.Contains(event.Description, "meshery-istio:10003") {
				t.Errorf("expected description to name the adapter, got %q", event.Description)
			}
		})
	}
}

// TestChangeAdapterStatusWithoutUserRecordsNothing verifies that a failure with no user in
// the context does not persist an ownerless event.
func TestChangeAdapterStatusWithoutUserRecordsNothing(t *testing.T) {
	r := &Resolver{Config: &models.HandlerConfig{AdapterTracker: failingAdaptersTracker{err: errors.New("boom")}}}
	provider := &adapterEventsProvider{}

	if _, err := r.changeAdapterStatus(context.Background(), provider, model.StatusEnabled, "meshery-istio", "10003"); err == nil {
		t.Fatal("expected an error")
	}
	if len(provider.persisted) != 0 {
		t.Errorf("expected no persisted events, got %d", len(provider.persisted))
	}
}
