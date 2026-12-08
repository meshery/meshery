package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/machines"
	mhelpers "github.com/meshery/meshery/server/machines/helpers"
	"github.com/meshery/meshery/server/machines/kubernetes"
	"github.com/meshery/meshery/server/models"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/schemas/models/core"
	"gorm.io/gorm"
)

type trackerCleanupDoneKeyType string

const trackerCleanupDoneKey trackerCleanupDoneKeyType = "trackerCleanupDone"

// defaultFSMTransitionTimeout is the maximum duration permitted for asynchronous
// state machine transitions triggered during request handling (discovery, connect,
// delete). Bounding the detached context prevents leaked goroutines and indefinite
// lock retention on unresponsive clusters.
const defaultFSMTransitionTimeout = 2 * time.Minute

// Deprecated: GetAllContexts (GET /api/system/kubernetes/contexts) is being
// retired in favor of the connections API (kind=kubernetes) — everything is now
// connection-driven. The UI derives its k8s context list from connections; this
// endpoint remains only for the search-as-you-type context lookup.
func (h *Handler) GetAllContexts(w http.ResponseWriter, req *http.Request, _ *models.Preference, _ *models.User, provider models.Provider) {
	token, ok := req.Context().Value(models.TokenCtxKey).(string)
	if !ok {
		writeMeshkitError(w, ErrFetchToken(fmt.Errorf("token not found in request context")), http.StatusInternalServerError)
		return
	}

	if provider == nil {
		err := ErrGetK8sContexts(fmt.Errorf("provider not initialized"))
		h.log.Error(err)
		writeMeshkitError(w, err, http.StatusInternalServerError)
		return
	}

	q := req.URL.Query()
	// Don't fetch credentials as UI has no use case.
	vals, err := provider.GetK8sContexts(token, q.Get("page"), q.Get("pagesize"), q.Get("search"), q.Get("order"), "", false)
	if err != nil {
		if isPaginationError(err) {
			writeMeshkitError(w, err, http.StatusBadRequest)
			return
		}
		h.log.Error(ErrGetK8sContexts(err))
		writeMeshkitError(w, ErrGetK8sContexts(err), http.StatusInternalServerError)
		return
	}
	var mesheryK8sContextPage models.MesheryK8sContextPage
	err = json.Unmarshal(vals, &mesheryK8sContextPage)
	if err != nil {
		obj := "k8s context"
		h.log.Error(models.ErrUnmarshal(err, obj))
		writeMeshkitError(w, models.ErrUnmarshal(err, obj), http.StatusInternalServerError)
		return
	}
	if err := json.NewEncoder(w).Encode(mesheryK8sContextPage); err != nil {
		h.log.Error(ErrEncodeK8sContexts(err))
		writeMeshkitError(w, ErrEncodeK8sContexts(err), http.StatusInternalServerError)
		return
	}
}

// GetContext serves GET /api/system/kubernetes/contexts/{id}, returning the
// single Kubernetes context for the given connection id.
func (h *Handler) GetContext(w http.ResponseWriter, req *http.Request, _ *models.Preference, _ *models.User, provider models.Provider) {
	contextID, err := uuid.FromString(mux.Vars(req)["id"])
	if err != nil {
		invalidIDErr := models.ErrInvalidUUID(fmt.Errorf("invalid context ID: %w", err))
		if h.log != nil {
			h.log.Error(invalidIDErr)
		}
		writeMeshkitError(w, invalidIDErr, http.StatusBadRequest)
		return
	}
	if contextID == uuid.Nil {
		invalidIDErr := models.ErrInvalidUUID(fmt.Errorf("invalid context ID: %s", contextID))
		if h.log != nil {
			h.log.Error(invalidIDErr)
		}
		writeMeshkitError(w, invalidIDErr, http.StatusBadRequest)
		return
	}

	token, ok := req.Context().Value(models.TokenCtxKey).(string)
	if !ok {
		writeMeshkitError(w, ErrFetchToken(fmt.Errorf("token not found in request context")), http.StatusInternalServerError)
		return
	}

	if provider == nil {
		err := ErrGetK8sContexts(fmt.Errorf("provider not initialized"))
		if h.log != nil {
			h.log.Error(err)
		}
		writeMeshkitError(w, err, http.StatusInternalServerError)
		return
	}

	val, err := provider.GetK8sContext(token, contextID.String())
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) || meshkiterrors.GetCode(err) == models.ErrResultNotFoundCode || providerStatus(err) == http.StatusNotFound {
			notFoundErr := models.ErrResultNotFound(err)
			if h.log != nil {
				h.log.Error(notFoundErr)
			}
			writeMeshkitError(w, notFoundErr, http.StatusNotFound)
			return
		}
		if h.log != nil {
			h.log.Error(ErrGetK8sContexts(err))
		}
		writeMeshkitError(w, ErrGetK8sContexts(err), http.StatusInternalServerError)
		return
	}

	val.RedactCredentials()

	if err := json.NewEncoder(w).Encode(val); err != nil {
		if h.log != nil {
			h.log.Error(ErrEncodeK8sContexts(err))
		}
		writeMeshkitError(w, ErrEncodeK8sContexts(err), http.StatusInternalServerError)
		return
	}
}

