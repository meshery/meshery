package machines

import (
	"context"
	"fmt"

	"github.com/meshery/schemas/models/core"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/meshkit/utils"
	"github.com/sirupsen/logrus"
)

// Action to be executed in a given state.
type Action interface {

	// Used as guards/prerequisites checks and actions to be performed when the machine enters a given state.
	ExecuteOnEntry(context context.Context, machinectx interface{}, data interface{}) (EventType, *events.Event, error)

	Execute(context context.Context, machinectx interface{}, data interface{}) (EventType, *events.Event, error)

	// Used for cleanup actions to perform when the machine exits a given state
	ExecuteOnExit(context context.Context, machinectx interface{}, data interface{}) (EventType, *events.Event, error)
}

// DefaultAction does nothing on entry, execution or exit.
type DefaultAction struct{}

func (da *DefaultAction) ExecuteOnEntry(ctx context.Context, machineCtx interface{}, data interface{}) (EventType, *events.Event, error) {
	return NoOp, nil, nil
}

func (da *DefaultAction) Execute(ctx context.Context, machineCtx interface{}, data interface{}) (EventType, *events.Event, error) {
	return NoOp, nil, nil
}

func (da *DefaultAction) ExecuteOnExit(ctx context.Context, machineCtx interface{}, data interface{}) (EventType, *events.Event, error) {
	return NoOp, nil, nil
}

type DefaultConnectAction struct{}

func (da *DefaultConnectAction) ExecuteOnEntry(ctx context.Context, machineCtx interface{}, data interface{}) (EventType, *events.Event, error) {
	return NoOp, nil, nil
}

// Execute persists the connection and user credential for the default connect state transition.
func (da *DefaultConnectAction) Execute(ctx context.Context, machineCtx interface{}, data interface{}) (EventType, *events.Event, error) {

	userUUID, systemID := ResolveUserAndSystemID(ctx)

	token, _ := ctx.Value(models.TokenCtxKey).(string)

	eventBuilder := events.NewEvent().ActedUpon(userUUID).WithCategory("connection").WithAction("update").FromSystem(systemID).FromOwner(userUUID).WithDescription("Failed to interact with the connection.")

	provider, _ := ctx.Value(models.ProviderCtxKey).(models.Provider)

	payload, err := utils.Cast[connections.ConnectionPayload](data)
	if err != nil {
		return NoOp, eventBuilder.WithSeverity(events.Error).WithMetadata(map[string]interface{}{"error": err}).Build(), err
	}

	var credentialID *core.Uuid
	// If existing credential is used do not persist again
	if existingCredID, ok := payload.CredentialSecret["id"]; ok {
		idStr, isStr := existingCredID.(string)
		if !isStr {
			parseErr := fmt.Errorf("credential id is not a string")
			_err := models.ErrPersistCredential(parseErr)
			return NoOp, eventBuilder.
				WithDescription(fmt.Sprintf("Invalid credential identifier for the connection %s", payload.Name)).
				WithSeverity(events.Error).
				WithMetadata(map[string]interface{}{"error": parseErr}).Build(), _err
		}
		parsed, parseErr := uuid.FromString(idStr)
		if parseErr != nil {
			_err := models.ErrPersistCredential(parseErr)
			return NoOp, eventBuilder.
				WithDescription(fmt.Sprintf("Invalid credential identifier for the connection %s", payload.Name)).
				WithSeverity(events.Error).
				WithMetadata(map[string]interface{}{"error": parseErr}).Build(), _err
		}
		credentialID = &parsed
	} else if len(payload.CredentialSecret) > 0 {
		if guardErr := models.RejectUnsafeKubeCredential(payload.CredentialSecret); guardErr != nil {
			return NoOp, eventBuilder.WithDescription(fmt.Sprintf("Refused credential for the connection %s", payload.Name)).
				WithSeverity(events.Error).WithMetadata(map[string]interface{}{"error": guardErr}).Build(), guardErr
		}
		credName, _ := payload.CredentialSecret["name"].(string)
		credential, err := provider.SaveUserCredential(token, &models.Credential{
			Name:   credName,
			UserId: userUUID,
			Type:   payload.Kind,
			Secret: payload.CredentialSecret,
		})
		if err != nil {
			_err := models.ErrPersistCredential(err)
			return NoOp, eventBuilder.WithDescription(fmt.Sprintf("Unable to persist credential information for the connection %s", payload.Name)).
				WithSeverity(events.Error).WithMetadata(map[string]interface{}{"error": err}).Build(), _err
		}
		credentialID = &credential.ID
	}

	// Background auto-registration Connect carries no user intent to
	// recreate: when the provider supports it, save conditionally so a
	// delete that committed after registration is not silently undone here.
	// An explicit user Connect keeps the ordinary save, so reactivation
	// still works.
	connectPayload := &connections.ConnectionPayload{
		ID:           payload.ID,
		Kind:         payload.Kind,
		Type:         payload.Type,
		SubType:      payload.SubType,
		Status:       connections.CONNECTED,
		Name:         payload.Name,
		MetaData:     payload.MetaData,
		CredentialID: credentialID,
	}
	var connection *connections.Connection
	if p, ok := provider.(interface {
		SaveConnectionUnlessDeleted(*connections.ConnectionPayload, string) (*connections.Connection, error)
	}); ok && isAutoRegistration(ctx) {
		connection, err = p.SaveConnectionUnlessDeleted(connectPayload, token)
	} else {
		connection, err = provider.SaveConnection(connectPayload, token, false)
	}
	if err != nil {
		_err := models.ErrPersistConnection(err)
		return NoOp, eventBuilder.WithDescription(fmt.Sprintf("Unable to perisit the \"%s\" connection details", payload.Name)).WithMetadata(map[string]interface{}{"error": _err}).Build(), _err
	}
	logrus.Debug(connection, "grafana connected connection")
	return NoOp, nil, nil
}

func (da *DefaultConnectAction) ExecuteOnExit(ctx context.Context, machineCtx interface{}, data interface{}) (EventType, *events.Event, error) {
	return NoOp, nil, nil
}
