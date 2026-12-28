package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	grafana "github.com/meshery/meshery/server/models/telemetry/grafana"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/schemas/models/core"
)

// telemetry_grafana_handler.go exposes a clean, read-oriented API over a Grafana
// instance registered as a first-class Meshery connection. It is independent of
// the legacy /api/telemetry/metrics/grafana/* handlers and reuses the connection
// + credential plumbing instead of its own config flow. Routes live under
// /api/telemetry/grafana/{connectionID}/*.

// grafanaClientForConnection resolves a Grafana connection and its credential
// into a ready-to-use grafana.Client. It enforces that the connection is of
// kind "grafana" and in the connected status (returning HTTP 409 Conflict
// otherwise), and tolerates connections without a credential (anonymous
// Grafana). The returned int is an HTTP status to use when err is non-nil.
func (h *Handler) grafanaClientForConnection(token string, connectionID uuid.UUID, p models.Provider) (*grafana.Client, *connections.Connection, int, error) {
	if connectionID.IsNil() {
		return nil, nil, http.StatusBadRequest, models.ErrInvalidUUID(fmt.Errorf("connectionID must be a valid UUID"))
	}
	if isNilProvider(p) {
		return nil, nil, http.StatusInternalServerError, ErrNilProvider()
	}
	connection, statusCode, err := p.GetConnectionByID(token, connectionID)
	if err != nil {
		return nil, nil, statusCode, err
	}
	if connection == nil {
		return nil, nil, http.StatusNotFound, models.ErrResultNotFound(fmt.Errorf("connection not found"))
	}
	if connection.Kind != "grafana" {
		return nil, connection, http.StatusBadRequest, ErrInvalidConnectionKind(connection.Kind, "grafana")
	}
	if err := telemetryConnectionStatusError(connection); err != nil {
		return nil, connection, http.StatusConflict, err
	}

	baseURL, _ := connection.Metadata["url"].(string)
	secret := ""
	// DefaultLocalProvider.SaveConnection persists a nil CredentialID as the
	// zero UUID for compatibility, so treat both nil and uuid.Nil as anonymous.
	if credID := core.UUIDOrUUIDNil(connection.CredentialID); !credID.IsNil() {
		cred, sc, cerr := p.GetCredentialByID(token, credID)
		if cerr != nil {
			return nil, connection, sc, cerr
		}
		if cred != nil {
			secret = models.CredentialAuthSecret(cred.Secret)
		}
	}
	return grafana.New(baseURL, secret, h.log), connection, http.StatusOK, nil
}

// telemetryConnectionMetadataUpdater is implemented by providers that can
// persist a single metadata field conditionally while the connection is still
// connected, leaving lifecycle status and all other metadata untouched.
type telemetryConnectionMetadataUpdater interface {
	UpdateConnectionMetadataFieldIfConnected(token string, connectionID core.Uuid, expectedUpdatedAt time.Time, field string, value any) (bool, *connections.Connection, error)
}

func applyConnectionMetadataField(metadata core.Map, field string, value any) core.Map {
	next := core.Map{}
	for key, existing := range metadata {
		next[key] = existing
	}
	if value == nil {
		delete(next, field)
	} else {
		next[field] = value
	}
	return next
}

