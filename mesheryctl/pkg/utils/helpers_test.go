package utils

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/constants"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/schemas/models/core"
	"github.com/pkg/errors"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	appsv1 "k8s.io/api/apps/v1"
	"k8s.io/client-go/tools/clientcmd/api"
	"sigs.k8s.io/yaml"
)

type mockCloser struct {
	closeFunc func() error
}

func (m mockCloser) Close() error {
	return m.closeFunc()

}

type failOnCloseCloser struct{}

func (f *failOnCloseCloser) Close() error {
	panic("unexpected Close call on typed-nil closer")
}

type trackingTransport struct {
	base http.RoundTripper
	body *trackingBody
}

func (t *trackingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	resp, err := base.RoundTrip(req)
	if err == nil && resp != nil && resp.Body != nil {
		t.body = &trackingBody{ReadCloser: resp.Body}
		resp.Body = t.body
	}
	return resp, err
}

type trackingBody struct {
	io.ReadCloser
	closed bool
}

func (b *trackingBody) Close() error {
	b.closed = true
	return b.ReadCloser.Close()
}

func installTrackingTransport(t *testing.T) *trackingTransport {
	t.Helper()
	transport := &trackingTransport{base: http.DefaultTransport}
	previous := http.DefaultTransport
	http.DefaultTransport = transport
	t.Cleanup(func() { http.DefaultTransport = previous })
	return transport
}

func assertBodyClosed(t *testing.T, transport *trackingTransport, msg string) {
	t.Helper()
	if transport.body == nil || !transport.body.closed {
		t.Fatal(msg)
	}
}

func setupAuthenticatedContext(t *testing.T, endpoint string) {
	t.Helper()
	origToken := TokenFlag
	t.Cleanup(func() { TokenFlag = origToken })
	TokenFlag = GetToken(t)
	origEndpoint := viper.GetString("contexts.local.endpoint")
	t.Cleanup(func() { viper.Set("contexts.local.endpoint", origEndpoint) })
	viper.Set("contexts.local.endpoint", endpoint)
	tokenData, err := os.ReadFile(GetToken(t))
	if err != nil {
		return
	}
	tempAuth := filepath.Join(t.TempDir(), "auth.json")
	if err := os.WriteFile(tempAuth, tokenData, 0o600); err != nil {
		return
	}
	viper.Set("tokens", []map[string]string{{"name": "default", "location": tempAuth}})
}

