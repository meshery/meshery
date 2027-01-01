package models

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/meshery/schemas/models/core"

	"maps"

	"github.com/gofrs/uuid"
	mesheryutils "github.com/meshery/meshery/server/helpers/utils"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/broker"
	channelBroker "github.com/meshery/meshkit/broker/channel"
	"github.com/meshery/meshkit/broker/nats"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/controllers"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/meshkit/utils"
	mesherykube "github.com/meshery/meshkit/utils/kubernetes"
	libmeshsync "github.com/meshery/meshsync/pkg/lib/meshsync"
	controllersconfig "github.com/meshery/schemas/models/v1alpha1/controllers_config"
	"github.com/spf13/viper"
)

const (
	ChartRepo                     = "https://meshery.github.io/meshery.io/charts"
	MesheryServerBrokerConnection = "meshery-server"
)

type MesheryControllerStatusAndVersion struct {
	Status  controllers.MesheryControllerStatus
	Version string
}

type MesheryController int

const (
	MesheryBroker MesheryController = iota
	Meshsync
	MesheryOperator
)

// MesheryControllers is every controller Meshery manages on a Kubernetes
// connection, in enum order. It is the authoritative set: AddCtxControllerHandlers
// attaches a handler for each of these, so a caller that must account for every
// controller - whether or not a handler could be attached - iterates this rather
// than the handler map, which is missing entries precisely when something went
// wrong.
var MesheryControllers = []MesheryController{MesheryBroker, Meshsync, MesheryOperator}

type lifecycleCtxKey struct{}

func WithLifecycleContext(ctx, lifecycleCtx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if lifecycleCtx == nil {
		return ctx
	}
	return context.WithValue(ctx, lifecycleCtxKey{}, lifecycleCtx)
}

func lifecycleContextFrom(ctx context.Context) context.Context {
	if ctx == nil {
		return nil
	}
	lc, _ := ctx.Value(lifecycleCtxKey{}).(context.Context)
	return lc
}

type embeddedRedriveArgs struct {
	ctx               context.Context
	k8s               K8sContext
	userID            core.Uuid
	mesheryInstanceID core.Uuid
	provider          Provider
}

type controllerHandlerIdentity struct {
	contextID string
	server    string
	serverID  *core.Uuid
}

func newControllerHandlerIdentity(ctx K8sContext) controllerHandlerIdentity {
	id := controllerHandlerIdentity{
		contextID: ctx.ID,
		server:    ctx.Server,
	}
	if ctx.KubernetesServerID != nil && *ctx.KubernetesServerID != uuid.Nil {
		sid := *ctx.KubernetesServerID
		id.serverID = &sid
	}
	return id
}

func (id controllerHandlerIdentity) isEmpty() bool {
	return id.contextID == "" && id.server == "" && id.serverID == nil
}

func (id controllerHandlerIdentity) matches(k8sctx K8sContext) bool {
	// Leave identity unset compatible with tests that populate
	// ctxControllerHandlers directly without calling AddCtxControllerHandlers.
	if id.isEmpty() {
		return true
	}
	if id.contextID != "" && k8sctx.ID != "" && id.contextID != k8sctx.ID {
		return false
	}
	if id.server != "" && k8sctx.Server != "" && id.server != k8sctx.Server {
		return false
	}
	if id.serverID != nil && k8sctx.KubernetesServerID != nil && *k8sctx.KubernetesServerID != uuid.Nil && *id.serverID != *k8sctx.KubernetesServerID {
		return false
	}
	return true
}

type MesheryControllersHelper struct {
	//  controller handlers for a particular context
	// this will be used as the source of truth
	ctxControllerHandlers map[MesheryController]controllers.IMesheryController
	// ctxControllerIdentity records the context/cluster identity the attached
	// ctxControllerHandlers were built for so cluster-moving refreshes and
	// concurrent requests cannot act on a different cluster's handlers.
	ctxControllerIdentity controllerHandlerIdentity

	// operator status for a particular context
	ctxOperatorStatus controllers.MesheryControllerStatus

	ctrlMu      sync.RWMutex
	lifecycleMu sync.Mutex
	ownershipMu sync.Mutex

	// meshsync data handler for a particular context
	ctxMeshsyncDataHandler          *MeshsyncDataHandler
	ctxMeshsyncDataHandlerContextID string
	inFlightMeshsyncContextID       string
	inFlightControllerContextID     string
	ctxMeshsyncDataHandlerMode      connections.MeshsyncDeploymentMode
	ctxMeshsyncDataHandlerEpoch     uint64
	meshsyncSessionEpoch            uint64
	embeddedRunDone                 <-chan struct{}
	embeddedRunSignature            string
	pendingRetiredEmbeddedRunDone   <-chan struct{}
	pendingRetiredRedriveActive     bool
	pendingRetiredRedrive           *embeddedRedriveArgs

	// meshsyncConnectedEventEmitted tracks whether we already published the
	// "MeshSync connected in <mode> mode" event for the current data-handler
	// session. AddMeshsyncDataHandlers can be invoked concurrently while the
	// handler stays attached; atomic avoids a data race and re-broadcast spam.
	meshsyncConnectedEventEmitted atomic.Bool

	// brokerPortForward is the self-healing port-forward to the NATS pod used when
	// the connection's cluster is not the one Meshery runs in, so a ClusterIP-only
	// broker is not directly reachable. nil when the target is Meshery's own
	// cluster or when managed forwarding is disabled.
	brokerPortForward *mesherykube.PortForwarder

	// hostCluster identifies the cluster Meshery Server runs in, if any, so the
	// managed port-forward is skipped only for a connection to that cluster.
	// Never nil once constructed; injected so tests need no cluster.
	hostCluster *hostCluster

	// brokerTarget is the endpoint and token the attached operator-mode data
	// handler's broker connection was built from, and owns the supervisor that
	// rebuilds the connection when the broker is recreated under it. nil when
	// no such handler is attached. Guarded by meshsyncMutex.
	brokerTarget *brokerTarget
	// operatorSupervisorInvalidated marks a retained operator-mode handler
	// whose supervisor was stopped by a deployment-mode change before the
	// handler itself was retired, so the next operator attach recreates it
	// with supervision. Guarded by meshsyncMutex.
	operatorSupervisorInvalidated bool

	// brokerStartupRetry owns a pending first attachment while the broker is
	// becoming ready. Guarded by meshsyncMutex.
	brokerStartupRetry *brokerStartupRetry
	// brokerStartFailureReported is set once a handler that failed to start was
	// reported, so the startup retry does not report it on every attempt.
	brokerStartFailureReported bool

	// brokerRebuildCancel cancels the replacement wait of an in-flight broker
	// rebuild, if one is running, and brokerRebuildStale is the old handler
	// that wait is keeping alive. Both are guarded by meshsyncMutex:
	// recheckBroker sets them before it waits for the replacement to connect
	// and clears them when the wait ends, and RemoveMeshSyncDataHandler
	// closes the channel and stops the old handler, so removal does not leave
	// it running until the wait expires. nil when no rebuild is waiting.
	brokerRebuildCancel chan struct{}
	brokerRebuildStale  *MeshsyncDataHandler

	// newBrokerConnection opens the NATS connection to the broker. It is
	// nats.New; injected so tests need no NATS server. Never nil once
	// constructed.
	newBrokerConnection func(nats.Options) (broker.Handler, error)

	// brokerReachable reports whether a broker endpoint answers. It is
	// brokerAnswers; injected so tests need no listener. Never nil once
	// constructed.
	brokerReachable func(endpoint string) bool

	// brokerRecheckInterval is how often the supervisor looks at a broker
	// connection, and brokerStaleAfter how long it must have been down before
	// the broker's endpoint and token are re-resolved. See superviseBroker.
	brokerRecheckInterval time.Duration
	brokerStaleAfter      time.Duration

	// brokerConnectWait bounds how long a rebuild waits for its replacement
	// handler to report connected before giving up on it. See
	// defaultBrokerConnectWait; zero means the default.
	brokerConnectWait time.Duration

	log          logger.Handler
	oprDepConfig controllers.OperatorDeploymentConfig
	dbHandler    *database.Handler

	meshsyncDeploymentMode    connections.MeshsyncDeploymentMode
	meshsyncDeploymentModeSet bool

	// controllersConfig is the resolved (merged, explicitly-set) Meshery
	// Operator / MeshSync / Broker configuration for the context this helper
	// serves: per-connection override merged over the server-wide defaults.
	// Set alongside the deployment mode when a connection connects or its
	// configuration changes; consumed by the embedded meshsync run options.
	controllersConfig *controllersconfig.MesheryControllersConfig

	// attachedOperatorChartVersion is the Meshery Operator Helm chart version the
	// currently attached operator controller handler was constructed with. The
	// meshkit handler captures its deployment config at construction, so this is
	// the only record of what a later `operator.version` change has to differ
	// from before a redeploy is warranted. "" until handlers are attached.
	attachedOperatorChartVersion string

	// chartVersions lists the versions a Helm repository publishes for a chart.
	// Injected rather than called directly so tests resolve against a fixed
	// catalogue instead of the network. Never nil once constructed.
	chartVersions func(repo, chart string) ([]string, error)

	// reattachControllerHandlers re-runs handler attachment ahead of an install,
	// which is what re-resolves the chart version. It is AddCtxControllerHandlers
	// and is injected for the same reason chartVersions is: the state it produces
	// is otherwise unreachable from a test.
	//
	// Specifically, AddCtxControllerHandlers clears operatorChartError exactly
	// where it resolves a version, so it can never return having both succeeded
	// and left a refusal standing. That is the state operatorInstallTargetFor
	// guards the install sites against (with operatorInstallTarget delegating to
	// it), and without this seam the guard is unreachable -
	// so nothing would notice an install site that stopped consulting it, which is
	// how this gap survived once already. Never nil once constructed.
	reattachControllerHandlers func(K8sContext)

	// event broadcasting dependencies
	eventBroadcaster *Broadcast
	provider         Provider
	systemID         *core.Uuid

	// meshsyncMutex serializes MeshSync data handler initialization and
	// teardown across retries and concurrent callers so overlapping setup
	// attempts cannot start handlers that overwrite one another.
	meshsyncMutex sync.Mutex

	// runLibMeshsync launches the embedded MeshSync runner. Defaults to
	// libmeshsync.Run when nil; tests inject a context-scoped stub to avoid
	// mutating libmeshsync's package-level config globals across concurrent runs.
	runLibMeshsync func(context.Context, logger.Handler, ...libmeshsync.OptionsSetter) error

	// lastOperatorError records the most recent failure to set up the operator for
	// this context — an unreadable kubeconfig, a failed Kubernetes client, or a
	// failed Deploy — so the connection-diagnostics API can surface *why* the
	// operator (and therefore MeshSync/broker) isn't running, not just that it
	// isn't. nil once setup succeeds. Guarded by opErrMu because it is written
	// from the connect goroutine and read from the diagnostics HTTP handler.
	opErrMu           sync.RWMutex
	lastOperatorError error

	// operatorChartError records that no publishable Meshery Operator chart
	// version could be resolved for this context. It is narrower than
	// lastOperatorError, which also carries deploy and client failures: this one
	// answers exactly "may Meshery install the operator right now?", and it is
	// what the install call sites refuse on. Observation is unaffected — meshkit's
	// operator handler reads the deployment config only in Deploy and Undeploy,
	// never in GetStatus or GetVersion — so the handler stays attached and keeps
	// reporting a healthy operator's status and image tag. Guarded by opErrMu.
	operatorChartError error
}

// setOperatorError records (or clears, when err is nil) the latest operator
// setup failure for this context. See lastOperatorError.
func (mch *MesheryControllersHelper) setOperatorError(err error) {
	mch.opErrMu.Lock()
	mch.lastOperatorError = err
	mch.opErrMu.Unlock()
}

// setOperatorErrorIfUnset records err only when no operator failure is already
// recorded for this context.
//
// It exists for the one diagnostic that is strictly less informative than
// anything it could replace: "no operator handler is attached" is the
// *consequence* of an unreadable kubeconfig or a failed Kubernetes client, both
// of which AddCtxControllerHandlers has already recorded by name. Letting the
// consequence overwrite the cause meant tearing down such a connection replaced
// the actionable diagnostic with a generic one.
func (mch *MesheryControllersHelper) setOperatorErrorIfUnset(err error) {
	mch.opErrMu.Lock()
	if mch.lastOperatorError == nil {
		mch.lastOperatorError = err
	}
	mch.opErrMu.Unlock()
}

// GetOperatorError returns the most recent operator setup failure for this
// context, or nil if operator setup last succeeded.
func (mch *MesheryControllersHelper) GetOperatorError() error {
	mch.opErrMu.RLock()
	defer mch.opErrMu.RUnlock()
	return mch.lastOperatorError
}

// setOperatorChartError records (or clears, when err is nil) the failure to
// resolve a publishable operator chart version. See operatorChartError.
func (mch *MesheryControllersHelper) setOperatorChartError(err error) {
	mch.opErrMu.Lock()
	mch.operatorChartError = err
	mch.opErrMu.Unlock()
}

// GetOperatorChartError returns why Meshery may not install the Meshery
// Operator on this context, or nil when a chart version was resolved.
func (mch *MesheryControllersHelper) GetOperatorChartError() error {
	mch.opErrMu.RLock()
	defer mch.opErrMu.RUnlock()
	return mch.operatorChartError
}

func (mch *MesheryControllersHelper) GetControllerHandlersForEachContext() map[MesheryController]controllers.IMesheryController {
	mch.ctrlMu.RLock()
	defer mch.ctrlMu.RUnlock()
	if mch.ctxControllerHandlers == nil {
		return nil
	}
	handlers := make(map[MesheryController]controllers.IMesheryController, len(mch.ctxControllerHandlers))
	for ctrl, handler := range mch.ctxControllerHandlers {
		handlers[ctrl] = handler
	}
	return handlers
}

func (mch *MesheryControllersHelper) GetMeshSyncDataHandlersForEachContext() *MeshsyncDataHandler {
	mch.meshsyncMutex.Lock()
	defer mch.meshsyncMutex.Unlock()
	return mch.ctxMeshsyncDataHandler
}

func (mch *MesheryControllersHelper) GetOperatorsStatusMap() controllers.MesheryControllerStatus {
	mch.ctrlMu.RLock()
	defer mch.ctrlMu.RUnlock()
	return mch.ctxOperatorStatus
}

func (mch *MesheryControllersHelper) setOperatorStatus(status controllers.MesheryControllerStatus) {
	mch.ctrlMu.Lock()
	defer mch.ctrlMu.Unlock()
	mch.ctxOperatorStatus = status
}

