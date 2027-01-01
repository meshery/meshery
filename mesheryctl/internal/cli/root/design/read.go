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
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"gopkg.in/yaml.v3"
)

// readDesignFile reads a design from a local path.
//
// A missing file keeps the long-standing "file path ... is invalid" message, so
// the guidance for a mistyped path is unchanged. Any other read failure, such
// as a permission error or a directory, reports its own cause instead of
// blaming the path.
func readDesignFile(path string) ([]byte, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, utils.ErrFileRead(fmt.Errorf(errInvalidPathMsg, path))
		}
		return nil, utils.ErrFileRead(err)
	}
	if err := ensureDesignContent(content); err != nil {
		return nil, err
	}

	return content, nil
}

// ensureDesignContent rejects a design file that holds no design: one that is
// empty, has only whitespace or comments, or is a single null value. Parsing
// such a file yields a blank design without an error, so commands that read a
// local design would otherwise report it as valid. Malformed content is left
// to the caller's parser, which reports the parse error itself.
func ensureDesignContent(raw []byte) error {
	if len(bytes.TrimSpace(raw)) == 0 {
		return ErrInvalidDesignFile(errors.New("design file is empty"))
	}
	var value any
	if err := yaml.Unmarshal(raw, &value); err != nil {
		return nil
	}
	if value == nil {
		return ErrInvalidDesignFile(errors.New("design file is empty"))
	}
	return nil
}
