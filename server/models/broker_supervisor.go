package models

import (
	"context"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/models/controllers"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/schemas/models/core"
)

// An operator-mode broker connection is built once, from the broker endpoint
// and the NATS token (secret meshery-nats-auth) as they were at that moment.
// The NATS client reconnects forever to the URLs it was given, and treats an
// authorization rejection as terminal - so when the broker is recreated (the
// operator reinstalled, the namespace rebuilt) with a new endpoint or a new
// token, the connection never recovers, and MeshSync data stops until the
// connection's state machine re-initializes, which in practice meant a server
// restart.
//
// The supervisor closes that gap. While a connection is up it does nothing;
// once it has been down for brokerStaleAfter it re-resolves the endpoint and
// token, and rebuilds the data handler in place when either changed. A broker
// that is merely down - same endpoint, same token - is left to the client's own
// reconnect loop. Re-resolving only after a sustained outage was chosen over
// watching the Broker resource and the auth Secret: it needs no watch RBAC and
// holds no long-lived watch stream per remote cluster, and it costs API calls
// only while the connection is already broken.

const (
	defaultBrokerRecheckInterval = 15 * time.Second
	defaultBrokerStaleAfter      = 45 * time.Second
	// defaultBrokerConnectWait bounds how long a rebuild waits for its
	// replacement handler to report connected before giving up on it and
	// keeping the old handler. It stays well under staleAfter so the
	// replacement's own supervisor cannot start a rebuild of its own while
	// the wait is running.
	defaultBrokerConnectWait = 10 * time.Second
	brokerReachTimeout       = 5 * time.Second
)

// waitBrokerConnected reports whether handler reports connected within wait.
// It polls without holding meshsyncMutex: the NATS client connects
// asynchronously, so attachment - or a nil return from
// MeshsyncDataHandler.Run - says nothing about connectivity. It returns false
// at once when cancel closes, so removal of the handler does not wait out the
// replacement wait.
func waitBrokerConnected(handler *MeshsyncDataHandler, wait time.Duration, cancel <-chan struct{}) bool {
	if handler.IsConnected() {
		return true
	}
	if wait <= 0 {
		return false
	}
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	for {
		select {
		case <-cancel:
			return false
		case <-deadline.C:
			return handler.IsConnected()
		case <-ticker.C:
			if handler.IsConnected() {
				return true
			}
		}
	}
}

