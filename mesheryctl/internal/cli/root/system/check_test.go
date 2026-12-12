package system

import (
	"flag"
	"fmt"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshkit/errors"
	"github.com/stretchr/testify/assert"
)

func TestSystemCheckFlagTagsMatchCobraFlags(t *testing.T) {
	flagStructType := reflect.TypeOf(cmdSystemCheckFlags{})
	for i := 0; i < flagStructType.NumField(); i++ {
		field := flagStructType.Field(i)
		jsonTag := strings.SplitN(field.Tag.Get("json"), ",", 2)[0]
		if jsonTag == "" || jsonTag == "-" {
			continue
		}
		assert.NotNil(t, checkCmd.Flags().Lookup(jsonTag), "expected Cobra flag --%s for struct field %s", jsonTag, field.Name)
	}
}

var update = flag.Bool("update", false, "update golden files")

// This is an Integration test
func TestPreflightCmdIntegration(t *testing.T) {
	// skipping this integration test with --short flag
	if testing.Short() {
		t.Skip("skipping integration test")
	}
	setupContextTestEnv(t)
	tests := []utils.CmdTestInput{
		{
			Name:             "Run preflight check",
			Args:             []string{"check", "--pre"},
			ExpectedResponse: "check.output.golden",
		},
		{
			Name:             "Run preflight check",
			Args:             []string{"check", "--preflight"},
			ExpectedResponse: "check.output.golden",
		},
	}

	for _, tt := range tests {
		t.Run(tt.Name, func(t *testing.T) {
			// setting up log to grab logs
			buf := setupSystemOutCmdTest(t)
			defer func() {
				buf.Reset()
				// resetCmdFlags(SystemCmd, t)
			}()

			SystemCmd.SetArgs(tt.Args)
			err := SystemCmd.Execute()
			// The golden output reports "prerequisites not met", so the
			// command must fail with ErrPrerequisitesNotMet.
			assert.Error(t, err)
			assert.Equal(t, ErrPrerequisitesNotMetCode, errors.GetCode(err))

			output := buf.String()
			actualResponse := output

			// get current directory
			_, filename, _, ok := runtime.Caller(0)
			if !ok {
				t.Fatal("Not able to get current working directory")
			}

			currDir := filepath.Dir(filename)
			testdataDir := filepath.Join(currDir, "testdata")
			// testdataDir := filepath.Join(filepath.Dir(filename), tf.dir, tf.name)
			golden := utils.NewGoldenFile(t, tt.ExpectedResponse, filepath.Join(testdataDir, "check"))

			if *update {
				golden.Write(actualResponse)
			}
			expectedResponse := golden.Load()

			assert.Equal(t, expectedResponse, actualResponse)
		})
		t.Log("PreflightCmdIntegration Test Passed")
	}
}

func TestPreflightCheckFailsWhenPrerequisitesNotMet(t *testing.T) {
	setupContextTestEnv(t)
	buf := setupSystemOutCmdTest(t)
	// Point the Docker client at a socket that does not exist so the Docker
	// check fails the same way on every machine, including CI runners that
	// have Docker.
	t.Setenv("DOCKER_HOST", "unix://"+filepath.Join(t.TempDir(), "no-docker.sock"))
	t.Cleanup(func() {
		failure = 0
		systemCheckFlags = cmdSystemCheckFlags{}
	})

	SystemCmd.SetArgs([]string{"check", "--preflight"})
	err := SystemCmd.Execute()

	assert.Contains(t, buf.String(), "Meshery prerequisites not met")
	assert.Error(t, err)
	assert.Equal(t, ErrPrerequisitesNotMetCode, errors.GetCode(err))
}

func TestCheckCmdArgs(t *testing.T) {
	tests := []struct {
		Name          string
		Args          []string
		ExpectError   bool
		ExpectedError error
	}{
		{
			Name:        "valid with no positional arguments",
			Args:        []string{},
			ExpectError: false,
		},
		{
			Name:          "invalid with unexpected positional argument",
			Args:          []string{"unexpected-arg"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", checkUsageMsg)),
		},
		{
			Name:          "invalid with multiple unexpected positional arguments",
			Args:          []string{"arg1", "arg2"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", checkUsageMsg)),
		},
	}

	for _, tt := range tests {
		t.Run(tt.Name, func(t *testing.T) {
			err := checkCmd.Args(checkCmd, tt.Args)
			if tt.ExpectError {
				assert.Error(t, err)
				assert.Equal(t, utils.ErrInvalidArgumentCode, errors.GetCode(err))
				utils.AssertMeshkitErrorsEqual(t, err, tt.ExpectedError)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}
