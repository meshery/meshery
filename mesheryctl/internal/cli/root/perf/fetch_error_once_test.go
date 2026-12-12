package perf

import (
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
)

// A fetch error must be returned, not also logged: cobra prints the returned
// error, so logging it as well shows it twice.
func TestPerfFetchErrorIsReturnedNotLogged(t *testing.T) {
	profileID := "a947dff3-1415-4ca6-8922-e35b3232bd78"

	tests := []struct {
		name string
		args []string
	}{
		{name: "delete by name", args: []string{"delete", "istio-test", "--yes"}},
		{name: "delete by uuid", args: []string{"delete", profileID, "--yes"}},
		{name: "profile", args: []string{"profile", "istio-test"}},
		{name: "result", args: []string{"result", "istio-test"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testContext := utils.InitTestEnvironment(t)
			previousToken := utils.TokenFlag
			utils.TokenFlag = utils.GetToken(t)
			logs := utils.SetupMeshkitLoggerTesting(t, false)
			// Log.Error writes to the error output, which the helper leaves on stderr.
			utils.Log.UpdateErrorLogOutput(logs)
			t.Cleanup(func() {
				utils.Log.UpdateErrorLogOutput(os.Stderr)
				utils.StopMockery(t)
				utils.ResetCommandFlags(PerfCmd, t)
				resetVariables()
				utils.TokenFlag = previousToken
			})

			profileURL := testContext.BaseURL + "/api/performance/profiles"
			failing := httpmock.NewStringResponder(http.StatusInternalServerError, `{"error":"database unavailable"}`)
			httpmock.RegisterResponder("GET", profileURL, failing)
			httpmock.RegisterResponder("GET", profileURL+"/"+profileID, failing)

			PerfCmd.SetArgs(tt.args)
			err := PerfCmd.Execute()
			if err == nil {
				t.Fatal("expected the failed fetch to return an error")
			}

			firstLine := strings.SplitN(err.Error(), "\n", 2)[0]
			if strings.Contains(logs.String(), firstLine) {
				t.Errorf("error was logged as well as returned, so it prints twice; log output:\n%s", logs.String())
			}
		})
	}
}
