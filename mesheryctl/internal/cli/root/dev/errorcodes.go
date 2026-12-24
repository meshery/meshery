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
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

func init() {
	registerCheck(check{order: 35, name: "MeshKit error codes (server, mesheryctl)", group: "errors", fixable: false, run: runErrorCodes})
}

// errorutilPackage is MeshKit's error code tool. It is built from the MeshKit
// version in go.mod, so the check works offline once the module is cached.
const errorutilPackage = "github.com/meshery/meshkit/cmd/errorutil"

// errorutilTarget is one "Run Utility For ..." step of error-codes-updater.yaml.
type errorutilTarget struct {
	name     string // label shown when this component fails
	dir      string // working directory, relative to the repository root
	helpers  string // directory holding component_info.json, relative to dir
	skipDirs string // value for --skip-dirs, if any
}

var errorutilTargets = []errorutilTarget{
	{name: "server", dir: ".", helpers: "./server/helpers", skipDirs: "mesheryctl"},
	{name: "mesheryctl", dir: "mesheryctl", helpers: "./helpers"},
}

// runErrorutil runs a command and returns its combined output. Tests replace
// it so they do not need the Meshery tree or a Go toolchain.
var runErrorutil = runAt

// runErrorCodes mirrors the pull request gate of error-codes-updater.yaml: it
// runs `errorutil analyze` for the server and for mesheryctl and fails when
// the tool exits non-zero or prints anything. errorutil reports duplicate
// codes or names and a next_error_code that was not bumped as log lines while
// still exiting 0, and the workflow fails on any output, so this does too.
// The analysis files go to a temporary directory instead of helpers/ so the
// check leaves the working tree untouched.
func runErrorCodes(ctx checkContext) (string, error) {
	tmp, err := os.MkdirTemp("", "mesheryctl-dev-check-errorutil-")
	if err != nil {
		return "", fmt.Errorf("cannot create a temporary directory for errorutil: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()

	bin := filepath.Join(tmp, "errorutil")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	// Build first so "go: downloading" lines are not mistaken for findings.
	if out, err := runErrorutil(ctx.repoRoot, "go", "build", "-o", bin, errorutilPackage); err != nil {
		return cmdFailure(ctx.repoRoot, out, err), fmt.Errorf("cannot build errorutil")
	}

	var sb strings.Builder
	failed := false
	for _, t := range errorutilTargets {
		outDir := filepath.Join(tmp, t.name)
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			return "", fmt.Errorf("cannot create a temporary directory for errorutil: %w", err)
		}
		args := []string{"-d", ".", "analyze", "-i", t.helpers, "-o", outDir}
		if t.skipDirs != "" {
			args = append(args, "--skip-dirs", t.skipDirs)
		}
		dir := filepath.Join(ctx.repoRoot, t.dir)
		out, err := runErrorutil(dir, bin, args...)
		if err != nil || strings.TrimSpace(out) != "" {
			failed = true
			_, _ = fmt.Fprintf(&sb, "[%s]\n%s\n", t.name, cmdFailure(dir, out, err))
		}
	}
	if failed {
		sb.WriteString("see https://docs.meshery.io/project/contributing/contributing-error for how codes are assigned")
		return sb.String(), fmt.Errorf("errorutil reported problems")
	}
	return "", nil
}
