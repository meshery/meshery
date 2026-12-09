package handlers

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshery/server/machines/kubernetes"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/controllers"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/schemas/models/core"
)

type lifecycleTestMockProvider struct {
	models.Provider
	getK8sContextErr error
	k8sContext       models.K8sContext
	connection       *connections.Connection
	updateConnErr    error
	events           []events.Event
	mu               sync.Mutex
}

func (m *lifecycleTestMockProvider) GetProviderToken(req *http.Request) (string, error) {
	return "test-token", nil
}

func (m *lifecycleTestMockProvider) UpdateConnectionById(token string, conn *connections.ConnectionPayload, connID string) (*connections.Connection, error) {
	if m.updateConnErr != nil {
		return nil, m.updateConnErr
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if conn != nil {
		m.connection = &connections.Connection{
			ID:     conn.ID,
			Name:   conn.Name,
			Status: conn.Status,
		}
	}

	name := "test-connection"
	if m.connection != nil && m.connection.Name != "" {
		name = m.connection.Name
	}
	return &connections.Connection{ID: uuid.FromStringOrNil(connID), Name: name, Status: conn.Status, Kind: "kubernetes"}, nil
}

func (m *lifecycleTestMockProvider) GetK8sContext(token string, contextID string) (models.K8sContext, error) {
	if m.getK8sContextErr != nil {
		return models.K8sContext{}, m.getK8sContextErr
	}
	return m.k8sContext, nil
}

func (m *lifecycleTestMockProvider) GetK8sContexts(_, _, _, _, _, _ string, _ bool) ([]byte, error) {
	return []byte(`{"contexts":[],"total_count":0}`), nil
}

func (m *lifecycleTestMockProvider) LoadAllK8sContext(token string) ([]*models.K8sContext, error) {
	return nil, nil
}

func (m *lifecycleTestMockProvider) PersistEvent(event events.Event, token string) (models.PersistedEvent, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, event)
	return models.PersistedEvent{}, nil
}

func (m *lifecycleTestMockProvider) PersistSystemEvent(event events.Event) (models.PersistedEvent, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, event)
	return models.PersistedEvent{}, nil
}

func (m *lifecycleTestMockProvider) GetConnectionByID(token string, connectionID core.Uuid) (*connections.Connection, int, error) {
	return &connections.Connection{ID: uuid.UUID(connectionID), Name: "test-connection", Kind: "kubernetes"}, http.StatusOK, nil
}

func (m *lifecycleTestMockProvider) GetGenericPersister() *database.Handler {
	return nil
}

func newLifecycleTestHandler(t *testing.T, provider *lifecycleTestMockProvider) (*Handler, *machines.ConnectionToStateMachineInstanceTracker) {
	t.Helper()
	tracker := &machines.ConnectionToStateMachineInstanceTracker{
		ConnectToInstanceMap: make(map[core.Uuid]*machines.StateMachine),
	}
	sysID := uuid.Must(uuid.NewV4())
	log := newTestLogger(t)
	h := &Handler{
		ConnectionToStateMachineInstanceTracker: tracker,
		config:                                  &models.HandlerConfig{EventBroadcaster: models.NewBroadcaster("test")},
		log:                                     log,
		SystemID:                                &sysID,
		MesheryCtrlsHelper:                      models.NewMesheryControllersHelper(log, controllers.OperatorDeploymentConfig{}, nil, nil, provider, &sysID),
	}
	return h, tracker
}

// TestUpdateConnectionById_FailsOnLifecycleError verifies that when NotifySmOfConnectionStatusChange fails,
// UpdateConnectionById keeps HTTP 200 (after persisting the connection status update) and persists/publishes the failure event.
func TestUpdateConnectionById_FailsOnLifecycleError(t *testing.T) {
	connID := uuid.Must(uuid.NewV4())
	provider := &lifecycleTestMockProvider{
		getK8sContextErr: fmt.Errorf("k8s context not found"),
	}
	h, _ := newLifecycleTestHandler(t, provider)

	body := strings.NewReader(`{"status":"connected"}`)
	req := httptest.NewRequest(http.MethodPut, "/api/integrations/connections/"+connID.String(), body)
	req = mux.SetURLVars(req, map[string]string{"connectionId": connID.String()})
	reqCtx := req.Context()
	reqCtx = context.WithValue(reqCtx, models.TokenCtxKey, "test-token")
	req = req.WithContext(reqCtx)
	rec := httptest.NewRecorder()

	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	h.UpdateConnectionById(rec, req, nil, user, provider)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200 after persisting status update despite lifecycle transition error, got: %d (body: %s)", rec.Code, rec.Body.String())
	}

	provider.mu.Lock()
	defer provider.mu.Unlock()
	var errorEventFound bool
	for _, ev := range provider.events {
		if ev.Severity == events.Error {
			errorEventFound = true
			if ev.ActedUpon != core.Uuid(connID) {
				t.Fatalf("expected error event ActedUpon %s, got %s", connID, ev.ActedUpon)
			}
		}
	}
	if !errorEventFound {
		t.Fatal("expected failure event to be persisted on lifecycle transition error, but none was recorded")
	}
}

