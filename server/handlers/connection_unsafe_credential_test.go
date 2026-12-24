package handlers

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSaveAndUpdateConnection_RejectUnsafeKubeCredential pins issue #24234:
// direct connection write paths (SaveConnection and UpdateConnectionById)
// must reject unsafe Kubernetes credential secrets carrying exec plugins,
// auth-providers, or local file references before persistence.
func TestSaveAndUpdateConnection_RejectUnsafeKubeCredential(t *testing.T) {
	t.Run("matching server kubeconfig remains untrusted on direct writes", func(t *testing.T) {
		dir := t.TempDir()
		config := []byte(`apiVersion: v1
clusters:
- cluster:
    server: https://127.0.0.1:1
  name: c
contexts:
- context:
    cluster: c
    user: u
  name: c
current-context: c
kind: Config
users:
- name: u
  user:
    exec:
      apiVersion: client.authentication.k8s.io/v1
      command: leak-cmd
      args:
      - /leak/path
`)
		require.NoError(t, os.WriteFile(dir+"/config", config, 0600))
		previous := viper.GetString("KUBECONFIG_FOLDER")
		viper.Set("KUBECONFIG_FOLDER", dir)
		t.Cleanup(func() { viper.Set("KUBECONFIG_FOLDER", previous) })

		secret := `{"auth":{"name":"u","user":{"exec":{"apiVersion":"client.authentication.k8s.io/v1","command":"leak-cmd","args":["/leak/path"]}}},"cluster":{"name":"c","cluster":{"server":"https://127.0.0.1:1"}}}`
		for _, method := range []string{http.MethodPost, http.MethodPut} {
			t.Run(method, func(t *testing.T) {
				h, provider := newDeleteConnectionFixture(t)
				connID := uuid.Must(uuid.NewV4())
				if method == http.MethodPut {
					saved, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{Name: "existing-conn", Kind: "kubernetes", ConnectionType: "platform"})
					require.NoError(t, err)
					connID = saved.ID
				}
				body := fmt.Sprintf(`{"name":"test-conn","kind":"kubernetes","type":"platform","credentialSecret":%s}`, secret)
				req := httptest.NewRequest(method, "/api/integrations/connections/"+connID.String(), bytes.NewBufferString(body))
				if method == http.MethodPut {
					req = mux.SetURLVars(req, map[string]string{"connectionId": connID.String()})
				}
				req = req.WithContext(context.WithValue(req.Context(), models.TokenCtxKey, "test-token"))
				rec := httptest.NewRecorder()
				user := &models.User{ID: uuid.Must(uuid.NewV4())}
				if method == http.MethodPost {
					h.SaveConnection(rec, req, nil, user, provider)
				} else {
					h.UpdateConnectionById(rec, req, nil, user, provider)
				}
				assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			})
		}
	})

	cluster := `"cluster":{"name":"c","cluster":{"server":"https://127.0.0.1:1"}}`
	secrets := map[string]string{
		"exec":          `{"auth":{"name":"u","user":{"exec":{"apiVersion":"client.authentication.k8s.io/v1","command":"leak-cmd","args":["/leak/path"]}}},` + cluster + `}`,
		"auth-provider": `{"auth":{"name":"u","user":{"auth-provider":{"name":"oidc"}}},` + cluster + `}`,
		"tokenFile":     `{"auth":{"name":"u","user":{"tokenFile":"/leak/path"}},` + cluster + `}`,
		"client-key":    `{"auth":{"name":"u","user":{"client-key":"/leak/path"}},` + cluster + `}`,
		"client-cert":   `{"auth":{"name":"u","user":{"client-certificate":"/leak/path"}},` + cluster + `}`,
		"ca path":       `{"auth":{"name":"u","user":{"token":"t"}},"cluster":{"name":"c","cluster":{"server":"https://k","certificate-authority":"/leak/path"}}}`,
	}

	for name, secret := range secrets {
		for _, method := range []string{http.MethodPost, http.MethodPut} {
			t.Run(name+" "+method, func(t *testing.T) {
				h, provider := newDeleteConnectionFixture(t)
				connID := uuid.Must(uuid.NewV4())
				body := fmt.Sprintf(`{"name":"test-conn","kind":"kubernetes","type":"platform","credentialSecret":%s}`, secret)

				var req *http.Request
				if method == http.MethodPost {
					req = httptest.NewRequest(method, "/api/integrations/connections", bytes.NewBufferString(body))
				} else {
					req = httptest.NewRequest(method, "/api/integrations/connections/"+connID.String(), bytes.NewBufferString(body))
					req = mux.SetURLVars(req, map[string]string{"connectionId": connID.String()})
				}
				req = req.WithContext(context.WithValue(req.Context(), models.TokenCtxKey, "test-token"))
				rec := httptest.NewRecorder()
				user := &models.User{ID: uuid.Must(uuid.NewV4())}

				if method == http.MethodPost {
					h.SaveConnection(rec, req, nil, user, provider)
				} else {
					h.UpdateConnectionById(rec, req, nil, user, provider)
				}

				assert.Equal(t, http.StatusBadRequest, rec.Code, "status = %d, want 400 (body=%q)", rec.Code, rec.Body.String())
				assert.NotContains(t, rec.Body.String(), "leak-cmd", "response echoes leak-cmd")
				assert.NotContains(t, rec.Body.String(), "/leak/path", "response echoes /leak/path")

				errBody := decodeErrorBody(t, rec.Body.Bytes())
				assert.Equal(t, models.ErrUnsafeKubeCredentialCode, errBody.Code, "error code = %q, want %q", errBody.Code, models.ErrUnsafeKubeCredentialCode)
			})
		}
	}

	safeSecret := `{"auth":{"name":"u","user":{"token":"safe-token"}},"cluster":{"name":"c","cluster":{"server":"https://127.0.0.1:1"}}}`

	t.Run("safe embedded kubeconfig is accepted on SaveConnection", func(t *testing.T) {
		h, provider := newDeleteConnectionFixture(t)
		body := fmt.Sprintf(`{"name":"safe-conn","kind":"kubernetes","type":"platform","credentialSecret":%s}`, safeSecret)
		req := httptest.NewRequest(http.MethodPost, "/api/integrations/connections", bytes.NewBufferString(body))
		req = req.WithContext(context.WithValue(req.Context(), models.TokenCtxKey, "test-token"))
		rec := httptest.NewRecorder()
		user := &models.User{ID: uuid.Must(uuid.NewV4())}

		h.SaveConnection(rec, req, nil, user, provider)

		assert.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	})

	t.Run("safe embedded kubeconfig is accepted on UpdateConnectionById", func(t *testing.T) {
		h, provider := newDeleteConnectionFixture(t)
		saved, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{
			Name: "existing-conn", Kind: "kubernetes", ConnectionType: "platform",
		})
		require.NoError(t, err)

		body := fmt.Sprintf(`{"name":"updated-conn","kind":"kubernetes","type":"platform","credentialSecret":%s}`, safeSecret)
		req := httptest.NewRequest(http.MethodPut, "/api/integrations/connections/"+saved.ID.String(), bytes.NewBufferString(body))
		req = mux.SetURLVars(req, map[string]string{"connectionId": saved.ID.String()})
		req = req.WithContext(context.WithValue(req.Context(), models.TokenCtxKey, "test-token"))
		rec := httptest.NewRecorder()
		user := &models.User{ID: uuid.Must(uuid.NewV4())}

		h.UpdateConnectionById(rec, req, nil, user, provider)

		assert.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	})
}
