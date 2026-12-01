package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	isql "github.com/meshery/meshery/server/internal/sql"
	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshery/server/machines/helpers"
	"github.com/meshery/meshery/server/machines/kubernetes"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/events"
)

// newDeleteConnectionFixture wires the handler the way the router does, over an
// in-memory database. It deliberately goes through DefaultLocalProvider rather
// than a stub: the behaviour under test is what the handler makes of a
// provider's error, and the local provider is the one whose "not found" the
// remote provider was taught to match.
func newDeleteConnectionFixture(t *testing.T) (*Handler, *models.DefaultLocalProvider) {
	t.Helper()

	// A file, not ":memory:": every pooled sqlite connection to ":memory:"
	// opens its own empty database, so a query racing a background Discovery
	// would find no tables.
	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: filepath.Join(t.TempDir(), "meshery.db")})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.DBClose() })
	if err := db.AutoMigrate(connections.Connection{}, events.Event{}, models.K8sContext{}); err != nil {
		t.Fatalf("migrate tables: %v", err)
	}

	systemID := uuid.Must(uuid.NewV4())
	h := &Handler{
		config:                                  &models.HandlerConfig{EventBroadcaster: &models.Broadcast{}},
		log:                                     newTestLogger(t),
		SystemID:                                &systemID,
		ConnectionToStateMachineInstanceTracker: &machines.ConnectionToStateMachineInstanceTracker{ConnectToInstanceMap: map[uuid.UUID]*machines.StateMachine{}},
	}
	provider := &models.DefaultLocalProvider{
		ConnectionPersister:        &models.ConnectionPersister{DB: &db},
		EventsPersister:            &models.EventsPersister{DB: &db},
		MesheryK8sContextPersister: &models.MesheryK8sContextPersister{DB: &db},
		GenericPersister:           &db,
	}
	return h, provider
}

// lookupFailingProvider simulates a transient connection lookup failure
// while preserving the underlying provider's normal delete behavior.
type lookupFailingProvider struct {
	models.Provider
}

func (p *lookupFailingProvider) GetConnectionByID(
	token string,
	connectionID uuid.UUID,
) (*connections.Connection, int, error) {
	return nil, http.StatusInternalServerError, errors.New("simulated temporary lookup failure")
}

func deleteConnection(t *testing.T, h *Handler, provider models.Provider, connectionID uuid.UUID) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(http.MethodDelete, "/api/integrations/connections/"+connectionID.String(), nil)
	req = mux.SetURLVars(req, map[string]string{"connectionId": connectionID.String()})
	rec := httptest.NewRecorder()

	h.DeleteConnection(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, provider)
	return rec
}

func deleteConnectionWithRawID(t *testing.T, h *Handler, provider models.Provider, rawID string, user *models.User) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(http.MethodDelete, "/api/integrations/connections/"+rawID, nil)
	req = mux.SetURLVars(req, map[string]string{"connectionId": rawID})
	rec := httptest.NewRecorder()

	h.DeleteConnection(rec, req, nil, user, provider)
	return rec
}

func TestDeleteConnection_InvalidUUID_ReturnsBadRequest(t *testing.T) {
	h := &Handler{
		config: &models.HandlerConfig{},
		log:    newTestLogger(t),
	}

	rec := deleteConnectionWithRawID(t, h, nil, "not-a-valid-uuid", &models.User{ID: uuid.Must(uuid.NewV4())})

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d. body: %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), models.ErrInvalidUUIDValueCode) {
		t.Errorf("expected error body to contain %s, got: %s", models.ErrInvalidUUIDValueCode, rec.Body.String())
	}
}

func TestDeleteConnection_NilUUID_ReturnsBadRequest(t *testing.T) {
	h := &Handler{
		config: &models.HandlerConfig{},
		log:    newTestLogger(t),
	}

	rec := deleteConnectionWithRawID(t, h, nil, uuid.Nil.String(), &models.User{ID: uuid.Must(uuid.NewV4())})

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d. body: %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), models.ErrInvalidUUIDValueCode) {
		t.Errorf("expected error body to contain %s, got: %s", models.ErrInvalidUUIDValueCode, rec.Body.String())
	}
}

type nilGuardTestProvider struct {
	models.Provider
}

func (p *nilGuardTestProvider) GetProviderToken(_ *http.Request) (string, error) {
	return "test-token", nil
}

func (p *nilGuardTestProvider) GetConnectionByID(_ string, _ uuid.UUID) (*connections.Connection, int, error) {
	return nil, http.StatusNotFound, models.ErrResultNotFound(errors.New("not found"))
}

func (p *nilGuardTestProvider) DeleteConnection(_ *http.Request, _ uuid.UUID) (*connections.Connection, error) {
	return nil, models.ErrResultNotFound(errors.New("not found"))
}

func TestDeleteConnection_NilProvider_ReturnsErrorWithoutPanic(t *testing.T) {
	h := &Handler{
		config: &models.HandlerConfig{},
		log:    newTestLogger(t),
	}

	validID := uuid.Must(uuid.NewV4()).String()
	rec := deleteConnectionWithRawID(t, h, nil, validID, &models.User{ID: uuid.Must(uuid.NewV4())})

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d. body: %s", rec.Code, http.StatusInternalServerError, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), ErrNilProviderCode) {
		t.Errorf("expected error body to contain %s, got: %s", ErrNilProviderCode, rec.Body.String())
	}
}

func TestDeleteConnection_NilUser_DoesNotPanic(t *testing.T) {
	systemID := uuid.Must(uuid.NewV4())
	h := &Handler{
		config:   &models.HandlerConfig{},
		log:      newTestLogger(t),
		SystemID: &systemID,
	}

	validID := uuid.Must(uuid.NewV4()).String()
	provider := &nilGuardTestProvider{}

	rec := deleteConnectionWithRawID(t, h, provider, validID, nil)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d. body: %s", rec.Code, http.StatusNotFound, rec.Body.String())
	}
}

func TestDeleteConnection_NilSystemID_DoesNotPanic(t *testing.T) {
	h := &Handler{
		config:   &models.HandlerConfig{},
		log:      newTestLogger(t),
		SystemID: nil,
	}

	validID := uuid.Must(uuid.NewV4()).String()
	provider := &nilGuardTestProvider{}
	user := &models.User{ID: uuid.Must(uuid.NewV4())}

	rec := deleteConnectionWithRawID(t, h, provider, validID, user)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d. body: %s", rec.Code, http.StatusNotFound, rec.Body.String())
	}
}

// TestDeleteConnectionNotFound pins the status `mesheryctl connection delete`
// keys off. A syntactically valid id that was never issued must come back 404,
// which the CLI turns into a "No connection with ID ..." warning and exit 0.
// It used to come back 500 "Failed to Save: .connection"
// (meshery-server-1051), because every provider error - not-found included -
// was wrapped in ErrFailToSave.
func TestDeleteConnectionNotFound(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)

	rec := deleteConnection(t, h, provider, uuid.Must(uuid.NewV4()))

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d. body: %s", rec.Code, http.StatusNotFound, rec.Body.String())
	}
}