func TestIsLocalProvider(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"Local", true},
		{"local", true},
		{"None", true}, // legacy alias
		{"NONE", true},
		{"Meshery", false},
		{"", false},
	}
	for _, c := range cases {
		if got := IsLocalProvider(c.in); got != c.want {
			t.Errorf("IsLocalProvider(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestSafeClose(t *testing.T) {
	logBuf := SetupMeshkitLoggerTesting(t, false)
	Log.UpdateErrorLogOutput(logBuf)

	t.Run("nil closer does not panic", func(t *testing.T) {
		assert.NotPanics(t, func() {
			SafeClose(nil)
		})
	})

	t.Run("typed nil pointer closer skips close", func(t *testing.T) {
		var f *failOnCloseCloser
		assert.NotPanics(t, func() {
			SafeClose(f)
		})
	})

	t.Run("valid closer closes successfully", func(t *testing.T) {
		closed := false
		mc := &mockCloser{
			closeFunc: func() error {
				closed = true
				return nil
			},
		}
		SafeClose(mc)
		assert.True(t, closed, "closer should have been closed")
	})

	t.Run("closer returning error logs when logger is initialized", func(t *testing.T) {
		logBuf.Reset()
		expectedErr := errors.New("close error")
		mc := &mockCloser{
			closeFunc: func() error {
				return expectedErr
			},
		}
		SafeClose(mc)
		assert.Contains(t, logBuf.String(), "close error")
	})

	t.Run("closer returning error does not panic when logger is nil", func(t *testing.T) {
		origLog := Log
		Log = nil
		defer func() { Log = origLog }()

		expectedErr := errors.New("close error with nil logger")
		mc := &mockCloser{
			closeFunc: func() error {
				return expectedErr
			},
		}
		assert.NotPanics(t, func() {
			SafeClose(mc)
		})
	})
}

func TestBackupConfigFile(t *testing.T) {
	cfgFile := "testdata/config.yaml"
	tmpFile, err := os.CreateTemp("", "config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Remove(tmpFile.Name()) }()

	data, err := os.ReadFile(cfgFile)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tmpFile.Write(data); err != nil {
		t.Fatal(err)
	}
	_ = tmpFile.Close()

	// Act
	BackupConfigFile(tmpFile.Name())

	// Check backup in same dir as tmpFile
	dir := filepath.Dir(tmpFile.Name())
	backupFilePath := filepath.Join(dir, "config.bak.yaml")
	if _, err := os.Stat(backupFilePath); os.IsNotExist(err) {
		t.Errorf("BackupConfigFile failed: backup file %s does not exist", backupFilePath)
	} else {
		// optional cleanup
		defer func() { _ = os.Remove(backupFilePath) }()
	}
}

func TestBackupConfigFileKeepsExistingBackups(t *testing.T) {
	dir := t.TempDir()
	cfgFile := filepath.Join(dir, "config.yaml")
	writeFile := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	readFile := func(name string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}

	writeFile("config.bak.yaml", "first backup\n")
	writeFile("config.yaml", "second config\n")
	BackupConfigFile(cfgFile)

	writeFile("config.yaml", "third config\n")
	BackupConfigFile(cfgFile)

	assert.Equal(t, "first backup\n", readFile("config.bak.yaml"), "an existing backup must not be replaced")
	assert.Equal(t, "second config\n", readFile("config.bak.1.yaml"))
	assert.Equal(t, "third config\n", readFile("config.bak.2.yaml"))
	assert.Empty(t, readFile("config.yaml"), "the config file is left empty to fill in")
}

func TestBackupConfigFileLeavesReadableJSON(t *testing.T) {
	dir := t.TempDir()
	cfgFile := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgFile, []byte(`{"contexts":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}

	BackupConfigFile(cfgFile)

	backup, err := os.ReadFile(filepath.Join(dir, "config.bak.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	assert.Equal(t, `{"contexts":[]}`, string(backup))

	v := viper.New()
	v.SetConfigFile(cfgFile)
	assert.NoError(t, v.ReadInConfig(), "the emptied JSON config must still be readable")
}
func TestStringWithCharset(t *testing.T) {
	// checking the length, since this function returns random strings everytime
	strLength := 10

	gotString := StringWithCharset(strLength)

	if len(gotString) != strLength {
		t.Errorf("StringWithCharset got = %v want = %v", len(gotString), strLength)
	}
}

func TestPrereq(t *testing.T) {
	_, _, err := prereq()
	if err != nil {
		t.Errorf("prereq error = %v", err)
	}
}

func TestSetFileLocation(t *testing.T) {
	originalMesheryFolder := MesheryFolder
	originalDockerComposeFile := DockerComposeFile
	originalAuthConfigFile := AuthConfigFile
	originalDefaultConfigPath := DefaultConfigPath
	defer func() {
		MesheryFolder = originalMesheryFolder
		DockerComposeFile = originalDockerComposeFile
		AuthConfigFile = originalAuthConfigFile
		DefaultConfigPath = originalDefaultConfigPath
	}()
	err := SetFileLocation()
	if err != nil {
		t.Errorf("SetFileLocation error = %v", err)
	}
}

func TestNavigateToBrowser(t *testing.T) {
	// Save the original function.
	originalOpenURL := openURL

	// Restore it after this test finishes.
	t.Cleanup(func() {
		openURL = originalOpenURL
	})

	const testURL = "https://meshery.io"

	t.Run("success", func(t *testing.T) {
		var receivedURL string

		// Replace the real browser opener with a fake.
		openURL = func(url string) error {
			receivedURL = url
			return nil
		}

		err := NavigateToBrowser(testURL)

		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		if receivedURL != testURL {
			t.Errorf("got URL %q, want %q",
				receivedURL, testURL)
		}
	})

	t.Run("error", func(t *testing.T) {
		expectedErr := errors.New("browser unavailable")
		var receivedURL string

		// Simulate the browser opener failing.
		openURL = func(url string) error {
			receivedURL = url
			return expectedErr
		}

		err := NavigateToBrowser(testURL)

		if receivedURL != testURL {
			t.Errorf("got URL %q, want %q",
				receivedURL, testURL)
		}

		if !errors.Is(err, expectedErr) {
			t.Errorf("got error %v, want %v",
				err, expectedErr)
		}
	})
}

func TestContentTypeIsHTML(t *testing.T) {
	tests := []struct {
		name           string
		response       *http.Response
		expectedOutput bool
	}{
		{
			name: "correct content-type",
			response: &http.Response{
				Header: http.Header{
					"Content-Type": []string{"text/html"},
				},
			},
			expectedOutput: true,
		},
		{
			name: "empty content-type",
			response: &http.Response{
				Header: http.Header{
					"Content-Type": []string{},
				},
			},
			expectedOutput: false,
		},
		{
			name: "incorrect content-type",
			response: &http.Response{
				Header: http.Header{
					"Content-Type": []string{"multipart/form-data"},
				},
			},
			expectedOutput: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ContentTypeIsHTML(tt.response)
			if got != tt.expectedOutput {
				t.Errorf("ContentTypeIsHTML error = %v want = %v", got, tt.expectedOutput)
			}
		})
	}
}

func TestAskForConfirmation(t *testing.T) {
	tests := []struct {
		name     string
		question string
		input    string
		want     bool
		wantErr  bool
	}{
		{
			name:     "test with input 'yes'",
			question: "question?",
			input:    "yes\n",
			want:     true,
		},
		{
			name:     "test with input 'no'",
			question: "question?",
			input:    "no\n",
			want:     false,
		},
		{
			name:     "unrecognized input is asked again until a valid answer",
			question: "question?",
			input:    "maybe\ny\n",
			want:     true,
		},
		{
			name:     "stdin closed without an answer returns an error",
			question: "question?",
			input:    "",
			wantErr:  true,
		},
		{
			name:     "stdin closed after an unrecognized answer returns an error",
			question: "question?",
			input:    "maybe\n",
			wantErr:  true,
		},
		{
			name:     "an answer without a newline before stdin closes is used",
			question: "question?",
			input:    "y",
			want:     true,
		},
		{
			name:     "a no without a newline before stdin closes is used",
			question: "question?",
			input:    "n",
			want:     false,
		},
		{
			name:     "an unrecognized answer without a newline returns an error",
			question: "question?",
			input:    "maybe",
			wantErr:  true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// mocking stdio
			// see https://stackoverflow.com/a/64518829
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			_, err = w.WriteString(tt.input)
			if err != nil {
				t.Error(err)
			}
			_ = w.Close()
			stdin := os.Stdin
			defer func() { os.Stdin = stdin }()
			os.Stdin = r

			got, err := AskForConfirmation(tt.question)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("AskForConfirmation error = nil, want an error")
				}
				if code := meshkiterrors.GetCode(err); code != ErrReadInputCode {
					t.Errorf("AskForConfirmation error code = %q, want %q", code, ErrReadInputCode)
				}
				if got {
					t.Errorf("AskForConfirmation got = true on error, want false")
				}
				return
			}
			if err != nil {
				t.Fatalf("AskForConfirmation unexpected error = %v", err)
			}
			if got != tt.want {
				t.Errorf("AskForConfirmation got = %v want = %v", got, tt.want)
			}
		})
	}
}

func TestCreateConfigFile(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Error(err, "failed to get users home directory")
	}
	originalDefaultConfigPath := DefaultConfigPath
	defer func() { DefaultConfigPath = originalDefaultConfigPath }()
	DefaultConfigPath = filepath.Join(home, "config.yaml")
	err = CreateConfigFile()
	if err != nil {
		t.Errorf("CreateConfigFile error = %v", err)
	}
}

func TestValidateURL(t *testing.T) {
	tests := []struct {
		name    string
		url     string
		wantErr error
	}{
		{
			name: "Correct URL",
			url:  "https://www.meshery.io",
		},
		{
			name:    "Unsupported scheme",
			url:     "mqtt://www.meshery.io",
			wantErr: ErrParsingUrl(fmt.Errorf("mqtt is not a supported protocol")),
		},
		{
			name:    "host and port without a scheme",
			url:     "localhost:9081",
			wantErr: ErrParsingUrl(fmt.Errorf("localhost:9081 has no host; start the URL with http:// or https://")),
		},
		{
			name:    "scheme without a host",
			url:     "http:9081",
			wantErr: ErrParsingUrl(fmt.Errorf("http:9081 has no host; start the URL with http:// or https://")),
		},
		{
			name:    "port without a host",
			url:     "http://:9081",
			wantErr: ErrParsingUrl(fmt.Errorf("http://:9081 has no host; start the URL with http:// or https://")),
		},
		{
			name:    "scheme-relative URL",
			url:     "//localhost:9081",
			wantErr: ErrParsingUrl(fmt.Errorf("//localhost:9081 has no host; start the URL with http:// or https://")),
		},
		{
			name:    "port 0",
			url:     "http://localhost:0",
			wantErr: ErrParsingUrl(fmt.Errorf("port 0 is not between 1 and 65535")),
		},
		{
			name:    "port above 65535",
			url:     "http://localhost:99999",
			wantErr: ErrParsingUrl(fmt.Errorf("port 99999 is not between 1 and 65535")),
		},
		{
			name:    "credentials stay out of the port error",
			url:     "http://user:secret@localhost:0",
			wantErr: ErrParsingUrl(fmt.Errorf("port 0 is not between 1 and 65535")),
		},
		{
			name: "highest port",
			url:  "https://[::1]:65535",
		},
		{
			name:    "invalid URL",
			url:     "meshery.io",
			wantErr: ErrParsingUrl(fmt.Errorf("parse \"meshery.io\": invalid URI for request")),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateURL(tt.url)
			if tt.wantErr == nil {
				assert.NoError(t, err)
				return
			}
			if assert.Error(t, err) {
				AssertMeshkitErrorsEqual(t, err, tt.wantErr)
			}
		})
	}
}

// func TestReadToken(t *testing.T) {
// }

func TestTruncateID(t *testing.T) {
	tests := []struct {
		name string
		id   string
		want string
	}{
		{name: "long id truncated to 8 chars", id: "1234567890", want: "12345678"},
		{name: "exact 8 char id unchanged", id: "12345678", want: "12345678"},
		{name: "short fallback unchanged", id: "N/A", want: "N/A"},
		{name: "empty string unchanged", id: "", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := TruncateID(tt.id); got != tt.want {
				t.Errorf("TruncateID(%q) = %q, want %q", tt.id, got, tt.want)
			}
		})
	}
}

func TestFormatTime(t *testing.T) {
	ts := time.Date(2025, time.January, 2, 3, 4, 5, 0, time.UTC)
	tests := []struct {
		name     string
		ts       *time.Time
		layout   string
		fallback string
		want     string
	}{
		{name: "nil timestamp returns fallback", ts: nil, layout: "01-02-2006", fallback: "N/A", want: "N/A"},
		{name: "zero timestamp returns fallback", ts: &time.Time{}, layout: "2006-01-02 15:04:05", fallback: "N/A", want: "N/A"},
		{name: "non-nil date formatted", ts: &ts, layout: "01-02-2006", fallback: "N/A", want: "01-02-2025"},
		{name: "non-nil datetime formatted", ts: &ts, layout: "01-02-2006 15:04:05", fallback: "N/A", want: "01-02-2025 03:04:05"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := FormatTime(tt.ts, tt.layout, tt.fallback); got != tt.want {
				t.Errorf("FormatTime() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestFormatUUID(t *testing.T) {
	id := core.Uuid{0x12, 0x34, 0x56, 0x78, 0x90, 0xab, 0xcd, 0xef, 0x12, 0x34, 0x56, 0x78, 0x90, 0xab, 0xcd, 0xef}
	tests := []struct {
		name     string
		id       *core.Uuid
		fallback string
		want     string
	}{
		{name: "nil uuid returns fallback", id: nil, fallback: "N/A", want: "N/A"},
		{name: "nil uuid returns null fallback", id: nil, fallback: "null", want: "null"},
		{name: "non-nil uuid formatted", id: &id, fallback: "N/A", want: "12345678-90ab-cdef-1234-567890abcdef"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := FormatUUID(tt.id, tt.fallback); got != tt.want {
				t.Errorf("FormatUUID() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestStringInSlice(t *testing.T) {
	tests := []struct {
		name  string
		str   string
		slice []string
		want  bool
	}{
		{
			name:  "test with string present",
			str:   "data1",
			slice: []string{"data1", "data2"},
			want:  true,
		},
		{
			name:  "test with string absent",
			str:   "data3",
			slice: []string{"data1", "data2"},
			want:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := StringInSlice(tt.str, tt.slice)
			if got != tt.want {
				t.Errorf("StringInSlice got = %v want = %v", got, tt.want)
			}
		})
	}
}

func TestAskForInput(t *testing.T) {
	input := "data1"

	// mocking stdio
	// see https://stackoverflow.com/a/64518829
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	_, err = w.WriteString(input + "\n")
	if err != nil {
		t.Error(err)
	}
	_ = w.Close()
	stdin := os.Stdin
	defer func() { os.Stdin = stdin }()
	os.Stdin = r

	got, err := AskForInput("Prompt", []string{"data1", "data2"})
	if err != nil {
		t.Fatalf("AskForInput unexpected error = %v", err)
	}
	if got != input {
		t.Errorf("AskForInput got = %v want = %v", got, input)
	}
}

func TestAskForInputAnswerWithoutNewline(t *testing.T) {
	stdin := os.Stdin
	t.Cleanup(func() { os.Stdin = stdin })
	for input, wantErr := range map[string]bool{"data2": false, "nope": true} {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.WriteString(input); err != nil {
			_ = w.Close()
			_ = r.Close()
			t.Fatal(err)
		}
		_ = w.Close()
		os.Stdin = r

		got, err := AskForInput("Prompt", []string{"data1", "data2"})
		_ = r.Close()
		if wantErr {
			if err == nil || meshkiterrors.GetCode(err) != ErrReadInputCode {
				t.Errorf("AskForInput(%q) = %q, %v; want an error with code %q", input, got, err, ErrReadInputCode)
			}
			continue
		}
		if err != nil || got != input {
			t.Errorf("AskForInput(%q) = %q, %v; want %q", input, got, err, input)
		}
	}
}

func TestAskForInputInvalidThenValid(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = w.WriteString("nope\ndata2\n"); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	stdin := os.Stdin
	defer func() { os.Stdin = stdin }()
	os.Stdin = r

	got, err := AskForInput("Prompt", []string{"data1", "data2"})
	if err != nil {
		t.Fatalf("AskForInput unexpected error = %v", err)
	}
	if got != "data2" {
		t.Errorf("AskForInput got = %v want = data2", got)
	}
}

func TestAskForInputStdinClosed(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	stdin := os.Stdin
	defer func() { os.Stdin = stdin }()
	os.Stdin = r

	got, err := AskForInput("Prompt", []string{"data1", "data2"})
	if err == nil {
		t.Fatalf("AskForInput error = nil, want an error; got %q", got)
	}
	if got != "" {
		t.Errorf("AskForInput got = %q on error, want an empty string", got)
	}
}

// func TestPrintToTableInStringFormat(t *testing.T) {
// 	want := NewGoldenFile(t, "PrintToTableInStringFormat.golden", fixturesDir).Load()
// 	got := PrintToTableInStringFormat([]string{"firstheader", "secondheader"}, [][]string{{"data1", "data2"}, {"data3", "data4"}})
// 	if got != want {
// 		t.Errorf("PrintToTableInStringFormat got = %v want = %v", got, want)
// 	}
// }

func TestCreateDefaultSpinner(t *testing.T) {
	// only checking for Suffix and FinalMSG
	got := CreateDefaultSpinner("suffix", "message")
	want := struct {
		Suffix   string
		FinalMsg string
	}{
		Suffix:   " suffix", // The leading space is intentional
		FinalMsg: "message\n",
	}
	if want.Suffix != got.Suffix {
		t.Errorf("CreateDefaultSpinner got = %v want = %v", got.Suffix, want.Suffix)
	}
	if want.FinalMsg != got.FinalMSG {
		t.Errorf("CreateDefaultSpinner got = %v want = %v", got.FinalMSG, want.FinalMsg)
	}
}

func TestContainsStringPrefix(t *testing.T) {
	tests := []struct {
		name  string
		slice []string
		str   string
		want  bool
	}{
		{
			name:  "str is present in the slice",
			slice: []string{"data1", "data2"},
			str:   "data2",
			want:  true,
		},
		{
			name:  "str is not present in the slice",
			slice: []string{"data1", "data2"},
			str:   "data3",
			want:  false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ContainsStringPrefix(tt.slice, tt.str)
			if got != tt.want {
				t.Errorf("ContainsStringPrefix got = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestValidId(t *testing.T) {
	const (
		idA = "dc76a1b2-0000-4000-8000-000000000001"
		idB = "d4e5f6a7-0000-4000-8000-000000000002"
		idC = "1a2b3c4d-0000-4000-8000-000000000003"
	)
	manyIDs := make([]string, 12)
	for i := range manyIDs {
		manyIDs[i] = fmt.Sprintf("e0000000-0000-4000-8000-0000000000%02d", i)
	}
	tests := []struct {
		name         string
		ids          []string
		input        string
		wantID       string
		wantIsID     bool
		wantErr      error
		wantErrText  string
		wantRequests int
	}{
		{
			name:         "given an exact ID when ValidId then that ID is returned",
			ids:          []string{idA, idB, idC},
			input:        idB,
			wantID:       idB,
			wantIsID:     true,
			wantRequests: 1,
		},
		{
			name:         "given a prefix of one ID when ValidId then the full ID is returned",
			ids:          []string{idA, idB, idC},
			input:        "dc",
			wantID:       idA,
			wantIsID:     true,
			wantRequests: 1,
		},
		{
			name:         "given a prefix of several IDs when ValidId then an ambiguity error lists them",
			ids:          []string{idA, idB, idC},
			input:        "d",
			wantErr:      ErrAmbiguousID("d", []string{idA, idB}),
			wantRequests: 1,
		},
		{
			name:         "given a prefix of more than 10 IDs when ValidId then the error lists only the first 10",
			ids:          manyIDs,
			input:        "e",
			wantErr:      ErrAmbiguousID("e", manyIDs),
			wantErrText:  `"e" matches 12 IDs, including: ` + strings.Join(manyIDs[:10], ", "),
			wantRequests: 1,
		},
		{
			name:         "given input matching no ID when ValidId then the input is returned unchanged",
			ids:          []string{idA, idB, idC},
			input:        "my-design",
			wantID:       "my-design",
			wantIsID:     false,
			wantRequests: 1,
		},
		{
			name:         "given an exact ID that is also a prefix of another ID when ValidId then the exact ID wins",
			ids:          []string{idA + "0", idA},
			input:        idA,
			wantID:       idA,
			wantIsID:     true,
			wantRequests: 1,
		},
		{
			name:         "given an empty ID list when ValidId then the input is returned unchanged",
			ids:          []string{},
			input:        "d",
			wantID:       "d",
			wantIsID:     false,
			wantRequests: 1,
		},
		{
			name:         "given empty input when ValidId then it is rejected without a request",
			ids:          []string{idA, idB, idC},
			input:        "",
			wantErr:      ErrInvalidArgument(errors.New("name or ID cannot be empty")),
			wantRequests: 0,
		},
		{
			name:         "given whitespace input when ValidId then it is rejected without a request",
			ids:          []string{idA, idB, idC},
			input:        "   ",
			wantErr:      ErrInvalidArgument(errors.New("name or ID cannot be empty")),
			wantRequests: 0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			requests := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests++
				if got := r.URL.Query().Get("pagesize"); got != "10000" {
					t.Errorf("GetID sent pagesize=%q, want %q", got, "10000")
				}
				patterns := make([]string, 0, len(tt.ids))
				for _, id := range tt.ids {
					patterns = append(patterns, fmt.Sprintf(`{"id":%q}`, id))
				}
				_, _ = fmt.Fprintf(w, `{"patterns":[%s]}`, strings.Join(patterns, ","))
			}))
			defer server.Close()
			setupAuthenticatedContext(t, server.URL)

			gotID, gotIsID, err := ValidId(server.URL, tt.input, "pattern")

			if tt.wantErr != nil {
				if err == nil {
					t.Fatalf("expected error %v, got nil", tt.wantErr)
				}
				AssertMeshkitErrorsEqual(t, err, tt.wantErr)
				if tt.wantErrText != "" && !strings.HasPrefix(err.Error(), tt.wantErrText+" | ") {
					t.Errorf("ValidId error = %q, want it to start with %q", err.Error(), tt.wantErrText)
				}
			} else {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if gotID != tt.wantID || gotIsID != tt.wantIsID {
					t.Errorf("ValidId got = (%q, %v), want (%q, %v)", gotID, gotIsID, tt.wantID, tt.wantIsID)
				}
			}
			if requests != tt.wantRequests {
				t.Errorf("ValidId made %d requests, want %d", requests, tt.wantRequests)
			}
		})
	}
}

func TestValidId_MultiPage(t *testing.T) {
	const (
		idA = "dc76a1b2-0000-4000-8000-000000000001"
		idB = "d4e5f6a7-0000-4000-8000-000000000002"
		idC = "1a2b3c4d-0000-4000-8000-000000000003"
		idD = "dc4e5f6a-0000-4000-8000-000000000004"
	)

	t.Run("ambiguous prefix split across pages is rejected", func(t *testing.T) {
		requests := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests++
			page := r.URL.Query().Get("page")
			w.Header().Set("Content-Type", "application/json")
			switch page {
			case "":
				_, _ = fmt.Fprintf(w, `{"patterns":[{"id":%q}],"totalCount":2}`, idA)
			case "1":
				_, _ = fmt.Fprintf(w, `{"patterns":[{"id":%q}],"totalCount":2}`, idD)
			default:
				_, _ = fmt.Fprintf(w, `{"patterns":[],"totalCount":2}`)
			}
		}))
		defer server.Close()
		setupAuthenticatedContext(t, server.URL)

		_, _, err := ValidId(server.URL, "dc", "pattern")
		if err == nil {
			t.Fatalf("expected ambiguity error, got nil")
		}
		AssertMeshkitErrorsEqual(t, err, ErrAmbiguousID("dc", []string{idA, idD}))
		if requests != 2 {
			t.Errorf("ValidId made %d requests, want 2", requests)
		}
	})

	t.Run("unique prefix on a later page is resolved", func(t *testing.T) {
		requests := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests++
			page := r.URL.Query().Get("page")
			w.Header().Set("Content-Type", "application/json")
			switch page {
			case "":
				_, _ = fmt.Fprintf(w, `{"patterns":[{"id":%q},{"id":%q}],"totalCount":3}`, idB, idC)
			case "1":
				_, _ = fmt.Fprintf(w, `{"patterns":[{"id":%q}],"totalCount":3}`, idA)
			default:
				_, _ = fmt.Fprintf(w, `{"patterns":[],"totalCount":3}`)
			}
		}))
		defer server.Close()
		setupAuthenticatedContext(t, server.URL)

		gotID, gotIsID, err := ValidId(server.URL, "dc", "pattern")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if gotID != idA || !gotIsID {
			t.Errorf("ValidId got = (%q, %v), want (%q, true)", gotID, gotIsID, idA)
		}
		if requests != 2 {
			t.Errorf("ValidId made %d requests, want 2", requests)
		}
	})

	t.Run("legacy total_count field triggers multi-page lookup", func(t *testing.T) {
		requests := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests++
			page := r.URL.Query().Get("page")
			w.Header().Set("Content-Type", "application/json")
			switch page {
			case "":
				_, _ = fmt.Fprintf(w, `{"patterns":[{"id":%q}],"total_count":2}`, idA)
			case "1":
				_, _ = fmt.Fprintf(w, `{"patterns":[{"id":%q}],"total_count":2}`, idD)
			default:
				_, _ = fmt.Fprintf(w, `{"patterns":[],"total_count":2}`)
			}
		}))
		defer server.Close()
		setupAuthenticatedContext(t, server.URL)

		_, _, err := ValidId(server.URL, "dc", "pattern")
		if err == nil {
			t.Fatalf("expected ambiguity error, got nil")
		}
		AssertMeshkitErrorsEqual(t, err, ErrAmbiguousID("dc", []string{idA, idD}))
		if requests != 2 {
			t.Errorf("ValidId made %d requests, want 2", requests)
		}
	})

	t.Run("single page complete when totalCount matches items", func(t *testing.T) {
		requests := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests++
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"patterns":[{"id":%q},{"id":%q}],"totalCount":2}`, idA, idB)
		}))
		defer server.Close()
		setupAuthenticatedContext(t, server.URL)

		gotID, gotIsID, err := ValidId(server.URL, "dc", "pattern")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if gotID != idA || !gotIsID {
			t.Errorf("ValidId got = (%q, %v), want (%q, true)", gotID, gotIsID, idA)
		}
		if requests != 1 {
			t.Errorf("ValidId made %d requests, want 1", requests)
		}
	})

	t.Run("server without totalCount paginates until a non-full page", func(t *testing.T) {
		requests := 0
		manyIDs := make([]string, 10000)
		for i := range manyIDs {
			manyIDs[i] = fmt.Sprintf("10000000-0000-4000-8000-%012d", i)
		}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests++
			page := r.URL.Query().Get("page")
			w.Header().Set("Content-Type", "application/json")
			switch page {
			case "":
				patterns := make([]string, len(manyIDs))
				for i, id := range manyIDs {
					patterns[i] = fmt.Sprintf(`{"id":%q}`, id)
				}
				_, _ = fmt.Fprintf(w, `{"patterns":[%s]}`, strings.Join(patterns, ","))
			case "1":
				_, _ = fmt.Fprintf(w, `{"patterns":[{"id":%q}]}`, idA)
			default:
				_, _ = fmt.Fprintf(w, `{"patterns":[]}`)
			}
		}))
		defer server.Close()
		setupAuthenticatedContext(t, server.URL)

		gotID, gotIsID, err := ValidId(server.URL, "dc", "pattern")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if gotID != idA || !gotIsID {
			t.Errorf("ValidId got = (%q, %v), want (%q, true)", gotID, gotIsID, idA)
		}
		if requests != 2 {
			t.Errorf("ValidId made %d requests, want 2", requests)
		}
	})

	t.Run("full page with a malformed entry still paginates", func(t *testing.T) {
		requests := 0
		manyIDs := make([]string, 9999)
		for i := range manyIDs {
			manyIDs[i] = fmt.Sprintf("10000000-0000-4000-8000-%012d", i)
		}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests++
			page := r.URL.Query().Get("page")
			w.Header().Set("Content-Type", "application/json")
			switch page {
			case "":
				patterns := make([]string, len(manyIDs))
				for i, id := range manyIDs {
					patterns[i] = fmt.Sprintf(`{"id":%q}`, id)
				}
				patterns = append(patterns, `{"name":"entry without an id"}`)
				_, _ = fmt.Fprintf(w, `{"patterns":[%s]}`, strings.Join(patterns, ","))
			case "1":
				_, _ = fmt.Fprintf(w, `{"patterns":[{"id":%q}]}`, idA)
			default:
				_, _ = fmt.Fprintf(w, `{"patterns":[]}`)
			}
		}))
		defer server.Close()
		setupAuthenticatedContext(t, server.URL)

		gotID, gotIsID, err := ValidId(server.URL, "dc", "pattern")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if gotID != idA || !gotIsID {
			t.Errorf("ValidId got = (%q, %v), want (%q, true)", gotID, gotIsID, idA)
		}
		if requests != 2 {
			t.Errorf("ValidId made %d requests, want 2", requests)
		}
	})
}

