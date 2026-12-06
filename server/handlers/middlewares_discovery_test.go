package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshery/server/machines/kubernetes"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/models/events"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// recordingEventsProvider records the events persisted through it. It answers
// with stored when set, as a persister does for an occurrence counted on, or
// the resolution of, an open condition; otherwise with the event as created.
// It correlates conditions unless uncorrelated is set.
type recordingEventsProvider struct {
	models.Provider
	persisted    []events.Event
	stored       *models.PersistedEvent
	err          error
	uncorrelated bool
}

func (p *recordingEventsProvider) CorrelatesConditions() bool { return !p.uncorrelated }

func (p *recordingEventsProvider) PersistEvent(event events.Event, _ string) (models.PersistedEvent, error) {
	p.persisted = append(p.persisted, event)
	if p.err != nil {
		return models.PersistedEvent{}, p.err
	}
	if p.stored != nil {
		return *p.stored, nil
	}
	return models.PersistedEvent{Event: &event, Disposition: models.EventCreated}, nil
}

func (p *recordingEventsProvider) PersistClientEvent(event events.Event, token string) (models.PersistedEvent, error) {
	return p.PersistEvent(event, token)
}

// persisterEventsProvider persists through a real EventsPersister.
type persisterEventsProvider struct {
	models.Provider
	persister *models.EventsPersister
}

func (p *persisterEventsProvider) PersistEvent(event events.Event, token string) (models.PersistedEvent, error) {
	return p.persister.PersistEvent(event, token)
}

func (p *persisterEventsProvider) PersistClientEvent(event events.Event, token string) (models.PersistedEvent, error) {
	return p.persister.PersistClientEvent(event, token)
}

func (p *persisterEventsProvider) CorrelatesConditions() bool {
	return p.persister.CorrelatesConditions()
}

func (p *persisterEventsProvider) GetProviderToken(*http.Request) (string, error) { return "", nil }

// An event the server emits is recorded with source meshery-server even when
// built with a bare events.NewEvent(); an event a client sends without a
// source is recorded without one.
func TestEventSourceIsTheServersOnlyForServerEvents(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	if err := db.AutoMigrate(&events.Event{}); err != nil {
		t.Fatalf("migrate events: %v", err)
	}
	provider := &persisterEventsProvider{persister: &models.EventsPersister{DB: &database.Handler{DB: db}}}
	systemID := uuid.Must(uuid.NewV4())
	h := &Handler{
		config:   &models.HandlerConfig{EventBroadcaster: models.NewBroadcaster("test")},
		log:      newTestLogger(t),
		SystemID: &systemID,
	}
	user := uuid.Must(uuid.NewV4())

	h.persistAndPublish(provider, "", user, events.NewEvent().FromOwner(user).WithCategory("connection").
		WithAction("update").WithSeverity(events.Informational).WithDescription("server event").Build())

	req := httptest.NewRequest(http.MethodPost, "/api/events", strings.NewReader(`{"actedUpon":"`+uuid.Must(uuid.NewV4()).String()+
		`","category":"design","action":"save","severity":"informational","description":"client event"}`))
	rec := httptest.NewRecorder()
	h.ClientEventHandler(rec, req, nil, &models.User{ID: user}, provider)
	if rec.Code != http.StatusCreated {
		t.Fatalf("client event: status %d; body %s", rec.Code, rec.Body.String())
	}

	var rows []events.Event
	if err := db.Find(&rows).Error; err != nil {
		t.Fatalf("read events: %v", err)
	}
	sources := map[string]*string{}
	for _, row := range rows {
		sources[row.Description] = row.Source
	}
	if len(rows) != 2 {
		t.Fatalf("got %d events, want 2", len(rows))
	}
	if s := sources["server event"]; s == nil || *s != models.EventSourceServer {
		t.Errorf("server event source = %v, want %q", s, models.EventSourceServer)
	}
	if s := sources["client event"]; s != nil {
		t.Errorf("client event source = %q, want none", *s)
	}
}

// An event constructed without the builder carries no ID; it
// is broadcast as stored, with the stored row's non-zero ID and the server's
// source, never as the zero-ID input.
func TestPersistAndPublishBroadcastsTheStoredRow(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	if err := db.AutoMigrate(&events.Event{}); err != nil {
		t.Fatalf("migrate events: %v", err)
	}
	provider := &persisterEventsProvider{persister: &models.EventsPersister{DB: &database.Handler{DB: db}}}
	broadcaster := models.NewBroadcaster("test")
	user := uuid.Must(uuid.NewV4())
	ch, unsubscribe := broadcaster.Subscribe(user)
	defer unsubscribe()

	publishers := map[string]func(*events.Event){
		"handler": func(e *events.Event) {
			h := &Handler{config: &models.HandlerConfig{EventBroadcaster: broadcaster}, log: newTestLogger(t)}
			h.persistAndPublish(provider, "", user, e)
		},
		"adapter events": func(e *events.Event) {
			persistAndPublishEvent(newTestLogger(t), provider, "", broadcaster, user, e)
		},
	}
	for name, publish := range publishers {
		sent := events.NewEvent().FromOwner(user).WithCategory("kubernetes").WithAction("register").
			WithSeverity(events.Informational).WithDescription(name).Build()
		// events.NewEvent mints an ID; an event constructed without the
		// builder carries none, which is the case under test.
		sent.ID = uuid.Nil
		publish(sent)

		got := receiveEvent(t, ch)
		if got.ID.IsNil() {
			t.Fatalf("%s: broadcast the zero ID", name)
		}
		var stored events.Event
		if err := db.Where("description = ?", name).First(&stored).Error; err != nil {
			t.Fatalf("%s: read stored event: %v", name, err)
		}
		if got.ID != stored.ID {
			t.Errorf("%s: broadcast ID %s, stored ID %s", name, got.ID, stored.ID)
		}
		if got.Source == nil || *got.Source != models.EventSourceServer {
			t.Errorf("%s: broadcast source %v, want %q", name, got.Source, models.EventSourceServer)
		}
	}
}