// TestDeleteConnectionExisting is the regression guard for the fix's blast
// radius: the not-found path must not swallow real deletes. An earlier attempt
// short-circuited on the handler's own database before calling the provider,
// which 404s every connection under a remote provider - those rows live at the
// provider, not in Meshery Server's database.
func TestDeleteConnectionExisting(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)

	saved, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
		Name:           "test-connection",
		Kind:           "kubernetes",
		ConnectionType: "platform",
	})
	if err != nil {
		t.Fatalf("save connection: %v", err)
	}

	rec := deleteConnection(t, h, provider, saved.ID)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d. body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	if _, err := provider.ConnectionPersister.GetConnection(saved.ID, ""); err == nil {
		t.Error("connection is still readable after a successful delete")
	}
}

// Deleting a Kubernetes connection while it is NOTFOUND resolves its open
// unreachable condition instead of leaving it open forever; deleting one that
// is not NOTFOUND resolves nothing.
func TestDeleteConnectionResolvesTheUnreachableCondition(t *testing.T) {
	for _, c := range []struct {
		status      connections.ConnectionStatus
		wantResolve bool
	}{
		{connections.ConnectionStatus(machines.NOTFOUND), true},
		{connections.CONNECTED, false},
	} {
		h, provider := newDeleteConnectionFixture(t)
		user := &models.User{ID: uuid.Must(uuid.NewV4())}
		saved, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
			Name: "test-connection", Kind: "kubernetes", ConnectionType: "platform", Status: c.status,
		})
		if err != nil {
			t.Fatalf("save connection: %v", err)
		}
		key := kubernetes.UnreachableConditionKey(saved.ID)
		if _, err := provider.PersistEvent(*events.NewEvent().FromOwner(user.ID).WithCategory("connection").
			WithAction("update").WithSeverity(events.Error).WithCorrelationKey(key).Build(), ""); err != nil {
			t.Fatalf("open the condition: %v", err)
		}

		req := httptest.NewRequest(http.MethodDelete, "/api/integrations/connections/"+saved.ID.String(), nil)
		req = mux.SetURLVars(req, map[string]string{"connectionId": saved.ID.String()})
		rec := httptest.NewRecorder()
		h.DeleteConnection(rec, req, nil, user, provider)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status = %d. body: %s", c.status, rec.Code, rec.Body.String())
		}

		var open int64
		if err := provider.EventsPersister.DB.Model(&events.Event{}).
			Where("correlation_key = ? AND resolved_at IS NULL", key).Count(&open).Error; err != nil {
			t.Fatalf("count open conditions: %v", err)
		}
		if got := open == 0; got != c.wantResolve {
			t.Errorf("%s: %d open conditions after the delete, want resolved=%v", c.status, open, c.wantResolve)
		}
	}
}

func TestDeleteConnectionResolvesUnreachableConditionWhenLookupFails(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)
	user := &models.User{ID: uuid.Must(uuid.NewV4())}

	saved, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
		Name:           "unreachable-cluster",
		Kind:           "kubernetes",
		ConnectionType: "platform",
		Status:         connections.ConnectionStatus(machines.NOTFOUND),
	})
	if err != nil {
		t.Fatalf("save connection: %v", err)
	}

	key := kubernetes.UnreachableConditionKey(saved.ID)
	if _, err := provider.PersistEvent(*events.NewEvent().
		FromOwner(user.ID).
		WithCategory("connection").
		WithAction("update").
		WithSeverity(events.Error).
		WithCorrelationKey(key).
		Build(), ""); err != nil {
		t.Fatalf("open unreachable condition: %v", err)
	}

	failingProvider := &lookupFailingProvider{Provider: provider}

	req := httptest.NewRequest(
		http.MethodDelete,
		"/api/integrations/connections/"+saved.ID.String(),
		nil,
	)
	req = mux.SetURLVars(req, map[string]string{"connectionId": saved.ID.String()})
	rec := httptest.NewRecorder()

	h.DeleteConnection(rec, req, nil, user, failingProvider)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d. body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var open int64
	if err := provider.EventsPersister.DB.Model(&events.Event{}).
		Where("correlation_key = ? AND resolved_at IS NULL", key).
		Count(&open).Error; err != nil {
		t.Fatalf("count open conditions: %v", err)
	}

	if open != 0 {
		t.Errorf("unreachable condition remains open after successful deletion; open count = %d", open)
	}
}

// probeCountingAction fails every Discovery the way an unreachable cluster
// does, and reports each run so a test can tell whether a probe happened.
type probeCountingAction struct{ probed chan struct{} }

func (a *probeCountingAction) ExecuteOnEntry(context.Context, interface{}, interface{}) (machines.EventType, *events.Event, error) {
	return machines.NoOp, nil, nil
}

func (a *probeCountingAction) Execute(context.Context, interface{}, interface{}) (machines.EventType, *events.Event, error) {
	a.probed <- struct{}{}
	return machines.NotFound, events.NewEvent().WithSeverity(events.Error).WithDescription("cluster unreachable").Build(), errors.New("cluster unreachable")
}

func (a *probeCountingAction) ExecuteOnExit(context.Context, interface{}, interface{}) (machines.EventType, *events.Event, error) {
	return machines.NoOp, nil, nil
}

