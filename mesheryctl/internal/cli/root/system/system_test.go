package system

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	config "github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/spf13/viper"
)

func TestSystemCmdIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}

	// setup current context
	utils.SetupContextEnv(t)

	// get current directory
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)

	// update all location
	utils.SetFileLocationTesting(currDir)

	tests := []struct {
		Name            string
		Action          string
		Args            []string
		ExpectError     bool
		TimeoutRequired int
	}{
		// Docker platform testing
		//start
		{
			Name:            "Start Meshery with Docker platform",
			Action:          "start",
			Args:            []string{"start", "-p", "docker", "-y"},
			ExpectError:     false,
			TimeoutRequired: 1,
		},
		//update
		{
			Name:            "Update Meshery",
			Action:          "update",
			Args:            []string{"update"},
			ExpectError:     false,
			TimeoutRequired: 1,
		},
		//restart
		{
			Name:            "Restart Meshery",
			Action:          "restart",
			Args:            []string{"restart"},
			ExpectError:     false,
			TimeoutRequired: 1,
		},
		//status
		{
			Name:            "Printing Meshery status with Docker platform",
			Action:          "status",
			Args:            []string{"status"},
			ExpectError:     false,
			TimeoutRequired: 0,
		},
		//stop
		{
			Name:            "Stop Meshery with Docker platform",
			Action:          "stop",
			Args:            []string{"stop", "-y"},
			ExpectError:     false,
			TimeoutRequired: 0,
		},

		// Kubernetes platform testing
		//start
		{
			Name:            "Start Meshery with Kubernetes platform",
			Action:          "start",
			Args:            []string{"start", "-p", "kubernetes", "-y"},
			ExpectError:     false,
			TimeoutRequired: 1,
		},
		//update
		{
			Name:            "Update Meshery",
			Action:          "update",
			Args:            []string{"update"},
			ExpectError:     false,
			TimeoutRequired: 1,
		},
		//restart
		{
			Name:            "Restart Meshery",
			Action:          "restart",
			Args:            []string{"restart"},
			ExpectError:     false,
			TimeoutRequired: 1,
		},
		//status
		{
			Name:            "Printing Meshery status with Kubernetes platform",
			Action:          "status",
			Args:            []string{"status"},
			ExpectError:     false,
			TimeoutRequired: 0,
		},
		//logs
		{
			Name:            "Printing Meshery logs with Kubernetes platform",
			Action:          "logs",
			Args:            []string{"logs"},
			ExpectError:     false,
			TimeoutRequired: 0,
		},
		//stop
		{
			Name:            "Stop Meshery with Kubernetes platform",
			Action:          "stop",
			Args:            []string{"stop", "-y"},
			ExpectError:     false,
			TimeoutRequired: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.Name, func(t *testing.T) {
			// setting up utils.Log
			_ = utils.SetupMeshkitLoggerTesting(t, false)
			SystemCmd.SetArgs(tt.Args)

			t.Logf("Performing %s", tt.Action)
			err := SystemCmd.Execute()
			if err != nil {
				t.Error("Error in executing command", err)
			}

			t.Logf("Meshery %sed", tt.Action)
			// Sleeping for required timeout
			t.Logf("Sleeping for %v minutes...", tt.TimeoutRequired)
			time.Sleep(time.Duration(tt.TimeoutRequired) * time.Minute)
			t.Log("Sleeping finished")
		})
	}
}

func TestSystemCmdReturnsConfigError(t *testing.T) {
	prevSettings := viper.AllSettings()
	prevConfigFile := viper.ConfigFileUsed()
	viper.Reset()
	t.Cleanup(func() {
		viper.Reset()
		if prevConfigFile != "" {
			viper.SetConfigFile(prevConfigFile)
		}
		for k, v := range prevSettings {
			viper.Set(k, v)
		}
	})

	prevLog := utils.Log
	t.Cleanup(func() {
		utils.Log = prevLog
	})
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	var errBuf bytes.Buffer
	utils.Log.UpdateErrorLogOutput(&errBuf)
	t.Cleanup(func() {
		utils.Log.UpdateErrorLogOutput(os.Stderr)
	})

	viper.Set("contexts", "invalid-contexts-type")

	// Invoked directly because registered subcommands dispatch to their own RunE
	// and system cannot import root. Root Execute() rendering a returned MeshKit
	// error once is covered by TestExecuteRendersMeshkitErrorCodeOnce in root_error_test.go.
	err := SystemCmd.RunE(SystemCmd, []string{"status"})
	if err == nil {
		t.Fatal("expected error from SystemCmd.RunE when config loading fails, got nil")
	}
	if got := meshkiterrors.GetCode(err); got != config.ErrInvalidMeshConfigCode {
		t.Fatalf("expected error code %q, got %q (err: %v)", config.ErrInvalidMeshConfigCode, got, err)
	}
	if errBuf.String() != "" {
		t.Fatalf("expected empty error log output, got %q", errBuf.String())
	}
}