func (h *Handler) DeleteContext(w http.ResponseWriter, req *http.Request, _ *models.Preference, user *models.User, provider models.Provider) {
	contextUUID, err := uuid.FromString(mux.Vars(req)["id"])
	if err != nil {
		invalidIDErr := models.ErrInvalidUUID(fmt.Errorf("invalid context ID: %w", err))
		if h.log != nil {
			h.log.Error(invalidIDErr)
		}
		writeMeshkitError(w, invalidIDErr, http.StatusBadRequest)
		return
	}
	if contextUUID == uuid.Nil {
		invalidIDErr := models.ErrInvalidUUID(fmt.Errorf("invalid context ID: %s", contextUUID))
		if h.log != nil {
			h.log.Error(invalidIDErr)
		}
		writeMeshkitError(w, invalidIDErr, http.StatusBadRequest)
		return
	}

	var userID core.Uuid
	if user != nil {
		userID = user.ID
	}
	var systemID uuid.UUID
	if h.SystemID != nil {
		systemID = *h.SystemID
	}

	contextID := contextUUID.String()

	// Each event of the deletion starts from its own builder.
	newEvent := func() *events.EventBuilder {
		return events.NewEvent().ActedUpon(contextUUID).FromOwner(userID).FromSystem(systemID).WithCategory("connection").WithAction("delete")
	}

	token, ok := req.Context().Value(models.TokenCtxKey).(string)
	if !ok {
		writeMeshkitError(w, ErrFetchToken(fmt.Errorf("token not found in request context")), http.StatusInternalServerError)
		return
	}

	if provider == nil {
		err := ErrGetK8sContexts(fmt.Errorf("provider not initialized"))
		if h.log != nil {
			h.log.Error(err)
		}
		writeMeshkitError(w, err, http.StatusInternalServerError)
		return
	}

	smInstanceTracker := h.ConnectionToStateMachineInstanceTracker
	k8scontext, err := provider.GetK8sContext(token, contextID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) || meshkiterrors.GetCode(err) == models.ErrResultNotFoundCode || providerStatus(err) == http.StatusNotFound {
			notFoundErr := models.ErrResultNotFound(err)
			if h.log != nil {
				h.log.Error(notFoundErr)
			}
			writeMeshkitError(w, notFoundErr, http.StatusNotFound)
			return
		}
		ctxName := k8scontext.Name
		if ctxName == "" {
			ctxName = contextID
		}
		event := newEvent().WithSeverity(events.Error).
			WithDescription(fmt.Sprintf("Failed to delete connection for %s", ctxName)).
			WithMetadata(map[string]interface{}{
				"error": err,
			}).Build()
		h.persistAndPublish(provider, token, userID, event)
		if h.log != nil {
			h.log.Error(ErrGetK8sContexts(err))
		}
		writeMeshkitError(w, ErrGetK8sContexts(err), http.StatusInternalServerError)
		return
	}

	// Refuse to start a deletion when cleanup cannot obtain its context list.
	// Returning an error here leaves the operation retryable and makes the
	// skipped cleanup visible to the caller.
	contexts, listErr := loadContextsForDeletion(provider, token)
	if listErr != nil {
		handlerErr := ErrGetK8sContexts(listErr)
		if h.log != nil {
			h.log.Error(handlerErr)
		}
		writeMeshkitError(w, handlerErr, http.StatusInternalServerError)
		return
	}

	description := fmt.Sprintf("Delete request received for kubernetes context \"%s\"", k8scontext.Name)

	event := newEvent().WithSeverity(events.Informational).WithDescription(description).Build()
	_, _ = provider.PersistEvent(*event, token)

	machineCtx := &kubernetes.MachineCtx{
		K8sContext:         k8scontext,
		MesheryCtrlsHelper: h.MesheryCtrlsHelper,
		K8sCompRegHelper:   h.K8sCompRegHelper,
		OperatorTracker:    h.config.OperatorTracker,
		K8scontextChannel:  h.config.K8scontextChannel,
		EventBroadcaster:   h.config.EventBroadcaster,
		RegistryManager:    h.registryManager,
	}

	connectionUUID := contextUUID

	inst, err := mhelpers.InitializeMachineWithContext(
		machineCtx,
		req.Context(),
		connectionUUID,
		userID,
		smInstanceTracker,
		h.log,
		provider,
		machines.InitialState,
		"kubernetes",
		kubernetes.AssignInitialCtx,
	)
	if err != nil {
		wrappedErr := ErrInitializeMachine(err)
		initErrEvent := newEvent().WithSeverity(events.Error).WithDescription(fmt.Sprintf("Failed to initialize connection %s for deletion", contextID)).WithMetadata(map[string]interface{}{
			"error": wrappedErr,
		}).Build()
		if initErrEvent != nil {
			_, _ = provider.PersistEvent(*initErrEvent, token)
			if h.config != nil && h.config.EventBroadcaster != nil {
				go h.config.EventBroadcaster.Publish(userID, initErrEvent)
			}
		}
		if h.log != nil {
			h.log.Error(wrappedErr)
		}
	}

	// A machine that never initialized has no FSM state to unwind and no
	// cluster-side resources to clean up: DeleteAction's work (undeploying
	// operators, flushing MeshSync data) all runs off a MachineCtx that was
	// never assigned, so SendEvent would only fail with ErrAssertMachineCtx.
	// Crucially it would also fail *before* reaching the Remove below, leaking
	// the tracker entry for a connection the user just deleted - so drop the
	// entry directly instead. See mhelpers.HasMachineContext.
	if !mhelpers.HasMachineContext(inst) {
		if smInstanceTracker != nil && inst != nil {
			smInstanceTracker.CompareAndDelete(connectionUUID, inst)
		}
	} else {
		// Detach from the request context so cancellation on HTTP handler exit
		// does not abort background state machine transitions, bounded by a timeout.
		detachedCtx, cancel := context.WithTimeout(context.WithoutCancel(req.Context()), defaultFSMTransitionTimeout)
		detachedCtx = context.WithValue(detachedCtx, models.AllKubeClusterKey, contexts)
		cleanupDoneCh, _ := req.Context().Value(trackerCleanupDoneKey).(chan struct{})
		go func(inst *machines.StateMachine) {
			defer cancel()
			if cleanupDoneCh != nil {
				defer close(cleanupDoneCh)
			}

			event, sendErr := inst.SendEvent(detachedCtx, machines.Delete, nil)
			deleteGenerationCtx := inst.GetLifecycleCtx()
			if sendErr != nil {
				if h.log != nil {
					h.log.Error(sendErr)
				}
				h.reportMachineOutcome(provider, token, userID, event, sendErr)
				if h.log != nil {
					h.log.Debug(event)
				}
				if smInstanceTracker != nil {
					smInstanceTracker.RemoveIfMatchAndGeneration(connectionUUID, inst, deleteGenerationCtx)
				}
				return
			}

			// Wait for any asynchronous DeleteAction side-effects (which hold ActionMutex)
			// to finish before evaluating generation-based tracker removal.
			if mCtx, castErr := kubernetes.GetMachineCtx(inst.GetContext(), nil); castErr == nil && mCtx != nil {
				mCtx.WaitDeleteCleanup()
				am := mCtx.GetActionMutex()
				am.Lock()
				am.Unlock()
			}
			if smInstanceTracker != nil {
				smInstanceTracker.RemoveIfMatchAndGeneration(connectionUUID, inst, deleteGenerationCtx)
			}

			// Deleting a connection that was NOTFOUND resolves its
			// unreachable condition; the routine outcome is already
			// reported by the request's own event.
			if event != nil && event.ResolvedAt != nil {
				h.persistAndPublish(provider, token, userID, event)
			}
		}(inst)
	}

	if err != nil {
		if h.log != nil {
			h.log.Error(err)
		}
		event := newEvent().WithSeverity(events.Error).WithDescription(fmt.Sprintf("Failed to update connection status for %s", contextID)).WithMetadata(map[string]interface{}{
			"error": err,
		}).Build()
		h.persistAndPublish(provider, token, userID, event)
		writeMeshkitError(w, ErrFailToDelete(err, "context"), http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusOK)
}