func NewMesheryControllersHelper(
	log logger.Handler,
	operatorDepConfig controllers.OperatorDeploymentConfig,
	dbHandler *database.Handler,
	eventBroadcaster *Broadcast,
	provider Provider,
	systemID *core.Uuid,
) *MesheryControllersHelper {
	mch := &MesheryControllersHelper{
		ctxControllerHandlers: make(map[MesheryController]controllers.IMesheryController),
		log:                   log,
		oprDepConfig:          operatorDepConfig,
		ctxOperatorStatus:     controllers.Unknown,
		// The nil check is performed for the ctxMeshsyncDataHandler and if it is nil, then a new dataHandler for the context is assigned.
		// The presence of a handler for a context in a map indicate that the meshsync data for that context is properly being handled.
		// Resetting this value results in again subscribing to the Broker.
		ctxMeshsyncDataHandler: nil,
		dbHandler:              dbHandler,
		chartVersions:          mesheryutils.PublishedChartVersions,
		hostCluster:            defaultHostCluster,
		newBrokerConnection:    nats.New,
		brokerReachable:        brokerAnswers,
		brokerRecheckInterval:  defaultBrokerRecheckInterval,
		brokerStaleAfter:       defaultBrokerStaleAfter,
		meshsyncDeploymentMode: connections.MeshsyncDeploymentModeOperator,
		eventBroadcaster:       eventBroadcaster,
		provider:               provider,
		systemID:               systemID,
	}
	mch.reattachControllerHandlers = func(ctx K8sContext) { mch.AddCtxControllerHandlers(ctx) }
	return mch
}

// reattach re-runs handler attachment for ctx. See reattachControllerHandlers.
func (mch *MesheryControllersHelper) reattach(ctx K8sContext) {
	if mch.reattachControllerHandlers == nil {
		mch.AddCtxControllerHandlers(ctx)
		return
	}
	mch.reattachControllerHandlers(ctx)
}

func (mch *MesheryControllersHelper) SetMeshsyncDeploymentMode(value connections.MeshsyncDeploymentMode) *MesheryControllersHelper {
	mch.meshsyncMutex.Lock()
	defer mch.meshsyncMutex.Unlock()
	if mch.meshsyncDeploymentMode != value {
		mch.stopBrokerStartupRetryLocked()
		if mch.stopBrokerSupervisorLocked() && mch.ctxMeshsyncDataHandler != nil {
			mch.operatorSupervisorInvalidated = true
		}
	}
	mch.meshsyncDeploymentMode = value
	mch.meshsyncDeploymentModeSet = value != ""
	return mch
}

// SetMeshsyncSessionEpoch records the connection lifecycle epoch for the next
// MeshSync handler attachment.
func (mch *MesheryControllersHelper) SetMeshsyncSessionEpoch(epoch uint64) *MesheryControllersHelper {
	mch.meshsyncMutex.Lock()
	defer mch.meshsyncMutex.Unlock()
	if mch.meshsyncSessionEpoch != epoch {
		mch.stopBrokerStartupRetryLocked()
	}
	mch.meshsyncSessionEpoch = epoch
	return mch
}

func (mch *MesheryControllersHelper) GetMeshsyncDeploymentMode() connections.MeshsyncDeploymentMode {
	mch.meshsyncMutex.Lock()
	defer mch.meshsyncMutex.Unlock()
	return mch.meshsyncDeploymentMode
}

// AppliedMeshsyncDeploymentMode returns the mode the controllers were last set up
// in. ok is false before the first setup, when GetMeshsyncDeploymentMode returns
// the initial mode.
func (mch *MesheryControllersHelper) AppliedMeshsyncDeploymentMode() (mode connections.MeshsyncDeploymentMode, ok bool) {
	mch.meshsyncMutex.Lock()
	defer mch.meshsyncMutex.Unlock()
	return mch.meshsyncDeploymentMode, mch.meshsyncDeploymentModeSet
}

// EmbeddedMeshsyncStopped reports whether the controllers were set up in embedded
// mode but no MeshSync run is live, as after a run that exited with an error.
func (mch *MesheryControllersHelper) EmbeddedMeshsyncStopped() bool {
	mch.meshsyncMutex.Lock()
	defer mch.meshsyncMutex.Unlock()
	return mch.meshsyncDeploymentModeSet &&
		mch.meshsyncDeploymentMode == connections.MeshsyncDeploymentModeEmbedded &&
		mch.embeddedRunExitedLocked()
}

// GetBrokerPortForwardAddr returns the local address of the managed broker
// port-forward when one is active (the connection's cluster is not the one
// Meshery runs in), else "". Used to surface how Meshery reaches the broker.
func (mch *MesheryControllersHelper) GetBrokerPortForwardAddr() string {
	if mch.brokerPortForward == nil {
		return ""
	}
	return mch.brokerPortForward.LocalAddr()
}

// SetControllersConfig stashes the resolved controllers configuration for the
// context this helper serves. Chainable, mirroring SetMeshsyncDeploymentMode.
//
// Call it BEFORE AddCtxControllerHandlers: the operator controller handler is
// constructed with the Helm chart version this document resolves to
// (`operator.version`), and the meshkit handler captures that at construction.
// On an already-attached helper, ReconcileOperatorChartVersion is what turns a
// changed version into a redeploy.
func (mch *MesheryControllersHelper) SetControllersConfig(value *controllersconfig.MesheryControllersConfig) *MesheryControllersHelper {
	mch.ctrlMu.Lock()
	defer mch.ctrlMu.Unlock()
	mch.controllersConfig = value
	return mch
}

func (mch *MesheryControllersHelper) getControllersConfig() *controllersconfig.MesheryControllersConfig {
	mch.ctrlMu.RLock()
	defer mch.ctrlMu.RUnlock()
	return mch.controllersConfig
}

// ResolveControllersConfigForConnection resolves the layered controllers
// configuration for a connection's metadata against the server-wide defaults
// persisted in this server's database. It returns the merged
// (explicitly-set) document and the fully-resolved effective document.
//
// An override that cannot be parsed is unknown intent, not absent intent, so
// it is reported as an error instead of being dropped: resolving it as absent
// would widen a filtered run to the Settings defaults on corrupt data (the
// per-connection GET endpoint surfaces the parse error to the user). A non-nil
// error therefore means the configuration could not be resolved, either
// because the override is unreadable or because the defaults store failed, and
// no resolution is returned.
func (mch *MesheryControllersHelper) ResolveControllersConfigForConnection(metadata core.Map) (merged, effective *controllersconfig.MesheryControllersConfig, err error) {
	override, overrideErr := connections.ControllersConfigFromMetadata(metadata)
	if overrideErr != nil {
		return nil, nil, fmt.Errorf("controllers configuration override is unreadable: %w", overrideErr)
	}
	serverDefaults, err := GetControllersConfigDefaults(mch.dbHandler)
	if err != nil {
		return nil, nil, err
	}
	merged, effective = connections.ResolveControllersConfig(override, serverDefaults)
	return merged, effective, nil
}

type brokerStartupResult uint8

const (
	brokerStartupSettled brokerStartupResult = iota
	brokerStartupRetryWait
	brokerStartupKeepExisting
)

// AddMeshsyncDataHandlers ensures a MeshSync data handler is attached for the
// given context, retiring a stale handler when the deployment mode changes or,
// in embedded mode, when the session epoch, run liveness, or input signature
// changes. It returns early without mutating state if ctx carries a cancelled
// lifecycle context, and defers an embedded restart with a single waiter
// goroutine while a previously retired embedded run is still exiting.
func (mch *MesheryControllersHelper) AddMeshsyncDataHandlers(ctx context.Context, k8scontext K8sContext, userID, mesheryInstanceID core.Uuid, provider Provider) *MesheryControllersHelper {
	mch.meshsyncMutex.Lock()
	defer mch.meshsyncMutex.Unlock()
	lifecycle := lifecycleContextFrom(ctx)
	if lifecycle != nil && lifecycle.Err() != nil {
		return mch
	}
	pendingLive := mch.brokerStartupRetry != nil &&
		(mch.brokerStartupRetry.ctx == nil || mch.brokerStartupRetry.ctx.Err() == nil)
	refusedByAttached := false
	if pendingLive {
		mch.ctrlMu.RLock()
		mch.ownershipMu.Lock()
		refusedByAttached = mch.ctxControllerHandlers != nil && !mch.ctxControllerIdentity.matches(k8scontext)
		mch.ownershipMu.Unlock()
		mch.ctrlMu.RUnlock()
	}
	if !refusedByAttached {
		mch.stopForeignBrokerStartupRetryLocked(lifecycle)
		if mch.brokerStartupRetry == nil {
			mch.brokerStartFailureReported = false
		}
	}
	// The HTTP request can finish while the operator is still provisioning
	// the broker. Keep its values and use the connection lifetime to stop.
	detached := context.WithoutCancel(ctx)
	attach := func(contextID string, inputs *brokerStartupInputs) bool {
		retryCtx := k8scontext
		retryCtx.ID = contextID
		return mch.addMeshsyncDataHandlersLocked(detached, retryCtx, userID, mesheryInstanceID, provider, inputs) != brokerStartupSettled
	}
	mch.ownershipMu.Lock()
	mch.inFlightMeshsyncContextID = k8scontext.ID
	mch.ownershipMu.Unlock()
	defer func() {
		mch.ownershipMu.Lock()
		mch.inFlightMeshsyncContextID = ""
		mch.ownershipMu.Unlock()
	}()
	switch mch.addMeshsyncDataHandlersLocked(ctx, k8scontext, userID, mesheryInstanceID, provider, nil) {
	case brokerStartupRetryWait:
		if refusedByAttached {
			mch.stopForeignBrokerStartupRetryLocked(lifecycle)
		}
		mch.startBrokerStartupRetryLocked(lifecycle, attach)
	case brokerStartupKeepExisting:
	default:
		// The synchronous attempt settled the attachment. Cancel the timer
		// before it probes readiness again.
		mch.stopBrokerStartupRetryLocked()
	}
	return mch
}

func (mch *MesheryControllersHelper) liveAttachContext(k8scontext K8sContext) K8sContext {
	mch.ownershipMu.Lock()
	if mch.inFlightMeshsyncContextID != "" {
		k8scontext.ID = mch.inFlightMeshsyncContextID
	}
	mch.ownershipMu.Unlock()
	return k8scontext
}

