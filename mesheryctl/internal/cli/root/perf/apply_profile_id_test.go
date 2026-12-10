package perf

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	perfprofile "github.com/meshery/schemas/models/v1beta3/performance_profile"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupApplyProfileIDTest(t *testing.T) *utils.TestHelper {
	t.Helper()

	testContext := utils.InitTestEnvironment(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	_, filename, _, ok := runtime.Caller(0)
	require.True(t, ok, "unable to resolve test file path")

	origToken := utils.TokenFlag
	origSilent := utils.SilentFlag
	origIsTerminal := utils.IsInteractiveTerminal
	origSelectPrompt := selectProfilePrompt
	utils.ResetCommandFlags(PerfCmd, t)
	resetVariables()
	utils.TokenFlag = filepath.Join(filepath.Dir(filename), "fixtures", "auth.json")
	testMesh = ""
	qps = ""
	concurrentRequests = ""
	testDuration = ""
	loadGenerator = ""

	t.Cleanup(func() {
		utils.StopMockery(t)
		utils.ResetCommandFlags(PerfCmd, t)
		resetVariables()
		utils.TokenFlag = origToken
		utils.SilentFlag = origSilent
		utils.IsInteractiveTerminal = origIsTerminal
		selectProfilePrompt = origSelectPrompt
	})

	return testContext
}

func TestApplyWithProfileIDRunsTargetProfileDirectly(t *testing.T) {
	testContext := setupApplyProfileIDTest(t)

	const (
		targetID    = "6d5ffc6b-6f86-4af9-9071-83137283afb3"
		headers     = `{"Authorization":"Bearer token"}`
		cookies     = `{"session":"xyz"}`
		contentType = "application/json"
		requestBody = `{"probe":true}`
	)

	profileJSON, err := json.Marshal(map[string]any{
		"id":                targetID,
		"name":              "nightly-load",
		"qps":               42,
		"concurrentRequest": 4,
		"duration":          "45s",
		"serviceMesh":       "istio",
		"endpoints":         []string{"https://meshery.io/api"},
		"loadGenerators":    []string{"fortio"},
		"requestHeaders":    headers,
		"requestCookies":    cookies,
		"contentType":       contentType,
		"requestBody":       requestBody,
	})
	require.NoError(t, err)

	httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/api/performance/profiles",
		func(*http.Request) (*http.Response, error) {
			t.Fatal("unexpected profile list request when --profile-id is specified")
			return nil, nil
		})
	httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/api/performance/profiles/"+targetID,
		httpmock.NewStringResponder(http.StatusOK, string(profileJSON)))

	var runQuery url.Values
	httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/api/user/performance/profiles/"+targetID+"/run",
		func(req *http.Request) (*http.Response, error) {
			runQuery = req.URL.Query()
			return httpmock.NewStringResponse(http.StatusOK, "data: {\"status\":\"success\"}\n\n"), nil
		})

	utils.IsInteractiveTerminal = func() bool { return false }
	PerfCmd.SetArgs([]string{"apply", "--profile-id", targetID, "--yes"})
	require.NoError(t, PerfCmd.Execute())

	require.NotNil(t, runQuery, "expected load test run request for target profile ID")
	assert.Equal(t, "https://meshery.io/api", runQuery.Get("url"))
	assert.Equal(t, "42", runQuery.Get("qps"))
	assert.Equal(t, "4", runQuery.Get("c"))
	assert.Equal(t, "45", runQuery.Get("t"))
	assert.Equal(t, "s", runQuery.Get("dur"))
	assert.Equal(t, "istio", runQuery.Get("mesh"))
	assert.Equal(t, "fortio", runQuery.Get("loadGenerator"))
	assert.Equal(t, requestBody, runQuery.Get("reqBody"))
	assert.Equal(t, headers, runQuery.Get("headers"))
	assert.Equal(t, cookies, runQuery.Get("cookies"))
	assert.Equal(t, contentType, runQuery.Get("contentType"))
}

