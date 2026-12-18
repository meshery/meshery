package models

import (
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshkit/models/events"
)

func TestGetEventsPopulatesReadCountAndPage(t *testing.T) {
	db := newMigratedDB(t)
	provider := &DefaultLocalProvider{EventsPersister: &EventsPersister{DB: db}}
	userID, sysID, otherUserID := mustUUID(t), mustUUID(t), mustUUID(t)
	userOwner := uuid.UUID(userID)
	sysOwner := uuid.UUID(sysID)
	otherOwner := uuid.UUID(otherUserID)

	testEvents := []events.Event{
		{ID: uuid.Must(uuid.NewV4()), Owner: &userOwner, Status: events.Read},
		{ID: uuid.Must(uuid.NewV4()), Owner: &userOwner, Status: events.Read},
		{ID: uuid.Must(uuid.NewV4()), Owner: &userOwner, Status: events.Unread},
		{ID: uuid.Must(uuid.NewV4()), Owner: &sysOwner, Status: events.Read},
		{ID: uuid.Must(uuid.NewV4()), Owner: &otherOwner, Status: events.Read},
	}
	if err := db.Create(&testEvents).Error; err != nil {
		t.Fatalf("seed events: %v", err)
	}

	resp, err := provider.GetEvents("", &events.EventsFilter{Limit: 10}, 2, userID, sysID)
	if err != nil {
		t.Fatalf("GetEvents: %v", err)
	}
	if resp.ReadCount != 3 {
		t.Errorf("ReadCount = %d, want 3", resp.ReadCount)
	}
	if resp.Page != 2 {
		t.Errorf("Page = %d, want 2", resp.Page)
	}
	if resp.TotalCount != 4 {
		t.Errorf("TotalCount = %d, want 4", resp.TotalCount)
	}
}
