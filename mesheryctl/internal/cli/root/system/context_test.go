package system

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestContextViewCmd(t *testing.T) {
	resetVariables()
	// get current directory
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)
	utils.SetupCustomContextEnv(t, currDir+"/fixtures/.meshery/TestContext.yaml")

	tests := []utils.CmdTestInput{
		{
			Name:             "view for default context",
			Args:             []string{"context", "view"},
			ExpectedResponse: "view.golden",
		},
		{
			Name:             "view with specified context through context flag",
			Args:             []string{"context", "view", "--context", "local2"},
			ExpectedResponse: "viewWithContextExpected.golden",
		},
		{
			Name:             "view with mixed-case context name through context flag",
			Args:             []string{"context", "view", "--context", "Local2"},
			ExpectedResponse: "viewWithContextExpected.golden",
		},
		{
			Name:             "Error for viewing a non-existing context",
			Args:             []string{"context", "view", "local3"},
			IsOutputGolden:   false,
			ExpectedResponse: "",
			ExpectError:      true,
			ExpectedError:    ErrContextNotExists(fmt.Errorf("context `local3` does not exist")),
		},
		{
			Name:             "view with specified context as argument",
			Args:             []string{"context", "view", "local2"},
			ExpectedResponse: "viewWithContextExpected.golden",
		},
		{
			Name:             "view with specified context as argument and --all=false",
			Args:             []string{"context", "view", "local2", "--all=false"},
			ExpectedResponse: "viewWithContextExpected.golden",
		},
		{
			Name:             "view with context flag and --all=false",
			Args:             []string{"context", "view", "--context", "local2", "--all=false"},
			ExpectedResponse: "viewWithContextExpected.golden",
		},
		{
			Name:             "view with --all=false and no context",
			Args:             []string{"context", "view", "--all=false"},
			ExpectedResponse: "view.golden",
		},
		{
			Name:             "view with current context named through context flag",
			Args:             []string{"context", "view", "--context", "local"},
			ExpectedResponse: "view.golden",
		},
		{
			Name:             "view with all flag set",
			Args:             []string{"context", "view", "--all"},
			ExpectedResponse: "viewAllExpected.golden",
		},
		{
			Name:             "Error for viewing context with too many arguments",
			Args:             []string{"context", "view", "local2", "extra-arg"},
			IsOutputGolden:   false,
			ExpectedResponse: "",
			ExpectError:      true,
			ExpectedError:    utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", contextViewUsageMsg)),
		},
		{
			Name:             "Error for viewing context with all flag and positional context argument",
			Args:             []string{"context", "view", "local2", "--all"},
			IsOutputGolden:   false,
			ExpectedResponse: "",
			ExpectError:      true,
			ExpectedError:    utils.ErrInvalidArgument(fmt.Errorf("--all flag cannot be used when context name is specified\n\n%s", contextViewUsageMsg)),
		},
		{
			Name:             "Error for viewing context with all flag and context flag",
			Args:             []string{"context", "view", "--context", "local2", "--all"},
			IsOutputGolden:   false,
			ExpectedResponse: "",
			ExpectError:      true,
			ExpectedError:    utils.ErrInvalidArgument(fmt.Errorf("--all flag cannot be used when context name is specified\n\n%s", contextViewUsageMsg)),
		},
		{
			Name:             "Error for viewing context with all flag and empty context flag",
			Args:             []string{"context", "view", "--context=", "--all"},
			IsOutputGolden:   false,
			ExpectedResponse: "",
			ExpectError:      true,
			ExpectedError:    utils.ErrInvalidArgument(fmt.Errorf("--all flag cannot be used when context name is specified\n\n%s", contextViewUsageMsg)),
		},
	}

	mesheryctlflags.InitValidators(SystemCmd)
	for _, tt := range tests {
		t.Run(tt.Name, func(t *testing.T) {
			contextViewFlags = cmdContextViewFlags{}
			if f := viewContextCmd.Flags().Lookup("context"); f != nil {
				f.Changed = false
			}
			if f := viewContextCmd.Flags().Lookup("all"); f != nil {
				f.Changed = false
			}
			buf := utils.SetupMeshkitLoggerTesting(t, false)
			defer buf.Reset()

			SystemCmd.SetOut(buf)
			SystemCmd.SetErr(buf)
			SystemCmd.SetArgs(tt.Args)
			err := SystemCmd.Execute()

			if err != nil {
				// if we're supposed to get an error
				if tt.ExpectError {
					utils.AssertMeshkitErrorsEqual(t, err, tt.ExpectedError)
					return
				}
				t.Fatal(err)
			}

			if tt.ExpectError {
				t.Fatalf("expected error, got nil")
			}

			testdataDir := filepath.Join(currDir, "testdata/context")
			golden := utils.NewGoldenFile(t, tt.ExpectedResponse, testdataDir)
			actualResponse := buf.String()

			if *update {
				golden.Write(actualResponse)
			}

			expectedResponse := golden.Load()
			cleanedActualResponse := utils.CleanStringFromHandlePagination(actualResponse)
			cleanedExceptedResponse := utils.CleanStringFromHandlePagination(expectedResponse)

			utils.Equals(t, cleanedExceptedResponse, cleanedActualResponse)

		})
		t.Logf("List %s test", "context")
	}
}