// addMeshsyncDataHandlersLocked is AddMeshsyncDataHandlers for a caller that
// already holds meshsyncMutex - the broker supervisor, when it rebuilds a
// connection in place. It returns brokerStartupRetryWait when a startup retry
// should keep waiting, brokerStartupKeepExisting when a refused call leaves a
// live retry intact, or brokerStartupSettled otherwise. A startup worker
// supplies its broker reads via inputs.
func (mch *MesheryControllersHelper) addMeshsyncDataHandlersLocked(ctx context.Context, k8scontext K8sContext, userID, mesheryInstanceID core.Uuid, provider Provider, inputs *brokerStartupInputs) brokerStartupResult {
	if lc := lifecycleContextFrom(ctx); lc != nil && lc.Err() != nil {
		return brokerStartupSettled
	}
	mch.ownershipMu.Lock()
	ownsInFlight := mch.inFlightMeshsyncContextID == ""
	if !ownsInFlight {
		k8scontext.ID = mch.inFlightMeshsyncContextID
	} else {
		if mch.ctxMeshsyncDataHandler == nil && mch.ctxMeshsyncDataHandlerContextID != "" {
			k8scontext.ID = mch.ctxMeshsyncDataHandlerContextID
		}
		mch.inFlightMeshsyncContextID = k8scontext.ID
	}
	mch.ownershipMu.Unlock()
	if ownsInFlight {
		defer func() {
			mch.ownershipMu.Lock()
			mch.inFlightMeshsyncContextID = ""
			mch.ownershipMu.Unlock()
		}()
	}
	ctxID := k8scontext.ID
	if mch.ctxMeshsyncDataHandler != nil {
		if mch.shouldRetireMeshsyncDataHandlerLocked(k8scontext, userID) {
			mch.log.Infof(
				"MesheryControllersHelper::addMeshsyncDataHandlersLocked retiring stale MeshSync data handler for contextID = %s (old mode = %s, new mode = %s)",
				ctxID, mch.ctxMeshsyncDataHandlerMode, mch.meshsyncDeploymentMode,
			)
			mch.removeMeshSyncDataHandlerLocked(ctxID, true)
		} else {
			mch.ownershipMu.Lock()
			if mch.inFlightMeshsyncContextID != "" {
				k8scontext.ID = mch.inFlightMeshsyncContextID
			}
			ownerMismatch := mch.ctxMeshsyncDataHandlerContextID != "" && mch.ctxMeshsyncDataHandlerContextID != k8scontext.ID
			mch.ownershipMu.Unlock()
			if ownerMismatch {
				return brokerStartupKeepExisting
			}
		}
	}
	if mch.ctxMeshsyncDataHandler == nil {
		var brokerHandler broker.Handler
		var target *brokerTarget
		var stopFunc func()
		var runDone <-chan struct{}
		var runSig string

		switch mch.meshsyncDeploymentMode {
		case connections.MeshsyncDeploymentModeOperator:
			var outcome brokerStartupResult
			brokerHandler, target, outcome = mch.meshsyncDataHandlersNatsBroker(k8scontext, userID, inputs)
			if outcome != brokerStartupSettled {
				return outcome
			}
		case connections.MeshsyncDeploymentModeEmbedded:
			if mch.pendingRetiredEmbeddedRunDone != nil {
				pendingDone := mch.pendingRetiredEmbeddedRunDone
				select {
				case <-pendingDone:
					mch.clearPendingRetiredEmbeddedRunLocked()
				default:
					mch.log.Warnf(
						"MesheryControllersHelper::addMeshsyncDataHandlersLocked skipping embedded restart for contextID = %s while prior run is still exiting",
						ctxID,
					)
					if lc := lifecycleContextFrom(ctx); lc != nil && lc.Err() != nil {
						return brokerStartupSettled
					}
					mch.ownershipMu.Lock()
					redriveCtx := k8scontext
					if mch.inFlightMeshsyncContextID != "" {
						redriveCtx.ID = mch.inFlightMeshsyncContextID
					}
					mch.pendingRetiredRedrive = &embeddedRedriveArgs{
						ctx:               context.WithoutCancel(ctx),
						k8s:               redriveCtx,
						userID:            userID,
						mesheryInstanceID: mesheryInstanceID,
						provider:          provider,
					}
					mch.ownershipMu.Unlock()
					if !mch.pendingRetiredRedriveActive {
						mch.pendingRetiredRedriveActive = true
						go func(done <-chan struct{}) {
							<-done
							mch.lifecycleMu.Lock()
							defer mch.lifecycleMu.Unlock()
							mch.meshsyncMutex.Lock()
							defer mch.meshsyncMutex.Unlock()
							if mch.pendingRetiredEmbeddedRunDone != done {
								return
							}
							mch.ownershipMu.Lock()
							args := mch.pendingRetiredRedrive
							mch.pendingRetiredRedrive = nil
							shouldAttach := args != nil &&
								mch.ctxMeshsyncDataHandler == nil &&
								mch.meshsyncDeploymentMode == connections.MeshsyncDeploymentModeEmbedded
							if shouldAttach {
								mch.inFlightMeshsyncContextID = args.k8s.ID
							}
							mch.ownershipMu.Unlock()
							mch.clearPendingRetiredEmbeddedRunLocked()
							if shouldAttach {
								defer func() {
									mch.ownershipMu.Lock()
									mch.inFlightMeshsyncContextID = ""
									mch.ownershipMu.Unlock()
								}()
								if lc := lifecycleContextFrom(args.ctx); lc != nil && lc.Err() != nil {
									return
								}
								mch.addMeshsyncDataHandlersLocked(args.ctx, args.k8s, args.userID, args.mesheryInstanceID, args.provider, nil)
							}
						}(pendingDone)
					}
					return brokerStartupSettled
				}
			}
			if lc := lifecycleContextFrom(ctx); lc != nil && lc.Err() != nil {
				return brokerStartupSettled
			}
			brokerHandler = channelBroker.NewChannelBrokerHandler()
			// use a standalone context here context.Background(), as
			// meshsync run must be stopped only when meshsync data handler is deregistered
			// and ctx which is passed from above, could be closed earlier
			stop, done, sig, err := mch.meshsyncDataHandlersStartLibMeshsyncRun(context.Background(), brokerHandler, k8scontext, userID)
			if err != nil {
				mch.log.Error(err)
				mch.emitErrorEvent("Failed to start MeshSync library run", err, map[string]any{
					"k8sContextID":           ctxID,
					"k8sContextName":         k8scontext.Name,
					"connectionID":           k8scontext.ConnectionID,
					"meshsyncDeploymentMode": mch.meshsyncDeploymentMode,
				}, userID)
				return brokerStartupSettled
			}
			stopFunc = stop
			runDone = done
			runSig = sig
		default:
			mch.log.Warnf(
				"MesheryControllersHelper unsupported meshsyncDeploymentMode %s",
				mch.meshsyncDeploymentMode,
			)
			mch.emitWarningEvent("Unsupported MeshSync deployment mode", nil, map[string]any{
				"k8sContextID":           ctxID,
				"k8sContextName":         k8scontext.Name,
				"connectionID":           k8scontext.ConnectionID,
				"meshsyncDeploymentMode": string(mch.meshsyncDeploymentMode),
			}, userID)
			return brokerStartupSettled
		}

		if brokerHandler == nil {
			mch.log.Warnf("MesheryControllersHelper::AddMeshsyncDataHandlers brokerHandler is nil")
			mch.emitWarningEvent("MeshSync data handler broker is nil", nil, map[string]any{
				"k8sContextID":   ctxID,
				"k8sContextName": k8scontext.Name,
				"connectionID":   k8scontext.ConnectionID,
			}, userID)
			return brokerStartupSettled
		}
		if mch.dbHandler == nil {
			mch.log.Warnf("MesheryControllersHelper::AddMeshsyncDataHandlers dbHandler is nil")
			mch.emitWarningEvent("MeshSync data handler database is nil", nil, map[string]any{
				"k8sContextID":   ctxID,
				"k8sContextName": k8scontext.Name,
				"connectionID":   k8scontext.ConnectionID,
			}, userID)
			// Nothing will own this connection, so close it rather than leave it
			// reconnecting in the background forever.
			brokerHandler.CloseConnection()
			if stopFunc != nil {
				stopFunc()
			}
			mch.recordPendingRetiredEmbeddedRunLocked(runDone)
			return brokerStartupSettled
		}
		token, _ := ctx.Value(TokenCtxKey).(string)
		msDataHandler := NewMeshsyncDataHandler(brokerHandler, *mch.dbHandler, mch.log, provider, userID, uuid.FromStringOrNil(k8scontext.ConnectionID), mesheryInstanceID, token, stopFunc)
		// The lifecycle can also end during the broker dial. Stop here so a
		// torn-down session never subscribes or requests a snapshot.
		if lc := lifecycleContextFrom(ctx); lc != nil && lc.Err() != nil {
			msDataHandler.Stop()
			mch.recordPendingRetiredEmbeddedRunLocked(runDone)
			return brokerStartupSettled
		}
		err := msDataHandler.Run()
		if err != nil {
			// The handler is discarded, so stop it: its broker connection
			// reconnects forever otherwise, and every later connect cycle used to
			// leak another one.
			msDataHandler.Stop()
			mch.recordPendingRetiredEmbeddedRunLocked(runDone)
			mch.log.Warn(err)
			mch.log.Info(fmt.Sprintf("Unable to connect MeshSync for Kubernetes context (%s) due to: %s", ctxID, err.Error()))
			if !mch.repeatedBrokerStartFailureLocked() {
				mch.emitErrorEvent("Unable to connect MeshSync", err, map[string]any{
					"k8sContextID":   ctxID,
					"k8sContextName": k8scontext.Name,
					"connectionID":   k8scontext.ConnectionID,
				}, userID)
			}
			// In operator mode nothing watches the broker until a handler is
			// attached, so the startup retry has to try again.
			if target != nil {
				mch.brokerStartFailureReported = true
				return brokerStartupRetryWait
			}
			return brokerStartupSettled
		}
		// The lifecycle can end while the run was starting. Stop the handler
		// instead of attaching it and announcing a connection for a torn-down
		// session.
		if lc := lifecycleContextFrom(ctx); lc != nil && lc.Err() != nil {
			msDataHandler.Stop()
			mch.recordPendingRetiredEmbeddedRunLocked(runDone)
			return brokerStartupSettled
		}
		mch.ctxMeshsyncDataHandler = msDataHandler
		mch.operatorSupervisorInvalidated = false
		mch.ownershipMu.Lock()
		liveCtxID := ctxID
		if mch.inFlightMeshsyncContextID != "" {
			liveCtxID = mch.inFlightMeshsyncContextID
		}
		mch.ctxMeshsyncDataHandlerContextID = liveCtxID
		mch.ownershipMu.Unlock()
		ctxID = liveCtxID
		k8scontext.ID = liveCtxID
		mch.ctxMeshsyncDataHandlerMode = mch.meshsyncDeploymentMode
		mch.ctxMeshsyncDataHandlerEpoch = mch.meshsyncSessionEpoch
		mch.embeddedRunDone = runDone
		mch.embeddedRunSignature = runSig
		mch.log.Info(fmt.Sprintf("MeshSync connected for Kubernetes context (%s)", ctxID))
		if target != nil {
			// Rebuild with the same inputs. Only the context's values are kept:
			// the caller's ctx may be a request that ends long before the broker
			// is recreated.
			detached := context.WithoutCancel(ctx)
			mch.superviseBroker(target, k8scontext, userID, func() {
				mch.addMeshsyncDataHandlersLocked(detached, mch.brokerTargetContext(target), userID, mesheryInstanceID, provider, nil)
			})
		}
	}

	// Emit the success event only when the data path is actually up. With the
	// self-healing broker connection, the handler may be attached but still
	// connecting in the background; in that case meshsyncDataHandlersNatsBroker has
	// already surfaced the "unreachable, retrying" warning + remediation, and a
	// later AddMeshsyncDataHandlers call (once IsConnected) emits the event once.
	mch.emitMeshsyncConnectedEventLocked(mch.liveAttachContext(k8scontext), userID)
	return brokerStartupSettled
}

// emitMeshsyncConnectedEventLocked publishes the "MeshSync connected" event
// for the attached handler, once per handler session. The caller holds
// meshsyncMutex. It emits only when the data path is actually up (see the
// comment at the call site in addMeshsyncDataHandlersLocked). Deduplicate so
// repeated reconcile calls do not spam the same snackbar. CompareAndSwap so
// concurrent AddMeshsyncDataHandlers callers emit once. The broker supervisor
// calls it too, after a rebuild resets the flag, so a replacement handler
// that is already connected announces itself instead of waiting for a later
// reconcile call.
func (mch *MesheryControllersHelper) emitMeshsyncConnectedEventLocked(k8scontext K8sContext, userID core.Uuid) {
	if mch.ctxMeshsyncDataHandler != nil &&
		mch.ctxMeshsyncDataHandler.IsConnected() &&
		mch.meshsyncConnectedEventEmitted.CompareAndSwap(false, true) {
		description := "MeshSync connected"
		if mch.meshsyncDeploymentMode != "" {
			description = fmt.Sprintf("MeshSync connected in %s mode", string(mch.meshsyncDeploymentMode))
		}
		mch.emitEvent(
			description,
			events.Informational,
			map[string]any{
				"k8sContextID":           k8scontext.ID,
				"k8sContextName":         k8scontext.Name,
				"connectionID":           k8scontext.ConnectionID,
				"meshsyncDeploymentMode": string(mch.meshsyncDeploymentMode),
			},
			userID,
		)
	}
}

// BrokerUnreachableLongDescription explains why Meshery cannot reach the broker.
// It is shared by the "broker unreachable" event and the controller-diagnostics
// API so both surface identical wording.
const BrokerUnreachableLongDescription = "Meshery could not obtain a reachable endpoint for the Meshery Broker (NATS) in this cluster, so it cannot receive MeshSync data. This typically happens when the broker is only exposed on a cluster-internal (ClusterIP) address while Meshery runs outside that cluster - on a host, in Docker, or in a different Kubernetes cluster."

// BrokerUnreachableRemediation is surfaced to the user (as an event's
// SuggestedRemediation and via the controller-diagnostics API) when Meshery
// cannot obtain a reachable Meshery Broker (NATS) endpoint. The most common
// cause is Meshery running outside the cluster while the broker is only exposed
// on a cluster-internal (ClusterIP) address — newer operators deploy NATS via
// the upstream Helm chart as ClusterIP-only, so the Broker publishes no external
// endpoint. Each entry renders as its own step in the UI.
var BrokerUnreachableRemediation = []string{
	"Port-forward the broker so Meshery can reach it, e.g.: kubectl port-forward -n meshery svc/meshery-nats 4222:4222",
	"Or expose the broker via a NodePort / LoadBalancer Service so it has an external endpoint.",
	"Or run Meshery inside the same cluster, so it can reach the broker's internal (ClusterIP) address.",
}

// BrokerTokenUnavailableLongDescription explains why Meshery has deferred the
// broker connection: the operator provisions NATS with token auth (secret
// meshery-nats-auth) and Meshery cannot authenticate until that token exists.
// This is normally a brief startup race that resolves on its own once the
// operator finishes provisioning the broker.
const BrokerTokenUnavailableLongDescription = "Meshery could not read the Meshery Broker (NATS) authentication token yet, so it deferred connecting to avoid an authorization failure. The Meshery Operator provisions the broker's auth token (secret meshery-nats-auth) as part of bringing NATS up. Meshery retries while the connection remains active."

// BrokerTokenUnavailableRemediation is surfaced when the broker's auth token is
// not yet available. It self-heals in the common case; the steps below help only
// if the token never appears (a stuck or misconfigured operator).
var BrokerTokenUnavailableRemediation = []string{
	"No action is usually needed — Meshery retries automatically once the operator provisions the broker.",
	"If this persists, check the Meshery Operator is healthy: kubectl get pods -n meshery",
	"Confirm the broker auth secret exists: kubectl get secret meshery-nats-auth -n meshery",
}

