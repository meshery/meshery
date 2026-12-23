package perf

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	servermodels "github.com/meshery/meshery/server/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const requestFlagsProfileID = "906f8876-33b5-4a97-906e-7a409d3b8ae9"

// requestFlagCalls records what perf apply sent to the server.
type requestFlagCalls struct {
	saved       map[string]any
	run         url.Values
	replaceFile string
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
	httpmock.RegisterResponder(http.MethodGet, profilesURL, func(*http.Request) (*http.Response, error) {
		if calls.replaceFile != "" {
			if err := os.WriteFile(calls.replaceFile, []byte("test: {clients: [{endpointUrls: ['https://replacement.example'], body: replacement}]}"), 0o600); err != nil {
				return nil, err
			}
		}
		return httpmock.NewStringResponse(http.StatusOK, profilePage), nil
	})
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

// TestApplyRejectsInvalidFileContentType verifies that a file-supplied content
// type is checked with the same media-type rule as --content-type.
func TestApplyRejectsInvalidFileContentType(t *testing.T) {
	_ = utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	resetVariables()
	defer resetVariables()

	smpFile := filepath.Join(t.TempDir(), "smp-bad-content-type.yaml")
	smpYAML := `
test:
  name: smp-bad-content-type
  clients:
    - endpointUrls:
        - https://meshery.io
      contentType: application
`
	require.NoError(t, os.WriteFile(smpFile, []byte(smpYAML), 0o644))
	require.NoError(t, applyCmd.Flags().Set("file", smpFile))

	err := applyCmd.RunE(applyCmd, []string{"smp-bad-content-type"})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "file contentType")
	assert.Zero(t, httpmock.GetTotalCallCount(), "nothing may be sent for an invalid file content type")
}

