package handlers

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/meshes"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/httputil"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/events"
	_events "github.com/meshery/meshkit/utils/events"
	"github.com/meshery/schemas/models/core"
	eventv1beta3 "github.com/meshery/schemas/models/v1beta3/event"
)

// subscribeFunc registers ch to receive events published on eb. Pulled out
// behind a type so tests can inject a hook (e.g. a readiness signal) without
// rewriting a package-level var, which would race under t.Parallel().
type subscribeFunc func(eb *_events.EventStreamer, ch chan interface{})

func defaultSubscribeToEventStream(eb *_events.EventStreamer, ch chan interface{}) {
	eb.Subscribe(ch)
}

// eventStreamDrainTimeout bounds how long listenForCoreEvents keeps draining
// its subscriber channel after Unsubscribe. meshkit's EventStreamer.Publish
// snapshots the subscriber list under a mutex and then fans out sends in
// fresh goroutines; if any of those goroutines won the scheduler race before
// Unsubscribe ran, they will still try to send into our now-unused channel
// and block forever without a reader. Draining on exit absorbs that in-flight
// traffic; the timeout keeps the handler from waiting on an idle publisher.
const eventStreamDrainTimeout = 100 * time.Millisecond

type eventStatusPayload struct {
	Status    string       `json:"status"`
	StatusIDs []*core.Uuid `json:"ids"`
}

type statusIDs struct {
	IDs []*core.Uuid `json:"ids"`
}

