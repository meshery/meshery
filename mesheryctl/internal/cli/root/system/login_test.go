// Copyright Meshery Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package system

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
)

const existingAuth = `{"meshery-provider":"Meshery","token":"EXISTING-VALID-TOKEN"}`

// setupLoginEnv points the current context at a fake Meshery Server whose
// /api/token endpoint is served by tokenHandler, and the context's token at a
// private file. It returns the token file path, the log buffer and a counter
// of requests that reached the redirect target.
func setupLoginEnv(t *testing.T, tokenHandler http.HandlerFunc, authContent string, authMode os.FileMode) (string, *bytes.Buffer, *atomic.Int32) {
	t.Helper()
	setupContextTestEnv(t)
	logs := utils.SetupMeshkitLoggerTesting(t, false)

	redirectHits := &atomic.Int32{}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/system/version", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"build":"test"}`)
	})
	mux.HandleFunc("/api/providers", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"Local":{"providerName":"Local"}}`)
	})
	mux.HandleFunc("/provider", func(w http.ResponseWriter, _ *http.Request) {
		redirectHits.Add(1)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, "<html><body>Choose a provider</body></html>")
	})
	mux.HandleFunc("/api/token", tokenHandler)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	authPath := filepath.Join(t.TempDir(), "auth.json")
	if authContent != "" {
		if err := os.WriteFile(authPath, []byte(authContent), authMode); err != nil {
			t.Fatalf("unable to write auth fixture: %v", err)
		}
	}
	viper.Set("contexts.local.endpoint", srv.URL)
	viper.Set("tokens", []map[string]string{{"name": "default", "location": authPath}})

	return authPath, logs, redirectHits
}

// respond returns a handler that writes a fixed status, content type and body.
func respond(status int, contentType, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		if contentType != "" {
			w.Header().Set("Content-Type", contentType)
		}
		w.WriteHeader(status)
		_, _ = fmt.Fprint(w, body)
	}
}

// redirectTo returns a handler that redirects to the HTML provider page with code.
func redirectTo(code int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/provider?ref=x", code)
	}
}

// oversizedTokenBody returns a valid token object padded with whitespace through
// one byte past the 1 MiB read limit and followed by invalid data. Everything
// the reader takes in still parses, so only the size check can reject it.
func oversizedTokenBody() string {
	const limit = 1 << 20
	obj := `{"meshery-provider":"Local","token":"truncated"}`
	return obj + strings.Repeat(" ", limit+1-len(obj)) + "not json"
}

// runLogin executes `system login -p Local` through the root system command.
func runLogin(t *testing.T) error {
	t.Helper()
	SystemCmd.SetArgs([]string{"login", "-p", "Local"})
	return SystemCmd.Execute()
}

func TestLoginReportsMesheryEndpointWhenUnavailable(t *testing.T) {
	setupContextTestEnv(t)
	utils.SetupMeshkitLoggerTesting(t, false)

	var platformRequests atomic.Int32
	platform := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		platformRequests.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(platform.Close)
	kubeconfig := filepath.Join(t.TempDir(), "kubeconfig")
	contents := fmt.Sprintf(`apiVersion: v1
kind: Config
clusters:
- name: fixture
  cluster:
    server: %s
contexts:
- name: fixture
  context:
    cluster: fixture
    user: fixture
current-context: fixture
users:
- name: fixture
  user: {}
