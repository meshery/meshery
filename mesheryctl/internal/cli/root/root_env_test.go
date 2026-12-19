package root

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInitConfigKeepsMeshconfigSectionsFromEnvironment(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(configPath, []byte(`contexts:
  local:
    endpoint: http://localhost:9081
    token: default
current-context: local
tokens:
  - name: default
    location: auth.json
`), 0o600))

	originalCfgFile, originalUtilsCfgFile, originalLog := cfgFile, utils.CfgFile, utils.Log
	originalKubeConfig, originalConfigPath := utils.KubeConfig, utils.ConfigPath
	t.Cleanup(func() {
		cfgFile, utils.CfgFile, utils.Log = originalCfgFile, originalUtilsCfgFile, originalLog
		utils.KubeConfig, utils.ConfigPath = originalKubeConfig, originalConfigPath
		viper.Reset()
	})
	viper.Reset()
	utils.SetupMeshkitLoggerTesting(t, false)
	cfgFile = configPath

	for _, name := range []string{"CONTEXTS", "CONTEXTS.", "CONTEXTS.LOCAL.ENDPOINT", "TOKENS", "TOKENS."} {
		t.Setenv(name, "unrelated")
	}
	t.Setenv("MESHERY_SERVER_CALLBACK_URL", "https://example.com/api/user/token")
	initConfig()

	cfg, err := config.GetMesheryCtl(viper.GetViper())
	require.NoError(t, err)
	assert.Equal(t, "http://localhost:9081", cfg.Contexts["local"].Endpoint)
	assert.Equal(t, []config.Token{{Name: "default", Location: "auth.json"}}, cfg.Tokens)
	// Documented variables are still read from the environment.
	assert.Equal(t, "https://example.com/api/user/token", viper.GetString("MESHERY_SERVER_CALLBACK_URL"))
}
