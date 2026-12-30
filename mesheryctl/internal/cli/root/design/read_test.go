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

package design

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
)

func TestReadDesignFile(t *testing.T) {
	dir := t.TempDir()

	readable := filepath.Join(dir, "design.yaml")
	if err := os.WriteFile(readable, []byte("name: test-design"), 0o600); err != nil {
		t.Fatalf("writing fixture: %v", err)
	}

	t.Run("returns the file contents", func(t *testing.T) {
		got, err := readDesignFile(readable)
		if err != nil {
			t.Fatalf("readDesignFile(%q) error = %v", readable, err)
		}
		if string(got) != "name: test-design" {
			t.Fatalf("readDesignFile(%q) = %q, want the file contents", readable, got)
		}
	})

	t.Run("missing file keeps the invalid path message", func(t *testing.T) {
		missing := filepath.Join(dir, "missing.yaml")

		_, err := readDesignFile(missing)
		if err == nil {
			t.Fatalf("readDesignFile(%q) succeeded, want an error", missing)
		}
		if !strings.Contains(err.Error(), "is invalid. Enter a valid path") {
			t.Fatalf("readDesignFile(%q) error = %q, want the invalid-path guidance for a missing file", missing, err)
		}
	})

	// Reading a directory fails with a real cause (EISDIR on unix, a handle
	// error on Windows). That cause used to be replaced by the invalid-path
	// message, so this test fails on the unfixed code.
	t.Run("other read failures keep their cause", func(t *testing.T) {
		_, wantCause := os.ReadFile(dir)
		if wantCause == nil {
			t.Fatalf("os.ReadFile(%q) succeeded, want the independent directory read failure", dir)
		}

		_, err := readDesignFile(dir)
		if err == nil {
			t.Fatalf("readDesignFile(%q) succeeded, want an error", dir)
		}
		if gotCode := meshkiterrors.GetCode(err); gotCode != utils.ErrFileReadCode {
			t.Fatalf("readDesignFile(%q) error code = %q, want %q", dir, gotCode, utils.ErrFileReadCode)
		}
		if !strings.Contains(err.Error(), wantCause.Error()) {
			t.Fatalf("readDesignFile(%q) error = %q, want underlying read cause %q", dir, err, wantCause)
		}
	})
}