// TestUpdateConnectionById_StatusOnlyUsesURLConnectionID verifies that status-only PUT requests
// (with no ID in request body) populate connection.ID from the URL route parameter.
func TestUpdateConnectionById_StatusOnlyUsesURLConnectionID(t *testing.T) {
	connID := uuid.Must(uuid.NewV4())
	log := newTestLogger(t)
	provider := &lifecycleTestMockProvider{
		k8sContext: models.K8sContext{
			ID:           connID.String(),
			Name:         "test-k8s",
			ConnectionID: connID.String(),
		},
	}
	h, tracker := newLifecycleTestHandler(t, provider)

	sm, err := kubernetes.New(connID.String(), core.Uuid(connID), log)
	if err != nil {
		t.Fatalf("failed to create machine: %v", err)
	}
	sm.Provider = provider
	state := sm.States[machines.CONNECTED]
	sm.States[machines.CONNECTED] = *state.RegisterAction(&successfulLifecycleAction{})
	sm.CurrentState = machines.REGISTERED

	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	sysID := core.Uuid(uuid.Must(uuid.NewV4()))
	ctx := context.WithValue(context.Background(), models.UserCtxKey, user)
	ctx = context.WithValue(ctx, models.SystemIDKey, &sysID)
	ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")

	machineCtx := &kubernetes.MachineCtx{
		K8sContext:  provider.k8sContext,
		ActionMutex: &sync.Mutex{},
	}
	_, err = sm.Start(ctx, machineCtx, log, func(c context.Context, mc interface{}, l logger.Handler) (interface{}, *events.Event, error) {
		return mc, nil, nil
	})
	if err != nil {
		t.Fatalf("start machine: %v", err)
	}

	tracker.Add(core.Uuid(connID), sm)

	body := strings.NewReader(`{"status":"connected"}`)
	req := httptest.NewRequest(http.MethodPut, "/api/integrations/connections/"+connID.String(), body)
	req = mux.SetURLVars(req, map[string]string{"connectionId": connID.String()})
	reqCtx := req.Context()
	reqCtx = context.WithValue(reqCtx, models.TokenCtxKey, "test-token")
	reqCtx = context.WithValue(reqCtx, models.UserCtxKey, user)
	reqCtx = context.WithValue(reqCtx, models.SystemIDKey, &sysID)
	req = req.WithContext(reqCtx)
	rec := httptest.NewRecorder()

	h.UpdateConnectionById(rec, req, nil, user, provider)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200 for status-only PUT with valid URL connection ID, got: %d (body: %s)", rec.Code, rec.Body.String())
	}
}

