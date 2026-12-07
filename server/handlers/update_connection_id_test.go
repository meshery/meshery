package handlers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshery/server/machines/kubernetes"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/schemas/models/core"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// putConnection sends PUT /api/integrations/connections/{connectionId} with a
// body that carries no id, as the UI's partial updates do.
func putConnection(h *Handler, provider models.Provider, id string) *httptest.ResponseRecorder {
	return putConnectionBody(h, provider, id, `{"name":"renamed","kind":"prometheus"}`)
}

// putConnectionBody sends PUT /api/integrations/connections/{connectionId} with
// an explicit JSON body.
func putConnectionBody(h *Handler, provider models.Provider, id, body string) *httptest.ResponseRecorder {
	return putConnectionBodyForUser(h, provider, id, body, uuid.Must(uuid.NewV4()))
}

func putConnectionBodyForUser(h *Handler, provider models.Provider, id, body string, userID core.Uuid) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPut, "/api/integrations/connections/"+id, strings.NewReader(body))
	req = mux.SetURLVars(req, map[string]string{"connectionId": id})
	rec := httptest.NewRecorder()
	h.UpdateConnectionById(rec, req, nil, &models.User{ID: userID}, provider)
	return rec
}

func TestPutKubernetesStatusRequiresObservedInstance(t *testing.T) {
	for _, status := range []string{"ignored", "deleted"} {
		t.Run(status, func(t *testing.T) {
			testPutKubernetesStatusRequiresObservedInstance(t, status)
		})
	}
}

func testPutKubernetesStatusRequiresObservedInstance(t *testing.T, status string) {
	t.Helper()
	for _, replace := range []bool{false, true} {
		name := "deleted"
		if replace {
			name = "replaced"
		}
		t.Run(name, func(t *testing.T) {
			h, provider := newDeleteConnectionFixture(t)
			persister := provider.ConnectionPersister
			original, err := persister.SaveConnection(&connections.Connection{
				Name: "original", Kind: "kubernetes", Status: connections.CONNECTED, CreatedAt: time.Now().Add(-time.Minute),
			})
			require.NoError(t, err)
			changed := false
			require.NoError(t, persister.DB.Callback().Query().After("gorm:query").Register("test:replace_after_put_lookup", func(tx *gorm.DB) {
				if changed || tx.Statement.Table != "connections" {
					return
				}
				changed = true
				_, err := provider.DeleteConnection(nil, original.ID)
				require.NoError(t, err)
				if replace {
					_, err := persister.SaveConnection(&connections.Connection{
						ID: original.ID, Name: "replacement", Kind: "kubernetes", Status: connections.DISCOVERED,
					})
					require.NoError(t, err)
				}
			}))
			rec := putConnectionBody(h, provider, original.ID.String(), `{"status":"`+status+`"}`)
			require.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())
			stored, err := persister.GetConnection(original.ID, "")
			if replace {
				require.NoError(t, err)
				assert.Equal(t, "replacement", stored.Name)
				assert.Equal(t, connections.DISCOVERED, stored.Status)
			} else {
				require.ErrorIs(t, err, gorm.ErrRecordNotFound)
			}
		})
	}
}

