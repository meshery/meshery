package machines

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/schemas/models/core"
)

const (
	Discovery  EventType = "discovery"
	Register   EventType = "register"
	Connect    EventType = "connect"
	Disconnect EventType = "disconnect"
	Ignore     EventType = "ignore"
	NotFound   EventType = "not found"
	Delete     EventType = "delete"
	NoOp       EventType = "noop"
	Exit       EventType = "exit"
	Halt       EventType = "halt"

	DISCOVERED   StateType = "discovered"
	REGISTERED   StateType = "registered"
	CONNECTED    StateType = "connected"
	IGNORED      StateType = "ignored"
	MAINTENANCE  StateType = "maintenance"
	DISCONNECTED StateType = "disconnected"
	DELETED      StateType = "deleted"
	NOTFOUND     StateType = "not found"

	Init EventType = "initialize"
)

var (
	DefaultState StateType = ""
	InitialState StateType = "initialized"
)

type Payload struct {
	Connection connections.Connection
	Credential models.Credential
}

// EventType represents an event in the system/machine.
type EventType string

// Events represents the mapping between an event and the next state in the event's response.
type Events map[EventType]StateType

type StateMachine struct {
	// ID to trace the events originated from the machine, also used in logs
	ID core.Uuid

	UserID core.Uuid

	// Given name for the machine, used in logs to track issues
	Name string

	// Configuration of states managed by the machine
	States States

	// Represent the previous state of the machine
	PreviousState StateType

	// The current state of the machine
	CurrentState StateType

	// The initial state at which machine gets initialized
	InitialState StateType

	// Machine specific parameters/context.
	// Provided at initialization of the machine.
	Context interface{}

	mx sync.RWMutex

	Log logger.Handler

	Provider models.Provider

	// ConditionComponent opts the machine's connection into condition
	// correlation (meshery/schemas event correlation contract): when set, a
	// background Discovery failure that moves the connection to NOTFOUND
	// reports the condition models.ConditionKey(ConditionComponent, ID,
	// ConditionUnreachable), and the Discovery that later moves it out of
	// NOTFOUND resolves that condition. Empty leaves the machine's events
	// uncorrelated.
	ConditionComponent string
}

// ConditionUnreachable is the condition a connection is in while background
// Discovery cannot reach it and its status is NOTFOUND.
const ConditionUnreachable = models.KubernetesUnreachableCondition

type priorStatusCtxKey struct{}

// WithPriorStatus returns ctx naming status as the connection's status before
// the request that drives SendEvent changed it. A request that saves a new
// status and then drives the machine (a manual reconnect, a delete through the
// status API) passes it, so SendEvent can tell that the connection left
// NOTFOUND and resolve its unreachable condition: the status SendEvent reads
// is already the new one.
func WithPriorStatus(ctx context.Context, status connections.ConnectionStatus) context.Context {
	return context.WithValue(ctx, priorStatusCtxKey{}, status)
}

// PriorStatusFrom returns the pre-update connection status attached to ctx
// via WithPriorStatus, if present.
func PriorStatusFrom(ctx context.Context) (connections.ConnectionStatus, bool) {
	status, ok := ctx.Value(priorStatusCtxKey{}).(connections.ConnectionStatus)
	return status, ok && status != ""
}

// IsRecurrence reports whether what SendEvent returned is a Recurrence: a
// repeat of a failure that left the connection in an open condition. It comes
// back without an error, carrying the condition's correlationKey and no
// resolvedAt, and the caller persists it, so the condition's occurrenceCount
// and lastSeenAt grow, without broadcasting it: the user was already told. No
// other event SendEvent returns without an error carries an open condition's
// key.
func IsRecurrence(event *events.Event, err error) bool {
	return err == nil && event != nil && event.CorrelationKey != nil && *event.CorrelationKey != "" && event.ResolvedAt == nil
}

// conditionKey returns the correlationKey of the named condition of the
// machine's connection, or "" when the machine does not take part in condition
// correlation or has no connection id.
func (sm *StateMachine) conditionKey(condition string) string {
	if sm.ConditionComponent == "" || sm.ID.IsNil() {
		return ""
	}
	return models.ConditionKey(sm.ConditionComponent, sm.ID.String(), condition)
}

