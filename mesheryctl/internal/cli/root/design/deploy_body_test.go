package design

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The page-two lookup tests compare printed output only. This one captures the
// deploy body and checks that design deploy sends the exact-name design from
// page 1, not the first design returned by the search.
func TestDeployDeploysTheExactNameDesignFromThePageTwo(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	require.True(t, ok, "not able to get current working directory")
	fixtures := filepath.Join(filepath.Dir(filename), "fixtures")
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(fixtures, name))
		require.NoError(t, err)
		return string(b)
	}

	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	utils.TokenFlag = utils.GetToken(t)
	base := testContext.BaseURL

	mockClusters(t, base)

	httpmock.RegisterResponder("GET", base+"/api/pattern?populate=pattern_file&search=nginx", httpmock.NewStringResponder(http.StatusOK, read("design.search.page0.response.golden")))
	httpmock.RegisterResponder("GET", base+"/api/pattern?page=1&populate=pattern_file&search=nginx", httpmock.NewStringResponder(http.StatusOK, read("design.search.page1.response.golden")))

	var deployBody []byte
	httpmock.RegisterResponder("POST", base+"/api/pattern/deploy?"+clustersQuery, func(req *http.Request) (*http.Response, error) {
		payload, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		deployBody = payload
		return httpmock.NewStringResponse(http.StatusOK, read("deploy.designdeploy.response.golden")), nil
	})

	require.NoError(t, deployDesignCmd.Flags().Set("contexts", "all"))
	defer func() { _ = deployDesignCmd.Flags().Set("contexts", "") }()
	require.NoError(t, deployDesignCmd.RunE(deployDesignCmd, []string{"nginx"}))

	var deployed struct {
		PatternFile string `json:"patternFile"`
	}
	require.NoError(t, json.Unmarshal(deployBody, &deployed))
	assert.Contains(t, deployed.PatternFile, "NginxExact")
	assert.NotContains(t, deployed.PatternFile, "MesheryGeneratedPatternFile")
}
