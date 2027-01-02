package resolver

import (
	"context"
	"fmt"
	"reflect"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/handlers"
	serverutils "github.com/meshery/meshery/server/helpers/utils"
	"github.com/meshery/meshery/server/internal/graphql/model"
	mhelpers "github.com/meshery/meshery/server/machines/helpers"
	"github.com/meshery/meshery/server/machines/kubernetes"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/meshkit/utils"
	"github.com/meshery/meshkit/utils/broadcast"
	mesherykube "github.com/meshery/meshkit/utils/kubernetes"
	"github.com/meshery/schemas/models/core"
)

/*
*

	Contains resolvers for,
	1. Performing the synthetic test for the Operator and its controllers and returns their latest status.

	[Deprecated, the connection states should be used to control the behaviour [Connected/Disconnected]]
	2. Invoking action on the Operator (Provisoning/Deprovisioning)

*
*/
type operatorStatusK8sContext struct {
	ctxID      string
	processing interface{}
}

func (r *Resolver) broadcastOperatorStatus(ctxID string, processing interface{}, msgType string) {
	if r.Broadcast == nil {
		return
	}
	r.Broadcast.Submit(broadcast.BroadcastMessage{
		Source: broadcast.OperatorSyncChannel,
		Data: operatorStatusK8sContext{
			processing: processing,
			ctxID:      ctxID,
		},
		Type: msgType,
	})
}

// operatorMachineCtx resolves the connection state machine context that owns
// Meshery Operator lifecycle for a Kubernetes context - the same route the
// resync and controller-status paths take. Its controllers helper performs the
// action, and its K8sContext is what the cluster-scoped lock and consumer set
// are keyed on, as on every connection-driven path.
//
// Operator install and removal go through the helper rather than a meshkit
// handler read straight out of the request context, because the helper is what
// holds the resolved Helm chart version and refuses an install when no
// published version could be pinned. Reaching around it is how an unresolvable
// version would reach Helm from this entry point while every other one refused.
func operatorMachineCtx(ctx context.Context, k8scontext models.K8sContext) (*kubernetes.MachineCtx, error) {
	connectionDetail := "Kubernetes context " + k8scontext.ID + " (connection " + k8scontext.ConnectionID + ")"

	h, ok := ctx.Value(models.HandlerKey).(*handlers.Handler)
	if !ok || h == nil {
		return nil, ErrOperatorControllersHelper("No Meshery handler is present in the request context.")
	}
	tracker := h.ConnectionToStateMachineInstanceTracker
	if tracker == nil {
		return nil, ErrOperatorControllersHelper("No connection state machine tracker is available on the Meshery handler.")
	}
	if k8scontext.ConnectionID == "" {
		return nil, ErrOperatorControllersHelper("Kubernetes context " + k8scontext.ID + " carries no connection id.")
	}
	inst, ok := tracker.Get(uuid.FromStringOrNil(k8scontext.ConnectionID))
	if !ok || inst == nil || !mhelpers.HasMachineContext(inst) {
		return nil, ErrOperatorControllersHelper(connectionDetail + " has no ready state machine.")
	}
	machinectx, castErr := utils.Cast[*kubernetes.MachineCtx](inst.GetContext())
	if castErr != nil {
		return nil, ErrOperatorControllersHelper(castErr.Error())
	}
	if machinectx.MesheryCtrlsHelper == nil {
		return nil, ErrOperatorControllersHelper(connectionDetail + " has no controllers helper attached.")
	}
	return machinectx, nil
}

