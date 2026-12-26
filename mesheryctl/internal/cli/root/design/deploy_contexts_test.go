package design

import (
	"io"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestDeployRequiresContexts pins that a deploy with no target refuses to run,
// lists the clusters it could have targeted, and sends nothing to the server.
func TestDeployRequiresContexts(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	t.Cleanup(func() {
		utils.StopMockery(t)
		utils.ResetCommandFlags(DesignCmd, t)
	})
	output := utils.SetupMeshkitLoggerTesting(t, false)
	utils.TokenFlag = utils.GetToken(t)
	mockClusters(t, testContext.BaseURL)

	httpmock.RegisterResponder(http.MethodPost, testContext.BaseURL+"/api/pattern/deploy",
		func(*http.Request) (*http.Response, error) {
			t.Error("a deploy without --contexts must not reach the server")
			return httpmock.NewStringResponse(http.StatusOK, `{}`), nil
		})

	DesignCmd.SetArgs([]string{"deploy", "-f", filepath.Join("fixtures", "sampleDesign.golden")})
	err := DesignCmd.Execute()

	require.Error(t, err)
	assert.Contains(t, err.Error(), "--contexts is required")
	assert.Contains(t, err.Error(), "east (https://east.example.com:6443) "+"3f2504e0-4f89-41d3-9a0c-0305e82c3301")
	assert.NotContains(t, output.String(), "design deployed")
	assert.Zero(t, httpmock.GetCallCountInfo()["POST "+testContext.BaseURL+"/api/pattern/deploy"])
}

// TestDeployTargetsOneCluster pins that an explicit connection ID reaches the
// server as that cluster's context ID, the value Meshery Server matches.
func TestDeployTargetsOneCluster(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	t.Cleanup(func() {
		utils.StopMockery(t)
		utils.ResetCommandFlags(DesignCmd, t)
	})
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	utils.TokenFlag = utils.GetToken(t)
	mockClusters(t, testContext.BaseURL)

	deployed := 0
	httpmock.RegisterResponder(http.MethodPost, testContext.BaseURL+"/api/pattern/deploy?contexts=west-context-id",
		func(req *http.Request) (*http.Response, error) {
			deployed++
			_, _ = io.Copy(io.Discard, req.Body)
			return httpmock.NewStringResponse(http.StatusOK, `{}`), nil
		})

	DesignCmd.SetArgs([]string{"deploy", "-f", filepath.Join("fixtures", "sampleDesign.golden"), "--skip-save",
		"--contexts", "9e107d9d-372b-4b55-9c1c-2d3f7a1b2c4d"})
	require.NoError(t, DesignCmd.Execute())

	assert.Equal(t, 1, deployed)
}
