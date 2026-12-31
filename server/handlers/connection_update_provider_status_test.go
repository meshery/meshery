package handlers

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshery/server/models/httputil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// failingConnectionUpdateProvider wraps a real provider and fails connection
// updates with err, as a remote provider that refuses the write.
type failingConnectionUpdateProvider struct {
	models.Provider
	err error
}

func (p failingConnectionUpdateProvider) UpdateConnectionById(_ string, _ *connections.ConnectionPayload, _ string) (*connections.Connection, error) {
	return nil, p.err
}

// A remote provider that refuses a connection update answers with a status that
// says why (bad payload, forbidden, duplicate...). The handler must pass that
// status on instead of turning every refusal into a 500, and keep the 500 for
// failures that carry no provider status.
var connectionUpdateStatusCases = []struct {
	name           string
	err            error
	wantCode       int
	wantRetryAfter string // expected Retry-After header, "" when none
}{
	{"provider 400", models.ErrPost(fmt.Errorf("failed to update the connection"), "invalid payload", http.StatusBadRequest), http.StatusBadRequest, ""},
	{"provider 403", models.ErrPost(fmt.Errorf("failed to update the connection"), "forbidden", http.StatusForbidden), http.StatusForbidden, ""},
	{"provider 409", models.ErrFetch(fmt.Errorf("failed to update the connection"), "duplicate", http.StatusConflict), http.StatusConflict, ""},
	{"provider 429 with Retry-After", httputil.WithProviderRetryAfter(models.ErrPost(fmt.Errorf("failed to update the connection"), "slow down", http.StatusTooManyRequests), "30"), http.StatusTooManyRequests, "30"},
	// No delay from the provider: writeMeshkitError (utils.go, forwardProviderRetryAfter)
	// sends the 1-second default the API contract requires on every 429.
	{"provider 429 without Retry-After", models.ErrPost(fmt.Errorf("failed to update the connection"), "slow down", http.StatusTooManyRequests), http.StatusTooManyRequests, "1"},
	{"provider 500", models.ErrPost(fmt.Errorf("failed to update the connection"), "boom", http.StatusInternalServerError), http.StatusInternalServerError, ""},
	{"no provider status", errors.New("database is locked"), http.StatusInternalServerError, ""},
}

func TestUpdateConnectionByID_KeepsProviderStatus(t *testing.T) {
	for _, tc := range connectionUpdateStatusCases {
		t.Run(tc.name, func(t *testing.T) {
			h, provider := newDeleteConnectionFixture(t)
			saved, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
				Name: "original", Kind: "prometheus", ConnectionType: "observability",
			})
			require.NoError(t, err)

			rec := putConnection(h, failingConnectionUpdateProvider{Provider: provider, err: tc.err}, saved.ID.String())

			assert.Equal(t, tc.wantCode, rec.Code, rec.Body.String())
			assert.Equal(t, tc.wantRetryAfter, rec.Header().Get("Retry-After"))
			got, err := provider.ConnectionPersister.GetConnection(saved.ID, "")
			require.NoError(t, err)
			assert.Equal(t, "original", got.Name, "a refused update must leave the stored connection alone")
		})
	}
}
