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
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// errorutilCall records one invocation of the stubbed runner.
type errorutilCall struct {
	dir  string
	name string
	args []string
}

func (c errorutilCall) step() string {
	if c.name == "go" {
		return "build"
	}
	if len(c.args) > 2 {
		return c.args[2] // "-d . <update|analyze> ..."
	}
	return ""
}

// stubErrorutil replaces runErrorutil for the test. respond returns the
// output and error for each call; every call is recorded in the result.
func stubErrorutil(t *testing.T, respond func(c errorutilCall) (string, error)) *[]errorutilCall {
	t.Helper()
	calls := &[]errorutilCall{}
	old := runErrorutil
	runErrorutil = func(dir, name string, args ...string) (string, error) {
		c := errorutilCall{dir: dir, name: name, args: args}
		*calls = append(*calls, c)
		return respond(c)
	}
	t.Cleanup(func() { runErrorutil = old })
	return calls
}

func TestRunErrorCodesRunsUpdateThenAnalyzeInACopy(t *testing.T) {
	calls := stubErrorutil(t, func(errorutilCall) (string, error) { return "", nil })
	root := t.TempDir()

	out, err := runErrorCodes(checkContext{repoRoot: root})
	if err != nil {
		t.Fatalf("unexpected error: %v (output %q)", err, out)
	}
	if len(*calls) != 5 {
		t.Fatalf("got %d calls, want a build and update+analyze for two components: %+v", len(*calls), *calls)
	}

	build := (*calls)[0]
	if build.step() != "build" || build.dir != root || build.args[1] != "-mod=readonly" || build.args[4] != errorutilPackage {
		t.Errorf("unexpected build call: %+v", build)
	}
	bin := build.args[3]
	copyRoot := filepath.Join(filepath.Dir(bin), "src")

	want := []struct{ step, dir, args string }{
		{"update", copyRoot, "-d . update -i ./server/helpers -o ./server/helpers --skip-dirs mesheryctl,docs"},
		{"analyze", copyRoot, "-d . analyze -i ./server/helpers -o ./server/helpers --skip-dirs mesheryctl"},
		{"update", filepath.Join(copyRoot, "mesheryctl"), "-d . update -i ./helpers -o ./helpers"},
		{"analyze", filepath.Join(copyRoot, "mesheryctl"), "-d . analyze -i ./helpers -o ./helpers"},
	}
	for i, w := range want {
		c := (*calls)[i+1]
		if c.name != bin {
			t.Errorf("call %d ran %q, want the built binary %q", i+1, c.name, bin)
		}
		if c.dir != w.dir {
			t.Errorf("%s ran in %q, want the copy %q, never the checkout", w.step, c.dir, w.dir)
		}
		if got := strings.Join(c.args, " "); got != w.args {
			t.Errorf("%s args = %q, want the workflow's %q", w.step, got, w.args)
		}
	}
}

// errorutil logs duplicates and a stale next_error_code but still exits 0, so
// any analyze output has to fail the check, as it fails the workflow.
func TestRunErrorCodesFailsOnAnalyzeOutputEvenWithExitZero(t *testing.T) {
	root := t.TempDir()
	stubErrorutil(t, func(c errorutilCall) (string, error) {
		if c.step() == "analyze" && strings.HasSuffix(c.dir, "mesheryctl") {
			// Paths in the output point into the copy.
			return `level=error msg="duplicate error code '1167' in ` + filepath.Join(c.dir, "error.go") + `"` + "\n", nil
		}
		return "", nil
	})

	out, err := runErrorCodes(checkContext{repoRoot: root})
	if err == nil {
		t.Fatal("expected the check to fail when errorutil prints a finding")
	}
	want := "[mesheryctl]\nlevel=error msg=\"duplicate error code '1167' in " + filepath.Join(root, "mesheryctl", "error.go") + "\""
	if !strings.Contains(out, want) {
		t.Errorf("finding not shown with the checkout path, want %q in:\n%s", want, out)
	}
	if strings.Contains(out, "[server]") {
		t.Errorf("quiet server analysis should not be reported, output:\n%s", out)
	}
	if !strings.Contains(out, "contributing-error") {
		t.Errorf("output should point to the error code guide, got:\n%s", out)
	}
}