// meshsyncDataHandlersNatsBroker opens the operator-mode broker connection for
// k8scontext. Alongside the handler it returns the endpoint and token the
// connection was built from, which the supervisor later compares against the
// cluster to notice a recreated broker. The final result indicates that
// attachment is waiting for the broker to become available.
func (mch *MesheryControllersHelper) meshsyncDataHandlersNatsBroker(
	k8scontext K8sContext,
	userID core.Uuid,
	inputs *brokerStartupInputs,
) (broker.Handler, *brokerTarget, brokerStartupResult) {
	// The broker controller handler is only populated by AddCtxControllerHandlers,
	// which bails early (leaving ctxControllerHandlers empty) when it can't read
	// the kubeconfig or build a Kubernetes client for this context. Guard against a
	// nil handler here so that failure surfaces as an actionable diagnostic instead
	// of a nil-pointer panic when we go to read the broker's endpoint below.
	var brokerController controllers.IMesheryController
	var refused bool
	if inputs == nil {
		brokerController, k8scontext, refused = mch.attachedControllerHandlerForContext(MesheryBroker, k8scontext, true)
	} else {
		k8scontext = mch.liveAttachContext(k8scontext)
		brokerController = inputs.controller
	}
	ctxID := k8scontext.ID
	if brokerController == nil {
		if refused && mch.brokerStartupRetry != nil {
			return nil, nil, brokerStartupKeepExisting
		}
		opErr := mch.GetOperatorError()
		mch.log.Warnf("Meshery Broker controller unavailable for Kubernetes context (%v); operator setup likely failed", ctxID)
		mch.emitWarningEvent("Meshery Broker controller unavailable", opErr, map[string]any{
			"k8sContextID":   ctxID,
			"k8sContextName": k8scontext.Name,
			"connectionID":   k8scontext.ConnectionID,
		}, userID)
		return nil, nil, brokerStartupSettled
	}

	// Meshery outside the connection's cluster can't reach a ClusterIP-only
	// broker directly - whether it runs on a host, in Docker, or in a Pod of a
	// different cluster. Start a self-healing managed port-forward to the NATS pod
	// first - it selects the pod by label, so it does not depend on the broker
	// having published an endpoint yet and can come up (and keep retrying) even
	// when GetPublicEndpoint is still empty right after deploy. Only Meshery
	// running in the connection's own cluster reaches the ClusterIP directly, so
	// this is a no-op there.
	forwardAddr := mch.ensureBrokerPortForward(k8scontext, brokerController)

	var brokerEndpoint string
	var err error
	if inputs == nil {
		brokerEndpoint, err = brokerController.GetPublicEndpoint()
	} else {
		brokerEndpoint, err = inputs.endpoint, inputs.endpointErr
	}
	if brokerEndpoint == "" && forwardAddr == "" {
		// A retry that was already waiting for the token has no handler to
		// take over yet. Keep waiting without emitting a warning every tick.
		if mch.brokerStartupRetry != nil {
			return nil, nil, brokerStartupRetryWait
		}
		// Nothing to connect through: no published endpoint and no managed
		// port-forward to fall back on. Warn once and keep looking, the
		// operator may still publish an endpoint.
		if err != nil {
			mch.log.Warn(err)
		}
		mch.log.Info(
			fmt.Sprintf("Meshery Broker unreachable for Kubernetes context (%v)", ctxID),
		)
		// Surface a single, actionable event. The err (which carries the broker's
		// published internal/external endpoints) is attached via emitWarningEvent,
		// and the LongDescription/SuggestedRemediation keys are rendered by the
		// notification center so the user knows what to do next.
		mch.emitWarningEvent("Meshery Broker unreachable", err, map[string]any{
			"k8sContextID":         ctxID,
			"k8sContextName":       k8scontext.Name,
			"connectionID":         k8scontext.ConnectionID,
			"LongDescription":      BrokerUnreachableLongDescription,
			"SuggestedRemediation": BrokerUnreachableRemediation,
		}, userID)
		return nil, nil, brokerStartupRetryWait
	}
	// The operator (>= 1.0.2) provisions NATS with token auth: without the token
	// the connection is rejected with an authorization violation even when the
	// endpoint is reachable, and the NATS client treats that rejection as terminal
	// (RetryOnFailedConnect only retries unreachability, never auth), so a handler
	// built with the wrong/empty token is permanently poisoned. The token lives in
	// the meshery-nats-auth secret, which the operator may create moments *after*
	// the broker pod becomes selectable by label — so proceeding here as soon as we
	// have a port-forward races that secret and can capture an empty token.
	//
	// Wait for the token before creating the client. An empty token means the
	// broker is not ready to authenticate this connection.
	var brokerToken string
	var terr error
	if inputs == nil {
		brokerToken, terr = brokerAuthToken(brokerController)
	} else {
		brokerToken = inputs.token
	}
	if brokerToken == "" {
		if mch.brokerStartupRetry == nil {
			if terr != nil {
				mch.log.Warn(terr)
			}
			mch.log.Infof("Meshery Broker auth token not available yet for Kubernetes context (%v); retrying broker setup", ctxID)
			mch.emitWarningEvent("Meshery Broker not ready", nil, map[string]any{
				"k8sContextID":         ctxID,
				"k8sContextName":       k8scontext.Name,
				"connectionID":         k8scontext.ConnectionID,
				"LongDescription":      BrokerTokenUnavailableLongDescription,
				"SuggestedRemediation": BrokerTokenUnavailableRemediation,
			}, userID)
		}
		return nil, nil, brokerStartupRetryWait
	}
	if terr != nil {
		mch.log.Warn(terr)
	}

	// Self-healing connection: hand NATS the (managed forward, if any) plus the
	// resolved endpoint and localhost / host.docker.internal on the same port,
	// retry on failed connect, and reconnect forever. NATS connects as soon as any
	// candidate becomes reachable (e.g. once the forward is up) and reconnects if
	// the broker or the tunnel drops — no restart or manual reconnect needed. When
	// no endpoint is published yet, the managed forward alone carries the
	// connection until the broker publishes one.
	var urls []string
	if forwardAddr != "" {
		urls = append(urls, forwardAddr)
	}
	if brokerEndpoint != "" {
		urls = append(urls, brokerConnectURLs(brokerEndpoint)...)
	}
	brokerHandler, err := mch.connectBroker(nats.Options{
		URLS:                 urls,
		ConnectionName:       MesheryServerBrokerConnection,
		Token:                brokerToken,
		ReconnectWait:        2 * time.Second,
		MaxReconnect:         -1, // reconnect indefinitely
		RetryOnFailedConnect: true,
	})
	if err != nil {
		// With RetryOnFailedConnect, nats.New only errors on misconfiguration, not
		// unreachability, so this is rare.
		mch.log.Warn(err)
		mch.log.Info(fmt.Sprintf("MeshSync not configured for Kubernetes context (%v) due to '%v'", ctxID, err.Error()))
		mch.emitWarningEvent("Failed to configure Meshery Broker connection", err, map[string]any{
			"k8sContextID":         ctxID,
			"k8sContextName":       k8scontext.Name,
			"connectionID":         k8scontext.ConnectionID,
			"brokerEndpoint":       brokerEndpoint,
			"LongDescription":      BrokerUnreachableLongDescription,
			"SuggestedRemediation": BrokerUnreachableRemediation,
		}, userID)
		return nil, nil, brokerStartupSettled
	}

	if brokerHandler.IsConnected() {
		mch.log.Info(fmt.Sprintf("Connected to Meshery Broker (%v) for Kubernetes context (%v)", brokerEndpoint, ctxID))
	} else {
		// Not reachable yet. The handler keeps retrying in the background and will
		// connect (and MeshSync data will flow) as soon as the broker becomes
		// reachable — e.g. once a port-forward is up — with no restart. Surface the
		// remediation; the status/diagnostics flip to Connected on their own.
		mch.log.Info(fmt.Sprintf("Meshery Broker not reachable yet for Kubernetes context (%v); retrying in the background", ctxID))
		if !mch.repeatedBrokerStartFailureLocked() {
			mch.emitWarningEvent("Meshery Broker unreachable", nil, map[string]any{
				"k8sContextID":         ctxID,
				"k8sContextName":       k8scontext.Name,
				"connectionID":         k8scontext.ConnectionID,
				"brokerEndpoint":       brokerEndpoint,
				"LongDescription":      BrokerUnreachableLongDescription,
				"SuggestedRemediation": BrokerUnreachableRemediation,
			}, userID)
		}
	}
	return brokerHandler, newBrokerTarget(brokerController, brokerEndpoint, brokerToken), brokerStartupSettled
}

// connectBroker opens a NATS connection through newBrokerConnection.
func (mch *MesheryControllersHelper) connectBroker(opts nats.Options) (broker.Handler, error) {
	if mch.newBrokerConnection == nil {
		return nats.New(opts)
	}
	return mch.newBrokerConnection(opts)
}

// brokerAuthToken reads the NATS token the operator provisioned for the broker
// (secret meshery-nats-auth). "" means not provisioned yet.
func brokerAuthToken(brokerController controllers.IMesheryController) (string, error) {
	tokenProvider, ok := brokerController.(interface{ GetToken() (string, error) })
	if !ok {
		return "", nil
	}
	return tokenProvider.GetToken()
}

// brokerConnectURLs returns the NATS server pool for the resolved broker
// endpoint. It always includes localhost and host.docker.internal on the same
// port so a port-forward that comes up later (or a Docker Desktop host mapping)
// is picked up by NATS's reconnect logic without re-resolving — the client
// simply skips unreachable entries. This is what makes the connection
// self-healing across a coming-and-going port-forward.
func brokerConnectURLs(endpoint string) []string {
	urls := []string{endpoint}
	_, port, err := net.SplitHostPort(endpoint)
	if err != nil || port == "" {
		return urls
	}
	for _, extra := range []string{
		net.JoinHostPort("127.0.0.1", port),
		net.JoinHostPort("host.docker.internal", port),
	} {
		if extra != endpoint {
			urls = append(urls, extra)
		}
	}
	return urls
}

// managedBrokerPortForwardEnabled reports whether Meshery should manage a
// port-forward to the broker. On by default; set
// MESHERY_MANAGED_BROKER_PORTFORWARD=false to disable (e.g. for a deterministic
// "unreachable" state in tests, or when a manual/other path is preferred).
func managedBrokerPortForwardEnabled() bool {
	return !strings.EqualFold(os.Getenv("MESHERY_MANAGED_BROKER_PORTFORWARD"), "false")
}

// TargetsHostCluster reports whether k8sctx reaches the Kubernetes cluster
// Meshery Server itself runs in - the only cluster whose ClusterIP services it
// can reach directly. Running in *a* cluster is not enough: a Meshery Server in
// one cluster routinely manages others. See hostCluster.hosts for how identity
// is decided and why an undecidable case counts as a different cluster.
func (mch *MesheryControllersHelper) TargetsHostCluster(k8sctx K8sContext) bool {
	h := mch.hostCluster
	if h == nil {
		h = defaultHostCluster
	}
	return h.hosts(k8sctx)
}

// ensureBrokerPortForward starts (once) a self-healing managed port-forward to the
// broker's NATS pod unless k8scontext is the cluster Meshery runs in, and returns
// its stable local address (or "" when not applicable). The forwarder is stored
// on the helper and torn down in RemoveMeshSyncDataHandler.
func (mch *MesheryControllersHelper) ensureBrokerPortForward(k8scontext K8sContext, broker controllers.IMesheryController) string {
	if !managedBrokerPortForwardEnabled() || broker == nil || mch.TargetsHostCluster(k8scontext) {
		return ""
	}
	if mch.brokerPortForward != nil {
		return mch.brokerPortForward.LocalAddr()
	}
	provider, ok := broker.(interface {
		GetPortForwarder(logger.Handler) (*mesherykube.PortForwarder, error)
	})
	if !ok {
		return ""
	}
	pf, err := provider.GetPortForwarder(mch.log)
	if err != nil || pf == nil {
		if err != nil {
			mch.log.Warn(err)
		}
		return ""
	}
	pf.Start()
	mch.brokerPortForward = pf
	mch.log.Info(fmt.Sprintf("Started managed broker port-forward at %s", pf.LocalAddr()))
	return pf.LocalAddr()
}

// SetLibMeshsyncRunner overrides the embedded MeshSync runner for tests.
func (mch *MesheryControllersHelper) SetLibMeshsyncRunner(
	runner func(context.Context, logger.Handler, ...libmeshsync.OptionsSetter) error,
) {
	mch.meshsyncMutex.Lock()
	defer mch.meshsyncMutex.Unlock()
	mch.runLibMeshsync = runner
}

func (mch *MesheryControllersHelper) shouldRetireMeshsyncDataHandlerLocked(k8scontext K8sContext, userID core.Uuid) bool {
	if mch.ctxMeshsyncDataHandlerMode != mch.meshsyncDeploymentMode {
		return true
	}
	if mch.meshsyncDeploymentMode != connections.MeshsyncDeploymentModeEmbedded {
		if k8scontext.ID == "" {
			return false
		}
		mch.ctrlMu.RLock()
		mch.ownershipMu.Lock()
		ownerMismatch := mch.ctxMeshsyncDataHandlerContextID != "" && mch.ctxMeshsyncDataHandlerContextID != k8scontext.ID
		admitted := mch.ctxControllerHandlers != nil && !mch.ctxControllerIdentity.isEmpty() && mch.ctxControllerIdentity.matches(k8scontext)
		mch.ownershipMu.Unlock()
		mch.ctrlMu.RUnlock()
		if ownerMismatch {
			return admitted
		}
		return mch.operatorSupervisorInvalidated
	}
	if mch.meshsyncSessionEpoch != mch.ctxMeshsyncDataHandlerEpoch {
		return true
	}
	if mch.embeddedRunExitedLocked() {
		return true
	}
	_, _, sig, err := mch.embeddedRunInputs(k8scontext, userID)
	if err != nil {
		mch.log.Warnf(
			"MesheryControllersHelper::shouldRetireMeshsyncDataHandlerLocked retiring handler for contextID = %s due to input error: %v",
			k8scontext.ID, err,
		)
		return true
	}
	if sig != mch.embeddedRunSignature {
		return true
	}
	return false
}

func embeddedRunChanExited(done <-chan struct{}) bool {
	if done == nil {
		return true
	}
	select {
	case <-done:
		return true
	default:
		return false
	}
}

func (mch *MesheryControllersHelper) embeddedRunExitedLocked() bool {
	return embeddedRunChanExited(mch.embeddedRunDone)
}

func (mch *MesheryControllersHelper) clearPendingRetiredEmbeddedRunLocked() {
	mch.pendingRetiredEmbeddedRunDone = nil
	mch.pendingRetiredRedriveActive = false
	mch.ownershipMu.Lock()
	mch.pendingRetiredRedrive = nil
	mch.ownershipMu.Unlock()
}

func (mch *MesheryControllersHelper) recordPendingRetiredEmbeddedRunLocked(done <-chan struct{}) {
	if !embeddedRunChanExited(done) {
		if mch.pendingRetiredEmbeddedRunDone != done {
			mch.pendingRetiredRedriveActive = false
			mch.ownershipMu.Lock()
			mch.pendingRetiredRedrive = nil
			mch.ownershipMu.Unlock()
		}
		mch.pendingRetiredEmbeddedRunDone = done
	}
}

func (mch *MesheryControllersHelper) embeddedRunInputs(
	k8sContext K8sContext,
	userID core.Uuid,
) ([]byte, *controllersconfig.MesheryControllersConfig, string, error) {
	kubeConfig, err := k8sContext.GenerateKubeConfig()
	if err != nil {
		return nil, nil, "", fmt.Errorf("MesheryControllersHelper::meshsyncDataHandlersStartLibMeshsyncRun error generating kubeconfig from context: %v", err)
	}
	cfg := mch.getControllersConfig()
	var namespaces, resources []string
	if cfg != nil && cfg.Meshsync != nil {
		if len(cfg.Meshsync.OutputNamespaces) > 0 {
			namespaces = cfg.Meshsync.OutputNamespaces
		}
		if len(cfg.Meshsync.OutputResources) > 0 {
			resources = cfg.Meshsync.OutputResources
		}
	}
	sigBytes, err := json.Marshal(struct {
		KubeConfig       string   `json:"kubeConfig"`
		ContextID        string   `json:"contextId"`
		ConnectionID     string   `json:"connectionId"`
		OutputNamespaces []string `json:"outputNamespaces,omitempty"`
		OutputResources  []string `json:"outputResources,omitempty"`
	}{
		KubeConfig:       string(kubeConfig),
		ContextID:        k8sContext.ID,
		ConnectionID:     k8sContext.ConnectionID,
		OutputNamespaces: namespaces,
		OutputResources:  resources,
	})
	if err != nil {
		return nil, nil, "", err
	}
	sum := sha256.Sum256(sigBytes)
	return kubeConfig, cfg, hex.EncodeToString(sum[:]), nil
}

// meshsyncDataHandlersStartLibMeshsyncRun starts the libmeshsync run for the given context.
// returns a stop function, a done channel closed when the run exits, and the input signature.
func (mch *MesheryControllersHelper) meshsyncDataHandlersStartLibMeshsyncRun(
	ctx context.Context,
	brokerHandler broker.Handler,
	k8sContext K8sContext,
	userID core.Uuid,
) (func(), <-chan struct{}, string, error) {
	kubeConfig, cfg, sig, err := mch.embeddedRunInputs(k8sContext, userID)
	if err != nil {
		return nil, nil, "", err
	}

	cancelCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})

	runOptions := []libmeshsync.OptionsSetter{
		libmeshsync.WithOutputMode("broker"),
		libmeshsync.WithBrokerHandler(brokerHandler),
		libmeshsync.WithKubeConfig(kubeConfig),
		libmeshsync.WithContext(cancelCtx),
	}
	// Apply the resolved controllers configuration to the in-process run.
	// Output filters are the embedded-mode knobs libmeshsync exposes today;
	// env-driven knobs (secret redaction, broker content dedup, debug
	// logging) follow the Meshery Server process environment in embedded
	// mode, and the watch-list is read from the MeshSync CR when the target
	// cluster has one. The run restarts whenever the configuration changes.
	if cfg != nil && cfg.Meshsync != nil {
		if len(cfg.Meshsync.OutputNamespaces) > 0 {
			runOptions = append(runOptions, libmeshsync.WithOnlyK8sNamespaces(cfg.Meshsync.OutputNamespaces...))
		}
		if len(cfg.Meshsync.OutputResources) > 0 {
			runOptions = append(runOptions, libmeshsync.WithOnlyK8sResources(cfg.Meshsync.OutputResources))
		}
	}

	run := mch.runLibMeshsync
	if run == nil {
		run = func(_ context.Context, log logger.Handler, opts ...libmeshsync.OptionsSetter) error {
			return libmeshsync.Run(log, opts...)
		}
	}

	mode := mch.meshsyncDeploymentMode
	go func() {
		defer close(done)
		if err := run(
			cancelCtx,
			mch.log,
			runOptions...,
		); err != nil {
			meshsyncErr := fmt.Errorf("MesheryControllersHelper::meshsyncDataHandlersStartLibMeshsyncRun error running meshsync lib: %v", err)
			mch.log.Error(meshsyncErr)
			mch.emitErrorEvent("Error running MeshSync library", meshsyncErr, map[string]any{
				"k8sContextID":           k8sContext.ID,
				"k8sContextName":         k8sContext.Name,
				"connectionID":           k8sContext.ConnectionID,
				"meshsyncDeploymentMode": mode,
			}, userID)
		}
	}()

	stopFunc := func() {
		cancel()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	}

	return stopFunc, done, sig, nil
}