func (sm *StateMachine) AssignProvider(provider models.Provider) *StateMachine {
	sm.Provider = provider
	return sm
}

func (sm *StateMachine) Start(ctx context.Context, machinectx interface{}, log logger.Handler, init connections.InitFunc) (*events.Event, error) {
	var mCtx interface{}
	var event *events.Event
	var err error
	if init != nil {
		mCtx, event, err = init(ctx, machinectx, log)
		if err != nil {
			return event, err
		}
	}
	sm.Context = mCtx
	return nil, nil
}

func (sm *StateMachine) ResetState() {
	sm.mx.Lock()
	defer sm.mx.Unlock()

	sm.CurrentState = InitialState
}

// GetCurrentState returns the machine's current state under the read lock.
func (sm *StateMachine) GetCurrentState() StateType {
	sm.mx.RLock()
	defer sm.mx.RUnlock()

	return sm.CurrentState
}

// SyncStateIfIn transitions CurrentState to target only when CurrentState is
// currently one of fromStates, without running state actions or clobbering
// user-driven states such as DISCONNECTED, IGNORED, or DELETED.
func (sm *StateMachine) SyncStateIfIn(fromStates []StateType, target StateType, admit ...func(StateType) bool) bool {
	sm.mx.Lock()
	defer sm.mx.Unlock()

	for _, s := range fromStates {
		if sm.CurrentState == s {
			for _, check := range admit {
				if !check(sm.CurrentState) {
					return false
				}
			}
			if sm.CurrentState != target {
				sm.PreviousState = sm.CurrentState
				sm.CurrentState = target
			}
			return true
		}
	}
	return false
}

// UpdateContext atomically replaces the machine's stored context. It runs
// update under the machine lock, so no transition in flight can observe a
// half-updated context; returning the current context leaves it unchanged.
// Callers use it to refresh connection material (for example a rotated
// credential) on a machine that was created with older material, without
// re-creating the machine.
func (sm *StateMachine) UpdateContext(update func(oldCtx interface{}) interface{}) {
	sm.mx.Lock()
	defer sm.mx.Unlock()

	sm.Context = update(sm.Context)
}

// GetContext returns the machine's stored context under the machine lock.
// Readers outside SendEvent must use it instead of reading sm.Context
// directly: UpdateContext writes the field under the same lock, so an
// unlocked read would race a concurrent refresh.
func (sm *StateMachine) GetContext() interface{} {
	sm.mx.Lock()
	defer sm.mx.Unlock()

	return sm.Context
}

func (sm *StateMachine) getNextState(event EventType) (StateType, error) {
	state, ok := sm.States[sm.CurrentState]
	sm.Log.Debug("inside getNextState: ", event, ok)
	if ok {
		events := state.Events
		if events != nil {
			nextState, ok := events[event]
			if ok {
				sm.Log.Debug("next state: ", nextState)
				return nextState, nil
			}
		}
	}
	return DefaultState, ErrInvalidTransitionEvent(sm.CurrentState, event)
}

// ResolveUserAndSystemID safely retrieves the user and system ID from ctx.
// If either is missing or nil, it defaults to a zero-value UUID (uuid.Nil).
func ResolveUserAndSystemID(ctx context.Context) (core.Uuid, core.Uuid) {
	var userUUID core.Uuid
	if user, ok := ctx.Value(models.UserCtxKey).(*models.User); ok && user != nil {
		userUUID = user.ID
	}
	var systemID core.Uuid
	if sysID, ok := ctx.Value(models.SystemIDKey).(*core.Uuid); ok && sysID != nil {
		systemID = *sysID
	}
	return userUUID, systemID
}