// receiveEvent returns the next event published on ch.
func receiveEvent(t *testing.T, ch chan interface{}) *events.Event {
	t.Helper()
	select {
	case data := <-ch:
		event, ok := data.(*events.Event)
		if !ok {
			t.Fatalf("published %T, want *events.Event", data)
		}
		return event
	case <-time.After(5 * time.Second):
		t.Fatal("no event was published")
		return nil
	}
}

// An event that resolves (or counts an occurrence on) an open condition is
// broadcast as the condition's stored event, never as the event that was
// sent, whose ID no stored row has.
func TestReportBackgroundDiscoveryPublishesStoredEvent(t *testing.T) {
	broadcaster := models.NewBroadcaster("test")
	h := &Handler{
		config: &models.HandlerConfig{EventBroadcaster: broadcaster},
		log:    newTestLogger(t),
	}
	user := uuid.Must(uuid.NewV4())
	ch, unsubscribe := broadcaster.Subscribe(user)
	defer unsubscribe()

	key := models.ConditionKey("k8s-connection", uuid.Must(uuid.NewV4()).String(), "unreachable")
	open := events.NewEvent().WithSeverity(events.Success).WithCorrelationKey(key).Build()
	open.ID = uuid.Must(uuid.NewV4())
	for _, disposition := range []models.EventDisposition{models.EventResolved, models.EventIncremented} {
		sent := events.NewEvent().WithSeverity(events.Success).Resolves(key, time.Now()).Build()
		provider := &recordingEventsProvider{stored: &models.PersistedEvent{Event: open, Disposition: disposition}}
		h.reportBackgroundDiscovery(provider, "token", user, sent, nil, nil)
		if got := receiveEvent(t, ch); got.ID != open.ID {
			t.Fatalf("%s: broadcast event %s, want the stored condition %s (sent %s)", disposition, got.ID, open.ID, sent.ID)
		}
	}
}

func TestReportBackgroundDiscoveryResolvesSharedConnection(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)
	broadcaster := h.config.EventBroadcaster
	observer := uuid.Must(uuid.NewV4())
	observerEvents, stopObserver := broadcaster.Subscribe(observer)
	defer stopObserver()
	saved, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
		Name: "shared", Kind: "kubernetes", ConnectionType: "platform", Status: connections.CONNECTED,
	})
	if err != nil {
		t.Fatalf("save connection: %v", err)
	}
	key := models.KubernetesUnreachableConditionKey(saved.ID)
	otherKey := models.ConditionKey("k8s-connection", uuid.Must(uuid.NewV4()).String(), "unreachable")

	open := func(owner uuid.UUID, key string) *events.Event {
		t.Helper()
		event := events.NewEvent().FromOwner(owner).WithCategory("connection").WithAction("update").
			WithSeverity(events.Error).WithDescription("connection unreachable").WithCorrelationKey(key).Build()
		persisted, err := provider.PersistEvent(*event, "")
		if err != nil {
			t.Fatalf("open condition: %v", err)
		}
		return persisted.Event
	}

	firstOwner, secondOwner := uuid.Must(uuid.NewV4()), uuid.Must(uuid.NewV4())
	open(firstOwner, key)
	first := open(firstOwner, key) // Keep the recorded recurrence count.
	second := open(secondOwner, key)
	unrelated := open(firstOwner, otherKey)

	firstEvents, stopFirst := broadcaster.Subscribe(firstOwner)
	defer stopFirst()
	secondEvents, stopSecond := broadcaster.Subscribe(secondOwner)
	defer stopSecond()
	recovery := events.NewEvent().FromOwner(observer).ActedUpon(saved.ID).WithCategory("connection").WithAction("update").
		WithMetadata(map[string]interface{}{"currentStatus": machines.CONNECTED}).
		WithSeverity(events.Informational).WithDescription("connection discovery completed").Build()
	h.reportBackgroundDiscovery(provider, "", observer, recovery, nil, saved)

	for _, owner := range []struct {
		before *events.Event
		stream chan interface{}
	}{
		{first, firstEvents},
		{second, secondEvents},
	} {
		got := receiveEvent(t, owner.stream)
		if got.ID != owner.before.ID || got.Owner == nil || *got.Owner != *owner.before.Owner ||
			got.ResolvedAt == nil || !got.ResolvedAt.Equal(recovery.CreatedAt) ||
			got.OccurrenceCount == nil || *got.OccurrenceCount != *owner.before.OccurrenceCount ||
			got.Severity != events.Success || got.Description != "kubernetes connection is reachable again" {
			t.Errorf("published event %+v does not match the resolved condition %+v", got, owner.before)
		}
		var stored events.Event
		if err := provider.EventsPersister.DB.Where("id = ?", owner.before.ID).Take(&stored).Error; err != nil {
			t.Fatalf("read condition: %v", err)
		}
		if stored.ResolvedAt == nil {
			t.Errorf("condition %s remains open", stored.ID)
		}
	}

	h.reportBackgroundDiscovery(provider, "", observer, recovery, nil, saved)
	for _, stream := range []chan interface{}{firstEvents, secondEvents, observerEvents} {
		select {
		case unexpected := <-stream:
			t.Errorf("unexpected notification: %+v", unexpected)
		default:
		}
	}
	var rows []events.Event
	if err := provider.EventsPersister.DB.Find(&rows).Error; err != nil {
		t.Fatalf("read events: %v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("got %d event rows, want 3 original rows", len(rows))
	}
	for _, row := range rows {
		if row.ID == unrelated.ID && row.ResolvedAt != nil {
			t.Errorf("unrelated condition %s was resolved", row.ID)
		}
	}
}

