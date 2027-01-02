package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshery/server/machines/kubernetes"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/schemas/models/core"
	connectionv1beta3 "github.com/meshery/schemas/models/v1beta3/connection"
)

func TestProcessConnectionRegistrationReturnsErrorWhenRegistryLookupFails(t *testing.T) {
	rm, db := newTestRegistryManager(t)

	// Simulate a registry database failure.
	if err := db.DBClose(); err != nil {
		t.Fatalf("close registry database: %v", err)
	}

	systemID := uuid.Must(uuid.NewV4())
	h := &Handler{
		log:             newTestLogger(t),
		SystemID:        &systemID,
		registryManager: rm,
	}

	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	provider := &models.DefaultLocalProvider{}

	body, err := json.Marshal(connectionv1beta3.ConnectionRegistrationEvent{
		Kind:   "github",
		Status: connectionv1beta3.ConnectionRegistrationEventStatusInitialize,
	})
	if err != nil {
		t.Fatalf("marshal registration event: %v", err)
	}

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/integrations/connections/register",
		bytes.NewReader(body),
	)
	rec := httptest.NewRecorder()

	h.ProcessConnectionRegistration(rec, req, nil, user, provider)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf(
			"status = %d, want %d; body: %s",
			rec.Code,
			http.StatusInternalServerError,
			rec.Body.String(),
		)
	}
}

func TestProcessConnectionRegistration_KubernetesKindWithoutContextReturnsGetContextError(t *testing.T) {
	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: filepath.Join(t.TempDir(), "test.db")})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.DBClose() })
	if err := db.AutoMigrate(connections.Connection{}, events.Event{}, models.Credential{}, models.K8sContext{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	systemID := uuid.Must(uuid.NewV4())
	h := &Handler{
		config:   &models.HandlerConfig{EventBroadcaster: &models.Broadcast{}},
		log:      newTestLogger(t),
		SystemID: &systemID,
		ConnectionToStateMachineInstanceTracker: &machines.ConnectionToStateMachineInstanceTracker{
			ConnectToInstanceMap: make(map[core.Uuid]*machines.StateMachine),
		},
	}
	provider := &models.DefaultLocalProvider{
		ConnectionPersister:        &models.ConnectionPersister{DB: &db},
		EventsPersister:            &models.EventsPersister{DB: &db},
		MesheryK8sContextPersister: &models.MesheryK8sContextPersister{DB: &db},
		GenericPersister:           &db,
	}

	id := core.Uuid(uuid.Must(uuid.NewV4()))
	body, err := json.Marshal(connectionv1beta3.ConnectionRegistrationEvent{
		ID:                         &id,
		Kind:                       "kubernetes",
		Name:                       "my-k8s",
		Status:                     connectionv1beta3.ConnectionRegistrationEventStatusRegister,
		SkipCredentialVerification: true,
	})
	if err != nil {
		t.Fatalf("marshal registration event: %v", err)
	}
	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	ctx := context.WithValue(context.Background(), models.UserCtxKey, user)
	ctx = context.WithValue(ctx, models.SystemIDKey, h.SystemID)
	req := httptest.NewRequest(http.MethodPost, "/api/integrations/connections/register", bytes.NewReader(body)).WithContext(ctx)
	rec := httptest.NewRecorder()

	h.ProcessConnectionRegistration(rec, req, nil, user, provider)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusInternalServerError, rec.Body.String())
	}
	var resp map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal error response: %v", err)
	}
	code, _ := resp["code"].(string)
	if code != ErrGetK8sContextsCode {
		t.Fatalf("expected error code %s (ErrGetK8sContexts), got %s; body = %s", ErrGetK8sContextsCode, code, rec.Body.String())
	}
}

type trackerReuseAction struct {
	executed bool
}

func (a *trackerReuseAction) ExecuteOnEntry(ctx context.Context, machineCtx interface{}, data interface{}) (machines.EventType, *events.Event, error) {
	return machines.NoOp, nil, nil
}

func (a *trackerReuseAction) Execute(ctx context.Context, machineCtx interface{}, data interface{}) (machines.EventType, *events.Event, error) {
	a.executed = true
	return machines.NoOp, nil, nil
}

func (a *trackerReuseAction) ExecuteOnExit(ctx context.Context, machineCtx interface{}, data interface{}) (machines.EventType, *events.Event, error) {
	return machines.NoOp, nil, nil
}

func TestProcessConnectionRegistration_KubernetesKindPreExistingTrackerInstance(t *testing.T) {
	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: filepath.Join(t.TempDir(), "test.db")})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.DBClose() })
	if err := db.AutoMigrate(connections.Connection{}, events.Event{}, models.Credential{}, models.K8sContext{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	systemID := uuid.Must(uuid.NewV4())
	tracker := &machines.ConnectionToStateMachineInstanceTracker{
		ConnectToInstanceMap: make(map[core.Uuid]*machines.StateMachine),
	}
	h := &Handler{
		config:                                  &models.HandlerConfig{EventBroadcaster: &models.Broadcast{}},
		log:                                     newTestLogger(t),
		SystemID:                                &systemID,
		ConnectionToStateMachineInstanceTracker: tracker,
	}
	provider := &models.DefaultLocalProvider{
		ConnectionPersister:        &models.ConnectionPersister{DB: &db},
		EventsPersister:            &models.EventsPersister{DB: &db},
		MesheryK8sContextPersister: &models.MesheryK8sContextPersister{DB: &db},
		GenericPersister:           &db,
	}

	id := core.Uuid(uuid.Must(uuid.NewV4()))
	userUUID := uuid.Must(uuid.NewV4())
	// Pre-populate an existing machine in the tracker
	sm, err := kubernetes.New(id.String(), userUUID, h.log)
	if err != nil {
		t.Fatalf("new kubernetes machine: %v", err)
	}
	sm.CurrentState = machines.DISCOVERED
	// Attach a valid machine context
	sm.Context = &kubernetes.MachineCtx{
		K8sContext: models.K8sContext{
			Name:         "test-k8s",
			Server:       "https://127.0.0.1:1",
			ConnectionID: id.String(),
		},
	}
	mockAction := &trackerReuseAction{}
	sm.States[machines.REGISTERED] = machines.State{
		Action: mockAction,
	}
	tracker.Add(id, sm)

	if _, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
		ID: id, Name: "my-k8s", Kind: "kubernetes", Status: connections.DISCOVERED,
	}); err != nil {
		t.Fatalf("save connection: %v", err)
	}

	body, err := json.Marshal(connectionv1beta3.ConnectionRegistrationEvent{
		ID:                         &id,
		Kind:                       "kubernetes",
		Name:                       "my-k8s",
		Status:                     connectionv1beta3.ConnectionRegistrationEventStatusRegister,
		SkipCredentialVerification: true,
	})
	if err != nil {
		t.Fatalf("marshal registration event: %v", err)
	}
	user := &models.User{ID: userUUID}
	ctx := context.WithValue(context.Background(), models.UserCtxKey, user)
	ctx = context.WithValue(ctx, models.SystemIDKey, h.SystemID)
	req := httptest.NewRequest(http.MethodPost, "/api/integrations/connections/register", bytes.NewReader(body)).WithContext(ctx)
	rec := httptest.NewRecorder()

	h.ProcessConnectionRegistration(rec, req, nil, user, provider)

	// Since the machine is already tracked, the handler reuses it without looking up
	// K8sContext from the provider (no context row exists in DB).
	// The tracked machine is reused and no 500 is returned.
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if !mockAction.executed {
		t.Fatal("expected pre-existing tracked machine to be reused and executed")
	}
}

