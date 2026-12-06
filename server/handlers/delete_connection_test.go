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
	"sync/atomic"
	"testing"
	"testing/synctest"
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
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// newDeleteConnectionFixture wires the handler the way the router does, over a
// temporary SQLite database. It deliberately goes through DefaultLocalProvider
// rather than a stub: the behaviour under test is what the handler makes of a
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
	t.Cleanup(func() {
		if err := db.DBClose(); err != nil {
			t.Errorf("close database: %v", err)
		}
	})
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
		Status:         connections.CONNECTED,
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
	var recorded events.Event
	require.NoError(t, provider.EventsPersister.DB.Take(&recorded, "acted_upon = ? AND action = ?", saved.ID, "delete").Error)
	require.Equal(t, events.Success, recorded.Severity)
	require.Nil(t, recorded.CorrelationKey)
	require.Nil(t, recorded.ResolvedAt)
	require.Nil(t, recorded.FirstSeenAt)
	require.Nil(t, recorded.LastSeenAt)
}

func TestDeleteConnectionResolvesTheUnreachableCondition(t *testing.T) {
	for _, status := range []connections.ConnectionStatus{connections.NOTFOUND, connections.CONNECTED} {
		h, provider := newDeleteConnectionFixture(t)
		user := &models.User{ID: uuid.Must(uuid.NewV4())}
		saved, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
			Name: "test-connection", Kind: "kubernetes", ConnectionType: "platform", Status: status,
		})
		if err != nil {
			t.Fatalf("save connection: %v", err)
		}
		key := models.KubernetesUnreachableConditionKey(saved.ID)
		if _, err := provider.PersistEvent(*events.NewEvent().FromOwner(user.ID).WithCategory("connection").
			WithAction("update").WithSeverity(events.Error).WithCorrelationKey(key).Build(), ""); err != nil {
			t.Fatalf("open the condition: %v", err)
		}

		req := httptest.NewRequest(http.MethodDelete, "/api/integrations/connections/"+saved.ID.String(), nil)
		req = mux.SetURLVars(req, map[string]string{"connectionId": saved.ID.String()})
		rec := httptest.NewRecorder()
		h.DeleteConnection(rec, req, nil, user, provider)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status = %d. body: %s", status, rec.Code, rec.Body.String())
		}

		var open int64
		if err := provider.EventsPersister.DB.Model(&events.Event{}).
			Where("correlation_key = ? AND resolved_at IS NULL", key).Count(&open).Error; err != nil {
			t.Fatalf("count open conditions: %v", err)
		}
		if open != 0 {
			t.Errorf("%s: %d open conditions after the delete, want zero", status, open)
		}
	}
}

// Deleting a NOTFOUND Kubernetes connection that has no open unreachable
// condition still records and publishes the "Connection deleted" event.
func TestDeleteConnectionRecordsEventWhenNoOpenCondition(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)
	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	saved, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
		Name: "test-connection", Kind: "kubernetes", ConnectionType: "platform",
		Status: connections.ConnectionStatus(machines.NOTFOUND),
	})
	if err != nil {
		t.Fatalf("save connection: %v", err)
	}
	published, stop := h.config.EventBroadcaster.Subscribe(user.ID)
	defer stop()

	req := httptest.NewRequest(http.MethodDelete, "/api/integrations/connections/"+saved.ID.String(), nil)
	req = mux.SetURLVars(req, map[string]string{"connectionId": saved.ID.String()})
	rec := httptest.NewRecorder()
	h.DeleteConnection(rec, req, nil, user, provider)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d. body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var rows []events.Event
	if err := provider.EventsPersister.DB.Where("correlation_key = ?", models.KubernetesUnreachableConditionKey(saved.ID)).Find(&rows).Error; err != nil {
		t.Fatalf("read events: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("got %d events, want the deletion event", len(rows))
	}
	row := rows[0]
	if row.Action != "delete" || row.ResolvedAt == nil || row.Severity != events.Success ||
		row.Owner == nil || *row.Owner != user.ID || row.Description != "Connection test-connection deleted." {
		t.Fatalf("stored deletion event = %+v", row)
	}
	if row.OccurrenceCount == nil || *row.OccurrenceCount != 1 ||
		row.FirstSeenAt == nil || !row.FirstSeenAt.Equal(*row.ResolvedAt) ||
		row.LastSeenAt == nil || !row.LastSeenAt.Equal(*row.ResolvedAt) {
		t.Fatalf("standalone deletion has incorrect occurrence fields: %+v", row)
	}
	got := receiveEvent(t, published)
	if got.ID != row.ID || got.Description != row.Description || got.Action != "delete" ||
		got.OccurrenceCount == nil || *got.OccurrenceCount != 1 ||
		got.FirstSeenAt == nil || !got.FirstSeenAt.Equal(*row.ResolvedAt) ||
		got.LastSeenAt == nil || !got.LastSeenAt.Equal(*row.ResolvedAt) {
		t.Fatalf("published %+v, want stored deletion %+v", got, row)
	}
}

