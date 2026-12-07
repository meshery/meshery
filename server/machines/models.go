package machines

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/schemas/models/core"
	"gorm.io/gorm"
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

	// ConnectionCreatedAt binds a tracked local machine to its original row.
	// It is set before the instance is published in the tracker.
	ConnectionCreatedAt *time.Time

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
	// models.ConditionUnreachable), and the Discovery that later moves it out of
	// NOTFOUND resolves that condition. Empty leaves the machine's events
	// uncorrelated.
	ConditionComponent string
}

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

// PriorStatusFrom returns the status saved before a status-change request.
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

// discoveryManagedStatuses are the stored statuses a background Discovery
// may move a connection out of. They are the statuses
// connections.ShouldConnectionBeManaged lists (discovered, registered,
// connected, not found): the statuses a background process is allowed to
// manage. A connection the user has moved to disconnected, deleted or
// ignored — or put in maintenance — is not one of them, so a Discovery
// that completes after such a move must not write its state back over
// the user's change (issue #23248).
var discoveryManagedStatuses = []connections.ConnectionStatus{
	connections.DISCOVERED,
	connections.REGISTERED,
	connections.CONNECTED,
	connections.NOTFOUND,
}

// SendEvent returns events.Event and error. The func invoking SendEvent should handle the error and publish the event.
// Wherever possible use the userID and systemID from context as the events can be created from other comps or actors and not only user actors.
// In cases when the event is received as part of some other event and not explicitly created by an actor, use the userID and systemID of the actor who initially invoked the machine.
func (sm *StateMachine) SendEvent(ctx context.Context, eventType EventType, payload interface{}) (*events.Event, error) {
	return sm.SendObservedEvent(ctx, eventType, payload, nil)
}

func (sm *StateMachine) SendObservedEvent(ctx context.Context, eventType EventType, payload interface{}, expected *connections.Connection) (*events.Event, error) {
	return sm.sendEvent(ctx, eventType, payload, true, expected, nil)
}

func (sm *StateMachine) SendQueuedEvent(ctx context.Context, eventType EventType, expected *connections.Connection) (*events.Event, error) {
	if _, local := sm.Provider.(*models.DefaultLocalProvider); local {
		return sm.SendObservedEvent(ctx, eventType, nil, expected)
	}
	return sm.SendEvent(ctx, eventType, nil)
}

func (sm *StateMachine) SendDiscovery(ctx context.Context, expected *connections.Connection) (*events.Event, *connections.Connection, error) {
	var committed *connections.Connection
	event, err := sm.sendEvent(ctx, Discovery, nil, true, expected, &committed)
	return event, committed, err
}

type manualDiscoveryKey struct{}

func (sm *StateMachine) SendManualDiscovery(ctx context.Context, expected *connections.Connection) (*events.Event, *connections.Connection, error) {
	return sm.SendDiscovery(context.WithValue(ctx, manualDiscoveryKey{}, true), expected)
}

func (sm *StateMachine) RunDeleteTeardown(ctx context.Context, retired *connections.Connection, hardDelete bool, retirementCurrent func() (bool, error)) (*events.Event, bool, error) {
	sm.mx.Lock()
	defer sm.mx.Unlock()
	defer models.LockConnectionTransition(sm.ID)()
	if current, err := retirementCurrent(); err != nil || !current {
		return nil, false, err
	}
	var event *events.Event
	teardown := func() error {
		var err error
		event, err = sm.sendEventLocked(ctx, Delete, nil, false, nil, nil)
		return err
	}
	if !hardDelete {
		provider := sm.Provider.(*models.DefaultLocalProvider)
		ran, err := provider.ConnectionPersister.RunKubernetesRetirement(retired, teardown)
		return event, ran, err
	}
	err := teardown()
	return event, true, err
}

type connectionTransitionKey struct{}

type LocalConnectionTransition struct {
	Observed   *connections.Connection
	K8sContext *models.K8sContext
	effects    []func(*connections.Connection)
}

func ConnectionTransition(ctx context.Context) *LocalConnectionTransition {
	transition, _ := ctx.Value(connectionTransitionKey{}).(*LocalConnectionTransition)
	return transition
}

func AfterConnectionTransition(ctx context.Context, effect func(*connections.Connection)) {
	if transition := ConnectionTransition(ctx); transition != nil {
		transition.effects = append(transition.effects, effect)
		return
	}
	effect(nil)
}

