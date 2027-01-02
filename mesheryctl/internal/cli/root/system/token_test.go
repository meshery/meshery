package system

import (
	"bytes"
	stderrors "errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheckTokenNameRejectsBlankName(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		wantErr bool
	}{
		{name: "no argument", args: nil, wantErr: true},
		{name: "too many arguments", args: []string{"one", "two"}, wantErr: true},
		{name: "empty name", args: []string{""}, wantErr: true},
		{name: "single space", args: []string{" "}, wantErr: true},
		{name: "multiple spaces", args: []string{"   "}, wantErr: true},
		{name: "whitespace characters", args: []string{" \t\n "}, wantErr: true},
		{name: "valid name", args: []string{"my-token"}},
		{name: "name with surrounding spaces", args: []string{" my token "}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkTokenName(1)(nil, tt.args)
			if tt.wantErr {
				require.Error(t, err)
				assert.Equal(t, utils.ErrInvalidArgumentCode, meshkiterrors.GetCode(err))
				assert.Contains(t, err.Error(), "token name is required")
				return
			}
			assert.NoError(t, err)
		})
	}
}

func TestTokenCreateWhitespaceNameLeavesConfigUnchanged(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	original := `contexts:
  local:
    endpoint: http://localhost:9081
    token: default
current-context: local
tokens:
  - location: auth.json
    name: default
`
	if err := os.WriteFile(configPath, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}

	originalCfgFile := utils.CfgFile
	originalDefaultConfigPath := utils.DefaultConfigPath
	t.Cleanup(func() {
		utils.CfgFile = originalCfgFile
		utils.DefaultConfigPath = originalDefaultConfigPath
		viper.Reset()
		BreakupFunc()
	})

	utils.SetupCustomContextEnv(t, configPath)

	b := utils.SetupMeshkitLoggerTesting(t, false)
	SystemCmd.SetOut(b)
	SystemCmd.SetArgs([]string{"token", "create", "   "})
	err := SystemCmd.Execute()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "token name is required")

	after, readErr := os.ReadFile(configPath)
	require.NoError(t, readErr)
	assert.Equal(t, original, string(after), "whitespace-only create must leave the meshconfig unchanged")
}

func TestTokenCreateWhitespaceFilepathLeavesConfigUnchanged(t *testing.T) {
	for _, path := range []string{" ", "   ", " \t\n "} {
		t.Run(path, func(t *testing.T) {
			configPath := filepath.Join(t.TempDir(), "config.yaml")
			original := `contexts:
  local:
    endpoint: http://localhost:9081
    token: default
current-context: local
tokens:
  - location: auth.json
    name: default
`
			require.NoError(t, os.WriteFile(configPath, []byte(original), 0o644))

			originalCfgFile := utils.CfgFile
			originalDefaultConfigPath := utils.DefaultConfigPath
			t.Cleanup(func() {
				utils.CfgFile = originalCfgFile
				utils.DefaultConfigPath = originalDefaultConfigPath
				tokenPath = ""
				viper.Reset()
				BreakupFunc()
			})

			utils.SetupCustomContextEnv(t, configPath)

			SystemCmd.SetOut(utils.SetupMeshkitLoggerTesting(t, false))
			SystemCmd.SetArgs([]string{"token", "create", "my-token", "-f", path})
			err := SystemCmd.Execute()
			require.Error(t, err)
			assert.Equal(t, utils.ErrInvalidArgumentCode, meshkiterrors.GetCode(err))

			after, readErr := os.ReadFile(configPath)
			require.NoError(t, readErr)
			assert.Equal(t, original, string(after), "a whitespace-only path must leave the meshconfig unchanged")
		})
	}
}

