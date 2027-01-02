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
	"errors"
	"io/fs"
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
		if gotCode := meshkiterrors.GetCode(err); gotCode != utils.ErrFileReadCode {
			t.Fatalf("readDesignFile(%q) error code = %q, want %q", missing, gotCode, utils.ErrFileReadCode)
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

	// A path that traverses a regular file fails with ENOTDIR on Unix, which is
	// not fs.ErrNotExist, so it takes the pass-through branch and reports the
	// cause. Windows reports ERROR_PATH_NOT_FOUND instead, which Go maps to
	// fs.ErrNotExist, so there it takes the invalid-path branch. Pin whichever
	// branch the platform's own error selects.
	t.Run("path through a regular file follows the platform error", func(t *testing.T) {
		nested := filepath.Join(readable, "child.yaml")

		_, wantCause := os.ReadFile(nested)
		if wantCause == nil {
			t.Fatalf("os.ReadFile(%q) succeeded, want the independent path failure", nested)
		}

		_, err := readDesignFile(nested)
		if err == nil {
			t.Fatalf("readDesignFile(%q) succeeded, want an error", nested)
		}
		if gotCode := meshkiterrors.GetCode(err); gotCode != utils.ErrFileReadCode {
			t.Fatalf("readDesignFile(%q) error code = %q, want %q", nested, gotCode, utils.ErrFileReadCode)
		}

		if errors.Is(wantCause, fs.ErrNotExist) {
			if !strings.Contains(err.Error(), "is invalid. Enter a valid path") {
				t.Fatalf("readDesignFile(%q) error = %q, want the invalid-path guidance because the platform reports the cause as fs.ErrNotExist", nested, err)
			}
			return
		}

		if !strings.Contains(err.Error(), wantCause.Error()) {
			t.Fatalf("readDesignFile(%q) error = %q, want underlying read cause %q", nested, err, wantCause)
		}
		if strings.Contains(err.Error(), "is invalid. Enter a valid path") {
			t.Fatalf("readDesignFile(%q) error = %q, want the cause instead of the invalid-path guidance", nested, err)
		}
	})
}

func TestEnsureDesignContent(t *testing.T) {
	for name, content := range map[string]string{
		"empty":           "",
		"whitespace only": " \n\t \n",
		"comments only":   "# comment\n# another\n",
		"yaml null":       "null\n",
		"yaml tilde":      "~\n",
		"json null":       "null",
		"empty document":  "---\n",
		"empty documents": "---\n---\nnull\n",
	} {
		t.Run("rejects "+name, func(t *testing.T) {
			err := ensureDesignContent([]byte(content))
			if meshkiterrors.GetCode(err) != ErrInvalidDesignFileCode {
				t.Fatalf("got %v, want %s", err, ErrInvalidDesignFileCode)
			}
		})
	}

	for name, content := range map[string]string{
		"design with no components": "name: blank\n",
		"empty object":              "{}\n",
		"json design":               `{"name":"blank"}`,
		"empty first document":      "---\n# Source: a\n---\napiVersion: v1\nkind: Service\n",
		// Malformed content is left to the caller's parser, which reports it.
		"malformed yaml": "components: [\n",
	} {
		t.Run("accepts "+name, func(t *testing.T) {
			if err := ensureDesignContent([]byte(content)); err != nil {
				t.Fatalf("got %v, want nil", err)
			}
		})
	}
}
