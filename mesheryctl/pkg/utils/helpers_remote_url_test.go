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
	"strings"
	"testing"
)

func TestIsRemoteURL(t *testing.T) {
	tests := []struct {
		name            string
		path            string
		wantRemote      bool
		wantErrContains string
	}{
		{name: "https url", path: "https://example.com/design.yaml", wantRemote: true},
		{name: "http url", path: "http://example.com/design.yaml", wantRemote: true},
		{name: "uppercase https scheme", path: "HTTPS://example.com/design.yaml", wantRemote: true},
		{name: "ftp url", path: "ftp://example.com/design.yaml", wantErrContains: `unsupported URL scheme "ftp"`},
		{name: "gopher url", path: "gopher://example.com/design.yaml", wantErrContains: `unsupported URL scheme "gopher"`},
		{name: "file url", path: "file:///tmp/design.yaml", wantErrContains: `unsupported URL scheme "file"`},
		{name: "file scheme without separator is local", path: "file:/tmp/design.yaml"},
		{name: "http url without host", path: "https:///model", wantErrContains: "has no host"},
		{name: "http url with port but without host", path: "https://:443/model", wantErrContains: "has no host"},
		{name: "http url without host and separator", path: "https:model.tar", wantErrContains: "has no host"},
		{name: "malformed https url", path: "https://[invalid", wantErrContains: "missing ']'"},
		{name: "malformed ftp url", path: "ftp://[invalid", wantErrContains: `unsupported URL scheme "ftp"`},
		{name: "malformed file url", path: "file:///%zz", wantErrContains: `unsupported URL scheme "file"`},
		// A colon inside a file name is not a scheme: the value is a local path.
		{name: "local file name with colon", path: "model:v1.tar"},
		{name: "local file name with colon and digits", path: "backup:2026.tar"},
		{name: "local file name with colon and path", path: "./fixtures/model:v1.tar"},
		{name: "windows path with forward slashes", path: "C:/Users/me/design.yaml"},
		{name: "windows path with backslashes", path: `C:\Users\me\design.yaml`},
		{name: "windows drive with doubled separator", path: "C://share/design.yaml"},
		{name: "relative file", path: "design.yaml"},
		{name: "dot relative file", path: "./design.yaml"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotRemote, err := IsRemoteURL(tc.path)

			if tc.wantErrContains == "" {
				if err != nil {
					t.Fatalf("IsRemoteURL(%q) error = %v, want no error", tc.path, err)
				}
			} else {
				if err == nil {
					t.Fatalf("IsRemoteURL(%q) succeeded, want an error containing %q", tc.path, tc.wantErrContains)
				}
				if !strings.Contains(err.Error(), tc.wantErrContains) {
					t.Fatalf("IsRemoteURL(%q) error = %q, want it to contain %q", tc.path, err, tc.wantErrContains)
				}
			}

			if gotRemote != tc.wantRemote {
				t.Fatalf("IsRemoteURL(%q) = %v, want %v", tc.path, gotRemote, tc.wantRemote)
			}
		})
	}
}