func TestTokenCreateCmd(t *testing.T) {
	// get current directory
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)
	tests := []utils.CmdTestInput{
		{
			Name:                 "create the passed token with default location",
			Args:                 []string{"token", "create", "default2"},
			ExpectedResponse:     "create_default.golden",
			ExpectedResponseYaml: "create_default.yaml",
			ExpectError:          false,
		},
		{
			Name:                 "create the passed token with passed location",
			Args:                 []string{"token", "create", "default2", "-f", "~/.meshery/auth.json"},
			ExpectedResponse:     "create.golden",
			ExpectedResponseYaml: "create.yaml",
			ExpectError:          false,
		},
		{
			Name:                 "creating a token which already exists",
			Args:                 []string{"token", "create", "default"},
			ExpectedResponse:     "create_err.golden",
			ExpectedResponseYaml: "create_err.yaml",
			ExpectError:          true,
		},
		{
			Name:                 "create the passed token with default location and set it as the current token",
			Args:                 []string{"token", "create", "new-token", "--set"},
			ExpectedResponse:     "create_default_set.golden",
			ExpectedResponseYaml: "create_default_set.yaml",
			ExpectError:          false,
		},
		{
			Name:                 "create the passed token with passed location and set it as the current token",
			Args:                 []string{"token", "create", "new-token", "--set"},
			ExpectedResponse:     "create_set.golden",
			ExpectedResponseYaml: "create_set.yaml",
			ExpectError:          false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.Name, func(t *testing.T) {
			utils.SetupCustomContextEnv(t, currDir+"/testdata/token/"+tt.ExpectedResponseYaml)

			// Expected response
			testdatatokenDir := filepath.Join(currDir, "testdata/token")
			golden := utils.NewGoldenFile(t, tt.ExpectedResponse, testdatatokenDir)

			b := utils.SetupMeshkitLoggerTesting(t, false)
			SystemCmd.SetOut(b)
			SystemCmd.SetArgs(tt.Args)
			err := SystemCmd.Execute()
			if err != nil {
				// if we're supposed to get an error
				if tt.ExpectError {
					// write it in file
					if *update {
						golden.Write(err.Error())
					}
					expectedResponse := golden.Load()

					utils.Equals(t, expectedResponse, err.Error())
					return
				}
				t.Error(err)
			}

			//Check the stdout/stderr against the golden file
			actualResponse := b.String()
			if *update {
				golden.Write(actualResponse)
			}
			expectedResponse := golden.Load()
			if expectedResponse != actualResponse {
				t.Errorf("expected response [%v] and actual response [%v] don't match", expectedResponse, actualResponse)
			}

			//Check the modified yaml against the golden file
			path, err := os.Getwd()
			if err != nil {
				t.Error("unable to locate meshery directory")
			}
			filepath := path + "/testdata/token/" + tt.ExpectedResponseYaml
			content, err := os.ReadFile(filepath)
			if err != nil {
				t.Error(err)
			}
			actualResponse = string(content)
			golden = utils.NewGoldenFile(t, tt.ExpectedResponseYaml, testdatatokenDir)
			if *update {
				golden.Write(actualResponse)
			}
			createExpected := golden.Load()
			if actualResponse != createExpected {
				t.Errorf("expected response %v and actual response %v don't match", createExpected, actualResponse)
			}
			if err := utils.Populate(path+"/fixtures/.meshery/config.yaml", filepath); err != nil {
				t.Error(err, "Could not complete test. Unable to configure create test file")
			}
			BreakupFunc()
		})
	}
}
func TestTokenDeleteCmd(t *testing.T) {
	// get current directory
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)
	tests := []utils.CmdTestInput{
		{
			Name:                 "delete a token that a context still uses",
			Args:                 []string{"token", "delete", "default"},
			ExpectedResponse:     "delete_default.golden",
			ExpectedResponseYaml: "delete_default.yaml",
			ExpectError:          true,
		},
		{
			Name:                 "delete the passed token(with a token name that doesn't exist)",
			Args:                 []string{"token", "create", "default2"},
			ExpectedResponse:     "delete.golden",
			ExpectedResponseYaml: "delete_err.yaml",
			ExpectError:          true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.Name, func(t *testing.T) {
			utils.SetupCustomContextEnv(t, currDir+"/testdata/token/"+tt.ExpectedResponseYaml)
			var b *bytes.Buffer

			// Expected response
			testdatatokenDir := filepath.Join(currDir, "testdata/token")
			golden := utils.NewGoldenFile(t, tt.ExpectedResponse, testdatatokenDir)

			b = utils.SetupMeshkitLoggerTesting(t, false)
			SystemCmd.SetOut(b)
			SystemCmd.SetArgs(tt.Args)
			err := SystemCmd.Execute()
			if err != nil {
				// if we're supposed to get an error
				if tt.ExpectError {
					// write it in file
					if *update {
						golden.Write(err.Error())
					}
					expectedResponse := golden.Load()

					utils.Equals(t, expectedResponse, err.Error())
					return
				}
				t.Error(err)
			}

			//Check the stdout/stderr against the golden file
			actualResponse := b.String()
			if *update {
				golden.Write(actualResponse)
			}
			expectedResponse := golden.Load()
			if expectedResponse != actualResponse {
				t.Errorf("expected response [%v] and actual response [%v] don't match", expectedResponse, actualResponse)
			}
			//Skip checking the yamls if we had an error
			if tt.ExpectError {
				return
			}
			//Check the modified yaml against the golden file
			path, err := os.Getwd()
			if err != nil {
				t.Error("unable to locate meshery directory")
			}
			filepath := path + "/testdata/token/" + tt.ExpectedResponseYaml
			content, err := os.ReadFile(filepath)
			if err != nil {
				t.Error(err)
			}
			actualResponse = string(content)
			golden = utils.NewGoldenFile(t, tt.ExpectedResponseYaml, testdatatokenDir)
			if *update {
				golden.Write(actualResponse)
			}
			createExpected := golden.Load()
			if actualResponse != createExpected {
				t.Errorf("expected response %v and actual response %v don't match", createExpected, actualResponse)
			}
			if err := utils.Populate(path+"/fixtures/.meshery/config.yaml", filepath); err != nil {
				t.Error(err, "Could not complete test. Unable to configure create test file")
			}
			BreakupFunc()
		})
	}
}

func TestTokenSetCmd(t *testing.T) {
	// get current directory
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)
	tests := []utils.CmdTestInput{
		{
			Name:                 "set the token for default context",
			Args:                 []string{"token", "set", "DefaultNew"},
			ExpectedResponse:     "set_default.golden",
			ExpectedResponseYaml: "set_default.yaml",
			ExpectError:          false,
		},
		{
			Name:                 "set the token for different context",
			Args:                 []string{"token", "set", "DefaultNew", "--context", "local2"},
			ExpectedResponse:     "set.golden",
			ExpectedResponseYaml: "set.yaml",
			ExpectError:          false,
		},
		// Comment out due to CI failure
		// {
		// 	Name:                 "set the token(without passing any token name)",
		// 	Args:                 []string{"token", "set"},
		// 	ExpectedResponse:     "set_err.golden",
		// 	ExpectedResponseYaml: "set_err.yaml",
		// 	ExpectError:          true,
		// },
	}

	for _, tt := range tests {
		t.Run(tt.Name, func(t *testing.T) {
			utils.SetupCustomContextEnv(t, currDir+"/testdata/token/"+tt.ExpectedResponseYaml)
			var b *bytes.Buffer

			// Expected response
			testdatatokenDir := filepath.Join(currDir, "testdata/token")
			golden := utils.NewGoldenFile(t, tt.ExpectedResponse, testdatatokenDir)

			b = utils.SetupMeshkitLoggerTesting(t, false)
			SystemCmd.SetOut(b)
			SystemCmd.SetArgs(tt.Args)
			err := SystemCmd.Execute()
			if err != nil {
				// if we're supposed to get an error
				if tt.ExpectError {
					// write it in file
					if *update {
						golden.Write(err.Error())
					}
					expectedResponse := golden.Load()

					utils.Equals(t, expectedResponse, err.Error())
					return
				}
				t.Error(err)
			}

			//Check the stdout/stderr against the golden file
			actualResponse := b.String()
			if *update {
				golden.Write(actualResponse)
			}
			expectedResponse := golden.Load()
			if expectedResponse != actualResponse {
				t.Errorf("expected response [%v] and actual response [%v] don't match", expectedResponse, actualResponse)
			}
			//Skip checking the yamls if we had an error
			if tt.ExpectError {
				return
			}
			//Check the modified yaml against the golden file
			path, err := os.Getwd()
			if err != nil {
				t.Error("unable to locate meshery directory")
			}
			filepath := path + "/testdata/token/" + tt.ExpectedResponseYaml
			content, err := os.ReadFile(filepath)
			if err != nil {
				t.Error(err)
			}
			actualResponse = string(content)
			golden = utils.NewGoldenFile(t, tt.ExpectedResponseYaml, testdatatokenDir)
			if *update {
				golden.Write(actualResponse)
			}
			createExpected := golden.Load()
			if actualResponse != createExpected {
				t.Errorf("expected response %v and actual response %v don't match", createExpected, actualResponse)
			}
			if err := utils.Populate(path+"/testdata/token/set_reset.yaml", filepath); err != nil {
				t.Error(err, "Could not complete test. Unable to configure create test file")
			}
			BreakupFunc()
		})
	}
}

