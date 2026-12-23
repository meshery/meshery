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
	"bytes"
	"errors"
	"os/exec"
	"strings"
	"testing"
)

func TestSelectChecksDefaultReturnsAllInOrder(t *testing.T) {
	checks, err := selectChecks(nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(checks) != len(checkRegistry) {
		t.Fatalf("got %d checks, want %d", len(checks), len(checkRegistry))
	}
	for i := 1; i < len(checks); i++ {
		if checks[i-1].order > checks[i].order {
			t.Fatalf("checks not sorted by order: %d before %d", checks[i-1].order, checks[i].order)
		}
	}
}

func TestSelectChecksFiltersByGroup(t *testing.T) {
	checks, err := selectChecks([]string{"lint"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(checks) == 0 {
		t.Fatal("expected at least one lint check")
	}
	for _, c := range checks {
		if c.group != "lint" {
			t.Fatalf("got non-lint check %q (group %q)", c.name, c.group)
		}
	}
}

func TestSelectChecksRejectsUnknownGroup(t *testing.T) {
	if _, err := selectChecks([]string{"bogus"}); err == nil {
		t.Fatal("expected an error for an unknown --only value")
	}
}

func TestIdentityMatches(t *testing.T) {
	const author = "Jane Doe <jane@example.com>"
	const committer = "Com Mitter <com@example.com>"
	cases := []struct {
		name    string
		signers []string
		want    bool
	}{
		{"matches author", []string{author}, true},
		{"matches committer", []string{committer}, true},
		{"author among several", []string{"Other One <o@e.com>", author}, true},
		{"present but wrong identity", []string{"Other One <o@e.com>"}, false},
		{"no sign-off", []string{""}, false},
	}
	for _, c := range cases {
		if got := identityMatches(c.signers, author, committer); got != c.want {
			t.Errorf("%s: identityMatches(%q) = %v, want %v", c.name, c.signers, got, c.want)
		}
	}

	// A dash-prefixed identity must match when it is the author's own identity.
	if !identityMatches([]string{"-dash name <d@e.com>"}, "-dash name <d@e.com>", committer) {
		t.Error("dash-prefixed author identity should match its own sign-off")
	}
}

func TestExecuteCheckRejectsArgs(t *testing.T) {
	if err := executeCheck([]string{"extra"}); err == nil {
		t.Fatal("expected an error when positional arguments are passed")
	}
}

func TestRunChecksReportsAndFails(t *testing.T) {
	old := checkStdout
	var buf bytes.Buffer
	checkStdout = &buf
	defer func() { checkStdout = old }()

	checks := []check{
		{name: "passing", run: func(checkContext) (string, error) { return "", nil }},
		{name: "failing", run: func(checkContext) (string, error) { return "some detail", errors.New("boom") }},
	}
	err := runChecks(checkContext{}, checks)
	if !errors.Is(err, errChecksFailed) {
		t.Fatalf("got err %v, want errChecksFailed", err)
	}
	out := buf.String()
	if !strings.Contains(out, passMark+" passing") {
		t.Errorf("missing pass line in:\n%s", out)
	}
	if !strings.Contains(out, failMark+" failing") {
		t.Errorf("missing fail line in:\n%s", out)
	}
	if !strings.Contains(out, "1/2 checks passed") {
		t.Errorf("missing summary in:\n%s", out)
	}
	if !strings.Contains(out, "some detail") {
		t.Errorf("failure output not shown in:\n%s", out)
	}
}

func TestRunChecksUsesFixVariantWhenRequested(t *testing.T) {
	old := checkStdout
	checkStdout = &bytes.Buffer{}
	defer func() { checkStdout = old }()

	fixCalled := false
	checks := []check{{
		name:    "fixable",
		fixable: true,
		run:     func(checkContext) (string, error) { return "", errors.New("would fail") },
		fix:     func(checkContext) (string, error) { fixCalled = true; return "", nil },
	}}
	if err := runChecks(checkContext{fix: true}, checks); err != nil {
		t.Fatalf("expected success after fix, got %v", err)
	}
	if !fixCalled {
		t.Fatal("fix variant was not called under --fix")
	}
}

// TestRunDCODetectsUnsignedCommit builds a tiny repo with a signed base commit
// and an unsigned commit on top, then confirms runDCO flags only the unsigned
// one relative to --base - the fork scenario VERIFY_BASE covers.
func TestRunDCODetectsUnsignedCommit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	run("init", "-q")
	run("config", "user.name", "Tester")
	run("config", "user.email", "tester@example.com")
	// DCO sign-off is a trailer, not a cryptographic signature; disable gpgsign
	// so an inherited commit.gpgsign=true with no key can't fail the fixture.
	run("config", "commit.gpgsign", "false")
	run("commit", "--allow-empty", "-s", "-m", "base commit")
	run("branch", "base")
	run("commit", "--allow-empty", "-m", "unsigned change")

	ctx := checkContext{repoRoot: dir, base: "base"}

	out, err := runDCO(ctx)
	if err == nil {
		t.Fatalf("expected runDCO to fail on the unsigned commit; output:\n%s", out)
	}
	if !strings.Contains(out, "unsigned change") {
		t.Errorf("expected the unsigned commit to be named, got:\n%s", out)
	}

	// A commit carrying a Signed-off-by under a different identity than its
	// author must still be flagged - a bare sign-off line is not enough.
	run("branch", "-f", "base", "HEAD")
	run("commit", "--allow-empty", "-m", "mismatched signoff\n\nSigned-off-by: Someone Else <other@example.com>")
	if out, err := runDCO(ctx); err == nil {
		t.Fatalf("expected runDCO to fail on a sign-off that does not match the author; output:\n%s", out)
	} else if !strings.Contains(out, "mismatched signoff") {
		t.Errorf("expected the mismatched commit to be named, got:\n%s", out)
	}

	// With base at HEAD there are no commits ahead, so it must pass.
	run("branch", "-f", "base", "HEAD")
	if out, err := runDCO(ctx); err != nil {
		t.Fatalf("expected pass when no commits are ahead of base, got %v\n%s", err, out)
	}
}

// TestRunDCOAcceptsRemediation confirms an unsigned commit is accepted when a
// later commit by the same author adds a valid DCO remediation declaration -
// the workflow Meshery allows via .github/dco.yml.
func TestRunDCOAcceptsRemediation(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	run("init", "-q")
	run("config", "user.name", "Tester")
	run("config", "user.email", "tester@example.com")
	// DCO sign-off is a trailer, not a cryptographic signature; disable gpgsign
	// so an inherited commit.gpgsign=true with no key can't fail the fixture.
	run("config", "commit.gpgsign", "false")
	run("commit", "--allow-empty", "-s", "-m", "base commit")
	run("branch", "base")

	// An unsigned commit, then a remediation commit by the same author.
	run("commit", "--allow-empty", "-m", "unsigned change")
	head := strings.TrimSpace(func() string {
		cmd := exec.Command("git", "rev-parse", "HEAD")
		cmd.Dir = dir
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("rev-parse: %v", err)
		}
		return string(out)
	}())
	author := "Tester <tester@example.com>"
	msg := "remediation\n\nI, " + author + ", hereby add my Signed-off-by to this commit: " + head + "\n\nSigned-off-by: " + author
	run("commit", "--allow-empty", "-m", msg)

	ctx := checkContext{repoRoot: dir, base: "base"}
	if out, err := runDCO(ctx); err != nil {
		t.Fatalf("expected remediated commit to pass DCO, got %v\n%s", err, out)
	}
}