`, platform.URL)
	if err := os.WriteFile(kubeconfig, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBECONFIG", kubeconfig)

	t.Setenv("DOCKER_CONFIG", t.TempDir())
	t.Setenv("DOCKER_CONTEXT", "")
	t.Setenv("DOCKER_HOST", strings.Replace(platform.URL, "http://", "tcp://", 1))
	t.Setenv("DOCKER_TLS_VERIFY", "")

	meshery := httptest.NewServer(http.NotFoundHandler())
	meshery.Close()
	viper.Set("contexts.local.endpoint", meshery.URL)

	for _, platformName := range []string{"kubernetes", "docker"} {
		t.Run(platformName, func(t *testing.T) {
			viper.Set("contexts.local.platform", platformName)
			before := platformRequests.Load()
			err := runLogin(t)
			if requests := platformRequests.Load() - before; requests != 0 {
				t.Errorf("login made %d platform requests, want zero", requests)
			}
			if code := meshkiterrors.GetCode(err); code != ErrLoginEndpointCode {
				t.Fatalf("error code = %q, want %q (error: %v)", code, ErrLoginEndpointCode, err)
			}
			if !strings.Contains(err.Error(), meshery.URL) {
				t.Errorf("error %q does not identify the Meshery endpoint %s", err, meshery.URL)
			}
			var requestErr *url.Error
			if !errors.As(err, &requestErr) || requestErr.URL != meshery.URL+"/api/providers" {
				t.Errorf("error %v does not wrap the Meshery provider request error", err)
			}
			remedy := meshkiterrors.GetRemedy(err)
			if !strings.Contains(remedy, "mesheryctl system start") || !strings.Contains(remedy, "mesheryctl system check") {
				t.Errorf("remediation %q should include system start and system check", remedy)
			}
		})
	}
}

// TestLoginEndpointErrorHidesCredentials checks that a password embedded in
// the context endpoint is not printed when Meshery Server cannot be reached.
func TestLoginEndpointErrorHidesCredentials(t *testing.T) {
	setupContextTestEnv(t)
	utils.SetupMeshkitLoggerTesting(t, false)

	meshery := httptest.NewServer(http.NotFoundHandler())
	meshery.Close()
	endpoint := strings.Replace(meshery.URL, "http://", "http://admin:s3cret@", 1)
	viper.Set("contexts.local.endpoint", endpoint)

	err := runLogin(t)
	if code := meshkiterrors.GetCode(err); code != ErrLoginEndpointCode {
		t.Fatalf("error code = %q, want %q (error: %v)", code, ErrLoginEndpointCode, err)
	}
	if strings.Contains(err.Error(), "s3cret") {
		t.Errorf("error %q contains the endpoint password", err)
	}
	if !strings.Contains(err.Error(), strings.TrimPrefix(meshery.URL, "http://")) {
		t.Errorf("error %q does not identify the Meshery endpoint", err)
	}
}

// TestLoginReportsFailedConnectionsAsUnreachable checks that connection
// failures that are not a net.Error are still reported as an unreachable
// endpoint: an untrusted certificate, an https endpoint served over plain HTTP,
// and a server that closes the connection without answering.
func TestLoginReportsFailedConnectionsAsUnreachable(t *testing.T) {
	cases := []struct {
		name     string
		endpoint func(t *testing.T) string
	}{
		{"untrusted certificate", func(t *testing.T) string {
			srv := httptest.NewTLSServer(http.NotFoundHandler())
			t.Cleanup(srv.Close)
			return srv.URL
		}},
		{"https endpoint on a plain HTTP server", func(t *testing.T) string {
			srv := httptest.NewServer(http.NotFoundHandler())
			t.Cleanup(srv.Close)
			return strings.Replace(srv.URL, "http://", "https://", 1)
		}},
		{"connection closed without an answer", func(t *testing.T) string {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = ln.Close() })
			go func() {
				for {
					conn, err := ln.Accept()
					if err != nil {
						return
					}
					_ = conn.Close()
				}
			}()
			return "http://" + ln.Addr().String()
		}},
		{"server closed idle connection", func(t *testing.T) string {
			prev := http.DefaultTransport
			http.DefaultTransport = roundTripFunc(func(*http.Request) (*http.Response, error) {
				return nil, errors.New("http: server closed idle connection")
			})
			t.Cleanup(func() { http.DefaultTransport = prev })
			return "http://127.0.0.1:1"
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setupContextTestEnv(t)
			utils.SetupMeshkitLoggerTesting(t, false)
			endpoint := tc.endpoint(t)
			viper.Set("contexts.local.endpoint", endpoint)

			err := runLogin(t)
			if code := meshkiterrors.GetCode(err); code != ErrLoginEndpointCode {
				t.Fatalf("error code = %q, want %q (error: %v)", code, ErrLoginEndpointCode, err)
			}
			if !strings.Contains(err.Error(), endpoint) {
				t.Errorf("error %q does not identify the Meshery endpoint %s", err, endpoint)
			}
			if remedy := meshkiterrors.GetRemedy(err); !strings.Contains(remedy, "mesheryctl system check") {
				t.Errorf("remediation %q should include system check", remedy)
			}
		})
	}
}

// TestLoginKeepsErrorsThatAreNotConnectionFailures checks that only a failed
// connection to Meshery Server is reported as an unreachable endpoint: a
// structured MeshKit error from the login flow keeps its own code, and an
// unreadable provider list or an error page is not reported as an
// unreachable server.
func TestLoginKeepsErrorsThatAreNotConnectionFailures(t *testing.T) {
	t.Run("invalid token response", func(t *testing.T) {
		authPath, logs, redirectHits := setupLoginEnv(t, redirectTo(http.StatusFound), existingAuth, 0o600)

		err := runLogin(t)
		assertLoginRejected(t, err, authPath, logs, redirectHits)
		if got := meshkiterrors.GetCode(err); got != utils.ErrInvalidTokenCode {
			t.Errorf("error code = %q, want %q (%v)", got, utils.ErrInvalidTokenCode, err)
		}
	})

	t.Run("unknown provider", func(t *testing.T) {
		setupLoginEnv(t, respond(http.StatusOK, "application/json", existingAuth), "", 0o600)

		SystemCmd.SetArgs([]string{"login", "-p", "NoSuchProvider"})
		err := SystemCmd.Execute()
		if got := meshkiterrors.GetCode(err); got != utils.ErrProviderNotFoundCode {
			t.Errorf("error code = %q, want %q (%v)", got, utils.ErrProviderNotFoundCode, err)
		}
	})

	t.Run("malformed provider list", func(t *testing.T) {
		setupContextTestEnv(t)
		utils.SetupMeshkitLoggerTesting(t, false)
		srv := httptest.NewServer(respond(http.StatusOK, "application/json", "not json"))
		t.Cleanup(srv.Close)
		viper.Set("contexts.local.endpoint", srv.URL)

		err := runLogin(t)
		var syntaxErr *json.SyntaxError
		if !errors.As(err, &syntaxErr) {
			t.Fatalf("error = %v (%T), want the JSON decoding error", err, err)
		}
		if got := meshkiterrors.GetCode(err); got == ErrLoginEndpointCode {
			t.Errorf("a malformed provider list was reported as an unreachable endpoint: %v", err)
		}
	})

	t.Run("error page instead of the provider list", func(t *testing.T) {
		setupContextTestEnv(t)
		utils.SetupMeshkitLoggerTesting(t, false)
		srv := httptest.NewServer(respond(http.StatusServiceUnavailable, "text/html",
			"<html><body>503 Service Temporarily Unavailable</body></html>"))
		t.Cleanup(srv.Close)
		viper.Set("contexts.local.endpoint", srv.URL)

		err := runLogin(t)
		if got := meshkiterrors.GetCode(err); got != utils.ErrFailReqStatusCode {
			t.Fatalf("error code = %q, want %q (%v)", got, utils.ErrFailReqStatusCode, err)
		}
		if !strings.Contains(err.Error(), "503") {
			t.Errorf("error %q does not report the response status", err)
		}
	})

	t.Run("malformed provider URL", func(t *testing.T) {
		setupContextTestEnv(t)
		utils.SetupMeshkitLoggerTesting(t, false)
		srv := httptest.NewServer(respond(http.StatusOK, "application/json",
			`{"Remote":{"providerName":"Remote","providerUrl":"http://localhost:90x1"}}`))
		t.Cleanup(srv.Close)
		viper.Set("contexts.local.endpoint", srv.URL)

		SystemCmd.SetArgs([]string{"login", "-p", "Remote"})
		err := SystemCmd.Execute()
		if got := meshkiterrors.GetCode(err); got != utils.ErrParsingUrlCode {
			t.Errorf("error code = %q, want %q (%v)", got, utils.ErrParsingUrlCode, err)
		}
	})

	t.Run("malformed redirect", func(t *testing.T) {
		setupContextTestEnv(t)
		utils.SetupMeshkitLoggerTesting(t, false)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", "http://localhost:90x1/")
			w.WriteHeader(http.StatusFound)
		}))
		t.Cleanup(srv.Close)
		viper.Set("contexts.local.endpoint", srv.URL)

		err := runLogin(t)
		if err == nil {
			t.Fatal("expected login to fail, got nil")
		}
		if got := meshkiterrors.GetCode(err); got == ErrLoginEndpointCode {
			t.Errorf("a malformed redirect from a reachable server was reported as an unreachable endpoint: %v", err)
		}
	})

	t.Run("malformed endpoint with credentials", func(t *testing.T) {
		setupContextTestEnv(t)
		utils.SetupMeshkitLoggerTesting(t, false)
		viper.Set("contexts.local.endpoint", "http://admin:s3cret@localhost:90x1")

		err := runLogin(t)
		if err == nil {
			t.Fatal("expected login to fail, got nil")
		}
		if got := meshkiterrors.GetCode(err); got != utils.ErrParsingUrlCode {
			t.Errorf("error code = %q, want %q (%v)", got, utils.ErrParsingUrlCode, err)
		}
		if strings.Contains(err.Error(), "s3cret") {
			t.Errorf("error %q contains the endpoint password", err)
		}
	})
}

// TestLoginPersistsValidTokenResponse checks that a valid token response,
// including the Local provider's empty token, is written and reported.
func TestLoginPersistsValidTokenResponse(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string
	}{
		{
			name: "Local provider with an empty token",
			body: `{"meshery-provider":"Local","token":""}` + "\n",
			want: `{"meshery-provider":"Local","token":""}`,
		},
		{
			// Login persists the registration key named by --provider rather
			// than the display name the response carries, so the response's
			// "Meshery" is replaced by "Local" here. Fields beyond the
			// provider and the token are dropped either way.
			name: "token and extra fields, provider from --provider",
			body: `{"meshery-provider":"Meshery","token":"abc.def.ghi","extra":1}`,
			want: `{"meshery-provider":"Local","token":"abc.def.ghi"}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			authPath, logs, _ := setupLoginEnv(t, respond(http.StatusOK, "application/json", tt.body), existingAuth, 0o600)

			if err := runLogin(t); err != nil {
				t.Fatalf("expected login to succeed, got %v", err)
			}

			got, err := os.ReadFile(authPath)
			if err != nil {
				t.Fatalf("unable to read auth file: %v", err)
			}
			if string(got) != tt.want {
				t.Errorf("auth file = %q, want %q", got, tt.want)
			}
			if !strings.Contains(logs.String(), "authenticated") {
				t.Errorf("expected success message after persisting the token, got %q", logs.String())
			}
		})
	}
}

