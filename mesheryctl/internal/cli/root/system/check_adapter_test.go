package system

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/stretchr/testify/assert"
)

// TestRunComponentsHealthChecksAdapterOptional verifies that the component
// health check run by the full system check and by doctor reports the status
// of whatever adapters are deployed without requiring one: no adapters is a
// passing case, a deployed adapter is checked, and an adapter that cannot be
// discovered or reached is only a warning. The explicit `system check
// --components`/`--adapters`/`--adapter` paths stay strict and are covered by
// TestRunAdapterHealthChecksUnknownAdapter.
func TestRunComponentsHealthChecksAdapterOptional(t *testing.T) {
	setupContextTestEnv(t)
	t.Cleanup(BreakupFunc)
	origToken := utils.TokenFlag
	utils.TokenFlag = utils.GetToken(t)
	t.Cleanup(func() { utils.TokenFlag = origToken })
	prevFailure := failure
	t.Cleanup(func() { failure = prevFailure })

	const (
		syncURL          = "http://localhost:9081/api/system/sync"
		adapterCall      = "GET http://localhost:9081/api/system/adapters"
		oneAdapterInSync = `{"meshAdapters":[{"adapterLocation":"meshery-istio:10000"}]}`
	)

	tests := []struct {
		name             string
		syncStatus       int
		syncBody         string
		adapterStatus    int
		wantLogs         []string
		wantAdapterCalls int
		wantFailureDelta int
	}{
		{
			name:       "no adapters configured",
			syncStatus: http.StatusOK,
			syncBody:   `{"meshAdapters":[]}`,
			wantLogs:   []string{"No components configured in current context"},
		},
		{
			name:             "adapter present and reachable",
			syncStatus:       http.StatusOK,
			syncBody:         oneAdapterInSync,
			adapterStatus:    http.StatusOK,
			wantLogs:         []string{"✓ meshery-istio:10000 adapter is running and reachable"},
			wantAdapterCalls: 1,
		},
		{
			name:             "adapter present but unreachable is a warning",
			syncStatus:       http.StatusOK,
			syncBody:         oneAdapterInSync,
			adapterStatus:    http.StatusServiceUnavailable,
			wantLogs:         []string{"!! Meshery Adapter for meshery-istio:10000 returned status 503"},
			wantAdapterCalls: 1,
		},
		{
			name:       "adapter discovery unavailable is a warning",
			syncStatus: http.StatusInternalServerError,
			wantLogs:   []string{"unable to check adapters"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := utils.SetupMeshkitLoggerTesting(t, false)
			httpmock.Activate()
			t.Cleanup(httpmock.DeactivateAndReset)
			httpmock.RegisterResponder(http.MethodGet, syncURL,
				httpmock.NewStringResponder(tt.syncStatus, tt.syncBody))
			if tt.adapterStatus != 0 {
				httpmock.RegisterResponder(http.MethodGet, "http://localhost:9081/api/system/adapters",
					httpmock.NewStringResponder(tt.adapterStatus, `{}`))
			}
			failure = prevFailure
			hc := &HealthChecker{Options: &HealthCheckOptions{PrintLogs: true}, mctlCfg: mctlCfg}

			err := hc.runComponentsHealthChecks()

			assert.NoError(t, err)
			for _, want := range tt.wantLogs {
				assert.Contains(t, logs.String(), want)
			}
			assert.Equal(t, tt.wantAdapterCalls, httpmock.GetCallCountInfo()[adapterCall])
			assert.Equal(t, prevFailure+tt.wantFailureDelta, failure)
		})
	}
}