// Resolving an open condition on delete updates that row and does not record
// a second deletion event.
func TestDeleteConnectionResolvesOpenConditionWithoutASecondEvent(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)
	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	saved, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
		Name: "test-connection", Kind: "kubernetes", ConnectionType: "platform",
		Status: connections.ConnectionStatus(machines.NOTFOUND),
	})
	if err != nil {
		t.Fatalf("save connection: %v", err)
	}
	key := models.KubernetesUnreachableConditionKey(saved.ID)
	opened, err := provider.PersistEvent(*events.NewEvent().FromOwner(user.ID).WithCategory("connection").
		WithAction("update").WithSeverity(events.Error).WithCorrelationKey(key).Build(), "")
	if err != nil {
		t.Fatalf("open the condition: %v", err)
	}

	req := httptest.NewRequest(http.MethodDelete, "/api/integrations/connections/"+saved.ID.String(), nil)
	req = mux.SetURLVars(req, map[string]string{"connectionId": saved.ID.String()})
	rec := httptest.NewRecorder()
	h.DeleteConnection(rec, req, nil, user, provider)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d. body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var rows []events.Event
	if err := provider.EventsPersister.DB.Find(&rows).Error; err != nil {
		t.Fatalf("read events: %v", err)
	}
	if len(rows) != 1 || rows[0].ID != opened.Event.ID || rows[0].ResolvedAt == nil || rows[0].Action != "update" {
		t.Fatalf("conditions after delete = %+v, want the original row %s resolved", rows, opened.Event.ID)
	}
}

func TestDeleteConnectionRecordsDeletingUserWhenAnotherOwnerHadTheCondition(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)
	deletingUser := &models.User{ID: uuid.Must(uuid.NewV4())}
	otherOwner := uuid.Must(uuid.NewV4())
	saved, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
		Name: "shared", Kind: "kubernetes", ConnectionType: "platform",
		Status: connections.CONNECTED,
	})
	if err != nil {
		t.Fatalf("save connection: %v", err)
	}
	key := models.KubernetesUnreachableConditionKey(saved.ID)
	opened, err := provider.PersistEvent(*events.NewEvent().FromOwner(otherOwner).WithCategory("connection").
		WithAction("update").WithSeverity(events.Error).WithCorrelationKey(key).Build(), "")
	if err != nil {
		t.Fatalf("open condition: %v", err)
	}
	deletingEvents, stop := h.config.EventBroadcaster.Subscribe(deletingUser.ID)
	defer stop()

	req := httptest.NewRequest(http.MethodDelete, "/api/integrations/connections/"+saved.ID.String(), nil)
	req = mux.SetURLVars(req, map[string]string{"connectionId": saved.ID.String()})
	rec := httptest.NewRecorder()
	h.DeleteConnection(rec, req, nil, deletingUser, provider)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete status = %d", rec.Code)
	}
	var rows []events.Event
	if err := provider.EventsPersister.DB.Find(&rows).Error; err != nil {
		t.Fatalf("read events: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("got %d rows, want resolved condition and deletion", len(rows))
	}
	for _, row := range rows {
		if row.ID == opened.Event.ID && row.ResolvedAt == nil {
			t.Error("other owner's condition remains open")
		}
	}
	if got := receiveEvent(t, deletingEvents); got.Owner == nil || *got.Owner != deletingUser.ID || got.Action != "delete" ||
		got.CorrelationKey != nil || got.ResolvedAt != nil {
		t.Fatalf("deleting user's event = %+v", got)
	}
}

func TestDeleteContextResolvesTheLinkedConnectionCondition(t *testing.T) {
	synctest.Test(t, testDeleteContextResolvesTheLinkedConnectionCondition)
}