func TestReportDiscoveryOutcomeDropsSupersededReconnect(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)
	observer := uuid.Must(uuid.NewV4())
	owner := uuid.Must(uuid.NewV4())
	conn, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
		Name: "shared", Kind: "kubernetes", ConnectionType: "platform", Status: connections.CONNECTED,
	})
	if err != nil {
		t.Fatalf("save connection: %v", err)
	}
	key := models.KubernetesUnreachableConditionKey(conn.ID)
	opened, err := provider.PersistEvent(*events.NewEvent().FromOwner(owner).WithCategory("connection").
		WithAction("update").WithSeverity(events.Error).WithCorrelationKey(key).Build(), "")
	if err != nil {
		t.Fatalf("open condition: %v", err)
	}
	stream, stop := h.config.EventBroadcaster.Subscribe(owner)
	defer stop()

	recovery := events.NewEvent().ActedUpon(conn.ID).FromOwner(observer).WithCategory("connection").WithAction("update").
		WithMetadata(map[string]interface{}{"currentStatus": string(machines.CONNECTED)}).
		WithSeverity(events.Informational).Build()
	if _, err := provider.ConnectionPersister.UpdateConnectionStatusByID(conn.ID, connections.DISCONNECTED); err != nil {
		t.Fatalf("disconnect: %v", err)
	}
	h.reportDiscoveryOutcome(provider, "", observer, recovery, nil, conn, true)
	select {
	case got := <-stream:
		t.Fatalf("stale reconnect published %+v", got)
	default:
	}
	var stored events.Event
	if err := provider.EventsPersister.DB.Where("id = ?", opened.Event.ID).Take(&stored).Error; err != nil || stored.ResolvedAt != nil {
		t.Fatalf("condition after disconnect = %+v, error = %v, want open", stored, err)
	}
	current, err := provider.ConnectionPersister.UpdateConnectionStatusByID(conn.ID, connections.CONNECTED)
	if err != nil {
		t.Fatalf("reconnect: %v", err)
	}
	h.reportDiscoveryOutcome(provider, "", observer, recovery, nil, conn, true)
	select {
	case got := <-stream:
		t.Fatalf("superseded reconnect published %+v after status cycled", got)
	default:
	}
	h.reportDiscoveryOutcome(provider, "", observer, recovery, nil, current, true)
	if got := receiveEvent(t, stream); got.ID != opened.Event.ID || got.ResolvedAt == nil {
		t.Fatalf("current reconnect published %+v, want the resolved condition", got)
	}
}

func healthyDiscoveryStates(probe machines.Action) machines.States {
	return machines.States{
		machines.InitialState: {Events: machines.Events{machines.Discovery: machines.DISCOVERED}},
		machines.DISCOVERED:   {Events: machines.Events{machines.Register: machines.REGISTERED}, Action: probe},
		machines.REGISTERED:   {Events: machines.Events{machines.Connect: machines.CONNECTED}, Action: &nextEventAction{next: machines.Connect}},
		machines.CONNECTED:    {Action: &nextEventAction{next: machines.NoOp}},
	}
}

func TestManualRediscoveryRetriesUnresolvedCondition(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)
	owner := uuid.Must(uuid.NewV4())
	conn, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
		Name: "shared", Kind: "kubernetes", ConnectionType: "platform", Status: connections.DISCOVERED,
	})
	if err != nil {
		t.Fatal(err)
	}
	k8sContext := models.K8sContext{ID: conn.ID.String(), ConnectionID: conn.ID.String(), Name: conn.Name}
	if _, err := provider.MesheryK8sContextPersister.SaveMesheryK8sContext(k8sContext); err != nil {
		t.Fatal(err)
	}
	key := models.KubernetesUnreachableConditionKey(conn.ID)
	opened, err := provider.PersistEvent(*events.NewEvent().FromOwner(owner).WithCategory("connection").
		WithAction("update").WithSeverity(events.Error).WithCorrelationKey(key).Build(), "")
	if err != nil {
		t.Fatal(err)
	}
	probe := &resolvingProbeAction{probed: make(chan struct{}, 1)}
	h.ConnectionToStateMachineInstanceTracker.Add(conn.ID, &machines.StateMachine{
		ID: conn.ID, Name: "kubernetes", CurrentState: machines.CONNECTED, ConnectionCreatedAt: &conn.CreatedAt,
		Log: h.log, Provider: provider, Context: &kubernetes.MachineCtx{K8sContext: k8sContext},
		ConditionComponent: models.KubernetesConnectionConditionComponent,
		States:             healthyDiscoveryStates(probe),
	})
	stream, stop := h.config.EventBroadcaster.Subscribe(owner)
	defer stop()
	if rec := putConnectionBody(h, provider, conn.ID.String(), `{"status":"discovered"}`); rec.Code != http.StatusOK {
		t.Fatalf("rediscovery returned %d. body: %s", rec.Code, rec.Body.String())
	}
	if got := receiveEvent(t, stream); got.ID != opened.Event.ID || got.ResolvedAt == nil || len(probe.probed) != 1 {
		t.Fatalf("rediscovery published %+v after %d probes", got, len(probe.probed))
	}
}