func TestGetID_Pagination(t *testing.T) {
	const (
		id1 = "11111111-0000-4000-8000-000000000001"
		id2 = "22222222-0000-4000-8000-000000000002"
		id3 = "33333333-0000-4000-8000-000000000003"
	)

	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		page := r.URL.Query().Get("page")
		w.Header().Set("Content-Type", "application/json")
		switch page {
		case "":
			_, _ = fmt.Fprintf(w, `{"patterns":[{"id":%q},{"id":%q}],"totalCount":3}`, id1, id2)
		case "1":
			_, _ = fmt.Fprintf(w, `{"patterns":[{"id":%q}],"totalCount":3}`, id3)
		default:
			_, _ = fmt.Fprintf(w, `{"patterns":[],"totalCount":3}`)
		}
	}))
	defer server.Close()
	setupAuthenticatedContext(t, server.URL)

	ids, err := GetID(server.URL, "pattern")
	if err != nil {
		t.Fatalf("GetID returned unexpected error: %v", err)
	}
	wantIDs := []string{id1, id2, id3}
	if !reflect.DeepEqual(ids, wantIDs) {
		t.Errorf("GetID = %v, want %v", ids, wantIDs)
	}
	if requests != 2 {
		t.Errorf("GetID made %d requests, want 2", requests)
	}
}