func testDeleteContextResolvesTheLinkedConnectionCondition(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)
	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	owner := uuid.Must(uuid.NewV4())
	saved, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
		Name: "shared", Kind: "kubernetes", ConnectionType: "platform", Status: connections.CONNECTED,
	})
	if err != nil {
		t.Fatalf("save connection: %v", err)
	}
	contextID := uuid.Must(uuid.NewV4()).String()
	k8sContext := models.K8sContext{ID: contextID, ConnectionID: saved.ID.String(), Name: saved.Name}
	if _, err := provider.MesheryK8sContextPersister.SaveMesheryK8sContext(k8sContext); err != nil {
		t.Fatalf("save context: %v", err)
	}
	key := models.KubernetesUnreachableConditionKey(saved.ID)
	opened, err := provider.PersistEvent(*events.NewEvent().FromOwner(owner).WithCategory("connection").
		WithAction("update").WithSeverity(events.Error).WithCorrelationKey(key).WithLastSeenAt(time.Now().Add(time.Hour)).Build(), "")
	if err != nil {
		t.Fatalf("open condition: %v", err)
	}
	ownerEvents, stopOwner := h.config.EventBroadcaster.Subscribe(owner)
	defer stopOwner()
	userEvents, stopUser := h.config.EventBroadcaster.Subscribe(user.ID)
	defer stopUser()

	req := httptest.NewRequest(http.MethodDelete, "/api/system/kubernetes/contexts/"+contextID, nil)
	ctx := context.WithValue(req.Context(), models.TokenCtxKey, "token")
	ctx = context.WithValue(ctx, models.UserCtxKey, user)
	req = mux.SetURLVars(req.WithContext(ctx), map[string]string{"id": contextID})
	rec := httptest.NewRecorder()
	h.DeleteContext(rec, req, nil, user, provider)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete status = %d. body: %s", rec.Code, rec.Body.String())
	}
	if got := receiveEvent(t, ownerEvents); got.ID != opened.Event.ID || got.ResolvedAt == nil {
		t.Fatalf("owner's event = %+v, want the resolved original condition", got)
	}
	if got := receiveEvent(t, userEvents); got.Action != "delete" || got.ActedUpon != saved.ID ||
		got.CorrelationKey != nil || got.ResolvedAt != nil {
		t.Fatalf("deleting user's event = %+v, want a successful deletion without outage history", got)
	}
	conn, err := provider.ConnectionPersister.GetConnection(saved.ID, "")
	if err != nil || conn.Status != connections.DELETED {
		t.Fatalf("linked connection = %+v, error %v, want deleted", conn, err)
	}
}

func TestDeleteContextReturnsNotFoundWhenBindingWasReplaced(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)
	persister := provider.ConnectionPersister
	connection, err := persister.SaveConnection(&connections.Connection{Kind: "kubernetes", Status: connections.CONNECTED})
	require.NoError(t, err)
	kube := models.K8sContext{ID: uuid.Must(uuid.NewV4()).String(), ConnectionID: connection.ID.String()}
	require.NoError(t, persister.DB.Create(&kube).Error)
	createdAt := time.Now().Add(time.Minute).Truncate(time.Microsecond)
	require.NoError(t, persister.DB.Callback().Create().Before("gorm:create").Register("test:replace_context_after_read", func(tx *gorm.DB) {
		if event, ok := tx.Statement.Dest.(*events.Event); ok && strings.HasPrefix(event.Description, "Delete request received") {
			changed := tx.Session(&gorm.Session{NewDB: true}).Model(&models.K8sContext{}).
				Where("id = ?", kube.ID).UpdateColumn("created_at", createdAt)
			_ = tx.AddError(changed.Error)
		}
	}))
	req := httptest.NewRequest(http.MethodDelete, "/api/system/kubernetes/contexts/"+kube.ID, nil)
	req = req.WithContext(context.WithValue(req.Context(), models.TokenCtxKey, "token"))
	req = mux.SetURLVars(req, map[string]string{"id": kube.ID})
	rec := httptest.NewRecorder()
	h.DeleteContext(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, provider)
	require.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())
	stored, err := persister.GetConnection(connection.ID, "")
	require.NoError(t, err)
	require.Equal(t, connections.CONNECTED, stored.Status)
}

