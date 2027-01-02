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
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const requestFlagsProfileID = "906f8876-33b5-4a97-906e-7a409d3b8ae9"

// requestFlagCalls records what perf apply sent to the server.
type requestFlagCalls struct {
	saved map[string]any
	run   url.Values
}

// mockRequestFlagServer serves the given profile page and records the requests
// that save a profile and run a test.
func mockRequestFlagServer(t *testing.T, baseURL, profilePage string) *requestFlagCalls {
	t.Helper()

	_, filename, _, ok := runtime.Caller(0)
	require.True(t, ok, "not able to get current working directory")
	origToken := utils.TokenFlag
	utils.TokenFlag = filepath.Join(filepath.Dir(filename), "fixtures", "auth.json")
	t.Cleanup(func() { utils.TokenFlag = origToken })

	calls := &requestFlagCalls{}
	profilesURL := baseURL + "/api/performance/profiles"
	httpmock.RegisterResponder(http.MethodGet, profilesURL, httpmock.NewStringResponder(http.StatusOK, profilePage))
	httpmock.RegisterResponder(http.MethodPost, profilesURL, func(req *http.Request) (*http.Response, error) {
		if err := json.NewDecoder(req.Body).Decode(&calls.saved); err != nil {
			return nil, err
		}
		return httpmock.NewStringResponse(http.StatusOK, `{"id":"`+requestFlagsProfileID+`","name":"new-profile"}`), nil
	})
	httpmock.RegisterResponder(http.MethodGet, baseURL+"/api/user/performance/profiles/"+requestFlagsProfileID+"/run",
		func(req *http.Request) (*http.Response, error) {
			calls.run = req.URL.Query()
			return httpmock.NewStringResponse(http.StatusOK, "data: {\"status\":\"success\"}\n\n"), nil
		})

	return calls
}

// setRequestFlags sets the flags through cobra, so the test also covers how they
// are registered and parsed.
func setRequestFlags(t *testing.T) {
	t.Helper()

	require.NoError(t, applyCmd.Flags().Set("header", "Authorization: Bearer a:b"))
	require.NoError(t, applyCmd.Flags().Set("header", "X-Trace: 1"))
	require.NoError(t, applyCmd.Flags().Set("cookie", "session=abc=def"))
	require.NoError(t, applyCmd.Flags().Set("content-type", "application/json"))
}

// TestApplyRequestFlagsReplaceSavedProfileValues verifies that the flags win over
// the saved profile for this run and, like --body, leave the profile unchanged.
func TestApplyRequestFlagsReplaceSavedProfileValues(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	profilePage := `{"profiles":[{"id":"` + requestFlagsProfileID + `","name":"existing","qps":7,"duration":"30s",` +
		`"endpoints":["https://meshery.io"],"loadGenerators":["fortio"],` +
		`"requestHeaders":"{\"X-Saved\":\"1\"}","requestCookies":"{\"saved\":\"1\"}","contentType":"text/plain"}],"totalCount":1}`
	calls := mockRequestFlagServer(t, testContext.BaseURL, profilePage)

	resetVariables()
	defer resetVariables()
	setRequestFlags(t)

	require.NoError(t, applyCmd.RunE(applyCmd, []string{"existing"}))

	require.NotNil(t, calls.run, "the run request was never sent")
	assert.JSONEq(t, `{"Authorization":"Bearer a:b","X-Trace":"1"}`, calls.run.Get("headers"))
	assert.JSONEq(t, `{"session":"abc=def"}`, calls.run.Get("cookies"))
	assert.Equal(t, "application/json", calls.run.Get("contentType"))
	assert.Nil(t, calls.saved, "the saved profile must not be changed")
}

