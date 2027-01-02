package handlers

import (
	"context"
	"encoding/json"
	stderrors "errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/meshery/schemas/models/core"
	connectionv1beta3 "github.com/meshery/schemas/models/v1beta3/connection"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshery/server/machines/helpers"
	"github.com/meshery/meshery/server/machines/kubernetes"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshery/server/models/httputil"
	"github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/models/events"
	regv1beta1 "github.com/meshery/meshkit/models/meshmodel/registry/v1beta1"
	"github.com/meshery/meshkit/utils"
)

// ProcessConnectionRegistration drives the connection registration state
// machine (POST /api/integrations/connections/register). The wire contract is
// the schemas-defined ConnectionRegistrationEvent: an `initialize` event
// returns the registration bootstrap, every other event advances the tracked
// registration and responds with an empty body.
func (h *Handler) ProcessConnectionRegistration(w http.ResponseWriter, req *http.Request, prefObj *models.Preference, user *models.User, provider models.Provider) {
	if req.Method == http.MethodDelete {
		// Deprecated: cancelling via DELETE on this route with the tracker id in
		// the body predates the schemas contract (v1.3.32). New clients cancel via
		// DELETE /api/integrations/connections/register/{registrationId}
		// (CancelConnectionRegister). Retire this branch once no supported client
		// sends the legacy shape.
		h.handleProcessTermination(w, req)
		return
	}

	if user == nil {
		writeJSONError(w, "user unauthorized", http.StatusUnauthorized)
		return
	}
	if isNilProvider(provider) {
		if h.log != nil {
			h.log.Error(ErrNilProvider())
		}
		writeMeshkitError(w, ErrNilProvider(), http.StatusInternalServerError)
		return
	}

	registrationEvent := connectionv1beta3.ConnectionRegistrationEvent{}
	userUUID := user.ID
	token, err := provider.GetProviderToken(req)
	if err != nil {
		if h.log != nil {
			h.log.Error(ErrRetrieveUserToken(err))
		}
		writeMeshkitError(w, ErrRetrieveUserToken(err), http.StatusInternalServerError)
		return
	}
	if !h.decodeConnectionJSON(w, req, &registrationEvent, "connection registration payload") {
		return
	}

	systemID := uuid.Nil
	if h.SystemID != nil {
		systemID = *h.SystemID
	}
	eventBuilder := events.NewEvent().ActedUpon(userUUID).WithCategory("connection").WithAction("update").FromSystem(systemID).FromOwner(userUUID).WithDescription("Failed to interact with the connection.")

	if registrationEvent.Status == connectionv1beta3.ConnectionRegistrationEventStatusInitialize {
		h.handleRegistrationInitEvent(w, &registrationEvent)
	} else {
		smInstanceTracker := h.ConnectionToStateMachineInstanceTracker
		connectionRegisterPayload := registrationEventToConnectionPayload(&registrationEvent)

		var inst *machines.StateMachine
		if smInstanceTracker != nil {
			if tracked, ok := smInstanceTracker.Get(connectionRegisterPayload.ID); ok {
				inst = tracked
			}
		}

		if inst == nil {
			var machineCtx any
			var initFunc connections.InitFunc

			if strings.EqualFold(connectionRegisterPayload.Kind, "kubernetes") {
				contextID := connectionRegisterPayload.ID.String()
				if provider.GetProviderType() != models.RemoteProviderType && connectionRegisterPayload.MetaData != nil {
					for _, key := range []string{"contextId", "context_id", "k8sContextId", "k8s_context_id"} {
						if val, ok := connectionRegisterPayload.MetaData[key].(string); ok && val != "" {
							contextID = val
							break
						}
					}
				}

				k8scontext, err := provider.GetK8sContext(token, contextID)
				if err != nil {
					_err := ErrGetK8sContexts(err)
					h.log.Error(_err)
					writeMeshkitError(w, _err, http.StatusInternalServerError)
					return
				}

				if k8scontext.ConnectionID == "" {
					k8scontext.ConnectionID = connectionRegisterPayload.ID.String()
					// Persist the connection_id so the in-memory k8scontext and the DB
					// row do not diverge. Three failure modes have to be caught, since
					// the state machine built below would otherwise run against a
					// ConnectionID that was never written, and any later load of this
					// context from the DB (restart, another request, another replica)
					// would see it as unconnected or linked to a different connection:
					//   1. No persister available - we cannot write at all.
					//   2. The DB rejects the update.
					//   3. The conditional update affects 0 rows because a concurrent
					//      registration already set a different connection_id (race).
					//      Re-registering the same id is treated as idempotent.
					persister := provider.GetGenericPersister()
					if persister == nil {
						_err := ErrUpdateConnection(fmt.Errorf("no persister available to link k8s context %s", k8scontext.ID))
						h.log.Error(_err)
						writeMeshkitError(w, _err, http.StatusInternalServerError)
						return
					}
					res := persister.Model(&models.K8sContext{}).Where("id = ? AND (connection_id IS NULL OR connection_id = ?)", k8scontext.ID, "").Update("connection_id", k8scontext.ConnectionID)
					if res.Error != nil {
						_err := ErrUpdateConnection(res.Error)
						h.log.Error(_err)
						writeMeshkitError(w, _err, http.StatusInternalServerError)
						return
					}
					if res.RowsAffected == 0 {
						// Row no longer matches the WHERE: either it is gone, or
						// something else set connection_id first. Re-fetch to decide.
						var current models.K8sContext
						if fetchErr := persister.Where("id = ?", k8scontext.ID).First(&current).Error; fetchErr != nil {
							_err := ErrUpdateConnection(fmt.Errorf("conditional update affected no rows and re-fetching k8s context %s failed: %w", k8scontext.ID, fetchErr))
							h.log.Error(_err)
							writeMeshkitError(w, _err, http.StatusInternalServerError)
							return
						}
						if current.ConnectionID != k8scontext.ConnectionID {
							// Conflict with existing state (context already linked to a different
							// connection by a concurrent or duplicate registration), not a server
							// fault, so use 409 so clients and logs can distinguish this from the
							// DB-error and nil-persister cases returned above as 500.
							_err := ErrUpdateConnection(fmt.Errorf("k8s context %s is already linked to connection %s; refusing to overwrite with %s", k8scontext.ID, current.ConnectionID, k8scontext.ConnectionID))
							h.log.Error(_err)
							writeMeshkitError(w, _err, http.StatusConflict)
							return
						}
						// Already linked to the same connection_id - idempotent, proceed.
					}
				} else if k8scontext.ConnectionID != connectionRegisterPayload.ID.String() {
					// Refuse registration when the context is already owned by a
					// different connection, preventing a second state machine from
					// running against another connection's Kubernetes context.
					_err := ErrUpdateConnection(fmt.Errorf("k8s context %s is already linked to connection %s; refusing to overwrite with %s", k8scontext.ID, k8scontext.ConnectionID, connectionRegisterPayload.ID))
					h.log.Error(_err)
					writeMeshkitError(w, _err, http.StatusConflict)
					return
				}

				var operatorTracker *models.OperatorTracker
				var k8scontextChannel *models.K8scontextChan
				var eventBroadcaster *models.Broadcast
				if h.config != nil {
					operatorTracker = h.config.OperatorTracker
					k8scontextChannel = h.config.K8scontextChannel
					eventBroadcaster = h.config.EventBroadcaster
				}

				machineCtx = &kubernetes.MachineCtx{
					K8sContext:         k8scontext,
					MesheryCtrlsHelper: h.MesheryCtrlsHelper,
					K8sCompRegHelper:   h.K8sCompRegHelper,
					OperatorTracker:    operatorTracker,
					K8scontextChannel:  k8scontextChannel,
					EventBroadcaster:   eventBroadcaster,
					RegistryManager:    h.registryManager,
				}
				initFunc = kubernetes.AssignInitialCtx
			}

			var err error
			inst, err = helpers.InitializeMachineWithContext(
				machineCtx,
				req.Context(),
				connectionRegisterPayload.ID,
				userUUID,
				smInstanceTracker,
				h.log,
				provider,
				machines.DISCOVERED,
				strings.ToLower(connectionRegisterPayload.Kind),
				initFunc,
			)
			if err != nil {
				wrappedErr := ErrInitializeMachine(err)
				event := eventBuilder.WithSeverity(events.Error).WithDescription(fmt.Sprintf("Unable to persist the \"%s\" connection details", connectionRegisterPayload.Kind)).WithMetadata(map[string]interface{}{
					"error": wrappedErr,
				}).Build()
				if event != nil {
					h.persistAndPublish(provider, token, userUUID, event)
				}
				h.log.Error(wrappedErr)
				writeMeshkitError(w, wrappedErr, http.StatusInternalServerError)
				return
			}
		}

		event, err := inst.SendEvent(req.Context(), machines.EventType(registrationEvent.Status), connectionRegisterPayload)
		if err != nil {
			wrappedErr := ErrSendMachineEvent(err)
			h.log.Error(wrappedErr)
			writeMeshkitError(w, wrappedErr, http.StatusInternalServerError)
			if event != nil {
				go h.persistAndPublish(provider, token, userUUID, event)
			}
			return
		}
	}
}