func TestLocalKubernetesDeletionRollsBackOnEventFailure(t *testing.T) {
	for _, method := range []string{"connection delete", "context delete", "status update"} {
		t.Run(method, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h, provider := newDeleteConnectionFixture(t)
				user := &models.User{ID: uuid.Must(uuid.NewV4())}
				owner := uuid.Must(uuid.NewV4())
				saved, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
					Name: "shared", ConnectionType: "platform", Status: connections.CONNECTED,
				})
				if err != nil {
					t.Fatalf("save connection: %v", err)
				}
				deleted := make(chan struct{}, 1)
				k8sContext := models.K8sContext{ID: strings.ReplaceAll(saved.ID.String(), "-", ""), Name: saved.Name}
				if _, err := provider.MesheryK8sContextPersister.SaveMesheryK8sContext(k8sContext); err != nil {
					t.Fatalf("save context: %v", err)
				}
				machine := &machines.StateMachine{
					ID: saved.ID, Name: "kubernetes", CurrentState: machines.CONNECTED, Log: h.log, Provider: provider,
					Context: &kubernetes.MachineCtx{K8sContext: k8sContext},
					States: machines.States{
						machines.CONNECTED: {Events: machines.Events{machines.Delete: machines.DELETED}},
						machines.DELETED:   {Action: &recordingDeleteAction{deleted: deleted}},
					},
				}
				h.ConnectionToStateMachineInstanceTracker.Add(saved.ID, machine)
				key := models.KubernetesUnreachableConditionKey(saved.ID)
				if _, err := provider.PersistEvent(*events.NewEvent().FromOwner(owner).WithCategory("connection").
					WithAction("update").WithSeverity(events.Error).WithCorrelationKey(key).Build(), ""); err != nil {
					t.Fatalf("open condition: %v", err)
				}
				stream, stop := h.config.EventBroadcaster.Subscribe(owner)
				defer stop()
				if err := provider.EventsPersister.DB.Callback().Update().Before("gorm:update").Register("test:fail_resolution", func(tx *gorm.DB) {
					if tx.Statement.Table == "events" {
						_ = tx.AddError(errors.New("simulated event update failure"))
					}
				}); err != nil {
					t.Fatalf("register update callback: %v", err)
				}

				retire := func() *httptest.ResponseRecorder {
					rec := httptest.NewRecorder()
					switch method {
					case "connection delete":
						req := httptest.NewRequest(http.MethodDelete, "/api/integrations/connections/"+saved.ID.String(), nil)
						h.DeleteConnection(rec, mux.SetURLVars(req, map[string]string{"connectionId": saved.ID.String()}), nil, user, provider)
					case "context delete":
						req := httptest.NewRequest(http.MethodDelete, "/api/system/kubernetes/contexts/"+saved.ID.String(), nil)
						req = req.WithContext(context.WithValue(req.Context(), models.TokenCtxKey, "token"))
						h.DeleteContext(rec, mux.SetURLVars(req, map[string]string{"id": saved.ID.String()}), nil, user, provider)
					case "status update":
						req := httptest.NewRequest(http.MethodPut, "/api/integrations/connections/"+saved.ID.String(), strings.NewReader(`{"status":"deleted"}`))
						h.UpdateConnectionById(rec, mux.SetURLVars(req, map[string]string{"connectionId": saved.ID.String()}), nil, user, provider)
					}
					return rec
				}
				rec := retire()
				synctest.Wait()
				if rec.Code != http.StatusInternalServerError {
					t.Fatalf("status = %d. body: %s", rec.Code, rec.Body.String())
				}
				conn, err := provider.ConnectionPersister.GetConnection(saved.ID, "")
				if err != nil || conn.Status != connections.CONNECTED {
					t.Fatalf("connection = %+v, error %v, want the original connected row", conn, err)
				}
				if _, err := provider.GetK8sContext("", saved.ID.String()); err != nil {
					t.Fatalf("read original Kubernetes context after rollback: %v", err)
				}
				if tracked, ok := h.ConnectionToStateMachineInstanceTracker.Get(saved.ID); !ok || tracked != machine {
					t.Fatal("failed deletion evicted the original state machine")
				}
				select {
				case <-deleted:
					t.Fatal("teardown ran for a rolled-back deletion")
				default:
				}
				var open int64
				if err := provider.EventsPersister.DB.Model(&events.Event{}).
					Where("correlation_key = ? AND resolved_at IS NULL", key).Count(&open).Error; err != nil || open != 1 {
					t.Fatalf("found %d open conditions, error %v, want the original condition", open, err)
				}
				select {
				case unexpected := <-stream:
					t.Fatalf("rolled-back resolution published %+v", unexpected)
				default:
				}

				if err := provider.EventsPersister.DB.Callback().Update().Remove("test:fail_resolution"); err != nil {
					t.Fatalf("remove update callback: %v", err)
				}
				rec = retire()
				synctest.Wait()
				if rec.Code != http.StatusOK || len(deleted) != 1 {
					t.Fatalf("successful retry returned %d and ran teardown %d times. body: %s", rec.Code, len(deleted), rec.Body.String())
				}
				if _, ok := h.ConnectionToStateMachineInstanceTracker.Get(saved.ID); ok {
					t.Fatal("successful retry left the state machine tracked")
				}
				if method == "connection delete" {
					if _, err := provider.GetK8sContext("", saved.ID.String()); !errors.Is(err, gorm.ErrRecordNotFound) {
						t.Fatalf("legacy Kubernetes context lookup after deletion returned %v, want missing", err)
					}
				}
			})
		})
	}
}

func TestPutDeletedRetiresConditionsWithoutKubernetesContext(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)
	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	owner := uuid.Must(uuid.NewV4())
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
	req := httptest.NewRequest(http.MethodPut, "/api/integrations/connections/"+saved.ID.String(), strings.NewReader(`{"status":"deleted"}`))
	rec := httptest.NewRecorder()
	h.UpdateConnectionById(rec, mux.SetURLVars(req, map[string]string{"connectionId": saved.ID.String()}), nil, user, provider)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d. body: %s", rec.Code, rec.Body.String())
	}
	if got := receiveEvent(t, stream); got.ID != opened.Event.ID || got.ResolvedAt == nil {
		t.Fatalf("owner's event = %+v, want the resolved original condition", got)
	}
	conn, err := provider.ConnectionPersister.GetConnection(saved.ID, "")
	if err != nil || conn.Status != connections.DELETED {
		t.Fatalf("connection = %+v, error %v, want deleted", conn, err)
	}
}