func TestGetID_PageLimitReturnsError(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"patterns":[{"id":"11111111-0000-4000-8000-%012d"}],"totalCount":600000}`, requests)
	}))
	defer server.Close()
	setupAuthenticatedContext(t, server.URL)

	_, err := GetID(server.URL, "pattern")
	if err == nil {
		t.Fatalf("expected incomplete-lookup error, got nil")
	}
	AssertMeshkitErrorsEqual(t, err, ErrIDLookupIncomplete(600000, 50))
	if requests != 50 {
		t.Errorf("GetID made %d requests, want 50", requests)
	}
}

func TestGetID_DeduplicatesIDs(t *testing.T) {
	const (
		id1 = "11111111-0000-4000-8000-000000000001"
		id2 = "22222222-0000-4000-8000-000000000002"
		id3 = "33333333-0000-4000-8000-000000000003"
	)

	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		page := r.URL.Query().Get("page")
		w.Header().Set("Content-Type", "application/json")
		switch page {
		case "":
			_, _ = fmt.Fprintf(w, `{"patterns":[{"id":%q},{"id":%q}],"totalCount":3}`, id1, id2)
		case "1":
			_, _ = fmt.Fprintf(w, `{"patterns":[{"id":%q},{"id":%q}],"totalCount":3}`, id2, id3)
		default:
			_, _ = fmt.Fprintf(w, `{"patterns":[],"totalCount":3}`)
		}
	}))
	defer server.Close()
	setupAuthenticatedContext(t, server.URL)

	ids, err := GetID(server.URL, "pattern")
	if err != nil {
		t.Fatalf("GetID returned unexpected error: %v", err)
	}
	wantIDs := []string{id1, id2, id3}
	if !reflect.DeepEqual(ids, wantIDs) {
		t.Errorf("GetID = %v, want %v", ids, wantIDs)
	}
	if requests != 2 {
		t.Errorf("GetID made %d requests, want 2", requests)
	}
}

func TestGetID_PreservesTotalWhenLaterPageOmitsCount(t *testing.T) {
	const (
		id1 = "11111111-0000-4000-8000-000000000001"
		id2 = "22222222-0000-4000-8000-000000000002"
	)

	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		page := r.URL.Query().Get("page")
		w.Header().Set("Content-Type", "application/json")
		switch page {
		case "":
			_, _ = fmt.Fprintf(w, `{"patterns":[{"id":%q}],"totalCount":3}`, id1)
		case "1":
			_, _ = fmt.Fprintf(w, `{"patterns":[{"id":%q}]}`, id2)
		default:
			_, _ = fmt.Fprintf(w, `{"patterns":[]}`)
		}
	}))
	defer server.Close()
	setupAuthenticatedContext(t, server.URL)

	_, err := GetID(server.URL, "pattern")
	if err == nil {
		t.Fatalf("expected incomplete-lookup error, got nil")
	}
	AssertMeshkitErrorsEqual(t, err, ErrIDLookupIncomplete(3, 2))
	if requests != 3 {
		t.Errorf("GetID made %d requests, want 3", requests)
	}
}

// fullPagePatternIDs returns a comma-separated list of pageSize unique pattern
// IDs for the given zero-based page, so a test server can serve a full page.
func fullPagePatternIDs(page, pageSize int) string {
	var b strings.Builder
	for i := 0; i < pageSize; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `{"id":"11111111-0000-4000-8000-%012d"}`, page*pageSize+i)
	}
	return b.String()
}

func TestGetID_PageLimitWithoutTotalReturnsError(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"patterns":[%s]}`, fullPagePatternIDs(page, 10000))
	}))
	defer server.Close()
	setupAuthenticatedContext(t, server.URL)

	_, err := GetID(server.URL, "pattern")
	if err == nil {
		t.Fatalf("expected page-limit error, got nil")
	}
	AssertMeshkitErrorsEqual(t, err, ErrIDLookupPageLimit(500000))
	if requests != 50 {
		t.Errorf("GetID made %d requests, want 50", requests)
	}
}

