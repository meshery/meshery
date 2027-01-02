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
	"io"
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
	if err := ensureSingleDesignContent(content); err != nil {
		return nil, err
	}

	return content, nil
}

// ensureDesignContent rejects a file that holds no design: one that is empty,
// has only whitespace or comments, or whose YAML documents are all empty or
// null. Malformed content is left to the caller's parser, which reports the
// parse error itself.
func ensureDesignContent(raw []byte) error {
	if len(bytes.TrimSpace(raw)) == 0 {
		return ErrInvalidDesignFile(errors.New("design file is empty"))
	}
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	for {
		var value any
		err := decoder.Decode(&value)
		if errors.Is(err, io.EOF) {
			return ErrInvalidDesignFile(errors.New("design file is empty"))
		}
		if err != nil || value != nil {
			return nil
		}
	}
}

// ensureSingleDesignContent is ensureDesignContent for commands that parse the
// file as one design. Their parsers read only the first YAML document, so an
// empty first document yields a blank design even when a later one has content.
func ensureSingleDesignContent(raw []byte) error {
	if err := ensureDesignContent(raw); err != nil {
		return err
	}
	var value any
	if err := yaml.Unmarshal(raw, &value); err == nil && value == nil {
		return ErrInvalidDesignFile(errors.New("the first YAML document in the design file is empty"))
	}
	return nil
}