// discoveryManagedStatuses are the stored statuses a background probe or
// Discovery may move a connection out of. They are the statuses
// connections.ShouldConnectionBeManaged lists (discovered, registered,
// connected, not found): the statuses a background process is allowed to
// manage. A connection the user has moved to disconnected, deleted or
// ignored — or put in maintenance — is not one of them, so a background
// probe that completes after such a move must not write its state back over
// the user's change (issue #23248).
var discoveryManagedStatuses = []connections.ConnectionStatus{
	connections.DISCOVERED,
	connections.REGISTERED,
	connections.CONNECTED,
	connections.NOTFOUND,
}

// IsDiscoveryManagedStatus reports whether status is in discoveryManagedStatuses.
func IsDiscoveryManagedStatus(status connections.ConnectionStatus) bool {
	for _, s := range discoveryManagedStatuses {
		if status == s {
			return true
		}
	}
	return false
}

// ErrAutoRegistrationSkipped reports that a background auto-registration
// Register/Connect was not applied because the stored status left the
// managed set (for example the user deleted the connection) before the
// conditional write-back. Callers must not run success effects (deleting
// the MeshSync resource, publishing "Auto Registered") for it. A
// background Discovery that is skipped this way still reports no event
// and no error, as before.
var ErrAutoRegistrationSkipped = errors.New("auto-registration skipped: stored connection status is no longer managed")

// autoRegisterManagedStatuses are the stored statuses a background
// auto-registration Register/Connect may move a connection out of: every
// status except deleted, including the empty status an explicit
// re-creation with an omitted status stores. Rediscovery reconnecting a disconnected or
// ignored connection keeps working as before, but a delete landing
// between the auto-registration precheck and this write-back (status
// "deleted" from the Connections table, deleted_at unset) must not be
// overwritten back to registered/connected.
var autoRegisterManagedStatuses = []connections.ConnectionStatus{
	"",
	connections.DISCOVERED,
	connections.REGISTERED,
	connections.CONNECTED,
	connections.IGNORED,
	connections.MAINTENANCE,
	connections.DISCONNECTED,
	connections.NOTFOUND,
}

type autoRegistrationCtxKey struct{}

// WithAutoRegistration marks ctx as background auto-registration
// (rediscovery), so its Register/Connect write-back is conditional on
// the stored status not having become deleted in the meantime. A
// user-initiated Connect carries no mark and keeps the unconditional
// write, so explicit reactivation still works.
func WithAutoRegistration(ctx context.Context) context.Context {
	return context.WithValue(ctx, autoRegistrationCtxKey{}, true)
}

func isAutoRegistration(ctx context.Context) bool {
	marked, _ := ctx.Value(autoRegistrationCtxKey{}).(bool)
	return marked
}

type backgroundDiscoveryCtxKey struct{}

func IsBackgroundDiscovery(ctx context.Context) bool {
	isDiscovery, _ := ctx.Value(backgroundDiscoveryCtxKey{}).(bool)
	return isDiscovery
}