func TestManualDiscoveryKeepsCompletionWithoutOpenCondition(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)
	owner := uuid.Must(uuid.NewV4())
	connection, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
		Name: "healthy", Kind: "kubernetes", Status: connections.CONNECTED,
	})
	if err != nil {
		t.Fatal(err)
	}
	stream, stop := h.config.EventBroadcaster.Subscribe(owner)
	defer stop()
	completed := events.NewEvent().FromOwner(owner).ActedUpon(connection.ID).WithCategory("connection").
		WithAction("update").WithSeverity(events.Informational).WithDescription("Discovery completed").
		WithMetadata(map[string]interface{}{"currentStatus": machines.CONNECTED}).Build()
	h.reportDiscoveryOutcome(provider, "", owner, completed, nil, connection, true)
	if got := receiveEvent(t, stream); got.ID != completed.ID || got.ResolvedAt != nil || got.Description != completed.Description {
		t.Fatalf("manual discovery published %+v, want its ordinary completion event", got)
	}
	superseded := *completed
	superseded.ID = uuid.Must(uuid.NewV4())
	if _, err := provider.ConnectionPersister.UpdateConnectionStatusByID(connection.ID, connections.DISCONNECTED); err != nil {
		t.Fatal(err)
	}
	h.reportDiscoveryOutcome(provider, "", owner, &superseded, nil, connection, true)
	current, err := provider.ConnectionPersister.UpdateConnectionStatusByID(connection.ID, connections.CONNECTED)
	if err != nil {
		t.Fatal(err)
	}
	h.reportDiscoveryOutcome(provider, "", owner, &superseded, nil, connection, true)
	if err := provider.EventsPersister.DB.Callback().Query().Before("gorm:query").Register("test:fail_open_lookup", func(tx *gorm.DB) {
		if tx.Statement.Table == "events" {
			_ = tx.AddError(errors.New("open condition lookup failed"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	h.reportDiscoveryOutcome(provider, "", owner, &superseded, nil, current, true)
	if err := provider.EventsPersister.DB.Callback().Query().Remove("test:fail_open_lookup"); err != nil {
		t.Fatal(err)
	}
	select {
	case unexpected := <-stream:
		t.Fatalf("rejected Discovery published %+v", unexpected)
	default:
	}
	var stored int64
	if err := provider.EventsPersister.DB.Model(&events.Event{}).Count(&stored).Error; err != nil || stored != 1 {
		t.Fatalf("after rejected completions found %d events, error %v, want only the original completion", stored, err)
	}
}

func TestManualDiscoveryKeepsCompletionAlongsideNewerCondition(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)
	observer, owner := uuid.Must(uuid.NewV4()), uuid.Must(uuid.NewV4())
	connection, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
		Kind: "kubernetes", Status: connections.CONNECTED,
	})
	if err != nil {
		t.Fatal(err)
	}
	completed := events.NewEvent().FromOwner(observer).ActedUpon(connection.ID).
		WithCategory("connection").WithAction("update").WithSeverity(events.Informational).
		WithDescription("Discovery completed").
		WithMetadata(map[string]interface{}{"currentStatus": machines.CONNECTED}).Build()
	later := completed.CreatedAt.Add(time.Minute)
	failure := events.NewEvent().FromOwner(owner).ActedUpon(connection.ID).
		WithCategory("connection").WithAction("update").WithSeverity(events.Error).
		WithCorrelationKey(models.KubernetesUnreachableConditionKey(connection.ID)).Build()
	failure.LastSeenAt = &later
	persisted, err := provider.PersistEvent(*failure, "")
	if err != nil {
		t.Fatal(err)
	}
	stream, stop := h.config.EventBroadcaster.Subscribe(observer)
	defer stop()
	h.reportDiscoveryOutcome(provider, "", observer, completed, nil, connection, true)
	if got := receiveEvent(t, stream); got.ID != completed.ID || got.ResolvedAt != nil {
		t.Fatalf("manual discovery published %+v, want ordinary completion %s", got, completed.ID)
	}
	var stored events.Event
	if err := provider.EventsPersister.DB.Take(&stored, "id = ?", persisted.Event.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.ResolvedAt != nil || stored.LastSeenAt == nil || !stored.LastSeenAt.Equal(later) {
		t.Fatalf("manual discovery changed a newer condition: %+v", stored)
	}
}

func TestManualDiscoveryCompletionFollowsInitiatingOwner(t *testing.T) {
	for _, initiatorHasCondition := range []bool{false, true} {
		name := "ordinary completion"
		if initiatorHasCondition {
			name = "own resolution"
		}
		t.Run(name, func(t *testing.T) {
			h, provider := newDeleteConnectionFixture(t)
			initiator, other := uuid.Must(uuid.NewV4()), uuid.Must(uuid.NewV4())
			connection, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
				Kind: "kubernetes", Status: connections.CONNECTED,
			})
			if err != nil {
				t.Fatal(err)
			}
			open := func(owner uuid.UUID) uuid.UUID {
				t.Helper()
				failure := events.NewEvent().FromOwner(owner).ActedUpon(connection.ID).
					WithCategory("connection").WithAction("update").WithSeverity(events.Error).
					WithCorrelationKey(models.KubernetesUnreachableConditionKey(connection.ID)).Build()
				stored, err := provider.PersistEvent(*failure, "")
				if err != nil {
					t.Fatal(err)
				}
				return stored.Event.ID
			}
			otherConditionID := open(other)
			var ownConditionID uuid.UUID
			if initiatorHasCondition {
				ownConditionID = open(initiator)
			}
			completed := events.NewEvent().FromOwner(initiator).ActedUpon(connection.ID).
				WithCategory("connection").WithAction("update").WithSeverity(events.Informational).
				WithDescription("Discovery completed").Build()
			initiatorEvents, stopInitiator := h.config.EventBroadcaster.Subscribe(initiator)
			defer stopInitiator()
			otherEvents, stopOther := h.config.EventBroadcaster.Subscribe(other)
			defer stopOther()
			h.reportDiscoveryOutcome(provider, "", initiator, completed, nil, connection, true)
			if got := receiveEvent(t, otherEvents); got.ID != otherConditionID || got.ResolvedAt == nil || got.Owner == nil || *got.Owner != other {
				t.Fatalf("other owner received %+v, want resolution %s", got, otherConditionID)
			}
			wantID := completed.ID
			if initiatorHasCondition {
				wantID = ownConditionID
			}
			if got := receiveEvent(t, initiatorEvents); got.ID != wantID || (got.ResolvedAt != nil) != initiatorHasCondition || got.Owner == nil || *got.Owner != initiator {
				t.Fatalf("initiator received %+v, want event %s", got, wantID)
			}
			var stored int64
			if err := provider.EventsPersister.DB.Model(&events.Event{}).Where("acted_upon = ?", connection.ID).Count(&stored).Error; err != nil || stored != 2 {
				t.Fatalf("found %d events, error %v, want one event for each owner", stored, err)
			}
		})
	}
}