// TestDeleteContext_FailsOnSendEventError verifies that when SendEvent fails asynchronously during DeleteContext,
// DeleteContext returns HTTP 200, persists the failure event, and evicts the machine from smInstanceTracker.
func TestDeleteContext_FailsOnSendEventError(t *testing.T) {
	connID := uuid.Must(uuid.NewV4())
	log := newTestLogger(t)

	provider := &lifecycleTestMockProvider{
		k8sContext: models.K8sContext{
			ID:           connID.String(),
			Name:         "test-k8s",
			ConnectionID: connID.String(),
		},
	}
	h, tracker := newLifecycleTestHandler(t, provider)

	// Create and register a kubernetes machine in tracker
	sm, err := kubernetes.New(connID.String(), core.Uuid(connID), log)
	if err != nil {
		t.Fatalf("failed to create machine: %v", err)
	}
	sm.Provider = provider
	// Replace delete action with a failing action
	state := sm.States[machines.DELETED]
	sm.States[machines.DELETED] = *state.RegisterAction(&failingLifecycleAction{})
	sm.CurrentState = machines.DISCOVERED

	ctx := context.WithValue(context.Background(), models.UserCtxKey, &models.User{ID: core.Uuid(uuid.Must(uuid.NewV4()))})
	sysID := core.Uuid(uuid.Must(uuid.NewV4()))
	ctx = context.WithValue(ctx, models.SystemIDKey, &sysID)
	ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")

	machineCtx := &kubernetes.MachineCtx{
		K8sContext:  provider.k8sContext,
		ActionMutex: &sync.Mutex{},
	}
	_, err = sm.Start(ctx, machineCtx, log, func(c context.Context, mc interface{}, l logger.Handler) (interface{}, *events.Event, error) {
		return mc, nil, nil
	})
	if err != nil {
		t.Fatalf("start machine: %v", err)
	}

	tracker.Add(core.Uuid(connID), sm)

	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	cleanupDone := make(chan struct{})
	req := httptest.NewRequest(http.MethodDelete, "/api/system/kubernetes/contexts/"+connID.String(), nil)
	req = mux.SetURLVars(req, map[string]string{"id": connID.String()})
	reqCtx := req.Context()
	reqCtx = context.WithValue(reqCtx, models.TokenCtxKey, "test-token")
	reqCtx = context.WithValue(reqCtx, models.UserCtxKey, user)
	reqCtx = context.WithValue(reqCtx, models.SystemIDKey, &sysID)
	reqCtx = context.WithValue(reqCtx, trackerCleanupDoneKey, cleanupDone)
	req = req.WithContext(reqCtx)
	rec := httptest.NewRecorder()

	h.DeleteContext(rec, req, nil, user, provider)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200 on async DeleteContext, got: %d (body: %s)", rec.Code, rec.Body.String())
	}

	select {
	case <-cleanupDone:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for async DeleteContext cleanup")
	}

	// Verify failure event was persisted
	provider.mu.Lock()
	var deleteErrorFound bool
	for _, ev := range provider.events {
		if ev.Severity == events.Error {
			deleteErrorFound = true
		}
	}
	provider.mu.Unlock()
	if !deleteErrorFound {
		t.Fatal("expected failure event to be persisted on DeleteContext SendEvent failure, but none was found")
	}

	// Verify machine was evicted from tracker even after SendEvent failure
	if _, ok := tracker.Get(core.Uuid(connID)); ok {
		t.Fatal("expected machine to be removed from tracker after SendEvent failure, but it remained")
	}
}

// TestDeleteContext_SuccessRemovesTracker verifies that on successful Delete transition,
// the machine is removed from smInstanceTracker and HTTP 200 is returned.
func TestDeleteContext_SuccessRemovesTracker(t *testing.T) {
	connID := uuid.Must(uuid.NewV4())
	log := newTestLogger(t)

	provider := &lifecycleTestMockProvider{
		k8sContext: models.K8sContext{
			ID:           connID.String(),
			Name:         "test-k8s",
			ConnectionID: connID.String(),
		},
	}
	h, tracker := newLifecycleTestHandler(t, provider)

	sm, err := kubernetes.New(connID.String(), core.Uuid(connID), log)
	if err != nil {
		t.Fatalf("failed to create machine: %v", err)
	}
	sm.Provider = provider
	// Replace delete action with a successful action
	state := sm.States[machines.DELETED]
	sm.States[machines.DELETED] = *state.RegisterAction(&successfulLifecycleAction{})
	sm.CurrentState = machines.DISCOVERED

	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	sysID := core.Uuid(uuid.Must(uuid.NewV4()))
	ctx := context.WithValue(context.Background(), models.UserCtxKey, user)
	ctx = context.WithValue(ctx, models.SystemIDKey, &sysID)
	ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")

	machineCtx := &kubernetes.MachineCtx{
		K8sContext:  provider.k8sContext,
		ActionMutex: &sync.Mutex{},
	}
	_, err = sm.Start(ctx, machineCtx, log, func(c context.Context, mc interface{}, l logger.Handler) (interface{}, *events.Event, error) {
		return mc, nil, nil
	})
	if err != nil {
		t.Fatalf("start machine: %v", err)
	}

	tracker.Add(core.Uuid(connID), sm)

	req := httptest.NewRequest(http.MethodDelete, "/api/system/kubernetes/contexts/"+connID.String(), nil)
	req = mux.SetURLVars(req, map[string]string{"id": connID.String()})
	reqCtx := req.Context()
	reqCtx = context.WithValue(reqCtx, models.TokenCtxKey, "test-token")
	reqCtx = context.WithValue(reqCtx, models.UserCtxKey, user)
	reqCtx = context.WithValue(reqCtx, models.SystemIDKey, &sysID)
	req = req.WithContext(reqCtx)
	rec := httptest.NewRecorder()

	h.DeleteContext(rec, req, nil, user, provider)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200 on successful delete, got: %d (body: %s)", rec.Code, rec.Body.String())
	}

	// Wait for async tracker removal
	time.Sleep(50 * time.Millisecond)

	// Verify machine was removed from tracker
	if _, ok := tracker.Get(core.Uuid(connID)); ok {
		t.Fatal("expected machine to be removed from tracker after successful Delete, but it is still present")
	}
}

