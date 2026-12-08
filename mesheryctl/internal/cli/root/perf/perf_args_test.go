package perf

import (
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestPerfSubcommandsArgs verifies that perf apply and perf result enforce a single
// non-blank profile-name argument upfront in Cobra Args and set cmdUsed for error links.
func TestPerfSubcommandsArgs(t *testing.T) {
	prevCmdUsed := cmdUsed
	t.Cleanup(func() {
		cmdUsed = prevCmdUsed
	})

	cmds := []struct {
		name      string
		cmd       *cobra.Command
		refSuffix string
	}{
		{name: "apply", cmd: applyCmd, refSuffix: "/perf/apply"},
		{name: "result", cmd: resultCmd, refSuffix: "/perf/result"},
	}

	tests := []struct {
		name          string
		args          []string
		expectedErrFn func() error
	}{
		{
			name: "valid single profile name",
			args: []string{"my-profile"},
		},
		{
			name: "valid quoted multi-word profile name",
			args: []string{"saturday profile"},
		},
		{
			name:          "missing profile name",
			args:          []string{},
			expectedErrFn: ErrNoProfileName,
		},
		{
			name:          "empty profile name",
			args:          []string{""},
			expectedErrFn: ErrNoProfileName,
		},
		{
			name:          "whitespace-only profile name",
			args:          []string{"   "},
			expectedErrFn: ErrNoProfileName,
		},
		{
			name:          "tab and newline whitespace profile name",
			args:          []string{"\t \n"},
			expectedErrFn: ErrNoProfileName,
		},
		{
			name:          "extra positional argument",
			args:          []string{"profile1", "profile2"},
			expectedErrFn: ErrorArgumentOverflow,
		},
		{
			name:          "unquoted multi-word profile name",
			args:          []string{"saturday", "profile"},
			expectedErrFn: ErrorArgumentOverflow,
		},
		{
			name:          "whitespace first arg with trailing arg",
			args:          []string{"   ", "extra"},
			expectedErrFn: ErrorArgumentOverflow,
		},
	}

	for _, c := range cmds {
		for _, tt := range tests {
			t.Run(c.name+" "+tt.name, func(t *testing.T) {
				cmdUsed = ""
				err := c.cmd.Args(c.cmd, tt.args)
				if tt.expectedErrFn == nil {
					assert.NoError(t, err)
					return
				}

				require.Error(t, err)
				// Call expectedErrFn after c.cmd.Args so it uses the updated cmdUsed value.
				utils.AssertMeshkitErrorsEqual(t, err, tt.expectedErrFn())
				assert.Contains(t, err.Error(), c.refSuffix)
			})
		}
	}
}

// TestPerfArgsLifecyclePrecedence confirms Args runs before PreRunE flag checks and RunE file reads.
func TestPerfArgsLifecyclePrecedence(t *testing.T) {
	utils.SetupContextEnv(t)

	prevCmdUsed := cmdUsed
	prevFilePath := filePath
	prevPageNumber := pageNumber
	t.Cleanup(func() {
		cmdUsed = prevCmdUsed
		filePath = prevFilePath
		pageNumber = prevPageNumber
		PerfCmd.SetArgs(nil)
		PerfCmd.SetOut(nil)
		PerfCmd.SetErr(nil)
	})

	PerfCmd.SetOut(io.Discard)
	PerfCmd.SetErr(io.Discard)

	tests := []struct {
		name        string
		cliArgs     []string
		expectedCmd string
		expectedErr func() error
	}{
		{
			name:        "apply missing profile skips SMP file read",
			cliArgs:     []string{"apply", "-f", "/nonexistent/smp-config.yaml"},
			expectedCmd: "apply",
			expectedErr: ErrNoProfileName,
		},
		{
			name:        "apply whitespace profile skips SMP file read",
			cliArgs:     []string{"apply", "   ", "-f", "/nonexistent/smp-config.yaml"},
			expectedCmd: "apply",
			expectedErr: ErrNoProfileName,
		},
		{
			name:        "apply extra args skips SMP file read",
			cliArgs:     []string{"apply", "prof1", "prof2", "-f", "/nonexistent/smp-config.yaml"},
			expectedCmd: "apply",
			expectedErr: ErrorArgumentOverflow,
		},
		{
			name:        "result missing profile runs before PreRunE page check",
			cliArgs:     []string{"result", "--page", "0"},
			expectedCmd: "result",
			expectedErr: ErrNoProfileName,
		},
		{
			name:        "result whitespace profile runs before PreRunE page check",
			cliArgs:     []string{"result", "   ", "--page", "0"},
			expectedCmd: "result",
			expectedErr: ErrNoProfileName,
		},
		{
			name:        "result unquoted multi-word runs before PreRunE page check",
			cliArgs:     []string{"result", "my", "profile", "--page", "0"},
			expectedCmd: "result",
			expectedErr: ErrorArgumentOverflow,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			filePath = ""
			pageNumber = 1
			cmdUsed = ""
			PerfCmd.SetArgs(tt.cliArgs)

			err := PerfCmd.Execute()
			require.Error(t, err)

			cmdUsed = tt.expectedCmd
			utils.AssertMeshkitErrorsEqual(t, err, tt.expectedErr())
		})
	}
}

