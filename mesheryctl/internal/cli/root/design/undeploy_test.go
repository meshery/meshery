package design

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUndeployCmd(t *testing.T) {
	// create a test helper
	_ = utils.NewTestHelper(t)

	// get current directory
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)
	fixturesDir := filepath.Join(currDir, "fixtures")

	_, expectedFileReadErr := os.ReadFile(invalidFilePath)

	// test scenrios for fetching data
	tests := []utils.MesheryMultiURLCommamdTest{
		{
			Name:             "given valid file when design undeploy then design is undeployed",
			Args:             []string{"undeploy", "-f", filepath.Join(fixturesDir, "sampleDesign.golden")},
			ExpectedResponse: "undeploy.output.golden",
			URLs: []utils.MockURL{
				{
					Method:       "DELETE",
					URL:          "/api/pattern/deploy",
					Response:     "undeploy.response.golden",
					ResponseCode: 200,
				},
			},
			ExpectError: false,
		},
		{
			Name:             "given valid relative file when design undeploy then design is undeployed",
			Args:             []string{"undeploy", "-f", filepath.Join("fixtures", "sampleDesign.golden")},
			ExpectedResponse: "undeploy.output.golden",
			URLs: []utils.MockURL{
				{
					Method:       "DELETE",
					URL:          "/api/pattern/deploy",
					Response:     "undeploy.response.golden",
					ResponseCode: 200,
				},
			},
			ExpectError: false,
		},
		{
			Name:             "given invalid file path when design undeploy then error is thrown",
			Args:             []string{"undeploy", "-f", invalidFilePath},
			ExpectedResponse: "",
			URLs:             []utils.MockURL{},
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrFileRead(expectedFileReadErr),
		},
		{
			Name:             "given URL when design undeploy then error is thrown",
			Args:             []string{"undeploy", "-f", "https://raw.githubusercontent.com/meshery/meshery/master/samples/test.yaml"},
			ExpectedResponse: "",
			URLs:             []utils.MockURL{},
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrInvalidArgument(fmt.Errorf("URLs are not currently supported")),
		},
		{
			Name:             "given no args when design undeploy then usage error is returned",
			Args:             []string{"undeploy"},
			ExpectedResponse: "",
			URLs:             []utils.MockURL{},
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError: ErrUndeployDesign(
				fmt.Errorf("provide either a design ID or -f [filepath]"),
			),
		},
		{
			Name:             "given empty file flag when design undeploy then error is thrown",
			Args:             []string{"undeploy", "-f", ""},
			ExpectedResponse: "",
			URLs:             []utils.MockURL{},
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError: ErrUndeployDesign(
				fmt.Errorf("Usage: mesheryctl design undeploy -f [filepath]"),
			),
		},
		{
			Name:             "given empty target when design undeploy then error is thrown",
			Args:             []string{"undeploy", "   "},
			ExpectedResponse: "",
			URLs:             []utils.MockURL{},
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrInvalidArgument(fmt.Errorf("target cannot be empty")),
		},
		{
			Name:             "given too many positional arguments when design undeploy then error is thrown",
			Args:             []string{"undeploy", "design1", "design2"},
			ExpectedResponse: "",
			URLs:             []utils.MockURL{},
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrInvalidArgument(fmt.Errorf("expected at most one positional argument, got 2")),
		},
		{
			Name:             "given both positional argument and file flag when design undeploy then error is thrown",
			Args:             []string{"undeploy", "my-design", "-f", filepath.Join(fixturesDir, "sampleDesign.golden")},
			ExpectedResponse: "",
			URLs:             []utils.MockURL{},
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrInvalidArgument(fmt.Errorf("cannot specify both a positional argument and the --file flag")),
		},
	}

	// Run tests
	utils.RunMesheryctlMultiURLTests(t, update, DesignCmd, tests, currDir, "design", resetVariables)
}

func TestUndeployFileDoesNotSaveDesign(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	t.Cleanup(func() {
		utils.StopMockery(t)
		utils.ResetCommandFlags(DesignCmd, t)
		resetVariables()
	})

	_, filename, _, ok := runtime.Caller(0)
	require.True(t, ok)
	samplePath := filepath.Join(filepath.Dir(filename), "fixtures", "sampleDesign.golden")
	wantDesign, err := os.ReadFile(samplePath)
	require.NoError(t, err)

	previousToken := utils.TokenFlag
	utils.TokenFlag = utils.GetToken(t)
	t.Cleanup(func() { utils.TokenFlag = previousToken })

	_ = utils.SetupMeshkitLoggerTesting(t, false)

	httpmock.RegisterResponder(http.MethodPost, testContext.BaseURL+"/api/pattern",
		func(_ *http.Request) (*http.Response, error) {
			t.Fatal("unexpected POST /api/pattern call during design undeploy -f")
			return nil, nil
		})

	var capturedPayload models.MesheryPatternFileDeployPayload
	deleteCalled := false
	httpmock.RegisterResponder(http.MethodDelete, testContext.BaseURL+"/api/pattern/deploy",
		func(req *http.Request) (*http.Response, error) {
			deleteCalled = true
			body, readErr := io.ReadAll(req.Body)
			require.NoError(t, readErr)
			require.NoError(t, json.Unmarshal(body, &capturedPayload))
			return httpmock.NewStringResponse(http.StatusOK, "undeployed"), nil
		})

	DesignCmd.SetArgs([]string{"undeploy", "-f", samplePath})
	err = DesignCmd.Execute()
	require.NoError(t, err)
	assert.True(t, deleteCalled, "expected DELETE /api/pattern/deploy to be called")
	assert.Equal(t, string(wantDesign), capturedPayload.PatternFile)
	assert.Zero(t, httpmock.GetCallCountInfo()["POST "+testContext.BaseURL+"/api/pattern"])
}
