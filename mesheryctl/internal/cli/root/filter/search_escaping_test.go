package filter

import (
	"io"
	"net/http"
	"testing"

	"github.com/jarcoal/httpmock"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/stretchr/testify/require"
)

func TestFilterListSearchReachesServerUnchanged(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	origToken := utils.TokenFlag
	utils.TokenFlag = utils.GetToken(t)
	defer func() { utils.TokenFlag = origToken }()

	mesheryctlflags.InitValidators(FilterCmd)

	var searches []string
	httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/api/filter",
		func(req *http.Request) (*http.Response, error) {
			searches = append(searches, req.URL.Query().Get("search"))
			// Only the request matters here, so end the command after it.
			return httpmock.NewStringResponse(http.StatusInternalServerError, "stop"), nil
		})

	for _, name := range []string{"my filter", "R&D", "C++", "run #2", "100% load", "a=b&page=9"} {
		t.Run(name, func(t *testing.T) {
			searches = nil
			FilterCmd.SetOut(io.Discard)
			FilterCmd.SetErr(io.Discard)
			FilterCmd.SetArgs([]string{"list", name})
			_ = FilterCmd.Execute()

			require.Equal(t, []string{name}, searches)
		})
	}
}