func TestContextListCmd(t *testing.T) {
	resetVariables()
	// get current directory
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)
	utils.SetupCustomContextEnv(t, currDir+"/fixtures/.meshery/TestContext.yaml")
	tests := []utils.CmdTestInput{
		{
			Name:             "list all contexts",
			Args:             []string{"context", "list"},
			ExpectedResponse: "listExpected.golden",
		},
		{
			Name:          "given extra positional arguments when context list then throw error",
			Args:          []string{"context", "list", "extra-arg"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", listContextUsageMsg)),
		},
	}
	for _, tt := range tests {
		t.Run(tt.Name, func(t *testing.T) {
			buf := utils.SetupMeshkitLoggerTesting(t, false)
			defer buf.Reset()

			SystemCmd.SetOut(buf)
			SystemCmd.SetErr(buf)
			SystemCmd.SetArgs(tt.Args)
			err := SystemCmd.Execute()
			if err != nil {
				if tt.ExpectError {
					utils.AssertMeshkitErrorsEqual(t, err, tt.ExpectedError)
					return
				}
				t.Fatal(err)
			}

			if tt.ExpectError {
				t.Fatalf("expected error, got nil")
			}

			actualResponse := buf.String()
			// Expected response
			testdataDir := filepath.Join(currDir, "testdata/context")
			golden := utils.NewGoldenFile(t, tt.ExpectedResponse, testdataDir)
			if *update {
				golden.Write(actualResponse)
			}
			expectedResponse := golden.Load()
			//t.Logf("Expected response:\n%s", expectedResponse)
			//t.Logf("Actual response:\n%s", actualResponse)

			assert.Equal(t, expectedResponse, actualResponse)
		})
	}
}

func TestContextSubcommandBindsParentContextFlag(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)
	utils.SetupCustomContextEnv(t, currDir+"/fixtures/.meshery/TestContext.yaml")
	mesheryctlflags.InitValidators(SystemCmd)

	originalOut := SystemCmd.OutOrStdout()
	originalErr := SystemCmd.ErrOrStderr()
	t.Cleanup(func() {
		tempContext = ""
		SystemCmd.SetOut(originalOut)
		SystemCmd.SetErr(originalErr)
		SystemCmd.SetArgs(nil)
		if f := SystemCmd.PersistentFlags().Lookup("context"); f != nil {
			_ = f.Value.Set("")
			f.Changed = false
		}
	})

	for _, tc := range []struct {
		name string
		flag string
	}{
		{name: "long flag", flag: "--context"},
		{name: "short flag", flag: "-c"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tempContext = ""
			buf := utils.SetupMeshkitLoggerTesting(t, false)
			defer buf.Reset()

			SystemCmd.SetOut(buf)
			SystemCmd.SetErr(buf)
			SystemCmd.SetArgs([]string{"context", "list", tc.flag, "local2"})
			require.NoError(t, SystemCmd.Execute())
			require.Equal(t, "local2", tempContext)
		})
	}
}

func TestContextDeleteCmd(t *testing.T) {
	resetVariables()
	// get current directory
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)
	utils.SetupCustomContextEnv(t, currDir+"/testdata/context/ExpectedDelete.yaml")
	tests := []utils.CmdTestInput{
		{
			Name:             "delete given context",
			Args:             []string{"context", "delete", "local2"},
			ExpectedResponse: "delete.context.golden",
		},
	}

	mesheryctlflags.InitValidators(SystemCmd)
	for _, tt := range tests {
		t.Run(tt.Name, func(t *testing.T) {
			buf := utils.SetupMeshkitLoggerTesting(t, false)
			defer buf.Reset()

			SystemCmd.SetOut(buf)
			SystemCmd.SetErr(buf)
			SystemCmd.SetArgs(tt.Args)
			err := SystemCmd.Execute()
			if err != nil {
				t.Error(err)
			}

			actualResponse := buf.String()
			// Expected response
			testdataDir := filepath.Join(currDir, "testdata/context")
			golden := utils.NewGoldenFile(t, tt.ExpectedResponse, testdataDir)
			if *update {
				golden.Write(actualResponse)
			}
			expectedResponse := golden.Load()

			if expectedResponse != actualResponse {
				t.Error("Expected response not obtained")
				t.Errorf("Expected: %v", expectedResponse)
				t.Errorf("Actual: %v", actualResponse)
			}
			path, err := os.Getwd()
			if err != nil {
				t.Error("unable to locate meshery directory")
			}
			filepath := path + "/testdata/context/ExpectedDelete.yaml"

			content, err := os.ReadFile(filepath)
			if err != nil {
				t.Error(err)
			}
			actualResponse = string(content)
			golden = utils.NewGoldenFile(t, "deleteExpected.golden", testdataDir)
			if *update {
				golden.Write(actualResponse)
			}
			deleteExpected := golden.Load()
			if actualResponse != deleteExpected {
				t.Error("Contexts are mismatched")
				t.Error("Expected:")
				t.Errorf("%v", deleteExpected)
				t.Error("Actual:")
				t.Errorf("%v", actualResponse)
			}

			//Repopulating Expected yaml
			if err := utils.Populate(path+"/fixtures/.meshery/TestContext.yaml", filepath); err != nil {
				t.Error(err, "Could not complete test. Unable to configure delete test file")
			}
		})
		t.Log("DeleteContextCmd test Passed")
	}
}

