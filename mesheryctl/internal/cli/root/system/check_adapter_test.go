package system

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshkit/errors"
	"github.com/stretchr/testify/assert"
)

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

// runSystemCheckWithAdapters runs `mesheryctl system check <args>` against a
// mocked Meshery Server that reports the given adapters. pingStatus maps each
// adapter location to the HTTP status its ping returns.
func runSystemCheckWithAdapters(t *testing.T, pingStatus map[string]int, args ...string) (string, error) {
	t.Helper()
	setupContextTestEnv(t)
	t.Cleanup(BreakupFunc)
	restoreCheckCmdSilenceUsage(t)
	buf := setupSystemOutCmdTest(t)
	origToken := utils.TokenFlag
	utils.TokenFlag = utils.GetToken(t)
	t.Cleanup(func() { utils.TokenFlag = origToken })
	t.Cleanup(func() {
		failure = 0
		systemCheckFlags = cmdSystemCheckFlags{}
	})

	locations := make([]string, 0, len(pingStatus))
	for location := range pingStatus {
		locations = append(locations, location)
	}
	sort.Strings(locations)
	entries := make([]string, 0, len(locations))
	for _, location := range locations {
		entries = append(entries, fmt.Sprintf(`{"adapterLocation":%q}`, location))
	}
	syncBody := `{"meshAdapters":[` + strings.Join(entries, ",") + `]}`

	httpmock.Activate()
	t.Cleanup(httpmock.DeactivateAndReset)
	httpmock.RegisterResponder(http.MethodGet, "http://localhost:9081/api/system/sync",
		httpmock.NewStringResponder(http.StatusOK, syncBody))
	httpmock.RegisterResponder(http.MethodGet, "http://localhost:9081/api/system/adapters",
		func(req *http.Request) (*http.Response, error) {
			status, ok := pingStatus[req.URL.Query().Get("adapter")]
			if !ok {
				status = http.StatusOK
			}
			if status == 0 {
				return nil, fmt.Errorf("dial tcp: connect: connection refused")
			}
			return httpmock.NewStringResponse(status, `{}`), nil
		})

	SystemCmd.SetArgs(append([]string{"check"}, args...))
	err := SystemCmd.Execute()
	return buf.String(), err
}

func TestSystemCheckAdapterFlagsFailWhenAdapterUnreachable(t *testing.T) {
	const adapter = "meshery-istio:10000"
	tests := []struct {
		name string
		args []string
	}{
		{"--adapter", []string{"--adapter", "meshery-istio"}},
		{"--adapters", []string{"--adapters"}},
		{"--components", []string{"--components"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			output, err := runSystemCheckWithAdapters(t, map[string]int{adapter: http.StatusInternalServerError}, tt.args...)

			assert.Contains(t, output, "!! Meshery Adapter for "+adapter+" is running but not reachable")
			assert.Error(t, err)
			assert.Equal(t, ErrAdapterChecksFailedCode, errors.GetCode(err))
		})
	}
}

func TestSystemCheckAdapterFlagsPassWhenAdapterReachable(t *testing.T) {
	const adapter = "meshery-istio:10000"
	tests := []struct {
		name string
		args []string
	}{
		{"--adapter", []string{"--adapter", "meshery-istio"}},
		{"--adapters", []string{"--adapters"}},
		{"--components", []string{"--components"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			output, err := runSystemCheckWithAdapters(t, map[string]int{adapter: http.StatusOK}, tt.args...)

			assert.Contains(t, output, "✓ "+adapter+" adapter is running and reachable")
			assert.NoError(t, err)
		})
	}
}

func TestSystemCheckAdaptersReportsEveryAdapterBeforeFailing(t *testing.T) {
	output, err := runSystemCheckWithAdapters(t, map[string]int{
		"meshery-istio:10000":   http.StatusInternalServerError,
		"meshery-linkerd:10001": http.StatusOK,
		"meshery-consul:10002":  http.StatusInternalServerError,
	}, "--adapters")

	assert.Contains(t, output, "!! Meshery Adapter for meshery-istio:10000 is running but not reachable")
	assert.Contains(t, output, "✓ meshery-linkerd:10001 adapter is running and reachable")
	assert.Contains(t, output, "!! Meshery Adapter for meshery-consul:10002 is running but not reachable")
	assert.Error(t, err)
	assert.Equal(t, ErrAdapterChecksFailedCode, errors.GetCode(err))
	assert.Contains(t, err.Error(), "Failed checks: 2.")
}

func TestSystemCheckAdaptersWithOperatorReportsOperatorErrorFirst(t *testing.T) {
	output, err := runSystemCheckWithAdapters(t,
		map[string]int{"meshery-istio:10000": http.StatusInternalServerError},
		"--adapters", "--operator")

	// The adapter failure is still reported before the operator check runs...
	assert.Contains(t, output, "!! Meshery Adapter for meshery-istio:10000 is running but not reachable")
	// ...and the operator error is the one returned.
	assert.Error(t, err)
	assert.Equal(t, ErrOperatorUnsupportedPlatformCode, errors.GetCode(err))
}

func TestSystemCheckAdapterFlagsFailWhenAdapterConnectionFails(t *testing.T) {
	const adapter = "meshery-istio:10000"
	tests := []struct {
		name string
		args []string
	}{
		{"--adapter", []string{"--adapter", "meshery-istio"}},
		{"--adapters", []string{"--adapters"}},
		{"--components", []string{"--components"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			output, err := runSystemCheckWithAdapters(t, map[string]int{adapter: 0}, tt.args...)

			assert.Contains(t, output, "!! failed to connect to Meshery Adapter for "+adapter)
			assert.Error(t, err)
			assert.Equal(t, ErrAdapterChecksFailedCode, errors.GetCode(err))
		})
	}
}