// TestProcessConnectionRegistration_KubernetesKindFreshRegistrationWithPersistedContext verifies
// that a fresh registration without an existing tracker entry resolves the persisted K8sContext
// (via contextId in metadata or connection ID) and successfully initializes the machine context.
func TestProcessConnectionRegistration_KubernetesKindFreshRegistrationWithPersistedContext(t *testing.T) {
	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: filepath.Join(t.TempDir(), "test.db")})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.DBClose() })
	if err := db.AutoMigrate(connections.Connection{}, events.Event{}, models.Credential{}, models.K8sContext{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	systemID := uuid.Must(uuid.NewV4())
	tracker := &machines.ConnectionToStateMachineInstanceTracker{
		ConnectToInstanceMap: make(map[core.Uuid]*machines.StateMachine),
	}
	h := &Handler{
		config:                                  &models.HandlerConfig{EventBroadcaster: &models.Broadcast{}},
		log:                                     newTestLogger(t),
		SystemID:                                &systemID,
		ConnectionToStateMachineInstanceTracker: tracker,
	}
	provider := &models.DefaultLocalProvider{
		ConnectionPersister:        &models.ConnectionPersister{DB: &db},
		EventsPersister:            &models.EventsPersister{DB: &db},
		MesheryK8sContextPersister: &models.MesheryK8sContextPersister{DB: &db},
		GenericPersister:           &db,
	}

	// Persist the K8sContext beforehand (e.g. from kubeconfig discovery/upload)
	ctxID := "persisted-context-id"
	if _, err := provider.MesheryK8sContextPersister.SaveMesheryK8sContext(models.K8sContext{
		ID:     ctxID,
		Name:   "persisted-k8s",
		Server: "https://127.0.0.1:1",
		Cluster: map[string]interface{}{
			"name": "persisted-k8s",
			"cluster": map[string]interface{}{
				"server": "https://127.0.0.1:1",
			},
		},
		Auth: map[string]interface{}{
			"name": "persisted-k8s",
			"user": map[string]interface{}{
				"token": "dummy-token",
			},
		},
	}); err != nil {
		t.Fatalf("save k8s context: %v", err)
	}

	// Fresh registration tracker ID differs from persisted context ID
	trackerID := core.Uuid(uuid.Must(uuid.NewV4()))
	userUUID := uuid.Must(uuid.NewV4())

	if _, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
		ID: trackerID, Name: "my-k8s", Kind: "kubernetes", Status: connections.DISCOVERED,
	}); err != nil {
		t.Fatalf("save connection: %v", err)
	}

	body, err := json.Marshal(connectionv1beta3.ConnectionRegistrationEvent{
		ID:                         &trackerID,
		Kind:                       "kubernetes",
		Name:                       "my-k8s",
		Metadata:                   core.Map{"contextId": ctxID},
		Status:                     connectionv1beta3.ConnectionRegistrationEventStatusRegister,
		SkipCredentialVerification: true,
	})
	if err != nil {
		t.Fatalf("marshal registration event: %v", err)
	}
	user := &models.User{ID: userUUID}
	ctx := context.WithValue(context.Background(), models.UserCtxKey, user)
	ctx = context.WithValue(ctx, models.SystemIDKey, h.SystemID)
	req := httptest.NewRequest(http.MethodPost, "/api/integrations/connections/register", bytes.NewReader(body)).WithContext(ctx)
	rec := httptest.NewRecorder()

	h.ProcessConnectionRegistration(rec, req, nil, user, provider)

	// Context lookup succeeds using Metadata["contextId"], bypassing ErrGetK8sContexts.
	// Machine initializes and executes RegisterAction, reaching unreachable ping test (ErrSendMachineEventCode).
	var resp map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal error response: %v", err)
	}
	code, _ := resp["code"].(string)
	if code == ErrGetK8sContextsCode {
		t.Fatalf("unexpected ErrGetK8sContexts error: %s", rec.Body.String())
	}
	if code == machines.ErrAssetMachineCtxCode {
		t.Fatalf("unexpected ErrAssetMachineCtxCode error: %s", rec.Body.String())
	}
	if code != ErrSendMachineEventCode {
		t.Fatalf("expected error code %s (ErrSendMachineEventCode), got %s; body = %s", ErrSendMachineEventCode, code, rec.Body.String())
	}
	// Verify that the machine was added to the tracker
	if _, ok := tracker.Get(trackerID); !ok {
		t.Fatal("expected newly initialized machine to be registered in tracker")
	}
}

// TestProcessConnectionRegistration_KubernetesKindResolvesContextByConnectionIDLink verifies
// that if Metadata does not contain contextId, the context is looked up via its ConnectionID link.
func TestProcessConnectionRegistration_KubernetesKindResolvesContextByConnectionIDLink(t *testing.T) {
	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: filepath.Join(t.TempDir(), "test.db")})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.DBClose() })
	if err := db.AutoMigrate(connections.Connection{}, events.Event{}, models.Credential{}, models.K8sContext{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	systemID := uuid.Must(uuid.NewV4())
	tracker := &machines.ConnectionToStateMachineInstanceTracker{
		ConnectToInstanceMap: make(map[core.Uuid]*machines.StateMachine),
	}
	h := &Handler{
		config:                                  &models.HandlerConfig{EventBroadcaster: &models.Broadcast{}},
		log:                                     newTestLogger(t),
		SystemID:                                &systemID,
		ConnectionToStateMachineInstanceTracker: tracker,
	}
	provider := &models.DefaultLocalProvider{
		ConnectionPersister:        &models.ConnectionPersister{DB: &db},
		EventsPersister:            &models.EventsPersister{DB: &db},
		MesheryK8sContextPersister: &models.MesheryK8sContextPersister{DB: &db},
		GenericPersister:           &db,
	}

	trackerID := core.Uuid(uuid.Must(uuid.NewV4()))
	userUUID := uuid.Must(uuid.NewV4())

	// Persist the K8sContext with an MD5-like ID, linked by ConnectionID = trackerID
	if _, err := provider.MesheryK8sContextPersister.SaveMesheryK8sContext(models.K8sContext{
		ID:           "e10d308c2bb4418199bb446f189b418e",
		ConnectionID: trackerID.String(),
		Name:         "linked-k8s",
		Server:       "https://127.0.0.1:1",
		Cluster: map[string]interface{}{
			"name": "linked-k8s",
			"cluster": map[string]interface{}{
				"server": "https://127.0.0.1:1",
			},
		},
		Auth: map[string]interface{}{
			"name": "linked-k8s",
			"user": map[string]interface{}{
				"token": "dummy-token",
			},
		},
	}); err != nil {
		t.Fatalf("save k8s context: %v", err)
	}

	if _, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
		ID: trackerID, Name: "linked-k8s", Kind: "kubernetes", Status: connections.DISCOVERED,
	}); err != nil {
		t.Fatalf("save connection: %v", err)
	}

	// Payload contains NO contextId in metadata; must resolve by trackerID (ConnectionID link)
	body, err := json.Marshal(connectionv1beta3.ConnectionRegistrationEvent{
		ID:                         &trackerID,
		Kind:                       "kubernetes",
		Name:                       "linked-k8s",
		Status:                     connectionv1beta3.ConnectionRegistrationEventStatusRegister,
		SkipCredentialVerification: true,
	})
	if err != nil {
		t.Fatalf("marshal registration event: %v", err)
	}
	user := &models.User{ID: userUUID}
	ctx := context.WithValue(context.Background(), models.UserCtxKey, user)
	ctx = context.WithValue(ctx, models.SystemIDKey, h.SystemID)
	req := httptest.NewRequest(http.MethodPost, "/api/integrations/connections/register", bytes.NewReader(body)).WithContext(ctx)
	rec := httptest.NewRecorder()

	h.ProcessConnectionRegistration(rec, req, nil, user, provider)

	var resp map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal error response: %v", err)
	}
	code, _ := resp["code"].(string)
	if code == ErrGetK8sContextsCode {
		t.Fatalf("unexpected ErrGetK8sContexts error: %s", rec.Body.String())
	}
	if code != ErrSendMachineEventCode {
		t.Fatalf("expected error code %s (ErrSendMachineEventCode), got %s; body = %s", ErrSendMachineEventCode, code, rec.Body.String())
	}
	if _, ok := tracker.Get(trackerID); !ok {
		t.Fatal("expected newly initialized machine to be registered in tracker")
	}
}

