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
	registerCheck(check{order: 20, name: "golangci-lint (server, server/tools, mesheryctl)", group: "lint", fixable: true, run: runGolangci(false), fix: runGolangci(true)})
	registerCheck(check{order: 30, name: "ORDER BY lint", group: "lint", fixable: false, run: runOrderBy})
}

// golangciModule is a module directory plus the config path relative to it,
// mirroring the three golangci-lint jobs in go-testing-ci.yml.
type golangciModule struct {
	dir    string
	config string
}

var golangciModules = []golangciModule{
	{dir: "server", config: "../.github/.golangci.yml"},
	{dir: "server/tools", config: "../../.github/.golangci.yml"},
	{dir: "mesheryctl", config: "../.github/.golangci.yml"},
}

// runGolangci returns a check runner that lints each module, reporting only new
// issues relative to --base (as CI's only-new-issues does). With fix set it
// passes --fix so golangci-lint auto-applies the fixes it can.
func runGolangci(fix bool) func(checkContext) (string, error) {
	return func(ctx checkContext) (string, error) {
		var sb strings.Builder
		failed := false
		for _, m := range golangciModules {
			args := []string{"run", "--config=" + m.config, "--timeout=10m", "--new-from-merge-base=" + ctx.base}
			if fix {
				args = append(args, "--fix")
			}
			dir := filepath.Join(ctx.repoRoot, m.dir)
			out, err := runAt(dir, "golangci-lint", args...)
			if err != nil {
				failed = true
				_, _ = fmt.Fprintf(&sb, "[%s]\n%s\n", m.dir, cmdFailure(dir, out, err))
			}
		}
		if failed {
			return sb.String(), fmt.Errorf("golangci-lint reported issues")
		}
		return "", nil
	}
}

func runOrderBy(ctx checkContext) (string, error) {
	out, err := runAt(ctx.repoRoot, "go", "run", "./server/internal/lint/orderby/cmd/orderbylint", "./...")
	if err != nil {
		return cmdFailure(ctx.repoRoot, out, err), fmt.Errorf("ORDER BY lint failed")
	}
	return "", nil
}
