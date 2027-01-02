package organizations

import (
	"bytes"
	"encoding/json"
	goerrors "errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshkit/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var update = flag.Bool("update", false, "update golden files")

func TestOrganization(t *testing.T) {
	// get current directory
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currentDirectory := filepath.Dir(filename)
	testdataDir := filepath.Join(currentDirectory, "testdata")

	tests := []struct {
		Name             string
		Args             []string
		ExpectedResponse string
		ExpectError      bool
		ExpectedError    error
		IsOutputGolden   bool
	}{
		{
			Name:             "Launch organization without args",
			Args:             []string{},
			ExpectedResponse: "",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrInvalidArgument(goerrors.New("please provide a subcommand with the command")),
		},
		{
			Name:             "Launch organization with invalid subcommand name",
			Args:             []string{"test-invalid-subcommand"},
			ExpectedResponse: "",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrInvalidArgument(goerrors.New("'test-invalid-subcommand' is an invalid command. Use 'mesheryctl organization --help' to display usage guide")),
		},
	}

	for _, test := range tests {
		t.Run(test.Name, func(t *testing.T) {
			golden := utils.NewGoldenFile(t, test.ExpectedResponse, testdataDir)

			// setting up log to grab logs
			b := utils.SetupMeshkitLoggerTesting(t, false)
			OrgCmd.SetOut(b)
			OrgCmd.SetArgs(test.Args)
			err := OrgCmd.Execute()
			if err != nil {
				// if we're supposed to get an error
				if test.ExpectError {
					if test.IsOutputGolden {
						// write it in file
						if *update {
							golden.Write(err.Error())
						}
						expectedResponse := golden.Load()

						utils.Equals(t, expectedResponse, err.Error())
						return
					}
					assert.Equal(t, reflect.TypeOf(err), reflect.TypeOf(test.ExpectedError))
					assert.Equal(t, errors.GetCode(err), errors.GetCode(test.ExpectedError))
					assert.Equal(t, errors.GetLDescription(err), errors.GetLDescription(test.ExpectedError))
					return
				}
				t.Error(err)
			}

			// response being printed in console
			actualResponse := b.String()

			// write it in file
			if *update {
				golden.Write(actualResponse)
			}
			expectedResponse := golden.Load()

			utils.Equals(t, expectedResponse, actualResponse)
		})
	}
}

func executeOrgCountCommand(t *testing.T, args []string) (string, error) {
	t.Helper()

	defer utils.ResetCommandFlags(OrgCmd, t)
	defer func() { count = false }()

	var buf bytes.Buffer
	originalStdout := os.Stdout
	r, w, err := os.Pipe()
	require.NoError(t, err)
	defer func() { _ = r.Close() }()

	drained := make(chan error, 1)
	go func() {
		_, copyErr := io.Copy(&buf, r)
		drained <- copyErr
	}()

	os.Stdout = w
	defer func() { os.Stdout = originalStdout }()

	_ = utils.SetupMeshkitLoggerTesting(t, false)
	OrgCmd.SetOut(w)
	defer OrgCmd.SetOut(nil)
	OrgCmd.SetArgs(args)
	defer OrgCmd.SetArgs(nil)
	execErr := OrgCmd.Execute()

	_ = w.Close()
	require.NoError(t, <-drained)

	return buf.String(), execErr
}

func TestOrganizationCount(t *testing.T) {
	setupOrgCountHTTPMock := func(t *testing.T, statusCode int, body string) {
		t.Helper()
		origTokenFlag := utils.TokenFlag
		origDefaultConfigPath := utils.DefaultConfigPath
		t.Cleanup(func() {
			utils.StopMockery(t)
			utils.TokenFlag = origTokenFlag
			utils.DefaultConfigPath = origDefaultConfigPath
		})

		testContext := utils.InitTestEnvironment(t)
		utils.TokenFlag = utils.GetToken(t)

		httpmock.RegisterResponder("GET", testContext.BaseURL+"/"+organizationsApiPath+"?pagesize=all",
			httpmock.NewStringResponder(statusCode, body))
	}

	t.Run("returns ErrInvalidAPIResponse for HTTP 200 null body", func(t *testing.T) {
		setupOrgCountHTTPMock(t, 200, "null")

		_, err := executeOrgCountCommand(t, []string{"--count"})
		require.Error(t, err)

		expectedErr := utils.ErrInvalidAPIResponse(goerrors.New("expected an organizations page object, got nil"))
		utils.AssertMeshkitErrorsEqual(t, err, expectedErr)
	})

	t.Run("propagates fetch error", func(t *testing.T) {
		setupOrgCountHTTPMock(t, 500, "internal error")

		_, err := executeOrgCountCommand(t, []string{"--count"})
		require.Error(t, err)

		expectedErr := utils.ErrMesheryServerInternalError(goerrors.New("internal error"))
		utils.AssertMeshkitErrorsEqual(t, err, expectedErr)
	})

	t.Run("displays total organization count from HTTP response", func(t *testing.T) {
		_, filename, _, ok := runtime.Caller(0)
		require.True(t, ok)
		fixturesDir := filepath.Join(filepath.Dir(filename), "fixtures")
		apiResponse := utils.NewGoldenFile(t, "list.organization.response.golden", fixturesDir).Load()

		var raw struct {
			TotalCount int `json:"totalCount"`
		}
		require.NoError(t, json.Unmarshal([]byte(apiResponse), &raw))
		require.Greater(t, raw.TotalCount, 0)

		setupOrgCountHTTPMock(t, 200, apiResponse)

		out, err := executeOrgCountCommand(t, []string{"--count"})
		require.NoError(t, err)

		assert.Equal(t, fmt.Sprintf("Total number of organizations: %d", raw.TotalCount), strings.TrimSpace(utils.StripAnsiEscapeCodes(out)))
	})

	t.Run("displays total organization count for legacy non-UUID organization IDs", func(t *testing.T) {
		_, filename, _, ok := runtime.Caller(0)
		require.True(t, ok)
		fixturesDir := filepath.Join(filepath.Dir(filename), "fixtures")
		apiResponse := utils.NewGoldenFile(t, "list.organization.legacy-id.response.golden", fixturesDir).Load()

		setupOrgCountHTTPMock(t, 200, apiResponse)

		out, err := executeOrgCountCommand(t, []string{"--count"})
		require.NoError(t, err)

		assert.Equal(t, "Total number of organizations: 1", strings.TrimSpace(utils.StripAnsiEscapeCodes(out)))
	})
}