// brokerAnswers reports whether endpoint accepts a TCP connection.
func brokerAnswers(endpoint string) bool {
	conn, err := net.DialTimeout("tcp", endpoint, brokerReachTimeout)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// brokerTarget is what one broker connection was built from. It also owns the
// lifetime of that connection's supervisor.
type brokerTarget struct {
	controller controllers.IMesheryController
	endpoint   string
	token      string

	// reattach rebuilds the data handler with the inputs the replaced one was
	// built with. Called with meshsyncMutex held.
	reattach func()
	// Event metadata for a rebuild.
	k8scontext K8sContext
	userID     core.Uuid

	stop     chan struct{}
	stopOnce sync.Once
}

func newBrokerTarget(controller controllers.IMesheryController, endpoint, token string) *brokerTarget {
	return &brokerTarget{
		controller: controller,
		endpoint:   endpoint,
		token:      token,
		stop:       make(chan struct{}),
	}
}

// halt ends the supervisor that watches this target. Idempotent.
func (t *brokerTarget) halt() {
	t.stopOnce.Do(func() { close(t.stop) })
}

// replacedBy reports whether a freshly resolved endpoint and token describe a
// different broker than the one this connection was built for. An empty token
// means the operator has not provisioned the new broker yet, so there is
// nothing to rebuild against. An empty endpoint means none could be resolved,
// which is not evidence that it changed - unless a managed port-forward is
// carrying the connection: then the forward's local address is the transport
// the rebuild connects through, so a new token alone is a different broker.
// That mirrors the attach path, which only gives up when there is neither a
// published endpoint nor a forward. The resolved endpoint is the first
// published candidate that answers, falling back to the internal one when none
// does, so a down broker resolves differently from the one the connection was
// built for without having moved: a different endpoint counts only if it
// answers.
func (t *brokerTarget) replacedBy(endpoint, token string, answers func(string) bool, forwardUp bool) bool {
	if token == "" {
		return false
	}
	if token != t.token {
		return endpoint != "" || forwardUp
	}
	return endpoint != "" && endpoint != t.endpoint && answers(endpoint)
}

func (mch *MesheryControllersHelper) brokerTimings() (interval, staleAfter time.Duration) {
	interval, staleAfter = mch.brokerRecheckInterval, mch.brokerStaleAfter
	if interval <= 0 {
		interval = defaultBrokerRecheckInterval
	}
	if staleAfter <= 0 {
		staleAfter = defaultBrokerStaleAfter
	}
	return interval, staleAfter
}

// brokerConnectWaitTimeout is how long a rebuild waits for its replacement
// handler to report connected before giving up on it.
func (mch *MesheryControllersHelper) brokerConnectWaitTimeout() time.Duration {
	if mch.brokerConnectWait <= 0 {
		return defaultBrokerConnectWait
	}
	return mch.brokerConnectWait
}

type brokerStartupRetry struct {
	lifecycle context.Context
	ctx       context.Context
	cancel    context.CancelFunc
	contextID string                                  // Guarded by ownershipMu.
	attach    func(string, *brokerStartupInputs) bool // Updated under meshsyncMutex.
}

// brokerStartupInputs holds the endpoint and token read by the startup worker
// before it takes the connection locks.
type brokerStartupInputs struct {
	controller  controllers.IMesheryController
	endpoint    string
	endpointErr error
	token       string
}

// stopForeignBrokerStartupRetryLocked stops a pending retry that belongs to a
// different connection lifecycle than lifecycle, so the next attempt starts from
// no retry and its inputs replace the old ones. The caller holds meshsyncMutex.
func (mch *MesheryControllersHelper) stopForeignBrokerStartupRetryLocked(lifecycle context.Context) {
	pending := mch.brokerStartupRetry
	if pending == nil {
		return
	}
	var lifecycleDone <-chan struct{}
	if lifecycle != nil {
		lifecycleDone = lifecycle.Done()
	}
	if pending.lifecycle.Done() != lifecycleDone {
		mch.stopBrokerStartupRetryLocked()
	}
}

// startBrokerStartupRetryLocked schedules a retry while the broker is still
// becoming ready.
// A pending retry of the same lifecycle keeps running and takes the latest attach.
// The caller holds meshsyncMutex and has called stopForeignBrokerStartupRetryLocked.
func (mch *MesheryControllersHelper) startBrokerStartupRetryLocked(lifecycle context.Context, attach func(string, *brokerStartupInputs) bool) {
	mch.ownershipMu.Lock()
	contextID := mch.inFlightMeshsyncContextID
	if pending := mch.brokerStartupRetry; pending != nil {
		pending.contextID = contextID
		pending.attach = attach
		mch.ownershipMu.Unlock()
		return
	}
	mch.ownershipMu.Unlock()
	if lifecycle == nil {
		lifecycle = context.Background()
	}
	ctx, cancel := context.WithCancel(lifecycle)
	pending := &brokerStartupRetry{
		lifecycle: lifecycle,
		ctx:       ctx,
		cancel:    cancel,
		contextID: contextID,
		attach:    attach,
	}
	mch.ownershipMu.Lock()
	pending.contextID = mch.inFlightMeshsyncContextID
	mch.brokerStartupRetry = pending
	mch.ownershipMu.Unlock()
	interval, _ := mch.brokerTimings()
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		defer func() {
			mch.meshsyncMutex.Lock()
			defer mch.meshsyncMutex.Unlock()
			if mch.brokerStartupRetry == pending {
				mch.stopBrokerStartupRetryLocked()
			}
		}()
		for {
			select {
			case <-pending.ctx.Done():
				return
			case <-ticker.C:
				if !mch.retryBrokerStartup(pending) {
					return
				}
			}
		}
	}()
}

