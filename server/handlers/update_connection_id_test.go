package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	patternutils "github.com/meshery/meshery/server/models/pattern/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/schemas/models/core"
	modelv1beta2 "github.com/meshery/schemas/models/v1beta2/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// putConnection sends PUT /api/integrations/connections/{connectionId} with a
// body that carries no id, as the UI's partial updates do.
func putConnection(h *Handler, provider models.Provider, id string) *httptest.ResponseRecorder {
	return putConnectionBody(h, provider, id, `{"name":"renamed","kind":"prometheus"}`)
}

// putConnectionBody sends PUT /api/integrations/connections/{connectionId} with
// an explicit JSON body.
func putConnectionBody(h *Handler, provider models.Provider, id, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPut, "/api/integrations/connections/"+id, strings.NewReader(body))
	req = mux.SetURLVars(req, map[string]string{"connectionId": id})
	rec := httptest.NewRecorder()
	h.UpdateConnectionById(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, provider)
	return rec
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

type notFoundUpdateProvider struct {
	models.Provider
}

func (p notFoundUpdateProvider) UpdateConnectionById(_ string, _ *connections.ConnectionPayload, _ string) (*connections.Connection, error) {
	return nil, models.ErrResultNotFound(errors.New("record not found"))
}

// TestUpdateConnectionByIDNotFoundDuringWriteIsNotFound checks that a delete
// racing the write remains a not-found response instead of becoming a generic
// save failure.
func TestUpdateConnectionByIDNotFoundDuringWriteIsNotFound(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)
	saved, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
		Name: "original", Kind: "prometheus", ConnectionType: "observability",
	})
	require.NoError(t, err)

	rec := putConnection(h, notFoundUpdateProvider{Provider: provider}, saved.ID.String())

	assert.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), models.ErrResultNotFoundCode)
	assert.Equal(t, int64(1), countConnections(t, provider), "the existing connection remains unchanged")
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
	assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
	var body struct{ ID, Name string }
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	assert.Equal(t, saved.ID.String(), body.ID)
	assert.Equal(t, "renamed", body.Name, "the response carries the updated connection")
	got, err := provider.ConnectionPersister.GetConnection(saved.ID, "")
	require.NoError(t, err)
	assert.Equal(t, "renamed", got.Name)
	assert.Equal(t, int64(1), countConnections(t, provider), "an update must not create a connection")
}