func TestTokenSetCmd_NameResolutionAndBlankRejection(t *testing.T) {
	baseConfig := `contexts:
  local:
    endpoint: http://localhost:9081
    token: token-local
    platform: docker
    provider: Meshery
  prod:
    endpoint: http://localhost:9082
    token: token-prod
    platform: kubernetes
    provider: Meshery
current-context: local
tokens:
  - location: auth-local.json
    name: token-local
  - location: auth-prod.json
    name: token-prod
  - location: auth-padded.json
    name: padded-token
  - location: auth-padded2.json
    name: " padded-token "
`

	run := func(t *testing.T, args ...string) (string, *config.MesheryCtlConfig, error) {
		t.Helper()
		configPath := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(configPath, []byte(baseConfig), 0o600); err != nil {
			t.Fatal(err)
		}
		origCfg, origDefault := utils.CfgFile, utils.DefaultConfigPath
		viper.Reset()
		utils.CfgFile = configPath
		utils.DefaultConfigPath = configPath
		t.Cleanup(func() {
			utils.CfgFile = origCfg
			utils.DefaultConfigPath = origDefault
			utils.Log.UpdateErrorLogOutput(os.Stderr)
			viper.Reset()
			BreakupFunc()
		})

		b := utils.SetupMeshkitLoggerTesting(t, false)
		var errBuf bytes.Buffer
		utils.Log.UpdateErrorLogOutput(&errBuf)
		SystemCmd.SetOut(b)
		SystemCmd.SetErr(&errBuf)
		SystemCmd.SetArgs(args)
		err := SystemCmd.Execute()

		v := viper.New()
		v.SetConfigFile(configPath)
		if readErr := v.ReadInConfig(); readErr != nil {
			t.Fatal(readErr)
		}
		cfg, cfgErr := config.GetMesheryCtl(v)
		if cfgErr != nil {
			t.Fatal(cfgErr)
		}
		return b.String() + errBuf.String(), cfg, err
	}

	t.Run("rejects empty token name", func(t *testing.T) {
		_, cfg, err := run(t, "token", "set", "")
		require.Error(t, err)
		assert.Equal(t, utils.ErrInvalidArgumentCode, meshkiterrors.GetCode(err))
		assert.Contains(t, err.Error(), "token name is required")
		assert.Equal(t, "token-local", cfg.Contexts["local"].Token)
		assert.Len(t, cfg.Tokens, 4)
	})

	t.Run("rejects single-space token name", func(t *testing.T) {
		_, cfg, err := run(t, "token", "set", " ")
		require.Error(t, err)
		assert.Equal(t, utils.ErrInvalidArgumentCode, meshkiterrors.GetCode(err))
		assert.Contains(t, err.Error(), "token name is required")
		assert.Equal(t, "token-local", cfg.Contexts["local"].Token)
		assert.Len(t, cfg.Tokens, 4)
	})

	t.Run("rejects multiple-space token name", func(t *testing.T) {
		_, cfg, err := run(t, "token", "set", "   ")
		require.Error(t, err)
		assert.Equal(t, utils.ErrInvalidArgumentCode, meshkiterrors.GetCode(err))
		assert.Contains(t, err.Error(), "token name is required")
		assert.Equal(t, "token-local", cfg.Contexts["local"].Token)
		assert.Len(t, cfg.Tokens, 4)
	})

	t.Run("accepts ordinary valid token name", func(t *testing.T) {
		out, cfg, err := run(t, "token", "set", "token-local", "-c", "local")
		require.NoError(t, err)
		assert.Contains(t, out, "Token token-local set for context local")
		assert.Equal(t, "token-local", cfg.Contexts["local"].Token)
		assert.Len(t, cfg.Tokens, 4)
	})

	t.Run("padded input resolves to unpadded existing token", func(t *testing.T) {
		out, cfg, err := run(t, "token", "set", "  token-local  ", "-c", "local")
		require.NoError(t, err)
		assert.Contains(t, out, "Token token-local set for context local")
		assert.Equal(t, "token-local", cfg.Contexts["local"].Token)
		assert.Len(t, cfg.Tokens, 4)
	})

	t.Run("exact padded-name match takes precedence over trimmed-name match", func(t *testing.T) {
		out, cfg, err := run(t, "token", "set", " padded-token ", "-c", "local")
		require.NoError(t, err)
		assert.Contains(t, out, "Token  padded-token  set for context local")
		assert.Equal(t, " padded-token ", cfg.Contexts["local"].Token)
		assert.Len(t, cfg.Tokens, 4)
	})

	t.Run("unpadded token remains selectable when padded counterpart exists", func(t *testing.T) {
		out, cfg, err := run(t, "token", "set", "padded-token", "-c", "local")
		require.NoError(t, err)
		assert.Contains(t, out, "Token padded-token set for context local")
		assert.Equal(t, "padded-token", cfg.Contexts["local"].Token)
		assert.Len(t, cfg.Tokens, 4)
	})

	t.Run("missing token returns not-found error without mutating config", func(t *testing.T) {
		_, cfg, err := run(t, "token", "set", " missing ", "-c", "prod")
		require.Error(t, err)
		assert.Equal(t, ErrAssignTokenCode, meshkiterrors.GetCode(err))
		assert.Contains(t, err.Error(), `token " missing " does not exist in meshconfig`)
		assert.Equal(t, "token-prod", cfg.Contexts["prod"].Token)
		assert.Len(t, cfg.Tokens, 4)
	})

	t.Run("missing token without whitespace returns not-found error", func(t *testing.T) {
		_, cfg, err := run(t, "token", "set", "nonexistent", "-c", "prod")
		require.Error(t, err)
		assert.Equal(t, ErrAssignTokenCode, meshkiterrors.GetCode(err))
		assert.Contains(t, err.Error(), `token "nonexistent" does not exist in meshconfig`)
		assert.Equal(t, "token-prod", cfg.Contexts["prod"].Token)
		assert.Len(t, cfg.Tokens, 4)
	})
}