func TestContextDeleteCmdNonInteractive(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	fixture := filepath.Join(filepath.Dir(filename), "fixtures/.meshery/TestContext.yaml")

	// fixture contexts: local (current), local2; extraContext adds local3
	tests := []struct {
		name          string
		args          []string
		extraContext  bool
		onlyContext   bool
		wantErr       string
		wantCurrent   string
		wantRemaining []string
		wantLog       string
	}{
		{
			name:          "--yes on current context switches to the only other context",
			args:          []string{"context", "delete", "local", "-y"},
			wantCurrent:   "local2",
			wantRemaining: []string{"local2"},
		},
		{
			name:          "--yes on current context without --set fails when several contexts remain",
			args:          []string{"context", "delete", "local", "-y"},
			extraContext:  true,
			wantErr:       "--set <context> is required with --yes when deleting the current context (available: local2, local3)",
			wantCurrent:   "local",
			wantRemaining: []string{"local", "local2", "local3"},
		},
		{
			name:          "--yes on the only context fails without deleting it",
			args:          []string{"context", "delete", "local", "-y"},
			onlyContext:   true,
			wantErr:       "cannot delete the only context; create another context first",
			wantCurrent:   "local",
			wantRemaining: []string{"local"},
		},
		{
			name:          "--set naming no context fails when deleting a non-current context",
			args:          []string{"context", "delete", "local2", "--set", "nonexistent", "-y"},
			wantErr:       "new context wrongly set",
			wantCurrent:   "local",
			wantRemaining: []string{"local", "local2"},
		},
		{
			name:          "--set on a non-current context keeps the current context",
			args:          []string{"context", "delete", "local2", "--set", "local3", "-y"},
			extraContext:  true,
			wantLog:       "--set local3 was ignored: it only applies when deleting the current context",
			wantCurrent:   "local",
			wantRemaining: []string{"local", "local3"},
		},
		{
			name:          "--set matches context names case-insensitively",
			args:          []string{"context", "delete", "local", "--set", "Local2", "-y"},
			extraContext:  true,
			wantCurrent:   "local2",
			wantRemaining: []string{"local2", "local3"},
		},
	}

	mesheryctlflags.InitValidators(SystemCmd)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetVariables()
			configuration = nil
			utils.SilentFlag = false
			contextDeleteFlags.Set = ""
			t.Cleanup(func() {
				utils.SilentFlag = false
				contextDeleteFlags.Set = ""
			})

			cfgPath := filepath.Join(t.TempDir(), "config.yaml")
			if err := utils.Populate(fixture, cfgPath); err != nil {
				t.Fatal(err)
			}
			utils.SetupCustomContextEnv(t, cfgPath)
			if tt.extraContext {
				viper.Set("contexts.local3", map[string]any{"endpoint": "http://localhost:9081", "platform": "docker"})
				if err := viper.WriteConfig(); err != nil {
					t.Fatal(err)
				}
			}
			if tt.onlyContext {
				contexts := viper.GetStringMap("contexts")
				delete(contexts, "local2")
				viper.Set("contexts", contexts)
				if err := viper.WriteConfig(); err != nil {
					t.Fatal(err)
				}
			}

			buf := utils.SetupMeshkitLoggerTesting(t, false)
			SystemCmd.SetOut(buf)
			SystemCmd.SetErr(buf)
			SystemCmd.SetArgs(tt.args)
			err := SystemCmd.Execute()
			if tt.wantErr != "" {
				assert.Error(t, err)
				assert.Equal(t, tt.wantErr, meshkiterrors.GetLDescription(err))
			} else {
				assert.NoError(t, err)
			}

			saved := viper.New()
			saved.SetConfigFile(cfgPath)
			if err := saved.ReadInConfig(); err != nil {
				t.Fatal(err)
			}
			if tt.wantLog != "" {
				assert.Contains(t, buf.String(), tt.wantLog)
			} else {
				assert.NotContains(t, buf.String(), "was ignored")
			}
			assert.Equal(t, tt.wantCurrent, saved.GetString("current-context"))
			for _, name := range tt.wantRemaining {
				assert.True(t, saved.IsSet("contexts."+name), "context %q should remain", name)
			}
			assert.Len(t, saved.GetStringMap("contexts"), len(tt.wantRemaining))
		})
	}
}

