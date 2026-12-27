package connections

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var update = flag.Bool("update", false, "update golden files")

func TestConnection(t *testing.T) {
	// get current directory
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)

	//test scenarios for fetching data
	tests := []utils.MesheryListCommandTest{
		{
			Name:           "given no subcommands provided when running mesheryctl connection then an error message is displayed",
			Args:           []string{},
			URL:            "",
			Fixture:        "list.connection.api.empty.response.golden",
			ExpectError:    true,
			ExpectedError:  utils.ErrInvalidArgument(errors.New("no subcommand provided for connection")),
			IsOutputGolden: false,
		},
		{
			Name:           "given an invalid subcommands provided when running mesheryctl connection then an error message is displayed",
			Args:           []string{"invalidCommand"},
			URL:            "",
			Fixture:        "list.connection.api.empty.response.golden",
			ExpectError:    true,
			ExpectedError:  utils.ErrInvalidArgument(fmt.Errorf("'%s' is an invalid subcommand. Use 'mesheryctl connection --help' to display usage", "invalidCommand")),
			IsOutputGolden: false,
		},
		{
			Name:             "given a --count flag provided when running mesheryctl connection --count then the total count of connections is displayed",
			Args:             []string{"--count"},
			URL:              "/api/integrations/connections",
			Fixture:          "list.connection.api.empty.response.golden",
			ExpectedResponse: "list.count.connection.empty.output.golden",
			ExpectError:      false,
			IsOutputGolden:   true,
		},
	}

	utils.InvokeMesheryctlTestListCommand(t, update, ConnectionsCmd, tests, currDir, "connection")
}

func executeConnectionCountCommand(t *testing.T, args []string) (string, error) {
	t.Helper()

	defer utils.ResetCommandFlags(ConnectionsCmd, t)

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
	ConnectionsCmd.SetOut(w)
	ConnectionsCmd.SetArgs(args)
	defer func() {
		ConnectionsCmd.SetOut(nil)
		ConnectionsCmd.SetArgs(nil)
	}()
	execErr := ConnectionsCmd.Execute()

	_ = w.Close()
	require.NoError(t, <-drained)

	return buf.String(), execErr
}

func TestConnectionCount(t *testing.T) {
	setupConnectionCountHTTPMock := func(t *testing.T, statusCode int, body string) {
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

		httpmock.RegisterResponder("GET", testContext.BaseURL+"/"+connectionApiPath,
			httpmock.NewStringResponder(statusCode, body))
	}

	t.Run("returns ErrInvalidAPIResponse for HTTP 200 null body", func(t *testing.T) {
		setupConnectionCountHTTPMock(t, 200, "null")

		_, err := executeConnectionCountCommand(t, []string{"--count"})
		require.Error(t, err)

		expectedErr := utils.ErrInvalidAPIResponse(fmt.Errorf("expected a connections page object, got nil (%s)", utils.ErrInvalidAPIResponseCode))
		utils.AssertMeshkitErrorsEqual(t, err, expectedErr)
	})

	t.Run("propagates fetch error", func(t *testing.T) {
		setupConnectionCountHTTPMock(t, 500, "internal error")

		_, err := executeConnectionCountCommand(t, []string{"--count"})
		require.Error(t, err)

		expectedErr := utils.ErrMesheryServerInternalError(errors.New("internal error"))
		utils.AssertMeshkitErrorsEqual(t, err, expectedErr)
	})

	t.Run("displays total connection count from HTTP response", func(t *testing.T) {
		_, filename, _, ok := runtime.Caller(0)
		require.True(t, ok)
		fixturesDir := filepath.Join(filepath.Dir(filename), "fixtures")
		apiResponse := utils.NewGoldenFile(t, "list.connection.api.response.golden", fixturesDir).Load()

		setupConnectionCountHTTPMock(t, 200, apiResponse)

		out, err := executeConnectionCountCommand(t, []string{"--count"})
		require.NoError(t, err)
		assert.Contains(t, utils.StripAnsiEscapeCodes(out), "Total number of connections: 6")
	})
}