func (mch *MesheryControllersHelper) RemoveMeshSyncDataHandler(ctx context.Context, contextID string) {
	mch.meshsyncMutex.Lock()
	defer mch.meshsyncMutex.Unlock()
	mch.ownershipMu.Lock()
	handlerCtxID := mch.ctxMeshsyncDataHandlerContextID
	var redriveCtxID string
	if mch.pendingRetiredRedrive != nil {
		redriveCtxID = mch.pendingRetiredRedrive.k8s.ID
	}
	var retryCtxID string
	var retryCtx context.Context
	if mch.brokerStartupRetry != nil {
		retryCtxID = mch.brokerStartupRetry.contextID
		retryCtx = mch.brokerStartupRetry.ctx
	}
	handlerMismatch := contextID != "" &&
		mch.ctxMeshsyncDataHandler != nil &&
		handlerCtxID != "" &&
		handlerCtxID != contextID
	redriveMismatch := contextID != "" &&
		mch.pendingRetiredRedrive != nil &&
		redriveCtxID != "" &&
		redriveCtxID != contextID
	if !redriveMismatch {
		mch.pendingRetiredRedrive = nil
	}
	mch.ownershipMu.Unlock()
	retryMismatch := contextID != "" &&
		retryCtxID != "" &&
		retryCtxID != contextID &&
		(retryCtx == nil || retryCtx.Err() == nil)

	if redriveMismatch {
		if mch.log != nil {
			mch.log.Warnf("MesheryControllersHelper::RemoveMeshSyncDataHandler skipping pending retired redrive clear for contextID = %s; belongs to contextID = %s",
				contextID, redriveCtxID)
		}
	}
	if retryMismatch {
		if mch.log != nil {
			mch.log.Warnf("MesheryControllersHelper::RemoveMeshSyncDataHandler skipping broker startup retry cancel for contextID = %s; pending retry belongs to contextID = %s",
				contextID, retryCtxID)
		}
	}

	if handlerMismatch {
		if mch.log != nil {
			mch.log.Warnf("MesheryControllersHelper::RemoveMeshSyncDataHandler skipping handler removal for contextID = %s; attached handler belongs to contextID = %s",
				contextID, handlerCtxID)
		}
		return
	}
	if (redriveMismatch || retryMismatch) && mch.ctxMeshsyncDataHandler == nil {
		// Keep brokerStartupRetry/brokerPortForward untouched when a delayed
		// cleanup targets an older context than the queued redrive or retry.
		return
	}
	mch.removeMeshSyncDataHandlerLocked(contextID, !retryMismatch)
}

func (mch *MesheryControllersHelper) removeMeshSyncDataHandlerLocked(contextID string, stopRetry bool) {
	if stopRetry {
		mch.stopBrokerStartupRetryLocked()
	}
	mch.stopBrokerSupervisorLocked()
	// A rebuild may be waiting for its replacement to connect while its old
	// handler is still alive: cancel the wait and stop the old handler here,
	// so it cannot persist updates after removal returns. The wait itself
	// ends at once on the cancelled channel, and the replacement is stopped
	// below as the attached handler.
	if mch.brokerRebuildCancel != nil {
		close(mch.brokerRebuildCancel)
		mch.brokerRebuildCancel = nil
	}
	if mch.brokerRebuildStale != nil {
		mch.brokerRebuildStale.Stop()
		mch.brokerRebuildStale = nil
	}
	if mch.ctxMeshsyncDataHandler != nil {
		mch.log.Infof("MesheryControllersHelper::RemoveMeshSyncDataHandler for contextID = %s", contextID)
		mch.ctxMeshsyncDataHandler.Stop()
		mch.recordPendingRetiredEmbeddedRunLocked(mch.embeddedRunDone)
		mch.ctxMeshsyncDataHandler = nil
		mch.operatorSupervisorInvalidated = false
		mch.ownershipMu.Lock()
		mch.ctxMeshsyncDataHandlerContextID = ""
		mch.ownershipMu.Unlock()
		mch.ctxMeshsyncDataHandlerMode = ""
		mch.ctxMeshsyncDataHandlerEpoch = 0
		mch.embeddedRunDone = nil
		mch.embeddedRunSignature = ""
	}
	// Allow a fresh "MeshSync connected" event when a new handler is attached.
	mch.meshsyncConnectedEventEmitted.Store(false)
	// Tear down the managed broker port-forward alongside the data handler.
	if mch.brokerPortForward != nil {
		mch.brokerPortForward.Stop()
		mch.brokerPortForward = nil
	}
}

func (mch *MesheryControllersHelper) ResyncMeshsync(ctx context.Context) error {
	mch.meshsyncMutex.Lock()
	defer mch.meshsyncMutex.Unlock()

	if mch.ctxMeshsyncDataHandler != nil {
		return mch.ctxMeshsyncDataHandler.Resync()
	}
	return fmt.Errorf("MeshSync data handler is not initialized")
}

// FlushAndResyncMeshsync serializes a cache flush with MeshSync handler
// teardown and replacement. It only flushes while a connected handler is
// available to request repopulation.
func (mch *MesheryControllersHelper) FlushAndResyncMeshsync(flush func() error) (flushErr error, resyncErr error) {
	mch.meshsyncMutex.Lock()
	defer mch.meshsyncMutex.Unlock()

	if mch.ctxMeshsyncDataHandler == nil {
		return nil, fmt.Errorf("MeshSync data handler is not initialized")
	}
	if !mch.ctxMeshsyncDataHandler.IsConnected() {
		return nil, fmt.Errorf("MeshSync broker is not connected")
	}
	if flush == nil {
		return fmt.Errorf("MeshSync cache flush callback is nil"), nil
	}
	defer lockDatabaseHandler(&mch.ctxMeshsyncDataHandler.dbHandler)()

	if err := mch.ctxMeshsyncDataHandler.Resync(); err != nil {
		return nil, err
	}
	if err := flush(); err != nil {
		return err, nil
	}

	return nil, nil
}

// AddCtxControllerHandlers attaches a MesheryController for each context if
// 1. the config is valid
// 2. if it is not already attached
func (mch *MesheryControllersHelper) AddCtxControllerHandlers(ctx K8sContext) *MesheryControllersHelper {
	// go func(mch *MesheryControllersHelper) {

	// resetting this value as a specific controller handler instance does not have any significance opposed to
	// a MeshsyncDataHandler instance where it signifies whether or not a listener is attached

	// Fresh setup attempt: clear any error from a previous attempt. It is re-set
	// below (and in DeployUndeployedOperators) if this attempt fails, so the
	// diagnostics API always reflects the latest operator setup outcome.
	//
	// operatorChartError is deliberately NOT cleared here. It is the refusal that
	// keeps an unresolved chart version away from Helm, and the two paths below
	// return without reaching resolution while leaving a same-cluster previously
	// attached operator handler - which still carries that unresolved version -
	// in place (foreign-cluster handlers are cleared via
	// clearForeignControllerHandlers). Clearing it up here therefore produced the
	// one state the install guard cannot see: a stale handler with no refusal
	// against it. It is cleared on the success path instead, so it lifts only
	// when a resolution actually succeeded.
	mch.setOperatorError(nil)
	mch.ownershipMu.Lock()
	mch.inFlightControllerContextID = ctx.ID
	mch.ownershipMu.Unlock()
	defer func() {
		mch.ownershipMu.Lock()
		mch.inFlightControllerContextID = ""
		mch.ownershipMu.Unlock()
	}()

	cfg, err := ctx.GenerateKubeConfig()
	if err != nil {
		mch.clearForeignControllerHandlers(ctx)
		ctx.ID = mch.liveInFlightControllerContextID(ctx.ID)
		mch.setOperatorError(err)
		mch.log.Error(err)
		mch.emitErrorEvent("Failed to generate kubeconfig", err, map[string]any{
			"k8sContextID":   ctx.ID,
			"k8sContextName": ctx.Name,
			"connectionID":   ctx.ConnectionID,
		}, uuid.Nil)
		return mch
	}

	client, err := mesherykube.New(cfg)
	// means that the config is invalid
	if err != nil {
		mch.clearForeignControllerHandlers(ctx)
		ctx.ID = mch.liveInFlightControllerContextID(ctx.ID)
		mch.setOperatorError(err)
		mch.log.Error(err)
		mch.emitErrorEvent("Failed to create Kubernetes client", err, map[string]any{
			"k8sContextID":   ctx.ID,
			"k8sContextName": ctx.Name,
			"connectionID":   ctx.ConnectionID,
		}, uuid.Nil)
		return mch
	}

	// Broker and MeshSync handlers only observe what is already in the cluster,
	// so they need no chart version and are always attached.
	ctxHandlers := map[MesheryController]controllers.IMesheryController{
		MesheryBroker: controllers.NewMesheryBrokerHandler(client),
		Meshsync:      controllers.NewMeshsyncHandler(client),
	}

	// The operator handler is different: it captures its chart version at
	// construction and installs from it. Pin that version first - attaching a
	// handler carrying a version the repository does not publish only defers the
	// failure to the Helm install, where it surfaces as an opaque
	// chart-not-found error rather than as this connection's operator error.
	depConfig, substitution, err := mch.pinnedOperatorDeploymentConfig()
	if err != nil {
		// A chart version is what it takes to *install* the operator, not to
		// *observe* one: meshkit's handler consults the deployment config in
		// Deploy and Undeploy only, so GetStatus and GetVersion work without it.
		// The handler is therefore attached with the unresolved config and
		// installation alone is withheld, recorded on operatorChartError for the
		// install call sites to refuse on. Withholding the handler instead cost
		// the operator card its status and image tag - the very value the
		// troubleshooting guide tells users to read - on a cluster whose operator
		// was installed and healthy all along.
		mch.setOperatorChartError(err)
		mch.setOperatorError(err)
		mch.log.Error(err)
		ctx.ID = mch.liveInFlightControllerContextID(ctx.ID)
		mch.emitErrorEvent("Failed to resolve the Meshery Operator chart version", err, map[string]any{
			"k8sContextID":                  ctx.ID,
			"k8sContextName":                ctx.Name,
			"connectionID":                  ctx.ConnectionID,
			"requestedOperatorChartVersion": mch.operatorDeploymentConfig().MesheryReleaseVersion,
		}, uuid.Nil)
		ctxHandlers[MesheryOperator] = controllers.NewMesheryOperatorHandler(client, mch.operatorDeploymentConfig())
		mch.ctrlMu.Lock()
		mch.ownershipMu.Lock()
		if mch.inFlightControllerContextID != "" {
			ctx.ID = mch.inFlightControllerContextID
		}
		matches := mch.ctxControllerIdentity.matches(ctx)
		mch.ctxControllerIdentity = newControllerHandlerIdentity(ctx)
		mch.ownershipMu.Unlock()
		if mch.ctxControllerHandlers != nil && !matches {
			mch.ctxOperatorStatus = controllers.Unknown
		}
		mch.ctxControllerHandlers = ctxHandlers
		// The attached handler carries no installable version, so the next
		// reconcile must not mistake a stale value for "already at the desired
		// version".
		mch.attachedOperatorChartVersion = ""
		mch.ctrlMu.Unlock()
		return mch
	}
	if substitution != "" {
		mch.log.Warn(ErrOperatorChartSubstituted(substitution))
		ctx.ID = mch.liveInFlightControllerContextID(ctx.ID)
		mch.emitWarningEvent("Meshery Operator chart version adjusted", ErrOperatorChartSubstituted(substitution), map[string]any{
			"k8sContextID":         ctx.ID,
			"k8sContextName":       ctx.Name,
			"connectionID":         ctx.ConnectionID,
			"operatorChartVersion": depConfig.MesheryReleaseVersion,
		}, uuid.Nil)
	}

	ctxHandlers[MesheryOperator] = controllers.NewMesheryOperatorHandler(client, depConfig)
	mch.ctrlMu.Lock()
	mch.ownershipMu.Lock()
	if mch.inFlightControllerContextID != "" {
		ctx.ID = mch.inFlightControllerContextID
	}
	matches := mch.ctxControllerIdentity.matches(ctx)
	mch.ctxControllerIdentity = newControllerHandlerIdentity(ctx)
	mch.ownershipMu.Unlock()
	if mch.ctxControllerHandlers != nil && !matches {
		mch.ctxOperatorStatus = controllers.Unknown
	}
	mch.ctxControllerHandlers = ctxHandlers
	mch.attachedOperatorChartVersion = depConfig.MesheryReleaseVersion
	mch.ctrlMu.Unlock()
	mch.setOperatorChartError(nil)

	// }(mch)
	return mch
}

// operatorDeploymentConfig resolves the Meshery Operator deployment
// configuration to attach a controller handler with: the server-wide
// configuration assembled once at boot (NewOperatorDeploymentConfig), with the
// Helm chart version replaced by this connection's resolved `operator.version`
// when a layer sets one.
//
// The chart version this returns is the one that was *asked for*; it is not yet
// known to exist. pinnedOperatorDeploymentConfig is what turns it into a
// version the chart repository actually publishes, and every path that reaches
// a cluster goes through that instead.
//
// Leaving `operator.version` unset at every layer yields the boot-time chart
// version verbatim. The operator handler captures this configuration at
// construction, so the resolved controllers configuration must be stashed
// (SetControllersConfig) before AddCtxControllerHandlers runs - see
// ReconcileOperatorChartVersion for the path that re-attaches when the version
// changes on a live connection.
func (mch *MesheryControllersHelper) operatorDeploymentConfig() controllers.OperatorDeploymentConfig {
	depConfig := mch.oprDepConfig
	if version := connections.OperatorChartVersionFromControllersConfig(mch.getControllersConfig()); version != "" {
		depConfig.MesheryReleaseVersion = version
	}
	return depConfig
}

