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
		name       string
		path       string
		wantRemote bool
		wantErr    bool
		wantScheme string
	}{
		{name: "https url", path: "https://example.com/design.yaml", wantRemote: true},
		{name: "http url", path: "http://example.com/design.yaml", wantRemote: true},
		{name: "uppercase https scheme", path: "HTTPS://example.com/design.yaml", wantRemote: true},
		{name: "ftp url", path: "ftp://example.com/design.yaml", wantErr: true, wantScheme: "ftp"},
		{name: "gopher url", path: "gopher://example.com/design.yaml", wantErr: true, wantScheme: "gopher"},
		{name: "file url", path: "file:///tmp/design.yaml", wantErr: true, wantScheme: "file"},
		{name: "windows path with forward slashes", path: "C:/Users/me/design.yaml"},
		{name: "windows path with backslashes", path: `C:\Users\me\design.yaml`},
		{name: "windows drive with doubled separator", path: "C://share/design.yaml"},
		{name: "relative file", path: "design.yaml"},
		{name: "dot relative file", path: "./design.yaml"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotRemote, err := IsRemoteURL(tc.path)

			if (err != nil) != tc.wantErr {
				t.Fatalf("IsRemoteURL(%q) error = %v, wantErr %v", tc.path, err, tc.wantErr)
			}
			if gotRemote != tc.wantRemote {
				t.Fatalf("IsRemoteURL(%q) = %v, want %v", tc.path, gotRemote, tc.wantRemote)
			}
			if err != nil && (!strings.Contains(err.Error(), "unsupported URL scheme") || !strings.Contains(err.Error(), tc.wantScheme)) {
				t.Fatalf("IsRemoteURL(%q) error = %q, want it to name unsupported scheme %q", tc.path, err, tc.wantScheme)
			}
		})
	}
}