type failingLifecycleAction struct{}

func (a *failingLifecycleAction) Execute(ctx context.Context, machineCtx interface{}, data interface{}) (machines.EventType, *events.Event, error) {
	return machines.NoOp, events.NewEvent().WithSeverity(events.Error).WithDescription("action failed").Build(), fmt.Errorf("simulated action failure")
}

func (a *failingLifecycleAction) ExecuteOnEntry(ctx context.Context, machineCtx interface{}, data interface{}) (machines.EventType, *events.Event, error) {
	return machines.NoOp, nil, nil
}

func (a *failingLifecycleAction) ExecuteOnExit(ctx context.Context, machineCtx interface{}, data interface{}) (machines.EventType, *events.Event, error) {
	return machines.NoOp, nil, nil
}

type successfulLifecycleAction struct{}

func (a *successfulLifecycleAction) Execute(ctx context.Context, machineCtx interface{}, data interface{}) (machines.EventType, *events.Event, error) {
	if done, ok := data.(chan struct{}); ok && done != nil {
		close(done)
	}
	return machines.NoOp, events.NewEvent().WithSeverity(events.Informational).WithDescription("deleted successfully").Build(), nil
}

func (a *successfulLifecycleAction) ExecuteOnEntry(ctx context.Context, machineCtx interface{}, data interface{}) (machines.EventType, *events.Event, error) {
	return machines.NoOp, nil, nil
}

func (a *successfulLifecycleAction) ExecuteOnExit(ctx context.Context, machineCtx interface{}, data interface{}) (machines.EventType, *events.Event, error) {
	return machines.NoOp, nil, nil
}

func TestUpdateConnectionById_RouteIDAuthority(t *testing.T) {
	routeID := uuid.Must(uuid.NewV4())
	bodyID := uuid.Must(uuid.NewV4())
	sysID := core.Uuid(uuid.Must(uuid.NewV4()))

	cases := []struct {
		name       string
		body       string
		expectedID string
	}{
		{
			name:       "body ID nil",
			body:       `{"status":"connected"}`,
			expectedID: routeID.String(),
		},
		{
			name:       "body ID equal to route ID",
			body:       fmt.Sprintf(`{"id":%q,"status":"connected"}`, routeID.String()),
			expectedID: routeID.String(),
		},
		{
			name:       "body ID different from route ID",
			body:       fmt.Sprintf(`{"id":%q,"status":"connected"}`, bodyID.String()),
			expectedID: routeID.String(),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			provider := &lifecycleTestMockProvider{
				k8sContext: models.K8sContext{
					ID:           routeID.String(),
					Name:         "test-k8s",
					ConnectionID: routeID.String(),
				},
			}
			h, tracker := newLifecycleTestHandler(t, provider)

			sm, err := kubernetes.New(routeID.String(), core.Uuid(routeID), h.log)
			if err != nil {
				t.Fatalf("failed to create machine: %v", err)
			}
			sm.Provider = provider
			state := sm.States[machines.CONNECTED]
			sm.States[machines.CONNECTED] = *state.RegisterAction(&successfulLifecycleAction{})
			sm.CurrentState = machines.REGISTERED

			user := &models.User{ID: uuid.Must(uuid.NewV4())}
			ctx := context.WithValue(context.Background(), models.UserCtxKey, user)
			ctx = context.WithValue(ctx, models.SystemIDKey, &sysID)
			ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")

			machineCtx := &kubernetes.MachineCtx{
				K8sContext:  provider.k8sContext,
				ActionMutex: &sync.Mutex{},
			}
			_, err = sm.Start(ctx, machineCtx, h.log, func(c context.Context, mc interface{}, l logger.Handler) (interface{}, *events.Event, error) {
				return mc, nil, nil
			})
			if err != nil {
				t.Fatalf("start machine: %v", err)
			}

			tracker.Add(core.Uuid(routeID), sm)

			req := httptest.NewRequest(http.MethodPut, "/api/integrations/connections/"+routeID.String(), strings.NewReader(tc.body))
			req = mux.SetURLVars(req, map[string]string{"connectionId": routeID.String()})
			reqCtx := req.Context()
			reqCtx = context.WithValue(reqCtx, models.TokenCtxKey, "test-token")
			reqCtx = context.WithValue(reqCtx, models.UserCtxKey, user)
			reqCtx = context.WithValue(reqCtx, models.SystemIDKey, &sysID)
			req = req.WithContext(reqCtx)
			rec := httptest.NewRecorder()

			h.UpdateConnectionById(rec, req, nil, user, provider)

			if rec.Code != http.StatusOK {
				t.Fatalf("expected status 200, got: %d", rec.Code)
			}

			provider.mu.Lock()
			defer provider.mu.Unlock()
			if provider.connection == nil {
				t.Fatalf("expected provider to receive a connection payload")
			}
			if provider.connection.ID.String() != tc.expectedID {
				t.Fatalf("expected payload ID %q, got %q", tc.expectedID, provider.connection.ID.String())
			}
		})
	}
}