// Deleting a NOTFOUND Kubernetes connection stops the background probing of
// it. The Kubernetes middlewares used to keep running Discovery on the
// deleted connection's context on every request, and each run recorded a new
// "Failed to retrieve the connection" event: the local provider kept the
// context row and the handler kept the tracked machine.
func TestDeleteConnectionStopsProbingTheDeletedConnection(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)
	user := &models.User{ID: uuid.Must(uuid.NewV4())}

	saved, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
		Name: "dead-cluster", Kind: "kubernetes", ConnectionType: "platform",
		Status: connections.ConnectionStatus(machines.NOTFOUND),
	})
	if err != nil {
		t.Fatalf("save connection: %v", err)
	}
	if err := provider.MesheryK8sContextPersister.DB.Create(&models.K8sContext{
		ID: strings.ReplaceAll(saved.ID.String(), "-", ""), Name: "dead-ctx", ConnectionID: saved.ID.String(),
	}).Error; err != nil {
		t.Fatalf("save context: %v", err)
	}

	action := &probeCountingAction{probed: make(chan struct{}, 16)}
	h.ConnectionToStateMachineInstanceTracker.Add(saved.ID, &machines.StateMachine{
		ID: saved.ID, Name: "kubernetes", InitialState: machines.InitialState,
		CurrentState: machines.NOTFOUND, PreviousState: machines.DISCOVERED,
		Log: h.log, Provider: provider,
		Context: &kubernetes.MachineCtx{MesheryCtrlsHelper: &models.MesheryControllersHelper{}},
		States: machines.States{
			machines.InitialState: machines.State{Events: machines.Events{machines.Discovery: machines.DISCOVERED}},
			machines.DISCOVERED:   machines.State{Events: machines.Events{machines.NotFound: machines.NOTFOUND}, Action: action},
			machines.NOTFOUND:     machines.State{Events: machines.Events{machines.Discovery: machines.DISCOVERED}},
		},
	})

	if rec := deleteConnection(t, h, provider, saved.ID); rec.Code != http.StatusOK {
		t.Fatalf("delete: status = %d. body: %s", rec.Code, rec.Body.String())
	}
	if _, ok := h.ConnectionToStateMachineInstanceTracker.Get(saved.ID); ok {
		t.Error("the deleted connection's machine is still tracked")
	}

	countEvents := func() int64 {
		var n int64
		if err := provider.EventsPersister.DB.Model(&events.Event{}).Count(&n).Error; err != nil {
			t.Fatalf("count events: %v", err)
		}
		return n
	}
	before := countEvents()

	ctx := context.WithValue(context.Background(), models.TokenCtxKey, "")
	for i := 0; i < 3; i++ {
		syncCtx, err := KubernetesMiddleware(ctx, h, provider, user, []string{"all"})
		if err != nil {
			t.Fatalf("sync %d: KubernetesMiddleware: %v", i, err)
		}
		K8sFSMMiddleware(syncCtx, h, provider, user)
	}

	// Discovery runs on its own goroutine; give a probe time to arrive and
	// finish persisting before asserting there was none.
	select {
	case <-action.probed:
		time.Sleep(200 * time.Millisecond)
		t.Errorf("the deleted connection was probed; %d new events recorded", countEvents()-before)
	case <-time.After(500 * time.Millisecond):
	}
	if after := countEvents(); after != before {
		t.Errorf("syncs after the delete recorded %d new events, want 0", after-before)
	}
}

type recordingDeleteAction struct {
	deleted chan struct{}
}

func (a *recordingDeleteAction) ExecuteOnEntry(context.Context, interface{}, interface{}) (machines.EventType, *events.Event, error) {
	return machines.NoOp, nil, nil
}

func (a *recordingDeleteAction) Execute(context.Context, interface{}, interface{}) (machines.EventType, *events.Event, error) {
	if a.deleted != nil {
		a.deleted <- struct{}{}
	}
	return machines.NoOp, nil, nil
}

func (a *recordingDeleteAction) ExecuteOnExit(context.Context, interface{}, interface{}) (machines.EventType, *events.Event, error) {
	return machines.NoOp, nil, nil
}

// teardownObservingProvider intercepts DeleteConnection to inspect the in-memory
// state machine instance before it is evicted from the tracker.
type teardownObservingProvider struct {
	models.Provider
	h                  *Handler
	observedTransition bool
	observedState      machines.StateType
	hasContext         bool
}

func (p *teardownObservingProvider) DeleteConnection(req *http.Request, connectionID uuid.UUID) (*connections.Connection, error) {
	if inst, ok := p.h.ConnectionToStateMachineInstanceTracker.Get(connectionID); ok && inst != nil {
		p.observedTransition = true
		p.observedState = inst.CurrentState
		p.hasContext = helpers.HasMachineContext(inst)
	}
	return p.Provider.DeleteConnection(req, connectionID)
}

// TestDeleteConnection_KubernetesKindTriggersTeardown verifies that deleting an active
// Kubernetes connection executes cluster teardown via machines.Delete on its state machine,
// deletes database records, and evicts the machine from the tracker.
func TestDeleteConnection_KubernetesKindTriggersTeardown(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)

	saved, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
		Name:           "k8s-cluster",
		Kind:           "kubernetes",
		ConnectionType: "platform",
		Status:         connections.CONNECTED,
	})
	if err != nil {
		t.Fatalf("save connection: %v", err)
	}

	deleteCh := make(chan struct{}, 1)
	action := &recordingDeleteAction{deleted: deleteCh}
	h.ConnectionToStateMachineInstanceTracker.Add(saved.ID, &machines.StateMachine{
		ID:           saved.ID,
		Name:         "kubernetes",
		InitialState: machines.InitialState,
		CurrentState: machines.CONNECTED,
		Log:          h.log,
		Provider:     provider,
		Context: &kubernetes.MachineCtx{
			K8sContext:         models.K8sContext{ID: saved.ID.String()},
			MesheryCtrlsHelper: &models.MesheryControllersHelper{},
		},
		States: machines.States{
			machines.CONNECTED: machines.State{Events: machines.Events{machines.Delete: machines.DELETED}},
			machines.DELETED:   machines.State{Action: action},
		},
	})

	rec := deleteConnection(t, h, provider, saved.ID)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d. body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	select {
	case <-deleteCh:
		// Teardown action executed as expected
	case <-time.After(500 * time.Millisecond):
		t.Fatal("expected teardown action to be executed, but none was triggered")
	}

	if _, ok := h.ConnectionToStateMachineInstanceTracker.Get(saved.ID); ok {
		t.Error("expected state machine to be evicted from tracker after delete")
	}

	if _, err := provider.ConnectionPersister.GetConnection(saved.ID, ""); err == nil {
		t.Error("expected connection to be deleted from database")
	}
}

// TestDeleteConnection_NonKubernetesKindSkipsTeardown verifies that deleting a non-Kubernetes
// connection does not dispatch cluster teardown events, even if a state machine exists in tracker.
func TestDeleteConnection_NonKubernetesKindSkipsTeardown(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)

	saved, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
		Name:           "gh-connection",
		Kind:           "github",
		ConnectionType: "platform",
		Status:         connections.CONNECTED,
	})
	if err != nil {
		t.Fatalf("save connection: %v", err)
	}

	deleteCh := make(chan struct{}, 1)
	action := &recordingDeleteAction{deleted: deleteCh}
	h.ConnectionToStateMachineInstanceTracker.Add(saved.ID, &machines.StateMachine{
		ID:           saved.ID,
		Name:         "github",
		InitialState: machines.InitialState,
		CurrentState: machines.CONNECTED,
		Log:          h.log,
		Provider:     provider,
		States: machines.States{
			machines.CONNECTED: machines.State{Events: machines.Events{machines.Delete: machines.DELETED}},
			machines.DELETED:   machines.State{Action: action},
		},
	})

	rec := deleteConnection(t, h, provider, saved.ID)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d. body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	select {
	case <-deleteCh:
		t.Fatal("non-Kubernetes connection unexpectedly triggered teardown")
	default:
		// Succeeded: no teardown executed
	}

	if _, ok := h.ConnectionToStateMachineInstanceTracker.Get(saved.ID); ok {
		t.Error("expected state machine to be evicted from tracker after delete")
	}

	if _, err := provider.ConnectionPersister.GetConnection(saved.ID, ""); err == nil {
		t.Error("expected connection to be deleted from database")
	}
}