// persistTelemetryConnectionMetadata updates one metadata field without taking
// ownership of the connection's lifecycle status or overwriting endpoint and
// credential fields saved concurrently. Providers supporting a conditional
// write apply it only while the connection is still connected; otherwise the
// latest stored row is re-read and the payload carries only that updated
// metadata so the provider backfills the rest instead of restoring stale values.
func persistTelemetryConnectionMetadata(w http.ResponseWriter, token string, p models.Provider, connection *connections.Connection, connectionID uuid.UUID, field string, value any) bool {
	if updater, ok := p.(telemetryConnectionMetadataUpdater); ok {
		applied, current, err := updater.UpdateConnectionMetadataFieldIfConnected(token, connectionID, connection.UpdatedAt, field, value)
		if err != nil {
			if meshkiterrors.GetCode(err) == models.ErrResultNotFoundCode {
				writeMeshkitError(w, models.ErrResultNotFound(fmt.Errorf("connection not found")), http.StatusNotFound)
				return false
			}
			writeMeshkitError(w, ErrUpdateConnection(err), http.StatusInternalServerError)
			return false
		}
		if !applied {
			if current == nil {
				writeMeshkitError(w, models.ErrResultNotFound(fmt.Errorf("connection not found")), http.StatusNotFound)
				return false
			}
			if statusErr := telemetryConnectionStatusError(current); statusErr != nil {
				writeMeshkitError(w, statusErr, http.StatusConflict)
			} else {
				writeMeshkitError(w, ErrUpdateConnection(fmt.Errorf("connection configuration changed since it was loaded; refresh and retry")), http.StatusConflict)
			}
			return false
		}
		connection.Metadata = applyConnectionMetadataField(connection.Metadata, field, value)
		return true
	}

	latest, statusCode, err := p.GetConnectionByID(token, connectionID)
	if err != nil {
		writeMeshkitError(w, err, statusCode)
		return false
	}
	if latest == nil {
		writeMeshkitError(w, models.ErrResultNotFound(fmt.Errorf("connection not found")), http.StatusNotFound)
		return false
	}
	if statusErr := telemetryConnectionStatusError(latest); statusErr != nil {
		writeMeshkitError(w, statusErr, http.StatusConflict)
		return false
	}
	if !connection.UpdatedAt.IsZero() && !latest.UpdatedAt.Equal(connection.UpdatedAt) {
		writeMeshkitError(w, ErrUpdateConnection(fmt.Errorf("connection configuration changed since it was loaded; refresh and retry")), http.StatusConflict)
		return false
	}
	nextMetadata := applyConnectionMetadataField(latest.Metadata, field, value)
	payload := &connections.ConnectionPayload{ID: latest.ID, MetaData: nextMetadata}
	updated, err := p.UpdateConnectionById(token, payload, connectionID.String())
	if err != nil {
		writeMeshkitError(w, ErrUpdateConnection(err), http.StatusInternalServerError)
		return false
	}
	if updated != nil && updated.Status != "" && updated.Status != connections.CONNECTED {
		writeMeshkitError(w, telemetryConnectionStatusError(updated), http.StatusConflict)
		return false
	}
	connection.Metadata = applyConnectionMetadataField(connection.Metadata, field, value)
	return true
}

// telemetryConnectionStatusError enforces that telemetry only uses connections
// whose status is connected. Telemetry must not read credentials or make
// upstream requests for registered, disconnected, or maintenance connections.
func telemetryConnectionStatusError(connection *connections.Connection) error {
	if connection.Status == connections.CONNECTED {
		return nil
	}
	return ErrTelemetryConnectionNotConnected(connection.Status)
}

// maxTelemetryPayloadSize bounds request bodies accepted by telemetry
// batch-query and panel/pinned-board persistence endpoints (1 MiB), preventing
// unbounded memory allocation from oversized payloads.
const maxTelemetryPayloadSize = 1 << 20

// readTelemetryRequestBody reads a bounded request body, returning an HTTP
// status code and error if the body is nil, unreadable, or exceeds
// maxTelemetryPayloadSize.
func readTelemetryRequestBody(w http.ResponseWriter, req *http.Request) ([]byte, int, error) {
	if req == nil || req.Body == nil {
		return nil, http.StatusBadRequest, ErrRequestBody(errors.New("request body is empty"))
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, req.Body, maxTelemetryPayloadSize))
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			return nil, http.StatusRequestEntityTooLarge, ErrRequestBody(err)
		}
		return nil, http.StatusBadRequest, ErrRequestBody(err)
	}
	return body, http.StatusOK, nil
}

// writeJSON serializes v as the JSON response body with a 200 status.
func (h *Handler) writeJSON(w http.ResponseWriter, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		// The body may already be partially written, so a fresh error response
		// would corrupt the stream — log only.
		h.logErr(models.ErrMarshal(err, "telemetry grafana payload"))
	}
}