// pinnedOperatorDeploymentConfig is operatorDeploymentConfig with the chart
// version pinned to one the chart repository actually publishes.
//
// This is the only deployment config that may reach Helm. The version
// operatorDeploymentConfig returns is either an explicit `operator.version` or
// the Meshery Server release stamped in at boot, and neither is guaranteed to
// name a published chart: chart publishing trails server releases, so a current
// server routinely asks for a chart that does not exist yet, and a server old
// enough to predate MinimumOperatorChartVersion asks for one that exists but
// cannot run. ResolveOperatorChartVersion settles both, failing loudly when the
// version was explicitly requested and substituting - with a reason - when it
// was merely derived.
//
// The returned reason is empty unless a substitution happened; callers log it
// and emit it so no correction is silent.
func (mch *MesheryControllersHelper) pinnedOperatorDeploymentConfig() (depConfig controllers.OperatorDeploymentConfig, reason string, err error) {
	depConfig = mch.oprDepConfig
	source := OperatorChartVersionDerived
	if version := connections.OperatorChartVersionFromControllersConfig(mch.getControllersConfig()); version != "" {
		depConfig.MesheryReleaseVersion = version
		source = OperatorChartVersionRequested
	}

	lister := mch.chartVersions
	if lister == nil {
		lister = mesheryutils.PublishedChartVersions
	}
	published, err := lister(depConfig.HelmChartRepo, OperatorChartName)
	if err != nil {
		return depConfig, "", err
	}

	version, reason, err := ResolveOperatorChartVersion(depConfig.HelmChartRepo, published, depConfig.MesheryReleaseVersion, source)
	if err != nil {
		return depConfig, "", err
	}
	depConfig.MesheryReleaseVersion = version
	return depConfig, reason, nil
}

func (mch *MesheryControllersHelper) getAttachedOperatorChartVersion() string {
	mch.ctrlMu.RLock()
	defer mch.ctrlMu.RUnlock()
	return mch.attachedOperatorChartVersion
}

func (mch *MesheryControllersHelper) setAttachedOperatorChartVersion(version string) {
	mch.ctrlMu.Lock()
	defer mch.ctrlMu.Unlock()
	mch.attachedOperatorChartVersion = version
}

// ReconcileOperatorChartVersion brings the operator running on this connection's
// cluster into line with the chart version its resolved controllers
// configuration asks for.
//
// The operator handler captures its chart version at construction, so a changed
// `operator.version` means re-attaching the handlers and re-running the Helm
// release. That release is applied with UpgradeIfInstalled, so an operator
// already present is upgraded in place rather than reinstalled.
//
// It reports the chart version now in force and whether a redeploy was
// performed. It no-ops - reporting redeployed=false - when:
//   - the connection is not in operator deployment mode (nothing is installed
//     into the cluster at all, so the field is inert and the UI says so),
//   - the operator is disabled server-wide or was explicitly undeployed for
//     this connection, or
//   - the resolved chart version already matches the attached handler's.
func (mch *MesheryControllersHelper) ReconcileOperatorChartVersion(k8sctx K8sContext, ot *OperatorTracker) (chartVersion string, redeployed bool, err error) {
	mch.lifecycleMu.Lock()
	defer mch.lifecycleMu.Unlock()

	requested := mch.operatorDeploymentConfig().MesheryReleaseVersion
	if mch.GetMeshsyncDeploymentMode() != connections.MeshsyncDeploymentModeOperator {
		return requested, false, nil
	}
	if ot == nil || ot.DisableOperator || ot.IsUndeployed(k8sctx.ConnectionID) {
		return requested, false, nil
	}

	// Compare pinned against pinned. attachedOperatorChartVersion records what
	// the handler was built with, which is always a published version, so
	// comparing the raw request against it would redeploy on every call
	// whenever the request is being substituted (an unpublished server release
	// or a below-floor one) - an endless upgrade loop against the cluster.
	pinned, _, err := mch.pinnedOperatorDeploymentConfig()
	if err != nil {
		mch.setOperatorError(err)
		return requested, false, ErrReconcileOperatorChartVersion(err)
	}
	desired := pinned.MesheryReleaseVersion
	if desired == mch.getAttachedOperatorChartVersion() {
		return desired, false, nil
	}
	// Any substitution is logged and emitted by AddCtxControllerHandlers below,
	// which resolves against the same catalogue; reporting it here too would
	// duplicate every warning.

	// Re-attaching records the desired version as attached, which the guard
	// above then treats as "already reconciled". If anything below fails, that
	// leaves a failed upgrade permanently ineligible for retry - the next call
	// would short-circuit and never try again. Restore the previous value on
	// every failure path so a transient Helm error is retried rather than
	// silently becoming the resting state.
	//
	// Restoring is conditional on AddCtxControllerHandlers having left an
	// attached version behind: when it could not resolve an installable one it
	// cleared the value *for the same reason*, and putting the stale one back
	// would withhold operator lifecycle until the connection is rebuilt.
	previousChartVersion := mch.getAttachedOperatorChartVersion()
	mch.reattach(k8sctx)
	k8sctx = mch.adoptPublishedControllerContextID(k8sctx)
	if setupErr := mch.GetOperatorError(); setupErr != nil {
		if mch.getAttachedOperatorChartVersion() != "" {
			mch.setAttachedOperatorChartVersion(previousChartVersion)
		}
		return desired, false, ErrReconcileOperatorChartVersion(setupErr)
	}
	// Through the same guard as every other install, rather than reading the
	// handler out of the map directly. Reaching Deploy here was gated only by
	// GetOperatorError being nil after the re-attach above, which holds solely
	// because AddCtxControllerHandlers writes both errors together - a coupling
	// nothing enforces, and one that five other setOperatorError writers could
	// break into an unresolved version reaching Helm.
	operatorHandler, _, targetErr := mch.operatorInstallTargetFor(k8sctx)
	if targetErr != nil {
		if mch.getAttachedOperatorChartVersion() != "" {
			mch.setAttachedOperatorChartVersion(previousChartVersion)
		}
		return desired, false, ErrReconcileOperatorChartVersion(targetErr)
	}
	// Deploy(false) is a no-op against an operator this handler undeployed and a
	// Helm upgrade against one that is installed, so an operator the user turned
	// off is not resurrected by a chart-version change. It is serialized with
	// every other Helm action against this cluster.
	var deployErr error
	ot.withOperatorClusterLock(k8sctx, func() { deployErr = operatorHandler.Deploy(false) })
	if deployErr != nil {
		mch.setAttachedOperatorChartVersion(previousChartVersion)
		mch.setOperatorError(deployErr)
		return desired, false, ErrReconcileOperatorChartVersion(deployErr)
	}
	return desired, true, nil
}

func (mch *MesheryControllersHelper) liveInFlightControllerContextID(fallback string) string {
	mch.ownershipMu.Lock()
	defer mch.ownershipMu.Unlock()
	if mch.inFlightControllerContextID != "" {
		return mch.inFlightControllerContextID
	}
	return fallback
}

func (mch *MesheryControllersHelper) adoptPublishedControllerContextID(k8sctx K8sContext) K8sContext {
	mch.ctrlMu.RLock()
	mch.ownershipMu.Lock()
	if mch.ctxControllerHandlers != nil &&
		mch.ctxControllerIdentity.contextID != "" &&
		mch.ctxControllerIdentity.server == k8sctx.Server &&
		((mch.ctxControllerIdentity.serverID == nil && (k8sctx.KubernetesServerID == nil || *k8sctx.KubernetesServerID == uuid.Nil)) ||
			(mch.ctxControllerIdentity.serverID != nil && k8sctx.KubernetesServerID != nil && *mch.ctxControllerIdentity.serverID == *k8sctx.KubernetesServerID)) {
		k8sctx.ID = mch.ctxControllerIdentity.contextID
	}
	mch.ownershipMu.Unlock()
	mch.ctrlMu.RUnlock()
	return k8sctx
}

func (mch *MesheryControllersHelper) clearForeignControllerHandlers(ctx K8sContext) {
	mch.ctrlMu.Lock()
	defer mch.ctrlMu.Unlock()
	if mch.ctxControllerHandlers != nil {
		mch.ownershipMu.Lock()
		if mch.inFlightControllerContextID != "" {
			ctx.ID = mch.inFlightControllerContextID
		}
		matches := mch.ctxControllerIdentity.matches(ctx)
		if !matches {
			mch.ctxControllerIdentity = controllerHandlerIdentity{}
		}
		mch.ownershipMu.Unlock()
		if !matches {
			mch.ctxControllerHandlers = nil
			mch.attachedOperatorChartVersion = ""
			mch.ctxOperatorStatus = controllers.Unknown
		}
	}
}

func (mch *MesheryControllersHelper) RemoveCtxControllerHandler(ctx context.Context, contextID string) {
	mch.ctrlMu.Lock()
	defer mch.ctrlMu.Unlock()
	mch.ownershipMu.Lock()
	ownerID := mch.ctxControllerIdentity.contextID
	mismatch := contextID != "" && ownerID != "" && ownerID != contextID
	if !mismatch {
		mch.ctxControllerIdentity = controllerHandlerIdentity{}
	}
	mch.ownershipMu.Unlock()
	if mismatch {
		if mch.log != nil {
			mch.log.Warnf("MesheryControllersHelper::RemoveCtxControllerHandler skipping removal for contextID = %s; attached handlers belong to contextID = %s",
				contextID, ownerID)
		}
		return
	}
	mch.ctxControllerHandlers = nil
	mch.attachedOperatorChartVersion = ""
	mch.ctxOperatorStatus = controllers.Unknown
}

// RebindContextID transfers ownership of retained handlers, any pending
// retired embedded redrive, the supervised brokerTarget, any in-flight
// controller attach context ID, any in-flight MeshSync attach context ID, and
// any pending brokerStartupRetry context ID from prevID to nextID after a
// validated same-cluster credential refresh changes the credential-derived
// context ID.
func (mch *MesheryControllersHelper) RebindContextID(prevID, nextID string) {
	if prevID == "" || nextID == "" || prevID == nextID {
		return
	}
	mch.ownershipMu.Lock()
	defer mch.ownershipMu.Unlock()
	if mch.inFlightControllerContextID == prevID {
		mch.inFlightControllerContextID = nextID
	}
	if mch.inFlightMeshsyncContextID == prevID {
		mch.inFlightMeshsyncContextID = nextID
	}
	if mch.brokerStartupRetry != nil && mch.brokerStartupRetry.contextID == prevID {
		mch.brokerStartupRetry.contextID = nextID
	}
	if mch.ctxMeshsyncDataHandlerContextID == prevID {
		mch.ctxMeshsyncDataHandlerContextID = nextID
	}
	if mch.pendingRetiredRedrive != nil && mch.pendingRetiredRedrive.k8s.ID == prevID {
		mch.pendingRetiredRedrive.k8s.ID = nextID
	}
	if mch.brokerTarget != nil && mch.brokerTarget.k8scontext.ID == prevID {
		mch.brokerTarget.k8scontext.ID = nextID
	}
	if mch.ctxControllerIdentity.contextID == prevID {
		mch.ctxControllerIdentity.contextID = nextID
	}
}

// UpdateOperatorsStatusMap records the Meshery Operator status for k8sctx's
// connection. It should be called after AddCtxControllerHandlers.
//
// An operator the user explicitly removed for this connection is reported as
// Undeployed rather than read from the handler: the handler sees no release on
// the cluster and reports NotDeployed, which DeployUndeployedOperators would
// take as a reason to install it again.
func (mch *MesheryControllersHelper) UpdateOperatorsStatusMap(ot *OperatorTracker, k8sctx K8sContext) *MesheryControllersHelper {
	// go func(mch *MesheryControllersHelper) {
	if mch.GetMeshsyncDeploymentMode() != connections.MeshsyncDeploymentModeOperator {
		return mch
	}

	if ot == nil {
		return mch
	}

	if ot.IsUndeployed(k8sctx.ConnectionID) {
		mch.setOperatorStatus(controllers.Undeployed)
	} else if operatorHandler := mch.attachedControllerHandlerFor(MesheryOperator, k8sctx); operatorHandler != nil {
		status := operatorHandler.GetStatus()
		mch.ctrlMu.Lock()
		mch.ownershipMu.Lock()
		matches := mch.ctxControllerIdentity.matches(k8sctx)
		mch.ownershipMu.Unlock()
		if mch.ctxControllerHandlers != nil && mch.ctxControllerHandlers[MesheryOperator] == operatorHandler && matches {
			mch.ctxOperatorStatus = status
		}
		mch.ctrlMu.Unlock()
	} else {
		mch.ctrlMu.Lock()
		if mch.ctxControllerHandlers == nil {
			mch.ctxOperatorStatus = controllers.Unknown
		}
		mch.ctrlMu.Unlock()
	}

	// }(mch)
	return mch
}

// OperatorTracker is the server-wide record of Meshery Operator lifecycle. One
// instance is shared by every connection's state machine, which is what lets it
// hold the cluster-scoped state (see operator_cluster_lifecycle.go): the
// per-cluster Helm lock and the set of connections using each cluster's
// operator.
type OperatorTracker struct {
	// mx guards ctxIDtoDeploymentStatus and every operatorCluster's consumers.
	// It is written from GraphQL resolver goroutines and read from connection
	// FSM goroutines, so no access may bypass it.
	mx sync.Mutex
	// ctxIDtoDeploymentStatus records whether the user explicitly removed the
	// operator for a connection. Despite its name it is keyed by the
	// K8sContext's ConnectionID, not its ID: the connection ID is what the
	// connection's state machine is tracked under, so it is the same value when
	// the removal is recorded and at every later attach, whereas a context ID
	// is a hash over the context's credentials and name.
	ctxIDtoDeploymentStatus map[string]bool
	clustersByKey           map[string]*operatorCluster
	// departed holds, per consumer, cluster keys a successful context refresh
	// moved it away from. claimOperator skips them, so a claim built from a
	// snapshot taken before the refresh cannot re-add the previous cluster.
	// Guarded by mx.
	departed        map[string]map[string]struct{}
	DisableOperator bool
}

func NewOperatorTracker(disabled bool) *OperatorTracker {
	return &OperatorTracker{
		ctxIDtoDeploymentStatus: make(map[string]bool),
		clustersByKey:           make(map[string]*operatorCluster),
		DisableOperator:         disabled,
	}
}

// Undeployed records whether the user explicitly removed the operator for a
// connection.
func (ot *OperatorTracker) Undeployed(connectionID string, undeployed bool) {
	if ot.DisableOperator { //no-op when operator is disabled
		return
	}
	ot.mx.Lock()
	defer ot.mx.Unlock()
	if ot.ctxIDtoDeploymentStatus == nil {
		ot.ctxIDtoDeploymentStatus = make(map[string]bool)
	}
	ot.ctxIDtoDeploymentStatus[connectionID] = undeployed
}

// IsUndeployed reports whether the user explicitly removed the operator for a
// connection.
func (ot *OperatorTracker) IsUndeployed(connectionID string) bool {
	if ot.DisableOperator { //Return true everytime so that operators stay in undeployed state across all contexts
		return true
	}
	ot.mx.Lock()
	defer ot.mx.Unlock()
	return ot.ctxIDtoDeploymentStatus[connectionID]
}

// attachedOperatorHandler returns the Meshery Operator controller handler for
// this context, or nil when none is attached.
//
// A nil handler is never a no-op a caller may pass over in silence: it means
// AddCtxControllerHandlers could not read the kubeconfig or build a Kubernetes
// client, so nothing was done to the cluster.
func (mch *MesheryControllersHelper) attachedControllerHandler(ctrl MesheryController) controllers.IMesheryController {
	mch.ctrlMu.RLock()
	defer mch.ctrlMu.RUnlock()
	if mch.ctxControllerHandlers == nil {
		return nil
	}
	return mch.ctxControllerHandlers[ctrl]
}