// TestApplySavesRequestFlagsOnNewProfile verifies that a new profile keeps the
// flag values, so later runs of it send them too.
func TestApplySavesRequestFlagsOnNewProfile(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	calls := mockRequestFlagServer(t, testContext.BaseURL, `{"profiles":[],"totalCount":0}`)

	resetVariables()
	defer resetVariables()
	origSilent := utils.SilentFlag
	utils.SilentFlag = true
	defer func() { utils.SilentFlag = origSilent }()
	testURL = "https://meshery.io"
	setRequestFlags(t)

	require.NoError(t, applyCmd.RunE(applyCmd, []string{"new-profile"}))

	require.NotNil(t, calls.saved, "the profile was never saved")
	assert.JSONEq(t, `{"Authorization":"Bearer a:b","X-Trace":"1"}`, calls.saved["requestHeaders"].(string))
	assert.JSONEq(t, `{"session":"abc=def"}`, calls.saved["requestCookies"].(string))
	assert.Equal(t, "application/json", calls.saved["contentType"])

	require.NotNil(t, calls.run, "the run request was never sent")
	assert.JSONEq(t, `{"Authorization":"Bearer a:b","X-Trace":"1"}`, calls.run.Get("headers"))
	assert.JSONEq(t, `{"session":"abc=def"}`, calls.run.Get("cookies"))
	assert.Equal(t, "application/json", calls.run.Get("contentType"))
}

// TestApplyRejectsMalformedRequestFlags verifies that a bad value stops the
// command before it sends anything.
func TestApplyRejectsMalformedRequestFlags(t *testing.T) {
	tests := []struct {
		name  string
		flag  string
		value string
	}{
		{name: "header without a colon", flag: "header", value: "Authorization"},
		{name: "header without a name", flag: "header", value: ": value"},
		{name: "cookie without an equals sign", flag: "cookie", value: "session"},
		{name: "cookie without a name", flag: "cookie", value: "=value"},
		{name: "header name with a space", flag: "header", value: "X Trace: 1"},
		{name: "cookie name with a semicolon", flag: "cookie", value: "a;b=c"},
		{name: "header value with a line break", flag: "header", value: "X-Test: a\r\nb"},
		{name: "cookie value with a semicolon", flag: "cookie", value: "session=a;b"},
		{name: "cookie value with a space", flag: "cookie", value: "session=a b"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_ = utils.InitTestEnvironment(t)
			defer utils.StopMockery(t)
			_ = utils.SetupMeshkitLoggerTesting(t, false)

			resetVariables()
			defer resetVariables()
			require.NoError(t, applyCmd.Flags().Set(tc.flag, tc.value))

			err := applyCmd.RunE(applyCmd, []string{"existing"})

			require.Error(t, err)
			assert.Contains(t, err.Error(), "--"+tc.flag)
			assert.Zero(t, httpmock.GetTotalCallCount(), "nothing may be sent for a bad value")
		})
	}
}

// TestApplyRejectsDuplicateRequestFlags verifies that a repeated name stops the
// command before it sends anything, instead of silently keeping the last value.
func TestApplyRejectsDuplicateRequestFlags(t *testing.T) {
	tests := []struct {
		name   string
		flag   string
		first  string
		second string
	}{
		{name: "duplicate header", flag: "header", first: "X-Trace: 1", second: "X-Trace: 2"},
		{name: "duplicate header in a different case", flag: "header", first: "Authorization: one", second: "authorization: two"},
		{name: "duplicate cookie", flag: "cookie", first: "session=abc", second: "session=def"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_ = utils.InitTestEnvironment(t)
			defer utils.StopMockery(t)
			_ = utils.SetupMeshkitLoggerTesting(t, false)

			resetVariables()
			defer resetVariables()
			require.NoError(t, applyCmd.Flags().Set(tc.flag, tc.first))
			require.NoError(t, applyCmd.Flags().Set(tc.flag, tc.second))

			err := applyCmd.RunE(applyCmd, []string{"existing"})

			require.Error(t, err)
			assert.Contains(t, err.Error(), "--"+tc.flag)
			assert.Contains(t, err.Error(), "duplicate")
			assert.Zero(t, httpmock.GetTotalCallCount(), "nothing may be sent for a duplicate value")
		})
	}
}