// changeOperatorStatus initiates asynchronous provisioning or deprovisioning of the Meshery Operator
// in the specified Kubernetes context. It validates input pointers, client readiness, and background
// configuration to guard against runtime panics in detached execution routines.
func (r *Resolver) changeOperatorStatus(ctx context.Context, provider models.Provider, status model.Status, ctxID string) (model.Status, error) {
	// Only ENABLED and DISABLED are requests to change the operator. Any other
	// Status, such as CONNECTED or UNKNOWN, used to fall through to uninstall.
	if err := validateTargetStatus(status); err != nil {
		if r.Log != nil {
			r.Log.Error(err)
		}
		return model.StatusUnknown, err
	}

	deleteOperator := true

	if status == model.StatusEnabled {
		if r.Log != nil {
			r.Log.Info("Installing Operator")
		}
		deleteOperator = false
	} else {
		if r.Log != nil {
			r.Log.Info("Uninstalling Operator in context ", ctxID)
		}
	}

	var kubeclient *mesherykube.Client
	var k8scontext models.K8sContext
	var err error
	if ctxID != "" {
		allContexts, ok := ctx.Value(models.AllKubeClusterKey).([]*models.K8sContext)
		if !ok || len(allContexts) == 0 {
			if r.Log != nil {
				r.Log.Error(ErrNilClient)
			}
			r.broadcastOperatorStatus(ctxID, ErrNilClient, "error")
			return model.StatusUnknown, ErrNilClient
		}
		found := false
		for _, c := range allContexts {
			if c == nil {
				continue
			}
			if c.ID == ctxID {
				k8scontext = *c
				found = true
				break
			}
		}
		if !found {
			if r.Log != nil {
				r.Log.Error(ErrNilClient)
			}
			r.broadcastOperatorStatus(ctxID, ErrNilClient, "error")
			return model.StatusUnknown, ErrNilClient
		}
	} else {
		k8scontexts, ok := ctx.Value(models.KubeClustersKey).([]models.K8sContext)
		if !ok || len(k8scontexts) == 0 {
			if r.Log != nil {
				r.Log.Error(model.ErrMesheryClientNil)
			}
			r.broadcastOperatorStatus(ctxID, model.ErrMesheryClientNil, "error")
			return model.StatusUnknown, model.ErrMesheryClientNil
		}
		k8scontext = k8scontexts[0]
	}

	effectiveCtxID := ctxID
	if effectiveCtxID == "" {
		effectiveCtxID = k8scontext.ID
	}

	kubeclient, err = k8scontext.GenerateKubeHandler()
	if err != nil {
		clientErr := model.ErrMesheryClient(err)
		if r.Log != nil {
			r.Log.Error(clientErr)
		}
		r.broadcastOperatorStatus(effectiveCtxID, clientErr, "error")
		return model.StatusUnknown, clientErr
	}
	if kubeclient == nil || kubeclient.KubeClient == nil {
		if r.Log != nil {
			r.Log.Error(ErrNilClient)
		}
		r.broadcastOperatorStatus(effectiveCtxID, ErrNilClient, "error")
		return model.StatusUnknown, ErrNilClient
	}

	// Resolve the lifecycle owner before reporting the request as accepted, so a
	// connection that cannot be acted on fails the mutation outright instead of
	// reporting "processing" and then going quiet.
	eventEnv := resolveOperatorEventEnv(ctx)
	eventAction := "deploy"
	if status == model.StatusDisabled {
		eventAction = "undeploy"
	}
	// Parse the connection ID up front so the synchronous error paths can
	// publish events with a real ActedUpon value. GetEvents filters on
	// acted_upon (not metadata.contextID), so a zero UUID on these events
	// makes them invisible to connection-filtered queries in the UI even
	// though the unfiltered SSE stream still delivers them. Leave the
	// zero-value fallback only when the context carries no usable
	// ConnectionID (the parse error path).
	var syncConnUUID core.Uuid
	if parsed, perr := uuid.FromString(k8scontext.ConnectionID); perr == nil {
		syncConnUUID = core.Uuid(parsed)
	}
	machinectx, err := operatorMachineCtx(ctx, k8scontext)
	if err != nil {
		if r.Log != nil {
			r.Log.Error(err)
		}
		r.broadcastOperatorStatus(effectiveCtxID, err, "error")
		// Route the same failure through the events stream: the broadcast
		// above goes to a channel with no production subscriber (#28040).
		// syncConnUUID was parsed above from k8scontext.ConnectionID, so
		// ActedUpon carries the connection ID and this event is visible
		// to connection-filtered queries in the UI.
		r.publishOperatorEvent(eventEnv, provider, syncConnUUID, effectiveCtxID, eventAction, err)
		return model.StatusUnknown, err
	}

	if r.Config == nil || r.Config.OperatorTracker == nil {
		err := ErrOperatorSubscription(fmt.Errorf("operator tracker is not initialized"))
		if r.Log != nil {
			r.Log.Error(err)
		}
		r.broadcastOperatorStatus(effectiveCtxID, err, "error")
		r.publishOperatorEvent(eventEnv, provider, syncConnUUID, effectiveCtxID, eventAction, err)
		return model.StatusUnknown, err
	}

	if r.Config.OperatorTracker.DisableOperator { // Do not deploy operator if explicitly in disabled mode
		err := ErrOperatorSubscription(fmt.Errorf("operator deployment is explicitly disabled"))
		if r.Log != nil {
			r.Log.Info("skipping operator deployment (in disabled mode)")
		}
		r.broadcastOperatorStatus(effectiveCtxID, err, "error")
		r.publishOperatorEvent(eventEnv, provider, syncConnUUID, effectiveCtxID, eventAction, err)
		return model.StatusDisabled, err
	}

	// Snapshot the context before the asynchronous callback: K8sContext is
	// replaced whole under setupLock by RefreshK8sContext, so reading it
	// directly inside the goroutine could hand SetOperatorDeployment a
	// half-replaced context and the wrong cluster identity.
	k8sCtx := machinectx.K8sContextSnapshot()
	if effectiveCtxID == "" && k8sCtx.ID != "" {
		effectiveCtxID = k8sCtx.ID
	}

	// Tell operator status subscription that operation is starting.
	r.broadcastOperatorStatus(effectiveCtxID, true, "health")

	deployOperator := r.setOperatorDeploymentFn
	if deployOperator == nil {
		deployOperator = (*models.MesheryControllersHelper).SetOperatorDeployment
	}
	subscribeBroker := r.subscribeToBrokerFn
	if subscribeBroker == nil {
		subscribeBroker = model.SubscribeToBrokerForContext
	}

	// Capture identity bits the goroutine needs: the request context will
	// be cancelled by the time the goroutine publishes, so eventEnv is
	// closed over as a plain value (no ctx access inside the goroutine).
	connUUID, _ := uuid.FromString(k8sCtx.ConnectionID)
	connUUIDCore := core.Uuid(connUUID)
	go func(del bool, kubeclient *mesherykube.Client, targetCtxID string, connUUID core.Uuid) {
		panicked := serverutils.Guard("graphql-operator-deploy", r.Log, func() {
			// SetOperatorDeployment carries the same guard the connect-time path
			// uses, so an unresolvable chart version is refused identically here
			// rather than being handed to Helm as an opaque chart-not-found. It also
			// re-resolves that version first, so clicking deploy again after the
			// chart repository recovers is a retry that can actually succeed.
			err := deployOperator(machinectx.MesheryCtrlsHelper, r.Config.OperatorTracker, k8sCtx, !del)
			if err != nil {
				if r.Log != nil {
					r.Log.Error(err)
				}
				r.broadcastOperatorStatus(targetCtxID, err, "error")
				r.publishOperatorEvent(eventEnv, provider, connUUID, targetCtxID, eventAction, err)
				return
			}

			// Keyed by the connection ID the next attach reads back, not ctxID: ctxID
			// may be empty (the first context is then used) and a context ID is a
			// credentials hash. operatorMachineCtx guarantees it is non-empty.
			r.Config.OperatorTracker.Undeployed(k8sCtx.ConnectionID, del)

			if r.Log != nil {
				r.Log.Info("Operator operation executed")
			}

			r.broadcastOperatorStatus(targetCtxID, false, "health")
			if !del {
				endpoint, err := subscribeBroker(provider, kubeclient, r.BrokerConn, connectionTrackerSingleton, targetCtxID)
				if r.Log != nil {
					r.Log.Debug("Endpoint: ", endpoint)
				}
				if err != nil {
					if r.Log != nil {
						r.Log.Error(err)
					}
					r.broadcastOperatorStatus(targetCtxID, err, "health")
					r.publishOperatorEvent(eventEnv, provider, connUUID, targetCtxID, eventAction, err)
					return
				}
				if r.Log != nil {
					r.Log.Info("Connected to broker at:", endpoint)
					connectionTrackerSingleton.Log(r.Log)
				}
			}

			if r.Log != nil {
				r.Log.Info("Meshsync operation executed")
			}

			// r.operatorChannel <- &model.OperatorStatus{
			// 	Status: status,
			// }
		})
		if panicked {
			// The 202 already went out, so the client is polling. Surface the
			// failure through the same channel every other error on this path
			// uses, so the UI does not hang on StatusProcessing forever. Guard
			// has logged the panic and stack through utils.ReportRecoveredPanic;
			// the broadcast carries a short user-facing message rather than the
			// raw panic value.
			panicErr := ErrOperatorDeployPanic(targetCtxID)
			r.broadcastOperatorStatus(targetCtxID, panicErr, "error")
			r.publishOperatorEvent(eventEnv, provider, connUUID, targetCtxID, eventAction, panicErr)
		}
	}(deleteOperator, kubeclient, effectiveCtxID, connUUIDCore)

	return model.StatusProcessing, nil
}