// repeatedBrokerStartFailureLocked reports whether the running startup retry has
// already reported that the handler failed to start. The caller holds
// meshsyncMutex.
func (mch *MesheryControllersHelper) repeatedBrokerStartFailureLocked() bool {
	return mch.brokerStartupRetry != nil && mch.brokerStartFailureReported
}

func (mch *MesheryControllersHelper) retryBrokerStartup(pending *brokerStartupRetry) bool {
	if pending.ctx.Err() != nil {
		return false
	}

	mch.ownershipMu.Lock()
	contextID := pending.contextID
	mch.ownershipMu.Unlock()
	controller := mch.attachedControllerHandlerFor(MesheryBroker, K8sContext{ID: contextID})
	if controller == nil {
		return true
	}
	token, err := brokerAuthToken(controller)
	if err != nil || token == "" {
		return true
	}
	endpoint, endpointErr := controller.GetPublicEndpoint()
	inputs := brokerStartupInputs{controller: controller, endpoint: endpoint, endpointErr: endpointErr, token: token}

	// Serialize with mode reconciliation and detach before checking that this
	// is still the current retry and the broker reads still apply.
	mch.lifecycleMu.Lock()
	defer mch.lifecycleMu.Unlock()
	mch.meshsyncMutex.Lock()
	defer mch.meshsyncMutex.Unlock()
	if mch.brokerStartupRetry != pending || pending.ctx.Err() != nil {
		return false
	}
	mch.ownershipMu.Lock()
	contextID = pending.contextID
	mch.inFlightMeshsyncContextID = contextID
	mch.ownershipMu.Unlock()
	defer func() {
		mch.ownershipMu.Lock()
		mch.inFlightMeshsyncContextID = ""
		mch.ownershipMu.Unlock()
	}()
	matched, _, _ := mch.attachedControllerHandlerForContext(MesheryBroker, K8sContext{ID: contextID}, true)
	if matched != controller {
		return true
	}
	if pending.attach(contextID, &inputs) {
		return true
	}
	// Clear the slot before releasing the locks so a new caller cannot refresh
	// a retry whose worker has already decided to exit.
	mch.stopBrokerStartupRetryLocked()
	return false
}

// stopBrokerStartupRetryLocked invalidates any pending attachment retry.
// The caller holds meshsyncMutex.
func (mch *MesheryControllersHelper) stopBrokerStartupRetryLocked() {
	if pending := mch.brokerStartupRetry; pending != nil {
		mch.ownershipMu.Lock()
		mch.brokerStartupRetry = nil
		mch.ownershipMu.Unlock()
		pending.cancel()
	}
}

func (mch *MesheryControllersHelper) brokerTargetContext(target *brokerTarget) K8sContext {
	mch.ownershipMu.Lock()
	k8scontext := target.k8scontext
	if mch.ctxMeshsyncDataHandlerContextID != "" {
		k8scontext.ID = mch.ctxMeshsyncDataHandlerContextID
	}
	mch.ownershipMu.Unlock()
	return k8scontext
}

type meshsyncHandlerSnapshot struct {
	handler              *MeshsyncDataHandler
	contextID            string
	mode                 connections.MeshsyncDeploymentMode
	epoch                uint64
	embeddedRunDone      <-chan struct{}
	embeddedRunSignature string
}