// update allocates placeholder codes and its own log lines are not findings;
// the workflow only fails when update exits non-zero.
func TestRunErrorCodesIgnoresUpdateOutputButNotItsExitStatus(t *testing.T) {
	calls := stubErrorutil(t, func(c errorutilCall) (string, error) {
		switch {
		case c.step() == "update" && strings.HasSuffix(c.dir, "mesheryctl"):
			return "next_error_code is lower than or equal to highest used code", errors.New("exit status 1")
		case c.step() == "update":
			return "level=info msg=\"allocated code 1536 for ErrNewCode\"", nil
		}
		return "", nil
	})

	out, err := runErrorCodes(checkContext{repoRoot: t.TempDir()})
	if err == nil {
		t.Fatal("expected a failed update to fail the check")
	}
	if strings.Contains(out, "[server]") || strings.Contains(out, "allocated code") {
		t.Errorf("successful update output must not be reported, output:\n%s", out)
	}
	if !strings.Contains(out, "[mesheryctl]\nnext_error_code is lower") {
		t.Errorf("failed update not reported, output:\n%s", out)
	}
	for _, c := range *calls {
		if c.step() == "analyze" && strings.HasSuffix(c.dir, "mesheryctl") {
			t.Error("analyze ran for mesheryctl after its update failed")
		}
	}
}

func TestRunErrorCodesFailsOnNonZeroExit(t *testing.T) {
	stubErrorutil(t, func(c errorutilCall) (string, error) {
		if c.step() == "analyze" && !strings.HasSuffix(c.dir, "mesheryctl") {
			return "", errors.New("exit status 1")
		}
		return "", nil
	})

	out, err := runErrorCodes(checkContext{repoRoot: t.TempDir()})
	if err == nil {
		t.Fatal("expected the check to fail when errorutil exits non-zero")
	}
	// With no output, the exit error and directory are shown instead.
	if !strings.Contains(out, "[server]") || !strings.Contains(out, "exit status 1") {
		t.Errorf("exit error not reported, output:\n%s", out)
	}
}

func TestRunErrorCodesStopsWhenBuildFails(t *testing.T) {
	calls := stubErrorutil(t, func(c errorutilCall) (string, error) {
		return "cannot find module providing package " + errorutilPackage, errors.New("exit status 1")
	})

	out, err := runErrorCodes(checkContext{repoRoot: t.TempDir()})
	if !errors.Is(err, errBuildErrorutil) {
		t.Fatalf("got %v, want errBuildErrorutil", err)
	}
	if len(*calls) != 1 {
		t.Errorf("errorutil ran after a failed build: %+v", *calls)
	}
	if !strings.Contains(out, "cannot find module") {
		t.Errorf("build output not shown, got %q", out)
	}
}

func TestCopyErrorutilSources(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "server", "helpers", "component_info.json"), "{}")
	writeFile(t, filepath.Join(root, "server", "handlers", "error.go"), "package handlers")
	writeFile(t, filepath.Join(root, "mesheryctl", "README.md"), "docs")
	writeFile(t, filepath.Join(root, ".git", "x.go"), "package x")
	writeFile(t, filepath.Join(root, "ui", "node_modules", "pkg", "y.go"), "package y")
	writeFile(t, filepath.Join(root, "tmp", "mesheryctl-dev-check-errorutil-old", "src", "server", "z.go"), "package z")
	if err := os.MkdirAll(filepath.Join(root, "server", "alias"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("..", "handlers", "error.go"), filepath.Join(root, "server", "alias", "error.go")); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}

	dst := filepath.Join(t.TempDir(), "src")
	if err := copyErrorutilSources(root, dst); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"server/helpers/component_info.json", "server/handlers/error.go", "server/alias/error.go"} {
		if _, err := os.Stat(filepath.Join(dst, p)); err != nil {
			t.Errorf("%s was not copied: %v", p, err)
		}
	}
	// The symlinked file is copied as a regular file, not as a link.
	if info, err := os.Lstat(filepath.Join(dst, "server", "alias", "error.go")); err == nil && !info.Mode().IsRegular() {
		t.Errorf("server/alias/error.go was copied as %v, want a regular file", info.Mode())
	}
	for _, p := range []string{"mesheryctl/README.md", ".git/x.go", "ui/node_modules/pkg/y.go", "tmp/mesheryctl-dev-check-errorutil-old/src/server/z.go"} {
		if _, err := os.Stat(filepath.Join(dst, p)); err == nil {
			t.Errorf("%s should not be copied", p)
		}
	}
}