func TestTokenViewCmd(t *testing.T) {
	// get current directory
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)
	utils.SetupCustomContextEnv(t, currDir+"/testdata/token/view.yaml")
	tests := []utils.CmdTestInput{
		{
			Name:             "view the default2 token",
			Args:             []string{"token", "view", "default2"},
			ExpectedResponse: "view.golden",
		},
		{
			Name:             "view with token name unspecified",
			Args:             []string{"token", "view"},
			ExpectedResponse: "view_err.golden",
			ExpectError:      true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.Name, func(t *testing.T) {
			var b *bytes.Buffer

			// Expected response
			testdatatokenDir := filepath.Join(currDir, "testdata/token")
			golden := utils.NewGoldenFile(t, tt.ExpectedResponse, testdatatokenDir)

			b = utils.SetupMeshkitLoggerTesting(t, false)
			SystemCmd.SetOut(b)
			SystemCmd.SetArgs(tt.Args)
			err := SystemCmd.Execute()
			if err != nil {
				// if we're supposed to get an error
				if tt.ExpectError {
					// write it in file
					if *update {
						golden.Write(err.Error())
					}
					expectedResponse := golden.Load()

					utils.Equals(t, expectedResponse, err.Error())
					return
				}
				t.Error(err)
			}

			//Check the stdout/stderr against the golden file
			actualResponse := b.String()
			if *update {
				golden.Write(actualResponse)
			}
			expectedResponse := golden.Load()
			if expectedResponse != actualResponse {
				t.Errorf("expected response [%v] and actual response [%v] don't match", expectedResponse, actualResponse)
			}
			BreakupFunc()
		})
	}
}
func TestTokenListCmd(t *testing.T) {
	// get current directory
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)
	utils.SetupCustomContextEnv(t, currDir+"/testdata/token/list.yaml")
	tests := []utils.CmdTestInput{
		{
			Name:             "list all available tokens",
			Args:             []string{"token", "list"},
			ExpectedResponse: "list.golden",
		},
		{
			Name:             "list command with an extra argument passed to token",
			Args:             []string{"token", "list", "random"},
			ExpectedResponse: "list_err.golden",
			ExpectError:      true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.Name, func(t *testing.T) {
			var b *bytes.Buffer

			// Expected response
			testdatatokenDir := filepath.Join(currDir, "testdata/token")
			golden := utils.NewGoldenFile(t, tt.ExpectedResponse, testdatatokenDir)

			b = utils.SetupMeshkitLoggerTesting(t, false)
			SystemCmd.SetOut(b)
			SystemCmd.SetArgs(tt.Args)
			err := SystemCmd.Execute()
			if err != nil {
				// if we're supposed to get an error
				if tt.ExpectError {
					// write it in file
					if *update {
						golden.Write(err.Error())
					}
					expectedResponse := golden.Load()

					utils.Equals(t, expectedResponse, err.Error())
					return
				}
				t.Error(err)
			}

			//Check the stdout/stderr against the golden file
			actualResponse := b.String()
			if *update {
				golden.Write(actualResponse)
			}
			expectedResponse := golden.Load()
			if expectedResponse != actualResponse {
				t.Errorf("expected response [%v] and actual response [%v] don't match", expectedResponse, actualResponse)
			}
			BreakupFunc()
		})
	}
}

func TestTokenCreateUsesActiveConfigPath(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}

	currDir := filepath.Dir(filename)
	activeConfigPath := filepath.Join(currDir, "testdata/token/create_default.yaml")
	defaultConfigPath := filepath.Join(currDir, "testdata/token/list.yaml")

	activeOriginal, err := os.ReadFile(activeConfigPath)
	if err != nil {
		t.Fatal(err)
	}

	defaultOriginal, err := os.ReadFile(defaultConfigPath)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		_ = os.WriteFile(activeConfigPath, activeOriginal, 0o644)
		_ = os.WriteFile(defaultConfigPath, defaultOriginal, 0o644)
		BreakupFunc()
	})

	utils.SetupCustomContextEnv(t, activeConfigPath)
	utils.DefaultConfigPath = defaultConfigPath
	tokenPath = ""
	set = false
	tempContext = ""

	b := utils.SetupMeshkitLoggerTesting(t, false)
	SystemCmd.SetOut(b)
	SystemCmd.SetArgs([]string{"token", "create", "regression-token"})

	if err := SystemCmd.Execute(); err != nil {
		t.Fatal(err)
	}

	activeUpdated, err := os.ReadFile(activeConfigPath)
	if err != nil {
		t.Fatal(err)
	}

	defaultUpdated, err := os.ReadFile(defaultConfigPath)
	if err != nil {
		t.Fatal(err)
	}

	assert.Contains(t, string(activeUpdated), "name: regression-token", "expected active config %s to be updated with the new token", activeConfigPath)
	assert.NotContains(t, string(defaultUpdated), "name: regression-token", "expected default config %s to remain unchanged", defaultConfigPath)
}

func TestTokenListAndViewReturnErrors(t *testing.T) {
	missingTokenConfig := `contexts:
  local:
    endpoint: http://localhost:9081
    token: missing-token
    platform: docker
    provider: Meshery
current-context: local
tokens:
  - location: auth.json
    name: default
`
	malformedConfig := "contexts: [\n  bad yaml"
	invalidMeshConfig := "contexts: invalid\n"

	tests := []struct {
		name         string
		config       string
		args         []string
		expectedCode string
	}{
		{
			name:         "view fails when the current context has no matching token",
			config:       missingTokenConfig,
			args:         []string{"token", "view"},
			expectedCode: ErrTokenContextCode,
		},
		{
			name:         "view fails when the meshconfig cannot be parsed",
			config:       malformedConfig,
			args:         []string{"token", "view"},
			expectedCode: utils.ErrReadConfigFileCode,
		},
		{
			name:         "list fails when the meshconfig cannot be parsed",
			config:       malformedConfig,
			args:         []string{"token", "list"},
			expectedCode: utils.ErrReadConfigFileCode,
		},
		{
			name:         "view fails when the meshconfig cannot be unmarshaled",
			config:       invalidMeshConfig,
			args:         []string{"token", "view"},
			expectedCode: config.ErrInvalidMeshConfigCode,
		},
		{
			name:         "list fails when the meshconfig cannot be unmarshaled",
			config:       invalidMeshConfig,
			args:         []string{"token", "list"},
			expectedCode: config.ErrInvalidMeshConfigCode,
		},
	}

	originalCfgFile := utils.CfgFile
	originalDefaultConfigPath := utils.DefaultConfigPath
	t.Cleanup(func() {
		utils.CfgFile = originalCfgFile
		utils.DefaultConfigPath = originalDefaultConfigPath
		viper.Reset()
	})

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			configPath := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(configPath, []byte(tt.config), 0o644); err != nil {
				t.Fatal(err)
			}
			viper.Reset()
			utils.CfgFile = configPath
			utils.DefaultConfigPath = configPath

			b := utils.SetupMeshkitLoggerTesting(t, false)
			SystemCmd.SetOut(b)
			SystemCmd.SetArgs(tt.args)
			err := SystemCmd.Execute()

			assert.Error(t, err)
			assert.Equal(t, tt.expectedCode, meshkiterrors.GetCode(err))
			BreakupFunc()
		})
	}
}

