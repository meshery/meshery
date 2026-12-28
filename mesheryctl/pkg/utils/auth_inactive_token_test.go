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

package utils

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/meshery/meshkit/errors"
	"github.com/spf13/viper"
)

// A 401 from Meshery Server means the stored token was rejected. The error must
// name the active context, keep the server's own explanation when it sent one,
// and point at the commands that fix it; other 4xx responses keep their
// existing errors.
func TestMakeRequestInactiveToken(t *testing.T) {
	_ = SetupMeshkitLoggerTesting(t, false)

	tests := []struct {
		name        string
		status      int
		contentType string
		body        string
		contextName string
		wantCode    string
		wantInError []string
		wantNotIn   []string
	}{
		{
			name:        "401 names the current context, the server detail and the remediation",
			status:      http.StatusUnauthorized,
			body:        `{"error":"token was revoked by the provider"}`,
			contextName: "remote",
			wantCode:    ErrInactiveTokenCode,
			wantInError: []string{"remote", "401 Unauthorized", "token was revoked by the provider", "`mesheryctl system login`", "`mesheryctl system context`"},
		},
		{
			name:        "401 with a numeric error field still quotes the message",
			status:      http.StatusUnauthorized,
			body:        `{"error":401,"message":"Token expired"}`,
			contextName: "remote",
			wantCode:    ErrInactiveTokenCode,
			wantInError: []string{"Token expired"},
		},
		{
			name:        "401 without a readable context still explains the token",
			status:      http.StatusUnauthorized,
			contextName: "",
			wantCode:    ErrInactiveTokenCode,
			wantInError: []string{"the current context", "401 Unauthorized", "`mesheryctl system login`"},
		},
		{
			name:        "401 with a plain-text body keeps the server message",
			status:      http.StatusUnauthorized,
			body:        "proxy says the session cookie is missing",
			contextName: "remote",
			wantCode:    ErrInactiveTokenCode,
			wantInError: []string{"proxy says the session cookie is missing"},
		},
		{
			name:        "401 with a JSON array body does not quote it as a message",
			status:      http.StatusUnauthorized,
			body:        `[]`,
			contextName: "remote",
			wantCode:    ErrInactiveTokenCode,
			wantInError: []string{"401 Unauthorized"},
			wantNotIn:   []string{"Server response: []"},
		},
		{
			name:        "401 with an HTML body quotes no server message",
			status:      http.StatusUnauthorized,
			contentType: "text/html; charset=utf-8",
			body:        "<html><body>Login</body></html>",
			contextName: "remote",
			wantCode:    ErrInactiveTokenCode,
			wantInError: []string{"401 Unauthorized"},
			wantNotIn:   []string{"Login"},
		},
		{
			name:        "401 with an HTML content type in any case or spacing is not read",
			status:      http.StatusUnauthorized,
			contentType: "Text/HTML ; charset=utf-8",
			body:        "<html><body>Login</body></html>",
			contextName: "remote",
			wantCode:    ErrInactiveTokenCode,
			wantInError: []string{"401 Unauthorized"},
			wantNotIn:   []string{"Login"},
		},
		{
			name:        "401 JSON detail strips terminal control characters",
			status:      http.StatusUnauthorized,
			body:        `{"error":"bad \u001b[2Jgate\u0007\n\tway"}`,
			contextName: "remote",
			wantCode:    ErrInactiveTokenCode,
			wantInError: []string{"bad [2Jgate way"},
			wantNotIn:   []string{"\x1b", "\a"},
		},
		{
			name:        "401 plain text detail strips terminal control characters",
			status:      http.StatusUnauthorized,
			body:        "bad \x1b[2Jgate\a\n\tway",
			contextName: "remote",
			wantCode:    ErrInactiveTokenCode,
			wantInError: []string{"bad [2Jgate way"},
			wantNotIn:   []string{"\x1b", "\a"},
		},
		{
			name:        "401 JSON detail is bounded to 200 runes",
			status:      http.StatusUnauthorized,
			body:        `{"error":"` + strings.Repeat("é", maxErrorDetailRunes+50) + `"}`,
			contextName: "remote",
			wantCode:    ErrInactiveTokenCode,
			wantInError: []string{strings.Repeat("é", maxErrorDetailRunes) + "…"},
			wantNotIn:   []string{strings.Repeat("é", maxErrorDetailRunes+1)},
		},
		{
			name:        "401 plain text detail is bounded to 200 runes",
			status:      http.StatusUnauthorized,
			body:        strings.Repeat("é", maxErrorDetailRunes+50),
			contextName: "remote",
			wantCode:    ErrInactiveTokenCode,
			wantInError: []string{strings.Repeat("é", maxErrorDetailRunes) + "…"},
			wantNotIn:   []string{strings.Repeat("é", maxErrorDetailRunes+1)},
		},
		{
			name:        "401 large JSON detail decodes the error field before the read limit",
			status:      http.StatusUnauthorized,
			body:        `{"error":"token expired","longDescription":["` + strings.Repeat("x", maxErrorDetailBytes+500) + `"]}`,
			contextName: "remote",
			wantCode:    ErrInactiveTokenCode,
			wantInError: []string{"Server response: token expired"},
			wantNotIn:   []string{"longDescription", `{"error"`},
		},
		{
			name:        "401 JSON detail decodes a message after a large field",
			status:      http.StatusUnauthorized,
			body:        `{"longDescription":["` + strings.Repeat("x", 5000) + `"],"message":"token expired"}`,
			contextName: "remote",
			wantCode:    ErrInactiveTokenCode,
			wantInError: []string{"Server response: token expired"},
			wantNotIn:   []string{"longDescription", `{"longDescription"`},
		},
		{
			name:        "401 truncated JSON detail is not quoted as raw syntax",
			status:      http.StatusUnauthorized,
			body:        `{"error":`,
			contextName: "remote",
			wantCode:    ErrInactiveTokenCode,
			wantInError: []string{"401 Unauthorized"},
			wantNotIn:   []string{"Server response", `{"error"`},
		},
		{
			name:        "403 keeps the existing failed-request-status error",
			status:      http.StatusForbidden,
			contextName: "remote",
			wantCode:    ErrFailReqStatusCode,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			viper.Reset()
			t.Cleanup(viper.Reset)
			if tt.contextName != "" {
				viper.Set("current-context", tt.contextName)
			}

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tt.contentType != "" {
					w.Header().Set("Content-Type", tt.contentType)
				}
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			t.Cleanup(server.Close)

			transport := installTrackingTransport(t)

			req, err := http.NewRequest(http.MethodGet, server.URL+"/api/performance/profiles", nil)
			if err != nil {
				t.Fatalf("unexpected error creating request: %v", err)
			}

			resp, err := MakeRequest(req)
			if resp != nil {
				SafeClose(resp.Body)
				t.Errorf("got response %d, want nil", resp.StatusCode)
			}
			if err == nil {
				t.Fatal("expected an error, got nil")
			}
			if got := errors.GetCode(err); got != tt.wantCode {
				t.Fatalf("error code = %q (err: %v), want %q", got, err, tt.wantCode)
			}
			for _, want := range tt.wantInError {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not mention %q", err.Error(), want)
				}
			}
			for _, unwanted := range tt.wantNotIn {
				if strings.Contains(err.Error(), unwanted) {
					t.Errorf("error %q unexpectedly mentions %q", err.Error(), unwanted)
				}
			}
			assertBodyClosed(t, transport, "response body was not closed")
		})
	}
}

// unreadBody fails the test if anything reads it.
type unreadBody struct {
	t *testing.T
}

func (b unreadBody) Read([]byte) (int, error) {
	b.t.Error("response body was read")
	return 0, io.EOF
}

func (b unreadBody) Close() error { return nil }

// An HTML 401 page carries no explanation, and reading it can block behind a
// proxy that flushes the headers and then stalls, so it is skipped unread.
func TestResponseErrorDetailDoesNotReadHTMLBody(t *testing.T) {
	for _, contentType := range []string{
		"text/html; charset=utf-8",
		"Text/HTML; charset=utf-8",
		"text/html ; charset=utf-8",
	} {
		t.Run(contentType, func(t *testing.T) {
			resp := &http.Response{
				Header: http.Header{"Content-Type": []string{contentType}},
				Body:   unreadBody{t: t},
			}

			if got := responseErrorDetail(resp); got != "" {
				t.Errorf("responseErrorDetail() = %q, want no detail for an HTML body", got)
			}
		})
	}
}