// TestLoginRejectsInvalidTokenResponse checks that every unsuccessful or
// malformed /api/token response fails the login, leaves the existing auth
// file byte-identical, does not report success and does not follow redirects.
func TestLoginRejectsInvalidTokenResponse(t *testing.T) {
	tests := []struct {
		name    string
		handler http.HandlerFunc
	}{
		{"401 JSON", respond(http.StatusUnauthorized, "application/json", `{"error":"unauthorized"}`)},
		{"403 text", respond(http.StatusForbidden, "text/plain", "forbidden")},
		{"500 JSON", respond(http.StatusInternalServerError, "application/json", `{"message":"boom"}`)},
		{"200 HTML", respond(http.StatusOK, "text/html; charset=utf-8", "<html><body>Sign in</body></html>")},
		{"200 HTML with uppercase content type", respond(http.StatusOK, "Text/HTML", "<html><body>Sign in</body></html>")},
		{"200 malformed JSON", respond(http.StatusOK, "application/json", `{"token": "abc"`)},
		{"200 empty body", respond(http.StatusOK, "", "")},
		{"200 JSON without either field", respond(http.StatusOK, "application/json", `{"status":"error"}`)},
		{"200 JSON without provider", respond(http.StatusOK, "application/json", `{"token":"abc"}`)},
		{"200 JSON with empty provider", respond(http.StatusOK, "application/json", `{"meshery-provider":"","token":"abc"}`)},
		{"200 JSON without token", respond(http.StatusOK, "application/json", `{"meshery-provider":"Local"}`)},
		{"200 JSON with null token", respond(http.StatusOK, "application/json", `{"meshery-provider":"Local","token":null}`)},
		{"200 JSON with non-string provider", respond(http.StatusOK, "application/json", `{"meshery-provider":7,"token":""}`)},
		{"200 JSON with non-string token", respond(http.StatusOK, "application/json", `{"meshery-provider":"Local","token":["x"]}`)},
		{"200 JSON array", respond(http.StatusOK, "application/json", `[]`)},
		{"200 valid token padded past the size limit", respond(http.StatusOK, "application/json", oversizedTokenBody())},
		{"connection closed", func(w http.ResponseWriter, _ *http.Request) {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				_ = conn.Close()
			}
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			authPath, logs, redirectHits := setupLoginEnv(t, tt.handler, existingAuth, 0o600)

			assertLoginRejected(t, runLogin(t), authPath, logs, redirectHits)
		})
	}
}