// TestTokenViewCmd_NonExistentTokenWithSilentFlag tests that token view fails immediately
// without prompting when passed a non-existent token with the silent flag (-y / --yes).
func TestTokenViewCmd_NonExistentTokenWithSilentFlag(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)
	utils.SetupCustomContextEnv(t, currDir+"/testdata/token/view.yaml")

	originalSilentFlag := utils.SilentFlag
	utils.SilentFlag = false
	t.Cleanup(func() {
		utils.SilentFlag = originalSilentFlag
	})

	b := utils.SetupMeshkitLoggerTesting(t, false)
	SystemCmd.SetOut(b)
	SystemCmd.SetArgs([]string{"token", "view", "nonexistent-token", "-y"})
	err := SystemCmd.Execute()
	assert.Error(t, err)
	assert.Contains(t, err.Error(), `token "nonexistent-token" not found in config`)
	BreakupFunc()
}

// TestTokenViewCmd_NoTokensConfigured tests that token view fails immediately without hanging
// when attempting to view a token and no other tokens are configured in the meshconfig.
func TestTokenViewCmd_NoTokensConfigured(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	sampleMeshConfig := `contexts:
  local:
    endpoint: http://localhost:9081
    token: default
current-context: local
tokens: []
`
	if err := os.WriteFile(configPath, []byte(sampleMeshConfig), 0o644); err != nil {
		t.Fatal(err)
	}
	viper.Reset()
	originalCfgFile := utils.CfgFile
	originalDefaultConfigPath := utils.DefaultConfigPath
	utils.CfgFile = configPath
	utils.DefaultConfigPath = configPath
	t.Cleanup(func() {
		utils.CfgFile = originalCfgFile
		utils.DefaultConfigPath = originalDefaultConfigPath
		viper.Reset()
	})

	b := utils.SetupMeshkitLoggerTesting(t, false)
	SystemCmd.SetOut(b)
	SystemCmd.SetArgs([]string{"token", "view", "any-token"})
	err := SystemCmd.Execute()
	assert.Error(t, err)
	assert.Contains(t, err.Error(), `token "any-token" not found in config`)
	BreakupFunc()
}

func TestTokenViewCmd_TooManyArgs(t *testing.T) {
	b := utils.SetupMeshkitLoggerTesting(t, false)
	SystemCmd.SetOut(b)
	SystemCmd.SetArgs([]string{"token", "view", "token1", "token2"})
	err := SystemCmd.Execute()
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "too many arguments specified")
	assert.Contains(t, err.Error(), viewTokenUsageMsg)
	BreakupFunc()
}

func TestTokenViewCmd_ConflictingAllFlag(t *testing.T) {
	b := utils.SetupMeshkitLoggerTesting(t, false)
	SystemCmd.SetOut(b)
	SystemCmd.SetArgs([]string{"token", "view", "token1", "--all"})
	err := SystemCmd.Execute()
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "cannot specify both a token name and --all flag")
	assert.Contains(t, err.Error(), viewTokenUsageMsg)
	viewAllTokens = false
	BreakupFunc()
}