// registrationEventToConnectionPayload converts the schemas wire event into the
// internal payload the connection state machines consume
// (machines.DefaultRegisterAction and machines.HealthCheckedConnectAction cast
// the event data to connections.ConnectionPayload).
// The two shapes share the same wire fields; only the Go types differ.
func registrationEventToConnectionPayload(event *connectionv1beta3.ConnectionRegistrationEvent) connections.ConnectionPayload {
	payload := connections.ConnectionPayload{
		Kind:                       event.Kind,
		SubType:                    event.SubType,
		Type:                       event.Type,
		MetaData:                   event.Metadata,
		Status:                     connections.ConnectionStatus(event.Status),
		CredentialSecret:           event.CredentialSecret,
		Name:                       event.Name,
		CredentialID:               event.CredentialID,
		Model:                      event.Model,
		SkipCredentialVerification: event.SkipCredentialVerification,
	}
	if event.ID != nil {
		payload.ID = *event.ID
	}
	return payload
}

// handleProcessTermination is the deprecated body-based cancel path; see the
// deprecation note in ProcessConnectionRegistration.
func (h *Handler) handleProcessTermination(w http.ResponseWriter, req *http.Request) {
	body := make(map[string]string, 0)
	if !h.decodeConnectionJSON(w, req, &body, "request body") {
		return
	}
	smInstancetracker := h.ConnectionToStateMachineInstanceTracker

	id, ok := body["id"]
	if ok {
		smInstancetracker.Remove(uuid.FromStringOrNil(id))
	}
}