// TestLoginRejectsRedirectAsInvalidToken checks that every 3xx from /api/token
// is reported as an invalid token rather than followed or echoed back.
func TestLoginRejectsRedirectAsInvalidToken(t *testing.T) {
	codes := []int{
		http.StatusMovedPermanently,
		http.StatusFound,
		http.StatusSeeOther,
		http.StatusTemporaryRedirect,
		http.StatusPermanentRedirect,
	}

	for _, code := range codes {
		t.Run(strconv.Itoa(code), func(t *testing.T) {
			authPath, logs, redirectHits := setupLoginEnv(t, redirectTo(code), existingAuth, 0o600)

			err := runLogin(t)
			assertLoginRejected(t, err, authPath, logs, redirectHits)
			if got := meshkiterrors.GetCode(err); got != utils.ErrInvalidTokenCode {
				t.Errorf("error code = %q, want %q (%v)", got, utils.ErrInvalidTokenCode, err)
			}
		})
	}
}

// assertLoginRejected checks that a failed login returned an error, left the
// existing auth file byte-identical, did not report success and did not
// follow a redirect.
func assertLoginRejected(t *testing.T, loginErr error, authPath string, logs *bytes.Buffer, redirectHits *atomic.Int32) {
	t.Helper()
	if loginErr == nil {
		t.Fatal("expected login to fail, got nil")
	}

	got, err := os.ReadFile(authPath)
	if err != nil {
		t.Fatalf("unable to read auth file: %v", err)
	}
	if string(got) != existingAuth {
		t.Errorf("existing credentials were replaced: got %q, want %q", got, existingAuth)
	}
	if strings.Contains(logs.String(), "authenticated") {
		t.Errorf("failed login reported success: %q", logs.String())
	}
	if n := redirectHits.Load(); n != 0 {
		t.Errorf("token request followed a redirect %d time(s)", n)
	}
}

