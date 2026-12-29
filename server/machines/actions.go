package machines

import (
	"context"
	"fmt"
	"net/url"
	"reflect"
	"strings"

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
// creates one; no secret keeps the credential already linked.
func (da *DefaultRegisterAction) Execute(ctx context.Context, machineCtx interface{}, data interface{}) (EventType, *events.Event, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	userUUID, systemID := ResolveUserAndSystemID(ctx)

	token, _ := ctx.Value(models.TokenCtxKey).(string)

	eventBuilder := events.NewEvent().ActedUpon(userUUID).WithCategory("connection").WithAction("update").FromSystem(systemID).FromOwner(userUUID).WithDescription("Failed to interact with the connection.")

	payload, err := utils.Cast[connections.ConnectionPayload](data)
	if err != nil {
		return NoOp, eventBuilder.WithSeverity(events.Error).WithMetadata(map[string]interface{}{"error": err}).Build(), err
	}

	provider, _ := ctx.Value(models.ProviderCtxKey).(models.Provider)
	if isNilProvider(provider) {
		_err := ErrProviderNotFound(fmt.Errorf("failed to retrieve provider from context"))
		desc := "Unable to retrieve provider for connection"
		if payload.Name != "" {
			desc = fmt.Sprintf("Unable to retrieve provider for connection %q", payload.Name)
		}
		return NoOp, eventBuilder.WithDescription(desc).
			WithSeverity(events.Error).WithMetadata(map[string]interface{}{"error": _err}).Build(), _err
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
		if credential == nil || credential.ID == uuid.Nil {
			_err := models.ErrPersistCredential(fmt.Errorf("provider returned empty credential for connection %s", payload.Name))
			return NoOp, eventBuilder.WithDescription(fmt.Sprintf("Unable to persist credential information for the connection %s", payload.Name)).
				WithSeverity(events.Error).WithMetadata(map[string]interface{}{"error": _err}).Build(), _err
		}
		credentialID = &credential.ID
	}

	// Auto-registration carries no user intent to recreate a connection:
	// when the provider supports it, save conditionally so a delete that
	// committed after discovery read the row is not undone here. A
	// user-initiated register keeps the ordinary save, which re-creates a
	// deleted connection.
	registerPayload := &connections.ConnectionPayload{
		ID:           payload.ID,
		Kind:         payload.Kind,
		Type:         payload.Type,
		SubType:      payload.SubType,
		Status:       connections.REGISTERED,
		Name:         payload.Name,
		MetaData:     payload.MetaData,
		CredentialID: credentialID,
	}
	if p, ok := provider.(interface {
		SaveConnectionUnlessDeleted(*connections.ConnectionPayload, string) (*connections.Connection, error)
	}); ok && isAutoRegistration(ctx) {
		_, err = p.SaveConnectionUnlessDeleted(registerPayload, token)
	} else {
		_, err = provider.SaveConnection(registerPayload, token, false)
	}
	if err != nil {
		_err := models.ErrPersistConnection(err)
		return NoOp, eventBuilder.WithDescription(fmt.Sprintf("Unable to persist the \"%s\" connection details", payload.Name)).WithSeverity(events.Error).WithMetadata(map[string]interface{}{"error": _err}).Build(), _err
	}
	return NoOp, nil, nil
}

func (da *DefaultRegisterAction) ExecuteOnExit(ctx context.Context, machineCtx interface{}, data interface{}) (EventType, *events.Event, error) {
	return NoOp, nil, nil
}

// HealthCheckedConnectAction moves a connection to connected only after Check
// passes against the stored connection and its linked credential. Only
// skipCredentialVerification is read from the connect request; when it is
// set, the connection moves to connected without a check.
type HealthCheckedConnectAction struct {
	Check HealthCheck
}

// HealthCheck checks the service described by a connection's metadata,
// authenticated with its credential secret.
type HealthCheck func(ctx context.Context, metadata, secret map[string]interface{}) error

func (ca *HealthCheckedConnectAction) ExecuteOnEntry(ctx context.Context, machineCtx interface{}, data interface{}) (EventType, *events.Event, error) {
	return NoOp, nil, nil
}

func (ca *HealthCheckedConnectAction) Execute(ctx context.Context, machineCtx interface{}, data interface{}) (EventType, *events.Event, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	userUUID, systemID := ResolveUserAndSystemID(ctx)

	eventBuilder := events.NewEvent().ActedUpon(userUUID).WithCategory("connection").WithAction("update").FromSystem(systemID).FromOwner(userUUID).WithDescription("Failed to interact with the connection.").WithSeverity(events.Error)

	connPayload, err := utils.Cast[connections.ConnectionPayload](data)
	if err != nil {
		return NoOp, eventBuilder.WithMetadata(map[string]interface{}{"error": err}).Build(), err
	}
	if connPayload.SkipCredentialVerification {
		return NoOp, nil, nil
	}

	connection, secret, err := StoredConnection(ctx, connPayload.ID)
	if err != nil {
		return NoOp, eventBuilder.WithMetadata(map[string]interface{}{"error": err}).Build(), err
	}

	if ca.Check(ctx, connection.Metadata, secret) != nil {
		err := ErrConnectionHealthCheck(URLOrigin(connection.Metadata["url"]))
		return NoOp, eventBuilder.WithMetadata(map[string]interface{}{"error": err}).Build(), err
	}
	return NoOp, nil, nil
}

func (ca *HealthCheckedConnectAction) ExecuteOnExit(ctx context.Context, machineCtx interface{}, data interface{}) (EventType, *events.Event, error) {
	return NoOp, nil, nil
}

// URLOrigin returns the scheme and host of rawURL for a message. A URL the
// user entered can carry credentials in its user info, path or query, and none
// of those may reach a log, an event or a response; neither may a health check
// error, which can quote the URL.
//
// An unencoded "/", "?" or "#" in a password ends the parsed host early, so
// part of the credentials would be returned as the host. The "@" left after the
// host gives that away, and such a URL is not named at all.
func URLOrigin(rawURL interface{}) string {
	s, _ := rawURL.(string)
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || strings.Contains(u.Path+u.RawQuery+u.Fragment, "@") {
		return "a URL that could not be read"
	}
	return u.Scheme + "://" + u.Host
}

// StoredConnection returns the stored connection with the given id and the
// secret of its credential, for a connect action to check what was registered
// rather than what the connect request carries. The secret is nil when no
// credential is linked.
func StoredConnection(ctx context.Context, id core.Uuid) (*connections.Connection, map[string]interface{}, error) {
	if ctx == nil {
		return nil, nil, ErrReadStoredConnection(id.String(), fmt.Errorf("no provider to read it from"))
	}
	token, _ := ctx.Value(models.TokenCtxKey).(string)
	provider, _ := ctx.Value(models.ProviderCtxKey).(models.Provider)
	if isNilProvider(provider) {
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
	if credential == nil || credential.ID != *connection.CredentialID {
		// Checking without the linked credential would test something the
		// stored connection does not describe.
		return nil, ErrReadStoredConnection(connection.ID.String(), fmt.Errorf("the provider returned no credential %s", *connection.CredentialID))
	}
	return credential.Secret, nil
}

func isNilProvider(provider models.Provider) bool {
	if provider == nil {
		return true
	}
	rv := reflect.ValueOf(provider)
	switch rv.Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Map, reflect.Slice, reflect.Chan, reflect.Func:
		return rv.IsNil()
	default:
		return false
	}
}
