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

// DefaultRegisterAction stores a connection with the details and credential
// it was registered with. It runs on entry to REGISTERED for every kind except
// Kubernetes, including when a registered connection is registered again with
// new details. Checking that the connection works is left to connect.
type DefaultRegisterAction struct{}

func (da *DefaultRegisterAction) ExecuteOnEntry(ctx context.Context, machineCtx interface{}, data interface{}) (EventType, *events.Event, error) {
	return NoOp, nil, nil
}

// Execute stores the credential and the connection with status registered.
//
// credentialSecret.id links an existing credential; a secret without an id
// creates one; no secret keeps the credential already linked. A credential that
// registering again replaces is deleted, unless another connection uses it.
func (da *DefaultRegisterAction) Execute(ctx context.Context, machineCtx interface{}, data interface{}) (EventType, *events.Event, error) {

	userUUID, systemID := ResolveUserAndSystemID(ctx)

	token, _ := ctx.Value(models.TokenCtxKey).(string)

	eventBuilder := events.NewEvent().ActedUpon(userUUID).WithCategory("connection").WithAction("update").FromSystem(systemID).FromOwner(userUUID).WithDescription("Failed to interact with the connection.")

	payload, err := utils.Cast[connections.ConnectionPayload](data)
	if err != nil {
		return NoOp, eventBuilder.WithSeverity(events.Error).WithMetadata(map[string]interface{}{"error": err}).Build(), err
	}

	provider, _ := ctx.Value(models.ProviderCtxKey).(models.Provider)
	if provider == nil {
		_err := models.ErrPersistConnection(fmt.Errorf("no provider to store the connection %s", payload.Name))
		return NoOp, eventBuilder.WithSeverity(events.Error).WithMetadata(map[string]interface{}{"error": _err}).Build(), _err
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

	var replacedCredentialID *core.Uuid
	if credentialID != nil {
		if stored, _, err := provider.GetConnectionByID(token, payload.ID); err == nil && stored != nil {
			replacedCredentialID = stored.CredentialID
		}
	}

	_, err = provider.SaveConnection(&connections.ConnectionPayload{
		ID:           payload.ID,
		Kind:         payload.Kind,
		Type:         payload.Type,
		SubType:      payload.SubType,
		Status:       connections.REGISTERED,
		Name:         payload.Name,
		MetaData:     payload.MetaData,
		CredentialID: credentialID,
	}, token, false)
	if err != nil {
		_err := models.ErrPersistConnection(err)
		return NoOp, eventBuilder.WithDescription(fmt.Sprintf("Unable to persist the \"%s\" connection details", payload.Name)).WithSeverity(events.Error).WithMetadata(map[string]interface{}{"error": _err}).Build(), _err
	}
	if replacedCredentialID != nil && *replacedCredentialID != uuid.Nil && *replacedCredentialID != *credentialID {
		provider.DeleteCredentialIfUnused(userUUID, *replacedCredentialID)
	}
	return NoOp, nil, nil
}

func (da *DefaultRegisterAction) ExecuteOnExit(ctx context.Context, machineCtx interface{}, data interface{}) (EventType, *events.Event, error) {
	return NoOp, nil, nil
}

// StoredConnection returns the stored connection with the given id and the
// secret of its credential, for a connect action to check what was registered
// rather than what the connect request carries. The secret is nil when no
// credential is linked.
func StoredConnection(ctx context.Context, id core.Uuid) (*connections.Connection, map[string]interface{}, error) {
	token, _ := ctx.Value(models.TokenCtxKey).(string)
	provider, _ := ctx.Value(models.ProviderCtxKey).(models.Provider)
	if provider == nil {
		return nil, nil, ErrReadStoredConnection(id.String(), fmt.Errorf("no provider to read it from"))
	}

	connection, _, err := provider.GetConnectionByID(token, id)
	if err != nil {
		return nil, nil, ErrReadStoredConnection(id.String(), err)
	}
	if connection == nil {
		return nil, nil, ErrReadStoredConnection(id.String(), fmt.Errorf("the provider returned no connection"))
	}
	secret, err := LinkedSecret(provider, token, connection)
	if err != nil {
		return nil, nil, err
	}
	return connection, secret, nil
}

// LinkedSecret returns the secret of the credential linked to connection, or
// nil when none is linked.
func LinkedSecret(provider models.Provider, token string, connection *connections.Connection) (map[string]interface{}, error) {
	if connection.CredentialID == nil || *connection.CredentialID == uuid.Nil {
		return nil, nil
	}
	credential, _, err := provider.GetCredentialByID(token, *connection.CredentialID)
	if err != nil {
		return nil, ErrReadStoredConnection(connection.ID.String(), err)
	}
	if credential == nil {
		return nil, nil
	}
	return credential.Secret, nil
}