// operatorEventEnv carries the identity bits needed to mint and route an
// event from changeOperatorStatus. Extracted once at the top of the
// request so the background goroutine can publish after the request
// context has been cancelled.
type operatorEventEnv struct {
	token    string
	userID   uuid.UUID
	systemID uuid.UUID
}

// resolveOperatorEventEnv reads token, user, and system ID out of the
// GraphQL request context. Any missing piece is left zero-valued - the
// publish helper no-ops when it cannot identify the owner.
func resolveOperatorEventEnv(ctx context.Context) operatorEventEnv {
	var env operatorEventEnv
	if t, ok := ctx.Value(models.TokenCtxKey).(string); ok {
		env.token = t
	}
	if u, ok := ctx.Value(models.UserCtxKey).(*models.User); ok && u != nil {
		// u.ID is core.Uuid (array type), directly convertible to gofrs uuid.UUID.
		env.userID = uuid.UUID(u.ID)
	}
	if h, ok := ctx.Value(models.HandlerKey).(*handlers.Handler); ok && h != nil && h.SystemID != nil {
		env.systemID = *h.SystemID
	}
	return env
}

// isNilResolverProvider mirrors handlers.isNilProvider: it reports nil for
// both untyped nil and typed-nil pointer interfaces, because calling
// PersistEvent on a typed-nil Provider panics in the same way as any
// other nil-receiver method call.
func isNilResolverProvider(provider models.Provider) bool {
	if provider == nil {
		return true
	}
	val := reflect.ValueOf(provider)
	return val.Kind() == reflect.Pointer && val.IsNil()
}

