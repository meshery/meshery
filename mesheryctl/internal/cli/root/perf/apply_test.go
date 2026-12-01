package perf

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	perfprofile "github.com/meshery/schemas/models/v1beta3/performance_profile"
	"github.com/spf13/viper"
)

var (
	existingProfileID = "8f3daf25-e58e-4c59-8bf8-f474b76463ec"
	newProfileID      = "906f8876-33b5-4a97-906e-7a409d3b8ae9"
)

func TestApplyCmd(t *testing.T) {
	testContext := utils.NewTestHelper(t)

	// get current directory
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)
	testToken := filepath.Join(currDir, "fixtures", "auth.json")

	profileURL := testContext.BaseURL + "/api/performance/profiles"
	existingProfileRun := testContext.BaseURL + "/api/user/performance/profiles/" + existingProfileID + "/run"
	newProfileRun := testContext.BaseURL + "/api/user/performance/profiles/" + newProfileID + "/run"

	tests := []utils.MesheryMultiURLCommamdTest{
		{
			Name: "Run Test with Existing profile",
			Args: []string{"apply", "new"},
			URLs: []utils.MockURL{
				{Method: "GET", URL: profileURL, Response: "apply/1001.golden", ResponseCode: 200},
				{Method: "GET", URL: existingProfileRun, Response: "apply/1002.golden", ResponseCode: 200},
			},
			Token:            testToken,
			ExpectedResponse: "apply/1001.golden",
		},
		{
			Name: "Run Test with Existing profile with --url",
			Args: []string{"apply", "new", "--url", "https://www.google.com"},
			URLs: []utils.MockURL{
				{Method: "GET", URL: profileURL, Response: "apply/1001.golden", ResponseCode: 200},
				{Method: "GET", URL: existingProfileRun, Response: "apply/1002.golden", ResponseCode: 200},
			},
			Token:            testToken,
			ExpectedResponse: "apply/1001.golden",
		},
		{
			Name: "Run Test with new profile",
			Args: []string{"apply", "test", "--url", "https://www.google.com", "--yes"},
			URLs: []utils.MockURL{
				{Method: "GET", URL: profileURL, Response: "apply/1006.golden", ResponseCode: 200},
				{Method: "POST", URL: profileURL, Response: "apply/1004.golden", ResponseCode: 200},
				{Method: "GET", URL: newProfileRun, Response: "apply/1002.golden", ResponseCode: 200},
			},
			Token:            testToken,
			ExpectedResponse: "apply/1001.golden",
		},
		{
			Name: "Server rejects the test run",
			Args: []string{"apply", "new", "--url", "www.google.com"},
			URLs: []utils.MockURL{
				{Method: "GET", URL: profileURL, Response: "apply/1001.golden", ResponseCode: 200},
				{Method: "GET", URL: existingProfileRun, Response: "apply/1003.golden", ResponseCode: 400},
			},
			Token:         testToken,
			ExpectError:   true,
			ExpectedError: utils.ErrFailReqStatus(400, "invalid load test URL\n\n"),
		},
		{
			Name:          "Run Test without profile-name and id",
			Args:          []string{"apply"},
			Token:         testToken,
			ExpectError:   true,
			ExpectedError: ErrNoProfileName(),
		},
		{
			Name: "No profiles found with given name",
			Args: []string{"apply", "new", "--yes"},
			URLs: []utils.MockURL{
				{Method: "GET", URL: profileURL, Response: "apply/1006.golden", ResponseCode: 200},
			},
			Token:         testToken,
			ExpectError:   true,
			ExpectedError: ErrNoTestURL(),
		},
		{
			Name: "Run Test with new profile with Invalid URL",
			Args: []string{"apply", "test", "--url", "invalid-url", "--yes"},
			URLs: []utils.MockURL{
				{Method: "GET", URL: profileURL, Response: "apply/1006.golden", ResponseCode: 200},
			},
			Token:         testToken,
			ExpectError:   true,
			ExpectedError: ErrNotValidURL(),
		},
		{
			Name: "Run Test with Existing profile with Invalid URL",
			Args: []string{"apply", "new", "--url", "invalid-url"},
			URLs: []utils.MockURL{
				{Method: "GET", URL: profileURL, Response: "apply/1001.golden", ResponseCode: 200},
			},
			Token:         testToken,
			ExpectError:   true,
			ExpectedError: ErrNotValidURL(),
		},
	}

	utils.RunMesheryctlMultiURLTests(t, update, PerfCmd, tests, currDir, "perf", resetVariables)
}