// TestLoginReturnsStructuredErrorWithoutLoggingIt checks that a MeshKit error
// from the login flow is returned for the root command to print, and is not
// also logged, which printed it twice.
func TestLoginReturnsStructuredErrorWithoutLoggingIt(t *testing.T) {
	valid := respond(http.StatusOK, "application/json", `{"meshery-provider":"Local","token":""}`)
	authPath, logs, redirectHits := setupLoginEnv(t, valid, existingAuth, 0o600)
	errLogs := &bytes.Buffer{}
	utils.Log.UpdateErrorLogOutput(errLogs)
	t.Cleanup(func() { utils.Log.UpdateErrorLogOutput(os.Stderr) })

	SystemCmd.SetArgs([]string{"login", "-p", "Bogus"})
	err := SystemCmd.Execute()

	assertLoginRejected(t, err, authPath, logs, redirectHits)
	assert.Equal(t, utils.ErrProviderNotFoundCode, meshkiterrors.GetCode(err))
	assert.NotContains(t, errLogs.String(), "is not offered by this Meshery Server")
}

// TestLoginDoesNotReportSuccessWhenTokenCannotBeWritten checks that a valid
// response whose token cannot be persisted fails without claiming success.
func TestLoginDoesNotReportSuccessWhenTokenCannotBeWritten(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("read-only file permissions are not enforced in this environment")
	}

	valid := respond(http.StatusOK, "application/json", `{"meshery-provider":"Local","token":""}`)
	authPath, logs, _ := setupLoginEnv(t, valid, existingAuth, 0o400)

	if err := runLogin(t); err == nil {
		t.Fatal("expected login to fail when the auth file cannot be written, got nil")
	}

	got, err := os.ReadFile(authPath)
	if err != nil {
		t.Fatalf("unable to read auth file: %v", err)
	}
	if string(got) != existingAuth {
		t.Errorf("auth file = %q, want %q", got, existingAuth)
	}
	if strings.Contains(logs.String(), "authenticated") {
		t.Errorf("login reported success although the token was not written: %q", logs.String())
	}
}