func TestContextCreateCmd(t *testing.T) {
	// get current directory
	_, filename, _, ok := runtime.Caller(0)

	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)
	utils.SetupCustomContextEnv(t, currDir+"/testdata/context/ExpectedAdd.yaml")
	tests := []struct {
		utils.CmdTestInput
		Validation func(*testing.T)
	}{
		{
			CmdTestInput: utils.CmdTestInput{
				Name:                 "given context name provided when system context create then context is created",
				Args:                 []string{"context", "create", "local3"},
				ExpectedResponse:     "createContext.golden",
				ExpectedResponseYaml: "addExpected.golden",
			},
		},
		{
			CmdTestInput: utils.CmdTestInput{
				Name:           "given no context provided when system context create  then thorw error",
				Args:           []string{"context", "create"},
				ExpectError:    true,
				ExpectedError:  utils.ErrInvalidArgument(fmt.Errorf("%s\n%s", errArgMsg, contextCreateUsageMsg)),
				IsOutputGolden: false,
			},
		},
		{
			CmdTestInput: utils.CmdTestInput{
				Name:           "given multiple context name provided when system context create then throw error",
				Args:           []string{"context", "create", "local1", "local2"},
				ExpectError:    true,
				ExpectedError:  utils.ErrInvalidArgument(fmt.Errorf("%s\n%s", errArgMsg, contextCreateUsageMsg)),
				IsOutputGolden: false,
			},
		},
		{
			CmdTestInput: utils.CmdTestInput{
				Name:           "given an empty context name when system context create then throw error",
				Args:           []string{"context", "create", ""},
				ExpectError:    true,
				ExpectedError:  utils.ErrInvalidArgument(fmt.Errorf("context name cannot be blank\n%s", contextCreateUsageMsg)),
				IsOutputGolden: false,
			},
		},
		{
			CmdTestInput: utils.CmdTestInput{
				Name:           "given a whitespace-only context name when system context create then throw error",
				Args:           []string{"context", "create", "   "},
				ExpectError:    true,
				ExpectedError:  utils.ErrInvalidArgument(fmt.Errorf("context name cannot be blank\n%s", contextCreateUsageMsg)),
				IsOutputGolden: false,
			},
		},
		{
			CmdTestInput: utils.CmdTestInput{
				Name:                 "Create a context with a valid component succeeds",
				Args:                 []string{"context", "create", "local-valid", "--components", "meshery-istio"},
				ExpectedResponse:     "createContextValid.golden",
				ExpectedResponseYaml: "addExpectedValid.golden",
			},
		},
		{
			CmdTestInput: utils.CmdTestInput{
				Name:           "Create a context with a non-existent component fails",
				Args:           []string{"context", "create", "local4", "--components", "invalid-component"},
				ExpectError:    true,
				ExpectedError:  ErrInvalidComponent("invalid-component"),
				IsOutputGolden: false,
			},
			Validation: func(t *testing.T) {
				mctl, err := config.GetMesheryCtl(viper.GetViper())
				if err != nil {
					t.Fatalf("Failed to load configuration: %v", err)
				}
				if _, ok := mctl.Contexts["local4"]; ok {
					t.Errorf("Expected context 'local4' to not be saved, but it was found")
				}
			},
		},
	}

	mesheryctlflags.InitValidators(SystemCmd)
	for _, tt := range tests {
		t.Run(tt.Name, func(t *testing.T) {
			// Reset flags to prevent bleed-over between tests
			contextCreateFlags = cmdContextCreateFlags{}
			buf := utils.SetupMeshkitLoggerTesting(t, false)
			defer buf.Reset()

			SystemCmd.SetOut(buf)
			SystemCmd.SetErr(buf)
			SystemCmd.SetArgs(tt.Args)
			err := SystemCmd.Execute()

			if err != nil {
				// if we're supposed to get an error
				if tt.ExpectError {
					utils.AssertMeshkitErrorsEqual(t, err, tt.ExpectedError)
					if tt.Validation != nil {
						tt.Validation(t)
					}
					return
				}
				t.Fatal(err)
			}

			if tt.ExpectError {
				t.Fatalf("expected error, got nil")
			}

			actualResponse := buf.String()
			// Expected response
			testdataDir := filepath.Join(currDir, "testdata/context")
			golden := utils.NewGoldenFile(t, tt.ExpectedResponse, testdataDir)
			if *update {
				golden.Write(actualResponse)
			}
			expectedResponse := golden.Load()

			assert.Equal(t, expectedResponse, actualResponse)
			path, err := os.Getwd()
			if err != nil {
				t.Error("unable to locate meshery directory")
			}
			filepath := path + "/testdata/context/ExpectedAdd.yaml"

			content, err := os.ReadFile(filepath)
			if err != nil {
				t.Error(err)
			}
			actualResponse = string(content)
			golden = utils.NewGoldenFile(t, tt.ExpectedResponseYaml, testdataDir)
			if *update {
				golden.Write(actualResponse)
			}
			addExpected := golden.Load()
			assert.Equal(t, addExpected, actualResponse)

			//Repopulating Expected yaml
			if err := utils.Populate(path+"/fixtures/.meshery/TestContext.yaml", filepath); err != nil {
				t.Error(err, "Could not complete test. Unable to configure delete test file")
			}

			if tt.Validation != nil {
				tt.Validation(t)
			}
		})
		t.Log("CreateContextCmd test Passed")
	}

}