func (mch *MesheryControllersHelper) attachedOperatorHandler() controllers.IMesheryController {
	return mch.attachedControllerHandler(MesheryOperator)
}

func (mch *MesheryControllersHelper) attachedControllerHandlerFor(ctrl MesheryController, k8sctx K8sContext) controllers.IMesheryController {
	handler, _, _ := mch.attachedControllerHandlerForContext(ctrl, k8sctx, false)
	return handler
}

func (mch *MesheryControllersHelper) attachedControllerHandlerForContext(ctrl MesheryController, k8sctx K8sContext, useInFlight bool) (controllers.IMesheryController, K8sContext, bool) {
	mch.ctrlMu.RLock()
	defer mch.ctrlMu.RUnlock()
	mch.ownershipMu.Lock()
	if useInFlight && mch.inFlightMeshsyncContextID != "" {
		k8sctx.ID = mch.inFlightMeshsyncContextID
	}
	if mch.ctxControllerHandlers == nil {
		mch.ownershipMu.Unlock()
		return nil, k8sctx, false
	}
	matches := mch.ctxControllerIdentity.matches(k8sctx)
	ownerID := mch.ctxControllerIdentity.contextID
	ownerServer := mch.ctxControllerIdentity.server
	mch.ownershipMu.Unlock()
	if !matches {
		if mch.log != nil {
			mch.log.Warnf("MesheryControllersHelper: refusing to use controller handler (%d) for contextID=%s server=%s (attached to contextID=%s server=%s)",
				ctrl, k8sctx.ID, k8sctx.Server, ownerID, ownerServer)
		}
		return nil, k8sctx, true
	}
	return mch.ctxControllerHandlers[ctrl], k8sctx, false
}

// operatorInstallTarget delegates to operatorInstallTargetFor using only a
// context ID.
//
// operatorInstallTargetFor is the single guard every install path goes through
// and returns the handler to install the Meshery Operator through, or a
// structured error naming why installation may not proceed. attached reports
// whether a matching handler was present at all, which is the one condition
// callers report differently (see setOperatorErrorIfUnset).
//
// There are exactly three callers of Deploy on an operator handler in this
// repository, and all three call operatorInstallTargetFor: the FSM's
// DeployUndeployedOperators, the user-initiated SetOperatorDeployment, and
// ReconcileOperatorChartVersion. None of them can drift into handing Helm an
// unpublishable chart version or targeting a mismatched cluster handler while
// the others refuse it.
//
// Installing is the one operator action that needs a chart version. The handler
// is attached for observation even when none could be resolved, so refusing
// here keeps the structured resolution failure in front of the user instead of
// the opaque chart-not-found error Helm would raise from an unpublished version.
func (mch *MesheryControllersHelper) operatorInstallTarget(contextID string) (handler controllers.IMesheryController, attached bool, err error) {
	return mch.operatorInstallTargetFor(K8sContext{ID: contextID})
}

func (mch *MesheryControllersHelper) operatorInstallTargetFor(k8sctx K8sContext) (handler controllers.IMesheryController, attached bool, err error) {
	operatorHandler := mch.attachedControllerHandlerFor(MesheryOperator, k8sctx)
	if operatorHandler == nil {
		return nil, false, ErrOperatorHandlerNotAttached(k8sctx.ID)
	}
	if chartErr := mch.GetOperatorChartError(); chartErr != nil {
		return nil, true, chartErr
	}
	return operatorHandler, true, nil
}

// reportMissingOperatorHandler records and surfaces the absence of an operator
// handler for an action that needed one, so a lifecycle request that did
// nothing does not read to the user as one that succeeded.
func (mch *MesheryControllersHelper) reportMissingOperatorHandler(action, contextID string) {
	err := ErrOperatorHandlerNotAttached(contextID)
	mch.setOperatorErrorIfUnset(err)
	mch.log.Error(err)
	mch.emitErrorEvent(action, err, map[string]any{
		"k8sContextID":           contextID,
		"meshsyncDeploymentMode": mch.GetMeshsyncDeploymentMode(),
		"operatorStatus":         mch.GetOperatorsStatusMap(),
	}, uuid.Nil)
}

// SetOperatorDeployment applies a user-initiated Meshery Operator lifecycle
// request for k8sctx: deploy=true installs or upgrades it, deploy=false removes
// it. It is the counterpart to the FSM's DeployUndeployedOperators for callers
// that must be told the outcome - the GraphQL changeOperatorStatus mutation -
// and shares its guard rather than restating it.
//
// deploy=false is the only path in Meshery Server that uninstalls the
// operator. The operator is cluster-scoped, so removing it removes it for every
// connection to that cluster, on this server or any other; see
// uninstallOperator for how that blast radius is reported.
//
// A latched chart-resolution failure is retried here rather than being final.
// operatorChartError is written only when handlers are attached, so a connect
// that landed during a chart-repository outage would otherwise refuse every
// later install for the life of that connection, no matter how long ago the
// repository came back - and the user is told, correctly, to confirm the
// repository is reachable and retry. Re-attaching is what makes that
// instruction true: clearing the latch alone would not, because the handler the
// failure path attached still carries the raw unresolved chart version, so the
// version and the latch have to be corrected together. AddCtxControllerHandlers
// does exactly that, and only a resolution that actually succeeds clears the
// latch; one that fails again replaces it with the fresh error, which the guard
// below then refuses on instead of falling through to a Deploy.
//
// The error is returned rather than emitted: the caller owns how a request it
// initiated is surfaced. A failure is still recorded for the diagnostics API.
func (mch *MesheryControllersHelper) SetOperatorDeployment(ot *OperatorTracker, k8sctx K8sContext, deploy bool) error {
	mch.lifecycleMu.Lock()
	defer mch.lifecycleMu.Unlock()

	if !deploy {
		return mch.uninstallOperator(ot, k8sctx)
	}

	if mch.GetOperatorChartError() != nil {
		mch.reattach(k8sctx)
		k8sctx = mch.adoptPublishedControllerContextID(k8sctx)
	}

	operatorHandler, attached, err := mch.operatorInstallTargetFor(k8sctx)
	if err != nil {
		if attached {
			mch.setOperatorError(err)
		} else {
			mch.setOperatorErrorIfUnset(err)
		}
		return err
	}
	var deployErr error
	ot.withOperatorClusterLock(k8sctx, func() { deployErr = operatorHandler.Deploy(true) })
	if deployErr != nil {
		mch.setOperatorError(deployErr)
		return deployErr
	}
	// A deploy that succeeds clears a failure recorded by an earlier attempt,
	// so the diagnostics API reports the completed action, not the old failure.
	mch.setOperatorError(nil)
	// DeployUndeployedOperators claims as well; this path is the one an
	// explicit install takes, and without a claim here the connection is
	// invisible to otherOperatorConsumers.
	ot.claimOperator(k8sctx)
	return nil
}

// OperatorSharedRemovalLongDescription explains the event raised when a user
// removes Meshery Operator from a cluster that other connections still use.
const OperatorSharedRemovalLongDescription = "Meshery Operator is installed once per cluster (Helm release meshery-operator in namespace meshery) and is shared by every Meshery connection to that cluster. Removing it on request for one connection removed it for the connections listed in affectedConnectionIDs as well, and for any other Meshery Server that manages this cluster. Their MeshSync data stops until the operator is installed again."

// OperatorSharedRemovalRemediation is surfaced with that event.
var OperatorSharedRemovalRemediation = []string{
	"If the removal was intended, switch the affected connections to embedded MeshSync mode so they keep receiving cluster state without the operator.",
	"Otherwise, reconnect any affected operator-mode connection, or deploy the operator again; Meshery reinstalls it.",
}

// uninstallOperator removes the Meshery Operator release from k8sctx's cluster
// on an explicit user request.
//
// Unlike deploy, this is not gated on GetOperatorChartError. Removal is the
// direction to attempt rather than refuse: refusing would leave the operator
// running on a cluster the user asked to have it taken off. Attempted is all it
// is, though. meshkit's ApplyHelmChart downloads and loads the chart archive
// before dispatching UNINSTALL just as it does for INSTALL, from the same
// repository whose index could not be read - so in the very case that motivates
// not refusing, Undeploy fails at chart download, the operator stays on the
// cluster, and the user gets a Helm error. A removal path that does not need
// the archive would have to come from meshkit.
//
// The operator is cluster-scoped, so the removal is reported with its blast
// radius: every other connection on this server that was using the operator is
// named in a warning event. Other Meshery Servers are invisible from here; the
// event says so.
func (mch *MesheryControllersHelper) uninstallOperator(ot *OperatorTracker, k8sctx K8sContext) error {
	operatorHandler := mch.attachedControllerHandlerFor(MesheryOperator, k8sctx)
	if operatorHandler == nil {
		err := ErrOperatorHandlerNotAttached(k8sctx.ID)
		mch.setOperatorErrorIfUnset(err)
		return err
	}

	var undeployErr error
	ot.withOperatorClusterLock(k8sctx, func() { undeployErr = operatorHandler.Undeploy() })
	if undeployErr != nil {
		mch.setOperatorError(undeployErr)
		return undeployErr
	}
	// Release this connection's claim only after the operator is gone, so a
	// later explicit uninstall does not list it as still using the operator.
	// Re-read the remaining consumers after the uninstall, outside the Helm
	// lock: a connection that claimed while the lock was held would otherwise
	// be missing from the warning event, and otherOperatorConsumers takes
	// OperatorTracker.mx, which must stay outside the innermost Helm lock.
	ot.releaseOperatorClaim(k8sctx)
	affected := ot.otherOperatorConsumers(k8sctx)
	if len(affected) == 0 {
		return nil
	}
	mch.log.Warnf("Meshery Operator removed from cluster %q on request for Kubernetes context %s; %d other connection(s) on this server were using it: %s",
		k8sctx.Server, k8sctx.ID, len(affected), strings.Join(affected, ", "))
	mch.emitWarningEvent("Meshery Operator removed from a cluster other connections use", nil, map[string]any{
		"k8sContextID":          k8sctx.ID,
		"k8sContextName":        k8sctx.Name,
		"connectionID":          k8sctx.ConnectionID,
		"affectedConnectionIDs": affected,
		"LongDescription":       OperatorSharedRemovalLongDescription,
		"SuggestedRemediation":  OperatorSharedRemovalRemediation,
	}, uuid.Nil)
	return nil
}

// DeployUndeployedOperators installs the Meshery Operator on k8sctx's cluster
// when it is not there yet, and records the connection as one of the cluster's
// operator consumers. It does nothing for an operator this connection's user
// explicitly removed (Undeployed) or one that is already installed.
//
// Every Helm action against a cluster is serialized, and the operator's live
// status is re-read once the lock is held: the status this connection read
// before waiting is stale if another connection to the same cluster installed
// the operator meanwhile. Without that, two connections connecting together
// both saw NotDeployed and both ran helm install for the one release.
func (mch *MesheryControllersHelper) DeployUndeployedOperators(ot *OperatorTracker, k8sctx K8sContext) *MesheryControllersHelper {
	if ot.DisableOperator { //Return true everytime so that operators stay in undeployed state across all contexts
		return mch
	}
	mode := mch.GetMeshsyncDeploymentMode()
	if mode != connections.MeshsyncDeploymentModeOperator {
		return mch
	}
	// An operator-mode connection depends on its cluster's operator whether this
	// call installs it, finds it installed, or fails and retries later, so it is
	// a consumer from here on - which is what an explicit removal reports.
	ot.claimOperator(k8sctx)
	opStatus := mch.GetOperatorsStatusMap()
	if opStatus != controllers.NotDeployed {
		return mch
	}

	contextID := k8sctx.ID
	operatorHandler, attached, err := mch.operatorInstallTargetFor(k8sctx)
	if err != nil {
		if !attached {
			mch.reportMissingOperatorHandler("Failed to deploy Meshery Operator", contextID)
			return mch
		}
		// The chart-resolution failure is the same one AddCtxControllerHandlers
		// already emitted for this connection, so it is recorded and logged
		// rather than emitted a second time on every reconcile.
		mch.setOperatorError(err)
		mch.log.Error(err)
		return mch
	}

	var status controllers.MesheryControllerStatus
	var present bool
	var deployErr error
	ot.withOperatorClusterLock(k8sctx, func() {
		status = operatorHandler.GetStatus()
		present = status == controllers.Deployed || status == controllers.Deploying
		if !present {
			deployErr = operatorHandler.Deploy(false)
		}
	})
	if present {
		mch.setOperatorStatus(status)
		return mch
	}

	if deployErr != nil {
		mch.setOperatorError(deployErr)
		mch.log.Error(deployErr)
		mch.emitErrorEvent("Failed to deploy Meshery Operator", deployErr, map[string]any{
			"k8sContextID":           contextID,
			"meshsyncDeploymentMode": mode,
			"operatorStatus":         opStatus,
		}, uuid.Nil)
	}

	return mch
}

// ReleaseOperator ends k8sctx's connection's use of its cluster's Meshery
// Operator. It never uninstalls the operator: that is cluster-scoped and may
// still serve other connections on this server, other Meshery Servers, or an
// installation made with Helm or mesheryctl, none of which a connection's
// disconnect, deletion or switch to embedded mode speaks for. Removal is
// SetOperatorDeployment's alone, on an explicit request.
func (mch *MesheryControllersHelper) ReleaseOperator(ot *OperatorTracker, k8sctx K8sContext) *MesheryControllersHelper {
	released, remaining := ot.releaseOperatorClaim(k8sctx)
	ot.forgetDeparted(k8sctx)
	if released && mch.log != nil {
		mch.log.Infof("Kubernetes context %s released Meshery Operator on cluster %q and left it installed; %d other connection(s) on this server still use it",
			k8sctx.ID, k8sctx.Server, remaining)
	}
	return mch
}

func (mch *MesheryControllersHelper) attachLocked(
	ctx context.Context,
	ot *OperatorTracker,
	k8sctx K8sContext,
	cfg *controllersconfig.MesheryControllersConfig,
	updateConfig bool,
	mode connections.MeshsyncDeploymentMode,
	userID, mesheryInstanceID core.Uuid,
	provider Provider,
) {
	if lc := lifecycleContextFrom(ctx); lc != nil && lc.Err() != nil {
		return
	}
	if updateConfig {
		mch.SetControllersConfig(cfg)
	}
	mch.SetMeshsyncDeploymentMode(mode).
		AddCtxControllerHandlers(k8sctx)
	// A same-cluster credential refresh during AddCtxControllerHandlers may have
	// rebound the in-flight context ID before publication; adopt the live ID so
	// downstream status, deploy, and MeshSync ownership match it.
	k8sctx = mch.adoptPublishedControllerContextID(k8sctx)
	mch.UpdateOperatorsStatusMap(ot, k8sctx).
		DeployUndeployedOperators(ot, k8sctx).
		AddMeshsyncDataHandlers(ctx, k8sctx, userID, mesheryInstanceID, provider)
}