// A worktree or clone nested in the checkout is not part of the tree CI sees.
func TestCopyErrorutilSourcesSkipsNestedCheckouts(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ".git", "HEAD"), "ref: refs/heads/master")
	writeFile(t, filepath.Join(root, "server", "handlers", "error.go"), "package handlers")
	writeFile(t, filepath.Join(root, ".claude", "worktrees", "foo", ".git"), "gitdir: ../../../.git/worktrees/foo")
	writeFile(t, filepath.Join(root, ".claude", "worktrees", "foo", "server", "handlers", "error.go"), "package handlers")
	writeFile(t, filepath.Join(root, "vendor-clone", ".git", "HEAD"), "ref: refs/heads/main")
	writeFile(t, filepath.Join(root, "vendor-clone", "x.go"), "package x")

	dst := filepath.Join(t.TempDir(), "src")
	if err := copyErrorutilSources(root, dst); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dst, "server", "handlers", "error.go")); err != nil {
		t.Errorf("server/handlers/error.go was not copied: %v", err)
	}
	for _, p := range []string{".claude/worktrees/foo/server/handlers/error.go", "vendor-clone/x.go"} {
		if _, err := os.Stat(filepath.Join(dst, p)); err == nil {
			t.Errorf("%s is in a nested checkout and should not be copied", p)
		}
	}
}

// errorutil in CI fails on a .go link it cannot read, so the copy must fail
// too instead of leaving the file out.
func TestCopyErrorutilSourcesFailsOnDanglingLink(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "server", "handlers", "error.go"), "package handlers")
	if err := os.MkdirAll(filepath.Join(root, "server", "alias"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("..", "missing", "error.go"), filepath.Join(root, "server", "alias", "error.go")); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}

	err := copyErrorutilSources(root, filepath.Join(t.TempDir(), "src"))
	if err == nil || !strings.Contains(err.Error(), filepath.Join("server", "alias", "error.go")) {
		t.Fatalf("got %v, want an error naming server/alias/error.go", err)
	}
}

// With TMPDIR inside the checkout the copy lands inside root; it must not be
// walked and copied again, or analyze would see every code twice.
func TestCopyErrorutilSourcesSkipsItsOwnCopy(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "server", "handlers", "error.go"), "package handlers")

	// runErrorCodes makes the temporary directory before the walk starts.
	dst := filepath.Join(root, "tmp", "mesheryctl-dev-check-errorutil-1", "src")
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := copyErrorutilSources(root, dst); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dst, "server", "handlers", "error.go")); err != nil {
		t.Errorf("server/handlers/error.go was not copied: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dst, "tmp")); err == nil {
		t.Errorf("the copy was copied into itself")
	}
}