func TestContextCreateCmdTrimsFlagValues(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)
	configTemplate, err := os.ReadFile(filepath.Join(currDir, "testdata/context/ExpectedAdd.yaml"))
	if err != nil {
		t.Fatal(err)
	}

	resetCreateFlags := func() {
		resetVariables()
		contextCreateFlags = cmdContextCreateFlags{}
		for _, flagName := range []string{"url", "platform", "provider", "components", "set"} {
			if flag := createContextCmd.Flags().Lookup(flagName); flag != nil {
				flag.Changed = false
			}
		}
	}

	tests := []struct {
		name         string
		url          string
		platform     string
		provider     string
		wantEndpoint string
		wantPlatform string
		wantProvider string
	}{
		{
			name:         "trims valid values",
			url:          " http://localhost:9082 ",
			platform:     " docker ",
			provider:     " Meshery ",
			wantEndpoint: "http://localhost:9082",
			wantPlatform: "docker",
			wantProvider: "Meshery",
		},
		{
			name:         "treats whitespace-only values as omitted",
			url:          "   ",
			platform:     "\t",
			provider:     "  ",
			wantEndpoint: utils.TemplateContext.Endpoint,
			wantPlatform: utils.TemplateContext.Platform,
			wantProvider: utils.TemplateContext.Provider,
		},
	}

	mesheryctlflags.InitValidators(SystemCmd)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetCreateFlags()
			t.Cleanup(resetCreateFlags)

			configPath := filepath.Join(t.TempDir(), "meshconfig.yaml")
			if err := os.WriteFile(configPath, configTemplate, 0o600); err != nil {
				t.Fatal(err)
			}
			// The command uses the global Viper. Isolate its overrides for this subtest.
			active := viper.GetViper()
			previous := *active
			t.Cleanup(func() { *active = previous })
			*active = *viper.New()
			active.SetConfigFile(configPath)

			buf := utils.SetupMeshkitLoggerTesting(t, false)
			defer buf.Reset()
			SystemCmd.SetOut(buf)
			SystemCmd.SetErr(buf)
			SystemCmd.SetArgs([]string{
				"context", "create", "trimmed",
				"--url", tt.url,
				"--platform", tt.platform,
				"--provider", tt.provider,
			})
			if err := SystemCmd.Execute(); err != nil {
				t.Fatalf("expected context creation to succeed, got %v", err)
			}

			// Read only the file, without the command's in-memory overrides.
			saved := viper.New()
			saved.SetConfigFile(configPath)
			if err := saved.ReadInConfig(); err != nil {
				t.Fatal(err)
			}
			mesheryConfig, err := config.GetMesheryCtl(saved)
			if err != nil {
				t.Fatal(err)
			}
			created, ok := mesheryConfig.Contexts["trimmed"]
			if !ok {
				t.Fatal("created context missing from saved config")
			}
			assert.Equal(t, tt.wantEndpoint, created.Endpoint)
			assert.Equal(t, tt.wantPlatform, created.Platform)
			assert.Equal(t, tt.wantProvider, created.Provider)
		})
	}
}

