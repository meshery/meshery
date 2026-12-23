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
	"bufio"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
)

// readDesignIndex asks for an index in [0, count) until the reader yields one.
// A non-numeric, empty or out-of-range answer is reported and asked for again;
// it never selects an entry. When the input ends before an answer is given
// (closed stdin, Ctrl-D) there is nobody left to ask, so the read error is
// returned instead of choosing a design or looping forever.
func readDesignIndex(reader *bufio.Reader, label string, count int) (int, error) {
	for {
		fmt.Print(label)
		raw, readErr := reader.ReadString('\n')
		if readErr != nil && (raw == "" || !errors.Is(readErr, io.EOF)) {
			// Either nothing was typed before the input ended, or the read failed
			// for a reason other than a clean end of input. In the second case the
			// bytes read so far are a partial answer and must not select a design.
			return -1, readErr
		}
		response := strings.TrimSpace(raw)

		index, err := strconv.Atoi(response)
		if err != nil || index < 0 || index >= count {
			// A whitespace-only final answer (no newline) lands here too, so it is
			// reported as invalid before the read error ends the prompt.
			utils.Log.Infof("Invalid index: enter a number from 0 to %d", count-1)
			if readErr != nil {
				// The answer was the last thing on the input and it was invalid.
				return -1, readErr
			}
			continue
		}
		return index, nil
	}
}