// TestDefaultLocalProvider_GetK8sContextDisambiguatesExactFromNormalizedID verifies that
// GetK8sContext prioritizes exact ID match so that an ID with dashes like "foo-bar" does not
// inadvertently select "foobar".
func TestDefaultLocalProvider_GetK8sContextDisambiguatesExactFromNormalizedID(t *testing.T) {
	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: filepath.Join(t.TempDir(), "test.db")})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.DBClose() })
	if err := db.AutoMigrate(models.K8sContext{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	persister := &models.MesheryK8sContextPersister{DB: &db}
	provider := &models.DefaultLocalProvider{
		MesheryK8sContextPersister: persister,
	}

	ctxDashed := models.K8sContext{
		ID:     "foo-bar",
		Name:   "dashed-context",
		Server: "https://10.0.0.1",
	}
	ctxNormalized := models.K8sContext{
		ID:     "foobar",
		Name:   "normalized-context",
		Server: "https://10.0.0.2",
	}
	if err := db.Create(&ctxDashed).Error; err != nil {
		t.Fatalf("create dashed: %v", err)
	}
	if err := db.Create(&ctxNormalized).Error; err != nil {
		t.Fatalf("create normalized: %v", err)
	}

	res, err := provider.GetK8sContext("", "foo-bar")
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	if res.ID != "foo-bar" || res.Server != "https://10.0.0.1" {
		t.Fatalf("expected exact context foo-bar (https://10.0.0.1), got ID %s (server %s)", res.ID, res.Server)
	}
}

type mockRemoteProviderForRegistration struct {
	*models.DefaultLocalProvider
	receivedLookupID string
}

func (m *mockRemoteProviderForRegistration) GetProviderType() models.ProviderType {
	return models.RemoteProviderType
}

func (m *mockRemoteProviderForRegistration) GetK8sContext(token, connectionID string) (models.K8sContext, error) {
	m.receivedLookupID = connectionID
	return m.DefaultLocalProvider.GetK8sContext(token, connectionID)
}

// TestProcessConnectionRegistration_RemoteProviderUsesConnectionUUIDEvenWithMetadataContextID verifies
// that when the provider is a RemoteProvider, the registration handler uses the connection UUID rather
// than passing a non-UUID contextId from metadata.
func TestProcessConnectionRegistration_RemoteProviderUsesConnectionUUIDEvenWithMetadataContextID(t *testing.T) {
	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: filepath.Join(t.TempDir(), "test.db")})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.DBClose() })
	if err := db.AutoMigrate(connections.Connection{}, events.Event{}, models.Credential{}, models.K8sContext{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	systemID := uuid.Must(uuid.NewV4())
	tracker := &machines.ConnectionToStateMachineInstanceTracker{
		ConnectToInstanceMap: make(map[core.Uuid]*machines.StateMachine),
	}
	h := &Handler{
		config:                                  &models.HandlerConfig{EventBroadcaster: &models.Broadcast{}},
		log:                                     newTestLogger(t),
		SystemID:                                &systemID,
		ConnectionToStateMachineInstanceTracker: tracker,
	}
	localProvider := &models.DefaultLocalProvider{
		ConnectionPersister:        &models.ConnectionPersister{DB: &db},
		EventsPersister:            &models.EventsPersister{DB: &db},
		MesheryK8sContextPersister: &models.MesheryK8sContextPersister{DB: &db},
		GenericPersister:           &db,
	}
	remoteProvider := &mockRemoteProviderForRegistration{
		DefaultLocalProvider: localProvider,
	}

	trackerID := core.Uuid(uuid.Must(uuid.NewV4()))
	userUUID := uuid.Must(uuid.NewV4())

	// Persist the K8sContext linked by ConnectionID = trackerID
	if _, err := localProvider.MesheryK8sContextPersister.SaveMesheryK8sContext(models.K8sContext{
		ID:           trackerID.String(),
		ConnectionID: trackerID.String(),
		Name:         "remote-k8s",
		Server:       "https://127.0.0.1:1",
		Cluster: map[string]interface{}{
			"name": "remote-k8s",
			"cluster": map[string]interface{}{
				"server": "https://127.0.0.1:1",
			},
		},
		Auth: map[string]interface{}{
			"name": "remote-k8s",
			"user": map[string]interface{}{
				"token": "dummy-token",
			},
		},
	}); err != nil {
		t.Fatalf("save k8s context: %v", err)
	}

	if _, err := localProvider.ConnectionPersister.SaveConnection(&connections.Connection{
		ID: trackerID, Name: "remote-k8s", Kind: "kubernetes", Status: connections.DISCOVERED,
	}); err != nil {
		t.Fatalf("save connection: %v", err)
	}

	// Payload contains a non-UUID contextId in metadata. RemoteProvider requires connection UUID.
	body, err := json.Marshal(connectionv1beta3.ConnectionRegistrationEvent{
		ID:                         &trackerID,
		Kind:                       "kubernetes",
		Name:                       "remote-k8s",
		Metadata:                   core.Map{"contextId": "non-uuid-custom-context-id"},
		Status:                     connectionv1beta3.ConnectionRegistrationEventStatusRegister,
		SkipCredentialVerification: true,
	})
	if err != nil {
		t.Fatalf("marshal registration event: %v", err)
	}
	user := &models.User{ID: userUUID}
	ctx := context.WithValue(context.Background(), models.UserCtxKey, user)
	ctx = context.WithValue(ctx, models.SystemIDKey, h.SystemID)
	req := httptest.NewRequest(http.MethodPost, "/api/integrations/connections/register", bytes.NewReader(body)).WithContext(ctx)
	rec := httptest.NewRecorder()

	h.ProcessConnectionRegistration(rec, req, nil, user, remoteProvider)

	if remoteProvider.receivedLookupID != trackerID.String() {
		t.Fatalf("expected remote provider to receive connection UUID %s, got %s", trackerID.String(), remoteProvider.receivedLookupID)
	}
}

// TestProcessConnectionRegistration_KubernetesKindFullLifecycleFromSaveK8sContext verifies the
// end-to-end fresh registration flow:
// 1. K8s context discovery / upload calls provider.SaveK8sContext, which mints a connection and links k8sContext.ConnectionID.
// 2. The client sends a registration event with the saved connection's ID.
// 3. ProcessConnectionRegistration resolves the context via its ConnectionID link without needing metadata contextId.
func TestProcessConnectionRegistration_KubernetesKindFullLifecycleFromSaveK8sContext(t *testing.T) {
	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: filepath.Join(t.TempDir(), "test.db")})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.DBClose() })
	if err := db.AutoMigrate(connections.Connection{}, events.Event{}, models.Credential{}, models.K8sContext{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	systemID := uuid.Must(uuid.NewV4())
	tracker := &machines.ConnectionToStateMachineInstanceTracker{
		ConnectToInstanceMap: make(map[core.Uuid]*machines.StateMachine),
	}
	h := &Handler{
		config:                                  &models.HandlerConfig{EventBroadcaster: &models.Broadcast{}},
		log:                                     newTestLogger(t),
		SystemID:                                &systemID,
		ConnectionToStateMachineInstanceTracker: tracker,
	}
	provider := &models.DefaultLocalProvider{
		ConnectionPersister:        &models.ConnectionPersister{DB: &db},
		EventsPersister:            &models.EventsPersister{DB: &db},
		MesheryK8sContextPersister: &models.MesheryK8sContextPersister{DB: &db},
		GenericPersister:           &db,
	}

	// 1. Fresh context discovered/uploaded via SaveK8sContext
	mesheryID := core.Uuid(uuid.Must(uuid.NewV4()))
	k8sCtx := models.K8sContext{
		Name:              "discovered-cluster",
		Server:            "https://127.0.0.1:1",
		MesheryInstanceID: &mesheryID,
		Cluster: map[string]interface{}{
			"name": "discovered-cluster",
			"cluster": map[string]interface{}{
				"server": "https://127.0.0.1:1",
			},
		},
		Auth: map[string]interface{}{
			"name": "discovered-cluster",
			"user": map[string]interface{}{
				"token": "test-token",
			},
		},
	}
	createdConn, err := provider.SaveK8sContext("", k8sCtx, nil)
	if err != nil {
		t.Fatalf("save k8s context via provider: %v", err)
	}

	// 2. Client initiates registration for the newly saved connection ID
	connID := createdConn.ID
	body, err := json.Marshal(connectionv1beta3.ConnectionRegistrationEvent{
		ID:                         &connID,
		Kind:                       "kubernetes",
		Name:                       createdConn.Name,
		Status:                     connectionv1beta3.ConnectionRegistrationEventStatusRegister,
		SkipCredentialVerification: true,
	})
	if err != nil {
		t.Fatalf("marshal registration event: %v", err)
	}
	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	ctx := context.WithValue(context.Background(), models.UserCtxKey, user)
	ctx = context.WithValue(ctx, models.SystemIDKey, h.SystemID)
	req := httptest.NewRequest(http.MethodPost, "/api/integrations/connections/register", bytes.NewReader(body)).WithContext(ctx)
	rec := httptest.NewRecorder()

	// 3. ProcessConnectionRegistration resolves the context via its ConnectionID link
	h.ProcessConnectionRegistration(rec, req, nil, user, provider)

	var resp map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal error response: %v", err)
	}
	code, _ := resp["code"].(string)
	if code == ErrGetK8sContextsCode {
		t.Fatalf("unexpected ErrGetK8sContexts: context resolution failed for fresh connection: %s", rec.Body.String())
	}
	if code == machines.ErrAssetMachineCtxCode {
		t.Fatalf("unexpected ErrAssetMachineCtxCode: machine context was not initialized as *kubernetes.MachineCtx: %s", rec.Body.String())
	}
	if code != ErrSendMachineEventCode {
		t.Fatalf("expected ErrSendMachineEventCode (unreachable ping), got %s; body = %s", code, rec.Body.String())
	}
	if _, ok := tracker.Get(connID); !ok {
		t.Fatal("expected newly initialized machine to be registered in tracker")
	}
}