func TestContextAddUppercaseCmd(t *testing.T) {
	// get current directory
	_, filename, _, ok := runtime.Caller(0)

	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)
	utils.SetupCustomContextEnv(t, currDir+"/testdata/context/ExpectedAdd.yaml")
	tests := []utils.CmdTestInput{
		{
			Name:                 "given context name which contains uppercase provided when system context create then context is created in lowercase",
			Args:                 []string{"context", "create", "Local3"},
			ExpectedResponse:     "createContext.golden",
			ExpectedResponseYaml: "addExpected.golden",
		},
	}

	mesheryctlflags.InitValidators(SystemCmd)
	for _, tt := range tests {
		t.Run(tt.Name, func(t *testing.T) {
			// Reset flags to prevent bleed-over between tests
			contextCreateFlags = cmdContextCreateFlags{}
			buf := utils.SetupMeshkitLoggerTesting(t, false)
			defer buf.Reset()

			SystemCmd.SetOut(buf)
			SystemCmd.SetErr(buf)
			SystemCmd.SetArgs(tt.Args)
			err := SystemCmd.Execute()

			if err != nil {
				// if we're supposed to get an error
				if tt.ExpectError {
					utils.AssertMeshkitErrorsEqual(t, err, tt.ExpectedError)
					return
				}
				t.Fatal(err)
			}

			if tt.ExpectError {
				t.Fatalf("expected error, got nil")
			}

			actualResponse := buf.String()
			// Expected response
			testdataDir := filepath.Join(currDir, "testdata/context")
			golden := utils.NewGoldenFile(t, tt.ExpectedResponse, testdataDir)
			if *update {
				golden.Write(actualResponse)
			}
			expectedResponse := golden.Load()

			assert.Equal(t, expectedResponse, actualResponse)
			path, err := os.Getwd()
			if err != nil {
				t.Error("unable to locate meshery directory")
			}
			filepath := path + "/testdata/context/ExpectedAdd.yaml"

			content, err := os.ReadFile(filepath)
			if err != nil {
				t.Error(err)
			}
			actualResponse = string(content)
			golden = utils.NewGoldenFile(t, tt.ExpectedResponseYaml, testdataDir)
			if *update {
				golden.Write(actualResponse)
			}
			addExpected := golden.Load()
			assert.Equal(t, addExpected, actualResponse)

			// To check context is lowercase
			contentFile, err := os.ReadFile(filepath)
			if err != nil {
				t.Fatal(err)
			}

			var data map[string]interface{}
			err = yaml.Unmarshal(contentFile, &data)
			if err != nil {
				t.Fatal(err)
			}

			contexts := data["contexts"].(map[string]interface{})

			if len(tt.Args) > 2 {
				_, existsUpper := contexts[tt.Args[2]]
				if existsUpper {
					t.Fatalf("uppercase context should not exist")
				}
			}

			//Repopulating Expected yaml
			if err := utils.Populate(path+"/fixtures/.meshery/TestContext.yaml", filepath); err != nil {
				t.Error(err, "Could not complete test. Unable to configure delete test file")
			}
		})
		t.Log("CreateUppercaseContextCmd test Passed")
	}

}

func TestContextSwitchCmd(t *testing.T) {
	resetVariables()
	// get current directory
	_, filename, _, ok := runtime.Caller(0)

	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)
	utils.SetupCustomContextEnv(t, currDir+"/testdata/context/ExpectedSwitch.yaml")
	tests := []utils.CmdTestInput{
		{
			Name:             "switch to a different context",
			Args:             []string{"context", "switch", "local2"},
			ExpectedResponse: "switch.context.golden",
		},
	}
	for _, tt := range tests {
		t.Run(tt.Name, func(t *testing.T) {
			buf := utils.SetupMeshkitLoggerTesting(t, false)
			defer buf.Reset()

			SystemCmd.SetOut(buf)
			SystemCmd.SetErr(buf)
			SystemCmd.SetArgs(tt.Args)
			err := SystemCmd.Execute()
			if err != nil {
				t.Error(err)
			}

			actualResponse := buf.String()
			// Expected response
			testdataDir := filepath.Join(currDir, "testdata/context")
			golden := utils.NewGoldenFile(t, tt.ExpectedResponse, testdataDir)
			if *update {
				golden.Write(actualResponse)
			}
			expectedResponse := golden.Load()

			assert.Equal(t, expectedResponse, actualResponse)

			path, err := os.Getwd()
			if err != nil {
				t.Error("unable to locate meshery directory")
			}
			filepath := path + "/testdata/context/ExpectedSwitch.yaml"
			content, err := os.ReadFile(filepath)
			if err != nil {
				t.Error(err)
			}
			actualResponse = string(content)
			golden = utils.NewGoldenFile(t, "switchExpected.golden", testdataDir)
			if *update {
				golden.Write(actualResponse)
			}
			switchExpected := golden.Load()
			assert.Equal(t, switchExpected, actualResponse)

			if err := utils.Populate(path+"/fixtures/.meshery/TestContext.yaml", filepath); err != nil {
				t.Error(err, "Could not complete test. Unable to configure delete test file")
			}
		})
		t.Log("SwitchContextCmd test passed")
	}
}

func resetVariables() {
	//reset context before tests
	tempContext = ""
}

func resetDeleteContextState() {
	contextDeleteFlags = cmdContextDeleteFlags{}
	if f := deleteContextCmd.Flags().Lookup("set"); f != nil {
		_ = f.Value.Set("")
		f.Changed = false
	}
}