// TestDeleteConnection_KubernetesKindWithoutMachineContext_SafelyEvicts verifies that
// a Kubernetes connection tracked with an unassigned context does not panic and is
// safely evicted from the tracker upon deletion.
func TestDeleteConnection_KubernetesKindWithoutMachineContext_SafelyEvicts(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)

	saved, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
		Name:           "k8s-broken-ctx",
		Kind:           "kubernetes",
		ConnectionType: "platform",
		Status:         connections.DISCONNECTED,
	})
	if err != nil {
		t.Fatalf("save connection: %v", err)
	}

	h.ConnectionToStateMachineInstanceTracker.Add(saved.ID, &machines.StateMachine{
		ID:           saved.ID,
		Name:         "kubernetes",
		InitialState: machines.InitialState,
		CurrentState: machines.DISCONNECTED,
		Log:          h.log,
		Provider:     provider,
		Context:      nil, // No machine context assigned
		States: machines.States{
			machines.DISCONNECTED: machines.State{Events: machines.Events{machines.Delete: machines.DELETED}},
		},
	})

	rec := deleteConnection(t, h, provider, saved.ID)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d. body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	if _, ok := h.ConnectionToStateMachineInstanceTracker.Get(saved.ID); ok {
		t.Error("expected uninitialized state machine to be evicted from tracker")
	}

	if _, err := provider.ConnectionPersister.GetConnection(saved.ID, ""); err == nil {
		t.Error("expected connection to be deleted from database")
	}
}

// TestDeleteConnection_KubernetesKindUntrackedWithPersistedContextTriggersTeardown verifies that
// when a Kubernetes connection is not yet in the tracker, DeleteConnection resolves the context
// via metadata / ConnectionID link, initializes the machine, and triggers cluster teardown.
// The observable teardown side effect (machine initialized, carrying valid context, and transitioned
// to DELETED) is asserted before the machine is evicted from the tracker.
func TestDeleteConnection_KubernetesKindUntrackedWithPersistedContextTriggersTeardown(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)

	contextID := "persisted-k8s-ctx-for-delete"
	saved, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
		Name:           "k8s-untracked-cluster",
		Kind:           "kubernetes",
		ConnectionType: "platform",
		Status:         connections.CONNECTED,
		Metadata: map[string]interface{}{
			"contextId": contextID,
		},
	})
	if err != nil {
		t.Fatalf("save connection: %v", err)
	}

	cluster := isql.Map{
		"name": "test-cluster",
		"cluster": map[string]interface{}{
			"server": "https://127.0.0.1:6443",
		},
	}
	auth := isql.Map{
		"name": "test-user",
		"user": map[string]interface{}{
			"token": "fake-token",
		},
	}

	if err := provider.MesheryK8sContextPersister.DB.Create(&models.K8sContext{
		ID:                contextID,
		Name:              "test-cluster",
		ConnectionID:      saved.ID.String(),
		MesheryInstanceID: h.SystemID,
		Cluster:           cluster,
		Auth:              auth,
	}).Error; err != nil {
		t.Fatalf("save k8s context: %v", err)
	}

	// Verify machine is NOT pre-tracked
	if _, ok := h.ConnectionToStateMachineInstanceTracker.Get(saved.ID); ok {
		t.Fatal("expected machine to not be in tracker prior to delete")
	}

	observingProvider := &teardownObservingProvider{
		Provider: provider,
		h:        h,
	}

	rec := deleteConnection(t, h, observingProvider, saved.ID)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d. body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	if !observingProvider.observedTransition {
		t.Error("expected untracked machine to be initialized and tracked during teardown")
	}
	if observingProvider.observedState != machines.DELETED {
		t.Errorf("expected machine state to transition to DELETED before eviction, got %s", observingProvider.observedState)
	}
	if !observingProvider.hasContext {
		t.Error("expected machine to carry initialized context during teardown")
	}

	if _, ok := h.ConnectionToStateMachineInstanceTracker.Get(saved.ID); ok {
		t.Error("expected state machine to be evicted from tracker after delete")
	}

	if _, err := provider.ConnectionPersister.GetConnection(saved.ID, ""); err == nil {
		t.Error("expected connection to be deleted from database")
	}
}

// TestDeleteConnection_KubernetesKindRegisteredState_TransitionsToDeleted verifies that
// a Kubernetes connection tracked in the REGISTERED state can cleanly transition to DELETED
// and execute its teardown action.
func TestDeleteConnection_KubernetesKindRegisteredState_TransitionsToDeleted(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)

	saved, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
		Name:           "k8s-registered-cluster",
		Kind:           "kubernetes",
		ConnectionType: "platform",
		Status:         connections.REGISTERED,
	})
	if err != nil {
		t.Fatalf("save connection: %v", err)
	}

	deleteCh := make(chan struct{}, 1)
	action := &recordingDeleteAction{deleted: deleteCh}
	h.ConnectionToStateMachineInstanceTracker.Add(saved.ID, &machines.StateMachine{
		ID:           saved.ID,
		Name:         "kubernetes",
		InitialState: machines.InitialState,
		CurrentState: machines.REGISTERED,
		Log:          h.log,
		Provider:     provider,
		Context: &kubernetes.MachineCtx{
			K8sContext:         models.K8sContext{ID: saved.ID.String()},
			MesheryCtrlsHelper: &models.MesheryControllersHelper{},
		},
		States: machines.States{
			machines.REGISTERED: kubernetes.Registered(),
			machines.DELETED:    machines.State{Action: action},
		},
	})

	rec := deleteConnection(t, h, provider, saved.ID)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d. body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	select {
	case <-deleteCh:
		// Teardown action executed as expected
	case <-time.After(500 * time.Millisecond):
		t.Fatal("expected teardown action to be executed from REGISTERED state, but none was triggered")
	}

	if _, ok := h.ConnectionToStateMachineInstanceTracker.Get(saved.ID); ok {
		t.Error("expected state machine to be evicted from tracker after delete")
	}

	if _, err := provider.ConnectionPersister.GetConnection(saved.ID, ""); err == nil {
		t.Error("expected connection to be deleted from database")
	}
}

// TestDeleteConnection_KubernetesKindContextLookupFails_LogsWarningAndDeletes verifies that
// when the Kubernetes context cannot be resolved, teardown is skipped with a warning and
// the connection deletion still succeeds (returning HTTP 200) without crashing or leaving stray rows.
func TestDeleteConnection_KubernetesKindContextLookupFails_LogsWarningAndDeletes(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)

	saved, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
		Name:           "k8s-orphan-connection",
		Kind:           "kubernetes",
		ConnectionType: "platform",
		Status:         connections.CONNECTED,
		Metadata: map[string]interface{}{
			"contextId": "non-existent-context-id",
		},
	})
	if err != nil {
		t.Fatalf("save connection: %v", err)
	}

	// Verify machine is NOT in tracker
	if _, ok := h.ConnectionToStateMachineInstanceTracker.Get(saved.ID); ok {
		t.Fatal("expected machine to not be in tracker prior to delete")
	}

	rec := deleteConnection(t, h, provider, saved.ID)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d. body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	if _, ok := h.ConnectionToStateMachineInstanceTracker.Get(saved.ID); ok {
		t.Error("expected tracker to remain empty after delete")
	}

	if _, err := provider.ConnectionPersister.GetConnection(saved.ID, ""); err == nil {
		t.Error("expected connection to be deleted from database")
	}
}

