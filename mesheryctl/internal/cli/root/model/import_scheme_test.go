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

package model

import (
	"strings"
	"testing"
)

// A scheme the server cannot fetch must be rejected before the command builds a
// URL-import request, so the user sees the real cause instead of an unrelated
// server or authentication failure.
func TestImportModelRejectsUnsupportedURLScheme(t *testing.T) {
	tests := []struct {
		name   string
		path   string
		scheme string
	}{
		{name: "ftp url", path: "ftp://example.com/model", scheme: "ftp"},
		{name: "file url", path: "file:///tmp/model.tar", scheme: "file"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			setupModelImportTest(t)

			ModelCmd.SetArgs([]string{"import", tc.path})

			err := ModelCmd.Execute()
			if err == nil {
				t.Fatalf("import %q succeeded, want an unsupported-scheme error", tc.path)
			}
			if !strings.Contains(err.Error(), "unsupported URL scheme") || !strings.Contains(err.Error(), tc.scheme) {
				t.Fatalf("import %q error = %q, want it to name unsupported scheme %q", tc.path, err, tc.scheme)
			}
		})
	}
}