// SendEvent returns events.Event and error. The func invoking SendEvent should handle the error and publish the event.
// Wherever possible use the userID and systemID from context as the events can be created from other comps or actors and not only user actors.
// In cases when the event is received as part of some other event and not explicitly created by an actor, use the userID and systemID of the actor who initially invoked the machine.
func (sm *StateMachine) SendEvent(ctx context.Context, eventType EventType, payload interface{}) (*events.Event, error) {
	userUUID, systemID := ResolveUserAndSystemID(ctx)
	ctx = context.WithValue(ctx, models.ProviderCtxKey, sm.Provider)
	sm.mx.Lock()
	defer sm.mx.Unlock()
	var event *events.Event

	// invalidTransitionEvent builds the Error event for a fatal transition
	// error. It must be constructed at the failure site — not once up front —
	// because eventType is reassigned inside the loop (an action may emit a
	// follow-up event), and the description has to name the event that actually
	// failed, not the one the caller originally sent.
	invalidTransitionEvent := func(failedEventType EventType, err error) *events.Event {
		return events.NewEvent().WithDescription(fmt.Sprintf("Invalid status change requested to %s for connection type %s.", failedEventType, sm.Name)).ActedUpon(sm.ID).FromOwner(userUUID).FromSystem(systemID).WithSeverity(events.Error).WithMetadata(map[string]interface{}{"error": err}).Build()
	}

	// Actions can replace eventType. Keep the caller's event for the status
	// update and for failure de-duplication on background Discovery.
	originalEventType := eventType
	ctx = context.WithValue(ctx, backgroundDiscoveryCtxKey{}, originalEventType == Discovery)

	// failureErr and failureEvent capture the FIRST genuine failure inside the
	// transition loop, together with the Error event built for it. Two sources:
	//
	//  1. A state's entry/execute action returning a non-nil error. A failing
	//     action may return a recovery event such as NotFound. In that case
	//     the loop transitions onward and
	//     the recovery state's exit/entry/execute actions then reassign "event"
	//     (frequently to nil). That previously masked the original failure and
	//     made SendEvent return an Informational "success" with a nil error, so
	//     every caller that gates on "if err != nil" persisted/published nothing
	//     for real connection failures.
	//  2. A fatal transition error — getNextState finding no edge for the event,
	//     or the target state missing/having no action. These "break" out of the
	//     loop; without capture they would likewise fall through to the success
	//     path and return a nil error, silently dropping the Error event.
	//
	// First failure wins: a transition error that follows a captured action
	// failure (e.g. a recovery event with no edge in the graph) must not replace
	// the more informative original failure. Capturing here — and returning after
	// the status update — makes the failure reach callers.
	//
	// NOTE: "err" below is declared with ":=" inside the for-block, so it is
	// scoped to the loop and unavailable after it; the terminal return MUST rely
	// on the captured values, never on loop state.
	var failureErr error
	var failureEvent *events.Event

	// haltedWithoutTransition records that the machine aborted before advancing:
	// it errored but never reached a new state, so there is no transition and
	// nothing to persist. Two paths set it — an action failing while reporting
	// NoOp (an error with no recovery event), and an exit action failing before
	// entry. Unlike a recovery-event failure (which converges on a persisted
	// state, e.g. NOTFOUND, that the de-dup below keys off), neither path ever
	// reaches a persisted status. Both used to return inline, bypassing that
	// de-dup, so a permanently broken connection — e.g. one whose machine context
	// never initialized, failing GetMachineCtx on every Discovery — re-persisted
	// and re-broadcast a fresh Error event to the user on every single background
	// re-drive (issue #20818). Route them through the same de-dup instead: skip
	// the status write (there is no new state, and writing the un-advanced
	// CurrentState would corrupt the persisted status) and treat it as no-change
	// so the repeated background failure is suppressed.
	haltedWithoutTransition := false

	initialState := sm.CurrentState
	initialPreviousState := sm.PreviousState

	for eventType != NoOp && eventType != Exit && eventType != Halt {
		nextState, err := sm.getNextState(eventType)
		if err != nil {
			sm.Log.Error(err)
			event = invalidTransitionEvent(eventType, err)
			sm.Log.Debug(event)
			if failureErr == nil {
				failureErr = err
				failureEvent = event
			}
			// No transition advanced, so the status block below must not
			// write the un-advanced CurrentState (e.g. "initialized") into
			// the stored status: that would corrupt it, and — now that a
			// background Discovery writes only while the stored status is
			// one it may manage (issue #23248) — a corrupted stored status
			// would make every later Discovery refuse, silently stranding
			// the connection. The failure itself still propagates below.
			// The machine may have advanced in an earlier iteration before
			// this mid-loop error (a transition error after a successful
			// step): then there IS a new state to persist, so the flag is
			// set only when nothing advanced at all.
			if sm.CurrentState == initialState {
				haltedWithoutTransition = true
			}
			break
		}

		sm.Log.Debugf("%s: transitioning to next state: %s", sm.Name, nextState)

		// next state to transition
		state, ok := sm.States[nextState]
		if !ok || state.Action == nil {
			err = ErrInvalidTransition(sm.CurrentState, nextState)
			sm.Log.Error(err)
			event = invalidTransitionEvent(eventType, err)
			sm.Log.Debug(event)
			if failureErr == nil {
				failureErr = err
				failureEvent = event
			}
			// Same halt as above: the machine never advanced into
			// nextState, so there is no new state to persist — unless an
			// earlier iteration already advanced it.
			if sm.CurrentState == initialState {
				haltedWithoutTransition = true
			}
			break
		}

		// Execute exit actions before entering new state.
		action := sm.States[sm.CurrentState].Action
		if action != nil {
			_, event, err = action.ExecuteOnExit(ctx, sm.Context, nil)
			if err != nil {
				sm.Log.Error(err)
				sm.Log.Debug(event)
				if failureErr == nil {
					failureErr = err
					failureEvent = event
				}
				// An exit action failing aborts the transition before the machine
				// advances — the same "halted without transitioning" shape as a NoOp
				// halt, so it takes the same route rather than returning inline.
				// Returning inline here would bypass the de-dup below (re-spamming
				// the user on a repeatedly re-driven background Discovery) and could
				// hand callers a nil event alongside a non-nil error: every
				// ExecuteOnExit in the tree returns a nil event, and callers such as
				// K8sFSMMiddleware dereference (*event) whenever the error is
				// non-nil. The terminal failureEvent fallback below guarantees a
				// non-nil event instead.
				haltedWithoutTransition = true
				break
			}
		}

		if state.Action != nil {
			// Execute entry actions for the state entered.
			eventType, event, err = state.Action.ExecuteOnEntry(ctx, sm.Context, nil)
			sm.Log.Debugf("%s: entry action executed, event emitted %v", sm.Name, eventType)

			if err != nil {
				sm.Log.Error(err)
				sm.Log.Debug(event)
				if failureErr == nil {
					failureErr = err
					failureEvent = event
				}
				if eventType == NoOp || eventType == Halt {
					haltedWithoutTransition = true
					break
				}
			} else if eventType == Halt {
				haltedWithoutTransition = true
				break
			} else {
				eventType, event, err = state.Action.Execute(ctx, sm.Context, payload)

				sm.Log.Debugf("%s: inside action executed, event emitted %v", sm.Name, eventType)
				if err != nil {
					sm.Log.Error(err)
					sm.Log.Debug(event)
					if failureErr == nil {
						failureErr = err
						failureEvent = event
					}
					if eventType == NoOp || eventType == Halt {
						haltedWithoutTransition = true
						break
					}

				} else if eventType == Halt {
					haltedWithoutTransition = true
					break
				}
			}
		}

		sm.PreviousState = sm.CurrentState
		sm.CurrentState = nextState
	}

	// When an action halts with NoOp+err (or ExecuteOnExit fails) after earlier
	// hops in the same send already moved CurrentState (for example
	// InitialState -> DISCOVERED -> REGISTERED before ConnectAction fails its
	// precheck), roll back to initialState/initialPreviousState so the machine is
	// not stranded in an intermediate state lacking follow-up edges like Disconnect.
	if haltedWithoutTransition {
		sm.CurrentState = initialState
		sm.PreviousState = initialPreviousState
	}

	// statusChanged tracks whether this send actually moves the persisted
	// connection status. Repeated Discovery sends for a cluster that stays down
	// would otherwise emit a persisted + broadcast Error event on every attempt
	// (notification spam). Emitting the failure only on an actual status
	// transition de-duplicates that noise while still surfacing the first
	// failure. Defaults to true so paths without a provider
	// still report failures — except a halt without transition, which never
	// advanced (there is nothing to persist, and writing the un-advanced
	// CurrentState would corrupt the persisted status), so it starts unchanged so
	// the de-duplication below suppresses the repeated background failure
	// (issue #20818).
	statusChanged := !haltedWithoutTransition

	// persistedStatus is the connection status recorded before this send, when
	// the status block below read it. Condition correlation keys off it: a
	// Discovery that leaves NOTFOUND resolves the unreachable condition.
	var persistedStatus connections.ConnectionStatus
	persistedStatusKnown := false

	// A direct Exit skips the loop and has no status to write. When an action
	// ends the loop with Exit, the transition it just completed stays eligible
	// for the status write below, even if the action also returned an error.
	// A halt without transition skips this block too: nothing advanced, so
	// nothing to persist.
	if sm.Provider != nil && originalEventType != Exit && !haltedWithoutTransition {
		// Roll back in-memory state to the pre-transition state so the machine
		// does not claim a state that failed to persist to the database. Rollback
		// does not undo side effects of actions that already ran. A retry re-runs
		// them, so transition actions must be idempotent. Compensation hooks are
		// out of scope here.
		rollback := func() {
			sm.CurrentState = initialState
			sm.PreviousState = initialPreviousState
		}

		token, _ := ctx.Value(models.TokenCtxKey).(string)
		connection, _, err := sm.Provider.GetConnectionByID(token, sm.ID)

		if err != nil {
			rollback()
			return events.NewEvent().WithDescription(fmt.Sprintf("Failed to retrieve the connection with id %s to update status.", sm.ID)).WithSeverity(events.Error).WithMetadata(map[string]interface{}{"error": err}).FromSystem(systemID).FromOwner(userUUID).ActedUpon(sm.ID).WithCategory("connection").WithAction("update").Build(), err
		}

		// Defensive guard: a provider that reports no error but hands back a nil
		// connection would panic on the field access below. Treat it as a
		// retrieval failure so the caller sees an error instead of a crash.
		if connection == nil {
			rollback()
			err = ErrConnectionNotFound(sm.ID.String())
			return events.NewEvent().WithDescription(fmt.Sprintf("Failed to retrieve the connection with id %s to update status.", sm.ID)).WithSeverity(events.Error).WithMetadata(map[string]interface{}{"error": err}).FromSystem(systemID).FromOwner(userUUID).ActedUpon(sm.ID).WithCategory("connection").WithAction("update").Build(), err
		}

		// Compare the currently persisted status against the state the machine
		// settled in. Only an actual change should produce a user-facing failure
		// event (see statusChanged above).
		statusChanged = connection.Status != connections.ConnectionStatus(sm.CurrentState)
		persistedStatus = connection.Status
		persistedStatusKnown = true

		targetState := sm.CurrentState

		// A background Discovery writes its state back only while the
		// stored status is still one of the statuses a background
		// Discovery may manage. The check is part of the write itself
		// (UpdateConnectionStatusIf evaluates it atomically in the store),
		// not a separate read: a user disconnect, delete or ignore
		// landing any time before the write leaves the stored status
		// outside that set, so the write applies to zero rows instead of
		// moving the connection back to connected. A remote provider has
		// no conditional-update API, so there the read and the PUT are
		// separate calls and a disconnect landing between them can still
		// slip through; see UpdateConnectionStatusIf. Without this, the
		// disconnect's save and this send's write race freely — the
		// disconnect saves first and then drives its own SendEvent in a
		// detached goroutine, so an in-flight Discovery can overwrite
		// DISCONNECTED with CONNECTED and resolve the unreachable
		// condition for a connection the user just disconnected
		// (issue #23248). Other events keep the existing unconditional
		// write: a user-initiated action must always be able to move the
		// connection it was asked to move.
		if originalEventType == Discovery || (isAutoRegistration(ctx) && (originalEventType == Register || originalEventType == Connect)) {
			managedStatuses := discoveryManagedStatuses
			if originalEventType != Discovery {
				managedStatuses = autoRegisterManagedStatuses
			}
			applied, updated, uerr := sm.Provider.UpdateConnectionStatusIf(token, sm.ID, managedStatuses, connections.ConnectionStatus(targetState))
			if uerr != nil {
				// An update error can be an ambiguous write (e.g. the
				// database write succeeded, but a post-write read-back or
				// response failed). Reconcile the persisted status before
				// rolling back in-memory state, as below: if the database
				// already reflects targetState, keep in-memory state
				// aligned with the database rather than rolling back.
				if reconciled, _, getErr := sm.Provider.GetConnectionByID(token, sm.ID); getErr == nil && reconciled != nil && reconciled.Status == connections.ConnectionStatus(targetState) {
					sm.Log.Debugf("%s: update reported error (%v) but database persisted target state %s", sm.Name, uerr, targetState)
					connection = reconciled
				} else {
					rollback()
					return events.NewEvent().WithDescription(fmt.Sprintf("Operation succeeded but failed to update the status of the connection to %s.", targetState)).WithSeverity(events.Error).WithMetadata(map[string]interface{}{"error": uerr}).FromSystem(systemID).FromOwner(userUUID).ActedUpon(sm.ID).WithCategory("connection").WithAction("update").Build(), uerr
				}
			} else if !applied {
				// The stored status left the managed set after this send
				// read it — the user disconnected, deleted or ignored the
				// connection, or it was deleted, while this Discovery was
				// in flight. Do not overwrite that change: roll back
				// in-memory state and report nothing, so no resolution is
				// built for a connection this send did not move and the
				// reporting path drops a nil event.
				rollback()
				if originalEventType != Discovery {
					return nil, ErrAutoRegistrationSkipped
				}
				return nil, nil
			} else {
				connection = updated
			}
		} else {
			connectionPayload := &connections.ConnectionPayload{
				ID:       sm.ID,
				Kind:     connection.Kind,
				MetaData: connection.Metadata,
				Status:   connections.ConnectionStatus(targetState)}

			if connectionPayload.MetaData == nil {
				connectionPayload.MetaData = map[string]interface{}{}
			}

			connection, err = sm.Provider.UpdateConnectionById(token, connectionPayload, sm.ID.String())

			if err != nil {
				// An update error can be an ambiguous write (e.g. the database write succeeded,
				// but a post-write read-back or response failed). Reconcile the persisted status
				// before rolling back in-memory state: if the database already reflects targetState,
				// keep in-memory state aligned with the database rather than rolling back.
				if reconciled, _, getErr := sm.Provider.GetConnectionByID(token, sm.ID); getErr == nil && reconciled != nil && reconciled.Status == connections.ConnectionStatus(targetState) {
					sm.Log.Debugf("%s: update reported error (%v) but database persisted target state %s", sm.Name, err, targetState)
					connection = reconciled
				} else {
					rollback()
					return events.NewEvent().WithDescription(fmt.Sprintf("Operation succeeded but failed to update the status of the connection to %s.", targetState)).WithSeverity(events.Error).WithMetadata(map[string]interface{}{"error": err}).FromSystem(systemID).FromOwner(userUUID).ActedUpon(sm.ID).WithCategory("connection").WithAction("update").Build(), err
				}
			}
		}

		sm.Log.Debugf("%s: updated \"status\" for connection with id: %s to \"%s\"", sm.Name, connection.ID, sm.CurrentState)
	}

	// A genuine failure (action error or fatal transition error) occurred
	// earlier in the transition loop. Return its ORIGINAL Error event together
	// with the non-nil error so callers persist + broadcast it — this is the
	// core fix for failures previously masked by a later recovery transition.
	// For a recovery-event failure the connection-status update above has already
	// moved the connection to its recovery state (e.g. NOTFOUND); for a halt
	// without transition nothing advanced and statusChanged was forced false.
	// Either way, suppress the emit when the persisted status did not change, so
	// a repeatedly re-discovered down connection — or a permanently broken one
	// that halts without ever transitioning — does not spam a notification on
	// every request.
	if failureErr != nil {
		// De-duplicate ONLY the Discovery path. Repeated SendEvent(Discovery)
		// calls for a cluster that stays down must not re-emit an Error event
		// once its status is already the recovery state. User-initiated events
		// (Register, Connect, ...) always
		// propagate their failure — a manual action that fails must be reported
		// even when the persisted status does not change (e.g. it was already
		// NOTFOUND/DISCONNECTED), otherwise the request silently "succeeds".
		// Guarantee a non-nil event on the error return: callers such as the K8s
		// middleware and addK8SConfig dereference the event (*event) whenever the
		// error is non-nil. Real actions always build an Error event on failure
		// (and transition errors capture their event above), but fall back to a
		// dedicated "connection action failed" Error event so a misbehaving
		// action can never turn a surfaced failure into a nil-pointer panic.
		if failureEvent == nil {
			failureEvent = events.NewEvent().WithDescription(fmt.Sprintf("%s connection action failed.", sm.Name)).ActedUpon(sm.ID).FromOwner(userUUID).FromSystem(systemID).WithCategory("connection").WithAction("update").WithSeverity(events.Error).WithMetadata(map[string]interface{}{"error": failureErr}).Build()
		}
		if !statusChanged && originalEventType == Discovery {
			// A repeat of a failure that left the connection NOTFOUND is not
			// reported to the user again, but it is another occurrence of the
			// open unreachable condition: it is returned without an error, as
			// a Recurrence, for the caller to count without notifying.
			if persistedStatusKnown && sm.CurrentState == NOTFOUND {
				if key := sm.conditionKey(ConditionUnreachable); key != "" {
					failureEvent.ActedUpon = sm.ID
					failureEvent.CorrelationKey = &key
					observedAt := time.Now().UTC()
					failureEvent.LastSeenAt = &observedAt
					return failureEvent, nil
				}
			}
			return nil, nil
		}
		// A background Discovery failure that moved the connection to NOTFOUND
		// opens (or, when concurrent requests both saw the status change, counts
		// an occurrence of) the connection's unreachable condition. Repeats
		// that left the status unchanged are Recurrences, returned above.
		if originalEventType == Discovery && sm.CurrentState == NOTFOUND {
			if key := sm.conditionKey(ConditionUnreachable); key != "" {
				failureEvent.ActedUpon = sm.ID
				failureEvent.CorrelationKey = &key
				observedAt := time.Now().UTC()
				failureEvent.LastSeenAt = &observedAt
			}
		}
		return failureEvent, failureErr
	}

	// A clean Halt returned by an action aborted the transition before
	// advancing, so return nothing rather than synthesizing a state-change
	// confirmation event.
	if haltedWithoutTransition {
		return nil, nil
	}

	// The action func only emits event when an error occurs.
	// If "event" is nil, it indicates actions were execeuted successfully, hence send an confirmation that request was processed successsfully.
	if event == nil {
		event = events.NewEvent().WithDescription(fmt.Sprintf("%s connection changed to %s", sm.Name, sm.CurrentState)).FromSystem(systemID).FromOwner(userUUID).ActedUpon(sm.ID).WithCategory("connection").WithAction("update").WithMetadata(map[string]interface{}{
			"previousStatus": sm.PreviousState,
			"currentStatus":  sm.CurrentState,
		}).WithSeverity(events.Informational).Build()
	}

	// A successful send that moves the connection out of NOTFOUND clears its
	// unreachable condition, so the event announcing the change is the
	// condition's resolution (the contract's resolution convention: the
	// condition's key and category, resolvedAt, and a success severity and
	// description saying what cleared). It is sent only on that change, never
	// on every healthy check. The change can come from a background Discovery
	// that finds the cluster reachable again, from a manual reconnect, or from
	// deleting the connection, which retires the condition with it.
	//
	// A status-change request saves the new status before it drives the
	// machine, so the status this send read is already the new one; such a
	// request names the status the connection had with WithPriorStatus.
	var leftNotFound bool
	if prior, ok := PriorStatusFrom(ctx); ok {
		leftNotFound = prior == connections.ConnectionStatus(NOTFOUND)
	} else {
		leftNotFound = statusChanged && persistedStatusKnown && persistedStatus == connections.ConnectionStatus(NOTFOUND)
	}
	if leftNotFound && sm.CurrentState != NOTFOUND {
		if key := sm.conditionKey(ConditionUnreachable); key != "" {
			resolvedAt := time.Now().UTC()
			event.CorrelationKey = &key
			event.ResolvedAt = &resolvedAt
			event.Category = "connection"
			event.Severity = events.Success
			if sm.CurrentState == DELETED {
				event.Description = fmt.Sprintf("%s connection was deleted", sm.Name)
			} else {
				event.Description = fmt.Sprintf("%s connection is reachable again and changed to %s", sm.Name, sm.CurrentState)
			}
		}
	}

	return event, nil
}