// TestDeleteConnection_KubernetesKindWithoutMachineContext_ReinitializesIfPersistedContextExists
// verifies that if a tracked machine had no context, DeleteConnection replaces the uninitialized
// tracker entry and reinitializes with the persisted context to execute cluster teardown.
func TestDeleteConnection_KubernetesKindWithoutMachineContext_ReinitializesIfPersistedContextExists(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)

	contextID := "persisted-k8s-ctx-for-broken-machine"
	saved, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
		Name:           "k8s-broken-then-healed",
		Kind:           "kubernetes",
		ConnectionType: "platform",
		Status:         connections.CONNECTED,
		Metadata: map[string]interface{}{
			"contextId": contextID,
		},
	})
	if err != nil {
		t.Fatalf("save connection: %v", err)
	}

	cluster := isql.Map{
		"name": "test-cluster",
		"cluster": map[string]interface{}{
			"server": "https://127.0.0.1:6443",
		},
	}
	auth := isql.Map{
		"name": "test-user",
		"user": map[string]interface{}{
			"token": "fake-token",
		},
	}

	if err := provider.MesheryK8sContextPersister.DB.Create(&models.K8sContext{
		ID:                contextID,
		Name:              "test-cluster",
		ConnectionID:      saved.ID.String(),
		MesheryInstanceID: h.SystemID,
		Cluster:           cluster,
		Auth:              auth,
	}).Error; err != nil {
		t.Fatalf("save k8s context: %v", err)
	}

	// Pre-seed the tracker with a context-less machine
	h.ConnectionToStateMachineInstanceTracker.Add(saved.ID, &machines.StateMachine{
		ID:           saved.ID,
		Name:         "kubernetes",
		InitialState: machines.InitialState,
		CurrentState: machines.DISCONNECTED,
		Log:          h.log,
		Provider:     provider,
		Context:      nil, // Broken/missing context
	})

	observingProvider := &teardownObservingProvider{
		Provider: provider,
		h:        h,
	}

	rec := deleteConnection(t, h, observingProvider, saved.ID)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d. body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	if !observingProvider.observedTransition {
		t.Error("expected broken machine to be replaced and reinitialized for teardown")
	}
	if observingProvider.observedState != machines.DELETED {
		t.Errorf("expected reinitialized machine state to transition to DELETED, got %s", observingProvider.observedState)
	}
	if !observingProvider.hasContext {
		t.Error("expected reinitialized machine to carry context during teardown")
	}

	if _, ok := h.ConnectionToStateMachineInstanceTracker.Get(saved.ID); ok {
		t.Error("expected state machine to be evicted from tracker after delete")
	}

	if _, err := provider.ConnectionPersister.GetConnection(saved.ID, ""); err == nil {
		t.Error("expected connection to be deleted from database")
	}
}

// TestDeleteConnection_KubernetesKindMetadataStaleContextFallsBackToLinkedContextTriggersTeardown
// verifies that when a connection's metadata names a missing/stale context ID, DeleteConnection
// falls back to resolving the context linked via the connection's connectionID foreign key,
// verifies context ownership, initializes the machine, and triggers cluster teardown.
func TestDeleteConnection_KubernetesKindMetadataStaleContextFallsBackToLinkedContextTriggersTeardown(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)

	saved, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
		Name:           "k8s-stale-meta-cluster",
		Kind:           "kubernetes",
		ConnectionType: "platform",
		Status:         connections.CONNECTED,
		Metadata: map[string]interface{}{
			"contextId": "stale-or-nonexistent-context-id",
		},
	})
	if err != nil {
		t.Fatalf("save connection: %v", err)
	}

	cluster := isql.Map{
		"name": "test-cluster",
		"cluster": map[string]interface{}{
			"server": "https://127.0.0.1:6443",
		},
	}
	auth := isql.Map{
		"name": "test-user",
		"user": map[string]interface{}{
			"token": "fake-token",
		},
	}

	// Persist the actual K8sContext with an MD5 hash ID, linked via ConnectionID = saved.ID
	actualContextID := "linked-actual-k8s-context-id"
	if err := provider.MesheryK8sContextPersister.DB.Create(&models.K8sContext{
		ID:                actualContextID,
		Name:              "test-cluster",
		ConnectionID:      saved.ID.String(),
		MesheryInstanceID: h.SystemID,
		Cluster:           cluster,
		Auth:              auth,
	}).Error; err != nil {
		t.Fatalf("save k8s context: %v", err)
	}

	// Verify machine is NOT in tracker prior to delete
	if _, ok := h.ConnectionToStateMachineInstanceTracker.Get(saved.ID); ok {
		t.Fatal("expected machine to not be in tracker prior to delete")
	}

	observingProvider := &teardownObservingProvider{
		Provider: provider,
		h:        h,
	}

	rec := deleteConnection(t, h, observingProvider, saved.ID)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d. body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	if !observingProvider.observedTransition {
		t.Error("expected machine to be initialized via linked context fallback and tracked during teardown")
	}
	if observingProvider.observedState != machines.DELETED {
		t.Errorf("expected machine state to transition to DELETED before eviction, got %s", observingProvider.observedState)
	}
	if !observingProvider.hasContext {
		t.Error("expected machine to carry context resolved from linked context")
	}

	if _, ok := h.ConnectionToStateMachineInstanceTracker.Get(saved.ID); ok {
		t.Error("expected state machine to be evicted from tracker after delete")
	}

	if _, err := provider.ConnectionPersister.GetConnection(saved.ID, ""); err == nil {
		t.Error("expected connection to be deleted from database")
	}
}