func TestDiscoveryFailureOnlyRecordsForCurrentOutage(t *testing.T) {
	for _, state := range []string{"current", "recovered", "new outage", "soft deleted", "hard deleted", "replaced"} {
		t.Run(state, func(t *testing.T) {
			h, provider := newDeleteConnectionFixture(t)
			owner := uuid.Must(uuid.NewV4())
			observer := uuid.Must(uuid.NewV4())
			conn, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
				Kind: "kubernetes", Status: connections.NOTFOUND, CreatedAt: time.Now().Add(-time.Minute),
			})
			if err != nil {
				t.Fatal(err)
			}
			switch state {
			case "recovered", "new outage":
				_, err = provider.ConnectionPersister.UpdateConnectionStatusByID(conn.ID, connections.CONNECTED)
				if err == nil && state == "new outage" {
					_, err = provider.ConnectionPersister.UpdateConnectionStatusByID(conn.ID, connections.NOTFOUND)
				}
			case "soft deleted":
				deletion := events.NewEvent().ActedUpon(conn.ID).FromOwner(observer).WithCategory("connection").WithAction("delete").Build()
				_, _, _, _, err = provider.RetireConnection(*deletion, conn.CreatedAt, &connections.ConnectionPayload{}, nil)
			case "hard deleted", "replaced":
				deletion := events.NewEvent().ActedUpon(conn.ID).FromOwner(observer).WithCategory("connection").WithAction("delete").Build()
				_, _, _, _, err = provider.RetireConnection(*deletion, conn.CreatedAt, nil, nil)
				if err == nil && state == "replaced" {
					_, err = provider.ConnectionPersister.SaveConnection(&connections.Connection{
						ID: conn.ID, Kind: "kubernetes", Status: connections.NOTFOUND,
					})
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			key := models.KubernetesUnreachableConditionKey(conn.ID)
			newFailure := func() *events.Event {
				return events.NewEvent().FromOwner(owner).ActedUpon(conn.ID).WithCategory("connection").
					WithAction("update").WithSeverity(events.Error).WithCorrelationKey(key).Build()
			}
			stream, stop := h.config.EventBroadcaster.Subscribe(owner)
			defer stop()
			first := newFailure()
			h.reportBackgroundDiscovery(provider, "", owner, first, errors.New("unreachable"), conn)
			h.reportBackgroundDiscovery(provider, "", owner, newFailure(), nil, conn)

			var open []events.Event
			if err := provider.EventsPersister.DB.Where("owner = ? AND correlation_key = ? AND resolved_at IS NULL", owner, key).Find(&open).Error; err != nil {
				t.Fatal(err)
			}
			if state == "current" {
				if len(open) != 1 || open[0].ID != first.ID || open[0].OccurrenceCount == nil || *open[0].OccurrenceCount != 2 {
					t.Fatalf("active outage stored %+v, want the first failure with two occurrences", open)
				}
				if got := receiveEvent(t, stream); got.ID != first.ID {
					t.Fatalf("current outage published %+v, want the stored condition", got)
				}
			} else if len(open) != 0 {
				t.Fatalf("stale Discovery opened %+v", open)
			}
			select {
			case unexpected := <-stream:
				t.Fatalf("unexpected Discovery notification %+v", unexpected)
			default:
			}
		})
	}
}