// TestFlagValuesToJSONKeepsCookieNamesCaseSensitive verifies that only header
// names are compared without regard to case. Cookie names are case-sensitive, so
// two that differ only in case are different cookies.
func TestFlagValuesToJSONKeepsCookieNamesCaseSensitive(t *testing.T) {
	encoded, err := flagValuesToJSON("cookie", "=", []string{"session=abc", "Session=def"})

	require.NoError(t, err)
	assert.JSONEq(t, `{"session":"abc","Session":"def"}`, encoded)
}

// TestApplyRejectsInvalidContentType verifies that a --content-type that is not a
// valid media type stops the command before it sends anything.
func TestApplyRejectsInvalidContentType(t *testing.T) {
	_ = utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	resetVariables()
	defer resetVariables()
	require.NoError(t, applyCmd.Flags().Set("content-type", "application"))

	err := applyCmd.RunE(applyCmd, []string{"existing"})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "--content-type")
	assert.Zero(t, httpmock.GetTotalCallCount(), "nothing may be sent for an invalid content type")
}

// TestApplyRequestFlagsSentWithSMPFile verifies that the request flags are still
// sent on the run request when the test is driven from an SMP config file (-f).
func TestApplyRequestFlagsSentWithSMPFile(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	calls := mockRequestFlagServer(t, testContext.BaseURL, `{"profiles":[],"totalCount":0}`)

	resetVariables()
	defer resetVariables()
	origSilent := utils.SilentFlag
	utils.SilentFlag = true
	defer func() { utils.SilentFlag = origSilent }()

	smpFile := filepath.Join(t.TempDir(), "smp.yaml")
	smpYAML := `
test:
  name: smp-with-flags
  duration: 30s
  clients:
    - endpointUrls:
        - https://meshery.io
      rps: 10
      connections: 1
      loadGenerator: fortio
`
	require.NoError(t, os.WriteFile(smpFile, []byte(smpYAML), 0o644))
	require.NoError(t, applyCmd.Flags().Set("file", smpFile))
	setRequestFlags(t)

	require.NoError(t, applyCmd.RunE(applyCmd, []string{"smp-with-flags"}))

	require.NotNil(t, calls.run, "the run request was never sent")
	assert.JSONEq(t, `{"Authorization":"Bearer a:b","X-Trace":"1"}`, calls.run.Get("headers"))
	assert.JSONEq(t, `{"session":"abc=def"}`, calls.run.Get("cookies"))
	assert.Equal(t, "application/json", calls.run.Get("contentType"))
}

// TestApplyRejectsInvalidFileValueDespiteFlag verifies that a malformed value in
// the --file stops the command even when a flag would override it.
func TestApplyRejectsInvalidFileValueDespiteFlag(t *testing.T) {
	_ = utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	resetVariables()
	defer resetVariables()
	filePath = writeRequestSettingsFile(t, "      contentType: application\n")
	require.NoError(t, applyCmd.Flags().Set("content-type", "text/html"))

	err := applyCmd.RunE(applyCmd, []string{"existing"})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "contentType")
	assert.Zero(t, httpmock.GetTotalCallCount(), "nothing may be sent for an invalid file value")
}

// Surrounding spaces need no trimming: both checks in isMediaType allow them.
func TestIsMediaTypeAllowsSurroundingSpace(t *testing.T) {
	assert.True(t, isMediaType(" application/json\t"))
}

func writeRequestSettingsFile(t *testing.T, clientFields string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "perf-config.yaml")
	cfg := "test:\n  name: from-file\n  duration: 30s\n  clients:\n    - loadGenerator: fortio\n" +
		"      endpointUrls:\n        - https://meshery.io\n" + clientFields
	require.NoError(t, os.WriteFile(path, []byte(cfg), 0o600))
	return path
}

