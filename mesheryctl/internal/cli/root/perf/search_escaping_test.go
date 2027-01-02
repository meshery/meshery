package perf

import (
	"io"
	"net/http"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/stretchr/testify/require"
)

func TestProfileSearchReachesServerUnchanged(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	_, filename, _, ok := runtime.Caller(0)
	require.True(t, ok, "not able to get current working directory")
	origToken := utils.TokenFlag
	utils.TokenFlag = filepath.Join(filepath.Dir(filename), "fixtures", "auth.json")
	defer func() { utils.TokenFlag = origToken }()

	var searches []string
	httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/api/performance/profiles",
		func(req *http.Request) (*http.Response, error) {
			searches = append(searches, req.URL.Query().Get("search"))
			// Only the request matters here, so end each command after it.
			return httpmock.NewStringResponse(http.StatusInternalServerError, "stop"), nil
		})

	commands := map[string][]string{
		"profile": {"profile"},
		"result":  {"result"},
		"apply":   {"apply"},
		"delete":  {"delete"},
	}
	names := []string{"my profile", "R&D", "C++", "run #2", "100% load", "a=b&page=9"}

	for command, args := range commands {
		for _, name := range names {
			t.Run(command+" "+name, func(t *testing.T) {
				searches = nil
				resetVariables()
				defer resetVariables()

				PerfCmd.SetOut(io.Discard)
				PerfCmd.SetErr(io.Discard)
				PerfCmd.SetArgs(append(append([]string{}, args...), name))
				_ = PerfCmd.Execute()

				require.Equal(t, []string{name}, searches)
			})
		}
	}
}