// TestUpdateConnectionByIDRenameTrimsAndRefusesBlankNames checks that a rename,
// of name or of metadata.name (a Kubernetes connection's), is stored without
// its surrounding whitespace, and that a name made only of whitespace is
// refused and leaves the stored names as they were. A name-only rename of a
// Kubernetes connection also sets metadata.name, on the stored metadata, so its
// other fields stay. A rename sends no status, so it must not run the
// connection's state machine, which the stored status backfilled into the
// payload used to do.
func TestUpdateConnectionByIDRenameTrimsAndRefusesBlankNames(t *testing.T) {
	for body, want := range map[string]struct {
		code           int
		name, metaName string
	}{
		`{"name":"  prod metrics  "}`: {http.StatusOK, "prod metrics", "prod metrics"},
		`{"name":" \t "}`:             {http.StatusBadRequest, "original", "cluster-a"},
		`{"metadata":{"name":"  staging  ","server":"https://k"}}`: {http.StatusOK, "original", "staging"},
		`{"metadata":{"name":" "}}`:                                {http.StatusBadRequest, "original", "cluster-a"},
	} {
		h, provider := newDeleteConnectionFixture(t)
		saved, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
			Name: "original", Kind: "kubernetes", ConnectionType: "platform",
			Status: connections.CONNECTED, Metadata: map[string]interface{}{"name": "cluster-a", "server": "https://k"},
		})
		require.NoError(t, err)

		rec := putConnectionBody(h, provider, saved.ID.String(), body)

		assert.Equal(t, want.code, rec.Code, rec.Body.String())
		got, err := provider.ConnectionPersister.GetConnection(saved.ID, "")
		require.NoError(t, err)
		assert.Equal(t, want.name, got.Name, body)
		assert.Equal(t, want.metaName, got.Metadata["name"], body)
		assert.Equal(t, "https://k", got.Metadata["server"], body)
		var errorEvents int64
		require.NoError(t, provider.EventsPersister.DB.Model(&events.Event{}).Where("severity = ?", string(events.Error)).Count(&errorEvents).Error)
		assert.Zero(t, errorEvents, "a rename must not run the state machine: "+body)
	}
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
			event, err := h.NotifySmOfConnectionStatusChange(context.Background(), userID, provider, "", newPayload(), kind)
			require.NoError(t, err)
			assert.NotEqual(t, events.Error, event.Severity)
			assert.Empty(t, h.ConnectionToStateMachineInstanceTracker.ConnectToInstanceMap)
		})
	}

	for _, kind := range []string{"kubernetes", "Kubernetes", ""} {
		t.Run("kind '"+kind+"' keeps the Kubernetes path", func(t *testing.T) {
			event, err := h.NotifySmOfConnectionStatusChange(context.Background(), userID, provider, "", newPayload(), kind)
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

// TestUpdateConnectionByIDPreservesV1beta3Fields guards against regression of issue
// #23907: partial updates (e.g. status changes via HTTP PUT or FSM transitions)
// must not wipe description, url, model reference, or connection/credential schemas.
func TestUpdateConnectionByIDPreservesV1beta3Fields(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)
	desc := "Production Prometheus Monitoring Instance"
	targetURL := "http://prometheus.monitoring:9090"
	modelRef := patternutils.ModelReferenceV1beta2ToV1beta1(modelv1beta2.ModelReference{Name: "prometheus-model"})
	connSchema := core.Map{"type": "object", "title": "PromConn"}
	credSchema := core.Map{"type": "object", "title": "PromCred"}

	saved, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
		Name:             "prom",
		Kind:             "prometheus",
		ConnectionType:   "observability",
		SubType:          "monitoring",
		Status:           connections.DISCOVERED,
		Description:      &desc,
		Url:              &targetURL,
		ModelReference:   &modelRef,
		ConnectionSchema: connSchema,
		CredentialSchema: credSchema,
	})
	require.NoError(t, err)

	// Partial PUT update: only status changed
	rec := putConnectionBody(h, provider, saved.ID.String(), `{"status":"connected"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))

	// The response body itself must carry the preserved fields, separately
	// from the database read below.
	var respConnection connections.Connection
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &respConnection))
	assert.Equal(t, connections.CONNECTED, respConnection.Status)
	if assert.NotNil(t, respConnection.Description, "response body must carry description") {
		assert.Equal(t, desc, *respConnection.Description)
	}
	if assert.NotNil(t, respConnection.Url, "response body must carry url") {
		assert.Equal(t, targetURL, *respConnection.Url)
	}
	assert.Equal(t, &modelRef, respConnection.ModelReference, "response body must carry model reference")
	assert.Equal(t, connSchema, respConnection.ConnectionSchema, "response body must carry connection schema")
	assert.Equal(t, credSchema, respConnection.CredentialSchema, "response body must carry credential schema")

	got, err := provider.ConnectionPersister.GetConnection(saved.ID, "")
	require.NoError(t, err)
	assert.Equal(t, connections.CONNECTED, got.Status)
	if assert.NotNil(t, got.Description, "description must survive partial status update") {
		assert.Equal(t, desc, *got.Description)
	}
	if assert.NotNil(t, got.Url, "url must survive partial status update") {
		assert.Equal(t, targetURL, *got.Url)
	}
	assert.Equal(t, &modelRef, got.ModelReference, "model reference must survive partial status update")
	assert.Equal(t, connSchema, got.ConnectionSchema, "connection schema must survive partial status update")
	assert.Equal(t, credSchema, got.CredentialSchema, "credential schema must survive partial status update")

	// Direct provider.UpdateConnectionById (used by FSM transitions)
	updated, err := provider.UpdateConnectionById("", &connections.ConnectionPayload{
		Status: connections.MAINTENANCE,
	}, saved.ID.String())
	require.NoError(t, err)
	require.NotNil(t, updated)
	assert.Equal(t, connections.MAINTENANCE, updated.Status)
	if assert.NotNil(t, updated.Description, "returned description must match") {
		assert.Equal(t, desc, *updated.Description)
	}
	if assert.NotNil(t, updated.Url, "returned url must match") {
		assert.Equal(t, targetURL, *updated.Url)
	}
	assert.Equal(t, &modelRef, updated.ModelReference, "returned model reference must match")
	assert.Equal(t, connSchema, updated.ConnectionSchema, "returned connection schema must match")
	assert.Equal(t, credSchema, updated.CredentialSchema, "returned credential schema must match")

	// The v1beta3 attributes are not part of this endpoint's request contract
	// (the schemas updateConnection requestBody declares id/name/kind/type/
	// subType/credentialSecret/metadata/styles/status/credentialId only), so a
	// body carrying them must not change the stored values.
	recIgnored := putConnectionBody(h, provider, saved.ID.String(),
		`{"description":"Updated Prometheus Instance","url":"http://other:9090",`+
			`"modelReference":{"name":"other-model"},"connectionSchema":{},`+
			`"credentialSchema":{}}`)
	require.Equal(t, http.StatusOK, recIgnored.Code, recIgnored.Body.String())

	gotIgnored, err := provider.ConnectionPersister.GetConnection(saved.ID, "")
	require.NoError(t, err)
	if assert.NotNil(t, gotIgnored.Description, "a body description must not become the stored description") {
		assert.Equal(t, desc, *gotIgnored.Description)
	}
	if assert.NotNil(t, gotIgnored.Url, "a body url must not become the stored url") {
		assert.Equal(t, targetURL, *gotIgnored.Url)
	}
	assert.Equal(t, &modelRef, gotIgnored.ModelReference, "a body model reference must not become the stored model reference")
	assert.Equal(t, connSchema, gotIgnored.ConnectionSchema, "a body connection schema must not become the stored connection schema")
	assert.Equal(t, credSchema, gotIgnored.CredentialSchema, "a body credential schema must not become the stored credential schema")
}

// TestUpdateConnectionByIDPreservesExplicitEmptySchemas: a stored explicit
// empty schema object ({}) and a stored nil are different states; a partial
// update must keep each as it was, and the JSON response must leave a nil map
// off the wire rather than materializing it.
func TestUpdateConnectionByIDPreservesExplicitEmptySchemas(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)
	saved, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
		Name:             "prom",
		Kind:             "prometheus",
		ConnectionType:   "observability",
		ConnectionSchema: core.Map{},
	})
	require.NoError(t, err)

	rec := putConnectionBody(h, provider, saved.ID.String(), `{"status":"connected"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.NotContains(t, rec.Body.String(), "credentialSchema", "a nil schema must stay off the response wire")

	got, err := provider.ConnectionPersister.GetConnection(saved.ID, "")
	require.NoError(t, err)
	if assert.NotNil(t, got.ConnectionSchema, "an explicit empty schema object must survive as {}") {
		assert.Empty(t, got.ConnectionSchema)
	}
	assert.Nil(t, got.CredentialSchema, "a nil schema must survive as nil")

	updated, err := provider.UpdateConnectionById("", &connections.ConnectionPayload{
		Status: connections.MAINTENANCE,
	}, saved.ID.String())
	require.NoError(t, err)
	require.NotNil(t, updated)
	if assert.NotNil(t, updated.ConnectionSchema, "an explicit empty schema object must survive a direct update as {}") {
		assert.Empty(t, updated.ConnectionSchema)
	}
	assert.Nil(t, updated.CredentialSchema, "a nil schema must survive a direct update as nil")
}

// TestUpdateConnectionByIDProviderFailsFastOnMissingRow pins the provider-level
// fail-fast: UpdateConnectionById must answer not-found for a row that does not
// exist instead of falling through to the Save() INSERT fallback, which would
// create a connection under the URL id. The handler's own pre-lookup returns
// 404 before the provider is reached, so only a direct call exercises this.
func TestUpdateConnectionByIDProviderFailsFastOnMissingRow(t *testing.T) {
	_, provider := newDeleteConnectionFixture(t)

	updated, err := provider.UpdateConnectionById("", &connections.ConnectionPayload{
		Status: connections.CONNECTED,
	}, uuid.Must(uuid.NewV4()).String())

	require.Error(t, err)
	assert.Equal(t, models.ErrResultNotFoundCode, meshkiterrors.GetCode(err))
	assert.Nil(t, updated)
	assert.Zero(t, countConnections(t, provider), "a missing row must not be created")
}