func TestLocalRediscoveryUsesLinkedContextWhenIDsCollide(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)
	persister := provider.ConnectionPersister
	target, err := persister.SaveConnection(&connections.Connection{Kind: "kubernetes", Status: connections.CONNECTED})
	require.NoError(t, err)
	other, err := persister.SaveConnection(&connections.Connection{Kind: "kubernetes", Status: connections.CONNECTED})
	require.NoError(t, err)
	linked := models.K8sContext{ID: uuid.Must(uuid.NewV4()).String(), Name: "target", ConnectionID: target.ID.String()}
	alias := models.K8sContext{ID: target.ID.String(), Name: "other", ConnectionID: other.ID.String()}
	require.NoError(t, persister.DB.Create(&linked).Error)
	require.NoError(t, persister.DB.Create(&alias).Error)

	probed := make(chan struct{}, 1)
	inst, err := kubernetes.New(target.ID.String(), uuid.Nil, h.log)
	require.NoError(t, err)
	inst.Provider = provider
	inst.ConnectionCreatedAt = &target.CreatedAt
	inst.Context = &kubernetes.MachineCtx{K8sContext: linked}
	inst.States[machines.DISCOVERED] = machines.State{Action: &recordingDeleteAction{deleted: probed}}
	h.ConnectionToStateMachineInstanceTracker.Add(target.ID, inst)

	rec := putConnectionBody(h, provider, target.ID.String(), `{"status":"discovered"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	select {
	case <-probed:
	case <-time.After(5 * time.Second):
		t.Fatal("rediscovery did not run on the linked machine")
	}
	stored, err := persister.GetConnection(other.ID, "")
	require.NoError(t, err)
	require.Equal(t, connections.CONNECTED, stored.Status)
}

func TestLocalDisconnectRetryDoesNotDispatchAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, provider := newDeleteConnectionFixture(t)
		persister := provider.ConnectionPersister
		connection, err := persister.SaveConnection(&connections.Connection{Kind: "kubernetes", Status: connections.CONNECTED})
		require.NoError(t, err)
		linked := models.K8sContext{ID: connection.ID.String(), ConnectionID: connection.ID.String()}
		require.NoError(t, persister.DB.Create(&linked).Error)
		machineCtx := &kubernetes.MachineCtx{K8sContext: linked}
		inst, err := kubernetes.New(connection.ID.String(), uuid.Nil, h.log)
		require.NoError(t, err)
		inst.Provider = provider
		inst.ConnectionCreatedAt = &connection.CreatedAt
		inst.Context = machineCtx
		inst.CurrentState = machines.CONNECTED
		h.ConnectionToStateMachineInstanceTracker.Add(connection.ID, inst)

		failLookup := true
		require.NoError(t, persister.DB.Callback().Query().Before("gorm:query").Register("test:disconnect_context_lookup", func(tx *gorm.DB) {
			if failLookup && tx.Statement.Table == "k8s_contexts" {
				failLookup = false
				_ = tx.AddError(errors.New("temporary context lookup failure"))
			}
		}))
		body := `{"status":"disconnected"}`
		require.Equal(t, http.StatusOK, putConnectionBody(h, provider, connection.ID.String(), body).Code)
		synctest.Wait()
		require.False(t, machineCtx.IsDisconnected())
		require.Equal(t, http.StatusOK, putConnectionBody(h, provider, connection.ID.String(), body).Code)
		synctest.Wait()
		require.True(t, machineCtx.IsDisconnected())
		require.Equal(t, http.StatusOK, putConnectionBody(h, provider, connection.ID.String(), body).Code)
		synctest.Wait()

		var failures int64
		require.NoError(t, provider.EventsPersister.DB.Model(&events.Event{}).
			Where("acted_upon = ? AND severity = ?", connection.ID, events.Error).Count(&failures).Error)
		require.EqualValues(t, 1, failures, "only the first lookup failure should produce an error")
	})
}

func TestLocalManualRecoveryRetriesWithOriginalOwner(t *testing.T) {
	for _, status := range []connections.ConnectionStatus{connections.DISCOVERED, connections.CONNECTED} {
		t.Run(string(status), func(t *testing.T) {
			t.Run("missed dispatch", func(t *testing.T) {
				testManualRecoveryRetry(t, status, true)
			})
			t.Run("failed outcome commit", func(t *testing.T) {
				testManualRecoveryRetry(t, status, false)
			})
		})
	}
}

func testManualRecoveryRetry(t *testing.T, status connections.ConnectionStatus, failLookup bool) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		h, provider := newDeleteConnectionFixture(t)
		persister := provider.ConnectionPersister
		conn, err := persister.SaveConnection(&connections.Connection{Kind: "kubernetes", Status: connections.NOTFOUND})
		require.NoError(t, err)
		linked := models.K8sContext{ID: conn.ID.String(), ConnectionID: conn.ID.String()}
		require.NoError(t, persister.DB.Create(&linked).Error)
		probe := &resolvingProbeAction{probed: make(chan struct{}, 2)}
		inst := &machines.StateMachine{
			ID: conn.ID, Name: "kubernetes", CurrentState: machines.NOTFOUND, ConnectionCreatedAt: &conn.CreatedAt,
			Log: h.log, Provider: provider, Context: &kubernetes.MachineCtx{K8sContext: linked},
			ConditionComponent: models.KubernetesConnectionConditionComponent, States: healthyDiscoveryStates(probe),
		}
		h.ConnectionToStateMachineInstanceTracker.Add(conn.ID, inst)
		owner := uuid.Must(uuid.NewV4())
		if failLookup {
			require.NoError(t, persister.DB.Callback().Query().Before("gorm:query").Register("test:manual_context_lookup", func(tx *gorm.DB) {
				if tx.Statement.Table == "k8s_contexts" {
					_ = tx.AddError(errors.New("temporary context lookup failure"))
				}
			}))
		} else {
			require.NoError(t, provider.EventsPersister.DB.Callback().Create().Before("gorm:create").Register("test:manual_outcome_commit", func(tx *gorm.DB) {
				if event, ok := tx.Statement.Dest.(*events.Event); ok && event.Description == "kubernetes connection changed to connected" {
					_ = tx.AddError(errors.New("temporary outcome transaction failure"))
				}
			}))
		}
		body := `{"status":"` + string(status) + `"}`
		require.Equal(t, http.StatusOK, putConnectionBodyForUser(h, provider, conn.ID.String(), body, owner).Code)
		synctest.Wait()
		if failLookup {
			require.Empty(t, probe.probed)
			require.NoError(t, persister.DB.Callback().Query().Remove("test:manual_context_lookup"))
			_, err := h.runBackgroundDiscovery(context.Background(), inst, provider, "", uuid.Must(uuid.NewV4()), nil)
			require.NoError(t, err)
		} else {
			require.Len(t, probe.probed, 1)
			<-probe.probed
			committed, err := persister.GetConnection(conn.ID, "")
			require.NoError(t, err)
			require.Equal(t, connections.CONNECTED, committed.Status)
			require.NoError(t, provider.EventsPersister.DB.Callback().Create().Remove("test:manual_outcome_commit"))
			require.Equal(t, http.StatusOK, putConnectionBody(h, provider, conn.ID.String(), body).Code)
			synctest.Wait()
			retried, err := persister.GetConnection(conn.ID, "")
			require.NoError(t, err)
			require.True(t, models.SameConnectionTransition(retried, committed), "retry must keep the committed transition")
		}
		require.Len(t, probe.probed, 1)
		var completion events.Event
		require.NoError(t, provider.EventsPersister.DB.Take(&completion,
			"acted_upon = ? AND owner = ? AND description = ?", conn.ID, owner, "kubernetes connection changed to connected").Error)
		require.Equal(t, events.Informational, completion.Severity)
	})
}

func TestLocalManualRecoveryPreemptsRunningBackground(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, provider := newDeleteConnectionFixture(t)
		persister := provider.ConnectionPersister
		conn, err := persister.SaveConnection(&connections.Connection{Kind: "kubernetes", Status: connections.DISCOVERED})
		require.NoError(t, err)
		release := make(chan struct{})
		unblock := sync.OnceFunc(func() { close(release) })
		defer unblock()
		probe := &blockingRecoveryProbe{resolvingProbeAction: &resolvingProbeAction{probed: make(chan struct{}, 1)}, release: release}
		inst := &machines.StateMachine{
			ID: conn.ID, Name: "kubernetes", CurrentState: machines.DISCOVERED, ConnectionCreatedAt: &conn.CreatedAt,
			Log: h.log, Provider: provider, States: healthyDiscoveryStates(probe),
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			_, _, _ = inst.SendDiscovery(context.Background(), nil)
		}()
		synctest.Wait()
		_, _, _, err = provider.UpdateConnectionRequest(conn,
			&connections.ConnectionPayload{Status: connections.DISCOVERED}, uuid.Must(uuid.NewV4()))
		require.NoError(t, err)
		unblock()
		<-done

		require.Len(t, probe.probed, 1)
		stored, err := persister.GetConnection(conn.ID, "")
		require.NoError(t, err)
		require.Equal(t, connections.DISCOVERED, stored.Status)
	})
}

type blockingRecoveryProbe struct {
	*resolvingProbeAction
	release <-chan struct{}
}

func (a *blockingRecoveryProbe) Execute(ctx context.Context, machineCtx, data interface{}) (machines.EventType, *events.Event, error) {
	<-a.release
	return a.resolvingProbeAction.Execute(ctx, machineCtx, data)
}

func TestLocalConnectRetryPreservesQueuedRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, provider := newDeleteConnectionFixture(t)
		persister := provider.ConnectionPersister
		connection, err := persister.SaveConnection(&connections.Connection{Kind: "kubernetes", Status: connections.NOTFOUND})
		require.NoError(t, err)
		linked := models.K8sContext{ID: connection.ID.String(), ConnectionID: connection.ID.String()}
		require.NoError(t, persister.DB.Create(&linked).Error)
		owner := uuid.Must(uuid.NewV4())
		opened, err := provider.PersistEvent(*events.NewEvent().FromOwner(owner).ActedUpon(connection.ID).
			WithCategory("connection").WithAction("update").WithSeverity(events.Error).
			WithCorrelationKey(models.KubernetesUnreachableConditionKey(connection.ID)).Build(), "")
		require.NoError(t, err)
		release := make(chan struct{})
		unblock := sync.OnceFunc(func() { close(release) })
		defer unblock()
		probe := &blockingRecoveryProbe{resolvingProbeAction: &resolvingProbeAction{probed: make(chan struct{}, 2)}, release: release}
		h.ConnectionToStateMachineInstanceTracker.Add(connection.ID, &machines.StateMachine{
			ID: connection.ID, Name: "kubernetes", CurrentState: machines.NOTFOUND, ConnectionCreatedAt: &connection.CreatedAt,
			Log: h.log, Provider: provider, Context: &kubernetes.MachineCtx{K8sContext: linked},
			ConditionComponent: models.KubernetesConnectionConditionComponent, States: healthyDiscoveryStates(probe),
		})

		body := `{"status":"connected"}`
		require.Equal(t, http.StatusOK, putConnectionBody(h, provider, connection.ID.String(), body).Code)
		synctest.Wait()
		require.Equal(t, http.StatusOK, putConnectionBody(h, provider, connection.ID.String(), body).Code)
		unblock()
		synctest.Wait()

		require.Len(t, probe.probed, 1)
		var stored events.Event
		require.NoError(t, provider.EventsPersister.DB.Take(&stored, "id = ?", opened.Event.ID).Error)
		require.NotNil(t, stored.ResolvedAt, "the accepted reconnect must resolve the outage")
		var failures int64
		require.NoError(t, provider.EventsPersister.DB.Model(&events.Event{}).
			Where("acted_upon = ? AND severity = ?", connection.ID, events.Error).Count(&failures).Error)
		require.Zero(t, failures, "a repeated reconnect must not dispatch a plain Connect")
	})
}

func countConnections(t *testing.T, provider *models.DefaultLocalProvider) int64 {
	t.Helper()
	var n int64
	require.NoError(t, provider.ConnectionPersister.DB.Model(&connections.Connection{}).Count(&n).Error)
	return n
}

// TestUpdateConnectionByIDMalformedIDIsBadRequest checks that an ID that is not
// a UUID is a client error and does not reach the database.
func TestUpdateConnectionByIDMalformedIDIsBadRequest(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)

	rec := putConnection(h, provider, "not-a-uuid")

	assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.Zero(t, countConnections(t, provider), "an update must not create a connection")
}

// TestUpdateConnectionByIDNilIDIsBadRequest checks that the nil ID is a client
// error: issue #22999 requires a malformed or nil ID to answer 400, and
// nothing is written.
func TestUpdateConnectionByIDNilIDIsBadRequest(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)

	rec := putConnection(h, provider, uuid.Nil.String())

	assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.Zero(t, countConnections(t, provider), "an update must not create a connection")
}

// TestUpdateConnectionByIDUnknownIDIsNotFound checks that updating an ID that
// was never issued answers 404 instead of creating a connection under it.
func TestUpdateConnectionByIDUnknownIDIsNotFound(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)

	rec := putConnection(h, provider, uuid.Must(uuid.NewV4()).String())

	assert.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())
	assert.Zero(t, countConnections(t, provider), "an update must not create a connection")
}

// failingLookupProvider wraps a real provider and fails the existence lookup
// with a non-404 error, as a database outage would.
type failingLookupProvider struct {
	models.Provider
}

func (p failingLookupProvider) GetConnectionByID(_ string, _ core.Uuid) (*connections.Connection, int, error) {
	return nil, http.StatusInternalServerError, errors.New("database unreachable")
}

// TestUpdateConnectionByIDLookupErrorIsServerError checks that an existence
// lookup failing for a reason other than "not found" stops the update: the
// provider backfills omitted fields from the lookup, so proceeding would let
// a partial record clobber the stored one. The 500 names a failed lookup,
// not a missing query parameter, and the provider's own error stays out of
// the response.
func TestUpdateConnectionByIDLookupErrorIsServerError(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)

	rec := putConnection(h, failingLookupProvider{Provider: provider}, uuid.Must(uuid.NewV4()).String())

	assert.Equal(t, http.StatusInternalServerError, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), "Unable to fetch data from the Provider")
	assert.NotContains(t, rec.Body.String(), "query parameter")
	assert.NotContains(t, rec.Body.String(), "database unreachable")
	assert.Zero(t, countConnections(t, provider), "an update must not create a connection")
}

// TestUpdateConnectionByIDExistingIsUpdated guards the fix's blast radius: the
// lookup added before the save must not stop a stored connection from updating.
func TestUpdateConnectionByIDExistingIsUpdated(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)
	saved, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
		Name: "original", Kind: "prometheus", ConnectionType: "observability",
	})
	require.NoError(t, err)

	rec := putConnection(h, provider, saved.ID.String())

	assert.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	got, err := provider.ConnectionPersister.GetConnection(saved.ID, "")
	require.NoError(t, err)
	assert.Equal(t, "renamed", got.Name)
	assert.Equal(t, int64(1), countConnections(t, provider), "an update must not create a connection")
}

// TestUpdateConnectionByIDBodyIDDoesNotRedirect checks that the URL id is the
// authority for the update: a body carrying a different non-nil id must not
// redirect the update onto that other connection.
func TestUpdateConnectionByIDBodyIDDoesNotRedirect(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)
	target, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
		Name: "target", Kind: "prometheus", ConnectionType: "observability",
	})
	require.NoError(t, err)
	other, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
		Name: "other", Kind: "kubernetes", ConnectionType: "platform",
	})
	require.NoError(t, err)

	body := `{"id":"` + other.ID.String() + `","name":"renamed","kind":"prometheus"}`
	rec := putConnectionBody(h, provider, target.ID.String(), body)

	assert.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	gotTarget, err := provider.ConnectionPersister.GetConnection(target.ID, "")
	require.NoError(t, err)
	assert.Equal(t, "renamed", gotTarget.Name)
	gotOther, err := provider.ConnectionPersister.GetConnection(other.ID, "")
	require.NoError(t, err)
	assert.Equal(t, "other", gotOther.Name, "a body id must not redirect the update")
	assert.Equal(t, int64(2), countConnections(t, provider), "an update must not create a connection")
}

// TestUpdateConnectionByIDStatusOnlyPreservesFields checks that a status-only
// PUT, as the UI's connect action sends, updates the status without clobbering
// the fields the payload omits.
func TestUpdateConnectionByIDStatusOnlyPreservesFields(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)
	saved, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
		Name: "original", Kind: "prometheus", ConnectionType: "observability",
	})
	require.NoError(t, err)

	rec := putConnectionBody(h, provider, saved.ID.String(), `{"status":"connected"}`)

	assert.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	got, err := provider.ConnectionPersister.GetConnection(saved.ID, "")
	require.NoError(t, err)
	assert.Equal(t, "original", got.Name)
	assert.Equal(t, "prometheus", got.Kind)
	assert.Equal(t, connections.CONNECTED, got.Status)
	assert.Equal(t, int64(1), countConnections(t, provider), "an update must not create a connection")
}

// TestUpdateConnectionByIDPreservesCreatedAtAndOwner checks that updating an
// existing connection preserves its original created_at timestamp and owner
// (user_id) both in the database row and in the HTTP response body.
func TestUpdateConnectionByIDPreservesCreatedAtAndOwner(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)
	ownerID := uuid.Must(uuid.NewV4())
	created := time.Date(2026, 11, 1, 9, 30, 0, 0, time.UTC)

	saved, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
		Name:           "original",
		Kind:           "prometheus",
		ConnectionType: "observability",
		SubType:        "monitoring",
		Status:         connections.DISCOVERED,
		Owner:          &ownerID,
		CreatedAt:      created,
		UpdatedAt:      created,
	})
	require.NoError(t, err)

	rec := putConnectionBody(h, provider, saved.ID.String(), `{"name":"renamed","status":"connected"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	got, err := provider.ConnectionPersister.GetConnection(saved.ID, "")
	require.NoError(t, err)
	assert.Equal(t, "renamed", got.Name)
	assert.Equal(t, connections.CONNECTED, got.Status)
	assert.True(t, got.CreatedAt.Equal(created), "stored created_at = %v, want %v to survive the update", got.CreatedAt, created)
	if assert.NotNil(t, got.Owner, "stored owner (user_id) must survive the update") {
		assert.Equal(t, ownerID, *got.Owner)
	}

	// Direct provider call (used by FSM transitions and action handlers that
	// serialize the returned *connections.Connection into the HTTP response)
	// must also return the preserved created_at and owner.
	updated, err := provider.UpdateConnectionById("", &connections.ConnectionPayload{
		Status: connections.MAINTENANCE,
	}, saved.ID.String())
	require.NoError(t, err)
	require.NotNil(t, updated)
	assert.Equal(t, connections.MAINTENANCE, updated.Status)
	assert.True(t, updated.CreatedAt.Equal(created), "returned created_at = %v, want %v", updated.CreatedAt, created)
	if assert.NotNil(t, updated.Owner, "returned owner (user_id) must survive the update") {
		assert.Equal(t, ownerID, *updated.Owner)
	}

	// Direct UpdateConnection call omitting CreatedAt must not wipe created_at
	// in the database and must populate the returned struct from the stored row.
	directUpdate := &connections.Connection{
		ID:             saved.ID,
		Name:           "direct-update",
		Kind:           saved.Kind,
		ConnectionType: saved.ConnectionType,
		SubType:        saved.SubType,
		Status:         connections.CONNECTED,
		Owner:          &ownerID,
		UpdatedAt:      time.Now(),
	}
	returnedDirect, err := provider.UpdateConnection(nil, directUpdate)
	require.NoError(t, err)
	require.NotNil(t, returnedDirect)
	assert.Equal(t, "direct-update", returnedDirect.Name)
	assert.True(t, returnedDirect.CreatedAt.Equal(created), "direct UpdateConnection returned created_at = %v, want %v", returnedDirect.CreatedAt, created)
}

// TestUpdateConnectionByIDNonKubernetesStatusRecordsNoErrorEvent: a status
// change for a non-Kubernetes connection must not run the Kubernetes machine
// path, which fails the K8s context lookup and persisted an error event while
// the client still got 200.
func TestUpdateConnectionByIDNonKubernetesStatusRecordsNoErrorEvent(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)
	saved, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
		Name: "original", Kind: "prometheus", ConnectionType: "observability",
	})
	require.NoError(t, err)

	rec := putConnectionBody(h, provider, saved.ID.String(), `{"status":"ignored"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	got, err := provider.ConnectionPersister.GetConnection(saved.ID, "")
	require.NoError(t, err)
	assert.Equal(t, connections.IGNORED, got.Status)

	var errorEvents int64
	require.NoError(t, provider.EventsPersister.DB.Model(&events.Event{}).Where("severity = ?", string(events.Error)).Count(&errorEvents).Error)
	assert.Zero(t, errorEvents, "a non-Kubernetes status change must not persist an error event")
	assert.Empty(t, h.ConnectionToStateMachineInstanceTracker.ConnectToInstanceMap, "no Kubernetes machine may be created for it")
}

// TestNotifySmOfConnectionStatusChangeByKind pins the routing: a non-Kubernetes
// kind returns without touching the Kubernetes machinery, while a Kubernetes
// (or unknown) kind still resolves its K8s context first.
func TestNotifySmOfConnectionStatusChangeByKind(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)
	userID := uuid.Must(uuid.NewV4())
	newPayload := func() *connections.ConnectionPayload {
		return &connections.ConnectionPayload{ID: uuid.Must(uuid.NewV4()), Status: connections.CONNECTED}
	}

	for _, kind := range []string{"prometheus", "grafana", "anthropic-claude"} {
		t.Run(kind+" skips the Kubernetes path", func(t *testing.T) {
			event, err := h.NotifySmOfConnectionStatusChange(context.Background(), userID, provider, "", newPayload(), kind, nil)
			require.NoError(t, err)
			assert.NotEqual(t, events.Error, event.Severity)
			assert.Empty(t, h.ConnectionToStateMachineInstanceTracker.ConnectToInstanceMap)
		})
	}

	for _, kind := range []string{"kubernetes", "Kubernetes", ""} {
		t.Run("kind '"+kind+"' keeps the Kubernetes path", func(t *testing.T) {
			event, err := h.NotifySmOfConnectionStatusChange(context.Background(), userID, provider, "", newPayload(), kind, nil)
			require.Error(t, err, "the K8s context lookup must still run for this kind")
			assert.Equal(t, events.Error, event.Severity)
		})
	}
}

// blankKindUpdateProvider mimics a provider whose update response omits Kind,
// as a remote provider's PUT response may.
type blankKindUpdateProvider struct {
	models.Provider
}

func (p blankKindUpdateProvider) UpdateConnectionById(token string, conn *connections.ConnectionPayload, connID string) (*connections.Connection, error) {
	updated, err := p.Provider.UpdateConnectionById(token, conn, connID)
	if updated != nil {
		updated.Kind = ""
	}
	return updated, err
}

// TestUpdateConnectionByIDFallsBackToPersistedKind checks that when the update
// response carries no kind, the handler routes on the persisted connection's
// kind instead of falling through to the Kubernetes path.
func TestUpdateConnectionByIDFallsBackToPersistedKind(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)
	saved, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
		Name: "original", Kind: "prometheus", ConnectionType: "observability",
	})
	require.NoError(t, err)

	rec := putConnectionBody(h, blankKindUpdateProvider{Provider: provider}, saved.ID.String(), `{"status":"ignored"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var errorEvents int64
	require.NoError(t, provider.EventsPersister.DB.Model(&events.Event{}).Where("severity = ?", string(events.Error)).Count(&errorEvents).Error)
	assert.Zero(t, errorEvents, "an empty kind in the update response must fall back to the persisted kind")
}
