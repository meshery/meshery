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
	filterData, ok := request["filterData"].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, fileName, filterData["name"])
	require.Equal(t, base64.StdEncoding.EncodeToString(fileContent), filterData["filterFile"])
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
	FilterCmd.SetArgs([]string{"import", remoteURL})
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

func TestImportCmdWhitespaceValidation(t *testing.T) {
	t.Run("rejects whitespace-only URI argument", func(t *testing.T) {
		utils.InitTestEnvironment(t)
		_ = utils.SetupMeshkitLoggerTesting(t, false)
		defer utils.StopMockery(t)
		defer utils.ResetCommandFlags(FilterCmd, t)
		utils.TokenFlag = utils.GetToken(t)

		FilterCmd.SetArgs([]string{"import", "   "})
		err := FilterCmd.Execute()
		utils.AssertMeshkitErrorsEqual(t, err, ErrFilterURIRequired("import"))
	})

	t.Run("rejects whitespace-only --name flag", func(t *testing.T) {
		utils.InitTestEnvironment(t)
		_ = utils.SetupMeshkitLoggerTesting(t, false)
		defer utils.StopMockery(t)
		defer utils.ResetCommandFlags(FilterCmd, t)
		utils.TokenFlag = utils.GetToken(t)

		FilterCmd.SetArgs([]string{"import", "https://example.com/my-filter.wasm", "--name", "  \t "})
		err := FilterCmd.Execute()
		require.ErrorContains(t, err, "filter name cannot be empty")
	})

	t.Run("trims padded remote URL argument", func(t *testing.T) {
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

		FilterCmd.SetArgs([]string{"import", "  https://example.com/my-filter.wasm  "})
		require.NoError(t, FilterCmd.Execute())
		require.Equal(t, "https://example.com/my-filter.wasm", request["url"])
	})

	t.Run("trims padded local file path and padded --name", func(t *testing.T) {
		testContext := utils.InitTestEnvironment(t)
		_ = utils.SetupMeshkitLoggerTesting(t, false)
		defer utils.StopMockery(t)
		defer utils.ResetCommandFlags(FilterCmd, t)
		utils.TokenFlag = utils.GetToken(t)

		previousDir, err := os.Getwd()
		require.NoError(t, err)
		tempDir := t.TempDir()
		require.NoError(t, os.Chdir(tempDir))
		t.Cleanup(func() { _ = os.Chdir(previousDir) })

		require.NoError(t, os.WriteFile("local-filter.wasm", []byte("wasm-bytes"), 0o600))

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

		FilterCmd.SetArgs([]string{"import", "  local-filter.wasm  ", "--name", "  trimmed-filter  "})
		require.NoError(t, FilterCmd.Execute())

		filterData, ok := request["filterData"].(map[string]interface{})
		require.True(t, ok, "expected filterData object in request")
		require.Equal(t, "trimmed-filter", filterData["name"])
	})
}