func TestHealthyDiscoveryRetriesUnresolvedCondition(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)
	owner := uuid.Must(uuid.NewV4())
	observer := uuid.Must(uuid.NewV4())
	saved, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
		Name: "shared", Kind: "kubernetes", ConnectionType: "platform", Status: connections.CONNECTED,
	})
	if err != nil {
		t.Fatalf("save connection: %v", err)
	}
	key := models.KubernetesUnreachableConditionKey(saved.ID)
	opened, err := provider.PersistEvent(*events.NewEvent().FromOwner(owner).WithCategory("connection").
		WithAction("update").WithSeverity(events.Error).WithCorrelationKey(key).Build(), "")
	if err != nil {
		t.Fatalf("open condition: %v", err)
	}
	stream, stop := h.config.EventBroadcaster.Subscribe(owner)
	defer stop()
	healthy := events.NewEvent().FromOwner(observer).ActedUpon(saved.ID).WithCategory("connection").
		WithAction("update").WithSeverity(events.Informational).
		WithMetadata(map[string]interface{}{"currentStatus": machines.CONNECTED}).Build()
	h.reportBackgroundDiscovery(provider, "", observer, healthy, nil, saved)
	got := receiveEvent(t, stream)
	if got.ID != opened.Event.ID || got.ResolvedAt == nil {
		t.Fatalf("healthy discovery published %+v", got)
	}
	h.reportBackgroundDiscovery(provider, "", observer, healthy, nil, saved)
	select {
	case duplicate := <-stream:
		t.Errorf("repeated recovery published %+v", duplicate)
	default:
	}
}

// A discovery recovery that finds no open condition is not recorded. Repeating
// it stays a no-op, unlike a connection deletion, which still persists its
// success event.
func TestReportBackgroundDiscoveryRecoveryWithoutOpenConditionIsANoOp(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)
	observer := uuid.Must(uuid.NewV4())
	stream, stop := h.config.EventBroadcaster.Subscribe(observer)
	defer stop()
	saved, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
		Name: "healthy", Kind: "kubernetes", ConnectionType: "platform", Status: connections.CONNECTED,
	})
	if err != nil {
		t.Fatalf("save connection: %v", err)
	}
	recovery := events.NewEvent().FromOwner(observer).ActedUpon(saved.ID).WithCategory("connection").WithAction("update").
		WithMetadata(map[string]interface{}{"currentStatus": machines.CONNECTED}).
		WithSeverity(events.Informational).WithDescription("connection discovery completed").Build()

	throttle := h.notFoundProbeThrottleOrDefault()
	if !throttle.allowProbe(saved.ID) || throttle.allowProbe(saved.ID) {
		t.Fatal("expected a live NOTFOUND throttle entry")
	}
	h.reportBackgroundDiscovery(provider, "", observer, recovery, nil, saved)
	if !throttle.allowProbe(saved.ID) {
		t.Fatal("verified local recovery left the next outage throttled")
	}
	h.reportBackgroundDiscovery(provider, "", observer, recovery, nil, saved)

	select {
	case unexpected := <-stream:
		t.Fatalf("unexpected notification: %+v", unexpected)
	default:
	}
	var rows []events.Event
	if err := provider.EventsPersister.DB.Find(&rows).Error; err != nil {
		t.Fatalf("read events: %v", err)
	}
	if len(rows) != 0 {
		t.Fatalf("got %d event rows, want none", len(rows))
	}
}

// A background Discovery reports its failure and the resolution of the
// connection's unreachable condition, and nothing for a routine success.
func TestReportBackgroundDiscovery(t *testing.T) {
	h := &Handler{
		config: &models.HandlerConfig{EventBroadcaster: models.NewBroadcaster("test")},
		log:    newTestLogger(t),
	}
	user := uuid.Must(uuid.NewV4())
	key := models.ConditionKey("k8s-connection", uuid.Must(uuid.NewV4()).String(), "unreachable")

	routine := events.NewEvent().WithSeverity(events.Informational).WithDescription("kubernetes connection changed to connected").Build()
	failure := events.NewEvent().WithSeverity(events.Error).WithCorrelationKey(key).Build()
	resolution := events.NewEvent().WithSeverity(events.Success).Resolves(key, time.Now()).Build()

	cases := []struct {
		name        string
		event       *events.Event
		err         error
		wantPersist bool
	}{
		{"routine success", routine, nil, false},
		{"suppressed", nil, nil, false},
		{"recurrence", events.NewEvent().WithSeverity(events.Error).WithCorrelationKey(key).Build(), nil, true},
		{"failure", failure, errors.New("unreachable"), true},
		{"resolution", resolution, nil, true},
	}
	for _, c := range cases {
		provider := &recordingEventsProvider{}
		h.reportBackgroundDiscovery(provider, "token", user, c.event, c.err, nil)
		if got := len(provider.persisted) == 1; got != c.wantPersist {
			t.Errorf("%s: persisted %d events, want persisted=%v", c.name, len(provider.persisted), c.wantPersist)
		}
	}
}

// tokenEventsProvider is a recordingEventsProvider that also hands out a token.
type tokenEventsProvider struct{ recordingEventsProvider }

func (p *tokenEventsProvider) GetProviderToken(*http.Request) (string, error) { return "token", nil }

func postClientEvent(t *testing.T, h *Handler, provider models.Provider, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/events", strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.ClientEventHandler(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, provider)
	return rec
}