// CancelConnectionRegister discards the in-progress registration state machine
// tracked by the {registrationId} path parameter
// (DELETE /api/integrations/connections/register/{registrationId}). Idempotent:
// unknown ids are ignored. It only ends the in-memory process: a connection
// already registered stays stored, as after a register without connect.
func (h *Handler) CancelConnectionRegister(w http.ResponseWriter, req *http.Request, _ *models.Preference, _ *models.User, _ models.Provider) {
	rawID, ok := h.requirePathUUID(w, req, "registrationId")
	if !ok {
		return
	}

	registrationID, err := uuid.FromString(rawID)
	if err != nil {
		invalidIDErr := models.ErrInvalidUUID(err)
		if h != nil && h.log != nil {
			h.log.Error(invalidIDErr)
		}
		writeMeshkitError(w, invalidIDErr, http.StatusBadRequest)
		return
	}
	if h != nil && h.ConnectionToStateMachineInstanceTracker != nil {
		h.ConnectionToStateMachineInstanceTracker.Remove(registrationID)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) handleRegistrationInitEvent(w http.ResponseWriter, event *connectionv1beta3.ConnectionRegistrationEvent) {
	compFilter := &regv1beta1.ComponentFilter{
		Name:  fmt.Sprintf("%sConnection", event.Kind),
		Limit: 1,
	}
	connectionComponent, _, _, err := h.registryManager.GetEntities(compFilter)
	if err != nil {
		h.log.Error(ErrWriteResponse(err))
		writeMeshkitError(w, ErrWriteResponse(err), http.StatusInternalServerError)
		return
	}

	if len(connectionComponent) == 0 {
		writeMeshkitError(w, ErrUnknownConnectionKind(event.Kind), http.StatusBadRequest)
		return
	}

	connectionDefinition, err := utils.MarshalAndUnmarshal[interface{}, core.Map](connectionComponent[0])
	if err != nil {
		h.log.Error(ErrWriteResponse(err))
		writeMeshkitError(w, ErrWriteResponse(err), http.StatusInternalServerError)
		return
	}

	// The bootstrap id acts as the connection registration process tracker.
	// Clients echo it on every subsequent event until the process completes or
	// is cancelled.
	bootstrap := connectionv1beta3.ConnectionRegistrationBootstrap{
		Connection: connectionDefinition,
		ID:         uuid.Must(uuid.NewV4()),
	}

	credential, _, _, err := h.registryManager.GetEntities(&regv1beta1.ComponentFilter{
		Name:  fmt.Sprintf("%sCredential", event.Kind),
		Limit: 1,
	})
	if err != nil {
		h.log.Error(ErrWriteResponse(err))
		writeMeshkitError(w, ErrWriteResponse(err), http.StatusInternalServerError)
		return
	}
	if len(credential) > 0 {
		credentialDefinition, err := utils.MarshalAndUnmarshal[interface{}, core.Map](credential[0])
		if err != nil {
			h.log.Error(ErrWriteResponse(err))
			writeMeshkitError(w, ErrWriteResponse(err), http.StatusInternalServerError)
			return
		}
		bootstrap.Credential = credentialDefinition
	}

	w.Header().Set("Content-Type", "application/json")
	err = json.NewEncoder(w).Encode(&bootstrap)
	if err != nil {
		h.log.Error(ErrWriteResponse(err))
	}
}

// maxConnectionPayloadSize caps the request bodies of the connection write,
// registration (including its legacy cancel path), and controllers
// configuration write endpoints at 4 MiB, matching the other JSON payload
// handlers in this package.
const maxConnectionPayloadSize = 4 << 20 // 4 MiB

// readConnectionPayload reads a connection write body. On failure it writes the
// error response (413 when the body is over the cap, 400 for any other read
// error) and returns false.
func (h *Handler) readConnectionPayload(w http.ResponseWriter, req *http.Request) ([]byte, bool) {
	bd, err := io.ReadAll(http.MaxBytesReader(w, req.Body, maxConnectionPayloadSize))
	if err != nil {
		if h.log != nil {
			h.log.Error(ErrRequestBody(err))
		}
		status := http.StatusBadRequest
		var tooLarge *http.MaxBytesError
		if stderrors.As(err, &tooLarge) {
			status = http.StatusRequestEntityTooLarge
		}
		writeMeshkitError(w, ErrRequestBody(err), status)
		return nil, false
	}
	return bd, true
}

// decodeConnectionJSON decodes one JSON value from a connection request body
// capped at maxConnectionPayloadSize. On failure it writes the error response
// (413 when the body is over the cap, 400 for any other read or decode error)
// and returns false. what names the payload in the decode error message.
func (h *Handler) decodeConnectionJSON(w http.ResponseWriter, req *http.Request, v any, what string) bool {
	body := http.MaxBytesReader(w, req.Body, maxConnectionPayloadSize)
	err := decodeBoundedRegistryBody(body, v)
	if err == nil {
		return true
	}
	var tooLarge *http.MaxBytesError
	if !stderrors.As(err, &tooLarge) {
		// The decode failed before the cap was reached (a type mismatch or a
		// syntax error near the start of the body). Drain the rest so an
		// oversized body is still answered with 413; a malformed body within
		// the cap keeps its decode error and a 400.
		if _, drainErr := io.Copy(io.Discard, body); stderrors.As(drainErr, &tooLarge) {
			err = drainErr
		}
	}
	status := http.StatusBadRequest
	respErr := models.ErrUnmarshal(err, what)
	if tooLarge != nil {
		status = http.StatusRequestEntityTooLarge
		respErr = ErrRequestBody(err)
	}
	if h.log != nil {
		h.log.Error(respErr)
	}
	writeMeshkitError(w, respErr, status)
	return false
}

// isValidConnectionStatus reports whether status is empty (left unchanged or
// defaulted) or one of the schema's ConnectionStatus values.
func isValidConnectionStatus(status connections.ConnectionStatus) bool {
	switch status {
	case "", connections.DISCOVERED, connections.REGISTERED, connections.CONNECTED, connections.IGNORED,
		connections.MAINTENANCE, connections.DISCONNECTED, connections.DELETED, connections.NOTFOUND:
		return true
	}
	return false
}

func (h *Handler) SaveConnection(w http.ResponseWriter, req *http.Request, _ *models.Preference, user *models.User, provider models.Provider) {
	if user == nil {
		writeJSONError(w, "user unauthorized", http.StatusUnauthorized)
		return
	}
	if isNilProvider(provider) {
		if h.log != nil {
			h.log.Error(ErrNilProvider())
		}
		writeMeshkitError(w, ErrNilProvider(), http.StatusInternalServerError)
		return
	}

	bd, ok := h.readConnectionPayload(w, req)
	if !ok {
		return
	}
	userID := user.ID

	connection := connections.ConnectionPayload{}
	err := json.Unmarshal(bd, &connection)
	obj := "connection"

	if err != nil {
		if h.log != nil {
			h.log.Error(models.ErrUnmarshal(err, obj))
		}
		writeMeshkitError(w, models.ErrUnmarshal(err, obj), http.StatusBadRequest)
		return
	}

	if err := models.RejectUnsafeKubeCredential(connection.CredentialSecret); err != nil {
		if h.log != nil {
			h.log.Error(err)
		}
		writeMeshkitError(w, err, http.StatusBadRequest)
		return
	}

	connection.Kind = strings.TrimSpace(connection.Kind)
	if connection.Kind == "" || !isValidConnectionStatus(connection.Status) {
		invalidErr := ErrInvalidRequestObject("kind is required and status, when set, must be a known connection status")
		if h.log != nil {
			h.log.Error(invalidErr)
		}
		writeMeshkitError(w, invalidErr, http.StatusBadRequest)
		return
	}

	systemID := uuid.Nil
	if h.SystemID != nil {
		systemID = *h.SystemID
	}
	eventBuilder := events.NewEvent().ActedUpon(userID).FromOwner(userID).FromSystem(systemID).WithCategory("connection").WithAction("create")

	token, _ := req.Context().Value(models.TokenCtxKey).(string)
	if token == "" {
		if ck, err := req.Cookie(models.TokenCookieName); err == nil {
			token = ck.Value
		}
	}

	_, err = provider.SaveConnection(&connection, token, false)
	if err != nil {
		_err := ErrFailToSave(err, obj)
		metadata := map[string]interface{}{
			"error": _err,
		}
		event := eventBuilder.WithSeverity(events.Error).WithDescription(fmt.Sprintf("Error creating connection %s", connection.Name)).WithMetadata(metadata).Build()
		h.persistAndPublish(provider, token, userID, event)

		h.log.Error(_err)
		writeMeshkitError(w, httputil.PreserveProviderResponseMetadata(_err, err), providerStatusOrInternal(err))
		return
	}

	description := fmt.Sprintf("Connection %s created.", connection.Name)

	event := eventBuilder.WithSeverity(events.Informational).WithDescription(description).Build()
	h.persistAndPublish(provider, token, userID, event)

	h.log.Info(description)
	w.WriteHeader(http.StatusCreated)
}

func (h *Handler) GetConnections(w http.ResponseWriter, req *http.Request, prefObj *models.Preference, user *models.User, provider models.Provider) {
	if user == nil {
		writeJSONError(w, "user unauthorized", http.StatusUnauthorized)
		return
	}
	if isNilProvider(provider) {
		if h.log != nil {
			h.log.Error(ErrNilProvider())
		}
		writeMeshkitError(w, ErrNilProvider(), http.StatusInternalServerError)
		return
	}

	q := req.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	order := q.Get("order")
	search := q.Get("search")
	// Canonical camelCase `pageSize` (matches the schemas wire contract); fall
	// back to legacy lowercase `pagesize` for older clients.
	pageSizeStr := q.Get("pageSize")
	if pageSizeStr == "" {
		pageSizeStr = q.Get("pagesize")
	}
	filter := q.Get("filter")
	name := q.Get("name")

	pageSize, _ := strconv.Atoi(pageSizeStr)
	if pageSize > 100 {
		pageSize = 100
	}
	if pageSize <= 0 {
		pageSize = 10
	}
	if page < 0 {
		page = 0
	}
	if order == "" {
		order = "updated_at desc"
	}

	err := req.ParseForm()
	if err != nil {
		if h.log != nil {
			h.log.Error(ErrParseForm(err))
		}
		writeMeshkitError(w, ErrParseForm(err), http.StatusBadRequest)
		return
	}

	// Filters are passed as repeated query params — the standard convention
	// across the API (e.g. ?kind=kubernetes&kind=meshery&status=connected). No
	// per-param JSON decoding. An empty or whitespace-only value (`?status=`)
	// means no filter, not a filter for that literal string.
	queryParam := struct {
		Status []string
		Kind   []string
		Type   []string
	}{
		Status: nonEmptyValues(q["status"]),
		Kind:   nonEmptyValues(q["kind"]),
		Type:   nonEmptyValues(q["type"]),
	}

	var connectionsPage *connections.ConnectionPage
	if pageSizeStr == "all" {
		connectionsPage, err = getAllConnections(req, provider, user.ID.String(), search, order, filter, queryParam.Status, queryParam.Kind, queryParam.Type, name)
	} else {
		connectionsPage, err = provider.GetConnections(req, user.ID.String(), page, pageSize, search, order, filter, queryParam.Status, queryParam.Kind, queryParam.Type, name)
	}
	obj := "connections"

	if err != nil {
		if h.log != nil {
			h.log.Error(err)
			h.log.Error(ErrQueryGet(obj))
		}
		writeMeshkitError(w, httputil.PreserveProviderResponseMetadata(ErrQueryGet(obj), err), providerStatusOrInternal(err))
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(connectionsPage); err != nil {
		if h.log != nil {
			h.log.Error(models.ErrEncoding(err, obj))
		}
		writeMeshkitError(w, models.ErrEncoding(err, obj), http.StatusInternalServerError)
		return
	}
}

// nonEmptyValues drops empty and whitespace-only entries from a repeated query
// param. The slice comes from a fresh req.URL.Query() parse, so filtering it in
// place is safe.
func nonEmptyValues(values []string) []string {
	return slices.DeleteFunc(values, func(v string) bool { return strings.TrimSpace(v) == "" })
}

// getAllConnections serves pageSize=all by walking the provider in pages of
// the per-request maximum until totalCount rows have been read, so callers
// that ask for every connection get every connection while each provider
// request stays capped. The walk always orders by created_at, which status
// updates never change, and leaves the status filter out of the provider
// query, applying it here instead: a connection whose status changes
// mid-walk can then neither move across a page boundary nor shift the
// offsets of the rows after it. The result is sorted into the requested
// order. Rows are de-duplicated by ID. The walk ends once it holds the
// totalCount the latest page reports, so a connection deleted mid-walk lowers
// the target instead of failing the request. A page that is short, or that
// adds no new rows, before that count is reached fails the request, so a
// provider that ignores the page number or caps its page size can neither
// keep it looping nor pass off a partial list as complete. Deleting a row
// the walk has already read can still shift one later row past a boundary
// and drop it from the result.
func getAllConnections(req *http.Request, provider models.Provider, userID, search, order, filter string, status, kind, connType []string, name string) (*connections.ConnectionPage, error) {
	const pageSize = 100
	wantStatus := make(map[string]bool, len(status))
	for _, st := range status {
		wantStatus[st] = true
	}
	var all *connections.ConnectionPage
	seen := map[core.Uuid]bool{}
	for page := 0; ; page++ {
		p, err := provider.GetConnections(req, userID, page, pageSize, search, "created_at asc", filter, nil, kind, connType, name)
		if err != nil {
			return nil, err
		}
		if p == nil {
			return nil, ErrGetConnections(fmt.Errorf("provider returned no connections page"))
		}
		if all == nil {
			first := *p
			first.Connections = []*connections.Connection{}
			all = &first
		}
		added := 0
		for _, c := range p.Connections {
			if c == nil || seen[c.ID] {
				continue
			}
			seen[c.ID] = true
			added++
			if len(status) == 0 || wantStatus[string(c.Status)] {
				all.Connections = append(all.Connections, c)
			}
		}
		if len(seen) >= p.TotalCount {
			break
		}
		if len(p.Connections) < pageSize || added == 0 {
			return nil, ErrGetConnections(fmt.Errorf("provider stopped after %d of %d connections: page %d returned %d rows, %d new", len(seen), p.TotalCount, page, len(p.Connections), added))
		}
	}
	sortConnections(all.Connections, order)
	all.TotalCount = len(all.Connections)
	all.Page = 0
	all.PageSize = len(all.Connections)
	return all, nil
}

// sortConnections orders rows the way ConnectionPersister would for the same
// order parameter, falling back to its updated_at desc default and breaking
// ties on id.
func sortConnections(conns []*connections.Connection, order string) {
	order = models.SanitizeOrderInput(order, models.ConnectionSortColumns)
	if order == "" {
		order = "updated_at desc"
	}
	col, dir, _ := strings.Cut(order, " ")
	sort.SliceStable(conns, func(i, j int) bool {
		a, b := conns[i], conns[j]
		if dir == "desc" {
			a, b = b, a
		}
		switch col {
		case "name":
			if a.Name != b.Name {
				return a.Name < b.Name
			}
		case "created_at":
			if !a.CreatedAt.Equal(b.CreatedAt) {
				return a.CreatedAt.Before(b.CreatedAt)
			}
		case "kind":
			if a.Kind != b.Kind {
				return a.Kind < b.Kind
			}
		case "type":
			if a.ConnectionType != b.ConnectionType {
				return a.ConnectionType < b.ConnectionType
			}
		case "sub_type":
			if a.SubType != b.SubType {
				return a.SubType < b.SubType
			}
		case "status":
			if a.Status != b.Status {
				return a.Status < b.Status
			}
		case "id":
			if a.ID.String() != b.ID.String() {
				return a.ID.String() < b.ID.String()
			}
		default:
			if !a.UpdatedAt.Equal(b.UpdatedAt) {
				return a.UpdatedAt.Before(b.UpdatedAt)
			}
		}
		// Ties fall back to id asc, as ConnectionPersister orders them.
		return conns[i].ID.String() < conns[j].ID.String()
	})
}

// GetConnectionsByKind is an internal handler that fetches connections filtered by kind.
// Note: This handler is used internally by other handlers (e.g., GrafanaConfigHandler, PrometheusConfigHandler)
// and is not exposed as an HTTP route since the route was deprecated in schemas v0.8.115.
func (h *Handler) GetConnectionsByKind(w http.ResponseWriter, req *http.Request, _ *models.Preference, user *models.User, provider models.Provider) {
	if user == nil {
		writeJSONError(w, "user unauthorized", http.StatusUnauthorized)
		return
	}
	if isNilProvider(provider) {
		if h.log != nil {
			h.log.Error(ErrNilProvider())
		}
		writeMeshkitError(w, ErrNilProvider(), http.StatusInternalServerError)
		return
	}

	q := req.URL.Query()
	connectionKind := mux.Vars(req)["connectionKind"]
	page, _ := strconv.Atoi(q.Get("page"))
	order := q.Get("order")
	search := q.Get("search")
	pageSize, _ := strconv.Atoi(q.Get("pagesize"))

	if pageSize > 25 {
		pageSize = 25
	}
	if pageSize <= 0 {
		pageSize = 10
	}
	if page < 0 {
		page = 0
	}
	if order == "" {
		order = "updated_at desc"
	}

	h.log.Debug(fmt.Sprintf("page: %d, page size: %d, search: %s, order: %s, kind: %s", page+1, pageSize, search, order, connectionKind))

	// Use GetConnections with kind filter
	connectionsPage, err := provider.GetConnections(req, user.ID.String(), page, pageSize, search, order, "", nil, []string{connectionKind}, nil, "")
	obj := "connections"

	if err != nil {
		// Provider implementations return a mix of bare errors and
		// MeshKit-wrapped ones depending on whether the failure was
		// inside DoRequest, in unmarshal, or in the local DAO. Wrap
		// uniformly so the JSON envelope always carries MeshKit
		// metadata.
		wrappedErr := ErrGetConnections(err)
		h.log.Error(wrappedErr)
		writeMeshkitError(w, httputil.PreserveProviderResponseMetadata(wrappedErr, err), providerStatusOrInternal(err))
		return
	}

	if err := json.NewEncoder(w).Encode(connectionsPage); err != nil {
		h.log.Error(models.ErrEncoding(err, obj))
		writeMeshkitError(w, models.ErrEncoding(err, obj), http.StatusInternalServerError)
		return
	}
}

func (h *Handler) GetConnectionByID(w http.ResponseWriter, req *http.Request, _ *models.Preference, user *models.User, provider models.Provider) {
	if isNilProvider(provider) {
		if h.log != nil {
			h.log.Error(ErrNilProvider())
		}
		writeMeshkitError(w, ErrNilProvider(), http.StatusInternalServerError)
		return
	}

	connectionID := uuid.FromStringOrNil(mux.Vars(req)["connectionId"])
	if connectionID == uuid.Nil {
		invalidIDErr := models.ErrInvalidUUID(fmt.Errorf("invalid connection ID"))
		if h.log != nil {
			h.log.Error(invalidIDErr)
		}
		writeMeshkitError(w, invalidIDErr, http.StatusBadRequest)
		return
	}

	token, _ := req.Context().Value(models.TokenCtxKey).(string)
	connection, statusCode, err := provider.GetConnectionByID(token, connectionID)
	obj := "connection"

	if err != nil {
		if h.log != nil {
			h.log.Error(ErrQueryGet(obj))
		}
		writeMeshkitError(w, ErrQueryGet(obj), statusCode)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(connection); err != nil {
		if h.log != nil {
			h.log.Error(models.ErrEncoding(err, obj))
		}
		writeMeshkitError(w, models.ErrEncoding(err, obj), http.StatusInternalServerError)
		return
	}
}

func (h *Handler) UpdateConnectionById(w http.ResponseWriter, req *http.Request, _ *models.Preference, user *models.User, provider models.Provider) {
	if user == nil {
		writeJSONError(w, "user unauthorized", http.StatusUnauthorized)
		return
	}
	if isNilProvider(provider) {
		if h.log != nil {
			h.log.Error(ErrNilProvider())
		}
		writeMeshkitError(w, ErrNilProvider(), http.StatusInternalServerError)
		return
	}

	connectionID, err := uuid.FromString(mux.Vars(req)["connectionId"])
	if err != nil {
		invalidIDErr := models.ErrInvalidUUID(fmt.Errorf("invalid connection ID: %w", err))
		if h.log != nil {
			h.log.Error(invalidIDErr)
		}
		writeMeshkitError(w, invalidIDErr, http.StatusBadRequest)
		return
	}
	// No connection has the nil ID, so there is nothing to update. Like a
	// malformed ID, it is a client error: issue #22999 requires a nil ID
	// to answer 400, not 404.
	if connectionID == uuid.Nil {
		invalidIDErr := models.ErrInvalidUUID(fmt.Errorf("invalid connection ID: %s", connectionID))
		if h.log != nil {
			h.log.Error(invalidIDErr)
		}
		writeMeshkitError(w, invalidIDErr, http.StatusBadRequest)
		return
	}
	userID := user.ID

	bd, ok := h.readConnectionPayload(w, req)
	if !ok {
		return
	}

	systemID := uuid.Nil
	if h.SystemID != nil {
		systemID = *h.SystemID
	}
	eventBuilder := events.NewEvent().ActedUpon(connectionID).FromOwner(userID).FromSystem(systemID).WithCategory("connection").WithAction("update")

	connection := &connections.ConnectionPayload{}
	err = json.Unmarshal(bd, connection)
	obj := "connection"
	if err != nil {
		h.log.Error(models.ErrUnmarshal(err, obj))
		writeMeshkitError(w, models.ErrUnmarshal(err, obj), http.StatusBadRequest)
		return
	}

	if err := models.RejectUnsafeKubeCredential(connection.CredentialSecret); err != nil {
		if h.log != nil {
			h.log.Error(err)
		}
		writeMeshkitError(w, err, http.StatusBadRequest)
		return
	}

	if !isValidConnectionStatus(connection.Status) {
		invalidErr := ErrInvalidRequestObject("status is not a known connection status")
		if h.log != nil {
			h.log.Error(invalidErr)
		}
		writeMeshkitError(w, invalidErr, http.StatusBadRequest)
		return
	}

	// An omitted or empty name keeps the stored one (a partial update). A name
	// made only of whitespace is refused, and surrounding whitespace is trimmed.
	// The same holds for metadata.name, where a Kubernetes connection keeps the
	// name it is shown and renamed by.
	blankName := false
	if connection.Name != "" {
		connection.Name = strings.TrimSpace(connection.Name)
		blankName = connection.Name == ""
	}
	if metaName, ok := connection.MetaData["name"].(string); ok && metaName != "" {
		connection.MetaData["name"] = strings.TrimSpace(metaName)
		blankName = blankName || connection.MetaData["name"] == ""
	}
	if blankName {
		invalid := ErrInvalidRequestObject("connection name cannot be blank")
		if h.log != nil {
			h.log.Error(invalid)
		}
		writeMeshkitError(w, invalid, http.StatusBadRequest)
		return
	}

	// MeshSync deployment-mode changes are handled by the dedicated
	// POST /api/integrations/connections/{connectionId}/actions endpoint
	// (PerformConnectionAction), which owns the metadata merge and cluster-side
	// redeploy. PUT here only updates connection fields; it no longer sniffs the
	// metadata for a mode change.

	token, err := provider.GetProviderToken(req)
	if err != nil {
		event := eventBuilder.WithSeverity(events.Critical).WithMetadata(map[string]interface{}{
			"error": ErrRetrieveUserToken(err),
		}).WithDescription("No auth token provided in the request.").Build()

		h.persistAndPublish(provider, token, userID, event)
		writeMeshkitError(w, ErrRetrieveUserToken(err), http.StatusInternalServerError)
		return
	}

	// An update never creates a connection: answer 404 for an ID the provider
	// does not know, before anything is saved.
	existing, statusCode, gerr := provider.GetConnectionByID(token, connectionID)
	if gerr != nil && statusCode == http.StatusNotFound {
		h.log.Warnf("No connection with ID %q found to update", connectionID)
		writeMeshkitError(w, models.ErrResultNotFound(gerr), http.StatusNotFound)
		return
	}

	// A lookup that fails for any other reason leaves the connection's
	// existence unknown: stop here rather than saving over a row the
	// provider could not read back. The local provider backfills omitted
	// fields from the lookup, so proceeding would let a partial record
	// clobber the stored one.
	if gerr != nil {
		// Log the real lookup error for diagnosis; the client gets a
		// lookup-specific error, not ErrQueryGet's "pass the query
		// parameter" guidance, which is wrong here — this PUT carries
		// its id in the path, and a lookup failure is a provider
		// failure, not a missing query parameter.
		h.log.Error(gerr)
		lookupErr := models.ErrFetch(fmt.Errorf("connection lookup failed"), obj, statusCode)
		writeMeshkitError(w, lookupErr, http.StatusInternalServerError)
		return
	}

	// A PUT here is a partial update (the UI's connect action sends only
	// {status}); the provider's UpdateConnectionById backfills any omitted field
	// from the persisted row so a partial payload never clobbers columns like
	// kind/name/type/metadata.
	// The status the connection had before this update: the machine reads
	// the saved status, already the new one, so it is told the old one to
	// resolve the unreachable condition of a connection leaving NOTFOUND.
	// The provider backfills an omitted status into this payload too, so note now
	// whether the request asked for one: a rename or other update without a status
	// must not run the connection's state machine.
	statusRequested := connection.Status != ""
	statusCtx := req.Context()
	if statusRequested && existing != nil {
		statusCtx = machines.WithPriorStatus(statusCtx, existing.Status)
	}

	// The URL identifies the connection being updated: a body carrying a
	// different non-nil id must not redirect the update onto another row (or
	// create one under it). Both providers only fall back to the URL id when
	// the payload id is nil, so pin it here for both of them.
	connection.ID = connectionID

	// A Kubernetes connection is shown by metadata.name. A rename that sends only
	// name (as the Connections table does) updates it on the stored metadata, so
	// every other stored field, such as the MeshSync mode, is kept rather than
	// replaced by a client's possibly older copy.
	if connection.Name != "" && connection.MetaData == nil && existing != nil && strings.EqualFold(existing.Kind, "kubernetes") {
		connection.MetaData = maps.Clone(map[string]interface{}(existing.Metadata))
		if connection.MetaData == nil {
			connection.MetaData = map[string]interface{}{}
		}
		connection.MetaData["name"] = connection.Name
	}

	updatedConnection, err := provider.UpdateConnectionById(token, connection, mux.Vars(req)["connectionId"])
	if err != nil {
		if errors.GetCode(err) == models.ErrResultNotFoundCode || providerStatus(err) == http.StatusNotFound {
			h.log.Warnf("No connection with ID %q found to update", connectionID)
			writeMeshkitError(w, err, http.StatusNotFound)
			return
		}

		_err := ErrFailToSave(err, obj)
		metadata := map[string]interface{}{
			"error": _err,
		}
		event := eventBuilder.WithSeverity(events.Error).WithDescription("Error updating connection").WithMetadata(metadata).Build()
		h.persistAndPublish(provider, token, userID, event)

		h.log.Error(_err)
		writeMeshkitError(w, _err, http.StatusInternalServerError)
		return
	}

	// TODO enhance event with information about meshsync deployment mode change
	description := fmt.Sprintf("Connection %s updated.", updatedConnection.Name)
	eventBuilder = eventBuilder.WithDescription(description)

	if statusRequested {
		kind := updatedConnection.Kind
		if kind == "" && existing != nil {
			kind = existing.Kind
		}
		event, notifyErr := h.NotifySmOfConnectionStatusChange(statusCtx, userID, provider, token, connection, kind)
		if notifyErr != nil {
			// The new status is already saved, so the response stays 200, but the
			// failure must not vanish: log it as well as persisting the event.
			h.log.Error(notifyErr)
		}
		_, _ = provider.PersistEvent(event, token)
	}

	event := eventBuilder.WithSeverity(events.Informational).Build()
	h.persistAndPublish(provider, token, userID, event)
	h.log.Info(description)

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(updatedConnection); err != nil {
		h.log.Error(models.ErrEncoding(err, obj))
	}
}

func (h *Handler) NotifySmOfConnectionStatusChange(ctx context.Context, userID core.Uuid, provider models.Provider, token string, connection *connections.ConnectionPayload, kind string) (events.Event, error) {
	connectionID := connection.ID

	systemID := uuid.Nil
	if h.SystemID != nil {
		systemID = *h.SystemID
	}
	eventBuilder := events.NewEvent().ActedUpon(connectionID).FromOwner(userID).FromSystem(systemID).WithCategory("connection").WithAction("update")

	if connection.Status != "" {
		// Everything below is Kubernetes specific: the K8s context lookup, the
		// kubernetes.MachineCtx and the "kubernetes" machine. The caller has
		// already persisted the new status, so any other kind must not enter
		// this path. On the local provider it fails the context lookup (and the
		// caller used to discard that error); on a remote provider it would run
		// Kubernetes actions against a non-Kubernetes connection.
		// An empty kind keeps the previous behaviour.
		if kind != "" && !strings.EqualFold(kind, "kubernetes") {
			h.log.Debug(fmt.Sprintf("status of %s connection %s changed to %q, no Kubernetes machine to notify", kind, connectionID, connection.Status))
			return *eventBuilder.
				WithSeverity(events.Informational).
				WithDescription(fmt.Sprintf("Status of %s connection %s updated to %q", kind, connectionID, connection.Status)).
				Build(), nil
		}
		smInstanceTracker := h.ConnectionToStateMachineInstanceTracker
		// token, _ := req.Context().Value(models.TokenCtxKey).(string)
		k8scontext, err := provider.GetK8sContext(token, connectionID.String())

		if err != nil {
			eventBuilder = eventBuilder.WithSeverity(events.Error).WithDescription(fmt.Sprintf("Failed to update connection status for %s", connectionID)).WithMetadata(map[string]interface{}{
				"error": err,
			})

			return *eventBuilder.Build(), err
		}

		eventBuilder = eventBuilder.WithSeverity(events.Informational).
			WithDescription(fmt.Sprintf("Processing status update to \"%s\" for connection %s", connection.Status, k8scontext.Name)).
			WithMetadata(map[string]interface{}{
				"connectionName": k8scontext.Name,
			})

		machineCtx := &kubernetes.MachineCtx{
			K8sContext:         k8scontext,
			MesheryCtrlsHelper: h.MesheryCtrlsHelper,
			K8sCompRegHelper:   h.K8sCompRegHelper,
			OperatorTracker:    h.config.OperatorTracker,
			K8scontextChannel:  h.config.K8scontextChannel,
			EventBroadcaster:   h.config.EventBroadcaster,
			RegistryManager:    h.registryManager,
		}

		inst, err := helpers.InitializeMachineWithContext(
			machineCtx,
			ctx,
			connectionID,
			userID,
			smInstanceTracker,
			h.log,
			provider,
			machines.InitialState,
			"kubernetes",
			kubernetes.AssignInitialCtx,
		)

		// A connection being deleted must not leave a tracker entry behind,
		// whichever way its machine failed. If an uninitialized or broken instance
		// was previously present in the tracker, both the error return below and
		// the no-context return after it would otherwise strand the entry.
		// Nothing can drive that machine afterwards, and the delete paths that
		// normally Remove it (the goroutine below, DeleteContext) both do so only
		// after a SendEvent that cannot succeed without a Context.
		usable := err == nil && helpers.HasMachineContext(inst)
		if !usable && connection.Status == connections.DELETED {
			if inst != nil {
				smInstanceTracker.CompareAndDelete(connectionID, inst)
			}
		}

		if err != nil {
			eventBuilder = eventBuilder.WithSeverity(events.Error).WithDescription(fmt.Sprintf("Failed to update connection status for %s", connectionID)).WithMetadata(map[string]interface{}{
				"error": err,
			})
			return *eventBuilder.Build(), err
		}
		// A machine whose Context was never assigned cannot service the event:
		// SendEvent would only fail on ErrAssertMachineCtx and publish an error
		// the user can do nothing about. Same shape as the DeleteContext guard in
		// contexts_handler.go; see helpers.HasMachineContext.
		if !usable {
			h.log.Debug(fmt.Sprintf("machine instance for connection %s has no context assigned, skipping the %q event", connectionID, connection.Status))
			return *eventBuilder.Build(), nil
		}

		// detach from the http request lifecycle so that the goroutine isn't cancelled when
		// the handler returns, while preserving context values and enforcing a bounded execution deadline.
		detachedCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), defaultFSMTransitionTimeout)
		go func(inst *machines.StateMachine, status connections.ConnectionStatus) {
			defer cancel()
			event, err := inst.SendEvent(detachedCtx, machines.EventType(helpers.StatusToEvent(status)), nil)
			if err != nil {
				h.log.Error(err)
				h.reportMachineOutcome(provider, token, userID, event, err)
				return
			}

			if status == connections.DELETED {
				smInstanceTracker.CompareAndDelete(inst.ID, inst)
			}

			h.reportMachineOutcome(provider, token, userID, event, nil)
		}(inst, connection.Status)
	}

	return *eventBuilder.Build(), nil
}

func (h *Handler) DeleteConnection(w http.ResponseWriter, req *http.Request, _ *models.Preference, user *models.User, provider models.Provider) {
	connectionID, err := uuid.FromString(mux.Vars(req)["connectionId"])
	if err != nil {
		invalidIDErr := models.ErrInvalidUUID(fmt.Errorf("invalid connection ID: %w", err))
		h.log.Error(invalidIDErr)
		writeMeshkitError(w, invalidIDErr, http.StatusBadRequest)
		return
	}
	// No connection has the nil ID, so there is nothing to delete. Like a
	// malformed ID, it is a client error: issue #22999 requires a nil ID
	// to answer 400, not 404.
	if connectionID == uuid.Nil {
		invalidIDErr := models.ErrInvalidUUID(fmt.Errorf("invalid connection ID: %s", connectionID))
		h.log.Error(invalidIDErr)
		writeMeshkitError(w, invalidIDErr, http.StatusBadRequest)
		return
	}

	if isNilProvider(provider) {
		nilProviderErr := ErrNilProvider()
		if h.log != nil {
			h.log.Error(nilProviderErr)
		}
		writeMeshkitError(w, nilProviderErr, http.StatusInternalServerError)
		return
	}

	var userID core.Uuid
	if user != nil {
		userID = user.ID
	}

	token, err := provider.GetProviderToken(req)
	if err != nil {
		h.log.Error(ErrRetrieveUserToken(err))
		writeMeshkitError(w, ErrRetrieveUserToken(err), http.StatusInternalServerError)
		return
	}

	var systemID uuid.UUID
	if h.SystemID != nil {
		systemID = *h.SystemID
	}
	eventBuilder := events.NewEvent().ActedUpon(connectionID).FromOwner(userID).FromSystem(systemID).WithCategory("connection").WithAction("delete")

	// A Kubernetes connection deleted while NOTFOUND retires its unreachable
	// condition, so the deletion event resolves it. Read the status before the
	// machine is retired below: its Delete transition rewrites the row.
	resolvesUnreachable := false
	existing, _, gerr := provider.GetConnectionByID(token, connectionID)
	if gerr == nil && existing != nil {
		resolvesUnreachable = existing.Kind == "kubernetes" && existing.Status == connections.ConnectionStatus(machines.NOTFOUND)
	}

	// For Kubernetes connections, trigger cluster teardown (releasing the
	// connection's claim on the cluster-scoped Meshery Operator - which stays
	// installed - removing controller handlers, stopping MeshSync, and flushing
	// MeshSync data) before the connection and its context rows are deleted from
	// the database.
	isKubernetes := (gerr == nil && existing != nil && strings.EqualFold(existing.Kind, "kubernetes"))
	var inst *machines.StateMachine
	// retired reports that the Delete transition completed, so the row already
	// reads "deleted" and the cluster-side teardown has started; teardownErr
	// holds the reason it did not. Both are reported on the delete event below:
	// a teardown that failed, or one that cannot be undone because the provider
	// then refused the row delete, is invisible to the user otherwise.
	var retired bool
	var teardownErr error

	if isKubernetes && h.ConnectionToStateMachineInstanceTracker != nil {
		if tracked, ok := h.ConnectionToStateMachineInstanceTracker.Get(connectionID); ok && tracked != nil && helpers.HasMachineContext(tracked) {
			inst = tracked
		} else {
			if h.ConnectionToStateMachineInstanceTracker != nil && tracked != nil {
				h.ConnectionToStateMachineInstanceTracker.CompareAndDelete(connectionID, tracked)
			}
			contextID := connectionID.String()
			hasMetadataContextID := false
			if existing != nil && existing.Metadata != nil && provider.GetProviderType() != models.RemoteProviderType {
				for _, key := range []string{"contextId", "context_id", "k8sContextId", "k8s_context_id"} {
					if val, ok := existing.Metadata[key].(string); ok && val != "" {
						contextID = val
						hasMetadataContextID = true
						break
					}
				}
			}

			k8scontext, ctxErr := provider.GetK8sContext(token, contextID)
			if ctxErr != nil && hasMetadataContextID {
				// If metadata named a missing context, fall back to resolving the context
				// linked to the connection by its connectionID before skipping teardown.
				var linkErr error
				k8scontext, linkErr = provider.GetK8sContext(token, connectionID.String())
				if linkErr == nil {
					ctxErr = nil
				}
			}

			if ctxErr == nil {
				connUUID := uuid.FromStringOrNil(k8scontext.ConnectionID)
				if connUUID != uuid.Nil && connUUID != connectionID {
					// Metadata named a context belonging to another connection.
					// Try to resolve the context actually linked to the connection being deleted.
					h.log.Warnf("resolved Kubernetes context %s does not belong to connection %s (linked to %s), retrying with linked context", k8scontext.ID, connectionID, k8scontext.ConnectionID)
					linkedCtx, linkErr := provider.GetK8sContext(token, connectionID.String())
					if linkErr != nil {
						h.log.Warnf("no linked context found for connection %s, skipping teardown", connectionID)
					} else {
						linkedUUID := uuid.FromStringOrNil(linkedCtx.ConnectionID)
						if linkedUUID != uuid.Nil && linkedUUID != connectionID {
							h.log.Warnf("linked context %s also does not belong to connection %s, skipping teardown", linkedCtx.ID, connectionID)
						} else {
							k8scontext = linkedCtx
							connUUID = linkedUUID
						}
					}
				}
				if connUUID == uuid.Nil || connUUID == connectionID {
					var operatorTracker *models.OperatorTracker
					var k8scontextChannel *models.K8scontextChan
					var eventBroadcaster *models.Broadcast
					if h.config != nil {
						operatorTracker = h.config.OperatorTracker
						k8scontextChannel = h.config.K8scontextChannel
						eventBroadcaster = h.config.EventBroadcaster
					}

					machineCtx := &kubernetes.MachineCtx{
						K8sContext:         k8scontext,
						MesheryCtrlsHelper: h.MesheryCtrlsHelper,
						K8sCompRegHelper:   h.K8sCompRegHelper,
						OperatorTracker:    operatorTracker,
						K8scontextChannel:  k8scontextChannel,
						EventBroadcaster:   eventBroadcaster,
						RegistryManager:    h.registryManager,
					}
					var initErr error
					inst, initErr = helpers.InitializeMachineWithContext(
						machineCtx,
						req.Context(),
						connectionID,
						userID,
						h.ConnectionToStateMachineInstanceTracker,
						h.log,
						provider,
						machines.InitialState,
						"kubernetes",
						kubernetes.AssignInitialCtx,
					)
					if initErr != nil {
						h.log.Warnf("failed to initialize Kubernetes machine for connection %s during teardown: %v", connectionID, initErr)
					}
				}
			} else {
				h.log.Warnf("failed to resolve Kubernetes context %s for connection %s during teardown: %v", contextID, connectionID, ctxErr)
			}
		}

		if inst != nil && helpers.HasMachineContext(inst) {
			detachedCtx, cancel := context.WithTimeout(context.WithoutCancel(req.Context()), defaultFSMTransitionTimeout)
			defer cancel()
			event, sendErr := inst.SendEvent(detachedCtx, machines.Delete, nil)
			if sendErr != nil {
				teardownErr = sendErr
				h.log.Warnf("failed to transition Kubernetes connection %s to deleted during teardown: %v", connectionID, sendErr)
			} else {
				retired = true
				if event != nil && event.ResolvedAt != nil {
					resolvesUnreachable = true
				}
			}
		}
	}

	deletedConnection, err := provider.DeleteConnection(req, connectionID)
	if err != nil {
		if isKubernetes && h.ConnectionToStateMachineInstanceTracker != nil && inst != nil {
			h.ConnectionToStateMachineInstanceTracker.CompareAndDelete(connectionID, inst)
		}
		// Deleting an id the provider never issued is "not found", not a
		// failure to write. The local provider says so with ErrResultNotFound;
		// the remote provider says so with its own 404, which ErrDelete now
		// carries (models.ErrDelete -> httputil.WithProviderStatus). Answer 404
		// for either, and answer it *before* the failure event: a delete
		// addressed to a stale id is a client mistake, not an incident worth a
		// persisted error notification.
		//
		// Previously every failure - including a plain 404 - was wrapped in
		// ErrFailToSave and answered 500, so `mesheryctl connection delete
		// <unknown-uuid>` reported "Failed to Save: .connection"
		// (meshery-server-1051), "Provider Database could be down or not
		// reachable". That is the wrong verb, the wrong code and the wrong
		// diagnosis for a connection that simply is not there.
		if errors.GetCode(err) == models.ErrResultNotFoundCode || providerStatus(err) == http.StatusNotFound {
			h.log.Warnf("No connection with ID %q found to delete", connectionID)
			writeMeshkitError(w, err, http.StatusNotFound)
			return
		}

		// A remote provider 502 (e.g. Meshery Cloud could not confirm a
		// Google Drive grant revoke, so the connection stays in place for a
		// retry) must be relayed with the provider's own MeshKit error body,
		// not wrapped in ErrFailToDelete: the wrapper's "Provider Database
		// could be down" diagnosis buries the provider text that says the
		// upstream was the cause and a retry is the remedy (issue #27043).
		// The check is on the *tagged* status: providerStatus() falls back
		// to 502 for untagged failures, and those are Meshery Server's own
		// (the local provider reaches this path too), so they must keep
		// answering 500 below via providerStatusOrInternal.
		_err := ErrFailToDelete(err, "connection")
		metadata := map[string]interface{}{
			"error": _err,
		}
		if status, ok := httputil.ProviderStatusCode(err); ok && status == http.StatusBadGateway {
			_err = err
			// The relayed provider error is a joined error chain, which
			// marshals to {} in the persisted event; store its text so the
			// event keeps the provider's code, causes and remediation.
			metadata["error"] = _err.Error()
		}
		description := "Error deleting connection"
		if retired {
			// The machine cannot be put back: its teardown has started and the
			// row was left in the "deleted" state by the transition.
			description = "Error deleting connection; it was already disconnected and marked deleted"
			metadata["connectionRetired"] = true
		}
		if teardownErr != nil {
			metadata["teardownError"] = teardownErr.Error() // an error value marshals to {}
		}
		event := eventBuilder.WithSeverity(events.Error).WithDescription(description).WithMetadata(metadata).Build()
		h.persistAndPublish(provider, token, userID, event)

		h.log.Error(_err)
		// Surface the status the provider actually returned (403, 409, 5xx ...)
		// rather than reporting every upstream refusal as a fault inside
		// Meshery Server. The fallback stays 500 because this path is also the
		// local provider's, where an untagged failure really is ours.
		writeMeshkitError(w, _err, providerStatusOrInternal(err))
		return
	}
	// The initial lookup may fail even when deletion succeeds.
	// Use the deleted connection's details when the provider returns them.
	if deletedConnection != nil &&
		deletedConnection.Kind == "kubernetes" &&
		deletedConnection.Status == connections.ConnectionStatus(machines.NOTFOUND) {
		resolvesUnreachable = true
	}

	// Nothing can drive a deleted connection's machine any more; left in the
	// tracker, the Kubernetes middlewares would keep probing it.
	if h.ConnectionToStateMachineInstanceTracker != nil {
		if inst != nil {
			h.ConnectionToStateMachineInstanceTracker.CompareAndDelete(connectionID, inst)
		} else if !isKubernetes {
			h.ConnectionToStateMachineInstanceTracker.Remove(connectionID)
		}
	}

	// A provider is free to answer a successful delete without echoing the
	// deleted row back; dereferencing it unconditionally panicked the request.
	deletedName := connectionID.String()
	if deletedConnection != nil && deletedConnection.Name != "" {
		deletedName = deletedConnection.Name
	}
	description := fmt.Sprintf("Connection %s deleted.", deletedName)
	if resolvesUnreachable {
		eventBuilder = eventBuilder.WithCategory("connection").WithSeverity(events.Success).
			Resolves(kubernetes.UnreachableConditionKey(connectionID), time.Now().UTC())
	} else {
		eventBuilder = eventBuilder.WithSeverity(events.Informational)
	}
	eventBuilder = eventBuilder.WithDescription(description)
	if teardownErr != nil {
		eventBuilder = eventBuilder.WithSeverity(events.Warning).WithMetadata(map[string]interface{}{
			"teardownError": teardownErr.Error(), // an error value marshals to {}
		})
	}
	event := eventBuilder.Build()

	h.persistAndPublish(provider, token, userID, event)

	h.log.Info("connection deleted.")
	w.WriteHeader(http.StatusOK)
}