// TestDeleteConnection_KubernetesKindMetadataOwnershipMismatchFallsBackToLinkedContext
// verifies that when metadata names a context belonging to a different connection,
// DeleteConnection falls back to resolving the context linked via connectionID,
// validates ownership, and triggers teardown.
func TestDeleteConnection_KubernetesKindMetadataOwnershipMismatchFallsBackToLinkedContext(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)

	// Create the connection being deleted.
	saved, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
		Name:           "k8s-mismatch-cluster",
		Kind:           "kubernetes",
		ConnectionType: "platform",
		Status:         connections.CONNECTED,
	})
	if err != nil {
		t.Fatalf("save connection: %v", err)
	}

	// Create a different connection that "owns" a context.
	otherConn, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
		Name:           "k8s-other-cluster",
		Kind:           "kubernetes",
		ConnectionType: "platform",
		Status:         connections.CONNECTED,
	})
	if err != nil {
		t.Fatalf("save other connection: %v", err)
	}

	cluster := isql.Map{
		"name": "test-cluster",
		"cluster": map[string]interface{}{
			"server": "https://127.0.0.1:6443",
		},
	}
	auth := isql.Map{
		"name": "test-user",
		"user": map[string]interface{}{
			"token": "fake-token",
		},
	}

	// Context in metadata belongs to otherConn, not saved.
	otherCtxID := "other-conn-context-id"
	if err := provider.MesheryK8sContextPersister.DB.Create(&models.K8sContext{
		ID:                otherCtxID,
		Name:              "other-cluster",
		ConnectionID:      otherConn.ID.String(),
		MesheryInstanceID: h.SystemID,
		Cluster:           cluster,
		Auth:              auth,
	}).Error; err != nil {
		t.Fatalf("save other k8s context: %v", err)
	}

	// Context actually linked to the connection being deleted.
	linkedCtxID := "linked-to-saved-context-id"
	if err := provider.MesheryK8sContextPersister.DB.Create(&models.K8sContext{
		ID:                linkedCtxID,
		Name:              "saved-cluster",
		ConnectionID:      saved.ID.String(),
		MesheryInstanceID: h.SystemID,
		Cluster:           cluster,
		Auth:              auth,
	}).Error; err != nil {
		t.Fatalf("save linked k8s context: %v", err)
	}

	// Point metadata at the other connection's context.
	saved.Metadata = map[string]interface{}{
		"contextId": otherCtxID,
	}
	if _, err := provider.ConnectionPersister.SaveConnection(saved); err != nil {
		t.Fatalf("update connection metadata: %v", err)
	}

	observingProvider := &teardownObservingProvider{
		Provider: provider,
		h:        h,
	}

	rec := deleteConnection(t, h, observingProvider, saved.ID)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d. body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	if !observingProvider.observedTransition {
		t.Error("expected machine to be initialized via linked context after ownership mismatch and tracked during teardown")
	}
	if observingProvider.observedState != machines.DELETED {
		t.Errorf("expected machine state to transition to DELETED, got %s", observingProvider.observedState)
	}
	if !observingProvider.hasContext {
		t.Error("expected machine to carry context resolved from linked context fallback")
	}

	if _, ok := h.ConnectionToStateMachineInstanceTracker.Get(saved.ID); ok {
		t.Error("expected state machine to be evicted from tracker after delete")
	}

	if _, err := provider.ConnectionPersister.GetConnection(saved.ID, ""); err == nil {
		t.Error("expected connection to be deleted from database")
	}
}

// deleteFailingOnceProvider fails the first DeleteConnection call, then delegates
// to the underlying provider on subsequent calls, while tracking observed state transitions.
type deleteFailingOnceProvider struct {
	models.Provider
	h                *Handler
	callCount        int
	observedAttempts []machines.StateType
}

func (p *deleteFailingOnceProvider) DeleteConnection(req *http.Request, connectionID uuid.UUID) (*connections.Connection, error) {
	p.callCount++
	if inst, ok := p.h.ConnectionToStateMachineInstanceTracker.Get(connectionID); ok && inst != nil {
		p.observedAttempts = append(p.observedAttempts, inst.CurrentState)
	}
	if p.callCount == 1 {
		return nil, fmt.Errorf("simulated transient provider failure")
	}
	return p.Provider.DeleteConnection(req, connectionID)
}

// TestDeleteConnection_ProviderDeleteFails_AllowsRetry verifies that when
// provider.DeleteConnection fails after SendEvent(machines.Delete) has already
// transitioned the machine to DELETED, the handler clears the tracker entry,
// the surviving connection record reflects the attempted DELETED status, and
// a subsequent retry re-runs teardown and successfully deletes the connection.
func TestDeleteConnection_ProviderDeleteFails_AllowsRetry(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)

	saved, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
		Name:           "k8s-retry-cluster",
		Kind:           "kubernetes",
		ConnectionType: "platform",
		Status:         connections.CONNECTED,
	})
	if err != nil {
		t.Fatalf("save connection: %v", err)
	}

	cluster := isql.Map{
		"name": "test-cluster",
		"cluster": map[string]interface{}{
			"server": "https://127.0.0.1:6443",
		},
	}
	auth := isql.Map{
		"name": "test-user",
		"user": map[string]interface{}{
			"token": "fake-token",
		},
	}

	contextID := "retry-context-id"
	if err := provider.MesheryK8sContextPersister.DB.Create(&models.K8sContext{
		ID:                contextID,
		Name:              "retry-cluster",
		ConnectionID:      saved.ID.String(),
		MesheryInstanceID: h.SystemID,
		Cluster:           cluster,
		Auth:              auth,
	}).Error; err != nil {
		t.Fatalf("save k8s context: %v", err)
	}

	failingProvider := &deleteFailingOnceProvider{
		Provider: provider,
		h:        h,
	}

	// First attempt: provider.DeleteConnection fails.
	rec := deleteConnection(t, h, failingProvider, saved.ID)
	if rec.Code == http.StatusOK {
		t.Fatal("expected first delete attempt to fail")
	}

	// Connection row must survive with DELETED status reflecting the attempted teardown.
	surviving, err := provider.ConnectionPersister.GetConnection(saved.ID, "")
	if err != nil {
		t.Fatalf("expected connection to survive after failed provider delete: %v", err)
	}
	if surviving.Status != connections.ConnectionStatus(machines.DELETED) {
		t.Errorf("expected surviving connection status to be DELETED, got %s", surviving.Status)
	}

	// Tracker entry must be cleared so retry starts clean.
	if _, ok := h.ConnectionToStateMachineInstanceTracker.Get(saved.ID); ok {
		t.Error("expected tracker entry to be cleared after failed provider delete")
	}

	// Second attempt: provider.DeleteConnection succeeds.
	rec2 := deleteConnection(t, h, failingProvider, saved.ID)
	if rec2.Code != http.StatusOK {
		t.Fatalf("retry status = %d, want %d. body: %s", rec2.Code, http.StatusOK, rec2.Body.String())
	}

	// Verify teardown was triggered and reached DELETED on both attempts.
	if len(failingProvider.observedAttempts) != 2 {
		t.Fatalf("expected 2 teardown attempts observed in tracker, got %d", len(failingProvider.observedAttempts))
	}
	for i, st := range failingProvider.observedAttempts {
		if st != machines.DELETED {
			t.Errorf("attempt %d: expected machine state to transition to DELETED during teardown, got %s", i+1, st)
		}
	}

	// Connection must now be gone.
	if _, err := provider.ConnectionPersister.GetConnection(saved.ID, ""); err == nil {
		t.Error("expected connection to be deleted after retry")
	}
}

type failingDeleteAction struct{}

