package perf

import (
	"bytes"
	"net/http"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestResultViewPrintsLatenciesInMilliseconds runs `perf result --view` against a
// result as fortio reports it, in seconds, and checks the line the user reads.
func TestResultViewPrintsLatenciesInMilliseconds(t *testing.T) {
	output := runResultViewWithPercentiles(t, `[
		{"Percentile": 50, "Value": 0.0015},
		{"Percentile": 75, "Value": 0.002},
		{"Percentile": 90, "Value": 0.003},
		{"Percentile": 99, "Value": 0.008},
		{"Percentile": 99.9, "Value": 0.0095}
	]`)
	assert.Contains(t, output, "Latencies _ms: Avg: 2, Max: 10, Min: 1, P50: 1.5, P90: 3, P99: 8")
}

func TestResultViewPrintsElapsedDuration(t *testing.T) {
	output := runResultView(t, `[]`, `{}`)
	assert.Contains(t, output, "Test run duration: 6.398s\n")
}

// TestResultViewMissingPercentiles verifies that missing P50/P90/P99
// percentiles render as "N/A" rather than "0", while genuine 0 ms measurements
// still render as "0".
func TestResultViewMissingPercentiles(t *testing.T) {
	tests := []struct {
		name            string
		percentilesJSON string
		want            string
	}{
		{
			name:            "only P50 reported",
			percentilesJSON: `[{"Percentile": 50, "Value": 0.0015}]`,
			want:            "Latencies _ms: Avg: 2, Max: 10, Min: 1, P50: 1.5, P90: N/A, P99: N/A",
		},
		{
			name:            "no percentiles reported",
			percentilesJSON: `[]`,
			want:            "Latencies _ms: Avg: 2, Max: 10, Min: 1, P50: N/A, P90: N/A, P99: N/A",
		},
		{
			name:            "measured zero percentiles",
			percentilesJSON: `[{"Percentile": 50, "Value": 0}, {"Percentile": 90, "Value": 0}, {"Percentile": 99, "Value": 0}]`,
			want:            "Latencies _ms: Avg: 2, Max: 10, Min: 1, P50: 0, P90: 0, P99: 0",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			output := runResultViewWithPercentiles(t, tc.percentilesJSON)
			assert.Contains(t, output, tc.want)
		})
	}
}

// TestResultViewShowsFailedRequests checks that --view tells how many requests
// failed, and says nothing when the result has no status counts.
func TestResultViewShowsFailedRequests(t *testing.T) {
	assert.Contains(t, runResultView(t, `[]`, `{"-1": 5689}`), "Failed requests: 5689 of 5689 (no response: 5689)")
	assert.Contains(t, runResultView(t, `[]`, `{"200": 5, "503": 2}`), "Failed requests: 2 of 7 (200: 5, 503: 2)")
	assert.NotContains(t, runResultView(t, `[]`, `{}`), "Failed requests")
}

// TestResultViewStandardizedTimestamp verifies that a valid testStartTime
// is formatted with the standard Year-Month-Day format (2006-01-02 15:04:05).
func TestResultViewStandardizedTimestamp(t *testing.T) {
	output := runResultViewWithPercentiles(t, `[{"Percentile": 50, "Value": 0.001}]`)
	assert.Contains(t, output, "Start Time: 2026-11-06 10:00:00")
}

// TestResultViewToleratesNilTestStartTime verifies that a performance result
// with a null testStartTime does not panic and reports "None".
func TestResultViewToleratesNilTestStartTime(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	_, filename, _, ok := runtime.Caller(0)
	require.True(t, ok, "not able to get current working directory")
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
			"testStartTime": null,
			"runnerResults": {
				"DurationHistogram": {
					"Avg": 0.002, "Max": 0.01, "Min": 0.001,
					"Percentiles": [{"Percentile": 50, "Value": 0.001}]
				}
			}
		}]}`))

	resetVariables()
	defer resetVariables()
	viewSingleResult = true
	defer func() { viewSingleResult = false }()

	var buf bytes.Buffer
	resultCmd.SetOut(&buf)
	defer resultCmd.SetOut(nil)

	runErr := resultCmd.RunE(resultCmd, []string{"my-profile"})
	require.NoError(t, runErr)

	assert.Contains(t, buf.String(), "Start Time: None")
	assert.Contains(t, buf.String(), "Test run duration: N/A")
}

// TestPerformanceResultsToStringArrays_NilStartTime verifies that
// performanceResultsToStringArrays handles a result with nil TestStartTime
// safely without panicking.
func TestPerformanceResultsToStringArrays_NilStartTime(t *testing.T) {
	results := []models.PerformanceResult{
		{
			Name:          "nil-time-test",
			TestStartTime: nil,
		},
	}
	data, expanded := performanceResultsToStringArrays(results)
	require.Len(t, data, 1)
	require.Len(t, expanded, 1)
	assert.Equal(t, "-", data[0][4], "no status counts")
	assert.Equal(t, "None", data[0][7])
	assert.Len(t, resultPromptHeader, len(data[0])+1, "the picker adds an index column")
	assert.Nil(t, expanded[0].StartTime)
}

// TestResultViewMatchesPercentilesByField runs `perf result --view` against a
// result whose percentile list is out of order and carries an extra 99.99
// entry, and checks the percentiles are still matched by their Percentile
// field rather than by slice position.
func TestResultViewMatchesPercentilesByField(t *testing.T) {
	output := runResultViewWithPercentiles(t, `[
		{"Percentile": 99, "Value": 0.008},
		{"Percentile": 99.99, "Value": 0.0099},
		{"Percentile": 50, "Value": 0.0015},
		{"Percentile": 90, "Value": 0.003},
		{"Percentile": 99.9, "Value": 0.0095}
	]`)
	assert.Contains(t, output, "Latencies _ms: Avg: 2, Max: 10, Min: 1, P50: 1.5, P90: 3, P99: 8")
}

// runResultViewWithPercentiles runs `perf result --view` against a single
// mocked result whose DurationHistogram carries the given percentile list,
// and returns the captured stdout.
func runResultViewWithPercentiles(t *testing.T, percentilesJSON string) string {
	t.Helper()
	return runResultView(t, percentilesJSON, `{}`)
}

func runResultView(t *testing.T, percentilesJSON, retCodesJSON string) string {
	t.Helper()
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	_, filename, _, ok := runtime.Caller(0)
	require.True(t, ok, "not able to get current working directory")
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
			"runnerResults": {
				"RequestedDuration": "5s",
				"ActualDuration": 6397944100,
				"RetCodes": `+retCodesJSON+`,
				"DurationHistogram": {
					"Avg": 0.002, "Max": 0.01, "Min": 0.001,
					"Percentiles": `+percentilesJSON+`
				}
			}
		}]}`))

	resetVariables()
	defer resetVariables()
	viewSingleResult = true
	defer func() { viewSingleResult = false }()

	var buf bytes.Buffer
	resultCmd.SetOut(&buf)
	defer resultCmd.SetOut(nil)

	runErr := resultCmd.RunE(resultCmd, []string{"my-profile"})
	require.NoError(t, runErr)

	return buf.String()
}

func TestFormatRunDuration(t *testing.T) {
	for _, tc := range []struct {
		ns   uint64
		want string
	}{
		{0, "N/A"},
		{1, "0s"},
		{500_000_000, "0.5s"},
		{999_499_999, "0.999s"},
		{999_500_000, "1s"},
		{125_300_000_000, "125.3s"},
		{^uint64(0), "18446744073.71s"},
	} {
		assert.Equal(t, tc.want, formatRunDuration(tc.ns), "ns=%d", tc.ns)
	}
}