func TestValidId_PageLimitWithoutTotalReturnsError(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"patterns":[%s]}`, fullPagePatternIDs(page, 10000))
	}))
	defer server.Close()
	setupAuthenticatedContext(t, server.URL)

	_, _, err := ValidId(server.URL, "11111111", "pattern")
	if err == nil {
		t.Fatalf("expected page-limit error, got nil")
	}
	AssertMeshkitErrorsEqual(t, err, ErrIDLookupPageLimit(500000))
	if requests != 50 {
		t.Errorf("ValidId made %d requests, want 50", requests)
	}
}

func TestSetOverrideValues(t *testing.T) {
	testChannel := "testChannel"

	tests := []struct {
		name                string
		ctx                 *config.Context
		mesheryImageVersion string
		customCallbackURL   string
		customProviderURL   string
		want                map[string]interface{}
	}{
		{
			name: "Context contains no components and no meshery image version",
			ctx: &config.Context{
				Components: nil,
				Channel:    testChannel,
			},
			mesheryImageVersion: "",
			want: map[string]interface{}{
				"meshery-istio": map[string]interface{}{
					"enabled": false,
				},
				"meshery-cilium": map[string]interface{}{
					"enabled": false,
				},
				"meshery-linkerd": map[string]interface{}{
					"enabled": false,
				},
				"meshery-consul": map[string]interface{}{
					"enabled": false,
				},
				"meshery-kuma": map[string]interface{}{
					"enabled": false,
				},
				"meshery-nsm": map[string]interface{}{
					"enabled": false,
				},
				"meshery-traefik-mesh": map[string]interface{}{
					"enabled": false,
				},
				"image": map[string]interface{}{
					"tag": testChannel + "-",
				},
			},
		},
		{
			name: "Context contains part of all available components and meshery image version",
			ctx: &config.Context{
				Components: []string{"meshery-istio", "meshery-nsm"},
				Channel:    testChannel,
			},
			mesheryImageVersion: "testImageVersion",
			want: map[string]interface{}{
				"meshery-istio": map[string]interface{}{
					"enabled": true,
				},
				"meshery-cilium": map[string]interface{}{
					"enabled": false,
				},
				"meshery-linkerd": map[string]interface{}{
					"enabled": false,
				},
				"meshery-consul": map[string]interface{}{
					"enabled": false,
				},
				"meshery-kuma": map[string]interface{}{
					"enabled": false,
				},
				"meshery-nsm": map[string]interface{}{
					"enabled": true,
				},
				"meshery-traefik-mesh": map[string]interface{}{
					"enabled": false,
				},
				"image": map[string]interface{}{
					"tag": testChannel + "-testImageVersion",
				},
			},
		},
		{
			name: "Context contains all available components and meshery image version",
			ctx: &config.Context{
				Components: []string{"meshery-istio", "meshery-linkerd", "meshery-consul", "meshery-kuma",
					"meshery-nsm", "meshery-traefik-mesh", "meshery-cilium"},
				Channel: testChannel,
			},
			mesheryImageVersion: "testImageVersion",
			want: map[string]interface{}{
				"meshery-istio": map[string]interface{}{
					"enabled": true,
				},
				"meshery-cilium": map[string]interface{}{
					"enabled": true,
				},
				"meshery-linkerd": map[string]interface{}{
					"enabled": true,
				},
				"meshery-consul": map[string]interface{}{
					"enabled": true,
				},
				"meshery-kuma": map[string]interface{}{
					"enabled": true,
				},
				"meshery-nsm": map[string]interface{}{
					"enabled": true,
				},
				"meshery-traefik-mesh": map[string]interface{}{
					"enabled": true,
				},
				"image": map[string]interface{}{
					"tag": testChannel + "-testImageVersion",
				},
			},
		},
		{
			name: "Context contains custom env variables and disabled operator and provider, custom callback url and provider url is specified, for a chart that does not quote env values",
			ctx: &config.Context{
				Components: nil,
				Channel:    testChannel,
				Operator:   "disabled",
				Provider:   "Custom",
				EnvVars: map[string]any{
					"debug":                            "0",
					"playground":                       true,
					"meshsync_default_deployment_mode": "embedded",
					"custom_var_int":                   1,
					"custom_var_int_string":            "1",
					"custom_var_bool":                  true,
					"custom_var_bool_string":           "true",
				},
			},
			customCallbackURL:   "http://localhost:9081/api/system/oauth/callback",
			customProviderURL:   "http://localhost:9876",
			mesheryImageVersion: "v1.0.87",
			want: map[string]interface{}{
				"meshery-istio": map[string]interface{}{
					"enabled": false,
				},
				"meshery-cilium": map[string]interface{}{
					"enabled": false,
				},
				"meshery-linkerd": map[string]interface{}{
					"enabled": false,
				},
				"meshery-consul": map[string]interface{}{
					"enabled": false,
				},
				"meshery-kuma": map[string]interface{}{
					"enabled": false,
				},
				"meshery-nsm": map[string]interface{}{
					"enabled": false,
				},
				"meshery-traefik-mesh": map[string]interface{}{
					"enabled": false,
				},
				"image": map[string]interface{}{
					"tag": testChannel + "-v1.0.87",
				},
				// charts before v1.0.88 write env values unquoted, so numeric and
				// bool values must go as strings in quotes or helm fails to unmarshal them
				"env": map[string]any{
					"DISABLE_OPERATOR":                 "\"true\"",
					constants.ProviderENV:              "Custom",
					constants.CallbackURLENV:           "http://localhost:9081/api/system/oauth/callback",
					constants.ProviderURLsENV:          "http://localhost:9876",
					"DEBUG":                            "\"0\"",
					"PLAYGROUND":                       "\"true\"",
					"MESHSYNC_DEFAULT_DEPLOYMENT_MODE": "embedded",
					"CUSTOM_VAR_INT":                   "\"1\"",
					"CUSTOM_VAR_INT_STRING":            "\"1\"",
					"CUSTOM_VAR_BOOL":                  "\"true\"",
					"CUSTOM_VAR_BOOL_STRING":           "\"true\"",
				},
			},
		},
	}

	for _, tt := range tests {
		got := SetOverrideValues(tt.ctx, tt.mesheryImageVersion, tt.customCallbackURL, tt.customProviderURL)
		eq := reflect.DeepEqual(got, tt.want)
		if !eq {
			t.Errorf("SetOverrideValues %s got = %v want = %v", tt.name, got, tt.want)
		}
	}
}

// MockClient implements the client interface for testing
type MockClient struct {
	GetKubeConfigFunc func() (*api.Config, error)
}

// GetKubeConfig implements the method from meshkitkube.Client interface
func (m *MockClient) GetKubeConfig() (*api.Config, error) {
	if m.GetKubeConfigFunc != nil {
		return m.GetKubeConfigFunc()
	}
	return nil, fmt.Errorf("GetKubeConfig not implemented")
}

func getCurrentK8sContextForTest(client *MockClient) (string, error) {
	if client == nil {
		return "", fmt.Errorf("kubernetes client is nil")
	}
	config, err := client.GetKubeConfig()
	if err != nil {
		return "", err
	}
	return config.CurrentContext, nil
}

func TestGetCurrentK8sContext(t *testing.T) {
	tests := []struct {
		name          string
		client        *MockClient
		wantContext   string
		wantErrString string
	}{
		{
			name:          "nil client",
			client:        nil,
			wantContext:   "",
			wantErrString: "kubernetes client is nil",
		},
		{
			name: "client returns error",
			client: &MockClient{
				GetKubeConfigFunc: func() (*api.Config, error) {
					return nil, fmt.Errorf("test error")
				},
			},
			wantContext:   "",
			wantErrString: "test error",
		},
		{
			name: "successful context retrieval",
			client: &MockClient{
				GetKubeConfigFunc: func() (*api.Config, error) {
					return &api.Config{
						CurrentContext: "minikube",
					}, nil
				},
			},
			wantContext:   "minikube",
			wantErrString: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			context, err := getCurrentK8sContextForTest(tt.client)

			// Check context
			if context != tt.wantContext {
				t.Errorf("getCurrentK8sContextForTest() context = %v, want %v", context, tt.wantContext)
			}

			// Check error
			if tt.wantErrString == "" {
				if err != nil {
					t.Errorf("getCurrentK8sContextForTest() error = %v, want nil", err)
				}
			} else {
				if err == nil {
					t.Errorf("getCurrentK8sContextForTest() error = nil, want error containing %v", tt.wantErrString)
				} else if !strings.Contains(err.Error(), tt.wantErrString) {
					t.Errorf("getCurrentK8sContextForTest() error = %v, want error containing %v", err.Error(), tt.wantErrString)
				}
			}
		})
	}
}

func TestIsValidSubcommand(t *testing.T) {
	available := []*cobra.Command{
		{Use: "apply"},
		{Use: "profile [profile-name]", Aliases: []string{"prof"}},
	}

	tests := []struct {
		name      string
		available []*cobra.Command
		sub       string
		want      bool
	}{
		{
			name:      "empty string is rejected with uninvoked subcommands",
			available: available,
			sub:       "",
			want:      false,
		},
		{
			name:      "empty string is rejected with empty Use command",
			available: []*cobra.Command{{}},
			sub:       "",
			want:      false,
		},
		{
			name:      "valid command name matches",
			available: available,
			sub:       "apply",
			want:      true,
		},
		{
			name:      "command name extracted from usage string matches",
			available: available,
			sub:       "profile",
			want:      true,
		},
		{
			name:      "command alias matches",
			available: available,
			sub:       "prof",
			want:      true,
		},
		{
			name:      "unknown command is rejected",
			available: available,
			sub:       "invalid",
			want:      false,
		},
		{
			name:      "whitespace command is rejected",
			available: available,
			sub:       "   ",
			want:      false,
		},
		{
			name:      "nil command entry is ignored",
			available: []*cobra.Command{nil, {Use: "apply"}},
			sub:       "apply",
			want:      true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsValidSubcommand(tt.available, tt.sub); got != tt.want {
				t.Errorf("IsValidSubcommand(%q) = %v, want %v", tt.sub, got, tt.want)
			}
		})
	}
}

// TestSubcommandNames pins the contract that makes an "invalid subcommand"
// message self-maintaining: the advertised list is derived from the same slice
// the command validates against, so adding a subcommand cannot leave the error
// message advertising a stale set.
func TestSubcommandNames(t *testing.T) {
	tests := []struct {
		name      string
		available []*cobra.Command
		expected  string
	}{
		{
			name:      "no subcommands",
			available: nil,
			expected:  "",
		},
		{
			name:      "single subcommand",
			available: []*cobra.Command{{Use: "view"}},
			expected:  "view",
		},
		{
			name: "names are sorted, not declaration-ordered",
			available: []*cobra.Command{
				{Use: "view"}, {Use: "generate"}, {Use: "list"}, {Use: "search"},
			},
			expected: "generate, list, search, view",
		},
		{
			name:      "usage line is reduced to the command name",
			available: []*cobra.Command{{Use: "view [model-name]"}, {Use: "list [flags]"}},
			expected:  "list, view",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := SubcommandNames(tt.available); got != tt.expected {
				t.Errorf("SubcommandNames() = %q, want %q", got, tt.expected)
			}
		})
	}
}

// TestTrimFileExtension checks that only the final extension is removed.
// Regression test: strings.Trim(name, ext) strips a character set from both
// ends, turning "my-app.yaml" into "-app". Use strings.TrimSuffix instead.
func TestTrimFileExtension(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"leading chars match extension", "my-app.yaml", "my-app"},
		{"mostly extension letters", "mail.yaml", "mail"},
		{"json extension", "sample.json", "sample"},
		{"multiple dots", "app.v2.yaml", "app.v2"},
		{"no extension", "Test Design", "Test Design"},
		{"empty name", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := TrimFileExtension(tt.in); got != tt.want {
				t.Errorf("TrimFileExtension(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestSanitizeFileName(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"standard name without special characters", "kubernetes", "kubernetes"},
		{"name with spaces", "Kubernetes Manifest", "Kubernetes_Manifest"},
		{"name with path separators", "org/repo\\sub", "org_repo_sub"},
		{"name with colon and question mark", "model:v1.0?query", "model_v1.0_query"},
		{"name with wildcard asterisk", "filter*test", "filter_test"},
		{"name with quotes, angle brackets and pipe", `<tag|"test">|value`, "_tag__test___value"},
		{"name with control chars", "name\twith\nnewlines", "name_with_newlines"},
		{"name with embedded NUL", "model\x00with\x00nul", "model_with_nul"},
		{"name with unlisted control character", "a\u001fb", "a_b"},
		{"name with escape and bell control chars", "alert\x07and\x1bescape", "alert_and_escape"},
		{"name with leading and trailing whitespace", "   Kubernetes Manifest   ", "Kubernetes_Manifest"},
		{"empty string", "", ""},
		{"whitespace only", "     ", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := SanitizeFileName(tt.in); got != tt.want {
				t.Errorf("SanitizeFileName(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestUploadFileWithParams(t *testing.T) {
	origToken := TokenFlag
	defer func() { TokenFlag = origToken }()
	TokenFlag = GetToken(t)

	tmpDir := t.TempDir()
	sampleFile := filepath.Join(tmpDir, "sample.txt")
	err := os.WriteFile(sampleFile, []byte("sample content for upload"), 0o600)
	if err != nil {
		t.Fatalf("failed to create temp file: %v", err)
	}

	params := map[string]string{
		"token": "valid-token",
		"org":   "meshery",
	}

	req, err := UploadFileWithParams("http://localhost:9081/api/upload", params, "file", sampleFile)
	if err != nil {
		t.Fatalf("UploadFileWithParams returned unexpected error: %v", err)
	}
	if req == nil {
		t.Fatal("UploadFileWithParams returned nil request")
	}
	if req.Method != http.MethodPost {
		t.Errorf("expected POST method, got %s", req.Method)
	}
	if !strings.HasPrefix(req.Header.Get("Content-Type"), "multipart/form-data") {
		t.Errorf("expected multipart/form-data content type, got %s", req.Header.Get("Content-Type"))
	}

	nonExistent := filepath.Join(tmpDir, "does-not-exist.txt")
	_, err = UploadFileWithParams("http://localhost:9081/api/upload", params, "file", nonExistent)
	if err == nil {
		t.Error("expected error for non-existent file, got nil")
	}
}

func TestDeleteConfiguration_BodyClosed(t *testing.T) {
	_ = SetupMeshkitLoggerTesting(t, false)

	t.Run("closes body on success", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprint(w, `{"status":"deleted"}`)
		}))
		defer server.Close()
		setupAuthenticatedContext(t, server.URL)
		transport := installTrackingTransport(t)
		if err := DeleteConfiguration(server.URL, "test-id", "pattern"); err != nil {
			t.Fatalf("expected no error, got: %v", err)
		}
		assertBodyClosed(t, transport, "expected response body to be closed on delete configuration")
	})

	t.Run("non-200 status returns error and closes body", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			_, _ = fmt.Fprint(w, `{"error":"not found"}`)
		}))
		defer server.Close()
		setupAuthenticatedContext(t, server.URL)
		transport := installTrackingTransport(t)
		err := DeleteConfiguration(server.URL, "test-id", "pattern")
		if err == nil {
			t.Fatal("expected error on non-200 response, got nil")
		}
		assertBodyClosed(t, transport, "expected response body to be closed on non-200 response")
	})

	// MakeRequest already turns 4xx/5xx responses into errors, so only the
	// statuses it treats as success (201/204) reach DeleteConfiguration's own
	// status check. 204 No Content is the canonical success answer for DELETE,
	// so it must succeed and still close the body.
	t.Run("204 status succeeds and closes body", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}))
		defer server.Close()
		setupAuthenticatedContext(t, server.URL)
		transport := installTrackingTransport(t)
		err := DeleteConfiguration(server.URL, "test-id", "pattern")
		if err != nil {
			t.Fatalf("expected no error on 204 response, got: %v", err)
		}
		assertBodyClosed(t, transport, "expected response body to be closed on 204 response")
	})
}

func TestParseURLGithub(t *testing.T) {
	tests := []struct {
		name         string
		url          string
		wantRepoURL  string
		wantFilePath string
		wantErr      bool
		wantErrMsg   string // defaults to "only github urls are supported"
	}{
		{
			name:         "standard github blob URL",
			url:          "https://github.com/meshery/meshery/blob/master/design.yaml",
			wantRepoURL:  "https://github.com/meshery/meshery/master",
			wantFilePath: "design.yaml",
		},
		{
			name:         "github blob URL with explicit default HTTPS port 443",
			url:          "https://github.com:443/meshery/meshery/blob/master/design.yaml",
			wantRepoURL:  "https://github.com/meshery/meshery/master",
			wantFilePath: "design.yaml",
		},
		{
			name:         "raw github URL",
			url:          "https://raw.githubusercontent.com/meshery/meshery/master/design.yaml",
			wantRepoURL:  "https://raw.githubusercontent.com/meshery/meshery/master/design.yaml",
			wantFilePath: "",
		},
		{
			name:         "raw github URL with explicit default HTTPS port 443",
			url:          "https://raw.githubusercontent.com:443/meshery/meshery/master/design.yaml",
			wantRepoURL:  "https://raw.githubusercontent.com/meshery/meshery/master/design.yaml",
			wantFilePath: "",
		},
		{
			name:         "github blob URL keeps a directory named blob in the file path",
			url:          "https://github.com/org/repo/blob/main/blob/design.yaml",
			wantRepoURL:  "https://github.com/org/repo/main",
			wantFilePath: "blob/design.yaml",
		},
		{
			name:         "github raw link form drops only the raw marker",
			url:          "https://github.com/org/repo/raw/main/designs/design.yaml",
			wantRepoURL:  "https://github.com/org/repo/main",
			wantFilePath: "designs/design.yaml",
		},
		{
			name:         "github raw link form keeps a deeper directory named blob",
			url:          "https://github.com/org/repo/raw/main/blob/design.yaml",
			wantRepoURL:  "https://github.com/org/repo/main",
			wantFilePath: "blob/design.yaml",
		},
		{
			name:         "github URL with a raw ref and a root file keeps raw as the ref",
			url:          "https://github.com/org/repo/raw/design.yaml",
			wantRepoURL:  "https://github.com/org/repo/raw",
			wantFilePath: "design.yaml",
		},
		{
			name:       "github blob URL with no file after the ref is rejected",
			url:        "https://github.com/org/repo/blob/main",
			wantErr:    true,
			wantErrMsg: "failed to retrieve file from URL",
		},
		{
			name:         "raw github URL keeps a directory named blob",
			url:          "https://raw.githubusercontent.com/org/repo/main/blob/design.yaml",
			wantRepoURL:  "https://raw.githubusercontent.com/org/repo/main/blob/design.yaml",
			wantFilePath: "",
		},
		{
			name:    "github URL with non-default port is rejected",
			url:     "https://github.com:8443/meshery/meshery/blob/master/design.yaml",
			wantErr: true,
		},
		{
			name:    "http github URL with port 443 is rejected",
			url:     "http://github.com:443/meshery/meshery/blob/master/design.yaml",
			wantErr: true,
		},
		{
			name:    "non-github URL is rejected",
			url:     "https://example.com/meshery/meshery/blob/master/design.yaml",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repoURL, filePath, err := ParseURLGithub(tt.url)
			if tt.wantErr {
				assert.Error(t, err)
				wantErrMsg := tt.wantErrMsg
				if wantErrMsg == "" {
					wantErrMsg = "only github urls are supported"
				}
				assert.Contains(t, err.Error(), wantErrMsg)
				return
			}
			assert.NoError(t, err)
			assert.Equal(t, tt.wantRepoURL, repoURL)
			assert.Equal(t, tt.wantFilePath, filePath)
		})
	}
}

// TestTrimKnownExtension checks that only a listed file suffix is removed, so a
// display name that merely contains a dot is not cut.
func TestTrimKnownExtension(t *testing.T) {
	exts := []string{".yaml", ".yml", ".json"}
	tests := []struct{ in, want string }{
		{"nginx.yaml", "nginx"},
		{"nginx.yml", "nginx"},
		{"design.json", "design"},
		{"Design.YAML", "Design"},
		{"istio-1.20", "istio-1.20"},
		{"app.v2", "app.v2"},
		{"my.design", "my.design"},
		{"archive.tar.yaml", "archive.tar"},
		{"no-extension", "no-extension"},
		{".yaml", ""},
		{"", ""},
	}
	for _, tt := range tests {
		if got := TrimKnownExtension(tt.in, exts...); got != tt.want {
			t.Errorf("TrimKnownExtension(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestChartQuotesEnvValues(t *testing.T) {
	for version, want := range map[string]bool{
		"":             true,
		"latest":       true,
		"v1.0.88":      true,
		"v1.1.0":       true,
		"1.0.88":       true,
		"v1.0.87":      false,
		"v0.8.10":      false,
		"edge":         true,
		"v1.0.88-rc.1": true,
		"v1.0.87-rc.1": false,
	} {
		if got := chartQuotesEnvValues(version); got != want {
			t.Errorf("chartQuotesEnvValues(%q) = %v, want %v", version, got, want)
		}
	}
}

// The chart in this repository quotes env values, as published charts do from
// v1.0.88. Rendering it with the values system start sends must give the pod
// the values as written, not wrapped in a second pair of quotes.
func TestSetOverrideValuesRenderWithQuotingChart(t *testing.T) {
	ch, err := loader.Load(filepath.Join("..", "..", "..", "install", "kubernetes", "helm", "meshery"))
	require.NoError(t, err)
	ctx := &config.Context{
		Channel:  "stable",
		Operator: "disabled",
		EnvVars:  map[string]any{"playground": true, "port": 8080},
	}

	values, err := chartutil.ToRenderValues(ch, SetOverrideValues(ctx, "latest", "", ""), chartutil.ReleaseOptions{Name: "meshery", Namespace: "meshery"}, chartutil.DefaultCapabilities)
	require.NoError(t, err)
	rendered, err := engine.Render(ch, values)
	require.NoError(t, err, "the chart refused the values, e.g. a quoted PORT that int turns into 0")

	var deployment appsv1.Deployment
	require.NoError(t, yaml.Unmarshal([]byte(rendered["meshery/templates/deployment.yaml"]), &deployment))
	env := map[string]string{}
	for _, e := range deployment.Spec.Template.Spec.Containers[0].Env {
		env[e.Name] = e.Value
	}
	assert.Equal(t, "true", env["DISABLE_OPERATOR"])
	assert.Equal(t, "true", env["PLAYGROUND"])
	assert.Equal(t, "8080", env["PORT"])
}

func TestMapGet(t *testing.T) {
	sampleMap := map[string]interface{}{
		"name": "meshery",
		"nested": map[string]interface{}{
			"version": "v1",
		},
		"items": []interface{}{
			map[string]interface{}{
				"id": "item-0",
			},
			map[string]interface{}{
				"id": "item-1",
			},
		},
		"typed_items": []map[string]interface{}{
			{
				"name": "first",
			},
			{
				"name": "second",
			},
		},
		"scalar": "a-string-value",
	}

	tests := []struct {
		name    string
		mp      map[string]interface{}
		keys    []string
		wantVal interface{}
		wantOk  bool
	}{
		{
			name:    "nil map",
			mp:      nil,
			keys:    []string{"name"},
			wantVal: nil,
			wantOk:  false,
		},
		{
			name:    "empty key returns map",
			mp:      sampleMap,
			keys:    []string{},
			wantVal: sampleMap,
			wantOk:  true,
		},
		{
			name:    "top-level existing key",
			mp:      sampleMap,
			keys:    []string{"name"},
			wantVal: "meshery",
			wantOk:  true,
		},
		{
			name:    "top-level non-existing key",
			mp:      sampleMap,
			keys:    []string{"missing"},
			wantVal: nil,
			wantOk:  false,
		},
		{
			name:    "nested map traversal",
			mp:      sampleMap,
			keys:    []string{"nested", "version"},
			wantVal: "v1",
			wantOk:  true,
		},
		{
			name:    "slice of interface traversal",
			mp:      sampleMap,
			keys:    []string{"items", "0", "id"},
			wantVal: "item-0",
			wantOk:  true,
		},
		{
			name:    "slice of map traversal",
			mp:      sampleMap,
			keys:    []string{"typed_items", "1", "name"},
			wantVal: "second",
			wantOk:  true,
		},
		{
			name:    "negative index in slice of interface does not panic",
			mp:      sampleMap,
			keys:    []string{"items", "-1", "id"},
			wantVal: sampleMap,
			wantOk:  false,
		},
		{
			name:    "negative index in slice of map does not panic",
			mp:      sampleMap,
			keys:    []string{"typed_items", "-1", "name"},
			wantVal: sampleMap,
			wantOk:  false,
		},
		{
			name:    "out of bounds index in slice of interface",
			mp:      sampleMap,
			keys:    []string{"items", "99", "id"},
			wantVal: sampleMap,
			wantOk:  false,
		},
		{
			name:    "out of bounds index in slice of map",
			mp:      sampleMap,
			keys:    []string{"typed_items", "99", "name"},
			wantVal: sampleMap,
			wantOk:  false,
		},
		{
			name:    "non-numeric slice index",
			mp:      sampleMap,
			keys:    []string{"items", "not-a-number", "id"},
			wantVal: sampleMap,
			wantOk:  false,
		},
		{
			name:    "traversal past scalar value returns nil false",
			mp:      sampleMap,
			keys:    []string{"scalar", "deeper"},
			wantVal: nil,
			wantOk:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotVal, gotOk := MapGet(tt.mp, tt.keys...)
			if gotOk != tt.wantOk {
				t.Errorf("MapGet() ok = %v, wantOk %v", gotOk, tt.wantOk)
			}
			if !reflect.DeepEqual(gotVal, tt.wantVal) {
				t.Errorf("MapGet() val = %v, wantVal %v", gotVal, tt.wantVal)
			}
		})
	}
}

func TestMapSet(t *testing.T) {
	t.Run("basic and nested map set", func(t *testing.T) {
		mp := map[string]interface{}{
			"nested": map[string]interface{}{
				"key": "old",
			},
		}
		MapSet(mp, "new", "nested", "key")
		val, ok := MapGet(mp, "nested", "key")
		if !ok || val != "new" {
			t.Errorf("expected 'new', got %v (ok: %v)", val, ok)
		}
	})

	t.Run("slice of interface valid and negative index", func(t *testing.T) {
		mp := map[string]interface{}{
			"items": []interface{}{
				map[string]interface{}{"val": "a"},
				map[string]interface{}{"val": "b"},
			},
		}
		// Valid index set
		MapSet(mp, "updated", "items", "0", "val")
		val, ok := MapGet(mp, "items", "0", "val")
		if !ok || val != "updated" {
			t.Errorf("expected 'updated', got %v (ok: %v)", val, ok)
		}

		// Negative index should not panic
		MapSet(mp, "ignored", "items", "-1", "val")
		// Out of bounds index should not panic
		MapSet(mp, "ignored", "items", "10", "val")
	})

	t.Run("slice of map valid and negative index", func(t *testing.T) {
		mp := map[string]interface{}{
			"typed": []map[string]interface{}{
				{"val": "x"},
			},
		}
		// Valid index set
		MapSet(mp, "y", "typed", "0", "val")
		val, ok := MapGet(mp, "typed", "0", "val")
		if !ok || val != "y" {
			t.Errorf("expected 'y', got %v (ok: %v)", val, ok)
		}

		// Negative index should not panic
		MapSet(mp, "ignored", "typed", "-1", "val")
		// Out of bounds index should not panic
		MapSet(mp, "ignored", "typed", "5", "val")
	})
}