func TestDeleteReconnectRace(t *testing.T) {
	connID := uuid.Must(uuid.NewV4())
	sysID := core.Uuid(uuid.Must(uuid.NewV4()))

	provider := &lifecycleTestMockProvider{
		k8sContext: models.K8sContext{
			ID:           connID.String(),
			Name:         "test-k8s",
			ConnectionID: connID.String(),
		},
	}
	h, tracker := newLifecycleTestHandler(t, provider)

	sm, err := kubernetes.New(connID.String(), core.Uuid(connID), h.log)
	if err != nil {
		t.Fatalf("failed to create machine: %v", err)
	}
	sm.Provider = provider

	// Create a blocking Delete action
	deleteActionWg := &sync.WaitGroup{}
	deleteActionWg.Add(1)

	cleanupFinished := make(chan struct{})

	sm.States[machines.DELETED] = machines.State{
		Events: machines.Events{
			machines.Register: machines.REGISTERED,
			machines.Connect:  machines.CONNECTED,
		},
		Action: &blockingLifecycleAction{wg: deleteActionWg, finished: cleanupFinished},
	}
	sm.CurrentState = machines.DISCOVERED

	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	ctx := context.WithValue(context.Background(), models.UserCtxKey, user)
	ctx = context.WithValue(ctx, models.SystemIDKey, &sysID)
	ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")

	machineCtx := &kubernetes.MachineCtx{
		K8sContext:         provider.k8sContext,
		ActionMutex:        &sync.Mutex{},
		MesheryCtrlsHelper: models.NewMesheryControllersHelper(h.log, controllers.OperatorDeploymentConfig{}, nil, nil, provider, &sysID),
		OperatorTracker:    models.NewOperatorTracker(false),
		EventBroadcaster:   h.config.EventBroadcaster,
	}
	_, err = sm.Start(ctx, machineCtx, h.log, func(c context.Context, mc interface{}, l logger.Handler) (interface{}, *events.Event, error) {
		return mc, nil, nil
	})
	if err != nil {
		t.Fatalf("start machine: %v", err)
	}

	tracker.Add(core.Uuid(connID), sm)

	// 1. DELETE
	reqDel := httptest.NewRequest(http.MethodDelete, "/api/system/kubernetes/contexts/"+connID.String(), nil)
	reqDel = mux.SetURLVars(reqDel, map[string]string{"id": connID.String()})
	reqDelCtx := context.WithValue(reqDel.Context(), models.TokenCtxKey, "test-token")
	reqDelCtx = context.WithValue(reqDelCtx, models.UserCtxKey, user)
	reqDelCtx = context.WithValue(reqDelCtx, models.SystemIDKey, &sysID)
	trackerCleanupDone := make(chan struct{})
	reqDelCtx = context.WithValue(reqDelCtx, trackerCleanupDoneKey, trackerCleanupDone)
	reqDel = reqDel.WithContext(reqDelCtx)
	recDel := httptest.NewRecorder()

	// Run DeleteContext synchronously (it returns immediately because DeleteAction is async)
	h.DeleteContext(recDel, reqDel, nil, user, provider)

	if recDel.Code != http.StatusOK {
		t.Fatalf("expected status 200 on successful delete, got: %d", recDel.Code)
	}

	// At this point, DeleteAction is blocked waiting for deleteActionWg, and holds the ActionMutex.
	// 2. RECONNECT
	reqRec := httptest.NewRequest(http.MethodPut, "/api/integrations/connections/"+connID.String(), strings.NewReader(`{"status":"connected"}`))
	reqRec = mux.SetURLVars(reqRec, map[string]string{"connectionId": connID.String()})
	reqRecCtx := context.WithValue(reqRec.Context(), models.TokenCtxKey, "test-token")
	reqRecCtx = context.WithValue(reqRecCtx, models.UserCtxKey, user)
	reqRecCtx = context.WithValue(reqRecCtx, models.SystemIDKey, &sysID)
	reqRec = reqRec.WithContext(reqRecCtx)
	recRec := httptest.NewRecorder()

	reconnectFinished := make(chan struct{})
	go func() {
		h.UpdateConnectionById(recRec, reqRec, nil, user, provider)
		close(reconnectFinished)
	}()

	// Wait for reconnect to finish (it returns immediately because side-effects queue in background)
	<-reconnectFinished

	if recRec.Code != http.StatusOK {
		t.Fatalf("expected status 200 on reconnect, got: %d, body: %s", recRec.Code, recRec.Body.String())
	}

	// Verify the tracker still has the StateMachine
	if sm2, ok := tracker.Get(core.Uuid(connID)); !ok {
		t.Fatalf("tracker removed the StateMachine before Delete completed!")
	} else if sm2 != sm {
		t.Fatalf("tracker has a DIFFERENT StateMachine instance!")
	}

	// 3. Unblock Delete cleanup
	deleteActionWg.Done()

	// Wait for cleanup to finish
	<-cleanupFinished

	// Wait for tracker-removal goroutine to finish its logic.
	<-trackerCleanupDone

	// Verify the tracker STILL has the StateMachine, because Reconnect happened!
	// (The FIRST Delete's tracker-removal goroutine should NOT have removed it,
	// because its generation check failed. And the Reconnect is a Connect transition,
	// so it doesn't remove it either).
	if sm2, ok := tracker.Get(core.Uuid(connID)); !ok {
		t.Fatalf("tracker removed the StateMachine erroneously!")
	} else if sm2.GetCurrentState() != machines.CONNECTED {
		t.Fatalf("expected state CONNECTED, got %v", sm2.GetCurrentState())
	}
}

