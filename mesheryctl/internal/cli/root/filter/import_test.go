package filter

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/stretchr/testify/require"
)

func TestImportCmdLocalRelativeFile(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	defer utils.StopMockery(t)
	defer utils.ResetCommandFlags(FilterCmd, t)

	utils.TokenFlag = utils.GetToken(t)
	previousDir, err := os.Getwd()
	require.NoError(t, err)
	tempDir := t.TempDir()
	require.NoError(t, os.Chdir(tempDir))
	t.Cleanup(func() { require.NoError(t, os.Chdir(previousDir)) })

	const fileName = "my-filter.wasm"
	fileContent := []byte("wasm filter bytes")
	require.NoError(t, os.WriteFile(fileName, fileContent, 0600))

	var request map[string]interface{}
	httpmock.RegisterResponder("POST", testContext.BaseURL+"/api/filter", func(req *http.Request) (*http.Response, error) {
		payload, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(payload, &request); err != nil {
			return nil, err
		}
		return httpmock.NewStringResponse(200, "{}"), nil
	})

	FilterCmd.SetArgs([]string{"import", fileName})
	require.NoError(t, FilterCmd.Execute())

	require.NotContains(t, request, "url")
	// Without --wasm-config the request omits config, so the server keeps
	// any configuration it already stores.
	require.NotContains(t, request, "config")
	filterData, ok := request["filterData"].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, fileName, filterData["name"])
	require.Equal(t, base64.StdEncoding.EncodeToString(fileContent), filterData["filterFile"])

	request = nil
	FilterCmd.SetArgs([]string{"import", "  " + fileName + "  ", "--name", "  custom filter  "})
	require.NoError(t, FilterCmd.Execute())
	require.Equal(t, "custom filter", request["filterData"].(map[string]interface{})["name"])
}

func TestImportCmdSendsInlineWASMConfig(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	defer utils.StopMockery(t)
	defer utils.ResetCommandFlags(FilterCmd, t)

	utils.TokenFlag = utils.GetToken(t)
	previousDir, err := os.Getwd()
	require.NoError(t, err)
	tempDir := t.TempDir()
	require.NoError(t, os.Chdir(tempDir))
	t.Cleanup(func() { require.NoError(t, os.Chdir(previousDir)) })

	const fileName = "my-filter.wasm"
	require.NoError(t, os.WriteFile(fileName, []byte("wasm filter bytes"), 0600))

	var request map[string]interface{}
	httpmock.RegisterResponder("POST", testContext.BaseURL+"/api/filter", func(req *http.Request) (*http.Response, error) {
		payload, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(payload, &request); err != nil {
			return nil, err
		}
		return httpmock.NewStringResponse(200, "{}"), nil
	})

	FilterCmd.SetArgs([]string{"import", fileName, "--wasm-config", "ratelimit: 100"})
	require.NoError(t, FilterCmd.Execute())

	require.Equal(t, "ratelimit: 100", request["config"])
}

func TestImportCmdRemoteURL(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	defer utils.StopMockery(t)
	defer utils.ResetCommandFlags(FilterCmd, t)

	utils.TokenFlag = utils.GetToken(t)

	var request map[string]interface{}
	httpmock.RegisterResponder("POST", testContext.BaseURL+"/api/filter", func(req *http.Request) (*http.Response, error) {
		payload, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(payload, &request); err != nil {
			return nil, err
		}
		return httpmock.NewStringResponse(200, "{}"), nil
	})

	const remoteURL = "https://example.com/my-filter.wasm"
	FilterCmd.SetArgs([]string{"import", "  " + remoteURL + "\t"})
	require.NoError(t, FilterCmd.Execute())

	require.Equal(t, remoteURL, request["url"])
	require.NotContains(t, request, "filterData")
}

func TestImportCmdRemoteURLRejectsName(t *testing.T) {
	utils.InitTestEnvironment(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	defer utils.StopMockery(t)
	defer utils.ResetCommandFlags(FilterCmd, t)

	utils.TokenFlag = utils.GetToken(t)

	const remoteURL = "https://example.com/my-filter.wasm"
	FilterCmd.SetArgs([]string{"import", remoteURL, "--name", "custom-filter"})

	err := FilterCmd.Execute()
	require.ErrorContains(t, err, "--name is only supported for local filter file imports")
}

func TestImportCmdRejectsBlankInput(t *testing.T) {
	utils.InitTestEnvironment(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	defer utils.StopMockery(t)

	for _, tt := range []struct {
		name string
		args []string
		want string
	}{
		{"blank URI", []string{"import", " \t "}, "URI is required"},
		{"blank name", []string{"import", "missing.wasm", "--name", "  "}, "--name cannot be blank"},
		{"empty name", []string{"import", "missing.wasm", "--name="}, "--name cannot be blank"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			defer utils.ResetCommandFlags(FilterCmd, t)
			FilterCmd.SetArgs(tt.args)
			require.ErrorContains(t, FilterCmd.Execute(), tt.want)
			require.Zero(t, httpmock.GetTotalCallCount())
		})
	}
}

func TestImportCmdRejectsMoreThanOneURI(t *testing.T) {
	utils.InitTestEnvironment(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	defer utils.StopMockery(t)
	defer utils.ResetCommandFlags(FilterCmd, t)

	utils.TokenFlag = utils.GetToken(t)
	tempDir := t.TempDir()
	first := tempDir + "/first.wasm"
	second := tempDir + "/second.wasm"
	require.NoError(t, os.WriteFile(first, []byte("first"), 0600))
	require.NoError(t, os.WriteFile(second, []byte("second"), 0600))

	// No responder is registered, so any request would fail the import with
	// a different error.
	FilterCmd.SetArgs([]string{"import", first, second})

	err := FilterCmd.Execute()
	require.ErrorContains(t, err, "filter import takes one URI, got 2")
	require.Zero(t, httpmock.GetTotalCallCount())
}

func TestImportCmdReturnsServerErrorUnwrapped(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	defer utils.StopMockery(t)
	defer utils.ResetCommandFlags(FilterCmd, t)

	utils.TokenFlag = utils.GetToken(t)
	httpmock.RegisterResponder("POST", testContext.BaseURL+"/api/filter",
		httpmock.NewStringResponder(http.StatusBadRequest, "invalid filter payload"))

	FilterCmd.SetArgs([]string{"import", "https://example.com/my-filter.wasm"})
	err := FilterCmd.Execute()

	require.ErrorContains(t, err, "invalid filter payload")
	require.Equal(t, utils.ErrFailReqStatusCode, meshkiterrors.GetCode(err))
}