func TestSelectChecksErrorsGroup(t *testing.T) {
	checks, err := selectChecks([]string{"errors"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(checks) != 1 || checks[0].group != "errors" || checks[0].fixable {
		t.Fatalf("got %+v, want the single non-fixable errors check", checks)
	}
}

// realTree builds a minimal Meshery-shaped tree (root module files, both
// component_info.json files and one mesheryctl error file) for running the
// real errorutil. It is skipped under -short, without a Go toolchain, or
// outside the repository.
func realTree(t *testing.T, errFile string) string {
	t.Helper()
	if testing.Short() {
		t.Skip("builds errorutil; skipped in -short mode")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go toolchain not found")
	}
	src, err := filepath.Abs(filepath.Join("..", "..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(src, "go.mod")); err != nil {
		t.Skipf("repository root not found at %s", src)
	}
	root := t.TempDir()
	copyFile(t, filepath.Join(src, "go.mod"), filepath.Join(root, "go.mod"))
	copyFile(t, filepath.Join(src, "go.sum"), filepath.Join(root, "go.sum"))
	writeFile(t, filepath.Join(root, "mesheryctl", "helpers", "component_info.json"), `{"name": "mesheryctl", "type": "client", "next_error_code": 1003}`)
	writeFile(t, filepath.Join(root, "server", "helpers", "component_info.json"), `{"name": "meshery-server", "type": "component", "next_error_code": 1001}`)
	writeFile(t, filepath.Join(root, "mesheryctl", "demo", "error.go"), errFile)
	return root
}

// runOnRealTree runs the check. A failed errorutil build skips the test only
// when some module errorutil needs is not in the module cache (offline, say),
// which is an environment limit; with every module cached it fails the test.
func runOnRealTree(t *testing.T, root string) (string, error) {
	t.Helper()
	out, err := runErrorCodes(checkContext{repoRoot: root})
	if errors.Is(err, errBuildErrorutil) {
		if missing := uncachedErrorutilModules(root); missing != "" {
			t.Skipf("errorutil's modules are not all in the module cache:\n%s", missing)
		}
		t.Fatalf("errorutil failed to build although its modules are cached:\n%s", out)
	}
	return out, err
}

// uncachedErrorutilModules reports, without using the network, a module of
// errorutil's that is missing from the cache; it is empty when none is.
func uncachedErrorutilModules(root string) string {
	cmd := exec.Command("go", "list", "-mod=readonly", "-e", "-deps", "-f", "{{if .Error}}{{.Error}}{{end}}", errorutilPackage)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOPROXY=off", "GOFLAGS=-mod=readonly")
	out, _ := cmd.CombinedOutput() // a non-zero exit is judged by its output
	// With GOPROXY=off a module missing from the cache is reported as
	// "module lookup disabled by GOPROXY=off"; any other load error (a wrong
	// package path, say) is a real failure and must not skip the test.
	if msg := string(out); strings.Contains(msg, "module lookup disabled by GOPROXY=off") {
		return strings.TrimSpace(msg)
	}
	return ""
}

const demoErrorFile = `package demo

import "github.com/meshery/meshkit/errors"

const (
	ErrFirstCode  = "%s"
	ErrSecondCode = "%s"
)

func ErrFirst() error {
	return errors.New(ErrFirstCode, errors.Alert, []string{"first"}, []string{"first"}, []string{}, []string{})
}

func ErrSecond() error {
	return errors.New(ErrSecondCode, errors.Alert, []string{"second"}, []string{"second"}, []string{}, []string{})
}
`

func demoErrors(first, second string) string {
	return strings.Replace(strings.Replace(demoErrorFile, "%s", first, 1), "%s", second, 1)
}

func TestRunErrorCodesOnRealTreeReportsDuplicate(t *testing.T) {
	root := realTree(t, demoErrors("mesheryctl-1001", "mesheryctl-1001"))
	out, err := runOnRealTree(t, root)
	if err == nil {
		t.Fatalf("expected the duplicated code to fail the check, output:\n%s", out)
	}
	if !strings.Contains(out, "duplicate error code '1001'") {
		t.Errorf("duplicate not reported, output:\n%s", out)
	}
}

// Placeholders are what the contributing guide tells people to write; the
// workflow's update step numbers them, so they must not fail the check, and
// the checkout must keep them.
func TestRunErrorCodesOnRealTreeAcceptsPlaceholders(t *testing.T) {
	file := demoErrors("replace_me", "replace_me")
	root := realTree(t, file)
	out, err := runOnRealTree(t, root)
	if err != nil {
		t.Fatalf("placeholder codes failed the check: %v\n%s", err, out)
	}
	got, readErr := os.ReadFile(filepath.Join(root, "mesheryctl", "demo", "error.go"))
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(got) != file {
		t.Errorf("the check changed the checkout:\n%s", got)
	}
}

func copyFile(t *testing.T, from, to string) {
	t.Helper()
	b, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, to, string(b))
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