// publishOperatorEvent persists an operator-flavored error event through
// the provider and publishes it on the handler-wide EventBroadcaster, so
// the initiating client sees the failure on the SSE events stream (the
// transport the UI actually subscribes to in production). This is the
// delivery-path complement to r.broadcastOperatorStatus, which publishes
// to broadcast.OperatorSyncChannel - a channel with no production
// subscriber since the operator GraphQL subscription was retired
// (see meshery/meshery#28040). Both calls coexist: the broadcaster call
// is cheap and preserves the hook if the subscription is ever revived.
//
// A missing EventBroadcaster, missing userID, or nil provider silently
// no-ops rather than returning an error, because every caller here is
// already on a failure path and a secondary delivery failure should not
// mask the primary one.
func (r *Resolver) publishOperatorEvent(env operatorEventEnv, provider models.Provider, connID core.Uuid, ctxID, action string, publishErr error) {
	if r.Config == nil || r.Config.EventBroadcaster == nil {
		return
	}
	if isNilResolverProvider(provider) {
		return
	}
	var zero uuid.UUID
	if env.userID == zero {
		return
	}
	ownerID := core.Uuid(env.userID)
	// Build, then attach the error LAST: AttachEventError must come after
	// WithMetadata (which replaces the whole map) so metadata.error carries
	// the MeshKit code, probable causes, and remediation the UI reads in
	// NotificationCenter for the error-reference link.
	builder := events.NewEvent().
		ActedUpon(connID).
		FromOwner(ownerID).
		FromSystem(env.systemID).
		WithCategory("operator").
		WithAction(action).
		WithSeverity(events.Error).
		WithDescription(publishErr.Error()).
		WithMetadata(map[string]any{"contextID": ctxID})
	models.AttachEventError(builder, publishErr, r.Log)
	event := builder.Build()
	prepared := models.PrepareEventForPersistence(*event, r.Log)
	persisted, perr := provider.PersistEvent(prepared, env.token)
	if perr != nil {
		if r.Log != nil {
			r.Log.Error(perr)
		}
		return
	}
	if persisted.Event != nil {
		r.Config.EventBroadcaster.Publish(ownerID, persisted.Event)
	}
}
