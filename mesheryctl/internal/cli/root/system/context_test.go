package system

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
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
func TestContextDeleteWriteConfigBehavior(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)
	fixturePath := filepath.Join(currDir, "fixtures", ".meshery", "TestContext.yaml")
	mesheryctlflags.InitValidators(SystemCmd)

	t.Run("write failure when deleting active context preserves on-disk config and logs nothing", func(t *testing.T) {
		resetVariables()
		tempCfg := filepath.Join(t.TempDir(), "config.yaml")
		if err := utils.Populate(fixturePath, tempCfg); err != nil {
			t.Fatalf("failed to populate temp config: %v", err)
		}
		beforeBytes, err := os.ReadFile(tempCfg)
		if err != nil {
			t.Fatalf("failed to read initial config: %v", err)
		}

		utils.SetupCustomContextEnv(t, tempCfg)
		// Point Viper to a non-existent directory so viper.WriteConfig() fails deterministically across OSes.
		viper.SetConfigFile(filepath.Join(t.TempDir(), "nonexistent-dir", "config.yaml"))

		contextDeleteFlags = cmdContextDeleteFlags{Set: "local2"}
		utils.SilentFlag = true
		t.Cleanup(func() {
			contextDeleteFlags = cmdContextDeleteFlags{}
			utils.SilentFlag = false
		})

		buf := utils.SetupMeshkitLoggerTesting(t, false)
		defer buf.Reset()

		SystemCmd.SetOut(buf)
		SystemCmd.SetErr(buf)
		SystemCmd.SetArgs([]string{"context", "delete", "local", "--set", "local2", "-y"})
		err = SystemCmd.Execute()

		assert.Error(t, err)
		assert.Contains(t, err.Error(), "Error in writing config")
		assert.NotContains(t, buf.String(), "The current context is now")
		assert.NotContains(t, buf.String(), "deleted context")

		afterBytes, readErr := os.ReadFile(tempCfg)
		assert.NoError(t, readErr)
		assert.Equal(t, string(beforeBytes), string(afterBytes))
	})

	t.Run("write failure when deleting non-active context logs nothing", func(t *testing.T) {
		resetVariables()
		utils.SetupCustomContextEnv(t, fixturePath)
		viper.SetConfigFile(filepath.Join(t.TempDir(), "nonexistent-dir", "config.yaml"))

		contextDeleteFlags = cmdContextDeleteFlags{}
		utils.SilentFlag = true
		t.Cleanup(func() {
			contextDeleteFlags = cmdContextDeleteFlags{}
			utils.SilentFlag = false
		})

		buf := utils.SetupMeshkitLoggerTesting(t, false)
		defer buf.Reset()

		SystemCmd.SetOut(buf)
		SystemCmd.SetErr(buf)
		SystemCmd.SetArgs([]string{"context", "delete", "local2", "-y"})
		err := SystemCmd.Execute()

		assert.Error(t, err)
		assert.Contains(t, err.Error(), "Error in writing config")
		assert.NotContains(t, buf.String(), "deleted context")
	})

	t.Run("write success when deleting active context persists updated config on disk and logs in order", func(t *testing.T) {
		resetVariables()
		tempCfg := filepath.Join(t.TempDir(), "config.yaml")
		if err := utils.Populate(fixturePath, tempCfg); err != nil {
			t.Fatalf("failed to populate temp config: %v", err)
		}
		utils.SetupCustomContextEnv(t, tempCfg)

		contextDeleteFlags = cmdContextDeleteFlags{Set: "local2"}
		utils.SilentFlag = true
		t.Cleanup(func() {
			contextDeleteFlags = cmdContextDeleteFlags{}
			utils.SilentFlag = false
		})

		buf := utils.SetupMeshkitLoggerTesting(t, false)
		defer buf.Reset()

		SystemCmd.SetOut(buf)
		SystemCmd.SetErr(buf)
		SystemCmd.SetArgs([]string{"context", "delete", "local", "--set", "local2", "-y"})
		err := SystemCmd.Execute()

		assert.NoError(t, err)

		output := buf.String()
		switchMsg := `The current context is now "local2"`
		deleteMsg := "deleted context local"
		assert.Contains(t, output, switchMsg)
		assert.Contains(t, output, deleteMsg)
		assert.Less(t, strings.Index(output, switchMsg), strings.Index(output, deleteMsg))

		savedBytes, err := os.ReadFile(tempCfg)
		assert.NoError(t, err)

		var savedCfg struct {
			CurrentContext string                 `yaml:"current-context"`
			Contexts       map[string]interface{} `yaml:"contexts"`
		}
		err = yaml.Unmarshal(savedBytes, &savedCfg)
		assert.NoError(t, err)
		assert.Equal(t, "local2", savedCfg.CurrentContext)
		assert.NotContains(t, savedCfg.Contexts, "local")
		assert.Contains(t, savedCfg.Contexts, "local2")
	})
}

func resetVariables() {
	//reset context before tests
	tempCntxt = ""
}