func stubContextWriteError(t *testing.T, writeErr error) {
	t.Helper()
	if writeErr == nil {
		return
	}
	origWriteConfig := writeContextConfig
	writeContextConfig = func() error {
		return writeErr
	}
	t.Cleanup(func() {
		writeContextConfig = origWriteConfig
	})
}

func TestContextSwitchCmd_ConfigWriteBehavior(t *testing.T) {
	tests := []struct {
		name               string
		writeErr           error
		wantErr            bool
		wantCurrentContext string
	}{
		{
			name:               "successful config write logs switch message and persists config",
			wantErr:            false,
			wantCurrentContext: "gke",
		},
		{
			name:               "failed config write returns error without switch success message",
			writeErr:           errors.New("permission denied"),
			wantErr:            true,
			wantCurrentContext: "local",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetVariables()
			configuration = nil
			setupContextTestEnv(t)
			t.Cleanup(BreakupFunc)

			buf := utils.SetupMeshkitLoggerTesting(t, false)
			defer buf.Reset()

			configPath := viper.ConfigFileUsed()
			beforeBytes, err := os.ReadFile(configPath)
			require.NoError(t, err)

			stubContextWriteError(t, tt.writeErr)

			SystemCmd.SetOut(buf)
			SystemCmd.SetErr(buf)
			SystemCmd.SetArgs([]string{"context", "switch", "gke"})
			err = SystemCmd.Execute()

			output := buf.String()
			afterBytes, readErr := os.ReadFile(configPath)
			require.NoError(t, readErr)

			var persisted struct {
				CurrentContext string `yaml:"current-context"`
			}
			require.NoError(t, yaml.Unmarshal(afterBytes, &persisted))
			assert.Equal(t, tt.wantCurrentContext, persisted.CurrentContext)

			if tt.wantErr {
				require.Error(t, err)
				assert.Equal(t, config.ErrWriteMeshConfigCode, meshkiterrors.GetCode(err))
				assert.Contains(t, err.Error(), tt.writeErr.Error())
				assert.NotContains(t, output, "switched to context")
				assert.Equal(t, beforeBytes, afterBytes)

				require.NotNil(t, configuration)
				assert.Equal(t, tt.wantCurrentContext, configuration.CurrentContext)
				assert.Equal(t, tt.wantCurrentContext, viper.GetString("current-context"))

				reloadedCfg, reloadErr := config.GetMesheryCtl(viper.GetViper())
				require.NoError(t, reloadErr)
				assert.Equal(t, tt.wantCurrentContext, reloadedCfg.CurrentContext)
				return
			}

			require.NoError(t, err)
			assert.Contains(t, output, "switched to context 'gke'")
		})
	}
}