func TestSplitTestDuration(t *testing.T) {
	tests := []struct {
		name     string
		duration string
		value    string
	}{
		{name: "empty duration defaults to 30s", duration: "", value: "30"},
		{name: "number without a unit means seconds", duration: "30", value: "30"},
		{name: "seconds", duration: "10s", value: "10"},
		{name: "surrounding spaces are trimmed", duration: " 5m ", value: "300"},
		{name: "hours", duration: "2h", value: "7200"},
		{name: "uppercase unit", duration: "5M", value: "300"},
		{name: "combined units", duration: "1h30m", value: "5400"},
		{name: "fractional value that is a whole number of seconds", duration: "1.5m", value: "90"},
		{name: "milliseconds that are a whole number of seconds", duration: "2000ms", value: "2"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			value, unit, err := splitTestDuration(tt.duration)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if value != tt.value || unit != "s" {
				t.Fatalf("expected %q to be sent as %ss, got value=%q unit=%q", tt.duration, tt.value, value, unit)
			}
		})
	}
}

func TestSplitTestDurationRejectsInvalidDuration(t *testing.T) {
	for _, duration := range []string{"500ms", "1500ms", "1.5", "0s", "0", "-5s", "abc", "s", "5x"} {
		t.Run(duration, func(t *testing.T) {
			if value, unit, err := splitTestDuration(duration); err == nil {
				t.Fatalf("expected %q to be rejected, got value=%q unit=%q", duration, value, unit)
			}
		})
	}
}

func resetVariables() {
	// reset the variables after each test
	profileName = ""
	testURL = ""
	testName = ""
	testMesh = "none"
	qps = "0"
	concurrentRequests = "1"
	testDuration = "30s"
	loadGenerator = "fortio"
	filePath = ""
	outputFormatFlag = ""
	viewSingleProfile = false
	viewSingleResult = false
	additionalOptions = ""
	certPath = ""
	pageSize = 25
	pageNumber = 1
}

func TestCreatePerformanceProfile_ServerErrors(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)
	origToken := utils.TokenFlag
	utils.TokenFlag = filepath.Join(currDir, "fixtures", "auth.json")
	defer func() { utils.TokenFlag = origToken }()

	mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
	if err != nil {
		t.Fatalf("failed to get mesheryctl config: %v", err)
	}

	profileURL := testContext.BaseURL + "/api/performance/profiles"

	tests := []struct {
		name          string
		statusCode    int
		responseBody  string
		expectedInErr string
	}{
		{
			name:          "server returns 500 internal server error",
			statusCode:    http.StatusInternalServerError,
			responseBody:  `{"error":"failed to save profile in database"}`,
			expectedInErr: "failed to save profile in database",
		},
		{
			name:          "server returns 400 with empty body uses status code",
			statusCode:    http.StatusBadRequest,
			responseBody:  "",
			expectedInErr: "400",
		},
		{
			name:          "server returns 401 unauthorized",
			statusCode:    http.StatusUnauthorized,
			responseBody:  `{"error":"unauthorized access"}`,
			expectedInErr: "unauthorized access",
		},
		{
			name:          "server returns 204 no content",
			statusCode:    http.StatusNoContent,
			responseBody:  "",
			expectedInErr: "204",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetVariables()
			profileName = "test-profile"
			testURL = "https://meshery.io"

			httpmock.RegisterResponder("POST", profileURL,
				httpmock.NewStringResponder(tt.statusCode, tt.responseBody))

			id, name, err := createPerformanceProfile(mctlCfg)
			if err == nil {
				t.Fatalf("expected error for status code %d, got nil", tt.statusCode)
			}
			if !strings.Contains(err.Error(), tt.expectedInErr) {
				t.Errorf("expected error to contain %q, got %q", tt.expectedInErr, err.Error())
			}
			if id != "" || name != "" {
				t.Errorf("expected empty profile ID and name on error, got id=%q, name=%q", id, name)
			}
		})
	}
}

