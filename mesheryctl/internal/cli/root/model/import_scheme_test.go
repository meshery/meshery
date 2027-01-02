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

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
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

// A colon inside a file name is not a URL scheme, so the value must be handled as
// a local path instead of being rejected as an unsupported scheme.
func TestImportModelTreatsColonFileNameAsLocal(t *testing.T) {
	setupModelImportTest(t)

	ModelCmd.SetArgs([]string{"import", "model:v1.tar"})

	err := ModelCmd.Execute()
	if err == nil {
		t.Fatal("import of a missing local file succeeded, want a file read error")
	}
	if code := meshkiterrors.GetCode(err); code != utils.ErrFileReadCode {
		t.Fatalf("import \"model:v1.tar\" error code = %q, want local file read error %q: %v", code, utils.ErrFileReadCode, err)
	}
}