func TestCreatePerformanceProfile_RejectsWhitespaceName(t *testing.T) {
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	prevProfileName := profileName
	prevCmdUsed := cmdUsed
	t.Cleanup(func() {
		profileName = prevProfileName
		cmdUsed = prevCmdUsed
	})

	cmdUsed = "apply"
	profileName = "   "

	_, _, err := createPerformanceProfile(nil)
	require.Error(t, err)
	utils.AssertMeshkitErrorsEqual(t, err, ErrNoProfileName())
}

// TestPerfPaddedProfileName_TrimsConsistently confirms that surrounding whitespace on a valid
// profile name is trimmed identically for profile lookup and profile creation.
func TestPerfPaddedProfileName_TrimsConsistently(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	require.True(t, ok, "unable to resolve test file path")
	authFile := filepath.Join(filepath.Dir(filename), "fixtures", "auth.json")

	t.Run("apply trims padded name for existing profile lookup", func(t *testing.T) {
		testContext := utils.InitTestEnvironment(t)
		defer utils.StopMockery(t)
		_ = utils.SetupMeshkitLoggerTesting(t, false)

		origToken := utils.TokenFlag
		utils.TokenFlag = authFile
		t.Cleanup(func() { utils.TokenFlag = origToken })

		resetVariables()
		t.Cleanup(resetVariables)

		const existingID = "2ecc56ec-eb8e-434a-bec9-5fb876116309"
		var seenSearch string
		ranExisting := false

		httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/api/performance/profiles",
			func(req *http.Request) (*http.Response, error) {
				seenSearch = req.URL.Query().Get("search")
				body := `{"page":0,"pageSize":25,"totalCount":1,"profiles":[{"id":"` + existingID + `","name":"my-profile","endpoints":["https://example.com"],"qps":10,"concurrent_request":2,"duration":"30s","load_generators":["fortio"]}]}`
				return httpmock.NewStringResponse(http.StatusOK, body), nil
			})
		httpmock.RegisterResponder(http.MethodPost, testContext.BaseURL+"/api/performance/profiles",
			func(req *http.Request) (*http.Response, error) {
				t.Fatalf("unexpected profile creation when trimmed lookup matches existing profile")
				return nil, nil
			})
		httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/api/user/performance/profiles/"+existingID+"/run",
			func(req *http.Request) (*http.Response, error) {
				ranExisting = true
				return httpmock.NewStringResponse(http.StatusOK, `{}`), nil
			})

		err := applyCmd.RunE(applyCmd, []string{"  my-profile  "})
		require.NoError(t, err)
		assert.Equal(t, "my-profile", seenSearch)
		assert.True(t, ranExisting, "expected run against trimmed existing profile")
	})

	t.Run("apply trims padded name consistently across lookup and creation", func(t *testing.T) {
		testContext := utils.InitTestEnvironment(t)
		defer utils.StopMockery(t)
		_ = utils.SetupMeshkitLoggerTesting(t, false)

		origToken := utils.TokenFlag
		utils.TokenFlag = authFile
		t.Cleanup(func() { utils.TokenFlag = origToken })

		origSilent := utils.SilentFlag
		utils.SilentFlag = true
		t.Cleanup(func() { utils.SilentFlag = origSilent })

		resetVariables()
		t.Cleanup(resetVariables)

		testURL = "https://example.com"
		qps = "10"
		concurrentRequests = "2"
		testDuration = "30s"

		const createdID = "906f8876-33b5-4a97-906e-7a409d3b8ae9"
		var seenSearch string
		var createdName string
		ranCreated := false

		httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/api/performance/profiles",
			func(req *http.Request) (*http.Response, error) {
				seenSearch = req.URL.Query().Get("search")
				return httpmock.NewStringResponse(http.StatusOK, `{"page":0,"pageSize":25,"totalCount":0,"profiles":[]}`), nil
			})
		httpmock.RegisterResponder(http.MethodPost, testContext.BaseURL+"/api/performance/profiles",
			func(req *http.Request) (*http.Response, error) {
				var payload map[string]interface{}
				if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
					return nil, err
				}
				if name, ok := payload["name"].(string); ok {
					createdName = name
				}
				return httpmock.NewStringResponse(http.StatusOK, `{"id":"`+createdID+`","name":"my-profile"}`), nil
			})
		httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/api/user/performance/profiles/"+createdID+"/run",
			func(req *http.Request) (*http.Response, error) {
				ranCreated = true
				return httpmock.NewStringResponse(http.StatusOK, `{}`), nil
			})

		err := applyCmd.RunE(applyCmd, []string{"  my-profile  "})
		require.NoError(t, err)
		assert.Equal(t, "my-profile", seenSearch)
		assert.Equal(t, "my-profile", createdName)
		assert.True(t, ranCreated, "expected load test run against created profile")
	})

	t.Run("result trims padded name for profile lookup", func(t *testing.T) {
		testContext := utils.InitTestEnvironment(t)
		defer utils.StopMockery(t)
		_ = utils.SetupMeshkitLoggerTesting(t, false)

		origToken := utils.TokenFlag
		utils.TokenFlag = authFile
		t.Cleanup(func() { utils.TokenFlag = origToken })

		prevCmdUsed := cmdUsed
		prevPageNumber := pageNumber
		prevPageSize := pageSize
		prevOutput := outputFormatFlag
		t.Cleanup(func() {
			cmdUsed = prevCmdUsed
			pageNumber = prevPageNumber
			pageSize = prevPageSize
			outputFormatFlag = prevOutput
		})
		pageNumber = 1
		pageSize = 25
		outputFormatFlag = ""

		const profileID = "a2a555cf-ae16-479c-b5d2-a35656ba741e"
		var seenSearch string
		fetchedResults := false

		httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/api/performance/profiles",
			func(req *http.Request) (*http.Response, error) {
				seenSearch = req.URL.Query().Get("search")
				body := `{"page":0,"pageSize":25,"totalCount":1,"profiles":[{"id":"` + profileID + `","name":"my-profile"}]}`
				return httpmock.NewStringResponse(http.StatusOK, body), nil
			})
		httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/api/user/performance/profiles/"+profileID+"/results",
			func(req *http.Request) (*http.Response, error) {
				fetchedResults = true
				return httpmock.NewStringResponse(http.StatusOK, `{"page":0,"pageSize":25,"total_count":0,"results":[]}`), nil
			})

		err := resultCmd.RunE(resultCmd, []string{"  my-profile  "})
		require.NoError(t, err)
		assert.Equal(t, "my-profile", seenSearch)
		assert.True(t, fetchedResults, "expected results lookup for trimmed profile")
	})
}