func TestApplyWithProfileIDAndSMPFile(t *testing.T) {
	testContext := setupApplyProfileIDTest(t)

	const targetID = "bdabe78e-0e5a-4422-b41e-3f102bc8d56e"
	smpFile := filepath.Join(t.TempDir(), "smp.yaml")
	smpContent := "test:\n  name: smp-run\n  duration: 20s\n  clients:\n    - rps: 15\n      connections: 3\n      loadGenerator: fortio\n      endpointUrls: [https://example.org/health]\nmesh: linkerd\n"
	require.NoError(t, os.WriteFile(smpFile, []byte(smpContent), 0o600))

	profileJSON, err := json.Marshal(map[string]any{
		"id":             targetID,
		"name":           "nightly-load",
		"qps":            99,
		"duration":       "60s",
		"endpoints":      []string{"https://ignored.example.com"},
		"loadGenerators": []string{"wrk2"},
		"requestHeaders": `{"X-Test":"1"}`,
		"contentType":    "text/plain",
	})
	require.NoError(t, err)

	httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/api/performance/profiles/"+targetID,
		httpmock.NewStringResponder(http.StatusOK, string(profileJSON)))

	var runQuery url.Values
	httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/api/user/performance/profiles/"+targetID+"/run",
		func(req *http.Request) (*http.Response, error) {
			runQuery = req.URL.Query()
			return httpmock.NewStringResponse(http.StatusOK, "data: {\"status\":\"success\"}\n\n"), nil
		})

	PerfCmd.SetArgs([]string{"apply", "--profile-id", targetID, "-f", smpFile})
	require.NoError(t, PerfCmd.Execute())

	require.NotNil(t, runQuery)
	assert.Equal(t, "nightly-load", profileName)
	assert.Equal(t, "https://example.org/health", runQuery.Get("url"))
	assert.Equal(t, "15", runQuery.Get("qps"))
	assert.Equal(t, "3", runQuery.Get("c"))
	assert.Equal(t, "20", runQuery.Get("t"))
	assert.Equal(t, "linkerd", runQuery.Get("mesh"))
	assert.Equal(t, `{"X-Test":"1"}`, runQuery.Get("headers"))
	assert.Equal(t, "text/plain", runQuery.Get("contentType"))
}

func TestApplyWithProfileIDValidationAndNotFound(t *testing.T) {
	t.Run("rejects invalid or blank profile-id before HTTP calls", func(t *testing.T) {
		for _, badID := range []string{"", "   ", "not-a-uuid"} {
			t.Run("value="+badID, func(t *testing.T) {
				testContext := setupApplyProfileIDTest(t)

				httpmock.RegisterNoResponder(func(req *http.Request) (*http.Response, error) {
					t.Fatalf("unexpected HTTP request %s %s", req.Method, req.URL.String())
					return nil, nil
				})
				_ = testContext

				PerfCmd.SetArgs([]string{"apply", "--profile-id", badID})
				err := PerfCmd.Execute()
				require.Error(t, err)
				assert.Equal(t, utils.ErrInvalidUUIDCode, meshkiterrors.GetCode(err))
			})
		}
	})

	t.Run("rejects combining profile-id with positional profile-name", func(t *testing.T) {
		_ = setupApplyProfileIDTest(t)

		httpmock.RegisterNoResponder(func(req *http.Request) (*http.Response, error) {
			t.Fatalf("unexpected HTTP request %s %s", req.Method, req.URL.String())
			return nil, nil
		})

		PerfCmd.SetArgs([]string{"apply", "nightly-load", "--profile-id", "6d5ffc6b-6f86-4af9-9071-83137283afb3"})
		err := PerfCmd.Execute()
		require.Error(t, err)
		assert.Equal(t, utils.ErrFlagsInvalidCode, meshkiterrors.GetCode(err))
	})

	t.Run("returns ErrNoProfileFound on 404 without creating a profile", func(t *testing.T) {
		testContext := setupApplyProfileIDTest(t)
		const missingID = "6d5ffc6b-6f86-4af9-9071-83137283afb3"

		httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/api/performance/profiles/"+missingID,
			httpmock.NewStringResponder(http.StatusNotFound, `{"error":"not found"}`))
		httpmock.RegisterResponder(http.MethodPost, testContext.BaseURL+"/api/performance/profiles",
			func(*http.Request) (*http.Response, error) {
				t.Fatal("unexpected profile creation when --profile-id does not exist")
				return nil, nil
			})

		PerfCmd.SetArgs([]string{"apply", "--profile-id", missingID, "--url", "https://meshery.io", "--yes"})
		err := PerfCmd.Execute()
		require.Error(t, err)
		assert.Equal(t, ErrNoProfileFoundCode, meshkiterrors.GetCode(err))
	})
}