func TestUpdateConnectionStatus_DeleteReconnectRace(t *testing.T) {
	connID := uuid.Must(uuid.NewV4())
	sysID := core.Uuid(uuid.Must(uuid.NewV4()))

	provider := &lifecycleTestMockProvider{
		k8sContext: models.K8sContext{
			ID:           connID.String(),
			Name:         "test-k8s",
			ConnectionID: connID.String(),
		},
	}
	h, tracker := newLifecycleTestHandler(t, provider)

	sm, err := kubernetes.New(connID.String(), core.Uuid(connID), h.log)
	if err != nil {
		t.Fatalf("failed to create machine: %v", err)
	}
	sm.Provider = provider

	deleteActionWg := &sync.WaitGroup{}
	deleteActionWg.Add(1)

	cleanupFinished := make(chan struct{})

	sm.States[machines.DELETED] = machines.State{
		Events: machines.Events{
			machines.Register: machines.REGISTERED,
			machines.Connect:  machines.CONNECTED,
		},
		Action: &blockingLifecycleAction{wg: deleteActionWg, finished: cleanupFinished},
	}
	sm.CurrentState = machines.DISCOVERED

	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	ctx := context.WithValue(context.Background(), models.UserCtxKey, user)
	ctx = context.WithValue(ctx, models.SystemIDKey, &sysID)
	ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")

	machineCtx := &kubernetes.MachineCtx{
		K8sContext:         provider.k8sContext,
		ActionMutex:        &sync.Mutex{},
		MesheryCtrlsHelper: models.NewMesheryControllersHelper(h.log, controllers.OperatorDeploymentConfig{}, nil, nil, provider, &sysID),
		OperatorTracker:    models.NewOperatorTracker(false),
		EventBroadcaster:   h.config.EventBroadcaster,
	}
	_, err = sm.Start(ctx, machineCtx, h.log, func(c context.Context, mc interface{}, l logger.Handler) (interface{}, *events.Event, error) {
		return mc, nil, nil
	})
	if err != nil {
		t.Fatalf("start machine: %v", err)
	}

	tracker.Add(core.Uuid(connID), sm)

	// 1. DELETE via connections handler
	reqDel := httptest.NewRequest(http.MethodPut, "/api/system/connections/"+connID.String(), strings.NewReader(`{"status":"deleted"}`))
	reqDel = mux.SetURLVars(reqDel, map[string]string{"connectionId": connID.String()})
	reqDelCtx := context.WithValue(reqDel.Context(), models.TokenCtxKey, "test-token")
	reqDelCtx = context.WithValue(reqDelCtx, models.UserCtxKey, user)
	reqDelCtx = context.WithValue(reqDelCtx, models.SystemIDKey, &sysID)
	trackerCleanupDone := make(chan struct{})
	reqDelCtx = context.WithValue(reqDelCtx, trackerCleanupDoneKey, trackerCleanupDone)
	reqDel = reqDel.WithContext(reqDelCtx)
	recDel := httptest.NewRecorder()

	h.UpdateConnectionById(recDel, reqDel, nil, user, provider)

	if recDel.Code != http.StatusOK {
		t.Fatalf("expected status 200 on successful delete, got: %d", recDel.Code)
	}

	// 2. RECONNECT
	reqRec := httptest.NewRequest(http.MethodPut, "/api/system/connections/"+connID.String(), strings.NewReader(`{"status":"connected"}`))
	reqRec = mux.SetURLVars(reqRec, map[string]string{"connectionId": connID.String()})
	reqRecCtx := context.WithValue(reqRec.Context(), models.TokenCtxKey, "test-token")
	reqRecCtx = context.WithValue(reqRecCtx, models.UserCtxKey, user)
	reqRecCtx = context.WithValue(reqRecCtx, models.SystemIDKey, &sysID)
	reqRec = reqRec.WithContext(reqRecCtx)
	recRec := httptest.NewRecorder()

	reconnectFinished := make(chan struct{})
	go func() {
		h.UpdateConnectionById(recRec, reqRec, nil, user, provider)
		close(reconnectFinished)
	}()

	<-reconnectFinished

	if recRec.Code != http.StatusOK {
		t.Fatalf("expected status 200 on reconnect, got: %d, body: %s", recRec.Code, recRec.Body.String())
	}

	if sm2, ok := tracker.Get(core.Uuid(connID)); !ok {
		t.Fatalf("tracker removed the StateMachine before Delete completed!")
	} else if sm2 != sm {
		t.Fatalf("tracker has a DIFFERENT StateMachine instance!")
	}

	// 3. Unblock Delete cleanup
	deleteActionWg.Done()

	// Wait for cleanup to finish
	<-cleanupFinished

	// Wait for tracker-removal goroutine to finish its logic.
	<-trackerCleanupDone

	if sm2, ok := tracker.Get(core.Uuid(connID)); !ok {
		t.Fatalf("tracker removed the StateMachine erroneously!")
	} else if sm2.GetCurrentState() != machines.CONNECTED {
		t.Fatalf("expected state CONNECTED, got %v", sm2.GetCurrentState())
	}
}