// AttachCluster applies cfg, sets the deployment mode, attaches controller
// handlers, deploys any undeployed operator, and starts MeshSync data handlers
// atomically under lifecycleMu. It returns early without mutating state if ctx
// carries a cancelled lifecycle context.
func (mch *MesheryControllersHelper) AttachCluster(
	ctx context.Context,
	ot *OperatorTracker,
	k8sctx K8sContext,
	cfg *controllersconfig.MesheryControllersConfig,
	mode connections.MeshsyncDeploymentMode,
	userID, mesheryInstanceID core.Uuid,
	provider Provider,
) {
	mch.lifecycleMu.Lock()
	defer mch.lifecycleMu.Unlock()
	mch.attachLocked(ctx, ot, k8sctx, cfg, true, mode, userID, mesheryInstanceID, provider)
}

// AttachClusterAtEpoch is AttachCluster for a connect pass that carries the
// session epoch it snapshotted. The epoch is recorded under lifecycleMu and only
// after the lifecycle check, so a pass whose lifecycle was already cancelled
// cannot move the epoch that a live handler is compared against.
//
// updateConfig is false when the pass could not resolve the controllers
// configuration (because the defaults store failed or the stored override is
// unreadable). The helper then keeps the configuration it already holds and,
// when a deployment mode was already set, preserves that mode instead of
// overwriting it with the fallback mode, so an unresolved read is not mistaken
// for a removed filter or a mode switch and does not restart a running embedded
// handler.
func (mch *MesheryControllersHelper) AttachClusterAtEpoch(
	ctx context.Context,
	ot *OperatorTracker,
	k8sctx K8sContext,
	cfg *controllersconfig.MesheryControllersConfig,
	updateConfig bool,
	mode connections.MeshsyncDeploymentMode,
	epoch uint64,
	userID, mesheryInstanceID core.Uuid,
	provider Provider,
) {
	mch.lifecycleMu.Lock()
	defer mch.lifecycleMu.Unlock()
	if lc := lifecycleContextFrom(ctx); lc != nil && lc.Err() != nil {
		return
	}
	if !updateConfig {
		mch.meshsyncMutex.Lock()
		if mch.meshsyncDeploymentModeSet {
			mode = mch.meshsyncDeploymentMode
		}
		mch.meshsyncMutex.Unlock()
	}
	mch.SetMeshsyncSessionEpoch(epoch)
	mch.attachLocked(ctx, ot, k8sctx, cfg, updateConfig, mode, userID, mesheryInstanceID, provider)
}

// ReconcileDeploymentMode atomically detaches the previous controller and
// MeshSync handlers and re-attaches them for mode under lifecycleMu so a
// concurrent disconnect or connect cannot interleave between teardown and
// re-attach. It returns early without detaching or re-attaching if ctx carries
// a cancelled lifecycle context.
func (mch *MesheryControllersHelper) ReconcileDeploymentMode(
	ctx context.Context,
	ot *OperatorTracker,
	k8sctx K8sContext,
	cfg *controllersconfig.MesheryControllersConfig,
	mode connections.MeshsyncDeploymentMode,
	userID, mesheryInstanceID core.Uuid,
	provider Provider,
) {
	mch.lifecycleMu.Lock()
	defer mch.lifecycleMu.Unlock()
	if lc := lifecycleContextFrom(ctx); lc != nil && lc.Err() != nil {
		return
	}
	mch.detachFromClusterLocked(ctx, ot, k8sctx)
	mch.attachLocked(ctx, ot, k8sctx, cfg, cfg != nil, mode, userID, mesheryInstanceID, provider)
}

// RestartMeshSyncDataHandlers updates the resolved controllers config and
// restarts the MeshSync data handler atomically under lifecycleMu. It returns
// false without mutating state if ctx carries a cancelled lifecycle context,
// and otherwise reports whether a handler is attached after the restart
// attempt (false when deferred behind a slow-exiting embedded run or failed).
func (mch *MesheryControllersHelper) RestartMeshSyncDataHandlers(
	ctx context.Context,
	k8sctx K8sContext,
	cfg *controllersconfig.MesheryControllersConfig,
	userID, mesheryInstanceID core.Uuid,
	provider Provider,
) bool {
	mch.lifecycleMu.Lock()
	defer mch.lifecycleMu.Unlock()
	if lc := lifecycleContextFrom(ctx); lc != nil && lc.Err() != nil {
		return false
	}
	mch.SetControllersConfig(cfg)
	mch.RemoveMeshSyncDataHandler(ctx, k8sctx.ID)
	mch.AddMeshsyncDataHandlers(ctx, k8sctx, userID, mesheryInstanceID, provider)
	mch.meshsyncMutex.Lock()
	attached := mch.ctxMeshsyncDataHandler != nil
	mch.meshsyncMutex.Unlock()
	return attached
}

// DetachFromCluster is the teardown run by disconnect and delete (and shared
// via detachFromClusterLocked with ReconcileDeploymentMode) under lifecycleMu.
// It releases the connection's claim on the cluster's operator, drops the
// controller handlers, and stops the MeshSync data handler (and with it the
// managed broker port-forward). Nothing is removed from the cluster.
func (mch *MesheryControllersHelper) DetachFromCluster(ctx context.Context, ot *OperatorTracker, k8sctx K8sContext) {
	mch.lifecycleMu.Lock()
	defer mch.lifecycleMu.Unlock()
	mch.detachFromClusterLocked(ctx, ot, k8sctx)
}

func (mch *MesheryControllersHelper) detachFromClusterLocked(ctx context.Context, ot *OperatorTracker, k8sctx K8sContext) {
	mch.ReleaseOperator(ot, k8sctx).RemoveCtxControllerHandler(ctx, k8sctx.ID)
	mch.RemoveMeshSyncDataHandler(ctx, k8sctx.ID)
}

func NewOperatorDeploymentConfig(adapterTracker AdaptersTrackerInterface) controllers.OperatorDeploymentConfig {
	// The chart version is the Meshery Server release this binary was stamped
	// with, which is a *request*, not a promise: it is pinned to a version the
	// chart repository actually publishes by pinnedOperatorDeploymentConfig
	// before it ever reaches Helm.
	//
	// An unstamped build (a source run, or an edge image) has no release to
	// name, so it is left empty deliberately rather than resolved against the
	// GitHub releases API. The newest *GitHub release* is not the newest
	// *published chart* - charts are republished at server releases and trail
	// them - so asking GitHub yields a version that frequently does not exist
	// in the chart repository at all, on top of spending an unauthenticated,
	// rate-limited API call at boot. An empty version resolves to the newest
	// published chart, which is what was actually wanted.
	mesheryReleaseVersion := viper.GetString("BUILD")
	if !isPinnedChartVersion(mesheryReleaseVersion) {
		mesheryReleaseVersion = ""
	}

	return controllers.OperatorDeploymentConfig{
		MesheryReleaseVersion: mesheryReleaseVersion,
		GetHelmOverrides: func(delete bool) map[string]interface{} {
			return setOverrideValues(delete, adapterTracker)
		},
		HelmChartRepo: ChartRepo,
	}
}

// CheckLatestVersion takes in the current server version compares it with the target
// and returns the (isOutdated, latestVersion, error)
func CheckLatestVersion(serverVersion string) (*bool, string, error) {
	// Inform user of the latest release version
	versions, err := utils.GetLatestReleaseTagsSorted("meshery", "meshery")
	if err != nil {
		return nil, "", ErrCreateOperatorDeploymentConfig(err)
	}
	// Index only after the error check: a failed fetch returns a nil slice, and
	// indexing it panicked - taking down whichever request or boot step called
	// in - every time GitHub was unreachable or rate-limited.
	if len(versions) == 0 {
		return nil, "", ErrCreateOperatorDeploymentConfig(ErrNoMesheryReleasesFound())
	}
	latestVersion := versions[len(versions)-1]
	isOutdated := false
	// Compare current running Meshery server version to the latest available Meshery release on GitHub.
	if latestVersion != serverVersion {
		isOutdated = true
		return &isOutdated, latestVersion, nil
	}

	return &isOutdated, latestVersion, nil
}

// setOverrideValues detects the currently insalled adapters and sets appropriate
// overrides so as to not uninstall them. It also sets override values for
// operator so that it can be enabled or disabled depending on the need
func setOverrideValues(delete bool, adapterTracker AdaptersTrackerInterface) map[string]interface{} {
	installedAdapters := make([]string, 0)
	adapters := adapterTracker.GetAdapters(context.TODO())

	for _, adapter := range adapters {
		if adapter.Name != "" {
			installedAdapters = append(installedAdapters, strings.Split(adapter.Location, ":")[0])
		}
	}

	overrideValues := map[string]interface{}{
		"fullnameOverride": "meshery-operator",
		"meshery": map[string]interface{}{
			"enabled": false,
		},
		"meshery-istio": map[string]interface{}{
			"enabled": false,
		},
		"meshery-cilium": map[string]interface{}{
			"enabled": false,
		},
		"meshery-linkerd": map[string]interface{}{
			"enabled": false,
		},
		"meshery-consul": map[string]interface{}{
			"enabled": false,
		},
		"meshery-kuma": map[string]interface{}{
			"enabled": false,
		},
		"meshery-nsm": map[string]interface{}{
			"enabled": false,
		},
		"meshery-traefik-mesh": map[string]interface{}{
			"enabled": false,
		},
		"meshery-operator": map[string]interface{}{
			"enabled": true,
		},
	}

	for _, adapter := range installedAdapters {
		if _, ok := overrideValues[adapter]; ok {
			overrideValues[adapter] = map[string]interface{}{
				"enabled": true,
			}
		}
	}

	if delete {
		overrideValues["meshery-operator"] = map[string]interface{}{
			"enabled": false,
		}
	}

	return overrideValues
}

// SetOverrideValuesForMesheryDeploy detects the currently installed adapters and sets appropriate
// overrides so as to not uninstall them, then sets the override for the given adapter based on install.
func SetOverrideValuesForMesheryDeploy(adapters []Adapter, adapter Adapter, install bool) map[string]interface{} {
	installedAdapters := make([]string, 0)
	for _, adapter := range adapters {
		if adapter.Name != "" {
			installedAdapters = append(installedAdapters, strings.Split(adapter.Location, ":")[0])
		}
	}

	overrideValues := map[string]interface{}{
		"meshery-istio": map[string]interface{}{
			"enabled": false,
		},
		"meshery-cilium": map[string]interface{}{
			"enabled": false,
		},
		"meshery-linkerd": map[string]interface{}{
			"enabled": false,
		},
		"meshery-consul": map[string]interface{}{
			"enabled": false,
		},
		"meshery-kuma": map[string]interface{}{
			"enabled": false,
		},
		"meshery-nsm": map[string]interface{}{
			"enabled": false,
		},
		"meshery-traefik-mesh": map[string]interface{}{
			"enabled": false,
		},
	}

	for _, adapter := range installedAdapters {
		if _, ok := overrideValues[adapter]; ok {
			overrideValues[adapter] = map[string]interface{}{
				"enabled": true,
			}
		}
	}

	// based on deploy/undeploy action change the status of adapter override
	if _, ok := overrideValues[strings.Split(adapter.Location, ":")[0]]; ok {
		overrideValues[strings.Split(adapter.Location, ":")[0]] = map[string]interface{}{
			"enabled": install,
		}
	}

	return overrideValues
}

// General helper method to emit events for system-level operations
func (mch *MesheryControllersHelper) emitEvent(description string, severity events.EventSeverity, metadata map[string]any, userID core.Uuid) {
	if mch.eventBroadcaster != nil && mch.systemID != nil {
		actedUpon := controllerEventActedUpon(userID, metadata)

		// Own the event by the initiating user when there is one; otherwise fall
		// back to the system. Controller events are frequently emitted from
		// background FSM reconciles (server-restart reconnect, MeshSync mode
		// reconcile) with no user in scope. Owning those by the system keeps them
		// both persisted and retrievable, since GetEvents matches
		// owner IN (userID, systemID) — previously a userless event set no owner
		// and was dropped by the persistence guard, so it was never saved.
		owner := userID
		if owner == uuid.Nil {
			owner = *mch.systemID
		}

		eventBuilder := events.NewEvent().
			FromSystem(*mch.systemID).
			FromOwner(owner).
			WithCategory("connection").
			WithAction("update").
			WithSeverity(severity).
			WithDescription(description).
			WithMetadata(metadata)

		if actedUpon != uuid.Nil {
			eventBuilder = eventBuilder.ActedUpon(actedUpon)
		}

		event := eventBuilder.Build()

		if mch.provider != nil && shouldPersistControllerEvent(owner, actedUpon) {
			if err := PersistAndPublishSystemEvent(mch.provider, mch.eventBroadcaster, owner, event); err != nil {
				mch.log.Error(fmt.Errorf("failed to persist event: %w", err))
			}
			return
		}
		if mch.provider != nil {
			mch.log.Debug("skipping persistence for controller event without a resource association")
		}
		if mch.eventBroadcaster != nil {
			mch.eventBroadcaster.Publish(owner, event)
		}
	}
}

func controllerEventActedUpon(userID core.Uuid, metadata map[string]any) core.Uuid {
	if metadata != nil {
		switch connectionID := metadata["connectionID"].(type) {
		case string:
			if parsedID := uuid.FromStringOrNil(connectionID); parsedID != uuid.Nil {
				return parsedID
			}
		case core.Uuid:
			if connectionID != uuid.Nil {
				return connectionID
			}
		case *core.Uuid:
			if connectionID != nil && *connectionID != uuid.Nil {
				return *connectionID
			}
		}
	}

	if userID != uuid.Nil {
		return userID
	}

	return uuid.Nil
}

// shouldPersistControllerEvent reports whether a controller event is worth
// persisting: it must have an owner (the initiating user, or the system for
// background reconciles) and be tied to a specific resource (the connection).
// This keeps truly context-free events out of the DB while still persisting the
// background/system-emitted controller events that the FSM raises.
func shouldPersistControllerEvent(owner, actedUpon core.Uuid) bool {
	return owner != uuid.Nil && actedUpon != uuid.Nil
}

// Common helper for both error and warning events with error information
func (mch *MesheryControllersHelper) emitEventWithError(description string, severity events.EventSeverity, err error, metadata map[string]any, userID core.Uuid) {
	eventMetadata := make(map[string]any)

	if metadata != nil {
		maps.Copy(eventMetadata, metadata)
	}

	if err != nil {
		eventMetadata["error"] = err.Error()
	}

	mch.emitEvent(description, severity, eventMetadata, userID)
}

// Helper method to emit error events
func (mch *MesheryControllersHelper) emitErrorEvent(description string, err error, metadata map[string]any, userID core.Uuid) {
	mch.emitEventWithError(description, events.Error, err, metadata, userID)
}

// Helper method to emit warning events
func (mch *MesheryControllersHelper) emitWarningEvent(description string, err error, metadata map[string]any, userID core.Uuid) {
	mch.emitEventWithError(description, events.Warning, err, metadata, userID)
}
