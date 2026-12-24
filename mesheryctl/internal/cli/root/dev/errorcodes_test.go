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

func TestRunErrorCodesPassesWhenAnalysisIsQuiet(t *testing.T) {
	calls := stubErrorutil(t, func(errorutilCall) (string, error) { return "", nil })
	root := t.TempDir()

	out, err := runErrorCodes(checkContext{repoRoot: root})
	if err != nil {
		t.Fatalf("unexpected error: %v (output %q)", err, out)
	}
	if len(*calls) != 3 {
		t.Fatalf("got %d calls, want a build and two analyze runs: %+v", len(*calls), *calls)
	}

	build := (*calls)[0]
	if build.name != "go" || build.dir != root || strings.Join(build.args[:3], " ") != "build -o "+build.args[2] || build.args[3] != errorutilPackage {
		t.Errorf("unexpected build call: %+v", build)
	}
	bin := build.args[2]

	wantDirs := []string{root, filepath.Join(root, "mesheryctl")}
	wantHelpers := []string{"./server/helpers", "./helpers"}
	for i, c := range (*calls)[1:] {
		if c.name != bin {
			t.Errorf("analyze %d ran %q, want the built binary %q", i, c.name, bin)
		}
		if c.dir != wantDirs[i] {
			t.Errorf("analyze %d ran in %q, want %q", i, c.dir, wantDirs[i])
		}
		joined := strings.Join(c.args, " ")
		if !strings.HasPrefix(joined, "-d . analyze -i "+wantHelpers[i]+" -o ") {
			t.Errorf("analyze %d args = %q", i, joined)
		}
		// Output must go to the temporary directory, never into helpers/.
		outDir := c.args[6]
		if !strings.HasPrefix(outDir, filepath.Dir(bin)) {
			t.Errorf("analyze %d writes to %q, want a directory next to %q", i, outDir, bin)
		}
	}
	if got := strings.Join((*calls)[1].args, " "); !strings.HasSuffix(got, "--skip-dirs mesheryctl") {
		t.Errorf("server analysis must skip mesheryctl, args %q", got)
	}
	if got := strings.Join((*calls)[2].args, " "); strings.Contains(got, "--skip-dirs") {
		t.Errorf("mesheryctl analysis must not skip directories, args %q", got)
	}
}

// errorutil logs duplicates and a stale next_error_code but still exits 0, so
// any output has to fail the check, as it fails the workflow.
func TestRunErrorCodesFailsOnOutputEvenWithExitZero(t *testing.T) {
	const dup = `level=error msg="duplicate error code '1167', name: 'ErrDeleteFilterCode'"`
	stubErrorutil(t, func(c errorutilCall) (string, error) {
		if c.name != "go" && strings.HasSuffix(c.dir, "mesheryctl") {
			return dup + "\n", nil
		}
		return "", nil
	})

	out, err := runErrorCodes(checkContext{repoRoot: t.TempDir()})
	if err == nil {
		t.Fatal("expected the check to fail when errorutil prints a finding")
	}
	if !strings.Contains(out, "[mesheryctl]\n"+dup) {
		t.Errorf("finding not shown under the component label, output:\n%s", out)
	}
	if strings.Contains(out, "[server]") {
		t.Errorf("quiet server analysis should not be reported, output:\n%s", out)
	}
	if !strings.Contains(out, "contributing-error") {
		t.Errorf("output should point to the error code guide, got:\n%s", out)
	}
}

func TestRunErrorCodesFailsOnNonZeroExit(t *testing.T) {
	stubErrorutil(t, func(c errorutilCall) (string, error) {
		if c.name != "go" && !strings.HasSuffix(c.dir, "mesheryctl") {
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
	if err == nil {
		t.Fatal("expected an error when errorutil cannot be built")
	}
	if len(*calls) != 1 {
		t.Errorf("analysis ran after a failed build: %+v", *calls)
	}
	if !strings.Contains(out, "cannot find module") {
		t.Errorf("build output not shown, got %q", out)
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

// TestRunErrorCodesOnRealTree runs the real errorutil against a copy of the
// mesheryctl error files with a duplicated code, the failure the workflow
// reports. It needs the Go toolchain and the MeshKit module, so it is skipped
// under -short.
func TestRunErrorCodesOnRealTree(t *testing.T) {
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

	// A minimal tree: the root module files and a mesheryctl/ with only its
	// helpers and one error file whose two codes are made identical.
	root := t.TempDir()
	copyFile(t, filepath.Join(src, "go.mod"), filepath.Join(root, "go.mod"))
	copyFile(t, filepath.Join(src, "go.sum"), filepath.Join(root, "go.sum"))
	copyFile(t, filepath.Join(src, "mesheryctl", "helpers", "component_info.json"), filepath.Join(root, "mesheryctl", "helpers", "component_info.json"))
	errFile := `package demo

import "github.com/meshery/meshkit/errors"

const (
	ErrFirstCode  = "mesheryctl-1001"
	ErrSecondCode = "mesheryctl-1001"
)

func ErrFirst() error {
	return errors.New(ErrFirstCode, errors.Alert, []string{"first"}, []string{"first"}, []string{}, []string{})
}

func ErrSecond() error {
	return errors.New(ErrSecondCode, errors.Alert, []string{"second"}, []string{"second"}, []string{}, []string{})
}
`
	writeFile(t, filepath.Join(root, "mesheryctl", "demo", "error.go"), errFile)
	writeFile(t, filepath.Join(root, "server", "helpers", "component_info.json"), `{"name": "meshery-server", "type": "component", "next_error_code": 1001}`)

	old := errorutilTargets
	errorutilTargets = []errorutilTarget{{name: "mesheryctl", dir: "mesheryctl", helpers: "./helpers"}}
	t.Cleanup(func() { errorutilTargets = old })

	out, err := runErrorCodes(checkContext{repoRoot: root})
	if err == nil {
		t.Fatalf("expected the duplicated code to fail the check, output:\n%s", out)
	}
	if !strings.Contains(out, "duplicate error code '1001'") {
		t.Errorf("duplicate not reported, output:\n%s", out)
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