// TestApplyWhitespaceContentTypeFallsBackToFile verifies that a whitespace-only
// --content-type is treated as unset so the file value is used.
func TestApplyWhitespaceContentTypeFallsBackToFile(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	calls := mockRequestFlagServer(t, testContext.BaseURL, `{"profiles":[],"totalCount":0}`)

	resetVariables()
	defer resetVariables()
	origSilent := utils.SilentFlag
	utils.SilentFlag = true
	defer func() { utils.SilentFlag = origSilent }()

	smpFile := filepath.Join(t.TempDir(), "smp-options.yaml")
	smpYAML := `
test:
  name: smp-options
  duration: 30s
  clients:
    - endpointUrls:
        - https://meshery.io
      rps: 10
      connections: 1
      loadGenerator: fortio
      contentType: application/json
`
	require.NoError(t, os.WriteFile(smpFile, []byte(smpYAML), 0o644))
	require.NoError(t, applyCmd.Flags().Set("file", smpFile))
	require.NoError(t, applyCmd.Flags().Set("content-type", "   "))

	require.NoError(t, applyCmd.RunE(applyCmd, []string{"smp-options"}))

	require.NotNil(t, calls.run, "the run request was never sent")
	assert.Equal(t, "application/json", calls.run.Get("contentType"))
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

// TestApplySMPFileRequestOptionsWithoutFlags verifies that request headers,
// cookies and the content type from a test configuration file reach the run
// request and are saved when the file creates a new profile.
func TestApplySMPFileRequestOptionsWithoutFlags(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	calls := mockRequestFlagServer(t, testContext.BaseURL, `{"profiles":[],"totalCount":0}`)

	resetVariables()
	defer resetVariables()
	origSilent := utils.SilentFlag
	utils.SilentFlag = true
	defer func() { utils.SilentFlag = origSilent }()

	smpFile := filepath.Join(t.TempDir(), "smp-options.yaml")
	smpYAML := `
test:
  name: smp-options
  duration: 30s
  clients:
    - endpointUrls:
        - https://meshery.io
      rps: 10
      connections: 1
      loadGenerator: fortio
      headers:
        Authorization: Bearer from-file
      cookies:
        session: from-file
      contentType: application/json
      body: '{"a":1}'
`
	require.NoError(t, os.WriteFile(smpFile, []byte(smpYAML), 0o644))
	require.NoError(t, applyCmd.Flags().Set("file", smpFile))
	calls.replaceFile = smpFile

	require.NoError(t, applyCmd.RunE(applyCmd, []string{"smp-options"}))

	require.NotNil(t, calls.run, "the run request was never sent")
	assert.Equal(t, "https://meshery.io", calls.run.Get("url"))
	assert.JSONEq(t, `{"Authorization":"Bearer from-file"}`, calls.run.Get("headers"))
	assert.JSONEq(t, `{"session":"from-file"}`, calls.run.Get("cookies"))
	assert.Equal(t, "application/json", calls.run.Get("contentType"))
	assert.Equal(t, `{"a":1}`, calls.run.Get("reqBody"))

	require.NotNil(t, calls.saved, "the profile was never saved")
	assert.Equal(t, []any{"https://meshery.io"}, calls.saved["endpoints"])
	assert.JSONEq(t, `{"Authorization":"Bearer from-file"}`, calls.saved["requestHeaders"].(string))
	assert.JSONEq(t, `{"session":"from-file"}`, calls.saved["requestCookies"].(string))
	assert.Equal(t, "application/json", calls.saved["contentType"])
}

// TestApplySMPFileRequestOptionsBeatSavedProfile verifies that a file's
// headers, cookies and content type take precedence over a saved profile.
func TestApplySMPFileRequestOptionsBeatSavedProfile(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	profilePage := `{"profiles":[{"id":"` + requestFlagsProfileID + `","name":"existing","qps":7,"duration":"30s",` +
		`"endpoints":["https://meshery.io"],"loadGenerators":["fortio"],` +
		`"requestHeaders":"{\"X-Saved\":\"1\"}","requestCookies":"{\"saved\":\"1\"}","contentType":"text/plain"}],"totalCount":1}`
	calls := mockRequestFlagServer(t, testContext.BaseURL, profilePage)

	resetVariables()
	defer resetVariables()
	testDuration = ""

	smpFile := filepath.Join(t.TempDir(), "smp-options.yaml")
	smpYAML := `
test:
  name: smp-options
  duration: 10s
  duration: 45s
  clients:
    - endpointUrls:
        - https://meshery.io
      headers:
        Authorization: Bearer from-file
      cookies:
        session: from-file
        Session: distinct
      contentType: application/json
`
	require.NoError(t, os.WriteFile(smpFile, []byte(smpYAML), 0o644))
	require.NoError(t, applyCmd.Flags().Set("file", smpFile))
	calls.replaceFile = smpFile

	require.NoError(t, applyCmd.RunE(applyCmd, []string{"existing"}))

	require.NotNil(t, calls.run, "the run request was never sent")
	assert.Equal(t, "45", calls.run.Get("t"))
	assert.Equal(t, "https://meshery.io", calls.run.Get("url"))
	assert.JSONEq(t, `{"Authorization":"Bearer from-file"}`, calls.run.Get("headers"))
	assert.JSONEq(t, `{"session":"from-file","Session":"distinct"}`, calls.run.Get("cookies"))
	assert.Equal(t, "application/json", calls.run.Get("contentType"))
	assert.Nil(t, calls.saved, "the saved profile must not be changed")
}

func TestApplyRejectsDuplicateOptionsWithMixedCaseParents(t *testing.T) {
	for _, config := range []string{
		`TeSt: {clients: [{headers: {X-Test: first, X-Test: second}}]}`,
		`test: {CLIENTS: [{cookies: {session: first, session: second}}]}`,
	} {
		path := filepath.Join(t.TempDir(), "smp.yaml")
		require.NoError(t, os.WriteFile(path, []byte(config), 0o600))
		_, err := parseSMPConfigFile(path)
		require.ErrorContains(t, err, "Failed to unmarshal configuration file")
	}
}

func TestApplyRejectsInvalidFileRequestOptions(t *testing.T) {
	for _, tc := range []struct {
		name, options, want string
	}{
		{"header name", `headers: {"X Bad": value}`, "invalid name for file header"},
		{"identical header", `headers: {Authorization: first, Authorization: second}`, "Failed to unmarshal configuration file"},
		{"identical cookie", "cookies:\n        session: first\n        session: second", "Failed to unmarshal configuration file"},
		{"capitalized headers", `Headers: {Authorization: first, Authorization: second}`, "Failed to unmarshal configuration file"},
		{"capitalized cookies", `Cookies: {session: first, session: second}`, "Failed to unmarshal configuration file"},
		{"duplicate header", `headers: {X-Test: first, x-test: second}`, "duplicate value for file header"},
		{"header value", `headers: {X-Test: "a\r\nb"}`, "invalid value for file header"},
		{"cookie name", `cookies: {"a;b": value}`, "invalid name for file cookie"},
		{"cookie value", `cookies: {session: "abc; admin=true"}`, "invalid value for file cookie"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_ = utils.InitTestEnvironment(t)
			defer utils.StopMockery(t)
			_ = utils.SetupMeshkitLoggerTesting(t, false)
			resetVariables()
			defer resetVariables()

			path := filepath.Join(t.TempDir(), "smp.yaml")
			config := "test:\n  clients:\n    - endpointUrls: [https://meshery.io]\n      " + tc.options
			require.NoError(t, os.WriteFile(path, []byte(config), 0o600))
			require.NoError(t, applyCmd.Flags().Set("file", path))

			err := applyCmd.RunE(applyCmd, []string{"existing"})
			require.ErrorContains(t, err, tc.want)
			assert.Zero(t, httpmock.GetTotalCallCount())
		})
	}
}