// GrafanaTelemetryPingHandler verifies a connected Grafana connection is
// reachable and its credential is accepted, emitting a notification event with
// the outcome (skipping failure events when rejected for a non-connected
// status).
//
// GET /api/telemetry/grafana/{connectionID}/ping
func (h *Handler) GrafanaTelemetryPingHandler(w http.ResponseWriter, req *http.Request, _ *models.Preference, user *models.User, p models.Provider) {
	if user == nil {
		writeJSONError(w, "user unauthorized", http.StatusUnauthorized)
		return
	}
	if !h.requireProvider(w, p) {
		return
	}
	token, _ := req.Context().Value(models.TokenCtxKey).(string)
	userID := user.ID
	connectionID := uuid.FromStringOrNil(mux.Vars(req)["connectionID"])
	if connectionID.IsNil() {
		invalidID := models.ErrInvalidUUID(fmt.Errorf("connectionID must be a valid UUID"))
		h.logErr(invalidID)
		writeMeshkitError(w, invalidID, http.StatusBadRequest)
		return
	}

	sysID := uuid.Nil
	if h != nil && h.SystemID != nil {
		sysID = *h.SystemID
	}
	eventBuilder := events.NewEvent().
		ActedUpon(connectionID).
		FromOwner(userID).
		FromSystem(sysID).
		WithCategory("connection").
		WithAction("ping")

	client, connection, statusCode, err := h.grafanaClientForConnection(token, connectionID, p)
	if err != nil {
		if meshkiterrors.GetCode(err) != ErrTelemetryConnectionNotConnectedCode {
			h.emitGrafanaPingFailure(p, token, userID, eventBuilder, connectionLabel(connection, connectionID), err)
		}
		writeMeshkitError(w, err, statusCode)
		return
	}

	info, err := client.Health(req.Context())
	if err != nil {
		_err := ErrTelemetryGrafana(err, "ping")
		h.emitGrafanaPingFailure(p, token, userID, eventBuilder, connection.Name, _err)
		writeMeshkitError(w, _err, http.StatusBadGateway)
		return
	}

	description := fmt.Sprintf("Grafana connection %q is reachable.", connection.Name)
	if info.Version != "" {
		description = fmt.Sprintf("Grafana connection %q is reachable (Grafana %s).", connection.Name, info.Version)
	}
	metadata := map[string]interface{}{
		"version":  info.Version,
		"database": info.Database,
	}
	if connURL, ok := connection.Metadata["url"].(string); ok {
		metadata["url"] = connURL
	}
	event := eventBuilder.WithSeverity(events.Informational).WithDescription(description).WithMetadata(metadata).Build()
	h.persistAndPublish(p, token, userID, event)

	h.writeJSON(w, map[string]interface{}{
		"reachable": true,
		"version":   info.Version,
		"database":  info.Database,
	})
}

// emitGrafanaPingFailure persists and broadcasts an error event describing a
// failed Grafana connection ping.
func (h *Handler) emitGrafanaPingFailure(p models.Provider, token string, userID core.Uuid, eventBuilder *events.EventBuilder, label string, err error) {
	event := eventBuilder.
		WithSeverity(events.Error).
		WithDescription(fmt.Sprintf("Grafana connection %q is unreachable.", label)).
		WithMetadata(map[string]interface{}{"error": err}).
		Build()
	h.persistAndPublish(p, token, userID, event)
	h.logErr(err)
}

// connectionLabel returns a human-friendly label for a connection, falling back
// to its ID when the connection could not be loaded.
func connectionLabel(connection *connections.Connection, connectionID uuid.UUID) string {
	if connection != nil && connection.Name != "" {
		return connection.Name
	}
	return connectionID.String()
}

// GrafanaTelemetryBoardsHandler searches the Grafana instance's dashboards.
//
// GET /api/telemetry/grafana/{connectionID}/boards?search=
func (h *Handler) GrafanaTelemetryBoardsHandler(w http.ResponseWriter, req *http.Request, _ *models.Preference, _ *models.User, p models.Provider) {
	token, _ := req.Context().Value(models.TokenCtxKey).(string)
	connectionID := uuid.FromStringOrNil(mux.Vars(req)["connectionID"])

	client, _, statusCode, err := h.grafanaClientForConnection(token, connectionID, p)
	if err != nil {
		writeMeshkitError(w, err, statusCode)
		return
	}
	boards, err := client.SearchBoards(req.Context(), req.URL.Query().Get("search"))
	if err != nil {
		writeMeshkitError(w, ErrTelemetryGrafana(err, grafanaBoardSearchOp), http.StatusBadGateway)
		return
	}
	h.writeJSON(w, boards)
}