func (a *failingDeleteAction) ExecuteOnEntry(context.Context, interface{}, interface{}) (machines.EventType, *events.Event, error) {
	return machines.NoOp, nil, nil
}

func (a *failingDeleteAction) Execute(context.Context, interface{}, interface{}) (machines.EventType, *events.Event, error) {
	return machines.NoOp, nil, errors.New("simulated delete transition failure")
}

func (a *failingDeleteAction) ExecuteOnExit(context.Context, interface{}, interface{}) (machines.EventType, *events.Event, error) {
	return machines.NoOp, nil, nil
}

type noopMachineAction struct{}

func (a *noopMachineAction) ExecuteOnEntry(context.Context, interface{}, interface{}) (machines.EventType, *events.Event, error) {
	return machines.NoOp, nil, nil
}

func (a *noopMachineAction) Execute(context.Context, interface{}, interface{}) (machines.EventType, *events.Event, error) {
	return machines.NoOp, nil, nil
}

func (a *noopMachineAction) ExecuteOnExit(context.Context, interface{}, interface{}) (machines.EventType, *events.Event, error) {
	return machines.NoOp, nil, nil
}

type blockingReimportProvider struct {
	models.Provider
	onDeleteStarted chan struct{}
	startedOnce     sync.Once
	releaseDelete   chan struct{}
}

func (p *blockingReimportProvider) DeleteConnection(req *http.Request, connectionID uuid.UUID) (*connections.Connection, error) {
	if p.onDeleteStarted != nil {
		p.startedOnce.Do(func() {
			close(p.onDeleteStarted)
		})
	}
	if p.releaseDelete != nil {
		<-p.releaseDelete
	}
	return p.Provider.DeleteConnection(req, connectionID)
}

// TestDeleteConnection_K8sReimportBuildsFreshMachineAndPreservesDiscoveredStatus
// reproduces issue #22841 end-to-end: after hard-deleting a connected Kubernetes
// connection, re-importing the same deterministic K8sContext ID must construct a
// fresh state machine (never reusing the old connected machine), allow Discovery
// to succeed, and keep the connection in DISCOVERED status.
func TestDeleteConnection_K8sReimportBuildsFreshMachineAndPreservesDiscoveredStatus(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)
	if err := provider.GenericPersister.AutoMigrate(&models.Credential{}); err != nil {
		t.Fatalf("migrate credential: %v", err)
	}

	k8sCtx := models.K8sContext{
		Name:              "reimport-cluster",
		Server:            "https://127.0.0.1:6443",
		MesheryInstanceID: h.SystemID,
		Cluster:           isql.Map{"server": "https://127.0.0.1:6443"},
		Auth:              isql.Map{"token": "tok"},
	}
	genID, err := models.K8sContextGenerateID(k8sCtx)
	if err != nil {
		t.Fatalf("K8sContextGenerateID: %v", err)
	}
	k8sCtx.ID = genID
	connID := uuid.FromStringOrNil(genID)

	saved, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
		ID:             connID,
		Name:           k8sCtx.Name,
		Kind:           "kubernetes",
		ConnectionType: "platform",
		Status:         connections.CONNECTED,
		Metadata:       map[string]interface{}{"id": genID},
	})
	if err != nil {
		t.Fatalf("save initial connection: %v", err)
	}
	k8sCtx.ConnectionID = saved.ID.String()
	if err := provider.MesheryK8sContextPersister.DB.Create(&k8sCtx).Error; err != nil {
		t.Fatalf("save initial k8s context: %v", err)
	}

	deleteCh := make(chan struct{}, 1)
	oldMachine := &machines.StateMachine{
		ID:           saved.ID,
		Name:         "kubernetes",
		InitialState: machines.InitialState,
		CurrentState: machines.CONNECTED,
		Log:          h.log,
		Provider:     provider,
		Context: &kubernetes.MachineCtx{
			K8sContext:         k8sCtx,
			MesheryCtrlsHelper: &models.MesheryControllersHelper{},
		},
		States: machines.States{
			machines.CONNECTED: machines.State{Events: machines.Events{machines.Delete: machines.DELETED}},
			machines.DELETED:   machines.State{Action: &recordingDeleteAction{deleted: deleteCh}},
		},
	}
	h.ConnectionToStateMachineInstanceTracker.Add(saved.ID, oldMachine)

	rec := deleteConnection(t, h, provider, saved.ID)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete status = %d, want %d. body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if _, ok := h.ConnectionToStateMachineInstanceTracker.Get(saved.ID); ok {
		t.Fatal("expected old state machine to be evicted after DeleteConnection")
	}

	reimported, err := provider.SaveK8sContext("", k8sCtx, nil)
	if err != nil {
		t.Fatalf("SaveK8sContext re-import: %v", err)
	}
	if reimported.ID != saved.ID {
		t.Fatalf("reimported ID = %s, want deterministic %s", reimported.ID, saved.ID)
	}
	if reimported.Status != connections.DISCOVERED {
		t.Fatalf("reimported status = %s, want %s", reimported.Status, connections.DISCOVERED)
	}

	initCalls := 0
	newCtx := &kubernetes.MachineCtx{
		K8sContext:         k8sCtx,
		MesheryCtrlsHelper: &models.MesheryControllersHelper{},
	}
	freshMachine, err := helpers.InitializeMachineWithContext(
		newCtx,
		context.Background(),
		reimported.ID,
		uuid.Must(uuid.NewV4()),
		h.ConnectionToStateMachineInstanceTracker,
		h.log,
		provider,
		machines.InitialState,
		"kubernetes",
		func(_ context.Context, mCtx interface{}, _ logger.Handler) (interface{}, *events.Event, error) {
			initCalls++
			return mCtx, nil, nil
		},
	)
	if err != nil {
		t.Fatalf("InitializeMachineWithContext on re-import: %v", err)
	}
	if initCalls != 1 {
		t.Fatalf("init calls = %d, want 1 (stale machine must not be reused)", initCalls)
	}
	if freshMachine == oldMachine {
		t.Fatal("expected a fresh state machine instance on re-import, got stale pointer")
	}
	if freshMachine.CurrentState != machines.InitialState {
		t.Fatalf("fresh machine state = %s, want %s", freshMachine.CurrentState, machines.InitialState)
	}

	// Replace DISCOVERED action with an offline no-op action so SendEvent exercises
	// the real InitialState -> DISCOVERED transition without dialing a live cluster.
	discoveredState := freshMachine.States[machines.DISCOVERED]
	discoveredState.Action = &noopMachineAction{}
	freshMachine.States[machines.DISCOVERED] = discoveredState

	if _, sendErr := freshMachine.SendEvent(context.Background(), machines.Discovery, nil); sendErr != nil {
		t.Fatalf("Discovery on re-imported machine failed: %v", sendErr)
	}

	persisted, err := provider.ConnectionPersister.GetConnection(reimported.ID, "")
	if err != nil {
		t.Fatalf("GetConnection after Discovery: %v", err)
	}
	if persisted.Status != connections.DISCOVERED {
		t.Fatalf("persisted status after Discovery = %s, want %s (must not be overwritten by stale state)", persisted.Status, connections.DISCOVERED)
	}
}