func TestTokenCmdRespectsContextFlag(t *testing.T) {
	baseConfig := `contexts:
  local:
    endpoint: http://localhost:9081
    token: token-local
    platform: docker
    provider: Meshery
  local2:
    endpoint: http://localhost:9082
    token: token-local2
    platform: kubernetes
    provider: Meshery
current-context: local
tokens:
  - location: auth-local.json
    name: token-local
  - location: auth-local2.json
    name: token-local2
`

	setupTempConfig := func(t *testing.T) string {
		t.Helper()
		configPath := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(configPath, []byte(baseConfig), 0o644); err != nil {
			t.Fatal(err)
		}

		origCfg := utils.CfgFile
		origDefault := utils.DefaultConfigPath
		viper.Reset()
		utils.CfgFile = configPath
		utils.DefaultConfigPath = configPath

		t.Cleanup(func() {
			utils.CfgFile = origCfg
			utils.DefaultConfigPath = origDefault
			tokenPath = ""
			set = false
			viewAllTokens = false
			viper.Reset()
			BreakupFunc()
		})
		return configPath
	}

	readMeshConfig := func(t *testing.T, configPath string) *config.MesheryCtlConfig {
		t.Helper()
		viper.Reset()
		viper.SetConfigFile(configPath)
		if err := viper.ReadInConfig(); err != nil {
			t.Fatalf("read config: %v", err)
		}
		mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
		if err != nil {
			t.Fatalf("parse meshconfig: %v", err)
		}
		return mctlCfg
	}

	t.Run("set respects -c, --context, parent -c, and active default", func(t *testing.T) {
		cases := []struct {
			name            string
			args            []string
			wantLocalToken  string
			wantLocal2Token string
			wantErr         bool
		}{
			{
				name:            "set with -c targets local2",
				args:            []string{"token", "set", "token-local", "-c", "local2"},
				wantLocalToken:  "token-local",
				wantLocal2Token: "token-local",
			},
			{
				name:            "set with --context targets local2",
				args:            []string{"token", "set", "token-local", "--context", "local2"},
				wantLocalToken:  "token-local",
				wantLocal2Token: "token-local",
			},
			{
				name:            "set with parent -c targets local2",
				args:            []string{"-c", "local2", "token", "set", "token-local"},
				wantLocalToken:  "token-local",
				wantLocal2Token: "token-local",
			},
			{
				name:            "set without flag updates current-context from configPath even when viper is fresh",
				args:            []string{"token", "set", "token-local2"},
				wantLocalToken:  "token-local2",
				wantLocal2Token: "token-local2",
			},
			{
				name:    "set with unknown -c returns error without mutating config",
				args:    []string{"token", "set", "token-local2", "-c", "missing-ctx"},
				wantErr: true,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				configPath := setupTempConfig(t)
				b := utils.SetupMeshkitLoggerTesting(t, false)
				var errBuf bytes.Buffer
				utils.Log.UpdateErrorLogOutput(&errBuf)
				t.Cleanup(func() {
					utils.Log.UpdateErrorLogOutput(os.Stderr)
				})
				SystemCmd.SetOut(b)
				SystemCmd.SetArgs(tc.args)
				err := SystemCmd.Execute()
				if tc.wantErr {
					assert.Error(t, err)
					assert.Equal(t, ErrAssignTokenCode, meshkiterrors.GetCode(err))
					// Returned for the root command to print once, not logged as well.
					assert.Contains(t, err.Error(), "Short Description: Unable to assign token to context")
					assert.Contains(t, err.Error(), "Suggested Remediation:")
					assert.NotContains(t, errBuf.String(), "Short Description: Unable to assign token to context")
					cfg := readMeshConfig(t, configPath)
					assert.Equal(t, "token-local", cfg.Contexts["local"].Token)
					assert.Equal(t, "token-local2", cfg.Contexts["local2"].Token)
					return
				}
				assert.NoError(t, err)
				cfg := readMeshConfig(t, configPath)
				assert.Equal(t, tc.wantLocalToken, cfg.Contexts["local"].Token)
				assert.Equal(t, tc.wantLocal2Token, cfg.Contexts["local2"].Token)
			})
		}
	})

	t.Run("create --set respects -c and --context", func(t *testing.T) {
		createCases := []struct {
			name string
			args []string
		}{
			{
				name: "create --set with -c",
				args: []string{"token", "create", "ci-tok", "-f", "ci.json", "--set", "-c", "local2"},
			},
			{
				name: "create --set with --context",
				args: []string{"token", "create", "ci-tok", "-f", "ci.json", "--set", "--context", "local2"},
			},
		}
		for _, tc := range createCases {
			t.Run(tc.name, func(t *testing.T) {
				configPath := setupTempConfig(t)
				b := utils.SetupMeshkitLoggerTesting(t, false)
				SystemCmd.SetOut(b)
				SystemCmd.SetArgs(tc.args)
				err := SystemCmd.Execute()
				assert.NoError(t, err)
				assert.Contains(t, b.String(), "Token: ci-tok set on context local2.")

				cfg := readMeshConfig(t, configPath)
				assert.Equal(t, "token-local", cfg.Contexts["local"].Token)
				assert.Equal(t, "ci-tok", cfg.Contexts["local2"].Token)
			})
		}

		t.Run("create --set with unknown -c rolls back token", func(t *testing.T) {
			configPath := setupTempConfig(t)
			b := utils.SetupMeshkitLoggerTesting(t, false)
			var errBuf bytes.Buffer
			utils.Log.UpdateErrorLogOutput(&errBuf)
			t.Cleanup(func() {
				utils.Log.UpdateErrorLogOutput(os.Stderr)
			})
			SystemCmd.SetOut(b)
			SystemCmd.SetArgs([]string{"token", "create", "orphan-tok", "-f", "orphan.json", "--set", "-c", "missing-ctx"})
			err := SystemCmd.Execute()
			assert.Error(t, err)
			assert.Equal(t, ErrAssignTokenCode, meshkiterrors.GetCode(err))
			assert.Contains(t, err.Error(), "Short Description: Unable to assign token to context")
			assert.Contains(t, err.Error(), "Suggested Remediation:")
			assert.NotContains(t, errBuf.String(), "Short Description: Unable to assign token to context")
			assert.NotContains(t, b.String(), "Token orphan-tok created.", "a token that was rolled back must not be reported as created")
			assert.Contains(t, err.Error(), "orphan-tok")
			assert.Contains(t, err.Error(), "missing-ctx")
			cfg := readMeshConfig(t, configPath)
			assert.Len(t, cfg.Tokens, 2, "failed create --set -c should not leave an orphaned token")
			assert.Equal(t, "token-local", cfg.Contexts["local"].Token)
		})
	})

	t.Run("view respects -c, --context, parent -c, and errors on missing context", func(t *testing.T) {
		viewCases := []struct {
			name string
			args []string
		}{
			{
				name: "view with -c",
				args: []string{"token", "view", "-c", "local2"},
			},
			{
				name: "view with --context",
				args: []string{"token", "view", "--context", "local2"},
			},
			{
				name: "view with parent -c",
				args: []string{"-c", "local2", "token", "view"},
			},
		}
		for _, tc := range viewCases {
			t.Run(tc.name, func(t *testing.T) {
				setupTempConfig(t)
				b := utils.SetupMeshkitLoggerTesting(t, false)
				SystemCmd.SetOut(b)
				SystemCmd.SetArgs(tc.args)
				err := SystemCmd.Execute()
				assert.NoError(t, err)
				out := b.String()
				assert.Contains(t, out, "token: token-local2")
				assert.Contains(t, out, "location: auth-local2.json")
				assert.NotContains(t, out, "token: token-local\n")
			})
		}

		t.Run("view with unknown -c returns error", func(t *testing.T) {
			setupTempConfig(t)
			b := utils.SetupMeshkitLoggerTesting(t, false)
			SystemCmd.SetOut(b)
			SystemCmd.SetArgs([]string{"token", "view", "-c", "missing-ctx"})
			err := SystemCmd.Execute()
			assert.Error(t, err)
			assert.Equal(t, ErrTokenContextCode, meshkiterrors.GetCode(err))
		})
	})

	t.Run("assignTokenWithRollback succeeds without calling deleteFn", func(t *testing.T) {
		deleteCalled := false
		err := assignTokenWithRollback(
			"orphan-tok",
			"/tmp/config.yaml",
			"local2",
			func(_, _, _ string) error { return nil },
			func(_, _ string) error {
				deleteCalled = true
				return nil
			},
		)
		assert.NoError(t, err)
		assert.False(t, deleteCalled)
	})

	t.Run("assignTokenWithRollback returns MeshKit assign error when rollback succeeds", func(t *testing.T) {
		setErr := stderrors.New("context missing-ctx does not exist")
		var deletedToken, deletedConfigPath string

		err := assignTokenWithRollback(
			"orphan-tok",
			"/tmp/config.yaml",
			"missing-ctx",
			func(_, _, _ string) error { return setErr },
			func(tokenName, configPath string) error {
				deletedToken = tokenName
				deletedConfigPath = configPath
				return nil
			},
		)
		assert.Error(t, err)
		assert.Equal(t, "orphan-tok", deletedToken)
		assert.Equal(t, "/tmp/config.yaml", deletedConfigPath)
		assert.ErrorIs(t, err, setErr)
		assert.Equal(t, ErrAssignTokenCode, meshkiterrors.GetCode(err))
		assert.NotEqual(t, "None", meshkiterrors.GetCause(err))
		assert.NotEqual(t, "None", meshkiterrors.GetRemedy(err))
		assert.Contains(t, err.Error(), "orphan-tok")
		assert.Contains(t, err.Error(), "missing-ctx")
		assert.Contains(t, err.Error(), `Could not set token "orphan-tok" on context missing-ctx`)
		assert.NotContains(t, err.Error(), "manual cleanup may be required")
	})

	t.Run("assignTokenWithRollback returns MeshKit rollback error preserving both causes", func(t *testing.T) {
		setErr := stderrors.New("context missing-ctx does not exist")
		cleanupErr := stderrors.New("permission denied")

		err := assignTokenWithRollback(
			"orphan-tok",
			"/tmp/config.yaml",
			"missing-ctx",
			func(_, _, _ string) error { return setErr },
			func(_, _ string) error { return cleanupErr },
		)
		assert.Error(t, err)
		assert.ErrorIs(t, err, setErr)
		assert.ErrorIs(t, err, cleanupErr)
		assert.Equal(t, ErrTokenRollbackCode, meshkiterrors.GetCode(err))
		assert.NotEqual(t, "None", meshkiterrors.GetCause(err))
		assert.Contains(t, meshkiterrors.GetRemedy(err), "token delete")
		assert.Contains(t, err.Error(), "orphan-tok")
		assert.Contains(t, err.Error(), "missing-ctx")
		assert.Contains(t, err.Error(), "manual cleanup may be required")
		assert.Contains(t, err.Error(), `Could not set token "orphan-tok" on context missing-ctx`)
	})

	t.Run("token MeshKit error builders handle nil inputs safely", func(t *testing.T) {
		assert.NoError(t, ErrAssignToken(nil, "tok", "local"))
		assert.NoError(t, ErrTokenRollback("tok", "local", nil, nil))
	})
}

