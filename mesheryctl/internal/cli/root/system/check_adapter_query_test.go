package system

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRunAdapterHealthChecksEscapesAdapterLocation(t *testing.T) {
	utils.SetupContextEnv(t)

	var gotRawQuery string
	var gotAdapterParam string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/system/sync":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(models.Preference{
				MeshAdapters: []*models.Adapter{
					{Location: "adapter & foo#1"},
				},
			})
		case "/api/system/adapters":
			gotRawQuery = r.URL.RawQuery
			gotAdapterParam = r.URL.Query().Get("adapter")
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	tokenPath := filepath.Join(t.TempDir(), "auth.json")
	require.NoError(t, os.WriteFile(tokenPath, []byte(`{"meshery-provider":"None","token":"test-token"}`), 0o600))
	prevTokenFlag := utils.TokenFlag
	utils.TokenFlag = tokenPath
	t.Cleanup(func() { utils.TokenFlag = prevTokenFlag })

	hc := &HealthChecker{
		mctlCfg: &config.MesheryCtlConfig{
			CurrentContext: "local",
			Contexts: map[string]config.Context{
				"local": {Endpoint: srv.URL, Token: "default"},
			},
			Tokens: []config.Token{
				{Name: "default", Location: tokenPath},
			},
		},
		Options: &HealthCheckOptions{PrintLogs: false},
	}

	err := hc.runAdapterHealthChecks("")
	require.NoError(t, err)
	assert.Equal(t, "adapter=adapter+%26+foo%231", gotRawQuery)
	assert.Equal(t, "adapter & foo#1", gotAdapterParam)
}