// POST /api/events records the schemas EventPayload's correlation, provenance
// and trace fields, so a client's condition correlates like the server's own.
func TestClientEventHandlerForwardsContractFields(t *testing.T) {
	systemID := uuid.Must(uuid.NewV4())
	h := &Handler{
		config:   &models.HandlerConfig{EventBroadcaster: models.NewBroadcaster("test")},
		log:      newTestLogger(t),
		SystemID: &systemID,
	}
	actedUpon := uuid.Must(uuid.NewV4()).String()

	provider := &tokenEventsProvider{}
	rec := postClientEvent(t, h, provider, `{"actedUpon":"`+actedUpon+`","category":"connection","action":"update","severity":"error",
		"description":"cluster unreachable","correlationKey":"meshery-ui/k8s-connection/abc/unreachable","occurrenceCount":2,
		"source":"meshery-ui","traceId":"4bf92f3577b34da6a3ce929d0e0e4736","parentId":"00f067aa0ba902b7","idempotencyKey":"ui/retry-1"}`)
	if rec.Code != http.StatusCreated || len(provider.persisted) != 1 {
		t.Fatalf("status %d, %d persisted; body %s", rec.Code, len(provider.persisted), rec.Body.String())
	}
	got := provider.persisted[0]
	if got.CorrelationKey == nil || *got.CorrelationKey != "meshery-ui/k8s-connection/abc/unreachable" ||
		got.OccurrenceCount == nil || *got.OccurrenceCount != 2 ||
		got.Source == nil || *got.Source != "meshery-ui" ||
		got.TraceID == nil || *got.TraceID != "4bf92f3577b34da6a3ce929d0e0e4736" || got.ParentID == nil ||
		got.IdempotencyKey == nil || *got.IdempotencyKey != "ui/retry-1" {
		t.Fatalf("contract fields were not forwarded: %+v", got)
	}

	// A client that names no source is recorded without one.
	provider = &tokenEventsProvider{}
	rec = postClientEvent(t, h, provider, `{"actedUpon":"`+actedUpon+`","category":"design","action":"save","severity":"informational"}`)
	if rec.Code != http.StatusCreated || provider.persisted[0].Source != nil {
		t.Fatalf("status %d, source %v; want none", rec.Code, provider.persisted[0].Source)
	}

	// A field that breaks the contract is refused before anything is recorded.
	provider = &tokenEventsProvider{}
	rec = postClientEvent(t, h, provider, `{"actedUpon":"`+actedUpon+`","category":"connection","action":"update","severity":"error","traceId":"not-hex"}`)
	if rec.Code != http.StatusBadRequest || len(provider.persisted) != 0 {
		t.Fatalf("invalid traceId: status %d, %d persisted; want 400 and none", rec.Code, len(provider.persisted))
	}
}

// POST /api/events answers, and broadcasts, the event as stored: an occurrence
// a client reports on an open condition comes back as that condition's event,
// with the disposition the persister reported.
func TestClientEventHandlerAnswersStoredEvent(t *testing.T) {
	systemID := uuid.Must(uuid.NewV4())
	broadcaster := models.NewBroadcaster("test")
	h := &Handler{
		config:   &models.HandlerConfig{EventBroadcaster: broadcaster},
		log:      newTestLogger(t),
		SystemID: &systemID,
	}
	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	ch, unsubscribe := broadcaster.Subscribe(user.ID)
	defer unsubscribe()

	open := events.NewEvent().WithSeverity(events.Error).WithCorrelationKey("meshery-ui/k8s-connection/abc/unreachable").WithOccurrenceCount(3).Build()
	open.ID = uuid.Must(uuid.NewV4())
	provider := &tokenEventsProvider{recordingEventsProvider{stored: &models.PersistedEvent{Event: open, Disposition: models.EventIncremented}}}
	req := httptest.NewRequest(http.MethodPost, "/api/events", strings.NewReader(`{"actedUpon":"`+uuid.Must(uuid.NewV4()).String()+
		`","category":"connection","action":"update","severity":"error","correlationKey":"meshery-ui/k8s-connection/abc/unreachable","source":"meshery-ui"}`))
	rec := httptest.NewRecorder()
	h.ClientEventHandler(rec, req, nil, user, provider)

	// An occurrence counted on an open condition recorded nothing new.
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, want 200; body %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get(models.EventDispositionHeader); got != string(models.EventIncremented) {
		t.Errorf("%s = %q, want %q", models.EventDispositionHeader, got, models.EventIncremented)
	}
	var answered events.Event
	if err := json.Unmarshal(rec.Body.Bytes(), &answered); err != nil {
		t.Fatalf("response is not an event: %v", err)
	}
	if answered.ID != open.ID || answered.OccurrenceCount == nil || *answered.OccurrenceCount != 3 {
		t.Errorf("answered event %s (count %v), want the stored condition %s", answered.ID, answered.OccurrenceCount, open.ID)
	}
	if got := receiveEvent(t, ch); got.ID != open.ID {
		t.Errorf("broadcast event %s, want the stored condition %s", got.ID, open.ID)
	}
}

// POST /api/events answers 201 only when the create recorded a new event, and
// 200 when it recorded nothing new, as the createEvent contract requires. An
// answer that names no stored event is sent with no body and broadcasts
// nothing.
func TestClientEventHandlerStatusFollowsTheDisposition(t *testing.T) {
	systemID := uuid.Must(uuid.NewV4())
	h := &Handler{
		config:   &models.HandlerConfig{EventBroadcaster: models.NewBroadcaster("test")},
		log:      newTestLogger(t),
		SystemID: &systemID,
	}
	body := `{"actedUpon":"` + uuid.Must(uuid.NewV4()).String() + `","category":"connection","action":"update","severity":"error"}`
	stored := events.NewEvent().WithSeverity(events.Error).Build()
	for _, c := range []struct {
		disposition models.EventDisposition
		event       *events.Event
		want        int
	}{
		{models.EventCreated, stored, http.StatusCreated},
		{"", stored, http.StatusCreated},
		{models.EventIncremented, stored, http.StatusOK},
		{models.EventResolved, stored, http.StatusOK},
		{models.EventReplayed, stored, http.StatusOK},
		{models.EventIncremented, nil, http.StatusOK},
	} {
		provider := &tokenEventsProvider{recordingEventsProvider{stored: &models.PersistedEvent{Event: c.event, Disposition: c.disposition}}}
		rec := postClientEvent(t, h, provider, body)
		if rec.Code != c.want {
			t.Errorf("%q: status %d, want %d", c.disposition, rec.Code, c.want)
		}
		if c.event == nil && rec.Body.Len() != 0 {
			t.Errorf("%q with no stored event: body %q, want none", c.disposition, rec.Body.String())
		}
	}
}