// GrafanaTelemetryBoardHandler returns a single dashboard's panels.
//
// GET /api/telemetry/grafana/{connectionID}/boards/{uid}
func (h *Handler) GrafanaTelemetryBoardHandler(w http.ResponseWriter, req *http.Request, _ *models.Preference, _ *models.User, p models.Provider) {
	uid := strings.TrimSpace(mux.Vars(req)["uid"])
	if uid == "" {
		writeMeshkitError(w, ErrRequestBody(fmt.Errorf("board uid path parameter is required")), http.StatusBadRequest)
		return
	}

	token, _ := req.Context().Value(models.TokenCtxKey).(string)
	connectionID := uuid.FromStringOrNil(mux.Vars(req)["connectionID"])

	client, _, statusCode, err := h.grafanaClientForConnection(token, connectionID, p)
	if err != nil {
		writeMeshkitError(w, err, statusCode)
		return
	}
	board, err := client.GetBoard(req.Context(), uid)
	if err != nil {
		writeMeshkitError(w, ErrTelemetryGrafana(err, "board fetch"), http.StatusBadGateway)
		return
	}
	h.writeJSON(w, board)
}

// GrafanaTelemetryDatasourcesHandler lists the Grafana instance's datasources.
//
// GET /api/telemetry/grafana/{connectionID}/datasources
func (h *Handler) GrafanaTelemetryDatasourcesHandler(w http.ResponseWriter, req *http.Request, _ *models.Preference, _ *models.User, p models.Provider) {
	token, _ := req.Context().Value(models.TokenCtxKey).(string)
	connectionID := uuid.FromStringOrNil(mux.Vars(req)["connectionID"])

	client, _, statusCode, err := h.grafanaClientForConnection(token, connectionID, p)
	if err != nil {
		writeMeshkitError(w, err, statusCode)
		return
	}
	ds, err := client.ListDatasources(req.Context())
	if err != nil {
		writeMeshkitError(w, ErrTelemetryGrafana(err, "datasource listing"), http.StatusBadGateway)
		return
	}
	h.writeJSON(w, ds)
}

