package perf

import (
	"bytes"
	"net/http"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestResultViewPreservesFractionalQPS runs `perf result` in view mode against a mocked server returning fortio QPS values and checks
// fractional rates are not truncated to an integer (issue #25059).
func TestResultViewPreservesFractionalQPS(t *testing.T) {
	cases := []struct {
		name, qps, want string
	}{
		{"sub-one rate", "0.9966", "0.997"},
		{"whole rate", "300", "300"},
		{"zero", "0", "0"},
		{"trailing zeros trimmed", "16.4", "16.4"},
	}
	for _, tc := range cases {
		for _, view := range []bool{true} {
			name := tc.name + "/list"
			if view {
				name = tc.name + "/view"
			}
			t.Run(name, func(t *testing.T) {
				testContext := utils.InitTestEnvironment(t)
				defer utils.StopMockery(t)
				_ = utils.SetupMeshkitLoggerTesting(t, false)
				_, filename, _, ok := runtime.Caller(0)
				require.True(t, ok)
				origToken := utils.TokenFlag
				utils.TokenFlag = filepath.Join(filepath.Dir(filename), "fixtures", "auth.json")
				defer func() { utils.TokenFlag = origToken }()

				const profileID = "906f8876-33b5-4a97-906e-7a409d3b8ae9"
				httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/api/performance/profiles",
					httpmock.NewStringResponder(http.StatusOK,
						`{"profiles":[{"id":"`+profileID+`","name":"my-profile","endpoints":["https://meshery.io"]}],"totalCount":1}`))
				httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/api/user/performance/profiles/"+profileID+"/results",
					httpmock.NewStringResponder(http.StatusOK, `{"results":[{
						"name": "my-result",
						"testStartTime": "2026-11-06T10:00:00Z",
						"runnerResults": {"ActualQPS": `+tc.qps+`, "QPS": `+tc.qps+`,
							"DurationHistogram": {"Avg": 0.002, "Max": 0.01, "Min": 0.001,
								"Percentiles": [{"Percentile": 50, "Value": 0.001}]}}
					}]}`))

				resetVariables()
				defer resetVariables()
				viewSingleResult = view
				defer func() { viewSingleResult = false }()

				var buf bytes.Buffer
				resultCmd.SetOut(&buf)
				defer resultCmd.SetOut(nil)
				require.NoError(t, resultCmd.RunE(resultCmd, []string{"my-profile"}))

				assert.Contains(t, buf.String(), "QPS: "+tc.want+"\n")
			})
		}
	}
}