func TestContextDeleteCmd_ConfigWriteBehavior(t *testing.T) {
	tests := []struct {
		name               string
		args               []string
		targetContext      string
		silent             bool
		writeErr           error
		wantErr            bool
		wantCurrentContext string
		wantContexts       []string
		wantMissing        []string
		wantLogs           []string
		forbidLogs         []string
	}{
		{
			name:               "successful config write for non-current context logs delete message and removes context",
			args:               []string{"context", "delete", "gke"},
			targetContext:      "gke",
			wantErr:            false,
			wantCurrentContext: "local",
			wantContexts:       []string{"local"},
			wantMissing:        []string{"gke"},
			wantLogs:           []string{"deleted context gke"},
		},
		{
			name:               "successful config write for current context logs switch and delete messages",
			args:               []string{"context", "delete", "local", "--set", "gke"},
			targetContext:      "local",
			silent:             true,
			wantErr:            false,
			wantCurrentContext: "gke",
			wantContexts:       []string{"gke"},
			wantMissing:        []string{"local"},
			wantLogs:           []string{`The current context is now "gke"`, "deleted context local"},
		},
		{
			name:               "failed config write for non-current context returns error without delete success message",
			args:               []string{"context", "delete", "gke"},
			targetContext:      "gke",
			writeErr:           errors.New("permission denied"),
			wantErr:            true,
			wantCurrentContext: "local",
			wantContexts:       []string{"local", "gke"},
			forbidLogs:         []string{"deleted context"},
		},
		{
			name:               "failed config write for current context returns error without switch or delete success messages",
			args:               []string{"context", "delete", "local", "--set", "gke"},
			targetContext:      "local",
			silent:             true,
			writeErr:           errors.New("permission denied"),
			wantErr:            true,
			wantCurrentContext: "local",
			wantContexts:       []string{"local", "gke"},
			forbidLogs:         []string{"The current context is now", "deleted context"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetVariables()
			resetDeleteContextState()
			configuration = nil
			setupContextTestEnv(t)
			t.Cleanup(func() {
				resetDeleteContextState()
				BreakupFunc()
			})

			origSilent := utils.SilentFlag
			utils.SilentFlag = tt.silent
			t.Cleanup(func() {
				utils.SilentFlag = origSilent
			})

			buf := utils.SetupMeshkitLoggerTesting(t, false)
			defer buf.Reset()

			configPath := viper.ConfigFileUsed()
			beforeBytes, err := os.ReadFile(configPath)
			require.NoError(t, err)

			beforeCfg, err := config.GetMesheryCtl(viper.GetViper())
			require.NoError(t, err)

			stubContextWriteError(t, tt.writeErr)

			SystemCmd.SetOut(buf)
			SystemCmd.SetErr(buf)
			SystemCmd.SetArgs(tt.args)
			err = SystemCmd.Execute()

			output := buf.String()
			afterBytes, readErr := os.ReadFile(configPath)
			require.NoError(t, readErr)

			var persisted struct {
				Contexts       map[string]interface{} `yaml:"contexts"`
				CurrentContext string                 `yaml:"current-context"`
			}
			require.NoError(t, yaml.Unmarshal(afterBytes, &persisted))
			assert.Equal(t, tt.wantCurrentContext, persisted.CurrentContext)
			for _, ctx := range tt.wantContexts {
				assert.Contains(t, persisted.Contexts, ctx)
			}
			for _, ctx := range tt.wantMissing {
				assert.NotContains(t, persisted.Contexts, ctx)
			}

			if tt.wantErr {
				require.Error(t, err)
				assert.Equal(t, config.ErrWriteMeshConfigCode, meshkiterrors.GetCode(err))
				assert.Contains(t, err.Error(), tt.writeErr.Error())
				for _, msg := range tt.forbidLogs {
					assert.NotContains(t, output, msg)
				}
				assert.Equal(t, beforeBytes, afterBytes)

				require.NotNil(t, configuration)
				restoredCtx, exists := configuration.Contexts[tt.targetContext]
				assert.True(t, exists)
				assert.Equal(t, beforeCfg.Contexts[tt.targetContext], restoredCtx)
				assert.Equal(t, beforeCfg.Contexts, configuration.Contexts)
				assert.Equal(t, tt.wantCurrentContext, configuration.CurrentContext)
				assert.Equal(t, tt.wantCurrentContext, viper.GetString("current-context"))

				reloadedCfg, reloadErr := config.GetMesheryCtl(viper.GetViper())
				require.NoError(t, reloadErr)
				assert.Equal(t, beforeCfg.Contexts, reloadedCfg.Contexts)
				assert.Equal(t, tt.wantCurrentContext, reloadedCfg.CurrentContext)
				return
			}

			require.NoError(t, err)
			for _, msg := range tt.wantLogs {
				assert.Contains(t, output, msg)
			}
		})
	}
}

func TestContextSwitchCmdArgs(t *testing.T) {
	expectedError := utils.ErrInvalidArgument(fmt.Errorf("only one argument must be provided\nUsage: mesheryctl system context switch [context-name]\nRun 'mesheryctl system context switch --help' to see detailed help message"))

	tests := []struct {
		name        string
		args        []string
		expectError bool
	}{
		{name: "given no context name when system context switch then throw error with usage", args: []string{}, expectError: true},
		{name: "given multiple context names when system context switch then throw error with usage", args: []string{"local1", "local2"}, expectError: true},
		{name: "given an empty context name when system context switch then throw error with usage", args: []string{""}, expectError: true},
		{name: "given a whitespace context name when system context switch then throw error with usage", args: []string{"   "}, expectError: true},
		{name: "given one context name when system context switch then no error", args: []string{"local1"}, expectError: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := switchContextCmd.Args(switchContextCmd, tt.args)
			if tt.expectError {
				assert.Error(t, err)
				assert.Equal(t, expectedError.Error(), err.Error())
				assert.Contains(t, err.Error(), contextSwitchUsageMsg)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestContextCreateTokenWarning(t *testing.T) {
	for _, tc := range []struct {
		token    string
		wantWarn bool
	}{
		{token: "mine", wantWarn: true},
		{token: "default", wantWarn: false},
	} {
		t.Run(tc.token, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			cfg := fmt.Sprintf("contexts: {}\ncurrent-context: \"\"\ntokens:\n  - name: %s\n    location: auth.json\n", tc.token)
			require.NoError(t, os.WriteFile(path, []byte(cfg), 0o600))
			utils.SetupCustomContextEnv(t, path)
			resetVariables()
			mesheryctlflags.InitValidators(SystemCmd)

			contextCreateFlags = cmdContextCreateFlags{}
			buf := utils.SetupMeshkitLoggerTesting(t, false)
			SystemCmd.SetArgs([]string{"context", "create", "staging"})
			require.NoError(t, SystemCmd.Execute())

			if tc.wantWarn {
				assert.Contains(t, buf.String(), "is not listed under tokens")
			} else {
				assert.NotContains(t, buf.String(), "is not listed under tokens")
			}
		})
	}
}