// TestRunAdapterChecksEscapeAdapterLocation verifies that an adapter location
// containing query delimiters is sent as a single query parameter, so the
// server is asked about the same adapter name the check reports.
func TestRunAdapterChecksEscapeAdapterLocation(t *testing.T) {
	setupContextTestEnv(t)
	utils.SetupMeshkitLoggerTesting(t, false)
	t.Cleanup(BreakupFunc)
	origToken := utils.TokenFlag
	utils.TokenFlag = utils.GetToken(t)
	t.Cleanup(func() { utils.TokenFlag = origToken })
	prevFailure := failure
	t.Cleanup(func() { failure = prevFailure })

	const location = `meshery-istio:10000&x=1#frag`
	httpmock.Activate()
	t.Cleanup(httpmock.DeactivateAndReset)
	httpmock.RegisterResponder(http.MethodGet, "http://localhost:9081/api/system/sync",
		httpmock.NewStringResponder(http.StatusOK, fmt.Sprintf(`{"meshAdapters":[{"adapterLocation":%q}]}`, location)))

	var queried []string
	httpmock.RegisterResponder(http.MethodGet, "http://localhost:9081/api/system/adapters",
		func(req *http.Request) (*http.Response, error) {
			queried = append(queried, req.URL.Query().Get("adapter"))
			return httpmock.NewStringResponse(http.StatusOK, `{}`), nil
		})

	hc := &HealthChecker{Options: &HealthCheckOptions{PrintLogs: true}, mctlCfg: mctlCfg}
	failure = prevFailure
	hc.runAdapterStatusChecks()
	assert.NoError(t, hc.runAdapterHealthChecks(""))
	assert.Equal(t, []string{location, location}, queried)
}

// TestRunAdapterHealthChecksWithoutAdapters verifies that checking all adapters
// when none is deployed is a passing case, not an error: an adapter is not a
// requirement for Meshery to be healthy.
func TestRunAdapterHealthChecksWithoutAdapters(t *testing.T) {
	setupContextTestEnv(t)
	t.Cleanup(BreakupFunc)
	origToken := utils.TokenFlag
	utils.TokenFlag = utils.GetToken(t)
	t.Cleanup(func() { utils.TokenFlag = origToken })
	logs := utils.SetupMeshkitLoggerTesting(t, false)

	httpmock.Activate()
	t.Cleanup(httpmock.DeactivateAndReset)
	httpmock.RegisterResponder(http.MethodGet, "http://localhost:9081/api/system/sync",
		httpmock.NewStringResponder(http.StatusOK, `{"meshAdapters":[]}`))

	hc := &HealthChecker{Options: &HealthCheckOptions{PrintLogs: true}, mctlCfg: mctlCfg}
	err := hc.runAdapterHealthChecks("")

	assert.NoError(t, err)
	assert.Contains(t, logs.String(), "No components configured in current context")
	assert.Zero(t, httpmock.GetCallCountInfo()["GET http://localhost:9081/api/system/adapters"])
}

