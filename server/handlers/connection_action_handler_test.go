package handlers

import (
	"context"
	"encoding/json"
	stderrors "errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	k8smachine "github.com/meshery/meshery/server/machines/kubernetes"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/models/controllers"
	meshsyncmodel "github.com/meshery/meshsync/pkg/model"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/events"
	mesherykube "github.com/meshery/meshkit/utils/kubernetes"
	"github.com/meshery/schemas/models/core"
	controllersconfig "github.com/meshery/schemas/models/v1alpha1/controllers_config"
)

func newConnectionActionTestHandler(t *testing.T) *Handler {
	t.Helper()
	return &Handler{
		config: &models.HandlerConfig{},
		log:    newTestLogger(t),
	}
}

func TestPerformConnectionAction_InvalidConnectionID(t *testing.T) {
	h := newConnectionActionTestHandler(t)

	req := httptest.NewRequest(http.MethodPost, "/api/integrations/connections/not-a-valid-uuid/actions",
		strings.NewReader(`{"action":"setMeshsyncMode","mode":"operator"}`))
	req = mux.SetURLVars(req, map[string]string{"connectionId": "not-a-valid-uuid"})
	rec := httptest.NewRecorder()

	h.PerformConnectionAction(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, nil)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 for invalid connection id; body: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), models.ErrInvalidUUIDValueCode) {
		t.Errorf("expected error body to contain %s, got: %s", models.ErrInvalidUUIDValueCode, rec.Body.String())
	}
}

func TestPerformConnectionAction_NilConnectionID(t *testing.T) {
	h := newConnectionActionTestHandler(t)

	req := httptest.NewRequest(http.MethodPost, "/api/integrations/connections/"+uuid.Nil.String()+"/actions",
		strings.NewReader(`{"action":"setMeshsyncMode","mode":"operator"}`))
	req = mux.SetURLVars(req, map[string]string{"connectionId": uuid.Nil.String()})
	rec := httptest.NewRecorder()

	h.PerformConnectionAction(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, nil)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 for nil connection id; body: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), models.ErrInvalidUUIDValueCode) {
		t.Errorf("expected error body to contain %s, got: %s", models.ErrInvalidUUIDValueCode, rec.Body.String())
	}
}

func TestPerformConnectionAction_NilProvider_ReturnsInternalServerError(t *testing.T) {
	h := newConnectionActionTestHandler(t)

	connID := uuid.Must(uuid.NewV4())
	req := httptest.NewRequest(http.MethodPost, "/api/integrations/connections/"+connID.String()+"/actions",
		strings.NewReader(`{"action":"setMeshsyncMode","mode":"operator"}`))
	req = mux.SetURLVars(req, map[string]string{"connectionId": connID.String()})
	rec := httptest.NewRecorder()

	h.PerformConnectionAction(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, nil)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 for nil provider; body: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), ErrNilProviderCode) {
		t.Errorf("expected error body to contain %q, got: %s", ErrNilProviderCode, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "Provider not initialized") {
		t.Errorf("expected error body to contain %q, got: %s", "Provider not initialized", rec.Body.String())
	}
}

func TestPerformConnectionAction_FlushMeshsync_NilProvider_ReturnsInternalServerError(t *testing.T) {
	h := newConnectionActionTestHandler(t)

	connID := uuid.Must(uuid.NewV4())
	req := httptest.NewRequest(http.MethodPost, "/api/integrations/connections/"+connID.String()+"/actions",
		strings.NewReader(`{"action":"flushMeshsync"}`))
	req = mux.SetURLVars(req, map[string]string{"connectionId": connID.String()})
	rec := httptest.NewRecorder()

	h.PerformConnectionAction(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, nil)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 for nil provider; body: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), ErrNilProviderCode) {
		t.Errorf("expected error body to contain %q, got: %s", ErrNilProviderCode, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "Provider not initialized") {
		t.Errorf("expected error body to contain %q, got: %s", "Provider not initialized", rec.Body.String())
	}
}

type flushAuthorizationTestProvider struct {
	*resetAuthProvider
	lookupCalls int
}