func TestPutDeletedClassifiesRetirementByStoredKind(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)
	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	owner := uuid.Must(uuid.NewV4())
	saved, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
		Name: "metrics", Kind: "grafana", ConnectionType: "platform", Status: connections.CONNECTED,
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
	req := httptest.NewRequest(http.MethodPut, "/api/integrations/connections/"+saved.ID.String(),
		strings.NewReader(`{"status":"deleted","kind":"kubernetes"}`))
	rec := httptest.NewRecorder()
	h.UpdateConnectionById(rec, mux.SetURLVars(req, map[string]string{"connectionId": saved.ID.String()}), nil, user, provider)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200. body: %s", rec.Code, rec.Body.String())
	}
	conn, err := provider.ConnectionPersister.GetConnection(saved.ID, "")
	if err != nil || conn.Status != connections.DELETED || conn.Kind != "kubernetes" {
		t.Fatalf("connection = %+v, error = %v, want updated kind and status", conn, err)
	}
	var rows []events.Event
	if err := provider.EventsPersister.DB.Where("correlation_key = ?", key).Find(&rows).Error; err != nil {
		t.Fatalf("read conditions: %v", err)
	}
	if len(rows) != 1 || rows[0].ID != opened.Event.ID || rows[0].ResolvedAt != nil {
		t.Fatalf("conditions = %+v, want only the original open condition", rows)
	}
}

func TestLocalRetirementClassifiesLegacyConnectionAfterImport(t *testing.T) {
	for _, method := range []string{http.MethodDelete, http.MethodPut} {
		t.Run(method, func(t *testing.T) {
			h, provider := newDeleteConnectionFixture(t)
			kube := models.K8sContext{Name: "legacy"}
			kubeID, err := models.K8sContextGenerateID(kube)
			require.NoError(t, err)
			id := uuid.FromStringOrNil(kubeID)
			conn, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{ID: id, Status: connections.NOTFOUND})
			require.NoError(t, err)
			deleted := make(chan struct{}, 1)
			inst, err := kubernetes.New(id.String(), uuid.Nil, h.log)
			require.NoError(t, err)
			inst.Provider = provider
			inst.ConnectionCreatedAt = &conn.CreatedAt
			inst.Context = &kubernetes.MachineCtx{K8sContext: models.K8sContext{ID: kubeID, ConnectionID: id.String()}}
			inst.States[machines.DELETED] = machines.State{Action: &recordingDeleteAction{deleted: deleted}}
			h.ConnectionToStateMachineInstanceTracker.Add(id, inst)
			user := &models.User{ID: uuid.Must(uuid.NewV4())}
			key := models.KubernetesUnreachableConditionKey(id)
			opened, err := provider.PersistEvent(*events.NewEvent().FromOwner(user.ID).WithCategory("connection").
				WithAction("update").WithSeverity(events.Error).WithCorrelationKey(key).Build(), "")
			require.NoError(t, err)
			var paused atomic.Bool
			read, release := make(chan struct{}), make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			defer unblock()
			db := provider.ConnectionPersister.DB
			require.NoError(t, db.Callback().Query().After("gorm:query").Register("test:pause_legacy_connection_read", func(tx *gorm.DB) {
				if tx.Statement.Table == "connections" && paused.CompareAndSwap(false, true) {
					close(read)
					<-release
				}
			}))
			req := httptest.NewRequest(method, "/api/integrations/connections/"+id.String(), strings.NewReader(`{"status":"deleted"}`))
			req = mux.SetURLVars(req, map[string]string{"connectionId": id.String()})
			rec := httptest.NewRecorder()
			done := make(chan struct{})
			go func() {
				defer close(done)
				if method == http.MethodDelete {
					h.DeleteConnection(rec, req, nil, user, provider)
				} else {
					h.UpdateConnectionById(rec, req, nil, user, provider)
				}
			}()
			select {
			case <-read:
			case <-time.After(5 * time.Second):
				t.Fatal("handler did not observe the legacy connection")
			}
			imported, err := provider.SaveLocalK8sContext(&kube, nil)
			require.NoError(t, err)
			require.True(t, imported.CreatedAt.Equal(conn.CreatedAt))
			unblock()
			<-done
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			select {
			case <-deleted:
			case <-time.After(5 * time.Second):
				t.Fatal("retirement did not schedule Kubernetes teardown")
			}
			var condition events.Event
			require.NoError(t, db.Take(&condition, "id = ?", opened.Event.ID).Error)
			require.NotNil(t, condition.ResolvedAt)
			if method == http.MethodDelete {
				require.ErrorIs(t, db.Take(&models.K8sContext{}, "id = ?", kube.ID).Error, gorm.ErrRecordNotFound)
			} else {
				stored, err := provider.ConnectionPersister.GetConnection(id, "")
				require.NoError(t, err)
				require.Equal(t, connections.DELETED, stored.Status)
			}
		})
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

	key := models.KubernetesUnreachableConditionKey(saved.ID)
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
	require.Eventually(t, func() bool {
		_, tracked := h.ConnectionToStateMachineInstanceTracker.Get(saved.ID)
		return !tracked
	}, 5*time.Second, 10*time.Millisecond, "the deleted connection's machine is still tracked")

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
	deleted  chan struct{}
	onDelete func()
}