func TestCreatePerformanceProfile_RejectsInvalidDuration(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
	if err != nil {
		t.Fatalf("failed to get mesheryctl config: %v", err)
	}

	profileURL := testContext.BaseURL + "/api/performance/profiles"
	httpmock.RegisterResponder("POST", profileURL, httpmock.NewStringResponder(http.StatusOK, `{}`))

	resetVariables()
	defer resetVariables()
	profileName = "test-profile"
	testURL = "https://meshery.io"
	testDuration = "500ms"

	if _, _, err := createPerformanceProfile(mctlCfg); err == nil {
		t.Fatal("expected an invalid duration to be rejected")
	}
	if calls := httpmock.GetCallCountInfo()["POST "+profileURL]; calls != 0 {
		t.Errorf("expected no profile to be created, got %d request(s)", calls)
	}
}

// TestProfileMetadataFromFlags verifies the metadata built from --options and
// --cert-path, and that invalid values are rejected.
func TestProfileMetadataFromFlags(t *testing.T) {
	dir := t.TempDir()
	optionsFile := filepath.Join(dir, "options.json")
	certFile := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(optionsFile, []byte(`{"MethodOverride":"POST"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(certFile, []byte("certificate data"), 0o600); err != nil {
		t.Fatal(err)
	}

	certificate := map[string]interface{}{"name": "ca.pem", "file": "certificate data"}

	tests := []struct {
		name     string
		options  string
		cert     string
		expected map[string]interface{}
		wantErr  bool
	}{
		{name: "no flags", expected: map[string]interface{}{}},
		{
			name:     "options as a json string",
			options:  `{"MethodOverride":"PUT"}`,
			expected: map[string]interface{}{"additional_options": `{"MethodOverride":"PUT"}`},
		},
		{
			name:     "options from a file",
			options:  optionsFile,
			expected: map[string]interface{}{"additional_options": `{"MethodOverride":"POST"}`},
		},
		{name: "options that are not json", options: "not-json", wantErr: true},
		{
			name:     "certificate stored under the keys the server reads",
			cert:     certFile,
			expected: map[string]interface{}{"ca_certificate": certificate},
		},
		{name: "certificate file that does not exist", cert: filepath.Join(dir, "missing.pem"), wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetVariables()
			defer resetVariables()
			additionalOptions = tt.options
			certPath = tt.cert

			metadata, err := profileMetadataFromFlags()
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected an error, got metadata %v", metadata)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !reflect.DeepEqual(metadata, tt.expected) {
				t.Errorf("expected metadata %v, got %v", tt.expected, metadata)
			}
		})
	}
}

// TestCreatePerformanceProfile_RejectsMissingCertificate verifies that no profile
// is created when the --cert-path file can't be read.
func TestCreatePerformanceProfile_RejectsMissingCertificate(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
	if err != nil {
		t.Fatalf("failed to get mesheryctl config: %v", err)
	}

	profileURL := testContext.BaseURL + "/api/performance/profiles"
	httpmock.RegisterResponder("POST", profileURL, httpmock.NewStringResponder(http.StatusOK, `{}`))

	resetVariables()
	defer resetVariables()
	profileName = "test-profile"
	testURL = "https://meshery.io"
	certPath = filepath.Join(t.TempDir(), "missing.pem")

	if _, _, err := createPerformanceProfile(mctlCfg); err == nil {
		t.Fatal("expected a missing certificate file to be rejected")
	}
	if calls := httpmock.GetCallCountInfo()["POST "+profileURL]; calls != 0 {
		t.Errorf("expected no profile to be created, got %d request(s)", calls)
	}
}

// existingProfileSchedule is the schedule stored on the mocked existing profile.
const existingProfileSchedule = "2c1f0a3e-5d4b-4c6e-9a7f-3b8d2e1f4a60"

// existingProfileRequests records the requests perf apply sends for an existing
// profile, and the profile it saved.
type existingProfileRequests struct {
	order []string
	saved perfprofile.PerformanceProfile
}

// mockExistingProfile serves an existing profile. As on the server, the profile
// list leaves out the schedule, which only the single-profile read returns.
func mockExistingProfile(t *testing.T, baseURL string, profileID string) *existingProfileRequests {
	t.Helper()

	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	origToken := utils.TokenFlag
	utils.TokenFlag = filepath.Join(filepath.Dir(filename), "fixtures", "auth.json")
	t.Cleanup(func() { utils.TokenFlag = origToken })

	fields := `"id":"` + profileID + `","name":"existing","qps":7,"duration":"30s",` +
		`"endpoints":["https://meshery.io"],"loadGenerators":["fortio"],` +
		`"metadata":{"additional_options":"{\"old\":true}","kept":"value"}`
	listedProfile := `{` + fields + `}`
	fullProfile := `{` + fields + `,"schedule":"` + existingProfileSchedule + `"}`

	requests := &existingProfileRequests{}
	profilesURL := baseURL + "/api/performance/profiles"
	httpmock.RegisterResponder("GET", profilesURL,
		httpmock.NewStringResponder(http.StatusOK, `{"profiles":[`+listedProfile+`],"totalCount":1}`))
	httpmock.RegisterResponder("GET", profilesURL+"/"+profileID, func(*http.Request) (*http.Response, error) {
		requests.order = append(requests.order, "fetch")
		return httpmock.NewStringResponse(http.StatusOK, fullProfile), nil
	})
	httpmock.RegisterResponder("POST", profilesURL, func(req *http.Request) (*http.Response, error) {
		requests.order = append(requests.order, "save")
		if err := json.NewDecoder(req.Body).Decode(&requests.saved); err != nil {
			return nil, err
		}
		return httpmock.NewStringResponse(http.StatusOK, fullProfile), nil
	})
	httpmock.RegisterResponder("GET", baseURL+"/api/user/performance/profiles/"+profileID+"/run",
		func(*http.Request) (*http.Response, error) {
			requests.order = append(requests.order, "run")
			return httpmock.NewStringResponse(http.StatusOK, `{}`), nil
		})

	return requests
}

// TestApplyUpdatesExistingProfileBeforeRun verifies that --options reaches an
// existing profile before the test starts, because the server reads it from the
// saved profile, and that the rest of the stored profile is kept.
func TestApplyUpdatesExistingProfileBeforeRun(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	const profileID = "906f8876-33b5-4a97-906e-7a409d3b8ae9"
	requests := mockExistingProfile(t, testContext.BaseURL, profileID)

	resetVariables()
	defer resetVariables()
	testURL = "https://meshery.io"
	additionalOptions = `{"MethodOverride":"POST"}`

	if err := applyCmd.RunE(applyCmd, []string{"existing"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !reflect.DeepEqual(requests.order, []string{"fetch", "save", "run"}) {
		t.Fatalf("expected the full profile to be fetched and saved before the run, got requests %v", requests.order)
	}
	saved := requests.saved
	if saved.ID.String() != profileID || saved.QPS != 7 {
		t.Errorf("expected the existing profile to be updated, got id=%s qps=%d", saved.ID, saved.QPS)
	}
	if saved.Schedule == nil || saved.Schedule.String() != existingProfileSchedule {
		t.Errorf("expected the stored schedule to be kept, got %v", saved.Schedule)
	}
	if got := saved.Metadata["additional_options"]; got != additionalOptions {
		t.Errorf("expected --options to replace the saved options, got %v", got)
	}
	if got := saved.Metadata["kept"]; got != "value" {
		t.Errorf("expected other metadata to be kept, got %v", got)
	}
}

// TestApplyDoesNotUpdateProfileWhenValidationFails verifies that a command that
// fails on its own inputs leaves the saved profile unchanged.
func TestApplyDoesNotUpdateProfileWhenValidationFails(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	requests := mockExistingProfile(t, testContext.BaseURL, "906f8876-33b5-4a97-906e-7a409d3b8ae9")

	resetVariables()
	defer resetVariables()
	testURL = "https://meshery.io"
	additionalOptions = `{"MethodOverride":"POST"}`
	testDuration = "500ms"

	if err := applyCmd.RunE(applyCmd, []string{"existing"}); err == nil {
		t.Fatal("expected an invalid duration to fail the command")
	}
	if len(requests.order) != 0 {
		t.Errorf("expected no profile update or run, got requests %v", requests.order)
	}
}

func TestCreatePerformanceProfile_NullResponseGuardsAgainstPanic(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)
	origToken := utils.TokenFlag
	utils.TokenFlag = filepath.Join(currDir, "fixtures", "auth.json")
	defer func() { utils.TokenFlag = origToken }()

	mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
	if err != nil {
		t.Fatalf("failed to get mesheryctl config: %v", err)
	}

	profileURL := testContext.BaseURL + "/api/performance/profiles"

	resetVariables()
	profileName = "test-profile-null"
	testURL = "https://meshery.io"

	httpmock.RegisterResponder("POST", profileURL,
		httpmock.NewStringResponder(http.StatusOK, "null"))

	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("createPerformanceProfile panicked on null response: %v", r)
		}
	}()

	id, name, err := createPerformanceProfile(mctlCfg)
	if err == nil {
		t.Fatal("expected error on null response, got nil")
	}
	if !strings.Contains(err.Error(), "empty performance profile") {
		t.Errorf("expected error to contain 'empty performance profile', got: %v", err)
	}
	if id != "" || name != "" {
		t.Errorf("expected empty profile ID and name, got id=%q, name=%q", id, name)
	}
}

func TestCreatePerformanceProfile_Success(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)
	origToken := utils.TokenFlag
	utils.TokenFlag = filepath.Join(currDir, "fixtures", "auth.json")
	defer func() { utils.TokenFlag = origToken }()

	mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
	if err != nil {
		t.Fatalf("failed to get mesheryctl config: %v", err)
	}

	profileURL := testContext.BaseURL + "/api/performance/profiles"

	successJSON := `{"id":"906f8876-33b5-4a97-906e-7a409d3b8ae9","name":"test-success-profile"}`

	tests := []struct {
		name       string
		statusCode int
	}{
		{name: "success with 200 OK", statusCode: http.StatusOK},
		{name: "success with 201 Created", statusCode: http.StatusCreated},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetVariables()
			profileName = "test-success-profile"
			testURL = "https://meshery.io"

			httpmock.RegisterResponder("POST", profileURL,
				httpmock.NewStringResponder(tt.statusCode, successJSON))

			id, name, err := createPerformanceProfile(mctlCfg)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if id != "906f8876-33b5-4a97-906e-7a409d3b8ae9" {
				t.Errorf("expected profile ID '906f8876-33b5-4a97-906e-7a409d3b8ae9', got %q", id)
			}
			if name != "test-success-profile" {
				t.Errorf("expected profile name 'test-success-profile', got %q", name)
			}
		})
	}
}

// TestApplyCreatesProfileWhenOnlyNonExactMatchReturned verifies that perf apply
// does not hijack an unrelated or substring-matched profile returned by the server
// (for example on Local provider where search is ignored) and instead creates the requested profile.
func TestApplyCreatesProfileWhenOnlyNonExactMatchReturned(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}

	origToken := utils.TokenFlag
	utils.TokenFlag = filepath.Join(filepath.Dir(filename), "fixtures", "auth.json")
	defer func() { utils.TokenFlag = origToken }()

	const (
		otherProfileID = "2ecc56ec-eb8e-434a-bec9-5fb876116309"
		newCreatedID   = "906f8876-33b5-4a97-906e-7a409d3b8ae9"
	)

	existingList := `{"page":0,"pageSize":25,"totalCount":1,"profiles":[{"id":"` + otherProfileID + `","name":"flexurl-test1"}]}`
	createdBody := `{"id":"` + newCreatedID + `","name":"flexurl-test2"}`

	createdRequestedName := ""
	ranNewProfile := false

	httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/api/performance/profiles",
		httpmock.NewStringResponder(http.StatusOK, existingList))
	httpmock.RegisterResponder(http.MethodPost, testContext.BaseURL+"/api/performance/profiles",
		func(req *http.Request) (*http.Response, error) {
			var payload map[string]interface{}
			if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
				return nil, err
			}
			if name, ok := payload["name"].(string); ok {
				createdRequestedName = name
			}
			return httpmock.NewStringResponse(http.StatusOK, createdBody), nil
		})
	httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/api/user/performance/profiles/"+otherProfileID+"/run",
		func(req *http.Request) (*http.Response, error) {
			t.Fatalf("unexpected run against non-exact profile %s", otherProfileID)
			return nil, nil
		})
	httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/api/user/performance/profiles/"+newCreatedID+"/run",
		func(req *http.Request) (*http.Response, error) {
			ranNewProfile = true
			return httpmock.NewStringResponse(http.StatusOK, `{}`), nil
		})

	resetVariables()
	defer resetVariables()
	origSilent := utils.SilentFlag
	utils.SilentFlag = true
	defer func() { utils.SilentFlag = origSilent }()

	testURL = "https://flexurl.app"
	qps = "10"
	concurrentRequests = "2"
	testDuration = "30s"

	if err := applyCmd.RunE(applyCmd, []string{"flexurl-test2"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if createdRequestedName != "flexurl-test2" {
		t.Errorf("expected created profile name 'flexurl-test2', got %q", createdRequestedName)
	}
	if !ranNewProfile {
		t.Error("expected load test to run against the newly created profile ID")
	}
}

// TestApplyNewProfileKeepsRawName pins that `perf apply <name>` searches for the
// profile with the name encoded as one intact query value, and that a profile it
// creates is saved under the name as typed rather than a pre-escaped form such
// as "my%20profile".
func TestApplyNewProfileKeepsRawName(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	testToken := filepath.Join(filepath.Dir(filename), "fixtures", "auth.json")

	for _, name := range []string{"my profile", "a&b#c%"} {
		t.Run(name, func(t *testing.T) {
			testContext := utils.InitTestEnvironment(t)
			defer utils.StopMockery(t)
			_ = utils.SetupMeshkitLoggerTesting(t, false)
			resetVariables()
			t.Cleanup(resetVariables)

			previousSilent := utils.SilentFlag
			t.Cleanup(func() { utils.SilentFlag = previousSilent })

			profileURL := testContext.BaseURL + "/api/performance/profiles"
			var searches []url.Values
			httpmock.RegisterResponder(http.MethodGet, profileURL,
				func(req *http.Request) (*http.Response, error) {
					searches = append(searches, req.URL.Query())
					return httpmock.NewStringResponse(http.StatusOK, `{}`), nil
				})
			var createdName string
			httpmock.RegisterResponder(http.MethodPost, profileURL,
				func(req *http.Request) (*http.Response, error) {
					var body map[string]interface{}
					if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
						t.Errorf("decode profile payload: %v", err)
					}
					createdName, _ = body["name"].(string)
					// Stop here: running the test is not under test.
					return httpmock.NewStringResponse(http.StatusInternalServerError, `{}`), nil
				})

			PerfCmd.SetArgs([]string{"apply", name, "--url", "https://meshery.io", "-y", "--token", testToken})
			_ = PerfCmd.Execute()

			if len(searches) != 1 {
				t.Fatalf("expected 1 profile search, got %d", len(searches))
			}
			if got := searches[0]["search"]; len(got) != 1 || got[0] != name {
				t.Errorf("search = %q, want [%q]", got, name)
			}
			if createdName != name {
				t.Errorf("created profile name = %q, want %q", createdName, name)
			}
		})
	}
}