// loadContextsForDeletion obtains an unfiltered snapshot before the delete
// transition, so cluster data is retained while any other context refers to it.
func loadContextsForDeletion(provider interface {
	GetK8sContexts(token, page, pageSize, search, order, status string, withCredentials bool) ([]byte, error)
}, token string) ([]*models.K8sContext, error) {
	const pageSize = 100
	var contexts []*models.K8sContext
	var expectedTotal int
	seen := make(map[string]struct{})
	for page := 0; ; page++ {
		data, err := provider.GetK8sContexts(token, strconv.Itoa(page), strconv.Itoa(pageSize), "", "", "", true)
		if err != nil {
			return nil, err
		}
		var result models.MesheryK8sContextPage
		if err := json.Unmarshal(data, &result); err != nil {
			return nil, err
		}
		// Changing totals or repeated IDs show that offset pagination shifted.
		// A stable count still cannot guarantee a transactional snapshot.
		if page == 0 {
			expectedTotal = result.TotalCount
		} else if result.TotalCount != expectedTotal {
			return nil, fmt.Errorf("kubernetes context count changed during pagination")
		}
		for _, item := range result.Contexts {
			if item == nil || item.ID == "" {
				return nil, fmt.Errorf("invalid Kubernetes context in snapshot")
			}
			if _, exists := seen[item.ID]; exists {
				return nil, fmt.Errorf("duplicate Kubernetes context in snapshot")
			}
			seen[item.ID] = struct{}{}
		}
		contexts = append(contexts, result.Contexts...)
		if len(contexts) > expectedTotal {
			return nil, fmt.Errorf("inconsistent Kubernetes context count")
		}
		if len(contexts) == expectedTotal {
			return contexts, nil
		}
		if len(result.Contexts) == 0 {
			return nil, fmt.Errorf("incomplete Kubernetes context list")
		}
	}
}