func (p *flushAuthorizationTestProvider) GetConnectionByID(
	_ string,
	_ core.Uuid,
) (*connections.Connection, int, error) {
	p.lookupCalls++
	return nil, http.StatusNotFound, nil
}
func TestPerformConnectionAction_FlushMeshsync_Authorization(t *testing.T) {
	tests := []struct {
		name          string
		user          *models.User
		wantForbidden bool
	}{
		{
			name:          "plain member",
			user:          resetTestUser(t, `{"roleNames":["user"],"organizations":{"organizationsWithRoles":[{"roleNames":["user"]}]}}`),
			wantForbidden: true,
		},
		{
			name:          "team admin",
			user:          resetTestUser(t, `{"roleNames":["team admin"]}`),
			wantForbidden: true,
		},
		{
			name:          "nil caller",
			user:          nil,
			wantForbidden: true,
		},
		{
			name:          "workspace admin",
			user:          resetTestUser(t, `{"roleNames":["workspace admin"]}`),
			wantForbidden: false,
		},
		{
			name:          "workspace admin in one organization",
			user:          resetTestUser(t, `{"roleNames":["user"],"organizations":{"organizationsWithRoles":[{"roleNames":["workspace admin"]}]}}`),
			wantForbidden: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newConnectionActionTestHandler(t)

			base := newControllersConfigFakeProvider()
			provider := &flushAuthorizationTestProvider{
				resetAuthProvider: &resetAuthProvider{
					DefaultLocalProvider: base.DefaultLocalProvider,
				},
			}

			connID := uuid.Must(uuid.NewV4())
			req := httptest.NewRequest(
				http.MethodPost,
				"/api/integrations/connections/"+connID.String()+"/actions",
				strings.NewReader(`{"action":"flushMeshsync"}`),
			)
			req = mux.SetURLVars(req, map[string]string{
				"connectionId": connID.String(),
			})

			rec := httptest.NewRecorder()
			h.PerformConnectionAction(rec, req, nil, tc.user, provider)

			if tc.wantForbidden {
				if rec.Code != http.StatusForbidden {
					t.Fatalf("status = %d, want 403; body: %s", rec.Code, rec.Body.String())
				}
				var response struct {
					Code string `json:"code"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
					t.Fatalf("unmarshal forbidden response: %v; body: %s", err, rec.Body.String())
				}
				if response.Code != ErrFlushMeshSyncForbiddenCode {
					t.Fatalf("error code = %q, want %q", response.Code, ErrFlushMeshSyncForbiddenCode)
				}
				if provider.lookupCalls != 0 {
					t.Fatalf("connection lookup calls = %d, want 0 before 403", provider.lookupCalls)
				}
				return
			}

			if rec.Code != http.StatusNotFound {
				t.Fatalf("status = %d, want 404 after authorization; body: %s", rec.Code, rec.Body.String())
			}
			if provider.lookupCalls != 1 {
				t.Fatalf("connection lookup calls = %d, want 1 after authorization", provider.lookupCalls)
			}
		})
	}
}

func TestPerformConnectionAction_FlushMeshsync_LocalProviderExempt(t *testing.T) {
	tests := []struct {
		name string
		user *models.User
	}{
		{
			name: "nil caller",
			user: nil,
		},
		{
			name: "non-admin caller",
			user: resetTestUser(t, `{"roleNames":["user"]}`),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newConnectionActionTestHandler(t)
			provider := newControllersConfigFakeProvider()

			connID := uuid.Must(uuid.NewV4())
			req := httptest.NewRequest(
				http.MethodPost,
				"/api/integrations/connections/"+connID.String()+"/actions",
				strings.NewReader(`{"action":"flushMeshsync"}`),
			)
			req = mux.SetURLVars(req, map[string]string{
				"connectionId": connID.String(),
			})

			rec := httptest.NewRecorder()
			h.PerformConnectionAction(rec, req, nil, tc.user, provider)

			if rec.Code != http.StatusNotFound {
				t.Fatalf(
					"status = %d, want 404 after local-provider authorization; body: %s",
					rec.Code,
					rec.Body.String(),
				)
			}
		})
	}
}

func TestPerformConnectionAction_UnsupportedAction(t *testing.T) {
	h := newConnectionActionTestHandler(t)

	connID := uuid.Must(uuid.NewV4())
	req := httptest.NewRequest(http.MethodPost, "/api/integrations/connections/"+connID.String()+"/actions",
		strings.NewReader(`{"action":"noSuchAction"}`))
	req = mux.SetURLVars(req, map[string]string{"connectionId": connID.String()})
	rec := httptest.NewRecorder()

	h.PerformConnectionAction(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, nil)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 for unsupported action; body: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "unsupported connection action") {
		t.Fatalf("expected unsupported-action message, got: %s", rec.Body.String())
	}
}

func TestPerformConnectionAction_MalformedBody(t *testing.T) {
	h := newConnectionActionTestHandler(t)

	connID := uuid.Must(uuid.NewV4())
	req := httptest.NewRequest(http.MethodPost, "/api/integrations/connections/"+connID.String()+"/actions",
		strings.NewReader(`{not json`))
	req = mux.SetURLVars(req, map[string]string{"connectionId": connID.String()})
	rec := httptest.NewRecorder()

	h.PerformConnectionAction(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, nil)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 for malformed body; body: %s", rec.Code, rec.Body.String())
	}
}

// lockedEventsProvider records persisted events under a mutex: the mode-change
// handler persists from two goroutines, and the controllers-config fake's
// unsynchronized slice would otherwise be reported by the race detector.
type lockedEventsProvider struct {
	*controllersConfigFakeProvider
	mu        sync.Mutex
	persisted []events.Event
}

func (p *lockedEventsProvider) PersistEvent(event events.Event, _ string) (models.PersistedEvent, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.persisted = append(p.persisted, event)
	return models.PersistedEvent{Event: &event, Disposition: models.EventCreated}, nil
}

func (p *lockedEventsProvider) snapshot() []events.Event {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]events.Event(nil), p.persisted...)
}

// A mode change whose redeploy fails must emit only an error event.
// Publishing an informational success event before reconciliation completes
// would incorrectly report success for a failed redeploy.
func TestSetMeshsyncMode_FailedRedeployEmitsOnlyErrorEvent(t *testing.T) {
	const failed = "MeshSync mode saved as 'embedded' but redeploy failed"

	for i := 0; i < 50; i++ {
		h, fake := newControllersConfigTestHandler(t)
		h.ConnectionToStateMachineInstanceTracker = &machines.ConnectionToStateMachineInstanceTracker{
			ConnectToInstanceMap: map[core.Uuid]*machines.StateMachine{},
		}
		provider := &lockedEventsProvider{controllersConfigFakeProvider: fake}
		connID := seedKubernetesConnection(fake, nil)
		user := testUser()
		sub, unsubscribe := h.config.EventBroadcaster.Subscribe(user.ID)

		req := httptest.NewRequest(http.MethodPost, "/api/integrations/connections/"+connID.String()+"/actions",
			strings.NewReader(`{"action":"setMeshsyncMode","mode":"embedded"}`))
		req = withToken(mux.SetURLVars(req, map[string]string{"connectionId": connID.String()}))
		rec := httptest.NewRecorder()
		h.PerformConnectionAction(rec, req, nil, user, provider)
		if rec.Code != http.StatusOK {
			unsubscribe()
			t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
		}

		var broadcast *events.Event
		select {
		case msg := <-sub:
			var ok bool
			broadcast, ok = msg.(*events.Event)
			if !ok {
				unsubscribe()
				t.Fatalf("broadcast message has type %T, want *events.Event", msg)
			}
		case <-time.After(2 * time.Second):
			unsubscribe()
			t.Fatal("timed out waiting for redeploy error event")
		}
		unsubscribe()

		if broadcast.Severity != events.Error || !strings.HasPrefix(broadcast.Description, failed) {
			t.Fatalf("unexpected broadcast event: severity=%s description=%q", broadcast.Severity, broadcast.Description)
		}

		var persisted []events.Event
		for deadline := time.Now().Add(2 * time.Second); len(persisted) < 1 && time.Now().Before(deadline); {
			persisted = provider.snapshot()
			time.Sleep(time.Millisecond)
		}
		if len(persisted) != 1 {
			t.Fatalf("persisted %d events, want exactly 1 error event", len(persisted))
		}
		if persisted[0].Severity != events.Error || !strings.HasPrefix(persisted[0].Description, failed) {
			t.Fatalf("unexpected persisted event: severity=%s description=%q", persisted[0].Severity, persisted[0].Description)
		}
		if broadcast.OperationID != persisted[0].OperationID {
			t.Errorf("broadcast and persisted error events have different OperationIDs: %s vs %s",
				broadcast.OperationID, persisted[0].OperationID)
		}
	}
}

// A disconnected connection skips mode reconciliation and must not emit a
// success event for work that was not performed.
func TestSetMeshsyncMode_DisconnectedSkipsSuccessEvent(t *testing.T) {
	s := newTrackedControllersConfigTestSetup(t, connections.MeshsyncDeploymentModeEmbedded)
	s.machineCtx.SetDisconnected(true)

	sub, unsubscribe := s.handler.config.EventBroadcaster.Subscribe(s.userID)
	defer unsubscribe()

	req := httptest.NewRequest(http.MethodPost, "/api/integrations/connections/"+s.connID.String()+"/actions",
		strings.NewReader(`{"action":"setMeshsyncMode","mode":"operator"}`))
	req = withToken(mux.SetURLVars(req, map[string]string{"connectionId": s.connID.String()}))
	rec := httptest.NewRecorder()

	s.handler.PerformConnectionAction(rec, req, nil, &models.User{ID: s.userID}, s.provider)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}

	select {
	case event := <-sub:
		t.Fatalf("unexpected event for disconnected mode reconciliation: severity=%s description=%q",
			event.(*events.Event).Severity, event.(*events.Event).Description)
	case <-time.After(2 * time.Second):
	}

	if persisted := s.provider.snapshot(); len(persisted) != 0 {
		t.Fatalf("persisted %d events for disconnected mode reconciliation, want 0", len(persisted))
	}
}

// Settings saved in embedded mode have to reach the cluster when the connection
// moves to operator mode, without saving them again.
func TestSetMeshsyncMode_AppliesSavedSettingsInOperatorMode(t *testing.T) {
	for _, tt := range []struct {
		from, to  connections.MeshsyncDeploymentMode
		wantApply bool
	}{
		{connections.MeshsyncDeploymentModeEmbedded, connections.MeshsyncDeploymentModeOperator, true},
		{connections.MeshsyncDeploymentModeOperator, connections.MeshsyncDeploymentModeEmbedded, false},
	} {
		t.Run(string(tt.to), func(t *testing.T) {
			s := newTrackedControllersConfigTestSetup(t, tt.from)
			s.machineCtx.OperatorTracker = models.NewOperatorTracker(true)
			s.provider.stored[s.connID].Metadata[connections.ControllersConfigMetadataKey] = `{"meshsync":{"outputNamespaces":["team-a"]}}`
			applied := make(chan *controllersconfig.MesheryControllersConfig, 1)
			s.handler.applyControllersConfigToCluster = func(_ context.Context, _ logger.Handler, _ *mesherykube.Client, merged *controllersconfig.MesheryControllersConfig) (*models.ControllersConfigApplyResult, error) {
				applied <- merged
				return &models.ControllersConfigApplyResult{}, nil
			}
			sub, unsubscribe := s.handler.config.EventBroadcaster.Subscribe(s.userID)
			defer unsubscribe()

			req := httptest.NewRequest(http.MethodPost, "/api/integrations/connections/"+s.connID.String()+"/actions",
				strings.NewReader(`{"action":"setMeshsyncMode","mode":"`+string(tt.to)+`"}`))
			req = withToken(mux.SetURLVars(req, map[string]string{"connectionId": s.connID.String()}))
			rec := httptest.NewRecorder()
			s.handler.PerformConnectionAction(rec, req, nil, &models.User{ID: s.userID}, s.provider)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
			}

			// The settings are applied right after the switch reports success.
			select {
			case msg := <-sub:
				event, ok := msg.(*events.Event)
				if !ok {
					t.Fatalf("broadcast %T, want an event", msg)
				}
				if event.Severity != events.Informational || !strings.Contains(event.Description, "mode changed") {
					t.Fatalf("event = %s %q, want the successful mode switch", event.Severity, event.Description)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the mode switch did not finish")
			}
			if !tt.wantApply {
				select {
				case <-applied:
					t.Fatal("embedded mode wrote settings to the cluster")
				case <-time.After(100 * time.Millisecond):
				}
				return
			}
			select {
			case merged := <-applied:
				if merged.Meshsync == nil || len(merged.Meshsync.OutputNamespaces) != 1 || merged.Meshsync.OutputNamespaces[0] != "team-a" {
					t.Fatalf("applied %+v, want the saved output namespace", merged.Meshsync)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the saved settings were not applied after the switch to operator mode")
			}
		})
	}
}

// saveDuringSwitchProvider saves newer settings while the mode switch reports
// its success, which is before the switch applies the settings.
type saveDuringSwitchProvider struct {
	*lockedEventsProvider
	connID core.Uuid
	saved  sync.Once
}

func (p *saveDuringSwitchProvider) PersistEvent(event events.Event, token string) (models.PersistedEvent, error) {
	p.saved.Do(func() {
		p.stored[p.connID].Metadata[connections.ControllersConfigMetadataKey] = `{"meshsync":{"deploymentMode":"operator","outputNamespaces":["team-b"]}}`
	})
	return p.lockedEventsProvider.PersistEvent(event, token)
}

func TestSetMeshsyncMode_AppliesSettingsSavedDuringTheSwitch(t *testing.T) {
	s := newTrackedControllersConfigTestSetup(t, connections.MeshsyncDeploymentModeEmbedded)
	s.machineCtx.OperatorTracker = models.NewOperatorTracker(true)
	s.provider.stored[s.connID].Metadata[connections.ControllersConfigMetadataKey] = `{"meshsync":{"outputNamespaces":["team-a"]}}`
	applied := make(chan *controllersconfig.MesheryControllersConfig, 1)
	s.handler.applyControllersConfigToCluster = func(_ context.Context, _ logger.Handler, _ *mesherykube.Client, merged *controllersconfig.MesheryControllersConfig) (*models.ControllersConfigApplyResult, error) {
		applied <- merged
		return &models.ControllersConfigApplyResult{}, nil
	}

	req := httptest.NewRequest(http.MethodPost, "/api/integrations/connections/"+s.connID.String()+"/actions",
		strings.NewReader(`{"action":"setMeshsyncMode","mode":"operator"}`))
	req = withToken(mux.SetURLVars(req, map[string]string{"connectionId": s.connID.String()}))
	rec := httptest.NewRecorder()
	s.handler.PerformConnectionAction(rec, req, nil, &models.User{ID: s.userID},
		&saveDuringSwitchProvider{lockedEventsProvider: s.provider, connID: s.connID})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}

	select {
	case merged := <-applied:
		if merged.Meshsync == nil || len(merged.Meshsync.OutputNamespaces) != 1 || merged.Meshsync.OutputNamespaces[0] != "team-b" {
			t.Fatalf("applied %+v, want the settings saved during the switch", merged.Meshsync)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the settings were not applied after the switch to operator mode")
	}
}

// A caller can hold metadata from before a newer save. The cluster has to get
// what is saved, and nothing when that can't be read.
func TestApplyControllersConfigToConnection_WritesWhatIsSavedNow(t *testing.T) {
	stale := core.Map{connections.ControllersConfigMetadataKey: `{"meshsync":{"deploymentMode":"operator","outputNamespaces":["team-a"]}}`}
	for name, readable := range map[string]bool{"newer save": true, "connection can't be read": false} {
		t.Run(name, func(t *testing.T) {
			s := newTrackedControllersConfigTestSetup(t, connections.MeshsyncDeploymentModeOperator)
			s.machineCtx.OperatorTracker = models.NewOperatorTracker(true)
			s.provider.stored[s.connID].Metadata[connections.ControllersConfigMetadataKey] = `{"meshsync":{"deploymentMode":"operator","outputNamespaces":["team-b"]}}`
			if !readable {
				delete(s.provider.stored, s.connID)
			}
			var applied []*controllersconfig.MesheryControllersConfig
			s.handler.applyControllersConfigToCluster = func(_ context.Context, _ logger.Handler, _ *mesherykube.Client, merged *controllersconfig.MesheryControllersConfig) (*models.ControllersConfigApplyResult, error) {
				applied = append(applied, merged)
				return &models.ControllersConfigApplyResult{}, nil
			}
			s.handler.applyControllersConfigToConnection(context.Background(), s.connID, stale, "test-token", s.userID, s.provider, s.newEventBuilder())

			persisted := s.provider.snapshot()
			if len(persisted) != 1 {
				t.Fatalf("events = %+v, want one", persisted)
			}
			if !readable {
				if len(applied) != 0 || persisted[0].Severity != events.Error {
					t.Fatalf("applied %d times with event %q, want no apply and an error", len(applied), persisted[0].Description)
				}
				return
			}
			if len(applied) != 1 || applied[0].Meshsync == nil || len(applied[0].Meshsync.OutputNamespaces) != 1 || applied[0].Meshsync.OutputNamespaces[0] != "team-b" {
				t.Fatalf("applied %+v, want the saved output namespace", applied)
			}
		})
	}
}

// The operator chart version has to come from the saved settings too, or an apply
// that set off before a newer save puts the older version back.
func TestApplyControllersConfigToConnection_ReconcilesTheSavedChartVersion(t *testing.T) {
	version := func(v string) string {
		return `{"operator":{"version":"` + v + `"},"meshsync":{"deploymentMode":"operator"}}`
	}
	s := newTrackedControllersConfigTestSetup(t, connections.MeshsyncDeploymentModeOperator)
	s.provider.stored[s.connID].Metadata[connections.ControllersConfigMetadataKey] = version("v99.0.2")
	s.handler.applyControllersConfigToCluster = func(context.Context, logger.Handler, *mesherykube.Client, *controllersconfig.MesheryControllersConfig) (*models.ControllersConfigApplyResult, error) {
		return &models.ControllersConfigApplyResult{}, nil
	}
	s.handler.applyControllersConfigToConnection(context.Background(), s.connID,
		core.Map{connections.ControllersConfigMetadataKey: version("v99.0.1")}, "test-token", s.userID, s.provider, s.newEventBuilder())

	// The version is not published and the cluster is unreachable, so the attempt
	// is reported as failed, with the version it was for.
	persisted := s.provider.snapshot()
	if len(persisted) == 0 || persisted[0].Metadata["operatorChartVersion"] != "v99.0.2" {
		t.Fatalf("events = %+v, want an attempt to deploy the saved version", persisted)
	}
}

// readHookProvider runs onRead whenever a connection is read.
type readHookProvider struct {
	*lockedEventsProvider
	onRead func()
}

func (p *readHookProvider) GetConnectionByID(token string, id core.Uuid) (*connections.Connection, int, error) {
	p.onRead()
	return p.lockedEventsProvider.GetConnectionByID(token, id)
}

// A reconnect during the read starts a new session. The apply of the old one
// must not touch the operator chart, or anything else, on its cluster.
func TestApplyControllersConfigToConnection_SkipsTheChartAfterAReconnect(t *testing.T) {
	s := newTrackedControllersConfigTestSetup(t, connections.MeshsyncDeploymentModeOperator)
	saved := core.Map{connections.ControllersConfigMetadataKey: `{"operator":{"version":"v99.0.2"},"meshsync":{"deploymentMode":"operator"}}`}
	s.provider.stored[s.connID].Metadata = saved
	s.handler.applyControllersConfigToCluster = func(context.Context, logger.Handler, *mesherykube.Client, *controllersconfig.MesheryControllersConfig) (*models.ControllersConfigApplyResult, error) {
		t.Error("the apply of the old session wrote to the cluster")
		return &models.ControllersConfigApplyResult{}, nil
	}
	reads := 0
	provider := &readHookProvider{lockedEventsProvider: s.provider, onRead: func() {
		reads++
		s.machineCtx.SetDisconnected(true)
		s.machineCtx.SetDisconnected(false)
	}}
	s.handler.applyControllersConfigToConnection(context.Background(), s.connID, saved, "test-token", s.userID, provider, s.newEventBuilder())

	if reads != 1 {
		t.Fatalf("reads = %d, want 1", reads)
	}
	// An attempt to deploy the chart would have left an error.
	if err := s.machineCtx.MesheryCtrlsHelper.GetOperatorError(); err != nil {
		t.Fatalf("the old session tried to deploy the chart: %v", err)
	}
	if persisted := s.provider.snapshot(); len(persisted) != 0 {
		t.Fatalf("events = %+v, want none", persisted)
	}
}

// An apply that fails before it reaches the cluster must not end the pending
// retry. The retry reads the settings again, so it still brings the newest ones.
func TestApplyControllersConfigToConnection_FailedApplyKeepsThePendingRetry(t *testing.T) {
	s := newTrackedControllersConfigTestSetup(t, connections.MeshsyncDeploymentModeOperator)
	t.Cleanup(s.machineCtx.StopControllersConfigRetry)
	retryPending := func() bool {
		return !reflect.ValueOf(s.machineCtx).Elem().FieldByName("controllersConfigRetry").IsNil()
	}
	pending := func(context.Context, logger.Handler, *mesherykube.Client, *controllersconfig.MesheryControllersConfig) (*models.ControllersConfigApplyResult, error) {
		return &models.ControllersConfigApplyResult{Pending: true}, nil
	}
	if _, err := s.machineCtx.ApplyControllersConfig(context.Background(), s.machineCtx.LifecycleContext(), nil, nil, pending); err != nil {
		t.Fatalf("apply: %v", err)
	}
	if !retryPending() {
		t.Fatal("no retry is pending")
	}

	s.handler.applyControllersConfigToConnection(context.Background(), s.connID,
		core.Map{connections.ControllersConfigMetadataKey: "not json"}, "", s.userID, s.provider,
		func() *events.EventBuilder { return events.NewEvent().ActedUpon(s.connID).FromOwner(s.userID) })
	if !retryPending() {
		t.Fatal("the failed apply ended the pending retry")
	}
}

func TestPerformConnectionAction_NilUser_DoesNotPanic(t *testing.T) {
	h, fake := newControllersConfigTestHandler(t)
	h.ConnectionToStateMachineInstanceTracker = &machines.ConnectionToStateMachineInstanceTracker{
		ConnectToInstanceMap: map[core.Uuid]*machines.StateMachine{},
	}
	connID := seedKubernetesConnection(fake, nil)

	req := httptest.NewRequest(http.MethodPost, "/api/integrations/connections/"+connID.String()+"/actions",
		strings.NewReader(`{"action":"setMeshsyncMode","mode":"operator"}`))
	req = withToken(mux.SetURLVars(req, map[string]string{"connectionId": connID.String()}))
	rec := httptest.NewRecorder()

	h.PerformConnectionAction(rec, req, nil, nil, fake)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}
}

func TestPerformConnectionAction_NilSystemID_DoesNotPanic(t *testing.T) {
	h, fake := newControllersConfigTestHandler(t)
	h.SystemID = nil
	h.ConnectionToStateMachineInstanceTracker = &machines.ConnectionToStateMachineInstanceTracker{
		ConnectToInstanceMap: map[core.Uuid]*machines.StateMachine{},
	}
	connID := seedKubernetesConnection(fake, nil)
	user := testUser()

	req := httptest.NewRequest(http.MethodPost, "/api/integrations/connections/"+connID.String()+"/actions",
		strings.NewReader(`{"action":"setMeshsyncMode","mode":"operator"}`))
	req = withToken(mux.SetURLVars(req, map[string]string{"connectionId": connID.String()}))
	rec := httptest.NewRecorder()

	h.PerformConnectionAction(rec, req, nil, user, fake)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}
}

// connectionActionFlushTestProvider supplies the in-memory database used by
// the flush action while reusing the existing fake connection provider.
type connectionActionFlushTestProvider struct {
	*controllersConfigFakeProvider
	db *database.Handler
}

func (p *connectionActionFlushTestProvider) GetGenericPersister() *database.Handler {
	return p.db
}

func TestPerformConnectionAction_FlushMeshsync_DisconnectedDoesNotDeleteCache(t *testing.T) {
	gdb, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	sqlDB, err := gdb.DB()
	if err != nil {
		t.Fatalf("failed to get SQL database: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })

	db := &database.Handler{DB: gdb}
	if err := db.AutoMigrate(
		&meshsyncmodel.KubernetesKeyValue{},
		&meshsyncmodel.KubernetesResource{},
		&meshsyncmodel.KubernetesResourceSpec{},
		&meshsyncmodel.KubernetesResourceStatus{},
		&meshsyncmodel.KubernetesResourceObjectMeta{},
	); err != nil {
		t.Fatalf("failed to migrate MeshSync tables: %v", err)
	}

	serverID := uuid.Must(uuid.NewV4())
	resourceID := uuid.Must(uuid.NewV4()).String()
	resource := &meshsyncmodel.KubernetesResource{
		ID:         resourceID,
		ClusterID:  serverID.String(),
		Kind:       "Service",
		APIVersion: "v1",
	}
	if err := db.Create(resource).Error; err != nil {
		t.Fatalf("failed to seed MeshSync resource: %v", err)
	}

	baseProvider := newControllersConfigFakeProvider()
	connectionID := seedKubernetesConnection(baseProvider, nil)
	provider := &connectionActionFlushTestProvider{
		controllersConfigFakeProvider: baseProvider,
		db:                            db,
	}

	h := newConnectionActionTestHandler(t)
	machine, err := k8smachine.New(connectionID.String(), uuid.Must(uuid.NewV4()), h.log)
	if err != nil {
		t.Fatalf("failed to create Kubernetes state machine: %v", err)
	}
	machine.Context = &k8smachine.MachineCtx{
		K8sContext: models.K8sContext{
			ID:                 "test-context",
			KubernetesServerID: &serverID,
		},
	}

	_, _, err = (&k8smachine.DisconnectAction{}).Execute(
		context.Background(), machine.GetContext(), nil,
	)
	if err != nil {
		t.Fatalf("failed to mark machine disconnected: %v", err)
	}

	h.ConnectionToStateMachineInstanceTracker = &machines.ConnectionToStateMachineInstanceTracker{
		ConnectToInstanceMap: make(map[core.Uuid]*machines.StateMachine),
	}
	h.ConnectionToStateMachineInstanceTracker.Add(connectionID, machine)

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/integrations/connections/"+connectionID.String()+"/actions",
		strings.NewReader(`{"action":"flushMeshsync"}`),
	)
	req = mux.SetURLVars(req, map[string]string{"connectionId": connectionID.String()})
	rec := httptest.NewRecorder()

	h.PerformConnectionAction(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, provider)

	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409; body: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "disconnected") {
		t.Errorf("expected disconnected error, got: %s", rec.Body.String())
	}

	var count int64
	if err := db.Model(&meshsyncmodel.KubernetesResource{}).
		Where("cluster_id = ?", serverID.String()).
		Count(&count).Error; err != nil {
		t.Fatalf("failed to count cached MeshSync resources: %v", err)
	}
	if count != 1 {
		t.Errorf("cached MeshSync resource count = %d, want 1; disconnected flush must not delete cache", count)
	}
}

func TestPerformConnectionAction_FlushMeshsync_MissingServerIDReturnsError(t *testing.T) {
	baseProvider := newControllersConfigFakeProvider()
	connectionID := seedKubernetesConnection(baseProvider, nil)
	provider := &connectionActionFlushTestProvider{
		controllersConfigFakeProvider: baseProvider,
	}

	h := newConnectionActionTestHandler(t)
	machine, err := k8smachine.New(connectionID.String(), uuid.Must(uuid.NewV4()), h.log)
	if err != nil {
		t.Fatalf("failed to create Kubernetes state machine: %v", err)
	}
	machine.Context = &k8smachine.MachineCtx{
		K8sContext: models.K8sContext{
			ID: "test-context",
		},
	}
	h.ConnectionToStateMachineInstanceTracker = &machines.ConnectionToStateMachineInstanceTracker{
		ConnectToInstanceMap: make(map[core.Uuid]*machines.StateMachine),
	}
	h.ConnectionToStateMachineInstanceTracker.Add(connectionID, machine)

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/integrations/connections/"+connectionID.String()+"/actions",
		strings.NewReader(`{"action":"flushMeshsync"}`),
	)
	req = withToken(mux.SetURLVars(req, map[string]string{"connectionId": connectionID.String()}))
	rec := httptest.NewRecorder()

	user := resetTestUser(t, `{"roleNames":["workspace admin"]}`)
	h.PerformConnectionAction(rec, req, nil, user, provider)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 for missing Kubernetes server ID; body: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "Kubernetes server ID is missing") {
		t.Fatalf("expected missing server ID error, got: %s", rec.Body.String())
	}
}

func TestPerformConnectionAction_FlushMeshsync_NilHandlerPreservesCache(t *testing.T) {
	gdb, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	sqlDB, err := gdb.DB()
	if err != nil {
		t.Fatalf("failed to get SQL database: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })

	db := &database.Handler{DB: gdb}
	if err := db.AutoMigrate(
		&meshsyncmodel.KubernetesKeyValue{},
		&meshsyncmodel.KubernetesResource{},
		&meshsyncmodel.KubernetesResourceSpec{},
		&meshsyncmodel.KubernetesResourceStatus{},
		&meshsyncmodel.KubernetesResourceObjectMeta{},
	); err != nil {
		t.Fatalf("failed to migrate MeshSync tables: %v", err)
	}

	serverID := uuid.Must(uuid.NewV4())
	resource := &meshsyncmodel.KubernetesResource{
		ID:         uuid.Must(uuid.NewV4()).String(),
		ClusterID:  serverID.String(),
		Kind:       "Service",
		APIVersion: "v1",
	}
	if err := db.Create(resource).Error; err != nil {
		t.Fatalf("failed to seed MeshSync resource: %v", err)
	}

	baseProvider := newControllersConfigFakeProvider()
	connectionID := seedKubernetesConnection(baseProvider, nil)
	provider := &connectionActionFlushTestProvider{
		controllersConfigFakeProvider: baseProvider,
		db:                            db,
	}

	h := newConnectionActionTestHandler(t)
	machine, err := k8smachine.New(connectionID.String(), uuid.Must(uuid.NewV4()), h.log)
	if err != nil {
		t.Fatalf("failed to create Kubernetes state machine: %v", err)
	}

	mesheryCtrlsHelper := models.NewMesheryControllersHelper(
		h.log,
		controllers.OperatorDeploymentConfig{},
		nil,
		nil,
		nil,
		nil,
	)
	machine.Context = &k8smachine.MachineCtx{
		K8sContext: models.K8sContext{
			ID:                 "test-context",
			KubernetesServerID: &serverID,
		},
		MesheryCtrlsHelper: mesheryCtrlsHelper,
	}

	h.ConnectionToStateMachineInstanceTracker = &machines.ConnectionToStateMachineInstanceTracker{
		ConnectToInstanceMap: make(map[core.Uuid]*machines.StateMachine),
	}
	h.ConnectionToStateMachineInstanceTracker.Add(connectionID, machine)

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/integrations/connections/"+connectionID.String()+"/actions",
		strings.NewReader(`{"action":"flushMeshsync"}`),
	)
	req = mux.SetURLVars(req, map[string]string{"connectionId": connectionID.String()})
	rec := httptest.NewRecorder()

	h.PerformConnectionAction(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, provider)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 for nil MeshSync handler; body: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "MeshSync data handler is not initialized") {
		t.Errorf("expected resync-failure response, got: %s", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "cached resources were not flushed") {
		t.Errorf("expected response to confirm cached resources were not flushed, got: %s", rec.Body.String())
	}

	var count int64
	if err := db.Model(&meshsyncmodel.KubernetesResource{}).
		Where("cluster_id = ?", serverID.String()).
		Count(&count).Error; err != nil {
		t.Fatalf("failed to count cached MeshSync resources: %v", err)
	}
	if count != 1 {
		t.Errorf("cached MeshSync resource count = %d, want 1; nil-handler flush must preserve cache", count)
	}
}

type nilConnectionByIDProvider struct {
	*controllersConfigFakeProvider
	statusCode int
	err        error
}

func (p *nilConnectionByIDProvider) GetConnectionByID(_ string, _ core.Uuid) (*connections.Connection, int, error) {
	return nil, p.statusCode, p.err
}

func TestPerformConnectionAction_NilConnectionOrError_DoesNotPanic(t *testing.T) {
	tests := []struct {
		name       string
		body       string
		statusCode int
		err        error
		withLogger bool
		wantStatus int
	}{
		{
			name:       "setMeshsyncMode 404 with nil error",
			body:       `{"action":"setMeshsyncMode","mode":"operator"}`,
			statusCode: http.StatusNotFound,
			withLogger: true,
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "setMeshsyncMode 200 with nil connection and nil error normalizes to 404",
			body:       `{"action":"setMeshsyncMode","mode":"operator"}`,
			statusCode: http.StatusOK,
			withLogger: false,
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "flushMeshsync 404 with nil error",
			body:       `{"action":"flushMeshsync"}`,
			statusCode: http.StatusNotFound,
			withLogger: true,
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "flushMeshsync zero status with provider error normalizes to 500",
			body:       `{"action":"flushMeshsync"}`,
			statusCode: 0,
			err:        stderrors.New("backend unreachable"),
			withLogger: false,
			wantStatus: http.StatusInternalServerError,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := &Handler{config: &models.HandlerConfig{}}
			if tc.withLogger {
				h.log = newTestLogger(t)
			}
			provider := &nilConnectionByIDProvider{
				controllersConfigFakeProvider: newControllersConfigFakeProvider(),
				statusCode:                    tc.statusCode,
				err:                           tc.err,
			}

			connID := uuid.Must(uuid.NewV4())
			req := httptest.NewRequest(
				http.MethodPost,
				"/api/integrations/connections/"+connID.String()+"/actions",
				strings.NewReader(tc.body),
			)
			req = withToken(mux.SetURLVars(req, map[string]string{"connectionId": connID.String()}))
			rec := httptest.NewRecorder()

			h.PerformConnectionAction(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, provider)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d; body: %s", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), ErrFailToSaveCode) {
				t.Errorf("expected response body to contain %s, got: %s", ErrFailToSaveCode, rec.Body.String())
			}
		})
	}
}