func (a *recordingDeleteAction) ExecuteOnEntry(context.Context, interface{}, interface{}) (machines.EventType, *events.Event, error) {
	return machines.NoOp, nil, nil
}

func (a *recordingDeleteAction) Execute(context.Context, interface{}, interface{}) (machines.EventType, *events.Event, error) {
	if a.onDelete != nil {
		a.onDelete()
	}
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

	teardownStarted := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	action := &recordingDeleteAction{onDelete: func() {
		defer func() { <-release }()
		close(teardownStarted)
		if _, err := provider.ConnectionPersister.GetConnection(saved.ID, ""); !errors.Is(err, gorm.ErrRecordNotFound) {
			t.Errorf("teardown observed connection lookup error %v, want the committed deletion", err)
		}
	}}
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

	response := make(chan *httptest.ResponseRecorder, 1)
	go func() { response <- deleteConnection(t, h, provider, saved.ID) }()
	select {
	case rec := <-response:
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	case <-time.After(5 * time.Second):
		t.Fatal("the delete response waited for blocked teardown")
	}
	select {
	case <-teardownStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("teardown did not start after deletion")
	}
	unblock()
	require.Eventually(t, func() bool {
		_, tracked := h.ConnectionToStateMachineInstanceTracker.Get(saved.ID)
		return !tracked
	}, 5*time.Second, 10*time.Millisecond, "teardown left the machine tracked")

	if _, err := provider.ConnectionPersister.GetConnection(saved.ID, ""); err == nil {
		t.Error("expected connection to be deleted from database")
	}
}

func TestDeleteConnectionTearsDownMachineTrackedDuringRetirement(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)
	tracker := h.ConnectionToStateMachineInstanceTracker
	conn, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
		Name: "shared", Kind: "kubernetes", ConnectionType: "platform", Status: connections.CONNECTED,
	})
	if err != nil {
		t.Fatal(err)
	}
	k8sContext := models.K8sContext{ID: conn.ID.String(), ConnectionID: conn.ID.String(), Name: conn.Name}
	if _, err := provider.MesheryK8sContextPersister.SaveMesheryK8sContext(k8sContext); err != nil {
		t.Fatal(err)
	}

	k8sContext, err = provider.GetK8sContext("", k8sContext.ID)
	if err != nil {
		t.Fatal(err)
	}

	retiring := make(chan struct{})
	proceed := make(chan struct{}, 1)
	if err := provider.ConnectionPersister.DB.Callback().Delete().Before("gorm:delete").Register("test:await_machine", func(tx *gorm.DB) {
		if tx.Statement.Table == "connections" {
			close(retiring)
			<-proceed
		}
	}); err != nil {
		t.Fatal(err)
	}
	defer func() {
		select {
		case proceed <- struct{}{}:
		default:
		}
	}()

	response := make(chan *httptest.ResponseRecorder, 1)
	go func() { response <- deleteConnection(t, h, provider, conn.ID) }()
	select {
	case <-retiring:
	case <-time.After(5 * time.Second):
		t.Fatal("deletion never entered the retirement transaction")
	}

	machineCtx := &kubernetes.MachineCtx{K8sContext: k8sContext}
	assign := func(_ context.Context, ctx interface{}, _ logger.Handler) (interface{}, *events.Event, error) {
		return ctx, nil, nil
	}
	inst, err := helpers.InitializeMachineWithContext(machineCtx, context.Background(), conn.ID, uuid.Nil, tracker, h.log, provider, machines.InitialState, "kubernetes", assign, nil)
	if err != nil {
		t.Fatalf("initialize live machine during retirement: %v", err)
	}
	deleted := make(chan struct{}, 1)
	inst.States[machines.DELETED] = machines.State{Action: &recordingDeleteAction{deleted: deleted}}
	proceed <- struct{}{}

	select {
	case rec := <-response:
		if rec.Code != http.StatusOK {
			t.Fatalf("delete returned %d. body: %s", rec.Code, rec.Body.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("deletion did not finish")
	}
	select {
	case <-deleted:
	case <-time.After(5 * time.Second):
		t.Fatal("teardown did not run on the live machine")
	}
	require.Eventually(t, func() bool {
		_, tracked := tracker.Get(conn.ID)
		return !tracked
	}, 5*time.Second, 10*time.Millisecond, "deletion left the live machine tracked")
	if inst, err := helpers.InitializeMachineWithContext(machineCtx, context.Background(), conn.ID, uuid.Nil, tracker, h.log, provider, machines.InitialState, "kubernetes", assign, nil); inst != nil || !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("stale initialization returned machine %v, error %v, want missing connection", inst, err)
	}
}