func (mch *MesheryControllersHelper) snapshotMeshsyncHandlerLocked() meshsyncHandlerSnapshot {
	mch.ownershipMu.Lock()
	contextID := mch.ctxMeshsyncDataHandlerContextID
	mch.ownershipMu.Unlock()
	return meshsyncHandlerSnapshot{
		handler:              mch.ctxMeshsyncDataHandler,
		contextID:            contextID,
		mode:                 mch.ctxMeshsyncDataHandlerMode,
		epoch:                mch.ctxMeshsyncDataHandlerEpoch,
		embeddedRunDone:      mch.embeddedRunDone,
		embeddedRunSignature: mch.embeddedRunSignature,
	}
}

func (mch *MesheryControllersHelper) restoreMeshsyncHandlerLocked(prev meshsyncHandlerSnapshot, replacementContextID string, target *brokerTarget) {
	mch.ctxMeshsyncDataHandler = prev.handler
	mch.ctxMeshsyncDataHandlerMode = prev.mode
	mch.ctxMeshsyncDataHandlerEpoch = prev.epoch
	mch.embeddedRunDone = prev.embeddedRunDone
	mch.embeddedRunSignature = prev.embeddedRunSignature
	mch.ownershipMu.Lock()
	if mch.ctxMeshsyncDataHandlerContextID == "" ||
		(replacementContextID != "" && mch.ctxMeshsyncDataHandlerContextID == replacementContextID) {
		mch.ctxMeshsyncDataHandlerContextID = prev.contextID
	}
	if mch.ctxMeshsyncDataHandlerContextID != "" {
		target.k8scontext.ID = mch.ctxMeshsyncDataHandlerContextID
	}
	mch.brokerTarget = target
	mch.ownershipMu.Unlock()
}

// superviseBroker records target as the attached connection's and starts its
// supervisor. The caller holds meshsyncMutex.
func (mch *MesheryControllersHelper) superviseBroker(target *brokerTarget, k8scontext K8sContext, userID core.Uuid, reattach func()) {
	mch.stopBrokerSupervisorLocked()
	target.reattach = reattach
	target.userID = userID
	mch.ownershipMu.Lock()
	if mch.inFlightMeshsyncContextID != "" {
		k8scontext.ID = mch.inFlightMeshsyncContextID
	}
	target.k8scontext = k8scontext
	mch.brokerTarget = target
	mch.ownershipMu.Unlock()

	interval, _ := mch.brokerTimings()
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		var disconnectedSince time.Time
		for {
			select {
			case <-target.stop:
				return
			case now := <-ticker.C:
				if mch.recheckBroker(target, now, &disconnectedSince) {
					return
				}
			}
		}
	}()
}

// stopBrokerSupervisorLocked ends the attached connection's supervisor, if
// any. The caller holds meshsyncMutex. It does not wait for the supervisor to
// exit - the supervisor takes meshsyncMutex itself - but a stopped supervisor
// never acts: every action is re-checked under the mutex against brokerTarget.
func (mch *MesheryControllersHelper) stopBrokerSupervisorLocked() {
	if target := mch.brokerTarget; target != nil {
		mch.ownershipMu.Lock()
		mch.brokerTarget = nil
		mch.ownershipMu.Unlock()
		target.halt()
	}
}

// recheckBroker is one supervisor tick. disconnectedSince carries how long the
// connection has been down across ticks. It reports true once this supervisor
// is finished: its connection was replaced, removed, or just rebuilt (which
// starts a supervisor of its own). A rebuild that attaches nothing - or whose
// replacement never connects - leaves the old handler and this supervisor in
// place, so the next tick tries again.
func (mch *MesheryControllersHelper) recheckBroker(target *brokerTarget, now time.Time, disconnectedSince *time.Time) (finished bool) {
	return mch.recheckBrokerWithWait(
		target,
		now,
		disconnectedSince,
		waitBrokerConnected,
	)
}