// persistAndPublishEvent reports nothing for a nil event (a suppressed
// Discovery failure), broadcasts nothing when the stored event is unknown, and
// suppresses broadcast when persistence fails to avoid ghost notifications.
func TestPersistAndPublishEventEdgeCases(t *testing.T) {
	broadcaster := models.NewBroadcaster("test")
	user := uuid.Must(uuid.NewV4())
	ch, unsubscribe := broadcaster.Subscribe(user)
	defer unsubscribe()
	log := newTestLogger(t)

	provider := &recordingEventsProvider{}
	persistAndPublishEvent(log, provider, "", broadcaster, user, nil)
	if len(provider.persisted) != 0 {
		t.Fatalf("persisted %d events for a nil event", len(provider.persisted))
	}

	provider = &recordingEventsProvider{stored: &models.PersistedEvent{Disposition: models.EventIncremented}}
	persistAndPublishEvent(log, provider, "", broadcaster, user, events.NewEvent().WithSeverity(events.Error).Build())
	select {
	case got := <-ch:
		t.Fatalf("broadcast %v for an occurrence whose stored event is unknown", got)
	case <-time.After(100 * time.Millisecond):
	}

	provider = &recordingEventsProvider{err: errors.New("database is down")}
	sent := events.NewEvent().WithSeverity(events.Error).Build()
	sent.ID = uuid.Nil
	persistAndPublishEvent(log, provider, "", broadcaster, user, sent)
	select {
	case got := <-ch:
		t.Fatalf("unexpected broadcast %v when persistence failed", got)
	case <-time.After(100 * time.Millisecond):
	}
}

// A Recurrence is counted on its open condition without notifying anyone.
func TestReportBackgroundDiscoveryCountsARecurrenceSilently(t *testing.T) {
	broadcaster := models.NewBroadcaster("test")
	h := &Handler{config: &models.HandlerConfig{EventBroadcaster: broadcaster}, log: newTestLogger(t)}
	user := uuid.Must(uuid.NewV4())
	ch, unsubscribe := broadcaster.Subscribe(user)
	defer unsubscribe()

	key := models.ConditionKey("k8s-connection", uuid.Must(uuid.NewV4()).String(), "unreachable")
	provider := &recordingEventsProvider{}
	h.reportBackgroundDiscovery(provider, "token", user, events.NewEvent().WithSeverity(events.Error).WithCorrelationKey(key).Build(), nil, nil)
	if len(provider.persisted) != 1 {
		t.Fatalf("persisted %d events, want the recurrence counted", len(provider.persisted))
	}
	select {
	case got := <-ch:
		t.Fatalf("broadcast %v for a recurrence", got)
	case <-time.After(100 * time.Millisecond):
	}
}

// A provider not known to correlate conditions is sent no Recurrence, which it
// would record as a new event, but is still sent a condition's first
// occurrence and its resolution.
func TestReportMachineOutcomeSendsRecurrencesOnlyToACorrelatingProvider(t *testing.T) {
	key := models.ConditionKey("k8s-connection", uuid.Must(uuid.NewV4()).String(), "unreachable")
	user := uuid.Must(uuid.NewV4())
	resolvedAt := time.Now()
	resolution := events.NewEvent().WithSeverity(events.Informational).WithCorrelationKey(key).WithResolvedAt(resolvedAt).Build()
	firstOccurrence := events.NewEvent().WithSeverity(events.Error).WithCorrelationKey(key).Build()
	recurrence := events.NewEvent().WithSeverity(events.Error).WithCorrelationKey(key).Build()

	for _, tc := range []struct {
		name         string
		uncorrelated bool
		want         []*events.Event
	}{
		{name: "correlating", want: []*events.Event{firstOccurrence, recurrence, resolution}},
		{name: "not correlating", uncorrelated: true, want: []*events.Event{firstOccurrence, resolution}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &Handler{config: &models.HandlerConfig{EventBroadcaster: models.NewBroadcaster("test")}, log: newTestLogger(t)}
			provider := &recordingEventsProvider{uncorrelated: tc.uncorrelated}
			h.reportMachineOutcome(provider, "token", user, firstOccurrence, errors.New("cluster unreachable"))
			h.reportMachineOutcome(provider, "token", user, recurrence, nil)
			h.reportMachineOutcome(provider, "token", user, resolution, nil)

			if len(provider.persisted) != len(tc.want) {
				t.Fatalf("persisted %d events, want %d", len(provider.persisted), len(tc.want))
			}
			for i, want := range tc.want {
				if provider.persisted[i].ID != want.ID {
					t.Errorf("persisted[%d] = %s, want %s", i, provider.persisted[i].ID, want.ID)
				}
			}
		})
	}
}