func TestKubernetesTeardownLeavesActiveReplacement(t *testing.T) {
	for _, tc := range []struct {
		name            string
		hardDelete      bool
		initializeFirst bool
	}{
		{name: "hard delete, teardown first", hardDelete: true},
		{name: "hard delete, initialization first", hardDelete: true, initializeFirst: true},
		{name: "soft delete followed by reactivation"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, provider := newDeleteConnectionFixture(t)
			tracker := h.ConnectionToStateMachineInstanceTracker
			ctx := context.Background()
			operatorTracker := models.NewOperatorTracker(false)
			registration := models.NewComponentsRegistrationHelper(h.log)
			api := httptest.NewServer(http.NotFoundHandler())
			defer api.Close()
			k8sContext := models.K8sContext{
				Name: "shared", Server: api.URL,
				Cluster: map[string]interface{}{"name": "shared", "cluster": map[string]interface{}{"server": api.URL}},
				Auth:    map[string]interface{}{"name": "user", "user": map[string]interface{}{"token": "test"}},
			}
			original, err := provider.SaveK8sContext("", k8sContext, nil)
			if err != nil {
				t.Fatal(err)
			}
			newRunningMachineContext := func(connectionID uuid.UUID) (*kubernetes.MachineCtx, <-chan struct{}) {
				t.Helper()
				kube, err := provider.GetK8sContext("", connectionID.String())
				if err != nil {
					t.Fatal(err)
				}
				ctrls := models.NewMesheryControllersHelper(h.log, models.NewOperatorDeploymentConfig(nil), provider.GetGenericPersister(), nil, provider, h.SystemID)
				ctrls.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeEmbedded).AddMeshsyncDataHandlers(ctx, kube, uuid.Nil, *h.SystemID, provider)
				handler := ctrls.GetMeshSyncDataHandlersForEachContext()
				if handler == nil {
					t.Fatal("MeshSync fixture did not attach its data handler")
				}
				stopped := make(chan struct{})
				stop := handler.StopFunc
				handler.StopFunc = func() {
					stop()
					close(stopped)
				}
				t.Cleanup(func() { ctrls.RemoveMeshSyncDataHandler(ctx, kube.ID) })
				return &kubernetes.MachineCtx{K8sContext: kube, MesheryCtrlsHelper: ctrls}, stopped
			}
			var oldStopped <-chan struct{}
			if tc.hardDelete {
				var oldCtx *kubernetes.MachineCtx
				oldCtx, oldStopped = newRunningMachineContext(original.ID)
				oldCtx.OperatorTracker = operatorTracker
				oldCtx.K8sCompRegHelper = registration.UpdateContexts([]*models.K8sContext{&oldCtx.K8sContext})
				oldCtx.MesheryCtrlsHelper.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeOperator).
					DeployUndeployedOperators(operatorTracker, oldCtx.K8sContext).
					SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeEmbedded)
				require.Len(t, operatorTracker.OperatorConsumers(oldCtx.K8sContext), 1)
				tracker.Add(original.ID, &machines.StateMachine{ID: original.ID, ConnectionCreatedAt: &original.CreatedAt, Context: oldCtx})
			}
			deletion := events.NewEvent().ActedUpon(original.ID).FromOwner(uuid.Must(uuid.NewV4())).
				WithCategory("connection").WithAction("delete").Build()
			var update *connections.ConnectionPayload
			if !tc.hardDelete {
				update = &connections.ConnectionPayload{Status: connections.DELETED}
			}
			retired, _, _, _, err := provider.RetireConnection(*deletion, original.CreatedAt, update, nil)
			if err != nil {
				t.Fatal(err)
			}
			current, err := provider.SaveK8sContext("", k8sContext, nil)
			if err != nil || current.ID != original.ID {
				t.Fatalf("re-import returned connection %+v, error %v", current, err)
			}
			if _, _, err := provider.UpdateConnectionStatusByID("", current.ID, connections.CONNECTED); err != nil {
				t.Fatal(err)
			}
			machineCtx, liveStopped := newRunningMachineContext(current.ID)
			assign := func(_ context.Context, ctx interface{}, _ logger.Handler) (interface{}, *events.Event, error) {
				return ctx, nil, nil
			}
			if tc.hardDelete && !tc.initializeFirst {
				if _, err := helpers.TeardownKubernetesConnection(ctx, machineCtx, retired, true, uuid.Nil, tracker, h.log, provider); err != nil {
					t.Fatal(err)
				}
				if _, tracked := tracker.Get(current.ID); tracked {
					t.Fatal("the machine for the original connection survived hard deletion")
				}
			}
			live, err := helpers.InitializeMachineWithContext(machineCtx, ctx, current.ID, uuid.Nil, tracker, h.log, provider, machines.InitialState, "kubernetes", assign, nil)
			if err != nil {
				t.Fatal(err)
			}
			deleted := make(chan struct{}, 1)
			live.States[machines.DELETED] = machines.State{Action: &recordingDeleteAction{deleted: deleted}}
			if tc.hardDelete {
				select {
				case <-oldStopped:
				default:
					t.Fatal("evicted machine did not stop its MeshSync handler")
				}
				require.Empty(t, operatorTracker.OperatorConsumers(machineCtx.K8sContext))
				_, registered := registration.GetContextRegistrationStatus(machineCtx.K8sContext.ID)
				require.False(t, registered)
			}
			if _, err := helpers.TeardownKubernetesConnection(ctx, machineCtx, retired, tc.hardDelete, uuid.Nil, tracker, h.log, provider); err != nil {
				t.Fatal(err)
			}
			select {
			case <-liveStopped:
				t.Fatal("old teardown stopped the replacement's MeshSync handler")
			default:
			}
			if tracked, ok := tracker.Get(current.ID); !ok || tracked != live || len(deleted) != 0 {
				t.Fatalf("obsolete teardown changed the live machine, tracked=%t, teardown calls=%d", ok, len(deleted))
			}
			stored, err := provider.ConnectionPersister.GetConnection(current.ID, "")
			if err != nil || stored.Status != connections.CONNECTED {
				t.Fatalf("stored replacement = %+v, error %v, want connected", stored, err)
			}
		})
	}
}

