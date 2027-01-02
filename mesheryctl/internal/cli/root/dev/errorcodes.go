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
	"errors"
	"fmt"
	"io/fs"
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
	name           string // label shown when this component fails
	dir            string // working directory, relative to the repository root
	helpers        string // directory holding component_info.json, relative to dir
	updateSkipDirs string // --skip-dirs the workflow passes to update, if any
	analyzeSkip    string // --skip-dirs the workflow passes to analyze, if any
}

var errorutilTargets = []errorutilTarget{
	{name: "server", dir: ".", helpers: "./server/helpers", updateSkipDirs: "mesheryctl,docs", analyzeSkip: "mesheryctl"},
	{name: "mesheryctl", dir: "mesheryctl", helpers: "./helpers"},
}

// runErrorutil runs a command and returns its combined output. Tests replace
// it so they do not need the Meshery tree or a Go toolchain.
var runErrorutil = runAt

// runErrorCodes mirrors the pull request gate of error-codes-updater.yaml.
// For the server and for mesheryctl the workflow runs `errorutil update`,
// which gives placeholder codes such as "replace_me" real numbers, and then
// `errorutil analyze`, and it fails when analyze prints anything: errorutil
// reports duplicate codes or names and a next_error_code that was not bumped
// as log lines while still exiting 0.
//
// update rewrites source files, so both commands run in a disposable copy of
// the tree's Go files and component_info.json files. The checkout is never
// touched, and paths in the output are mapped back to it.
func runErrorCodes(ctx checkContext) (string, error) {
	tmp, err := os.MkdirTemp("", stagingPrefix)
	if err != nil {
		return "", fmt.Errorf("cannot create a temporary directory for errorutil: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()

	bin := filepath.Join(tmp, "errorutil")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	// Build first so "go: downloading" lines are not mistaken for findings.
	// -mod=readonly keeps a GOFLAGS=-mod=mod from rewriting the checkout's
	// go.sum, since this build runs in the checkout itself.
	if out, err := runErrorutil(ctx.repoRoot, "go", "build", "-mod=readonly", "-o", bin, errorutilPackage); err != nil {
		return cmdFailure(ctx.repoRoot, out, err), errBuildErrorutil
	}

	copyRoot := filepath.Join(tmp, "src")
	if err := copyErrorutilSources(ctx.repoRoot, copyRoot); err != nil {
		return "", fmt.Errorf("cannot copy the sources errorutil reads: %w", err)
	}

	var sb strings.Builder
	failed := false
	for _, t := range errorutilTargets {
		dir := filepath.Join(copyRoot, t.dir)
		update := []string{"-d", ".", "update", "-i", t.helpers, "-o", t.helpers}
		if t.updateSkipDirs != "" {
			update = append(update, "--skip-dirs", t.updateSkipDirs)
		}
		analyze := []string{"-d", ".", "analyze", "-i", t.helpers, "-o", t.helpers}
		if t.analyzeSkip != "" {
			analyze = append(analyze, "--skip-dirs", t.analyzeSkip)
		}

		// Like the workflow, update fails the check only by its exit status.
		out, err := runErrorutil(dir, bin, update...)
		if err == nil {
			out, err = runErrorutil(dir, bin, analyze...)
		}
		if err != nil || strings.TrimSpace(out) != "" {
			failed = true
			report := cmdFailure(filepath.Join(ctx.repoRoot, t.dir), out, err)
			_, _ = fmt.Fprintf(&sb, "[%s]\n%s\n", t.name, strings.ReplaceAll(report, copyRoot, ctx.repoRoot))
		}
	}
	if failed {
		sb.WriteString("see https://docs.meshery.io/project/contributing/contributing-error for how codes are assigned")
		return sb.String(), fmt.Errorf("errorutil reported problems")
	}
	return "", nil
}

// stagingPrefix starts the name of every temporary directory the check makes.
const stagingPrefix = "mesheryctl-dev-check-errorutil-"

// errBuildErrorutil reports that errorutil could not be built, for example
// because the MeshKit module is neither cached nor downloadable.
var errBuildErrorutil = errors.New("cannot build errorutil")

// copyErrorutilSources copies what errorutil reads - every Go file and each
// component_info.json - from root to dst, keeping relative paths. It skips
// .git and node_modules, which hold no Meshery sources, and dst itself, which
// is inside root when TMPDIR points into the checkout.
func copyErrorutilSources(root, dst string) error {
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	dstInfo, err := os.Stat(dst)
	if err != nil {
		return err
	}
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path == root {
				return nil
			}
			// A staging directory left by an interrupted or concurrent run
			// would otherwise be copied too when TMPDIR is in the checkout.
			if d.Name() == ".git" || d.Name() == "node_modules" || strings.HasPrefix(d.Name(), stagingPrefix) {
				return filepath.SkipDir
			}
			if info, err := d.Info(); err == nil && os.SameFile(info, dstInfo) {
				return filepath.SkipDir
			}
			// A nested checkout (a worktree has a .git file, a clone a .git
			// directory) is untracked here and never reaches CI; copying it
			// would report every one of its codes as a duplicate.
			if _, err := os.Lstat(filepath.Join(path, ".git")); err == nil {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") && d.Name() != "component_info.json" {
			return nil
		}
		// errorutil reads a symlinked file through its link, so its content is
		// copied as a regular file; the link itself is not kept, so update can
		// never write through it into the checkout. A link errorutil cannot
		// read (a missing target, or a directory) fails it in CI, so it fails
		// the copy here too rather than dropping out of it.
		link := d.Type()&fs.ModeSymlink != 0
		if !link && !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			if link {
				return fmt.Errorf("%s is a link errorutil cannot read: %w", rel, err)
			}
			return err
		}
		target := filepath.Join(dst, rel)
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
}