// TestRunAdapterHealthChecksPrintLogsReturnsError verifies that an explicit
// adapter check still fails when logs are being printed: the failure is logged
// and counted for display. A nonzero exit for explicit adapter checks is owned by #25951.
func TestRunAdapterHealthChecksPrintLogsCountsFailures(t *testing.T) {
	setupContextTestEnv(t)
	t.Cleanup(BreakupFunc)
	origToken := utils.TokenFlag
	utils.TokenFlag = utils.GetToken(t)
	t.Cleanup(func() { utils.TokenFlag = origToken })
	prevFailure := failure
	t.Cleanup(func() { failure = prevFailure })

	const (
		syncURL       = "http://localhost:9081/api/system/sync"
		adapterURL    = "http://localhost:9081/api/system/adapters"
		oneAdapter    = `{"meshAdapters":[{"adapterLocation":"meshery-istio:10000"}]}`
		twoAdapters   = `{"meshAdapters":[{"adapterLocation":"meshery-istio:10000"},{"adapterLocation":"meshery-linkerd:10001"}]}`
		istioLocation = "meshery-istio:10000"
	)

	tests := []struct {
		name             string
		syncBody         string
		adapterName      string
		responder        httpmock.Responder
		wantLogs         []string
		wantFailureDelta int
	}{
		{
			name:             "adapter returns non-200",
			syncBody:         oneAdapter,
			adapterName:      istioLocation,
			responder:        httpmock.NewStringResponder(http.StatusServiceUnavailable, `{}`),
			wantLogs:         []string{"!! Meshery Adapter for meshery-istio:10000 returned status 503"},
			wantFailureDelta: 1,
		},
		{
			name:             "adapter connection fails",
			syncBody:         oneAdapter,
			adapterName:      istioLocation,
			responder:        httpmock.NewErrorResponder(fmt.Errorf("connection refused")),
			wantLogs:         []string{"!! failed to connect to Meshery Adapter for meshery-istio:10000"},
			wantFailureDelta: 1,
		},
		{
			name:        "all adapters are checked and failures are joined",
			syncBody:    twoAdapters,
			adapterName: "",
			responder: func(req *http.Request) (*http.Response, error) {
				if req.URL.Query().Get("adapter") == istioLocation {
					return httpmock.NewStringResponse(http.StatusServiceUnavailable, `{}`), nil
				}
				return httpmock.NewStringResponse(http.StatusOK, `{}`), nil
			},
			wantLogs: []string{
				"!! Meshery Adapter for meshery-istio:10000 returned status 503",
				"✓ meshery-linkerd:10001 adapter is running and reachable",
			},
			wantFailureDelta: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := utils.SetupMeshkitLoggerTesting(t, false)
			httpmock.Activate()
			t.Cleanup(httpmock.DeactivateAndReset)
			httpmock.RegisterResponder(http.MethodGet, syncURL, httpmock.NewStringResponder(http.StatusOK, tt.syncBody))
			httpmock.RegisterResponder(http.MethodGet, adapterURL, tt.responder)
			failure = prevFailure

			hc := &HealthChecker{Options: &HealthCheckOptions{PrintLogs: true}, mctlCfg: mctlCfg}
			assert.NoError(t, hc.runAdapterHealthChecks(tt.adapterName))
			for _, want := range tt.wantLogs {
				assert.Contains(t, logs.String(), want)
			}
			assert.Equal(t, prevFailure+tt.wantFailureDelta, failure)
		})
	}
}

// TestRunAdapterHealthChecksUnknownAdapter verifies that checking an adapter
// that is not configured fails instead of reporting that nothing is configured,
// and that a configured adapter is still checked.
func TestRunAdapterHealthChecksUnknownAdapter(t *testing.T) {
	setupContextTestEnv(t)
	t.Cleanup(BreakupFunc)
	origToken := utils.TokenFlag
	utils.TokenFlag = utils.GetToken(t)
	t.Cleanup(func() { utils.TokenFlag = origToken })

	httpmock.Activate()
	t.Cleanup(httpmock.DeactivateAndReset)
	httpmock.RegisterResponder(http.MethodGet, "http://localhost:9081/api/system/sync",
		httpmock.NewStringResponder(http.StatusOK, `{"meshAdapters":[{"adapterLocation":"meshery-istio:10000"}]}`))
	httpmock.RegisterResponder(http.MethodGet, "http://localhost:9081/api/system/adapters",
		httpmock.NewStringResponder(http.StatusOK, `{}`))
	const adapterCall = "GET http://localhost:9081/api/system/adapters"

	tests := []struct {
		name         string
		adapter      string
		expectError  bool
		adapterCalls int
	}{
		{name: "unknown adapter", adapter: "meshery-unknown", expectError: true, adapterCalls: 0},
		{name: "configured adapter by name", adapter: "meshery-istio", expectError: false, adapterCalls: 1},
		{name: "configured adapter by location", adapter: "meshery-istio:10000", expectError: false, adapterCalls: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			httpmock.ZeroCallCounters()
			hc := &HealthChecker{Options: &HealthCheckOptions{PrintLogs: false}, mctlCfg: mctlCfg}

			err := hc.runAdapterHealthChecks(tt.adapter)
			if tt.expectError {
				if assert.Error(t, err) {
					assert.Contains(t, err.Error(), tt.adapter)
					assert.Contains(t, err.Error(), "is not configured in the current context")
				}
			} else {
				assert.NoError(t, err)
			}
			assert.Equal(t, tt.adapterCalls, httpmock.GetCallCountInfo()[adapterCall])
		})
	}
}