// TestLoginCmdArgs pins the argument validator of `system login`: the command
// takes no positional arguments, so any supplied argument must be rejected
// with a structured utils.ErrInvalidArgument naming the rejected arguments and
// carrying usage guidance, before the browser-based login handler runs. The
// validator is exercised directly so the test stays offline and deterministic.
func TestLoginCmdArgs(t *testing.T) {
	expectedUsage := "Usage: mesheryctl system login [flags]\nRun 'mesheryctl system login --help' to see detailed help message"

	tests := []struct {
		Name          string
		Args          []string
		ExpectError   bool
		ExpectedError error
	}{
		{
			Name:        "valid with no positional arguments",
			Args:        []string{},
			ExpectError: false,
		},
		{
			Name:          "invalid with unexpected positional argument",
			Args:          []string{"extra_arg"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("unexpected argument(s): %q\n\n%s", []string{"extra_arg"}, expectedUsage)),
		},
		{
			Name:          "invalid with multiple unexpected positional arguments",
			Args:          []string{"arg1", "arg2"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("unexpected argument(s): %q\n\n%s", []string{"arg1", "arg2"}, expectedUsage)),
		},
	}

	for _, tt := range tests {
		t.Run(tt.Name, func(t *testing.T) {
			err := loginCmd.Args(loginCmd, tt.Args)
			if tt.ExpectError {
				assert.Error(t, err)
				utils.AssertMeshkitErrorsEqual(t, err, tt.ExpectedError)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

// TestLoginCmdFlags verifies that the provider flag remains registered
// and supported by loginCmd and is not affected by argument validation changes.
func TestLoginCmdFlags(t *testing.T) {
	flag := loginCmd.PersistentFlags().Lookup("provider")
	if flag == nil {
		t.Fatal("expected 'provider' flag to be registered on loginCmd, got nil")
	}
	if flag.Shorthand != "p" {
		t.Errorf("expected shorthand for 'provider' flag to be 'p', got %q", flag.Shorthand)
	}
}
