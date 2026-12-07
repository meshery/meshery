package models

import (
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/models/events"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// newEventsSortTestProvider returns a local provider over an in-memory events
// table seeded with three events owned by the returned user. Their creation
// times run oldest to newest in the order low, high, mid, and their
// severities sort alphabetically as critical, error, informational, so the
// creation-time order and the severity order differ.
func newEventsSortTestProvider(t *testing.T) (*DefaultLocalProvider, uuid.UUID) {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	if err := db.AutoMigrate(&events.Event{}); err != nil {
		t.Fatalf("failed to migrate event schema: %v", err)
	}

	userID, err := uuid.NewV4()
	if err != nil {
		t.Fatalf("failed to generate user id: %v", err)
	}

	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	seed := []struct {
		description string
		severity    events.EventSeverity
		createdAt   time.Time
	}{
		{"low", events.Informational, base},
		{"high", events.Critical, base.Add(time.Minute)},
		{"mid", events.Error, base.Add(2 * time.Minute)},
	}
	for _, s := range seed {
		event := events.NewEvent().
			FromOwner(userID).
			WithCategory("connection").
			WithAction("update").
			WithSeverity(s.severity).
			WithDescription(s.description).
			Build()
		event.CreatedAt = s.createdAt
		event.UpdatedAt = s.createdAt
		if err := db.Create(event).Error; err != nil {
			t.Fatalf("failed to seed event %q: %v", s.description, err)
		}
	}

	return &DefaultLocalProvider{
		EventsPersister: &EventsPersister{DB: &database.Handler{DB: db}},
	}, userID
}

func eventDescriptions(resp *EventsResponse) []string {
	out := make([]string, 0, len(resp.Events))
	for _, e := range resp.Events {
		out = append(out, e.Description)
	}
	return out
}

func assertEventOrder(t *testing.T, resp *EventsResponse, want []string) {
	t.Helper()
	got := eventDescriptions(resp)
	if len(got) != len(want) {
		t.Fatalf("got %d events %v, want %v", len(got), got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("event order = %v, want %v", got, want)
		}
	}
}

// TestGetEventsSortByNameFallsBackToDefaultOrder pins #25217: `name` used to be
// on the events sort allow-list, but the events table has no such column, so
// `?sort=name` reached ORDER BY and the query failed with "no such column:
// name", which the handler returned as a 500.
func TestGetEventsSortByNameFallsBackToDefaultOrder(t *testing.T) {
	provider, userID := newEventsSortTestProvider(t)

	for _, order := range []string{"asc", "desc"} {
		t.Run(order, func(t *testing.T) {
			resp, err := provider.GetEvents("", &events.EventsFilter{SortOn: "name", Order: order}, 0, userID, uuid.Nil)
			if err != nil {
				t.Fatalf("GetEvents(sort=name) returned error: %v", err)
			}
			if resp.TotalCount != 3 {
				t.Errorf("TotalCount = %d, want 3", resp.TotalCount)
			}
			assertEventOrder(t, resp, []string{"mid", "high", "low"})
		})
	}
}

// TestGetEventsSortByEventColumns verifies the columns that replaced `name`
// are real and actually order the result.
func TestGetEventsSortByEventColumns(t *testing.T) {
	provider, userID := newEventsSortTestProvider(t)

	tests := []struct {
		name   string
		filter events.EventsFilter
		want   []string
	}{
		{"severity asc", events.EventsFilter{SortOn: "severity", Order: "asc"}, []string{"high", "mid", "low"}},
		{"severity desc", events.EventsFilter{SortOn: "severity", Order: "desc"}, []string{"low", "mid", "high"}},
		{"created_at asc", events.EventsFilter{SortOn: "created_at", Order: "asc"}, []string{"low", "high", "mid"}},
		{"camelCase createdAt desc", events.EventsFilter{SortOn: "createdAt", Order: "desc"}, []string{"mid", "high", "low"}},
		{"no sort column", events.EventsFilter{}, []string{"mid", "high", "low"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, err := provider.GetEvents("", &tt.filter, 0, userID, uuid.Nil)
			if err != nil {
				t.Fatalf("GetEvents returned error: %v", err)
			}
			assertEventOrder(t, resp, tt.want)
		})
	}

	for _, col := range []string{"category", "action", "status", "updated_at"} {
		t.Run(col+" is a real column", func(t *testing.T) {
			if _, err := provider.GetEvents("", &events.EventsFilter{SortOn: col, Order: "asc"}, 0, userID, uuid.Nil); err != nil {
				t.Fatalf("GetEvents(sort=%s) returned error: %v", col, err)
			}
		})
	}
}