func (mch *MesheryControllersHelper) recheckBrokerWithWait(
	target *brokerTarget,
	now time.Time,
	disconnectedSince *time.Time,
	waitForConnection func(*MeshsyncDataHandler, time.Duration, <-chan struct{}) bool,
) (finished bool) {
	mch.meshsyncMutex.Lock()
	current, handler := mch.brokerTarget, mch.ctxMeshsyncDataHandler
	mch.meshsyncMutex.Unlock()
	if current != target || handler == nil {
		return true
	}
	if handler.IsConnected() {
		if !mch.meshsyncConnectedEventEmitted.Load() {
			mch.meshsyncMutex.Lock()
			if mch.brokerTarget != target || mch.ctxMeshsyncDataHandler != handler {
				mch.meshsyncMutex.Unlock()
				return true
			}
			mch.emitMeshsyncConnectedEventLocked(mch.brokerTargetContext(target), target.userID)
			mch.meshsyncMutex.Unlock()
		}
		*disconnectedSince = time.Time{}
		return false
	}
	if disconnectedSince.IsZero() {
		*disconnectedSince = now
		return false
	}
	if _, staleAfter := mch.brokerTimings(); now.Sub(*disconnectedSince) < staleAfter {
		return false
	}

	// Resolved without the mutex: these are Kubernetes API calls, and status
	// readers take the same mutex.
	endpoint, _ := target.controller.GetPublicEndpoint()
	token, err := brokerAuthToken(target.controller)
	if err != nil {
		mch.log.Warn(err)
	}
	// RemoveMeshSyncDataHandler clears the managed port-forward under
	// meshsyncMutex, so read it under the same mutex. GetBrokerPortForwardAddr
	// itself takes no lock, because callers may already hold the mutex.
	mch.meshsyncMutex.Lock()
	hasForward := mch.GetBrokerPortForwardAddr() != ""
	mch.meshsyncMutex.Unlock()
	if !target.replacedBy(endpoint, token, mch.brokerReachable, hasForward) {
		return false
	}

	// Serialize rebuild attachment with AttachCluster/DetachFromCluster using
	// the canonical lock order (lifecycleMu -> meshsyncMutex -> ownershipMu) so
	// a mode change cannot interleave with target.reattach(). lifecycleMu is
	// released before waitForConnection so teardown can cancel the wait.
	mch.lifecycleMu.Lock()
	mch.meshsyncMutex.Lock()
	if mch.brokerTarget != target || mch.ctxMeshsyncDataHandler == nil {
		mch.meshsyncMutex.Unlock()
		mch.lifecycleMu.Unlock()
		return true
	}
	if mch.meshsyncDeploymentMode != connections.MeshsyncDeploymentModeOperator {
		mch.stopBrokerSupervisorLocked()
		mch.meshsyncMutex.Unlock()
		mch.lifecycleMu.Unlock()
		return true
	}
	// The connection may have recovered while the endpoint and token were
	// being re-resolved; a live handler must not be stopped.
	if mch.ctxMeshsyncDataHandler.IsConnected() {
		*disconnectedSince = time.Time{}
		mch.meshsyncMutex.Unlock()
		mch.lifecycleMu.Unlock()
		return false
	}
	k8scontext := mch.brokerTargetContext(target)
	mch.log.Info(fmt.Sprintf("Meshery Broker for Kubernetes context (%s) was recreated with a new endpoint or token; rebuilding the MeshSync data connection", k8scontext.ID))

	// The managed port-forward is kept: it re-resolves the NATS pod by label,
	// so it already follows a recreated broker.
	prev := mch.snapshotMeshsyncHandlerLocked()
	stale := prev.handler
	mch.ctxMeshsyncDataHandler = nil
	mch.ownershipMu.Lock()
	mch.brokerTarget = nil
	mch.ownershipMu.Unlock()
	// Pause the old handler's subscriptions now, before the replacement is
	// built: the old handler stays alive until the replacement connects, and
	// its NATS client reconnects forever, so while the rebuild waits it would
	// otherwise receive the same messages as the replacement and persist them
	// twice. Resumed only if the rebuild rolls back; a replacement that
	// connects ends with the old handler stopped.
	stale.PauseSubscriptions()
	target.reattach()
	if mch.ctxMeshsyncDataHandler == nil {
		stale.ResumeSubscriptions()
		mch.restoreMeshsyncHandlerLocked(prev, "", target)
		mch.meshsyncMutex.Unlock()
		mch.lifecycleMu.Unlock()
		return false
	}
	replacement := mch.ctxMeshsyncDataHandler
	replacementTarget := mch.brokerTarget
	mch.ownershipMu.Lock()
	replacementContextID := mch.ctxMeshsyncDataHandlerContextID
	mch.ownershipMu.Unlock()

	// The replacement attaches before it connects: Run returns once the
	// subscriptions are set up, without waiting for the broker connection, and
	// a token the broker rejects is terminal for the NATS client, so the
	// replacement may never connect. Keep the old handler until the
	// replacement reports connected, waiting without holding meshsyncMutex or
	// lifecycleMu: status readers, teardown, and the replacement's own
	// supervisor take them.
	wait := mch.brokerConnectWaitTimeout()
	cancel := make(chan struct{})
	mch.brokerRebuildCancel = cancel
	mch.brokerRebuildStale = stale
	mch.meshsyncMutex.Unlock()
	mch.lifecycleMu.Unlock()
	waitForConnection(replacement, wait, cancel)
	mch.meshsyncMutex.Lock()
	defer mch.meshsyncMutex.Unlock()
	// The wait is over: removal can no longer cancel it, and a later removal
	// finds nothing to cancel. Either this wait or the removal already stopped
	// the old handler, so clearing the fields is the only cleanup left here.
	mch.brokerRebuildCancel = nil
	mch.brokerRebuildStale = nil

	if mch.ctxMeshsyncDataHandler != replacement {
		// Someone else removed or replaced the handler while the rebuild
		// waited: the old handler has no owner left, so stop it rather than
		// leave it reconnecting in the background.
		stale.Stop()
		return true
	}
	if mch.meshsyncDeploymentMode != connections.MeshsyncDeploymentModeOperator {
		// The connection left operator mode while waiting for the replacement;
		// do not roll back an operator handler or emit a broker-changed event.
		stale.Stop()
		return true
	}
	refreshTarget := target
	if replacementTarget != nil {
		refreshTarget = replacementTarget
	}
	k8scontext = mch.brokerTargetContext(refreshTarget)
	if !replacement.IsConnected() {
		// The replacement never connected - the broker rejected its token, or
		// its endpoint never came up. Discard it and keep the old handler and
		// its supervisor, so the next tick retries the rebuild instead of the
		// connection staying down until a restart or another token change.
		mch.log.Warnf("Rebuilt MeshSync data connection for Kubernetes context (%s) did not connect within %s; keeping the previous connection", k8scontext.ID, wait)
		replacement.Stop()
		if replacementTarget != nil {
			replacementTarget.halt()
		}
		stale.ResumeSubscriptions()
		mch.restoreMeshsyncHandlerLocked(prev, replacementContextID, target)
		return false
	}
	// Only a rebuild that actually replaced the handler announces itself:
	// announcing before the reattach repeats the event on every retry tick
	// while the rebuild keeps failing, and resetting the flag then would
	// re-emit the connected event for the stale handler.
	mch.emitEvent("Meshery Broker changed; reconnecting MeshSync", events.Informational, map[string]any{
		"k8sContextID":   k8scontext.ID,
		"k8sContextName": k8scontext.Name,
		"connectionID":   k8scontext.ConnectionID,
		"brokerEndpoint": endpoint,
	}, target.userID)
	mch.meshsyncConnectedEventEmitted.Store(false)
	// The replacement is connected, so emit its connected event now instead of
	// waiting for a later reconcile call to notice it.
	mch.emitMeshsyncConnectedEventLocked(k8scontext, target.userID)
	target.halt()
	stale.Stop()
	return true
}