func TestApplyAmbiguousProfileNameFailsWithoutPrompting(t *testing.T) {
	const (
		idOne = "6d5ffc6b-6f86-4af9-9071-83137283afb3"
		idTwo = "bdabe78e-0e5a-4422-b41e-3f102bc8d56e"
	)

	duplicatePage, err := json.Marshal(map[string]any{
		"totalCount": 2,
		"profiles": []map[string]any{
			{
				"id":             idOne,
				"name":           "nightly-load",
				"endpoints":      []string{"https://meshery.io"},
				"loadGenerators": []string{"fortio"},
			},
			{
				"id":             idTwo,
				"name":           "nightly-load",
				"endpoints":      []string{"https://meshery.io"},
				"loadGenerators": []string{"fortio"},
			},
		},
	})
	require.NoError(t, err)

	tests := []struct {
		name        string
		interactive bool
		args        []string
	}{
		{
			name:        "fails with --yes even when terminal is interactive",
			interactive: true,
			args:        []string{"apply", "nightly-load", "--yes"},
		},
		{
			name:        "fails without a terminal even when --yes is not set",
			interactive: false,
			args:        []string{"apply", "nightly-load"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testContext := setupApplyProfileIDTest(t)
			utils.IsInteractiveTerminal = func() bool { return tt.interactive }

			httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/api/performance/profiles",
				httpmock.NewStringResponder(http.StatusOK, string(duplicatePage)))
			httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/api/user/performance/profiles/"+idOne+"/run",
				func(*http.Request) (*http.Response, error) {
					t.Fatal("unexpected run against first ambiguous profile")
					return nil, nil
				})
			httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/api/user/performance/profiles/"+idTwo+"/run",
				func(*http.Request) (*http.Response, error) {
					t.Fatal("unexpected run against second ambiguous profile")
					return nil, nil
				})

			PerfCmd.SetArgs(tt.args)
			err := PerfCmd.Execute()
			require.Error(t, err)
			assert.Equal(t, ErrAmbiguousProfileCode, meshkiterrors.GetCode(err))
			assert.Contains(t, err.Error(), idOne)
			assert.Contains(t, err.Error(), idTwo)
			assert.Contains(t, err.Error(), "--profile-id")
		})
	}
}

func TestApplyAmbiguousProfileNameInteractiveSelectsChosenProfile(t *testing.T) {
	testContext := setupApplyProfileIDTest(t)

	const (
		idOne = "6d5ffc6b-6f86-4af9-9071-83137283afb3"
		idTwo = "bdabe78e-0e5a-4422-b41e-3f102bc8d56e"
	)

	duplicatePage, err := json.Marshal(map[string]any{
		"totalCount": 2,
		"profiles": []map[string]any{
			{
				"id":                idOne,
				"name":              "nightly-load",
				"qps":               10,
				"concurrentRequest": 1,
				"duration":          "15s",
				"endpoints":         []string{"https://first.example.com"},
				"loadGenerators":    []string{"fortio"},
			},
			{
				"id":                idTwo,
				"name":              "nightly-load",
				"qps":               25,
				"concurrentRequest": 2,
				"duration":          "30s",
				"endpoints":         []string{"https://second.example.com"},
				"loadGenerators":    []string{"fortio"},
			},
		},
	})
	require.NoError(t, err)

	utils.IsInteractiveTerminal = func() bool { return true }
	promptCalled := false
	selectProfilePrompt = func(key, label string, data [][]string) (int, error) {
		promptCalled = true
		assert.Equal(t, "profile", key)
		assert.Len(t, data, 2)
		return 1, nil
	}

	httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/api/performance/profiles",
		httpmock.NewStringResponder(http.StatusOK, string(duplicatePage)))
	httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/api/user/performance/profiles/"+idOne+"/run",
		func(*http.Request) (*http.Response, error) {
			t.Fatal("unexpected run against unselected profile")
			return nil, nil
		})

	var runQuery url.Values
	httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/api/user/performance/profiles/"+idTwo+"/run",
		func(req *http.Request) (*http.Response, error) {
			runQuery = req.URL.Query()
			return httpmock.NewStringResponse(http.StatusOK, "data: {\"status\":\"success\"}\n\n"), nil
		})

	PerfCmd.SetArgs([]string{"apply", "nightly-load"})
	require.NoError(t, PerfCmd.Execute())

	assert.True(t, promptCalled, "expected interactive prompt to be invoked")
	require.NotNil(t, runQuery, "expected load test run against selected second profile")
	assert.Equal(t, "https://second.example.com", runQuery.Get("url"))
	assert.Equal(t, "25", runQuery.Get("qps"))
	assert.Equal(t, "2", runQuery.Get("c"))
}

func TestSelectExistingProfileGuards(t *testing.T) {
	t.Run("returns ErrNoProfileFound for empty slice", func(t *testing.T) {
		_ = setupApplyProfileIDTest(t)

		selected, err := selectExistingProfile("nightly-load", nil)
		require.Error(t, err)
		assert.Nil(t, selected)
		assert.Equal(t, ErrNoProfileFoundCode, meshkiterrors.GetCode(err))
	})

	t.Run("returns ErrNoProfileFound for out-of-range prompt index", func(t *testing.T) {
		for _, badIdx := range []int{-1, 2} {
			_ = setupApplyProfileIDTest(t)
			utils.IsInteractiveTerminal = func() bool { return true }
			selectProfilePrompt = func(string, string, [][]string) (int, error) {
				return badIdx, nil
			}

			profiles := []perfprofile.PerformanceProfile{
				{Name: "nightly-load"},
				{Name: "nightly-load"},
			}
			selected, err := selectExistingProfile("nightly-load", profiles)
			require.Error(t, err)
			assert.Nil(t, selected)
			assert.Equal(t, ErrNoProfileFoundCode, meshkiterrors.GetCode(err))
		}
	})
}