func TestKubernetesTeardownSerializesReplacementWrites(t *testing.T) {
	for _, mode := range []string{"hard delete and import", "soft delete and reactivate"} {
		t.Run(mode, func(t *testing.T) {
			h, provider := newDeleteConnectionFixture(t)
			kube := models.K8sContext{Name: "cluster"}
			original, err := provider.SaveLocalK8sContext(&kube, nil)
			require.NoError(t, err)
			hard := mode == "hard delete and import"
			var update *connections.ConnectionPayload
			if !hard {
				update = &connections.ConnectionPayload{Status: connections.DELETED}
			}
			deletion := events.NewEvent().ActedUpon(original.ID).FromOwner(uuid.Must(uuid.NewV4())).Build()
			retired, _, _, _, err := provider.RetireConnection(*deletion, original.CreatedAt, update, nil)
			require.NoError(t, err)
			ctx := context.Background()
			tracker := h.ConnectionToStateMachineInstanceTracker
			machineCtx := &kubernetes.MachineCtx{K8sContext: kube}
			inst, err := kubernetes.New(original.ID.String(), uuid.Nil, h.log)
			require.NoError(t, err)
			inst.Provider = provider
			inst.Context = machineCtx
			inst.ConnectionCreatedAt = &original.CreatedAt
			started, release := make(chan struct{}), make(chan struct{})
			finish := sync.OnceFunc(func() { close(release) })
			defer finish()
			inst.States[machines.DELETED] = machines.State{Action: &recordingDeleteAction{onDelete: func() {
				close(started)
				<-release
			}}}
			tracker.Add(original.ID, inst)
			teardownDone := make(chan error, 1)
			go func() {
				_, err := helpers.TeardownKubernetesConnection(ctx, machineCtx, retired, hard, uuid.Nil, tracker, h.log, provider)
				teardownDone <- err
			}()
			select {
			case <-started:
			case err := <-teardownDone:
				t.Fatalf("teardown returned before starting cleanup: %v", err)
			case <-time.After(5 * time.Second):
				t.Fatal("teardown did not start")
			}

			writerStarted, writeDone := make(chan struct{}), make(chan error, 1)
			go func() {
				close(writerStarted)
				if hard {
					replacement := models.K8sContext{Name: kube.Name}
					_, err := provider.SaveLocalK8sContext(&replacement, nil)
					writeDone <- err
					return
				}
				_, _, _, err := provider.UpdateKubernetesConnection(retired, &connections.ConnectionPayload{Status: connections.CONNECTED}, uuid.Nil)
				writeDone <- err
			}()
			<-writerStarted
			select {
			case err := <-writeDone:
				t.Fatalf("replacement write crossed retired cleanup: %v", err)
			case <-time.After(200 * time.Millisecond):
			}
			finish()
			require.NoError(t, <-teardownDone)
			require.NoError(t, <-writeDone)
			current, err := provider.ConnectionPersister.GetConnection(original.ID, "")
			require.NoError(t, err)
			if hard {
				require.False(t, current.CreatedAt.Equal(original.CreatedAt))
			} else {
				require.Equal(t, connections.CONNECTED, current.Status)
			}
		})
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

	require.Eventually(t, func() bool {
		_, tracked := h.ConnectionToStateMachineInstanceTracker.Get(saved.ID)
		return !tracked
	}, 5*time.Second, 10*time.Millisecond, "teardown left the uninitialized machine tracked")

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