// TestDeleteConnection_LookupFails_DoesNotEvictConcurrentlyReimportedMachine
// verifies that when GetConnectionByID fails (forcing !isKubernetes), DeleteConnection
// uses compare-and-delete against the pre-delete tracked instance instead of
// unconditional Remove, so a concurrently registered machine is never evicted.
func TestDeleteConnection_LookupFails_DoesNotEvictConcurrentlyReimportedMachine(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)

	saved, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
		Name:           "raced-conn",
		Kind:           "kubernetes",
		ConnectionType: "platform",
		Status:         connections.CONNECTED,
	})
	if err != nil {
		t.Fatalf("save connection: %v", err)
	}

	oldMachine := &machines.StateMachine{ID: saved.ID, CurrentState: machines.CONNECTED}
	newMachine := &machines.StateMachine{ID: saved.ID, CurrentState: machines.DISCOVERED}
	h.ConnectionToStateMachineInstanceTracker.Add(saved.ID, oldMachine)

	deleteStarted := make(chan struct{})
	releaseDelete := make(chan struct{})
	racedProvider := &blockingReimportProvider{
		Provider:        &lookupFailingProvider{Provider: provider},
		onDeleteStarted: deleteStarted,
		releaseDelete:   releaseDelete,
	}

	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		done <- deleteConnection(t, h, racedProvider, saved.ID)
	}()

	<-deleteStarted
	// Simulate concurrent re-import registering a fresh machine before DeleteConnection finishes.
	h.ConnectionToStateMachineInstanceTracker.Add(saved.ID, newMachine)
	close(releaseDelete)

	rec := <-done
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d. body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	got, ok := h.ConnectionToStateMachineInstanceTracker.Get(saved.ID)
	if !ok || got != newMachine {
		t.Fatalf("expected concurrently re-imported machine to stay tracked, got ok=%v same=%v", ok, got == newMachine)
	}
}

// TestNotifySmOfConnectionStatusChange_EvictsOnFailedDeleteTransitionAndNilTracker
// verifies that NotifySmOfConnectionStatusChange evicts the machine from the tracker
// via CompareAndDelete even when the DELETED transition fails, and handles a nil tracker safely.
func TestNotifySmOfConnectionStatusChange_EvictsOnFailedDeleteTransitionAndNilTracker(t *testing.T) {
	t.Run("evicts broken machine even when SendEvent fails on DELETED", func(t *testing.T) {
		h, provider := newDeleteConnectionFixture(t)
		user := &models.User{ID: uuid.Must(uuid.NewV4())}

		saved, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
			Name:           "k8s-fail-delete",
			Kind:           "kubernetes",
			ConnectionType: "platform",
			Status:         connections.DELETED,
		})
		if err != nil {
			t.Fatalf("save connection: %v", err)
		}

		ctxRecord := models.K8sContext{
			ID:                saved.ID.String(),
			Name:              "k8s-fail-delete",
			ConnectionID:      saved.ID.String(),
			MesheryInstanceID: h.SystemID,
		}
		if err := provider.MesheryK8sContextPersister.DB.Create(&ctxRecord).Error; err != nil {
			t.Fatalf("save k8s context: %v", err)
		}

		brokenMachine := &machines.StateMachine{
			ID:           saved.ID,
			Name:         "kubernetes",
			InitialState: machines.InitialState,
			CurrentState: machines.CONNECTED,
			Log:          h.log,
			Provider:     provider,
			Context: &kubernetes.MachineCtx{
				K8sContext:         ctxRecord,
				MesheryCtrlsHelper: &models.MesheryControllersHelper{},
			},
			States: machines.States{
				machines.CONNECTED: machines.State{Events: machines.Events{machines.Delete: machines.DELETED}},
				machines.DELETED:   machines.State{Action: &failingDeleteAction{}},
			},
		}
		h.ConnectionToStateMachineInstanceTracker.Add(saved.ID, brokenMachine)

		payload := &connections.ConnectionPayload{ID: saved.ID, Status: connections.DELETED}
		_, notifyErr := h.NotifySmOfConnectionStatusChange(context.Background(), user.ID, provider, "", payload, "kubernetes")
		if notifyErr != nil {
			t.Fatalf("NotifySmOfConnectionStatusChange: %v", notifyErr)
		}

		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if _, ok := h.ConnectionToStateMachineInstanceTracker.Get(saved.ID); !ok {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if _, ok := h.ConnectionToStateMachineInstanceTracker.Get(saved.ID); ok {
			t.Fatal("expected broken machine to be evicted from tracker after failed Delete transition")
		}
	})

	t.Run("nil tracker does not panic on DELETED transition", func(t *testing.T) {
		h, provider := newDeleteConnectionFixture(t)
		h.ConnectionToStateMachineInstanceTracker = nil
		user := &models.User{ID: uuid.Must(uuid.NewV4())}

		saved, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
			Name:           "nil-tracker-conn",
			Kind:           "kubernetes",
			ConnectionType: "platform",
			Status:         connections.DELETED,
		})
		if err != nil {
			t.Fatalf("save connection: %v", err)
		}
		if err := provider.MesheryK8sContextPersister.DB.Create(&models.K8sContext{
			ID:                saved.ID.String(),
			Name:              "nil-tracker-ctx",
			ConnectionID:      saved.ID.String(),
			MesheryInstanceID: h.SystemID,
			Cluster:           isql.Map{"name": "test-cluster", "cluster": map[string]interface{}{"server": "https://127.0.0.1:6443"}},
			Auth:              isql.Map{"name": "test-user", "user": map[string]interface{}{"token": "fake-token"}},
		}).Error; err != nil {
			t.Fatalf("save k8s context: %v", err)
		}

		payload := &connections.ConnectionPayload{ID: saved.ID, Status: connections.DELETED}
		_, notifyErr := h.NotifySmOfConnectionStatusChange(context.Background(), user.ID, provider, "", payload, "kubernetes")
		if notifyErr != nil {
			t.Fatalf("NotifySmOfConnectionStatusChange: %v", notifyErr)
		}

		// Wait for the async DELETED transition outcome event so we prove the
		// goroutine ran SendEvent and reportMachineOutcome without panicking on nil tracker.
		deadline := time.Now().Add(2 * time.Second)
		var eventCount int64
		for time.Now().Before(deadline) {
			if err := provider.EventsPersister.DB.Model(&events.Event{}).Where("acted_upon = ?", saved.ID).Count(&eventCount).Error; err == nil && eventCount > 0 {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if eventCount == 0 {
			t.Fatal("expected async DELETED transition to emit an outcome event with nil tracker")
		}
	})
}