// TestSMPRequestOptionDuplicatesInYAMLMergeSources verifies that duplicate
// headers or cookies inside YAML merge sources are rejected, while explicit
// overrides and precedence between merge sources remain valid.
func TestSMPRequestOptionDuplicatesInYAMLMergeSources(t *testing.T) {
	parse := func(t *testing.T, config string) (*servermodels.PerformanceTestConfigFile, error) {
		t.Helper()
		path := filepath.Join(t.TempDir(), "smp.yaml")
		require.NoError(t, os.WriteFile(path, []byte(config), 0o600))
		cfg, _, err := loadSMPConfigFile(path)
		return cfg, err
	}

	for _, tc := range []struct {
		name, config, want string
	}{
		{
			name: "header alias",
			config: `defaults: &d {X-Test: first, X-Test: second}
test:
  clients:
    - endpointUrls: [https://meshery.io]
      headers: {<<: *d}
`,
			want: `duplicate request option "X-Test"`,
		},
		{
			name: "inline cookie merge",
			config: `test:
  clients:
    - endpointUrls: [https://meshery.io]
      cookies: {<<: {session: first, session: second}}
`,
			want: `duplicate request option "session"`,
		},
		{
			name: "nested merge source",
			config: `base: &base {X-Test: first, X-Test: second}
defaults: &d {<<: *base}
test:
  clients:
    - endpointUrls: [https://meshery.io]
      headers: {<<: *d}
`,
			want: `duplicate request option "X-Test"`,
		},
		{
			name: "client-level merge",
			config: `defaults: &client
  headers: {X-Test: first, X-Test: second}
test:
  clients:
    - <<: *client
      endpointUrls: [https://meshery.io]
`,
			want: `duplicate request option "X-Test"`,
		},
		{
			name: "mixed-case merged field",
			config: `defaults: &d {X-Test: first, X-Test: second}
test:
  clients:
    - endpointUrls: [https://meshery.io]
      Headers: {<<: *d}
`,
			want: `duplicate request option "X-Test"`,
		},
		{
			name: "cyclic header merge",
			config: `test:
  clients:
    - endpointUrls: [https://meshery.io]
      headers: &h {<<: *h}
`,
			want: `cyclic YAML merge in request options`,
		},
		{
			name: "numeric key collision",
			config: `test:
  clients:
    - endpointUrls: [https://meshery.io]
      headers: {1: first, 01: second}
`,
			want: `duplicate request option "1"`,
		},
		{
			name: "boolean key collision",
			config: `test:
  clients:
    - endpointUrls: [https://meshery.io]
      headers: {true: first, True: second}
`,
			want: `duplicate request option "true"`,
		},
		{
			name: "plain yes and true key collision",
			config: `test:
  clients:
    - endpointUrls: [https://meshery.io]
      headers: {yes: first, true: second}
`,
			want: `duplicate request option "true"`,
		},
		{
			name: "float key collision",
			config: `test:
  clients:
    - endpointUrls: [https://meshery.io]
      headers: {1.2345678901: first, "1.2345679": second}
`,
			want: `duplicate request option "1.2345679"`,
		},
		{
			name: "explicit float key collision",
			config: `test:
  clients:
    - endpointUrls: [https://meshery.io]
      headers: {!!float 1: first, 1: second}
`,
			want: `duplicate request option "1"`,
		},
		{
			name: "quoted explicit float key collision",
			config: `test:
  clients:
    - endpointUrls: [https://meshery.io]
      headers: {!!float "1.2345678901": first, "1.2345679": second}
`,
			want: `duplicate request option "1.2345679"`,
		},
		{
			name: "quoted explicit int key collision",
			config: `test:
  clients:
    - endpointUrls: [https://meshery.io]
      headers: {!!int "01": first, "1": second}
`,
			want: `duplicate request option "1"`,
		},
		{
			name: "quoted explicit bool key collision",
			config: `test:
  clients:
    - endpointUrls: [https://meshery.io]
      headers: {!!bool "yes": first, "true": second}
`,
			want: `duplicate request option "true"`,
		},
		{
			name: "merged test and clients",
			config: `base: &b {test: {clients: [{endpointUrls: [https://meshery.io], headers: {X-Test: first, X-Test: second}}]}}
<<: *b
`,
			want: `duplicate request option "X-Test"`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parse(t, tc.config)
			require.ErrorContains(t, err, "Failed to unmarshal configuration file")
			require.ErrorContains(t, err, tc.want)
		})
	}

	t.Run("explicit key overrides merge source", func(t *testing.T) {
		cfg, err := parse(t, `defaults: &d {X-Test: inherited, Accept: application/json}
test:
  clients:
    - endpointUrls: [https://meshery.io]
      headers: {<<: *d, X-Test: explicit}
`)
		require.NoError(t, err)
		headers := cfg.Config.Clients[0].Headers
		assert.Equal(t, "explicit", headers["X-Test"])
		assert.Equal(t, "application/json", headers["Accept"])
	})

	t.Run("quoted numeric keys stay distinct", func(t *testing.T) {
		cfg, err := parse(t, `test:
  clients:
    - endpointUrls: [https://meshery.io]
      headers: {"01": first, 1: second}
`)
		require.NoError(t, err)
		headers := cfg.Config.Clients[0].Headers
		assert.Equal(t, "first", headers["01"])
		assert.Equal(t, "second", headers["1"])
	})

	t.Run("quoted yes stays distinct from plain yes", func(t *testing.T) {
		cfg, err := parse(t, `test:
  clients:
    - endpointUrls: [https://meshery.io]
      headers: {"yes": first, yes: second}
`)
		require.NoError(t, err)
		headers := cfg.Config.Clients[0].Headers
		assert.Equal(t, "first", headers["yes"])
		assert.Equal(t, "second", headers["true"])
	})

	t.Run("float key uses decoder formatting", func(t *testing.T) {
		cfg, err := parse(t, `test:
  clients:
    - endpointUrls: [https://meshery.io]
      headers: {1.2345678901: first, "1.2345678901": second}
`)
		require.NoError(t, err)
		headers := cfg.Config.Clients[0].Headers
		assert.Equal(t, "first", headers["1.2345679"])
		assert.Equal(t, "second", headers["1.2345678901"])
	})

	t.Run("quoted explicit float stays distinct from quoted string", func(t *testing.T) {
		cfg, err := parse(t, `test:
  clients:
    - endpointUrls: [https://meshery.io]
      headers: {!!float "1.2345678901": first, "1.2345678901": second}
`)
		require.NoError(t, err)
		headers := cfg.Config.Clients[0].Headers
		assert.Equal(t, "first", headers["1.2345679"])
		assert.Equal(t, "second", headers["1.2345678901"])
	})

	t.Run("quoted explicit string tag stays verbatim", func(t *testing.T) {
		cfg, err := parse(t, `test:
  clients:
    - endpointUrls: [https://meshery.io]
      headers: {!!str "yes": first, yes: second}
`)
		require.NoError(t, err)
		headers := cfg.Config.Clients[0].Headers
		assert.Equal(t, "first", headers["yes"])
		assert.Equal(t, "second", headers["true"])
	})

	t.Run("explicit test hides merged duplicate", func(t *testing.T) {
		cfg, err := parse(t, `base: &b {test: {clients: [{endpointUrls: [https://meshery.io], headers: {X-Test: first, X-Test: second}}]}}
<<: *b
test:
  clients:
    - endpointUrls: [https://meshery.io]
      headers: {X-Test: ok}
`)
		require.NoError(t, err)
		assert.Equal(t, "ok", cfg.Config.Clients[0].Headers["X-Test"])
	})

	mergeDAG := func(levels int) string {
		var b strings.Builder
		b.WriteString("a0: &a0 {X: v}\n")
		for i := 1; i <= levels; i++ {
			fmt.Fprintf(&b, "a%d: &a%d {<<: [*a%d, *a%d]}\n", i, i, i-1, i-1)
		}
		fmt.Fprintf(&b, "test:\n  clients:\n    - endpointUrls: [https://meshery.io]\n      headers: {<<: *a%d}\n", levels)
		return b.String()
	}

	t.Run("shared merge DAG validates", func(t *testing.T) {
		cfg, err := parse(t, mergeDAG(8))
		require.NoError(t, err)
		assert.Equal(t, "v", cfg.Config.Clients[0].Headers["X"])
	})

	t.Run("deep shared merge DAG does not hang", func(t *testing.T) {
		// The final decoder rejects this as excessive aliasing; validation must
		// finish without walking the 2^30 paths first.
		_, err := parse(t, mergeDAG(30))
		require.ErrorContains(t, err, "excessive aliasing")
	})

	t.Run("merge source precedence", func(t *testing.T) {
		cfg, err := parse(t, `first: &first {X-Test: from-first}
second: &second {X-Test: from-second, X-Other: other}
test:
  clients:
    - endpointUrls: [https://meshery.io]
      headers: {<<: [*first, *second]}
`)
		require.NoError(t, err)
		headers := cfg.Config.Clients[0].Headers
		assert.Equal(t, "from-first", headers["X-Test"])
		assert.Equal(t, "other", headers["X-Other"])
	})
}
