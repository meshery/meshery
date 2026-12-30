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
	"fmt"
	"io/fs"
	"os"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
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

	return content, nil
}