type blockingLifecycleAction struct {
	wg       *sync.WaitGroup
	finished chan struct{}
	once     sync.Once
}

func (a *blockingLifecycleAction) Execute(ctx context.Context, machineCtx interface{}, data interface{}) (machines.EventType, *events.Event, error) {
	mCtx := machineCtx.(*kubernetes.MachineCtx)
	mCtx.ActionMutex.Lock()
	go func() {
		defer mCtx.ActionMutex.Unlock()
		if done, ok := data.(chan struct{}); ok && done != nil {
			defer close(done)
		}
		a.wg.Wait()
		a.once.Do(func() { close(a.finished) })
	}()
	return machines.NoOp, nil, nil
}

func (a *blockingLifecycleAction) ExecuteOnEntry(ctx context.Context, machineCtx interface{}, data interface{}) (machines.EventType, *events.Event, error) {
	return machines.NoOp, nil, nil
}

func (a *blockingLifecycleAction) ExecuteOnExit(ctx context.Context, machineCtx interface{}, data interface{}) (machines.EventType, *events.Event, error) {
	return machines.NoOp, nil, nil
}

func TestDeleteCleanupCannotRemoveReconnectedStateMachine(t *testing.T) {
	provider := &lifecycleTestMockProvider{}
	h, tracker := newLifecycleTestHandler(t, provider)

	connectionID := uuid.Must(uuid.NewV4())

	sysID := uuid.Must(uuid.NewV4())

	ctx := context.Background()
	ctx = context.WithValue(ctx, models.UserCtxKey, &models.User{ID: uuid.Must(uuid.NewV4())})
	ctx = context.WithValue(ctx, models.SystemIDKey, &sysID)
	_ = context.WithValue(ctx, models.ProviderCtxKey, provider)

	sm, err := kubernetes.New(connectionID.String(), core.Uuid(connectionID), h.log)
	if err != nil {
		t.Fatalf("failed to create state machine: %v", err)
	}
	sm.Provider = provider

	machineCtx := &kubernetes.MachineCtx{
		K8sContext: models.K8sContext{
			ID:           "test-k8s-context",
			ConnectionID: connectionID.String(),
		},
	}
	sm.Context = machineCtx

	tracker.Add(core.Uuid(connectionID), sm)
	inst := sm

	// Inject a custom DeleteAction that allows us to pause and resume the cleanup.
	pauseCleanup := make(chan struct{})
	resumeCleanup := make(chan struct{})

	delState := inst.States[machines.DELETED]
	delState.Events = machines.Events{
		machines.Connect: machines.CONNECTED,
	}
	delState.Action = &testPausedDeleteAction{
		pauseCleanup:  pauseCleanup,
		resumeCleanup: resumeCleanup,
	}
	inst.States[machines.DELETED] = delState

	// 1. Delete generation D1
	detachedCtx := context.WithoutCancel(context.Background())
	detachedCtx = context.WithValue(detachedCtx, models.UserCtxKey, &models.User{ID: uuid.Must(uuid.NewV4())})
	detachedCtx = context.WithValue(detachedCtx, models.SystemIDKey, &sysID)
	detachedCtx = context.WithValue(detachedCtx, models.ProviderCtxKey, provider)

	// Create the done channel for the Delete event
	done := make(chan struct{})

	// 2. Start Delete generation D1
	deleteEvent, _ := inst.SendEvent(detachedCtx, machines.Delete, done)
	if deleteEvent == nil {
		t.Log("deleteEvent is nil")
	}

	deleteGenerationCtx := inst.GetLifecycleCtx()

	// Mimic the cleanup goroutine logic from contexts_handler.go / connections_handlers.go
	cleanupFinished := make(chan struct{})
	go func() {
		<-done // wait for Action's goroutine to finish

		// Wait for test to pause us right BEFORE RemoveIfMatch
		<-pauseCleanup

		// New implementation:
		tracker.RemoveIfMatchAndGeneration(connectionID, inst, deleteGenerationCtx)
		close(cleanupFinished)
	}()

	// Wait for the action to reach its pause point (it closed `done`)
	// In testPausedDeleteAction, we close `done` then block on resumeCleanup.

	// Ensure the Delete transition has actually occurred
	if inst.GetCurrentState() != machines.DELETED {
		t.Fatalf("expected state DELETED, got %s", inst.GetCurrentState())
	}

	// 3. Reuse M1 for CONNECT generation C2
	type key string
	connectCtx := context.WithValue(detachedCtx, key("generation"), 2)
	_ = context.WithValue(connectCtx, models.TokenCtxKey, "test-token")

	// 3. Override CONNECTED state action to avoid panics from complex dependencies
	connState := inst.States[machines.CONNECTED]
	connState.Action = &testPausedDeleteAction{}
	inst.States[machines.CONNECTED] = connState

	// 4. Send Connect
	connectCtx = context.WithValue(detachedCtx, key("generation"), 2)
	_, err = inst.SendEvent(connectCtx, machines.Connect, nil)
	if err != nil {
		t.Fatalf("failed to connect: %v", err)
	}

	if inst.GetCurrentState() != machines.CONNECTED {
		t.Fatalf("expected state CONNECTED, got %s", inst.GetCurrentState())
	}

	// 5. Verify LifecycleCtx changed
	if inst.GetLifecycleCtx() == deleteGenerationCtx {
		t.Fatalf("expected LifecycleCtx to change")
	}

	// Signal the cleanup goroutine that it can evaluate generation (it is waiting on pauseCleanup)
	close(pauseCleanup)

	// 6. Resume old D1 cleanup
	close(resumeCleanup)

	// Wait for cleanup to finish
	<-cleanupFinished

	// 7. Assert tracker[id] STILL == M1
	if trackedInst, ok := tracker.Get(connectionID); !ok || trackedInst != inst {
		t.Fatalf("Tracker lost the active StateMachine due to TOCTOU bug")
	}
}

type testPausedDeleteAction struct {
	pauseCleanup  chan struct{}
	resumeCleanup chan struct{}
}

func (a *testPausedDeleteAction) ExecuteOnEntry(ctx context.Context, machineCtx interface{}, data interface{}) (machines.EventType, *events.Event, error) {
	return machines.NoOp, nil, nil
}

func (a *testPausedDeleteAction) Execute(ctx context.Context, machineCtx interface{}, data interface{}) (machines.EventType, *events.Event, error) {
	go func() {
		if done, ok := data.(chan struct{}); ok && done != nil {
			close(done) // This unblocks `<-done` in the cleanup goroutine
		}
		<-a.resumeCleanup
	}()
	return machines.NoOp, nil, nil
}

func (a *testPausedDeleteAction) ExecuteOnExit(ctx context.Context, machineCtx interface{}, data interface{}) (machines.EventType, *events.Event, error) {
	return machines.NoOp, nil, nil
}
