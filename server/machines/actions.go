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

// DefaultRegisterAction stores the connection with status REGISTERED and links
// its credential, so every later transition, and SendEvent's status write after
// each one, finds it stored. Registering an id that is already stored updates
// its details and keeps its status, which SendEvent then moves.
type DefaultRegisterAction struct{}

func (da *DefaultRegisterAction) ExecuteOnEntry(ctx context.Context, machineCtx interface{}, data interface{}) (EventType, *events.Event, error) {
	return NoOp, nil, nil
}

func (da *DefaultRegisterAction) Execute(ctx context.Context, machineCtx interface{}, data interface{}) (EventType, *events.Event, error) {
	userUUID, systemID := ResolveUserAndSystemID(ctx)
	token, _ := ctx.Value(models.TokenCtxKey).(string)
	eventBuilder := events.NewEvent().ActedUpon(userUUID).WithCategory("connection").WithAction("register").FromSystem(systemID).FromOwner(userUUID).WithDescription("Failed to register the connection.").WithSeverity(events.Error)

	provider, _ := ctx.Value(models.ProviderCtxKey).(models.Provider)
	if provider == nil {
		err := ErrProviderUnavailable()
		return NoOp, eventBuilder.WithMetadata(map[string]interface{}{"error": err}).Build(), err
	}

	payload, err := utils.Cast[connections.ConnectionPayload](data)
	if err != nil {
		return NoOp, eventBuilder.WithMetadata(map[string]interface{}{"error": err}).Build(), err
	}
	// Reject before saving anything: a provider stores a nil id under a new
	// random one, while SendEvent reads the connection back by the nil id,
	// so the status write would fail after the rows (and possibly a
	// credential) were stored, and every retry would add more.
	if payload.ID == uuid.Nil {
		err := ErrMissingConnectionID()
		return NoOp, eventBuilder.WithMetadata(map[string]interface{}{"error": err}).Build(), err
	}

	credentialID, err := registerCredential(provider, token, userUUID, &payload)
	if err != nil {
		return NoOp, eventBuilder.WithDescription(fmt.Sprintf("Unable to persist credential information for the connection %s", payload.Name)).
			WithMetadata(map[string]interface{}{"error": err}).Build(), err
	}

	if _, err := provider.SaveConnection(&connections.ConnectionPayload{
		ID:           payload.ID,
		Kind:         payload.Kind,
		Type:         payload.Type,
		SubType:      payload.SubType,
		Status:       connections.REGISTERED,
		Name:         payload.Name,
		MetaData:     payload.MetaData,
		CredentialID: credentialID,
	}, token, false); err != nil {
		_err := models.ErrPersistConnection(err)
		return NoOp, eventBuilder.WithDescription(fmt.Sprintf("Unable to persist the \"%s\" connection details", payload.Name)).
			WithMetadata(map[string]interface{}{"error": _err}).Build(), _err
	}
	return NoOp, nil, nil
}

func (da *DefaultRegisterAction) ExecuteOnExit(ctx context.Context, machineCtx interface{}, data interface{}) (EventType, *events.Event, error) {
	return NoOp, nil, nil
}

// existingCredential returns id once the provider confirms the credential
// exists and, where it records an owner, belongs to the registering user. The
// lookup uses the caller's token, so a remote provider scopes it to that user;
// without it a register could link a credential the user cannot see, and
// connect would later probe with it.
func existingCredential(provider models.Provider, token string, userUUID core.Uuid, id core.Uuid) (*core.Uuid, error) {
	credential, _, err := provider.GetCredentialByID(token, id)
	if err != nil {
		return nil, models.ErrPersistCredential(fmt.Errorf("credential %s could not be found: %w", id, err))
	}
	if credential == nil {
		return nil, models.ErrPersistCredential(fmt.Errorf("credential %s could not be found", id))
	}
	if credential.UserId != uuid.Nil && userUUID != uuid.Nil && credential.UserId != userUUID {
		return nil, models.ErrPersistCredential(fmt.Errorf("credential %s does not belong to the registering user", id))
	}
	return &id, nil
}

// registerCredential resolves the credential a registering connection links to:
// an existing one named by credentialId or by credentialSecret's "id" key (the
// wizard's shape), a new one saved from the secret, or none.
func registerCredential(provider models.Provider, token string, userUUID core.Uuid, payload *connections.ConnectionPayload) (*core.Uuid, error) {
	if existing, ok := payload.CredentialSecret["id"]; ok {
		idStr, isStr := existing.(string)
		if !isStr {
			return nil, models.ErrPersistCredential(fmt.Errorf("credential id is not a string"))
		}
		parsed, err := uuid.FromString(idStr)
		if err != nil {
			return nil, models.ErrPersistCredential(err)
		}
		return existingCredential(provider, token, userUUID, core.Uuid(parsed))
	}
	if payload.CredentialID != nil && *payload.CredentialID != uuid.Nil {
		return existingCredential(provider, token, userUUID, *payload.CredentialID)
	}
	if len(payload.CredentialSecret) == 0 {
		return nil, nil
	}
	if err := models.RejectUnsafeKubeCredential(payload.CredentialSecret); err != nil {
		return nil, err
	}
	credName, _ := payload.CredentialSecret["name"].(string)
	credential, err := provider.SaveUserCredential(token, &models.Credential{
		Name:   credName,
		UserId: userUUID,
		Type:   payload.Kind,
		Secret: payload.CredentialSecret,
	})
	if err != nil {
		return nil, models.ErrPersistCredential(err)
	}
	if credential == nil {
		return nil, models.ErrPersistCredential(fmt.Errorf("provider returned no credential"))
	}
	return &credential.ID, nil
}
