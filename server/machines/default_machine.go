package machines

import (
	"github.com/gofrs/uuid"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/schemas/models/core"
)

func Discovered() State {
	state := &State{}
	return *state.
		RegisterEvent(Register, REGISTERED).
		RegisterEvent(Ignore, IGNORED)
	// RegisterAction(DiscoverAction)
}

// Registered persists the connection and its credential: registering is the
// act of adding the connection, so every later transition finds it stored.
// A registered connection can register again: when connect fails (an
// unreachable endpoint, a rejected credential), the Create Connection wizard
// retries with the same id and the corrected details, which re-register it.
func Registered() State {
	state := &State{
		Action: &DefaultRegisterAction{},
	}
	return *state.
		RegisterEvent(Register, REGISTERED).
		RegisterEvent(Connect, CONNECTED).
		RegisterEvent(Ignore, IGNORED)
}

// Connected carries a no-op action so every kind can enter CONNECTED: SendEvent
// rejects a transition into a state with no action. Connecting persists
// nothing; SendEvent writes the new status to the stored connection. getMachine
// replaces it with a kind-specific verification action (grafana, prometheus).
func Connected() State {
	state := &State{
		Action: &DefaultAction{},
	}
	return *state.
		RegisterEvent(Disconnect, DISCONNECTED).
		RegisterEvent(Delete, DELETED)
}

func Disconnected() State {
	state := &State{}
	return *state.
		RegisterEvent(Connect, CONNECTED).
		RegisterEvent(Delete, DELETED)
}

func Initial() State {
	state := &State{}
	return *state.
		RegisterEvent(Discovery, DISCOVERED).
		RegisterEvent(Register, REGISTERED).
		RegisterEvent(Connect, CONNECTED)
}

func New(initialState StateType, ID string, userID core.Uuid, log logger.Handler, mtype string) (*StateMachine, error) {
	connectionID, err := uuid.FromString(ID)
	if err != nil {
		return nil, ErrInititalizeK8sMachine(err)
	}

	return &StateMachine{
		ID:            connectionID,
		UserID:        userID,
		Name:          mtype,
		PreviousState: DefaultState,
		InitialState:  initialState,
		CurrentState:  initialState,
		Log:           log,
		States: States{
			DISCOVERED:   Discovered(),
			REGISTERED:   Registered(),
			CONNECTED:    Connected(),
			DISCONNECTED: Disconnected(),
			InitialState: Initial(),
		},
	}, nil
}