func (h *Handler) GetAllEvents(w http.ResponseWriter, req *http.Request, prefObj *models.Preference, user *models.User, provider models.Provider) {
	if h == nil {
		writeJSONError(w, "handler not initialized", http.StatusInternalServerError)
		return
	}
	if user == nil {
		writeJSONError(w, "user unauthorized", http.StatusUnauthorized)
		return
	}
	if isNilProvider(provider) {
		writeJSONError(w, "provider not initialized", http.StatusInternalServerError)
		return
	}
	userID := user.ID
	page, offset, limit,
		search, order, sortOnCol, status := getPaginationParams(req)
	// eventCategory :=
	filter, err := getEventFilter(req)
	if err != nil && h.log != nil {
		h.log.Warn(err)
	}
	filter.Limit = limit
	filter.Offset = offset
	filter.Order = order
	filter.SortOn = sortOnCol
	filter.Search = search
	filter.Status = events.EventStatus(status)

	ctx := req.Context()
	token, _ := ctx.Value(models.TokenCtxKey).(string)

	var sysID core.Uuid
	if h.SystemID != nil {
		sysID = *h.SystemID
	}

	e, err := provider.GetEvents(token, filter, page, userID, sysID)

	if err != nil || e == nil {
		if err == nil {
			err = fmt.Errorf("provider returned no events")
		}
		_err := ErrGetEvents(err)
		if h.log != nil {
			h.log.Error(_err)
		}
		writeMeshkitError(w, _err, http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	err = json.NewEncoder(w).Encode(e)

	if err != nil {
		// Response body has already started streaming via json.Encoder —
		// Content-Type: application/json is committed and a partial JSON
		// envelope is on the wire. A fresh error response would corrupt
		// it, so log only.
		if h.log != nil {
			h.log.Error(models.ErrMarshal(err, "events response"))
		}
		return
	}

	// w.Header().Set("Content-Type", "application/json")
	// w.Write(e)

	// eventsResult, err := provider.GetAllEvents(filter, userID, *h.SystemID)
	// eventsR ,err := provider.GetEvents(token string, page string, pageSize string, search string, order string)
	// //
	// if err != nil {
	// 	h.log.Error(ErrGetEvents(err))
	// 	http.Error(w, ErrGetEvents(err).Error(), http.StatusInternalServerError)
	// 	return
	// }

	// eventsResult.Page = pa
	// err = json.NewEncoder(w).Encode(eventsResult)
	// if err != nil {
	// 	h.log.Error(models.ErrMarshal(err, "events response"))
	// 	http.Error(w, models.ErrMarshal(err, "events response").Error(), http.StatusInternalServerError)
	// 	return
	// }
}

func (h *Handler) GetEventTypes(w http.ResponseWriter, req *http.Request, prefObj *models.Preference, user *models.User, provider models.Provider) {
	if user == nil {
		writeJSONError(w, "user unauthorized", http.StatusUnauthorized)
		return
	}
	if provider == nil {
		writeJSONError(w, "provider not initialized", http.StatusInternalServerError)
		return
	}
	userID := user.ID
	token, _ := req.Context().Value(models.TokenCtxKey).(string)

	var sysID core.Uuid
	if h.SystemID != nil {
		sysID = *h.SystemID
	}

	eventTypes, err := provider.GetEventTypes(token, userID, sysID)

	if err != nil {
		retrieveErr := ErrRetrieveEventTypes(err)
		h.log.Error(retrieveErr)
		writeMeshkitError(w, retrieveErr, http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	err = json.NewEncoder(w).Encode(eventTypes)
	if err != nil {
		// Response body has already started streaming via json.Encoder —
		// Content-Type: application/json is committed and a partial JSON
		// envelope is on the wire. A fresh error response would corrupt
		// it, so log only.
		h.log.Error(models.ErrMarshal(err, "event types response"))
		return
	}
}

// supportedEventStatuses are the statuses understood by the read/unread
// filters and counters. Storing any other value hides the event from both.
var supportedEventStatuses = map[string]struct{}{
	"read":   {},
	"unread": {},
}

func isSupportedEventStatus(status string) bool {
	_, ok := supportedEventStatuses[status]
	return ok
}

func (h *Handler) UpdateEventStatus(w http.ResponseWriter, req *http.Request, prefObj *models.Preference, user *models.User, provider models.Provider) {
	if provider == nil {
		writeJSONError(w, "provider not initialized", http.StatusInternalServerError)
		return
	}
	eventIDParam := mux.Vars(req)["id"]
	eventID, err := uuid.FromString(eventIDParam)
	if err != nil || eventID == uuid.Nil {
		idErr := ErrInvalidEventID(eventIDParam)
		h.log.Error(idErr)
		writeMeshkitError(w, idErr, http.StatusBadRequest)
		return
	}
	token, _ := req.Context().Value(models.TokenCtxKey).(string)

	defer func() {
		_ = req.Body.Close()
	}()

	var reqBody map[string]interface{}
	body, err := io.ReadAll(req.Body)
	if err != nil {
		h.log.Error(ErrRequestBody(err))
		writeMeshkitError(w, ErrRequestBody(err), http.StatusBadRequest)
		return
	}

	if err = json.Unmarshal(body, &reqBody); err != nil {
		_err := models.ErrUnmarshal(err, "event request body")
		h.log.Error(_err)
		writeMeshkitError(w, _err, http.StatusBadRequest)
		return
	}
	status, ok := reqBody["status"].(string)
	if !ok || status == "" {
		// Missing/non-string status field is a client-side payload issue.
		statusErr := ErrUpdateEvent(fmt.Errorf("unable to parse provided event status %s", status), eventID.String())
		h.log.Error(statusErr)
		writeMeshkitError(w, statusErr, http.StatusBadRequest)
		return
	}
	if !isSupportedEventStatus(status) {
		statusErr := ErrUnsupportedEventStatus(fmt.Errorf("unsupported event status %q", status), status)
		h.log.Error(statusErr)
		writeMeshkitError(w, statusErr, http.StatusBadRequest)
		return
	}
	err = provider.UpdateEventStatus(token, eventID, status)
	if err != nil {
		_err := ErrUpdateEvent(err, eventID.String())
		h.log.Error(_err)
		writeMeshkitError(w, _err, http.StatusInternalServerError)
		return
	}

}

func (h *Handler) BulkUpdateEventStatus(w http.ResponseWriter, req *http.Request, prefObj *models.Preference, user *models.User, provider models.Provider) {
	if provider == nil {
		writeJSONError(w, "provider not initialized", http.StatusInternalServerError)
		return
	}

	defer func() {
		_ = req.Body.Close()
	}()

	token, _ := req.Context().Value(models.TokenCtxKey).(string)
	var reqBody eventStatusPayload
	body, err := io.ReadAll(req.Body)
	if err != nil {
		h.log.Error(ErrRequestBody(err))
		writeMeshkitError(w, ErrRequestBody(err), http.StatusBadRequest)
		return
	}

	if err = json.Unmarshal(body, &reqBody); err != nil {
		_err := models.ErrUnmarshal(err, "bulk update event status")
		h.log.Error(_err)
		writeMeshkitError(w, _err, http.StatusBadRequest)
		return
	}
	if len(reqBody.StatusIDs) == 0 || reqBody.Status == "" {
		_err := models.ErrInvalidEventData()
		h.log.Error(_err)
		writeMeshkitError(w, _err, http.StatusBadRequest)
		return
	}
	if !isSupportedEventStatus(reqBody.Status) {
		statusErr := ErrUnsupportedEventStatus(fmt.Errorf("unsupported event status %q", reqBody.Status), reqBody.Status)
		h.log.Error(statusErr)
		writeMeshkitError(w, statusErr, http.StatusBadRequest)
		return
	}
	err = provider.BulkUpdateEventStatus(token, reqBody.StatusIDs, reqBody.Status)
	if err != nil {
		_err := ErrBulkUpdateEvent(err)
		h.log.Error(_err)
		writeMeshkitError(w, _err, http.StatusInternalServerError)
		return
	}

}

func (h *Handler) MarkAllEventsRead(w http.ResponseWriter, req *http.Request, prefObj *models.Preference, user *models.User, provider models.Provider) {
	if provider == nil {
		markAllErr := ErrMarkAllRead(fmt.Errorf("provider not initialized"))
		h.log.Error(markAllErr)
		writeMeshkitError(w, markAllErr, http.StatusInternalServerError)
		return
	}
	if user == nil {
		markAllErr := ErrMarkAllRead(fmt.Errorf("authenticated user not initialized"))
		h.log.Error(markAllErr)
		writeMeshkitError(w, markAllErr, http.StatusInternalServerError)
		return
	}

	token, _ := req.Context().Value(models.TokenCtxKey).(string)
	if err := provider.MarkAllEventsRead(req.Context(), token, user.ID); err != nil {
		status := providerStatusOrInternal(err)
		markAllErr := httputil.PreserveProviderResponseMetadata(ErrMarkAllRead(err), err)
		h.log.Error(markAllErr)
		writeMeshkitError(w, markAllErr, status)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(eventv1beta3.MarkAllEventsReadResponse{
		Message: "All user-owned events marked as read",
	}); err != nil {
		// The response has already started streaming, so a fresh error response
		// would corrupt the JSON body. Log the encoding failure only.
		h.log.Error(models.ErrMarshal(err, "mark all events read response"))
	}
}

func (h *Handler) BulkDeleteEvent(w http.ResponseWriter, req *http.Request, prefObj *models.Preference, user *models.User, provider models.Provider) {
	if provider == nil {
		writeJSONError(w, "provider not initialized", http.StatusInternalServerError)
		return
	}

	defer func() {
		_ = req.Body.Close()
	}()

	token, _ := req.Context().Value(models.TokenCtxKey).(string)
	var reqBody statusIDs
	body, err := io.ReadAll(req.Body)
	if err != nil {
		h.log.Error(ErrRequestBody(err))
		writeMeshkitError(w, ErrRequestBody(err), http.StatusBadRequest)
		return
	}

	if err = json.Unmarshal(body, &reqBody); err != nil {
		_err := models.ErrUnmarshal(err, "bulk delete event")
		h.log.Error(_err)
		writeMeshkitError(w, _err, http.StatusBadRequest)
		return
	}
	if len(reqBody.IDs) == 0 {
		_err := models.ErrInvalidEventData()
		h.log.Error(_err)
		writeMeshkitError(w, _err, http.StatusBadRequest)
		return
	}
	err = provider.BulkDeleteEvent(token, reqBody.IDs)
	if err != nil {
		_err := ErrBulkDeleteEvent(err)
		h.log.Error(_err)
		writeMeshkitError(w, _err, http.StatusInternalServerError)
		return
	}
}

func (h *Handler) DeleteEvent(w http.ResponseWriter, req *http.Request, prefObj *models.Preference, user *models.User, provider models.Provider) {
	if provider == nil {
		writeJSONError(w, "provider not initialized", http.StatusInternalServerError)
		return
	}
	eventIDParam := mux.Vars(req)["id"]
	eventID, err := uuid.FromString(eventIDParam)
	if err != nil || eventID == uuid.Nil {
		idErr := ErrInvalidEventID(eventIDParam)
		h.log.Error(idErr)
		writeMeshkitError(w, idErr, http.StatusBadRequest)
		return
	}
	token, _ := req.Context().Value(models.TokenCtxKey).(string)
	err = provider.DeleteEvent(token, eventID)

	if err != nil {
		_err := ErrDeleteEvent(err, eventID.String())
		h.log.Error(_err)
		writeMeshkitError(w, _err, http.StatusInternalServerError)
		return
	}
}

func getEventFilter(req *http.Request) (*events.EventsFilter, error) {
	urlValues := req.URL.Query()
	category := urlValues.Get("category")
	action := urlValues.Get("action")
	severity := urlValues.Get("severity")
	// Canonical camelCase URL param matches meshkit EventsFilter JSON tag
	// (`actedUpon`); fall back to legacy snake_case for back-compat with any
	// older clients that have not been bumped yet.
	actedUpon := urlValues.Get("actedUpon")
	if actedUpon == "" {
		actedUpon = urlValues.Get("acted_upon")
	}

	eventFilter := &events.EventsFilter{}
	if category != "" {
		err := json.Unmarshal([]byte(category), &eventFilter.Category)
		if err != nil {
			return eventFilter, models.ErrUnmarshal(err, "event category filter")
		}
	}

	if action != "" {
		err := json.Unmarshal([]byte(action), &eventFilter.Action)
		if err != nil {
			return eventFilter, models.ErrUnmarshal(err, "event action filter")
		}
	}

	if severity != "" {
		err := json.Unmarshal([]byte(severity), &eventFilter.Severity)
		if err != nil {
			return eventFilter, models.ErrUnmarshal(err, "event severity filter")
		}
	}

	if actedUpon != "" {
		err := json.Unmarshal([]byte(actedUpon), &eventFilter.ActedUpon)
		if err != nil {
			return eventFilter, models.ErrUnmarshal(err, "event acted upon filter")
		}
	}

	return eventFilter, nil
}

// EventStreamHandler endpoint is used for streaming events to the frontend
func (h *Handler) EventStreamHandler(w http.ResponseWriter, req *http.Request, prefObj *models.Preference, user *models.User, p models.Provider) {
	// if req.Method != http.MethodGet {
	// 	w.WriteHeader(http.StatusNotFound)
	// 	return
	// }

	flusher, ok := w.(http.Flusher)

	if !ok {
		// This precondition fires BEFORE the SSE Content-Type headers are
		// committed (set 3 lines below). The response is therefore a regular
		// JSON error envelope, not a text/event-stream chunk — emit it via
		// writeMeshkitError so RTK Query can parse it like any other error.
		h.log.Error(ErrEventStreamingNotSupported)
		writeMeshkitError(w, ErrEventStreamingNotSupported, http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	// Send the headers now: a client doesn't see the response until they
	// arrive, and no event may come for a long time.
	responseController := http.NewResponseController(w)
	_ = responseController.SetWriteDeadline(time.Now().Add(eventStreamWriteTimeout))
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	streamCtx, cancelStream := context.WithCancel(req.Context())
	defer cancelStream()
	notify := streamCtx

	var err error

	localMeshAdapters := map[string]*meshes.MeshClient{}
	localMeshAdaptersLock := &sync.Mutex{}

	respChan := make(chan []byte, 100)

	newAdaptersChan := make(chan *meshes.MeshClient)

	go func() {
		for mClient := range newAdaptersChan {
			h.log.Debug("received a new mesh client, listening for events")
			go func(mClient *meshes.MeshClient) {
				listenForAdapterEvents(streamCtx, mClient, respChan, h.log, p, h.config.EventBroadcaster, *h.SystemID, user.ID.String(), h.adapterOperations)
				_ = mClient.Close()
			}(mClient)
		}

		h.log.Debug("new adapters channel closed")
	}()
	go listenForCoreEvents(streamCtx, h.EventsBuffer, respChan, h.log, p, defaultSubscribeToEventStream)
	streamDone := make(chan struct{})
	go func() {
		defer close(streamDone)
		writeEventStream(streamCtx, w, respChan, h.log, flusher, cancelStream)
	}()

	defer func() {
		cancelStream()
		<-streamDone
		closeAdapterConnections(localMeshAdaptersLock, localMeshAdapters)
		h.log.Debug("events handler closed")
	}()

STOP:
	for {
		select {
		case <-notify.Done():
			h.log.Debug("received signal to close connection and channels")
			close(newAdaptersChan)
			break STOP
		default:
			meshAdapters := prefObj.MeshAdapters
			if meshAdapters == nil {
				meshAdapters = []*models.Adapter{}
			}

			adaptersLen := len(meshAdapters)
			if adaptersLen == 0 {
				// Clear the adapter cache
				localMeshAdapters = closeAdapterConnections(localMeshAdaptersLock, localMeshAdapters)
			} else {
				localMeshAdaptersLock.Lock()
				for _, ma := range meshAdapters {
					mClient, ok := localMeshAdapters[ma.Location]
					if !ok {
						mClient, err = meshes.CreateClient(streamCtx, ma.Location)
						if err == nil {
							localMeshAdapters[ma.Location] = mClient
						}
					}
					if mClient != nil {
						_, err = mClient.MClient.MeshName(streamCtx, &meshes.MeshNameRequest{})
						if err != nil {
							_ = mClient.Close()
							delete(localMeshAdapters, ma.Location)
						} else {
							if !ok { // reusing the map check, only when ok is false a new entry will be added
								newAdaptersChan <- mClient
							}
						}
					}
				}
				localMeshAdaptersLock.Unlock()
			}
		}

		// Yield to the scheduler without going unresponsive to client
		// disconnection: a bare time.Sleep would leave the handler pinned
		// for up to 5 seconds after the stream context is cancelled.
		select {
		case <-notify.Done():
		case <-time.After(5 * time.Second):
		}
	}
}

func writeEventStream(ctx context.Context, w http.ResponseWriter, respChan <-chan []byte, log logger.Handler, flusher http.Flusher, cancel context.CancelFunc) {
	writeEventStreamWithWindow(ctx, w, respChan, log, flusher, cancel, eventStreamBatchWindow)
}

func writeEventStreamWithWindow(ctx context.Context, w http.ResponseWriter, respChan <-chan []byte, log logger.Handler, flusher http.Flusher, cancel context.CancelFunc, batchWindow time.Duration) {
	if cancel != nil {
		defer cancel()
	}
	// responseController bounds each frame write with a deadline so a client
	// that stops reading cannot wedge this goroutine on the write.
	// SetWriteDeadline reports ErrNotSupported for writers that don't
	// implement it; there writes stay unbounded, as before.
	responseController := http.NewResponseController(w)
	bw := bufio.NewWriterSize(w, eventStreamMaxBatchBytes)
	batchTimer := time.NewTimer(batchWindow)
	if !batchTimer.Stop() {
		<-batchTimer.C
	}
	defer batchTimer.Stop()

	for {
		select {
		case data, ok := <-respChan:
			if !ok {
				log.Debug("response channel closed")
				return
			}

			log.Debug("received new data on response channel")
			flushed, err := writeSSEFrame(bw, flusher, responseController, "", data)
			if err != nil {
				log.Error(ErrWriteResponse(err))
				return
			}
			batchCount := nextBatchCount(0, flushed, bw.Buffered())
			if batchCount == 0 || bw.Buffered() >= eventStreamMaxBatchBytes {
				if err := flushSSEBuffer(bw, flusher, responseController); err != nil {
					log.Error(ErrWriteResponse(err))
					return
				}
				continue
			}

			batchTimer.Reset(batchWindow)
		// Keep in sync with the drain loop in SubscribeEventsHandler (events_stream_handler.go).
		drain:
			for batchCount < eventStreamMaxBatchSize && bw.Buffered() < eventStreamMaxBatchBytes {
				select {
				case next, ok := <-respChan:
					if !ok {
						log.Debug("response channel closed")
						_ = flushSSEBufferWithTimeout(bw, flusher, responseController, eventStreamCancelFlushTimeout)
						return
					}
					flushed, err := writeSSEFrame(bw, flusher, responseController, "", next)
					if err != nil {
						log.Error(ErrWriteResponse(err))
						return
					}
					batchCount = nextBatchCount(batchCount, flushed, bw.Buffered())
					if batchCount == 0 {
						break drain
					}
				case <-batchTimer.C:
					break drain
				case <-ctx.Done():
					log.Debug("client disconnected, flushing buffered events before stopping")
					if err := flushSSEBufferWithTimeout(bw, flusher, responseController, eventStreamCancelFlushTimeout); err != nil {
						log.Error(ErrWriteResponse(err))
					}
					return
				}
			}
			if !batchTimer.Stop() {
				select {
				case <-batchTimer.C:
				default:
				}
			}
			if err := flushSSEBuffer(bw, flusher, responseController); err != nil {
				log.Error(ErrWriteResponse(err))
				return
			}
			if flusher != nil {
				log.Debug("Flushed the messages on the wire...")
			}
		case <-ctx.Done():
			log.Debug("client disconnected, stopping flusher loop")
			return
		}
	}
}

func sendStreamEvent(ctx context.Context, respChan chan<- []byte, data []byte) bool {
	select {
	case respChan <- data:
		return true
	case <-ctx.Done():
		return false
	}
}

func listenForCoreEvents(ctx context.Context, eb *_events.EventStreamer, resp chan []byte, log logger.Handler, _ models.Provider, subscribe subscribeFunc) {
	// Subscribe synchronously so the subscription is registered before any
	// events can be published to datach — running Subscribe in a goroutine
	// left a window in which early Publish calls could be dropped.
	datach := make(chan interface{}, 10)
	subscribe(eb, datach)
	defer func() {
		eb.Unsubscribe(datach)
		// Drain any sender goroutines already past Publish's snapshot of
		// the subscriber list. Bounded by drainTimeout so we never block
		// the handler's return if the publisher is idle.
		drainTimer := time.NewTimer(eventStreamDrainTimeout)
		defer drainTimer.Stop()
		for {
			select {
			case <-datach:
			case <-drainTimer.C:
				return
			}
		}
	}()
	for {
		select {
		case datap, ok := <-datach:
			if !ok {
				return
			}
			event, ok := datap.(*meshes.EventsResponse)
			if !ok {
				continue
			}
			data, err := json.Marshal(event)
			if err != nil {
				log.Error(models.ErrMarshal(err, "event"))
				continue
			}
			if !sendStreamEvent(ctx, resp, data) {
				return
			}

		case <-ctx.Done():
			return
		}
	}
}
func listenForAdapterEvents(ctx context.Context, mClient *meshes.MeshClient, respChan chan []byte, log logger.Handler, p models.Provider, ec *models.Broadcast, systemID core.Uuid, userID string, owners *adapterOperationOwners) {
	log.Debug("Received a stream client...")
	token, _ := ctx.Value(models.TokenCtxKey).(string)
	userUUID := uuid.FromStringOrNil(userID)
	streamClient, err := mClient.MClient.StreamEvents(ctx, &meshes.EventsRequest{})
	if err != nil {
		log.Error(ErrStreamEvents(err))
		// errChan <- err
		// http.Error(w, "There was an error connecting to the backend to get events", http.StatusInternalServerError)
		return
	}

	for {
		log.Debug("Waiting to receive events.")
		event, err := streamClient.Recv()
		if err != nil {
			if err == io.EOF {
				log.Error(ErrStreamClient(err))
				return
			}
			log.Error(ErrStreamClient(err))
			return
		}
		// log.Debugf("received an event: %+#v", event)
		if !forwardAdapterEvent(owners, event, userID) {
			continue
		}
		log.Debug("Received an event.")
		// The results of operations are saved by listenForAdapterResults.
		if event.GetOperationId() == "" {
			persistAndPublishEvent(log, p, token, ec, userUUID, buildAdapterEvent(event, userUUID))
		}

		data, err := json.Marshal(event)
		if err != nil {
			log.Error(models.ErrMarshal(err, "event"))
			return
		}
		if !sendStreamEvent(ctx, respChan, data) {
			return
		}
	}
}

func closeAdapterConnections(localMeshAdaptersLock *sync.Mutex, localMeshAdapters map[string]*meshes.MeshClient) map[string]*meshes.MeshClient {
	localMeshAdaptersLock.Lock()
	for _, mcl := range localMeshAdapters {
		_ = mcl.Close()
	}
	localMeshAdaptersLock.Unlock()

	return map[string]*meshes.MeshClient{}
}

func (h *Handler) ClientEventHandler(w http.ResponseWriter, req *http.Request, prefObj *models.Preference, user *models.User, provider models.Provider) {
	if user == nil {
		writeJSONError(w, "user unauthorized", http.StatusUnauthorized)
		return
	}
	if provider == nil {
		writeJSONError(w, "provider not initialized", http.StatusInternalServerError)
		return
	}
	userID := user.ID
	token, err := provider.GetProviderToken(req)
	if err != nil {
		h.log.Error(ErrRetrieveUserToken(err))
		writeMeshkitError(w, ErrRetrieveUserToken(err), http.StatusInternalServerError)
		return
	}

	defer func() {
		_ = req.Body.Close()
	}()

	var evt events.Event
	body, err := io.ReadAll(req.Body)
	if err != nil {
		h.log.Error(ErrRequestBody(err))
		writeMeshkitError(w, ErrRequestBody(err), http.StatusBadRequest)
		return
	}

	err = json.Unmarshal(body, &evt)
	if err != nil {
		// Body unmarshal failures are client-side errors (malformed JSON).
		h.log.Error(models.ErrUnmarshal(err, "event"))
		writeMeshkitError(w, models.ErrUnmarshal(err, "event"), http.StatusBadRequest)
		return
	}

	if evt.ActedUpon == uuid.Nil || evt.Action == "" || evt.Category == "" || evt.Severity == "" {
		h.log.Error(models.ErrInvalidEventData())
		writeMeshkitError(w, models.ErrInvalidEventData(), http.StatusBadRequest)
		return
	}

	var sysID core.Uuid
	if h.SystemID != nil {
		sysID = *h.SystemID
	}

	eventBuilder := events.NewEvent().FromOwner(userID).FromSystem(sysID).
		WithCategory(evt.Category).WithAction(evt.Action).WithSeverity(events.EventSeverity(evt.Severity)).
		WithDescription(evt.Description).WithMetadata(evt.Metadata).ActedUpon(evt.ActedUpon)

	event := eventBuilder.Build()
	models.ApplyClientEventFields(event, evt)
	if verr := event.Validate(); verr != nil {
		h.log.Error(ErrInvalidClientEvent(verr))
		writeMeshkitError(w, ErrInvalidClientEvent(verr), http.StatusBadRequest)
		return
	}
	persisted, err := provider.PersistClientEvent(*event, token)
	if err != nil {
		h.log.Error(models.ErrPersistEvent(err))
		writeMeshkitError(w, models.ErrPersistEvent(err), http.StatusInternalServerError)
		return

	}
	if persisted.Disposition != "" {
		w.Header().Set(models.EventDispositionHeader, string(persisted.Disposition))
	}
	if persisted.Event == nil {
		// A remote provider recorded nothing new and did not return the
		// stored event, so there is no event to broadcast or answer with.
		w.WriteHeader(createEventStatus(persisted.Disposition))
		return
	}
	if h.config != nil && h.config.EventBroadcaster != nil {
		go h.config.EventBroadcaster.Publish(userID, persisted.Event)
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(createEventStatus(persisted.Disposition))
	err = json.NewEncoder(w).Encode(persisted.Event)
	if err != nil {
		// Headers + status committed and the response body has started
		// streaming via json.Encoder, so we cannot send a fresh JSON
		// error response here. Log only.
		h.log.Error(models.ErrMarshal(err, "event response"))
		return
	}
}

// createEventStatus is the createEvent status for what persisting the event
// did (docs/event-correlation-contract.md in meshery/schemas): 201 only when a
// new event was recorded, 200 when the create recorded nothing new - an
// occurrence counted on an open condition, its resolution, or a replay. A
// remote provider that predates correlation reports no disposition; its create
// recorded the event, so the answer is 201.
func createEventStatus(disposition models.EventDisposition) int {
	switch disposition {
	case models.EventIncremented, models.EventResolved, models.EventReplayed:
		return http.StatusOK
	default:
		return http.StatusCreated
	}
}
