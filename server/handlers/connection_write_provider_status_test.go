package handlers

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshery/server/models/httputil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// failingConnectionWriteProvider wraps a real provider and fails connection
// creates and updates with err, as a remote provider that refuses the write.
type failingConnectionWriteProvider struct {
	models.Provider
	err error
}

func (p failingConnectionWriteProvider) SaveConnection(_ *connections.ConnectionPayload, _ string, _ bool) (*connections.Connection, error) {
	return nil, p.err
}

func (p failingConnectionWriteProvider) UpdateConnectionById(_ string, _ *connections.ConnectionPayload, _ string) (*connections.Connection, error) {
	return nil, p.err
}

// A remote provider that refuses a connection write answers with a status that
// says why (bad payload, forbidden, duplicate...). The handlers must pass that
// status on instead of turning every refusal into a 500, and keep the 500 for
// failures that carry no provider status.
var connectionWriteStatusCases = []struct {
	name           string
	err            error
	wantCode       int
	wantRetryAfter string // expected Retry-After header, "" when none
}{
	{"provider 400", models.ErrPost(fmt.Errorf("failed to save the connection"), "invalid payload", http.StatusBadRequest), http.StatusBadRequest, ""},
	{"provider 403", models.ErrPost(fmt.Errorf("failed to save the connection"), "forbidden", http.StatusForbidden), http.StatusForbidden, ""},
	{"provider 409", models.ErrFetch(fmt.Errorf("failed to save the connection"), "duplicate", http.StatusConflict), http.StatusConflict, ""},
	{"provider 429 with Retry-After", httputil.WithProviderRetryAfter(models.ErrPost(fmt.Errorf("failed to save the connection"), "slow down", http.StatusTooManyRequests), "30"), http.StatusTooManyRequests, "30"},
	// No delay from the provider: writeMeshkitError (utils.go, forwardProviderRetryAfter)
	// sends the 1-second default the API contract requires on every 429.
	{"provider 429 without Retry-After", models.ErrPost(fmt.Errorf("failed to save the connection"), "slow down", http.StatusTooManyRequests), http.StatusTooManyRequests, "1"},
	{"provider 500", models.ErrPost(fmt.Errorf("failed to save the connection"), "boom", http.StatusInternalServerError), http.StatusInternalServerError, ""},
	{"no provider status", errors.New("database is locked"), http.StatusInternalServerError, ""},
}

func TestSaveConnection_KeepsProviderStatus(t *testing.T) {
	for _, tc := range connectionWriteStatusCases {
		t.Run(tc.name, func(t *testing.T) {
			h, provider := newDeleteConnectionFixture(t)
			body := `{"name":"conn","kind":"prometheus","type":"observability"}`
			req := httptest.NewRequest(http.MethodPost, "/api/integrations/connections", bytes.NewBufferString(body))
			req = req.WithContext(context.WithValue(req.Context(), models.TokenCtxKey, "test-token"))
			rec := httptest.NewRecorder()
			user := &models.User{ID: uuid.Must(uuid.NewV4())}

			h.SaveConnection(rec, req, nil, user, failingConnectionWriteProvider{Provider: provider, err: tc.err})

			assert.Equal(t, tc.wantCode, rec.Code, rec.Body.String())
			assert.Equal(t, tc.wantRetryAfter, rec.Header().Get("Retry-After"))
			assert.Zero(t, countConnections(t, provider), "a refused create must not leave a connection")
		})
	}
}

func TestUpdateConnectionByID_KeepsProviderStatus(t *testing.T) {
	for _, tc := range connectionWriteStatusCases {
		t.Run(tc.name, func(t *testing.T) {
			h, provider := newDeleteConnectionFixture(t)
			saved, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
				Name: "original", Kind: "prometheus", ConnectionType: "observability",
			})
			require.NoError(t, err)

			rec := putConnection(h, failingConnectionWriteProvider{Provider: provider, err: tc.err}, saved.ID.String())

			assert.Equal(t, tc.wantCode, rec.Code, rec.Body.String())
			assert.Equal(t, tc.wantRetryAfter, rec.Header().Get("Retry-After"))
			got, err := provider.ConnectionPersister.GetConnection(saved.ID, "")
			require.NoError(t, err)
			assert.Equal(t, "original", got.Name, "a refused update must leave the stored connection alone")
		})
	}
}