// GrafanaTelemetryQueryRangeHandler proxies a Prometheus-style range query
// through Grafana's datasource proxy and streams the response back verbatim for
// the UI to render.
//
// GET /api/telemetry/grafana/{connectionID}/query_range?ds=&query=&start=&end=&step=
func (h *Handler) GrafanaTelemetryQueryRangeHandler(w http.ResponseWriter, req *http.Request, _ *models.Preference, _ *models.User, p models.Provider) {
	q := req.URL.Query()
	dsUID := strings.TrimSpace(q.Get("ds"))
	if dsUID == "" {
		writeMeshkitError(w, ErrRequestBody(fmt.Errorf("ds query parameter is required")), http.StatusBadRequest)
		return
	}

	token, _ := req.Context().Value(models.TokenCtxKey).(string)
	connectionID := uuid.FromStringOrNil(mux.Vars(req)["connectionID"])

	client, _, statusCode, err := h.grafanaClientForConnection(token, connectionID, p)
	if err != nil {
		writeMeshkitError(w, err, statusCode)
		return
	}

	params := url.Values{}
	params.Set("query", q.Get("query"))
	params.Set("start", q.Get("start"))
	params.Set("end", q.Get("end"))
	params.Set("step", q.Get("step"))

	body, err := client.QueryRange(req.Context(), dsUID, params)
	if err != nil {
		// Panel queries fail one panel at a time and the UI renders each failure
		// inline. We therefore surface them ONLY as the HTTP response and never as
		// broadcast notification events: a single unreachable connection or bad
		// credential would otherwise spawn one notification per panel/target and
		// bury the user. The message is classified so the inline error is precise.
		status, merr := grafanaQueryError(err, dsUID)
		writeMeshkitError(w, merr, status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(body)
}

// maxBatchQueries bounds how many queries a single batch request may carry, so a
// malformed or hostile client can't ask the server to fan out an unbounded number
// of upstream Grafana calls in one request.
const maxBatchQueries = 200

// grafanaBatchQuery is one entry in a batch query_range request body.
type grafanaBatchQuery struct {
	ID    string `json:"id"`
	DS    string `json:"ds"`
	Query string `json:"query"`
}

// grafanaBatchRequest is the body of a batched query_range request: a shared
// time window plus a set of per-target queries.
type grafanaBatchRequest struct {
	Start   string              `json:"start"`
	End     string              `json:"end"`
	Step    string              `json:"step"`
	Queries []grafanaBatchQuery `json:"queries"`
}

// grafanaBatchResultItem pairs the query ID with raw Prometheus JSON or a
// classified query error. A successful upstream call with an empty body leaves
// only the ID on the wire.
type grafanaBatchResultItem struct {
	ID       string          `json:"id"`
	Response json.RawMessage `json:"response,omitempty"`
	Error    string          `json:"error,omitempty"`
}

// GrafanaTelemetryQueryRangeBatchHandler runs a batch of Prometheus range queries
// concurrently through Grafana.
//
// A per-query failure is reported inline on that result item (never failing the
// whole batch) and, like the single query_range path, is NOT emitted as a
// notification event: one bad connection would otherwise bury the user under one
// notification per panel. Only a wholly invalid request (bad body, no/too-many
// queries, or an unresolvable connection) returns a non-200 status.
//
// POST /api/telemetry/grafana/{connectionID}/query_range_batch
func (h *Handler) GrafanaTelemetryQueryRangeBatchHandler(w http.ResponseWriter, req *http.Request, _ *models.Preference, _ *models.User, p models.Provider) {
	token, _ := req.Context().Value(models.TokenCtxKey).(string)
	connectionID := uuid.FromStringOrNil(mux.Vars(req)["connectionID"])
	if connectionID.IsNil() {
		invalidID := models.ErrInvalidUUID(fmt.Errorf("connectionID must be a valid UUID"))
		h.logErr(invalidID)
		writeMeshkitError(w, invalidID, http.StatusBadRequest)
		return
	}

	body, statusCode, err := readTelemetryRequestBody(w, req)
	if err != nil {
		writeMeshkitError(w, err, statusCode)
		return
	}
	var request grafanaBatchRequest
	if err := json.Unmarshal(body, &request); err != nil {
		writeMeshkitError(w, models.ErrUnmarshal(err, "grafana batch query"), http.StatusBadRequest)
		return
	}
	if len(request.Queries) == 0 {
		writeMeshkitError(w, ErrRequestBody(fmt.Errorf("no queries supplied")), http.StatusBadRequest)
		return
	}
	if len(request.Queries) > maxBatchQueries {
		writeMeshkitError(w, ErrRequestBody(fmt.Errorf("too many queries: %d (max %d)", len(request.Queries), maxBatchQueries)), http.StatusBadRequest)
		return
	}

	client, _, statusCode, err := h.grafanaClientForConnection(token, connectionID, p)
	if err != nil {
		writeMeshkitError(w, err, statusCode)
		return
	}

	queries := make([]grafana.BatchQuery, len(request.Queries))
	for i, q := range request.Queries {
		queries[i] = grafana.BatchQuery{ID: q.ID, DS: q.DS, Query: q.Query}
	}

	results := client.QueryRangeBatch(req.Context(), request.Start, request.End, request.Step, queries)
	items := make([]grafanaBatchResultItem, len(results))
	for i, r := range results {
		item := grafanaBatchResultItem{ID: r.ID}
		if r.Err != nil {
			_, merr := grafanaQueryError(r.Err, request.Queries[i].DS)
			item.Error = merr.Error()
		} else {
			item.Response = r.Body
		}
		items[i] = item
	}
	h.writeJSON(w, map[string]interface{}{"results": items})
}

// grafanaQueryError classifies a datasource-query failure into a specific,
// user-facing error and the HTTP status to return with it.
func grafanaQueryError(err error, dsRef string) (int, error) {
	var dsErr *grafana.DatasourceNotFoundError
	if errors.As(err, &dsErr) {
		return http.StatusNotFound, ErrTelemetryGrafanaDatasource(dsErr.Ref, dsErr.Available)
	}
	switch grafana.StatusCode(err) {
	case http.StatusUnauthorized, http.StatusForbidden:
		return http.StatusBadGateway, ErrTelemetryGrafanaAuth(err)
	}
	return http.StatusBadGateway, ErrTelemetryGrafana(err, "datasource query")
}

// GrafanaTelemetryPinnedBoardsHandler reads (GET) or replaces (POST) the set of
// boards a user has "added" to a connection. The selection is persisted inside
// the connection's Metadata, so no dedicated table is required.
//
// GET|POST /api/telemetry/grafana/{connectionID}/pinned
func (h *Handler) GrafanaTelemetryPinnedBoardsHandler(w http.ResponseWriter, req *http.Request, _ *models.Preference, _ *models.User, p models.Provider) {
	token, _ := req.Context().Value(models.TokenCtxKey).(string)
	connectionID := uuid.FromStringOrNil(mux.Vars(req)["connectionID"])
	if connectionID.IsNil() {
		invalidID := models.ErrInvalidUUID(fmt.Errorf("connectionID must be a valid UUID"))
		h.logErr(invalidID)
		writeMeshkitError(w, invalidID, http.StatusBadRequest)
		return
	}
	if !h.requireProvider(w, p) {
		return
	}

	connection, statusCode, err := p.GetConnectionByID(token, connectionID)
	if err != nil {
		writeMeshkitError(w, err, statusCode)
		return
	}
	if connection == nil {
		writeMeshkitError(w, models.ErrResultNotFound(fmt.Errorf("connection not found")), http.StatusNotFound)
		return
	}
	if connection.Kind != "grafana" {
		writeMeshkitError(w, ErrInvalidConnectionKind(connection.Kind, "grafana"), http.StatusBadRequest)
		return
	}
	if err := telemetryConnectionStatusError(connection); err != nil {
		writeMeshkitError(w, err, http.StatusConflict)
		return
	}

	if req.Method == http.MethodGet {
		h.writeJSON(w, readPinnedBoards(connection))
		return
	}

	body, statusCode, err := readTelemetryRequestBody(w, req)
	if err != nil {
		writeMeshkitError(w, err, statusCode)
		return
	}
	boards := []grafana.PinnedBoard{}
	if err := json.Unmarshal(body, &boards); err != nil {
		writeMeshkitError(w, models.ErrUnmarshal(err, "pinned boards"), http.StatusBadRequest)
		return
	}

	for _, board := range boards {
		if strings.TrimSpace(board.UID) == "" {
			writeMeshkitError(w, ErrRequestBody(fmt.Errorf("pinned dashboard UID must not be blank")), http.StatusBadRequest)
			return
		}
	}

	var pinnedBoards any
	if len(boards) > 0 {
		pinnedBoards = boards
	}
	if !persistTelemetryConnectionMetadata(w, token, p, connection, connectionID, grafana.MetadataPinnedBoardsKey, pinnedBoards) {
		return
	}
	h.writeJSON(w, boards)
}

// readPinnedBoards extracts the pinned-board list from a connection's Metadata,
// normalizing whatever shape it round-tripped through the DB into a typed slice.
func readPinnedBoards(connection *connections.Connection) []grafana.PinnedBoard {
	boards := []grafana.PinnedBoard{}
	raw, ok := connection.Metadata[grafana.MetadataPinnedBoardsKey]
	if !ok || raw == nil {
		return boards
	}
	// Metadata values come back as generic interfaces after persistence, so
	// re-marshal and decode into the typed slice.
	b, err := json.Marshal(raw)
	if err != nil {
		return boards
	}
	_ = json.Unmarshal(b, &boards)
	return boards
}
