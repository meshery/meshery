package machines

import (
	"context"
	"fmt"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/schemas/models/core"
)

// StoredEndpoint returns the URL and auth secret stored for the connection
// with id: its metadata url and its linked credential. These are the details
// every later telemetry request uses (see the Grafana and Prometheus
// handlers), so a connect step verifies them rather than the copy carried by
// the connect request, which a client could send with a different URL or key
// than the one it registered.
func StoredEndpoint(ctx context.Context, id core.Uuid) (string, string, error) {
	provider, _ := ctx.Value(models.ProviderCtxKey).(models.Provider)
	if provider == nil {
		return "", "", ErrProviderUnavailable()
	}
	token, _ := ctx.Value(models.TokenCtxKey).(string)
	connection, _, err := provider.GetConnectionByID(token, id)
	if err != nil {
		return "", "", err
	}
	if connection == nil {
		return "", "", ErrConnectionNotFound(id.String())
	}
	url, _ := connection.Metadata["url"].(string)
	if url == "" {
		return "", "", fmt.Errorf("connection %s has no url stored", id)
	}
	secret := ""
	if credID := core.UUIDOrUUIDNil(connection.CredentialID); !credID.IsNil() {
		credential, _, err := provider.GetCredentialByID(token, credID)
		if err != nil {
			return "", "", err
		}
		if credential != nil {
			secret = models.CredentialAuthSecret(credential.Secret)
		}
	}
	return url, secret, nil
}