// TestApplyFileRequestSettings verifies that headers, cookies and contentType
// from --file are used, with flags > file > saved profile precedence.
func TestApplyFileRequestSettings(t *testing.T) {
	const fromFile = "      headers:\n        Authorization: Bearer file\n" +
		"      cookies:\n        session: file\n      contentType: application/json\n"
	const emptyPage = `{"profiles":[],"totalCount":0}`
	existingPage := `{"profiles":[{"id":"` + requestFlagsProfileID + `","name":"existing","qps":7,"duration":"30s",` +
		`"endpoints":["https://meshery.io"],"loadGenerators":["fortio"],` +
		`"requestHeaders":"{\"X-Saved\":\"1\"}","requestCookies":"{\"saved\":\"1\"}","contentType":"text/plain"}],"totalCount":1}`

	tests := []struct {
		name, page, arg, file               string
		flags                               map[string]string
		headers, cookies, wantedContentType string
	}{
		{"new profile", emptyPage, "new-profile", fromFile, nil,
			`{"Authorization":"Bearer file"}`, `{"session":"file"}`, "application/json"},
		{"file overrides saved profile", existingPage, "existing", fromFile, nil,
			`{"Authorization":"Bearer file"}`, `{"session":"file"}`, "application/json"},
		{"flags override file", existingPage, "existing", fromFile,
			map[string]string{"header": "X-Flag: 1", "cookie": "flag=1", "content-type": "text/html"},
			`{"X-Flag":"1"}`, `{"flag":"1"}`, "text/html"},
		{"omitted in file keeps saved profile", existingPage, "existing", "", nil,
			`{"X-Saved":"1"}`, `{"saved":"1"}`, "text/plain"},
		{"empty in file keeps saved profile", existingPage, "existing",
			"      headers: {}\n      cookies: {}\n      contentType: \"\"\n", nil,
			`{"X-Saved":"1"}`, `{"saved":"1"}`, "text/plain"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			testContext := utils.InitTestEnvironment(t)
			defer utils.StopMockery(t)
			_ = utils.SetupMeshkitLoggerTesting(t, false)
			calls := mockRequestFlagServer(t, testContext.BaseURL, tc.page)

			resetVariables()
			defer resetVariables()
			origSilent := utils.SilentFlag
			utils.SilentFlag = true
			defer func() { utils.SilentFlag = origSilent }()
			filePath = writeRequestSettingsFile(t, tc.file)
			for flag, value := range tc.flags {
				require.NoError(t, applyCmd.Flags().Set(flag, value))
			}

			require.NoError(t, applyCmd.RunE(applyCmd, []string{tc.arg}))

			require.NotNil(t, calls.run, "the run request was never sent")
			assert.JSONEq(t, tc.headers, calls.run.Get("headers"))
			assert.JSONEq(t, tc.cookies, calls.run.Get("cookies"))
			assert.Equal(t, tc.wantedContentType, calls.run.Get("contentType"))
			if tc.arg == "new-profile" {
				require.NotNil(t, calls.saved)
				assert.JSONEq(t, tc.headers, calls.saved["requestHeaders"].(string))
				assert.JSONEq(t, tc.cookies, calls.saved["requestCookies"].(string))
				assert.Equal(t, tc.wantedContentType, calls.saved["contentType"])
			} else {
				assert.Nil(t, calls.saved, "the saved profile must not be changed")
			}
		})
	}
}

// TestParseSMPConfigFileRejectsInvalidRequestSettings verifies that a file gets
// the same checks as the flags, so a bad value is never sent or saved.
func TestParseSMPConfigFileRejectsInvalidRequestSettings(t *testing.T) {
	for name, clientFields := range map[string]string{
		"content type without subtype": "      contentType: application\n",
		"content type with newline":    "      contentType: \"application/json\\n\"\n",
		"header name with separator":   "      headers:\n        \"X:Y\": v\n",
		"header value with newline":    "      headers:\n        X-A: \"a\\nb\"\n",
		"header names differ by case":  "      headers:\n        X-A: \"1\"\n        x-a: \"2\"\n",
		"cookie value with space":      "      cookies:\n        session: a b\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := parseSMPConfigFile(writeRequestSettingsFile(t, clientFields))
			assert.Error(t, err)
		})
	}
}