// TestTokenSetAndDeleteKeepContextTokensResolvable covers the two ways a context
// could end up naming a token that meshconfig does not define. Requests then fell
// back to ~/.meshery/auth.json, sending that token to the context's server.
func TestTokenSetAndDeleteKeepContextTokensResolvable(t *testing.T) {
	baseConfig := `contexts:
  local:
    endpoint: http://localhost:9081
    token: token-local
    platform: docker
    provider: Meshery
  prod:
    endpoint: http://localhost:9082
    token: token-prod
    platform: kubernetes
    provider: Meshery
current-context: local
tokens:
  - location: auth-local.json
    name: token-local
  - location: auth-prod.json
    name: token-prod
  - location: auth-spare.json
    name: token-spare
`

	run := func(t *testing.T, args ...string) (string, *config.MesheryCtlConfig, error) {
		t.Helper()
		configPath := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(configPath, []byte(baseConfig), 0o600); err != nil {
			t.Fatal(err)
		}
		origCfg, origDefault := utils.CfgFile, utils.DefaultConfigPath
		viper.Reset()
		utils.CfgFile = configPath
		utils.DefaultConfigPath = configPath
		t.Cleanup(func() {
			utils.CfgFile = origCfg
			utils.DefaultConfigPath = origDefault
			utils.Log.UpdateErrorLogOutput(os.Stderr)
			viper.Reset()
			BreakupFunc()
		})

		b := utils.SetupMeshkitLoggerTesting(t, false)
		var errBuf bytes.Buffer
		utils.Log.UpdateErrorLogOutput(&errBuf)
		SystemCmd.SetOut(b)
		SystemCmd.SetArgs(args)
		err := SystemCmd.Execute()

		v := viper.New()
		v.SetConfigFile(configPath)
		if readErr := v.ReadInConfig(); readErr != nil {
			t.Fatal(readErr)
		}
		cfg, cfgErr := config.GetMesheryCtl(v)
		if cfgErr != nil {
			t.Fatal(cfgErr)
		}
		return b.String() + errBuf.String(), cfg, err
	}

	t.Run("set rejects a token name that is not in meshconfig", func(t *testing.T) {
		out, cfg, err := run(t, "token", "set", "token-prodd", "-c", "prod")
		require.Error(t, err)
		assert.Equal(t, ErrAssignTokenCode, meshkiterrors.GetCode(err))
		assert.Contains(t, err.Error(), `token "token-prodd" does not exist`)
		assert.NotContains(t, out, "Short Description: Unable to assign token to context")
		assert.Equal(t, "token-prod", cfg.Contexts["prod"].Token)
		assert.Len(t, cfg.Tokens, 3)
	})

	t.Run("delete refuses a token that a context still uses", func(t *testing.T) {
		_, cfg, err := run(t, "token", "delete", "token-prod")
		require.Error(t, err)
		assert.Contains(t, err.Error(), `token "token-prod" is still used by context(s) prod`)
		assert.Len(t, cfg.Tokens, 3)
		assert.Equal(t, "token-prod", cfg.Contexts["prod"].Token)
	})

	t.Run("delete removes a token that no context uses", func(t *testing.T) {
		out, cfg, err := run(t, "token", "delete", "token-spare")
		assert.NoError(t, err)
		assert.Contains(t, out, "Token token-spare deleted.")
		assert.Len(t, cfg.Tokens, 2)
	})
}