func CheckConnectionTransition(ctx context.Context) error {
	transition := ConnectionTransition(ctx)
	if transition == nil {
		return nil
	}
	observed := transition.Observed
	provider := ctx.Value(models.ProviderCtxKey).(*models.DefaultLocalProvider)
	current, err := provider.ConnectionPersister.GetConnection(observed.ID, "")
	if err != nil {
		return err
	}
	if !models.SameConnectionTransition(current, observed) {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (sm *StateMachine) sendEvent(ctx context.Context, eventType EventType, payload interface{}, persistStatus bool, expected *connections.Connection, discoveryResult **connections.Connection) (*events.Event, error) {
	sm.mx.Lock()
	defer sm.mx.Unlock()
	return sm.sendEventLocked(ctx, eventType, payload, persistStatus, expected, discoveryResult)
}

func (sm *StateMachine) sendEventLocked(ctx context.Context, eventType EventType, payload interface{}, persistStatus bool, expected *connections.Connection, discoveryResult **connections.Connection) (*events.Event, error) {
	userUUID, systemID := ResolveUserAndSystemID(ctx)
	ctx = context.WithValue(ctx, models.ProviderCtxKey, sm.Provider)
	var event *events.Event
	token, _ := ctx.Value(models.TokenCtxKey).(string)
	statusReadFailure := func(err error) (*events.Event, error) {
		return events.NewEvent().WithDescription(fmt.Sprintf("Failed to retrieve the connection with id %s to update status.", sm.ID)).WithSeverity(events.Error).WithMetadata(map[string]interface{}{"error": err}).FromSystem(systemID).FromOwner(userUUID).ActedUpon(sm.ID).WithCategory("connection").WithAction("update").Build(), err
	}
	originalEventType := eventType
	localProvider, local := sm.Provider.(*models.DefaultLocalProvider)
	localDiscovery := local && originalEventType == Discovery
	backgroundDiscovery := localDiscovery && ctx.Value(manualDiscoveryKey{}) == nil
	localKubernetes := local && (sm.Name == "kubernetes" || localDiscovery)
	var connection *connections.Connection
	var transition *LocalConnectionTransition
	if persistStatus && local && (expected != nil || (localKubernetes && originalEventType != Exit)) {
		var statusCode int
		var err error
		connection, statusCode, err = sm.Provider.GetConnectionByID(token, sm.ID)
		if statusCode == http.StatusNotFound {
			if expected == nil && !localDiscovery {
				return statusReadFailure(err)
			}
			return nil, nil
		}
		if err != nil {
			return statusReadFailure(err)
		}
		if connection == nil ||
			(localKubernetes && connection.Status == connections.DELETED) ||
			(localDiscovery && connection.Status != "" && !connections.ShouldConnectionBeManaged(*connection)) ||
			(expected != nil && !models.SameConnectionTransition(connection, expected)) ||
			(sm.ConnectionCreatedAt != nil && !connection.CreatedAt.Equal(*sm.ConnectionCreatedAt)) {
			if expected == nil && !localDiscovery {
				return statusReadFailure(ErrConnectionNotFound(sm.ID.String()))
			}
			return nil, nil
		}
		if localKubernetes {
			if backgroundDiscovery {
				unlock := models.LockConnectionTransition(sm.ID)
				pending := localProvider.ConnectionPersister.KubernetesRecoveryPending(connection)
				unlock()
				if pending {
					return nil, nil
				}
			}
			transition = &LocalConnectionTransition{Observed: connection}
			ctx = context.WithValue(ctx, connectionTransitionKey{}, transition)
		}
	}

	// invalidTransitionEvent builds the Error event for a fatal transition
	// error. It must be constructed at the failure site — not once up front —
	// because eventType is reassigned inside the loop (an action may emit a
	// follow-up event), and the description has to name the event that actually
	// failed, not the one the caller originally sent.
	invalidTransitionEvent := func(failedEventType EventType, err error) *events.Event {
		return events.NewEvent().WithDescription(fmt.Sprintf("Invalid status change requested to %s for connection type %s.", failedEventType, sm.Name)).ActedUpon(sm.ID).FromOwner(userUUID).FromSystem(systemID).WithSeverity(events.Error).WithMetadata(map[string]interface{}{"error": err}).Build()
	}

	// failureErr and failureEvent capture the FIRST genuine failure inside the
	// transition loop, together with the Error event built for it. Two sources:
	//
	//  1. A state's entry/execute action returning a non-nil error. A failing
	//     action may return a non-NoOp "recovery" event (e.g. NotFound) instead
	//     of NoOp, so the loop does not early-return; it transitions onward and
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
	var failureObservedAt time.Time
	recordFailure := func(err error, event *events.Event) {
		if failureErr == nil {
			if localDiscovery {
				failureObservedAt = time.Now().UTC()
			}
			failureErr = err
			failureEvent = event
		}
	}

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
	if localDiscovery {
		sm.CurrentState = InitialState
	}
	startState := sm.CurrentState
	var discoveryObservedAt time.Time

	for eventType != NoOp {
		if localDiscovery && (eventType == Register || eventType == Connect) {
			if err := CheckConnectionTransition(ctx); err != nil {
				recordFailure(err, invalidTransitionEvent(eventType, err))
				haltedWithoutTransition = true
				break
			}
		}
		nextState, err := sm.getNextState(eventType)
		if err != nil {
			event = invalidTransitionEvent(eventType, err)
			recordFailure(err, event)
			sm.Log.Error(err)
			sm.Log.Debug(event)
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
			if sm.CurrentState == startState {
				haltedWithoutTransition = true
			}
			break
		}

		sm.Log.Debugf("%s: transitioning to next state: %s", sm.Name, nextState)

		// next state to transition
		state, ok := sm.States[nextState]
		if !ok || state.Action == nil {
			err = ErrInvalidTransition(sm.CurrentState, nextState)
			event = invalidTransitionEvent(eventType, err)
			recordFailure(err, event)
			sm.Log.Error(err)
			sm.Log.Debug(event)
			// Same halt as above: the machine never advanced into
			// nextState, so there is no new state to persist — unless an
			// earlier iteration already advanced it.
			if sm.CurrentState == startState {
				haltedWithoutTransition = true
			}
			break
		}

		// Execute exit actions before entering new state.
		action := sm.States[sm.CurrentState].Action
		if action != nil {
			_, event, err = action.ExecuteOnExit(ctx, sm.Context, nil)
			if err != nil {
				recordFailure(err, event)
				sm.Log.Error(err)
				sm.Log.Debug(event)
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
				recordFailure(err, event)
				sm.Log.Error(err)
				sm.Log.Debug(event)
				if eventType == NoOp {
					haltedWithoutTransition = true
					break
				}
			} else {
				eventType, event, err = state.Action.Execute(ctx, sm.Context, payload)
				if localDiscovery && nextState == DISCOVERED && err == nil {
					discoveryObservedAt = time.Now().UTC()
				}

				sm.Log.Debugf("%s: inside action executed, event emitted %v", sm.Name, eventType)
				if err != nil {
					recordFailure(err, event)
					sm.Log.Error(err)
					sm.Log.Debug(event)
					if eventType == NoOp {
						haltedWithoutTransition = true
						break
					}

				}
			}
		}

		sm.PreviousState = sm.CurrentState
		sm.CurrentState = nextState
	}
	if localDiscovery && haltedWithoutTransition {
		sm.CurrentState = initialState
		sm.PreviousState = initialPreviousState
	}
	if localDiscovery && errors.Is(failureErr, gorm.ErrRecordNotFound) {
		sm.CurrentState = initialState
		sm.PreviousState = initialPreviousState
		return nil, nil
	}
	// statusChanged tracks whether this send actually moves the persisted
	// connection status. K8sFSMMiddleware re-runs discovery on EVERY request for
	// each connected context, so once failures propagate to callers a cluster
	// that stays down would emit a persisted + broadcast Error event on every
	// request (notification spam). Emitting the failure only on an actual status
	// transition de-duplicates that noise while still surfacing the first
	// failure. Defaults to true so paths without a provider (or the Exit event)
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

	// originalEventType (not eventType) is compared against Exit here: by the
	// time the loop finishes, eventType has been overwritten to NoOp, so the
	// caller's intent is only visible in the captured original. A halt without
	// transition skips this block too: nothing advanced, so nothing to persist.
	if persistStatus && sm.Provider != nil && originalEventType != Exit && !haltedWithoutTransition {
		// Roll back in-memory state to the pre-transition state so the machine
		// does not claim a state that failed to persist to the database. Rollback
		// does not undo side effects of actions that already ran. A retry re-runs
		// them, so transition actions must be idempotent. Compensation hooks are
		// out of scope here.
		rollback := func() {
			sm.CurrentState = initialState
			sm.PreviousState = initialPreviousState
		}

		if connection == nil {
			var err error
			connection, _, err = sm.Provider.GetConnectionByID(token, sm.ID)
			if err != nil {
				rollback()
				return statusReadFailure(err)
			}
		}

		// Defensive guard: a provider that reports no error but hands back a nil
		// connection would panic on the field access below. Treat it as a
		// retrieval failure so the caller sees an error instead of a crash.
		if connection == nil {
			rollback()
			return statusReadFailure(ErrConnectionNotFound(sm.ID.String()))
		}

		// Compare the currently persisted status against the state the machine
		// settled in. Only an actual change should produce a user-facing failure
		// event (see statusChanged above).
		statusChanged = connection.Status != connections.ConnectionStatus(sm.CurrentState)
		persistedStatus = connection.Status
		persistedStatusKnown = true

		targetState := sm.CurrentState

		if (local && expected != nil) || originalEventType == Discovery || localKubernetes {
			if local {
				defer models.LockConnectionTransition(sm.ID)()
			}
			if backgroundDiscovery && localProvider.ConnectionPersister.KubernetesRecoveryPending(connection) {
				rollback()
				return nil, nil
			}
			var applied bool
			var updated *connections.Connection
			var uerr error
			if localDiscovery && transition.K8sContext != nil {
				applied, updated, uerr = localProvider.CommitDiscoveredK8sConnection(
					connection, connections.ConnectionStatus(targetState), *transition.K8sContext)
			} else if local {
				applied, updated, uerr = localProvider.ConnectionPersister.UpdateConnectionInstanceStatusIf(
					connection, connections.ConnectionStatus(targetState), localDiscovery)
			} else {
				applied, updated, uerr = sm.Provider.UpdateConnectionStatusIf(token, sm.ID, discoveryManagedStatuses, connections.ConnectionStatus(targetState))
			}
			if localDiscovery && errors.Is(uerr, gorm.ErrRecordNotFound) {
				rollback()
				return nil, nil
			}
			if uerr != nil {
				// An update error can be an ambiguous write (e.g. the
				// database write succeeded, but a post-write read-back or
				// response failed). Reconcile the persisted status before
				// rolling back in-memory state, as below: if the database
				// already reflects targetState, keep in-memory state
				// aligned with the database rather than rolling back.
				var reconciled *connections.Connection
				if !local {
					var getErr error
					reconciled, _, getErr = sm.Provider.GetConnectionByID(token, sm.ID)
					if getErr != nil {
						reconciled = nil
					}
				}
				if reconciled == nil || reconciled.Status != connections.ConnectionStatus(targetState) {
					rollback()
					return events.NewEvent().WithDescription(fmt.Sprintf("Operation succeeded but failed to update the status of the connection to %s.", targetState)).WithSeverity(events.Error).WithMetadata(map[string]interface{}{"error": uerr}).FromSystem(systemID).FromOwner(userUUID).ActedUpon(sm.ID).WithCategory("connection").WithAction("update").Build(), uerr
				}
				sm.Log.Debugf("%s: update reported error (%v) but database persisted target state %s", sm.Name, uerr, targetState)
				connection = reconciled
			} else if !applied {
				rollback()
				if expected == nil && originalEventType != Discovery {
					return statusReadFailure(ErrConnectionNotFound(sm.ID.String()))
				}
				return nil, nil
			} else {
				connection = updated
				if transition != nil {
					for _, effect := range transition.effects {
						effect(updated)
					}
				}
				if localDiscovery && discoveryResult != nil {
					*discoveryResult = updated
				}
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

			var err error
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
		// De-duplicate ONLY the background discovery path. K8sFSMMiddleware
		// re-runs SendEvent(Discovery) on every request, so a cluster that stays
		// down must not re-emit an Error event once its status is already the
		// recovery state. User-initiated events (Register, Connect, ...) always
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
		if originalEventType == Discovery {
			if sm.CurrentState == NOTFOUND && (statusChanged || persistedStatusKnown) {
				if key := sm.conditionKey(models.ConditionUnreachable); key != "" {
					if localDiscovery {
						failureEvent.ActedUpon = sm.ID
						if failureEvent.LastSeenAt == nil {
							failureEvent.LastSeenAt = &failureObservedAt
						}
					}
					failureEvent.CorrelationKey = &key
					if !statusChanged {
						return failureEvent, nil
					}
				}
			}
			if !statusChanged {
				return nil, nil
			}
		}
		return failureEvent, failureErr
	}

	// The action func only emits event when an error occurs.
	// If "event" is nil, it indicates actions were execeuted successfully, hence send an confirmation that request was processed successsfully.
	if event == nil {
		event = events.NewEvent().WithDescription(fmt.Sprintf("%s connection changed to %s", sm.Name, sm.CurrentState)).FromSystem(systemID).FromOwner(userUUID).ActedUpon(sm.ID).WithCategory("connection").WithAction("update").WithMetadata(map[string]interface{}{
			"previousStatus": sm.PreviousState,
			"currentStatus":  sm.CurrentState,
		}).WithSeverity(events.Informational).Build()
		if localDiscovery {
			event.CreatedAt = discoveryObservedAt
		}
	}

	// A successful send that moves the connection out of NOTFOUND clears its
	// unreachable condition, so the event announcing the change is the
	// condition's resolution (the contract's resolution convention: the
	// condition's key and category, resolvedAt, and a success severity and
	// description saying what cleared). The change can come from a background Discovery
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
	if !local && leftNotFound && sm.CurrentState != NOTFOUND {
		if key := sm.conditionKey(models.ConditionUnreachable); key != "" {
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
