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

package dev

import (
	"fmt"
	"path/filepath"
	"strings"
)

func init() {
	registerCheck(check{order: 40, name: "go test --short (server, mesheryctl, server/tools)", group: "test", fixable: false, run: runGoTest})
}

// runGoTest runs the short unit tests CI runs for the root module (server and
// mesheryctl) and the separate server/tools module. --race adds the detector,
// matching CI's race run, at the cost of needing CGO and a C toolchain.
func runGoTest(ctx checkContext) (string, error) {
	// -count=1 disables Go's test result cache so a stale cached pass can never
	// mask a failure that CI (which runs on fresh runners) would catch.
	flags := []string{"test", "-count=1", "--short"}
	if ctx.race {
		flags = append(flags, "-race")
	}

	var sb strings.Builder
	failed := false

	rootArgs := append(append([]string{}, flags...), "./server/...", "./mesheryctl/...")
	if out, err := runAt(ctx.repoRoot, "go", rootArgs...); err != nil {
		failed = true
		sb.WriteString(cmdFailure(ctx.repoRoot, out, err) + "\n")
	}

	toolsDir := filepath.Join(ctx.repoRoot, "server", "tools")
	toolsArgs := append(append([]string{}, flags...), "./...")
	if out, err := runAt(toolsDir, "go", toolsArgs...); err != nil {
		failed = true
		sb.WriteString(cmdFailure(toolsDir, out, err) + "\n")
	}

	if failed {
		return sb.String(), fmt.Errorf("tests failed")
	}
	return "", nil
}