func TestTokenCreateLocationResolution(t *testing.T) {
	setupTestConfig := func(t *testing.T) string {
		t.Helper()
		configPath := filepath.Join(t.TempDir(), "config.yaml")
		initial := `contexts:
  local:
    endpoint: http://localhost:9081
    token: default
current-context: local
tokens:
  - location: auth.json
    name: default
`
		require.NoError(t, os.WriteFile(configPath, []byte(initial), 0o644))

		originalCfgFile := utils.CfgFile
		originalDefaultConfigPath := utils.DefaultConfigPath
		originalTokenPath := tokenPath
		originalSet := set
		originalOut := SystemCmd.OutOrStdout()
		originalErr := SystemCmd.ErrOrStderr()
		t.Cleanup(func() {
			SystemCmd.SetOut(originalOut)
			SystemCmd.SetErr(originalErr)
			SystemCmd.SetArgs(nil)
			tokenPath = originalTokenPath
			set = originalSet
			utils.CfgFile = originalCfgFile
			utils.DefaultConfigPath = originalDefaultConfigPath
			viper.Reset()
			BreakupFunc()
		})

		utils.SetupCustomContextEnv(t, configPath)
		return configPath
	}

	readTokens := func(t *testing.T, configPath string) map[string]config.Token {
		t.Helper()
		v := viper.New()
		v.SetConfigFile(configPath)
		require.NoError(t, v.ReadInConfig())
		cfg, err := config.GetMesheryCtl(v)
		require.NoError(t, err)

		byName := make(map[string]config.Token, len(cfg.Tokens))
		for _, tok := range cfg.Tokens {
			byName[tok.Name] = tok
		}
		return byName
	}

	t.Run("resolves existing relative file in cwd to absolute path", func(t *testing.T) {
		configPath := setupTestConfig(t)
		workDir := t.TempDir()
		relFile := "mytoken.json"
		require.NoError(t, os.WriteFile(filepath.Join(workDir, relFile), []byte(`{"token":"abc"}`), 0o600))
		expectedAbs, err := filepath.EvalSymlinks(filepath.Join(workDir, relFile))
		if err != nil {
			expectedAbs = filepath.Join(workDir, relFile)
		}

		t.Chdir(workDir)
		b := utils.SetupMeshkitLoggerTesting(t, false)
		SystemCmd.SetOut(b)
		tokenPath = ""
		set = false
		SystemCmd.SetArgs([]string{"token", "create", "rel-token", "-f", relFile, "--set"})
		require.NoError(t, SystemCmd.Execute())

		tokens := readTokens(t, configPath)
		tok, ok := tokens["rel-token"]
		require.True(t, ok)
		assert.True(t, filepath.IsAbs(tok.Location), "expected absolute path, got %q", tok.Location)
		resolvedActual, err := filepath.EvalSymlinks(tok.Location)
		if err != nil {
			resolvedActual = tok.Location
		}
		assert.Equal(t, expectedAbs, resolvedActual)

		// Downstream resolution via GetTokenLocation works from any working directory.
		t.Chdir(t.TempDir())
		downstreamLoc, err := utils.GetTokenLocation(tok)
		require.NoError(t, err)
		assert.Equal(t, tok.Location, downstreamLoc)
	})

	t.Run("preserves absolute file path", func(t *testing.T) {
		configPath := setupTestConfig(t)
		absFile := filepath.Join(t.TempDir(), "abs-token.json")

		b := utils.SetupMeshkitLoggerTesting(t, false)
		SystemCmd.SetOut(b)
		tokenPath = ""
		set = false
		SystemCmd.SetArgs([]string{"token", "create", "abs-token", "-f", absFile})
		require.NoError(t, SystemCmd.Execute())

		tokens := readTokens(t, configPath)
		tok, ok := tokens["abs-token"]
		require.True(t, ok)
		assert.Equal(t, absFile, tok.Location)

		downstreamLoc, err := utils.GetTokenLocation(tok)
		require.NoError(t, err)
		assert.Equal(t, absFile, downstreamLoc)
	})

	t.Run("preserves default auth.json when -f is omitted", func(t *testing.T) {
		configPath := setupTestConfig(t)

		b := utils.SetupMeshkitLoggerTesting(t, false)
		SystemCmd.SetOut(b)
		tokenPath = ""
		set = false
		SystemCmd.SetArgs([]string{"token", "create", "default-loc-token"})
		require.NoError(t, SystemCmd.Execute())

		tokens := readTokens(t, configPath)
		tok, ok := tokens["default-loc-token"]
		require.True(t, ok)
		assert.Equal(t, "auth.json", tok.Location)

		downstreamLoc, err := utils.GetTokenLocation(tok)
		require.NoError(t, err)
		assert.Equal(t, filepath.Join(utils.MesheryFolder, "auth.json"), downstreamLoc)
	})

	t.Run("preserves non-existing relative filename for MesheryFolder resolution", func(t *testing.T) {
		configPath := setupTestConfig(t)
		t.Chdir(t.TempDir())

		b := utils.SetupMeshkitLoggerTesting(t, false)
		SystemCmd.SetOut(b)
		tokenPath = ""
		set = false
		SystemCmd.SetArgs([]string{"token", "create", "meshery-dir-token", "-f", "custom-auth.json"})
		require.NoError(t, SystemCmd.Execute())

		tokens := readTokens(t, configPath)
		tok, ok := tokens["meshery-dir-token"]
		require.True(t, ok)
		assert.Equal(t, "custom-auth.json", tok.Location)

		downstreamLoc, err := utils.GetTokenLocation(tok)
		require.NoError(t, err)
		assert.Equal(t, filepath.Join(utils.MesheryFolder, "custom-auth.json"), downstreamLoc)
	})

	t.Run("preserves tilde-prefixed path", func(t *testing.T) {
		configPath := setupTestConfig(t)

		b := utils.SetupMeshkitLoggerTesting(t, false)
		SystemCmd.SetOut(b)
		tokenPath = ""
		set = false
		SystemCmd.SetArgs([]string{"token", "create", "tilde-token", "-f", "~/.meshery/tilde.json"})
		require.NoError(t, SystemCmd.Execute())

		tokens := readTokens(t, configPath)
		tok, ok := tokens["tilde-token"]
		require.True(t, ok)
		assert.Equal(t, "~/.meshery/tilde.json", tok.Location)

		downstreamLoc, err := utils.GetTokenLocation(tok)
		require.NoError(t, err)
		assert.Equal(t, tok.GetLocation(), downstreamLoc)
	})

	t.Run("preserves file identity for symlinked parent traversal paths", func(t *testing.T) {
		configPath := setupTestConfig(t)
		workDir := t.TempDir()
		targetDir := filepath.Join(workDir, "nested", "dir")
		require.NoError(t, os.MkdirAll(targetDir, 0o755))

		realToken := filepath.Join(workDir, "nested", "sym-token.json")
		require.NoError(t, os.WriteFile(realToken, []byte(`{"token":"sym"}`), 0o600))
		expectedAbs, err := filepath.EvalSymlinks(realToken)
		if err != nil {
			expectedAbs = realToken
		}

		linkPath := filepath.Join(workDir, "link")
		if err := os.Symlink(targetDir, linkPath); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}

		t.Chdir(workDir)
		b := utils.SetupMeshkitLoggerTesting(t, false)
		SystemCmd.SetOut(b)
		tokenPath = ""
		set = false
		// Build the traversal path without filepath.Join so Go does not lexically
		// collapse "link/.." before createTokenCmd sees it.
		symlinkTraversalPath := "link" + string(filepath.Separator) + ".." + string(filepath.Separator) + "sym-token.json"
		SystemCmd.SetArgs([]string{"token", "create", "symlink-rel-token", "-f", symlinkTraversalPath, "--set"})
		require.NoError(t, SystemCmd.Execute())

		tokens := readTokens(t, configPath)
		tok, ok := tokens["symlink-rel-token"]
		require.True(t, ok)
		assert.Equal(t, expectedAbs, tok.Location)

		t.Chdir(t.TempDir())
		downstreamLoc, err := utils.GetTokenLocation(tok)
		require.NoError(t, err)
		assert.Equal(t, expectedAbs, downstreamLoc)
		data, err := os.ReadFile(downstreamLoc)
		require.NoError(t, err)
		assert.Equal(t, `{"token":"sym"}`, string(data))
	})
}