// stubK8sContextProvider wraps DefaultLocalProvider and returns a canned
// K8sContext from GetK8sContext, independent of DB state. Lets us exercise
// the race-condition code paths in ProcessConnectionRegistration where the
// handler fetches a context with ConnectionID="" but the DB row has already
// been touched by a concurrent writer.
type stubK8sContextProvider struct {
	*models.DefaultLocalProvider
	stubContext models.K8sContext
}

func (s *stubK8sContextProvider) GetK8sContext(_, _ string) (models.K8sContext, error) {
	return s.stubContext, nil
}

// Covers the 0-rows-affected race path where the DB row is already linked to
// a different connection by a concurrent registration. Handler must refuse
// with 409 Conflict + ErrUpdateConnection and must not overwrite the DB row.
func TestProcessConnectionRegistration_KubernetesKind_PersistConflictWithDifferentConnectionID(t *testing.T) {
	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: filepath.Join(t.TempDir(), "test.db")})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.DBClose() })
	if err := db.AutoMigrate(connections.Connection{}, events.Event{}, models.Credential{}, models.K8sContext{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	ctxID := "ctx-race-id"
	raceWinnerID := uuid.Must(uuid.NewV4()).String()
	// The DB row is already linked to someone else.
	if err := db.Create(&models.K8sContext{ID: ctxID, Name: "k8s-race", ConnectionID: raceWinnerID}).Error; err != nil {
		t.Fatalf("save k8s context: %v", err)
	}

	systemID := uuid.Must(uuid.NewV4())
	h := &Handler{
		config:   &models.HandlerConfig{EventBroadcaster: &models.Broadcast{}},
		log:      newTestLogger(t),
		SystemID: &systemID,
		ConnectionToStateMachineInstanceTracker: &machines.ConnectionToStateMachineInstanceTracker{
			ConnectToInstanceMap: make(map[core.Uuid]*machines.StateMachine),
		},
	}
	base := &models.DefaultLocalProvider{
		ConnectionPersister:        &models.ConnectionPersister{DB: &db},
		EventsPersister:            &models.EventsPersister{DB: &db},
		MesheryK8sContextPersister: &models.MesheryK8sContextPersister{DB: &db},
		GenericPersister:           &db,
	}
	// stub lies to the handler: reports ConnectionID="" even though DB has raceWinnerID set.
	provider := &stubK8sContextProvider{
		DefaultLocalProvider: base,
		stubContext:          models.K8sContext{ID: ctxID, Name: "k8s-race", ConnectionID: ""},
	}

	trackerID := core.Uuid(uuid.Must(uuid.NewV4()))
	userUUID := uuid.Must(uuid.NewV4())
	if _, err := base.ConnectionPersister.SaveConnection(&connections.Connection{
		ID: trackerID, Name: "my-k8s", Kind: "kubernetes", Status: connections.DISCOVERED,
	}); err != nil {
		t.Fatalf("save connection: %v", err)
	}

	body, err := json.Marshal(connectionv1beta3.ConnectionRegistrationEvent{
		ID: &trackerID, Kind: "kubernetes", Name: "my-k8s",
		Metadata:                   core.Map{"contextId": ctxID},
		Status:                     connectionv1beta3.ConnectionRegistrationEventStatusRegister,
		SkipCredentialVerification: true,
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	user := &models.User{ID: userUUID}
	ctx := context.WithValue(context.Background(), models.UserCtxKey, user)
	ctx = context.WithValue(ctx, models.SystemIDKey, h.SystemID)
	req := httptest.NewRequest(http.MethodPost, "/api/integrations/connections/register", bytes.NewReader(body)).WithContext(ctx)
	rec := httptest.NewRecorder()

	h.ProcessConnectionRegistration(rec, req, nil, user, provider)

	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want %d. body: %s", rec.Code, http.StatusConflict, rec.Body.String())
	}
	var resp map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal error response: %v", err)
	}
	if code, _ := resp["code"].(string); code != ErrUpdateConnectionCode {
		t.Fatalf("expected error code %s (ErrUpdateConnection), got %s; body = %s", ErrUpdateConnectionCode, code, rec.Body.String())
	}
	// The DB must still be linked to the race winner - we never overwrote.
	var current models.K8sContext
	if err := db.Where("id = ?", ctxID).First(&current).Error; err != nil {
		t.Fatalf("re-fetch k8s context: %v", err)
	}
	if current.ConnectionID != raceWinnerID {
		t.Fatalf("connection_id = %q, want %q (must not overwrite race winner)", current.ConnectionID, raceWinnerID)
	}
}

// Covers the idempotent branch: 0 rows affected, but re-fetch shows the DB is
// already linked to the same ConnectionID we were about to set. This happens
// on a retry of the same registration. Handler must proceed past persistence
// (no ErrUpdateConnection) and reach the state-machine init, which then fails
// with ErrSendMachineEvent trying to ping the unreachable cluster.
func TestProcessConnectionRegistration_KubernetesKind_PersistIdempotentWithSameConnectionID(t *testing.T) {
	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: filepath.Join(t.TempDir(), "test.db")})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.DBClose() })
	if err := db.AutoMigrate(connections.Connection{}, events.Event{}, models.Credential{}, models.K8sContext{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	trackerID := core.Uuid(uuid.Must(uuid.NewV4()))
	ctxID := "ctx-idem-id"
	// DB already has this context linked to trackerID (e.g. a retry of the same request).
	// Server/Cluster/Auth are populated so the state machine can initialize and the
	// idempotent path runs end-to-end, failing only at the unreachable-cluster ping.
	if err := db.Create(&models.K8sContext{
		ID: ctxID, Name: "k8s-idem", ConnectionID: trackerID.String(),
		Server: "https://127.0.0.1:1",
		Cluster: map[string]interface{}{
			"name":    "k8s-idem",
			"cluster": map[string]interface{}{"server": "https://127.0.0.1:1"},
		},
		Auth: map[string]interface{}{
			"name": "k8s-idem",
			"user": map[string]interface{}{"token": "dummy-token"},
		},
	}).Error; err != nil {
		t.Fatalf("save k8s context: %v", err)
	}
	systemID := uuid.Must(uuid.NewV4())
	tracker := &machines.ConnectionToStateMachineInstanceTracker{
		ConnectToInstanceMap: make(map[core.Uuid]*machines.StateMachine),
	}
	h := &Handler{
		config:                                  &models.HandlerConfig{EventBroadcaster: &models.Broadcast{}},
		log:                                     newTestLogger(t),
		SystemID:                                &systemID,
		ConnectionToStateMachineInstanceTracker: tracker,
	}
	base := &models.DefaultLocalProvider{
		ConnectionPersister:        &models.ConnectionPersister{DB: &db},
		EventsPersister:            &models.EventsPersister{DB: &db},
		MesheryK8sContextPersister: &models.MesheryK8sContextPersister{DB: &db},
		GenericPersister:           &db,
	}
	provider := &stubK8sContextProvider{
		DefaultLocalProvider: base,
		stubContext: models.K8sContext{
			ID: ctxID, Name: "k8s-idem", ConnectionID: "",
			Server: "https://127.0.0.1:1",
			Cluster: map[string]interface{}{
				"name":    "k8s-idem",
				"cluster": map[string]interface{}{"server": "https://127.0.0.1:1"},
			},
			Auth: map[string]interface{}{
				"name": "k8s-idem",
				"user": map[string]interface{}{"token": "dummy-token"},
			},
		},
	}

	userUUID := uuid.Must(uuid.NewV4())
	if _, err := base.ConnectionPersister.SaveConnection(&connections.Connection{
		ID: trackerID, Name: "my-k8s", Kind: "kubernetes", Status: connections.DISCOVERED,
	}); err != nil {
		t.Fatalf("save connection: %v", err)
	}

	body, err := json.Marshal(connectionv1beta3.ConnectionRegistrationEvent{
		ID: &trackerID, Kind: "kubernetes", Name: "my-k8s",
		Metadata:                   core.Map{"contextId": ctxID},
		Status:                     connectionv1beta3.ConnectionRegistrationEventStatusRegister,
		SkipCredentialVerification: true,
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	user := &models.User{ID: userUUID}
	ctx := context.WithValue(context.Background(), models.UserCtxKey, user)
	ctx = context.WithValue(ctx, models.SystemIDKey, h.SystemID)
	req := httptest.NewRequest(http.MethodPost, "/api/integrations/connections/register", bytes.NewReader(body)).WithContext(ctx)
	rec := httptest.NewRecorder()

	h.ProcessConnectionRegistration(rec, req, nil, user, provider)

	// Idempotent path must proceed past persistence and register the machine, which
	// then fails at the unreachable-cluster ping (ErrSendMachineEventCode). An
	// assertion that just rules out ErrUpdateConnection would pass even on an
	// ErrInitializeMachine failure that never reached the event-send path, so
	// pin the expected code and tracker membership explicitly.
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d. body: %s", rec.Code, http.StatusInternalServerError, rec.Body.String())
	}
	var resp map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal error response: %v", err)
	}
	code, _ := resp["code"].(string)
	if code == ErrUpdateConnectionCode {
		t.Fatalf("got ErrUpdateConnection on idempotent same-id path; body = %s", rec.Body.String())
	}
	if code != ErrSendMachineEventCode {
		t.Fatalf("expected error code %s (ErrSendMachineEventCode) proving the idempotent path reached the event-send step, got %s; body = %s", ErrSendMachineEventCode, code, rec.Body.String())
	}
	if _, ok := tracker.Get(trackerID); !ok {
		t.Fatal("expected newly initialized machine to be registered in tracker on idempotent path")
	}
	// DB must still hold trackerID (unchanged).
	var current models.K8sContext
	if err := db.Where("id = ?", ctxID).First(&current).Error; err != nil {
		t.Fatalf("re-fetch k8s context: %v", err)
	}
	if current.ConnectionID != trackerID.String() {
		t.Fatalf("connection_id = %q, want %q (must remain unchanged)", current.ConnectionID, trackerID.String())
	}
}

// Covers the DB-error branch: GenericPersister is closed before the handler
// runs, so the conditional UPDATE returns an error. Handler must return 500
// + ErrUpdateConnection and must not advance the state machine.
func TestProcessConnectionRegistration_KubernetesKind_PersistUpdateErrorReturns500(t *testing.T) {
	goodDB, err := database.New(database.Options{Engine: database.SQLITE, Filename: filepath.Join(t.TempDir(), "good.db")})
	if err != nil {
		t.Fatalf("open good database: %v", err)
	}
	t.Cleanup(func() { _ = goodDB.DBClose() })
	if err := goodDB.AutoMigrate(connections.Connection{}, events.Event{}, models.Credential{}); err != nil {
		t.Fatalf("migrate good db: %v", err)
	}

	badDB, err := database.New(database.Options{Engine: database.SQLITE, Filename: filepath.Join(t.TempDir(), "bad.db")})
	if err != nil {
		t.Fatalf("open bad database: %v", err)
	}
	// Close the GenericPersister database immediately so the UPDATE will fail.
	if err := badDB.DBClose(); err != nil {
		t.Fatalf("close bad db: %v", err)
	}

	systemID := uuid.Must(uuid.NewV4())
	tracker := &machines.ConnectionToStateMachineInstanceTracker{
		ConnectToInstanceMap: make(map[core.Uuid]*machines.StateMachine),
	}
	h := &Handler{
		config:                                  &models.HandlerConfig{EventBroadcaster: &models.Broadcast{}},
		log:                                     newTestLogger(t),
		SystemID:                                &systemID,
		ConnectionToStateMachineInstanceTracker: tracker,
	}
	// GenericPersister is closed - the UPDATE will error.
	// MesheryK8sContextPersister points at goodDB but is bypassed by the stub anyway.
	base := &models.DefaultLocalProvider{
		ConnectionPersister:        &models.ConnectionPersister{DB: &goodDB},
		EventsPersister:            &models.EventsPersister{DB: &goodDB},
		MesheryK8sContextPersister: &models.MesheryK8sContextPersister{DB: &goodDB},
		GenericPersister:           &badDB,
	}
	ctxID := "ctx-updateerr-id"
	provider := &stubK8sContextProvider{
		DefaultLocalProvider: base,
		stubContext:          models.K8sContext{ID: ctxID, Name: "k8s-updateerr", ConnectionID: ""},
	}

	trackerID := core.Uuid(uuid.Must(uuid.NewV4()))
	userUUID := uuid.Must(uuid.NewV4())
	if _, err := base.ConnectionPersister.SaveConnection(&connections.Connection{
		ID: trackerID, Name: "my-k8s", Kind: "kubernetes", Status: connections.DISCOVERED,
	}); err != nil {
		t.Fatalf("save connection: %v", err)
	}

	body, err := json.Marshal(connectionv1beta3.ConnectionRegistrationEvent{
		ID: &trackerID, Kind: "kubernetes", Name: "my-k8s",
		Metadata:                   core.Map{"contextId": ctxID},
		Status:                     connectionv1beta3.ConnectionRegistrationEventStatusRegister,
		SkipCredentialVerification: true,
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	user := &models.User{ID: userUUID}
	ctx := context.WithValue(context.Background(), models.UserCtxKey, user)
	ctx = context.WithValue(ctx, models.SystemIDKey, h.SystemID)
	req := httptest.NewRequest(http.MethodPost, "/api/integrations/connections/register", bytes.NewReader(body)).WithContext(ctx)
	rec := httptest.NewRecorder()

	h.ProcessConnectionRegistration(rec, req, nil, user, provider)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d. body: %s", rec.Code, http.StatusInternalServerError, rec.Body.String())
	}
	var resp map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal error response: %v", err)
	}
	if code, _ := resp["code"].(string); code != ErrUpdateConnectionCode {
		t.Fatalf("expected error code %s (ErrUpdateConnection), got %s; body = %s", ErrUpdateConnectionCode, code, rec.Body.String())
	}
	// Machine must NOT have been registered in the tracker.
	if _, ok := tracker.Get(trackerID); ok {
		t.Fatal("state machine was registered despite failed persistence")
	}
}

// Covers the nil-persister branch: GetGenericPersister returns nil, so the
// handler cannot write connection_id at all. Must return 500 +
// ErrUpdateConnection and not register the state machine. The three
// persist tests landed in #26071 cover DB error / 0-rows race (same+
// different id), but exercise the branch above this one where the
// persister is present and the Update itself fails; this test exercises
// the earlier guard directly.
func TestProcessConnectionRegistration_KubernetesKind_PersistNilPersisterReturns500(t *testing.T) {
	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: filepath.Join(t.TempDir(), "test.db")})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.DBClose() })
	if err := db.AutoMigrate(connections.Connection{}, events.Event{}, models.Credential{}, models.K8sContext{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	systemID := uuid.Must(uuid.NewV4())
	tracker := &machines.ConnectionToStateMachineInstanceTracker{
		ConnectToInstanceMap: make(map[core.Uuid]*machines.StateMachine),
	}
	h := &Handler{
		config:                                  &models.HandlerConfig{EventBroadcaster: &models.Broadcast{}},
		log:                                     newTestLogger(t),
		SystemID:                                &systemID,
		ConnectionToStateMachineInstanceTracker: tracker,
	}
	// GenericPersister explicitly nil to trigger the no-persister branch.
	// The other persisters stay populated so the connection-save and event
	// paths that run before the persistence block still succeed, isolating
	// this test to the branch under test.
	base := &models.DefaultLocalProvider{
		ConnectionPersister:        &models.ConnectionPersister{DB: &db},
		EventsPersister:            &models.EventsPersister{DB: &db},
		MesheryK8sContextPersister: &models.MesheryK8sContextPersister{DB: &db},
		GenericPersister:           nil,
	}
	ctxID := "ctx-nilpersister-id"
	provider := &stubK8sContextProvider{
		DefaultLocalProvider: base,
		stubContext:          models.K8sContext{ID: ctxID, Name: "k8s-nilpersister", ConnectionID: ""},
	}

	trackerID := core.Uuid(uuid.Must(uuid.NewV4()))
	userUUID := uuid.Must(uuid.NewV4())
	if _, err := base.ConnectionPersister.SaveConnection(&connections.Connection{
		ID: trackerID, Name: "my-k8s", Kind: "kubernetes", Status: connections.DISCOVERED,
	}); err != nil {
		t.Fatalf("save connection: %v", err)
	}
	// Pre-save the K8sContext with ConnectionID="" so we have a stored row to
	// assert "unchanged" against after the aborted call. The stub returns the
	// same shape from GetK8sContext so the handler path is identical.
	if _, err := base.MesheryK8sContextPersister.SaveMesheryK8sContext(models.K8sContext{
		ID: ctxID, Name: "k8s-nilpersister", ConnectionID: "",
	}); err != nil {
		t.Fatalf("save k8s context: %v", err)
	}

	body, err := json.Marshal(connectionv1beta3.ConnectionRegistrationEvent{
		ID: &trackerID, Kind: "kubernetes", Name: "my-k8s",
		Metadata:                   core.Map{"contextId": ctxID},
		Status:                     connectionv1beta3.ConnectionRegistrationEventStatusRegister,
		SkipCredentialVerification: true,
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	user := &models.User{ID: userUUID}
	ctx := context.WithValue(context.Background(), models.UserCtxKey, user)
	ctx = context.WithValue(ctx, models.SystemIDKey, h.SystemID)
	req := httptest.NewRequest(http.MethodPost, "/api/integrations/connections/register", bytes.NewReader(body)).WithContext(ctx)
	rec := httptest.NewRecorder()

	h.ProcessConnectionRegistration(rec, req, nil, user, provider)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d. body: %s", rec.Code, http.StatusInternalServerError, rec.Body.String())
	}
	var resp map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal error response: %v", err)
	}
	if code, _ := resp["code"].(string); code != ErrUpdateConnectionCode {
		t.Fatalf("expected error code %s (ErrUpdateConnection), got %s; body = %s", ErrUpdateConnectionCode, code, rec.Body.String())
	}
	// Machine must NOT have been registered - handler aborted before init.
	if _, ok := tracker.Get(trackerID); ok {
		t.Fatal("state machine was registered despite nil persister")
	}
	// Nothing should have been partially written before the abort: the stored
	// K8sContext row must still have an empty ConnectionID, and the connection
	// row must still be DISCOVERED (status never advanced). Pins "aborted
	// cleanly" behavior rather than only the response shape, so a later change
	// to the handler ordering would still fail this test.
	storedCtx, err := base.MesheryK8sContextPersister.GetMesheryK8sContext(ctxID)
	if err != nil {
		t.Fatalf("re-fetch k8s context: %v", err)
	}
	if storedCtx.ConnectionID != "" {
		t.Fatalf("stored k8s context ConnectionID = %q, want empty (handler must not partially write before abort)", storedCtx.ConnectionID)
	}
	storedConn, err := base.ConnectionPersister.GetConnection(trackerID, "kubernetes")
	if err != nil {
		t.Fatalf("re-fetch connection: %v", err)
	}
	if storedConn.Status != connections.DISCOVERED {
		t.Fatalf("connection status = %q, want %q (handler must not advance status on abort)", storedConn.Status, connections.DISCOVERED)
	}
}

// Covers the non-race conflict path where GetK8sContext already returns a
// context linked to a different connection. The handler must return 409 Conflict
// with ErrUpdateConnection before initializing a state machine or altering the
// DB link.
func TestProcessConnectionRegistration_KubernetesKind_AlreadyLinkedToDifferentConnectionReturns409(t *testing.T) {
	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: filepath.Join(t.TempDir(), "test.db")})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.DBClose() })
	if err := db.AutoMigrate(connections.Connection{}, events.Event{}, models.Credential{}, models.K8sContext{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	ctxID := "ctx-already-linked"
	ownerID := core.Uuid(uuid.Must(uuid.NewV4()))
	claimantID := core.Uuid(uuid.Must(uuid.NewV4()))
	if err := db.Create(&models.K8sContext{
		ID:           ctxID,
		Name:         "k8s-owned",
		ConnectionID: ownerID.String(),
		Server:       "https://127.0.0.1:1",
		Cluster: map[string]interface{}{
			"name":    "k8s-owned",
			"cluster": map[string]interface{}{"server": "https://127.0.0.1:1"},
		},
		Auth: map[string]interface{}{
			"name": "k8s-owned",
			"user": map[string]interface{}{"token": "dummy-token"},
		},
	}).Error; err != nil {
		t.Fatalf("save k8s context: %v", err)
	}
	if _, err := (&models.ConnectionPersister{DB: &db}).SaveConnection(&connections.Connection{
		ID: ownerID, Name: "owner", Kind: "kubernetes", Status: connections.DISCOVERED,
	}); err != nil {
		t.Fatalf("save connection: %v", err)
	}

	systemID := uuid.Must(uuid.NewV4())
	tracker := &machines.ConnectionToStateMachineInstanceTracker{
		ConnectToInstanceMap: make(map[core.Uuid]*machines.StateMachine),
	}
	h := &Handler{
		config:                                  &models.HandlerConfig{EventBroadcaster: &models.Broadcast{}},
		log:                                     newTestLogger(t),
		SystemID:                                &systemID,
		ConnectionToStateMachineInstanceTracker: tracker,
	}
	provider := &models.DefaultLocalProvider{
		ConnectionPersister:        &models.ConnectionPersister{DB: &db},
		EventsPersister:            &models.EventsPersister{DB: &db},
		MesheryK8sContextPersister: &models.MesheryK8sContextPersister{DB: &db},
		GenericPersister:           &db,
	}

	body, err := json.Marshal(connectionv1beta3.ConnectionRegistrationEvent{
		ID: &claimantID, Kind: "kubernetes", Name: "claimant",
		Metadata:                   core.Map{"contextId": ctxID},
		Status:                     connectionv1beta3.ConnectionRegistrationEventStatusRegister,
		SkipCredentialVerification: true,
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	ctx := context.WithValue(context.Background(), models.UserCtxKey, user)
	ctx = context.WithValue(ctx, models.SystemIDKey, h.SystemID)
	req := httptest.NewRequest(http.MethodPost, "/api/integrations/connections/register", bytes.NewReader(body)).WithContext(ctx)
	rec := httptest.NewRecorder()

	h.ProcessConnectionRegistration(rec, req, nil, user, provider)

	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want %d. body: %s", rec.Code, http.StatusConflict, rec.Body.String())
	}
	var resp map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal error response: %v", err)
	}
	if code, _ := resp["code"].(string); code != ErrUpdateConnectionCode {
		t.Fatalf("expected error code %s (ErrUpdateConnection), got %s; body = %s", ErrUpdateConnectionCode, code, rec.Body.String())
	}
	if _, tracked := tracker.Get(claimantID); tracked {
		t.Fatalf("state machine was registered for claimant %s despite context owned by %s", claimantID, ownerID)
	}
	var current models.K8sContext
	if err := db.Where("id = ?", ctxID).First(&current).Error; err != nil {
		t.Fatalf("re-fetch k8s context: %v", err)
	}
	if current.ConnectionID != ownerID.String() {
		t.Fatalf("connection_id = %q, want %q", current.ConnectionID, ownerID.String())
	}
}

// Covers the idempotent non-race path where GetK8sContext already returns the
// context linked to the same connection ID being registered.
func TestProcessConnectionRegistration_KubernetesKind_AlreadyLinkedToSameConnectionIsIdempotent(t *testing.T) {
	apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/livez" {
			w.WriteHeader(http.StatusOK)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(apiServer.Close)

	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: filepath.Join(t.TempDir(), "test.db")})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	db.Mutex = &sync.Mutex{}
	t.Cleanup(func() { _ = db.DBClose() })
	globalDB := models.GetDBInstance()
	previousDB := *globalDB
	*globalDB = db
	t.Cleanup(func() { *globalDB = previousDB })
	if err := db.AutoMigrate(connections.Connection{}, events.Event{}, models.Credential{}, models.K8sContext{}, models.SystemSetting{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	ctxID := "ctx-same-owner"
	ownerID := core.Uuid(uuid.Must(uuid.NewV4()))
	if err := db.Create(&models.K8sContext{
		ID:           ctxID,
		Name:         "k8s-same-owner",
		ConnectionID: ownerID.String(),
		Server:       apiServer.URL,
		Cluster: map[string]interface{}{
			"name":    "k8s-same-owner",
			"cluster": map[string]interface{}{"server": apiServer.URL},
		},
		Auth: map[string]interface{}{
			"name": "k8s-same-owner",
			"user": map[string]interface{}{"token": "dummy-token"},
		},
	}).Error; err != nil {
		t.Fatalf("save k8s context: %v", err)
	}
	if _, err := (&models.ConnectionPersister{DB: &db}).SaveConnection(&connections.Connection{
		ID: ownerID, Name: "owner", Kind: "kubernetes", Status: connections.DISCOVERED,
	}); err != nil {
		t.Fatalf("save connection: %v", err)
	}

	systemID := uuid.Must(uuid.NewV4())
	tracker := &machines.ConnectionToStateMachineInstanceTracker{
		ConnectToInstanceMap: make(map[core.Uuid]*machines.StateMachine),
	}
	t.Cleanup(func() {
		// Stop and wait for the background setup worker before earlier cleanups
		// restore globalDB and close the temp SQLite DB (LIFO order).
		inst, ok := tracker.Get(ownerID)
		if !ok {
			return
		}
		mctx, ok := inst.Context.(*kubernetes.MachineCtx)
		if !ok || mctx == nil {
			return
		}
		mctx.SetDisconnected(true)
		deadline := time.Now().Add(5 * time.Second)
		for mctx.IsSetupInProgress() && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		if mctx.IsSetupInProgress() {
			t.Errorf("timed out waiting for background setup worker to exit for %s", ownerID)
		}
	})
	h := &Handler{
		config:                                  &models.HandlerConfig{EventBroadcaster: &models.Broadcast{}, OperatorTracker: models.NewOperatorTracker(true)},
		log:                                     newTestLogger(t),
		SystemID:                                &systemID,
		ConnectionToStateMachineInstanceTracker: tracker,
		MesheryCtrlsHelper:                      &models.MesheryControllersHelper{},
	}
	provider := &models.DefaultLocalProvider{
		ConnectionPersister:        &models.ConnectionPersister{DB: &db},
		EventsPersister:            &models.EventsPersister{DB: &db},
		MesheryK8sContextPersister: &models.MesheryK8sContextPersister{DB: &db},
		GenericPersister:           &db,
	}
	body, err := json.Marshal(connectionv1beta3.ConnectionRegistrationEvent{
		ID: &ownerID, Kind: "kubernetes", Name: "owner",
		Metadata:                   core.Map{"contextId": ctxID},
		Status:                     connectionv1beta3.ConnectionRegistrationEventStatusRegister,
		SkipCredentialVerification: true,
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	ctx := context.WithValue(context.Background(), models.UserCtxKey, user)
	ctx = context.WithValue(ctx, models.SystemIDKey, h.SystemID)
	ctx = context.WithValue(ctx, models.TokenCtxKey, "")
	req := httptest.NewRequest(http.MethodPost, "/api/integrations/connections/register", bytes.NewReader(body)).WithContext(ctx)
	rec := httptest.NewRecorder()

	h.ProcessConnectionRegistration(rec, req, nil, user, provider)

	if rec.Code != http.StatusOK {
		t.Fatalf("same-owner re-registration status = %d, want %d. body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("same-owner re-registration response body = %q, want empty", rec.Body.String())
	}
	inst, tracked := tracker.Get(ownerID)
	if !tracked {
		t.Fatalf("expected state machine to be initialized for owner %s", ownerID)
	}
	mctx, ok := inst.Context.(*kubernetes.MachineCtx)
	if !ok || mctx == nil {
		t.Fatalf("expected *kubernetes.MachineCtx, got %T", inst.Context)
	}
	if got := mctx.K8sContextSnapshot().ConnectionID; got != ownerID.String() {
		t.Fatalf("MachineCtx.K8sContext.ConnectionID = %q, want %q", got, ownerID.String())
	}
}

// blockingEventsProvider holds every PersistEvent call until release is closed
// and records the events whose write finished.
type blockingEventsProvider struct {
	*models.DefaultLocalProvider
	started   chan struct{}
	release   chan struct{}
	persisted []events.Event
}

func (p *blockingEventsProvider) PersistEvent(event events.Event, _ string) (models.PersistedEvent, error) {
	close(p.started)
	<-p.release
	p.persisted = append(p.persisted, event)
	return models.PersistedEvent{Event: &event}, nil
}

// When the state machine rejects the registration event, the handler returns
// only after the error event is persisted. A write left running in the
// background can outlive the request and use a database that is already closed.
func TestProcessConnectionRegistration_PersistsSendEventFailureBeforeReturning(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		id := core.Uuid(uuid.Must(uuid.NewV4()))
		user := &models.User{ID: uuid.Must(uuid.NewV4())}
		log := newTestLogger(t)
		// A machine without states has no transition for any event, so
		// SendEvent fails before it reads or writes the connection.
		h := &Handler{
			log: log,
			ConnectionToStateMachineInstanceTracker: &machines.ConnectionToStateMachineInstanceTracker{
				ConnectToInstanceMap: map[core.Uuid]*machines.StateMachine{
					id: {ID: id, UserID: user.ID, Name: "github", Log: log, CurrentState: machines.DISCOVERED},
				},
			},
		}
		provider := &blockingEventsProvider{
			DefaultLocalProvider: &models.DefaultLocalProvider{},
			started:              make(chan struct{}),
			release:              make(chan struct{}),
		}

		body, err := json.Marshal(connectionv1beta3.ConnectionRegistrationEvent{
			ID:     &id,
			Kind:   "github",
			Status: connectionv1beta3.ConnectionRegistrationEventStatusConnect,
		})
		if err != nil {
			t.Fatalf("marshal registration event: %v", err)
		}
		ctx := context.WithValue(context.Background(), models.UserCtxKey, user)
		req := httptest.NewRequest(http.MethodPost, "/api/integrations/connections/register", bytes.NewReader(body)).WithContext(ctx)
		rec := httptest.NewRecorder()

		returned := make(chan struct{})
		go func() {
			defer close(returned)
			h.ProcessConnectionRegistration(rec, req, nil, user, provider)
		}()

		// Wait returns once every goroutine is blocked or has exited, so the
		// handler is either held by the pending write or has returned without it.
		synctest.Wait()
		select {
		case <-provider.started:
		default:
			t.Error("the error event was not sent to the provider")
		}
		select {
		case <-returned:
			t.Error("the handler returned before the error event was persisted")
		default:
		}

		close(provider.release)
		synctest.Wait()

		if len(provider.persisted) != 1 || provider.persisted[0].Severity != events.Error {
			t.Errorf("persisted events = %+v, want one error event", provider.persisted)
		}
		if rec.Code != http.StatusInternalServerError {
			t.Errorf("status = %d, want %d; body = %s", rec.Code, http.StatusInternalServerError, rec.Body.String())
		}
		var resp map[string]interface{}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal error response: %v", err)
		}
		if code, _ := resp["code"].(string); code != ErrSendMachineEventCode {
			t.Errorf("error code = %q, want %q; body = %s", code, ErrSendMachineEventCode, rec.Body.String())
		}
	})
}
