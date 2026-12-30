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
	"io"
	"os"
	"os/exec"
	"sort"
	"strings"

	"github.com/spf13/cobra"
)

// Flags for `dev check`.
var (
	checkFix  bool
	checkOnly []string
	checkBase string
	checkRace bool
)

// checkStdout is where results are written; tests replace it to capture output.
var checkStdout io.Writer = os.Stdout

const (
	passMark = "\u2713" // ✓
	failMark = "\u2717" // ✗
)

// checkContext carries the resolved settings every check needs.
type checkContext struct {
	repoRoot string
	base     string
	race     bool
	fix      bool
}

// check is one verification step that mirrors a job in go-testing-ci.yml or
// error-codes-updater.yaml. run returns output that is shown only when the
// check fails. When fixable and --fix is set, fix is called instead of run to
// auto-apply changes.
type check struct {
	order   int
	name    string
	group   string // selector for --only: fmt, lint, errors, test, dco
	fixable bool
	run     func(ctx checkContext) (string, error)
	fix     func(ctx checkContext) (string, error)
}

// checkRegistry is populated from each check file's init so the set can grow
// without editing a central list.
var checkRegistry []check

func registerCheck(c check) { checkRegistry = append(checkRegistry, c) }

// checkGroups is the set of valid --only selectors.
var checkGroups = map[string]bool{"fmt": true, "lint": true, "errors": true, "test": true, "dco": true}

var checkCmd = &cobra.Command{
	Use:   "check",
	Short: "Run the required Go CI checks locally before pushing",
	Long: `Check reproduces the Go checks that run in CI (go-testing-ci.yml and
error-codes-updater.yaml) - formatting, golangci-lint, the ORDER BY lint, the
MeshKit error code analysis, short unit tests and DCO sign-offs - so you can
catch failures before you push. It is the mesheryctl equivalent of 'make verify':
lint and formatting look only at your changes relative to --base, so a clean
master passes. Use --fix to auto-apply the formatting and lint fixes.`,
	Example: `
// Run every check
mesheryctl dev check

// Run only formatting and lint, and auto-fix what can be fixed
mesheryctl dev check --only fmt,lint --fix

// Check only the MeshKit error codes after adding or changing an error
mesheryctl dev check --only errors

// Compare against a differently named upstream remote
mesheryctl dev check --base upstream/master`,
	// dev check is a pass/fail verification command. mesheryctl's root.Execute
	// does not propagate a non-zero exit code, but the pre-push hooks and CI that
	// call this command need one (and the issue's acceptance criteria require it),
	// so the command exits explicitly on failure. The testable logic lives in
	// executeCheck; only this thin wrapper calls os.Exit. Errors are not
	// silenced: RunE never returns one, so cobra prints only flag errors.
	SilenceUsage: true,
	RunE: func(_ *cobra.Command, args []string) error {
		if err := executeCheck(args); err != nil {
			if !errors.Is(err, errChecksFailed) {
				_, _ = fmt.Fprintln(os.Stderr, "Error:", err)
			}
			os.Exit(1)
		}
		return nil
	},
}

// errChecksFailed signals that at least one check failed. runChecks has already
// printed the per-check lines and summary, so the RunE wrapper exits without
// printing anything more.
var errChecksFailed = errors.New("one or more checks failed")

// executeCheck resolves the repository and selected checks, then runs them. It
// is separated from RunE so tests can exercise it without triggering os.Exit.
func executeCheck(args []string) error {
	if len(args) != 0 {
		return fmt.Errorf("too many arguments\n\nUsage: mesheryctl dev check\nRun 'mesheryctl dev check --help' for the detailed help message")
	}
	root, err := repoRoot()
	if err != nil {
		return fmt.Errorf("mesheryctl dev check must run inside the Meshery git repository: %w", err)
	}
	selected, err := selectChecks(checkOnly)
	if err != nil {
		return err
	}
	ctx := checkContext{repoRoot: root, base: checkBase, race: checkRace, fix: checkFix}
	return runChecks(ctx, selected)
}

func init() {
	checkCmd.Flags().BoolVar(&checkFix, "fix", false, "auto-apply fixes for checks that support it (gofmt, golangci-lint)")
	checkCmd.Flags().StringSliceVar(&checkOnly, "only", nil, "run only the named checks (comma-separated): fmt, lint, errors, test, dco")
	checkCmd.Flags().StringVar(&checkBase, "base", "origin/master", "upstream ref that formatting, lint and DCO compare against")
	checkCmd.Flags().BoolVar(&checkRace, "race", false, "run unit tests with the race detector (needs CGO and a C toolchain)")

	registerCheck(check{order: 10, name: "gofmt (changed files)", group: "fmt", fixable: true, run: runGofmt, fix: fixGofmt})
	registerCheck(check{order: 50, name: "DCO sign-off (commits ahead of base)", group: "dco", fixable: false, run: runDCO})
}

// selectChecks returns the registry sorted by order, filtered to the requested
// groups when --only is set. An unknown group name is rejected.
func selectChecks(only []string) ([]check, error) {
	all := make([]check, len(checkRegistry))
	copy(all, checkRegistry)
	sort.Slice(all, func(i, j int) bool { return all[i].order < all[j].order })

	if len(only) == 0 {
		return all, nil
	}
	want := map[string]bool{}
	for _, o := range only {
		o = strings.ToLower(strings.TrimSpace(o))
		if !checkGroups[o] {
			return nil, fmt.Errorf("unknown check %q in --only (choose from: fmt, lint, errors, test, dco)", o)
		}
		want[o] = true
	}
	var sel []check
	for _, c := range all {
		if want[c.group] {
			sel = append(sel, c)
		}
	}
	return sel, nil
}

// runChecks runs each check (or its fix variant under --fix), prints a per-check
// line and a summary, and returns a non-nil error if any check failed.
func runChecks(ctx checkContext, checks []check) error {
	failed := 0
	fixableLeft := false
	for _, c := range checks {
		var out string
		var err error
		if ctx.fix && c.fixable && c.fix != nil {
			out, err = c.fix(ctx)
		} else {
			out, err = c.run(ctx)
			if err != nil && c.fixable {
				fixableLeft = true
			}
		}
		if err != nil {
			failed++
			_, _ = fmt.Fprintf(checkStdout, "  %s %s\n", failMark, c.name)
			if trimmed := strings.TrimSpace(out); trimmed != "" {
				_, _ = fmt.Fprintln(checkStdout, indent(trimmed))
			} else {
				// A check can fail with no output (e.g. base resolution failed).
				// Surface the error so the user sees the cause, not just the mark.
				_, _ = fmt.Fprintln(checkStdout, indent(err.Error()))
			}
			continue
		}
		_, _ = fmt.Fprintf(checkStdout, "  %s %s\n", passMark, c.name)
	}

	total := len(checks)
	_, _ = fmt.Fprintf(checkStdout, "\n%d/%d checks passed\n", total-failed, total)
	if failed > 0 {
		if fixableLeft && !ctx.fix {
			_, _ = fmt.Fprintln(checkStdout, "run with --fix to auto-apply the formatting and lint fixes")
		}
		return errChecksFailed
	}
	return nil
}

func indent(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = "      " + l
	}
	return strings.Join(lines, "\n")
}

// repoRoot returns the top level of the git repository the command runs in.
func repoRoot() (string, error) {
	out, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return "", fmt.Errorf("not a git repository, or git is not installed: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

// cmdFailure formats a failed subprocess for display: its own output when it
// produced any, otherwise the execution error (e.g. a missing binary leaves the
// output empty) qualified with the directory it ran in.
func cmdFailure(dir, out string, err error) string {
	if trimmed := strings.TrimSpace(out); trimmed != "" {
		return trimmed
	}
	return fmt.Sprintf("%v (in %s)", err, dir)
}

// baseRef resolves the comparison point for gofmt and DCO: the merge-base of
// HEAD and base, or base itself when no merge-base exists. This keeps a clean
// master passing, since there is then nothing between base and HEAD.
func baseRef(repoRoot, base string) (string, error) {
	if mb, err := gitOutput(repoRoot, "merge-base", "HEAD", base); err == nil {
		if m := strings.TrimSpace(mb); m != "" {
			return m, nil
		}
	}
	rp, err := gitOutput(repoRoot, "rev-parse", base)
	if err != nil {
		return "", fmt.Errorf("cannot resolve --base %q (set --base to your upstream ref, e.g. upstream/master)", base)
	}
	return strings.TrimSpace(rp), nil
}

// runAt runs name with args in dir and returns the combined output.
func runAt(dir, name string, args ...string) (string, error) {
	c := exec.Command(name, args...)
	c.Dir = dir
	out, err := c.CombinedOutput()
	return string(out), err
}

func gitOutput(dir string, args ...string) (string, error) {
	return runAt(dir, "git", args...)
}

// changedGoFiles lists the Go files that differ from the resolved base, so the
// formatting check only looks at the contributor's own changes.
func changedGoFiles(ctx checkContext) ([]string, error) {
	// --merge-base diffs from the fork point of base and HEAD, so files that the
	// base branch changed after the fork point (but this branch did not touch)
	// never enter the set. -z yields NUL-separated, unquoted paths so names with
	// non-ASCII bytes (e.g. "café.go") are forwarded to gofmt verbatim.
	out, err := gitOutput(ctx.repoRoot, "diff", "--merge-base", ctx.base, "--name-only", "--diff-filter=ACMR", "-z", "--", "*.go")
	if err != nil {
		return nil, fmt.Errorf("cannot diff against --base %q (set --base to your upstream ref, e.g. upstream/master): %s", ctx.base, strings.TrimSpace(out))
	}
	var files []string
	for _, f := range strings.Split(out, "\x00") {
		if f != "" {
			files = append(files, f)
		}
	}
	return files, nil
}

func runGofmt(ctx checkContext) (string, error) {
	files, err := changedGoFiles(ctx)
	if err != nil {
		return "", err
	}
	if len(files) == 0 {
		return "", nil
	}
	// "--" terminates gofmt's options so a changed file whose name begins with a
	// dash (e.g. "-example.go") is treated as a path, not a flag.
	out, err := runAt(ctx.repoRoot, "gofmt", append([]string{"-l", "--"}, files...)...)
	if err != nil {
		return out, fmt.Errorf("gofmt failed")
	}
	if strings.TrimSpace(out) != "" {
		return "not gofmt-formatted:\n" + out, fmt.Errorf("unformatted files")
	}
	return "", nil
}

func fixGofmt(ctx checkContext) (string, error) {
	files, err := changedGoFiles(ctx)
	if err != nil {
		return "", err
	}
	if len(files) == 0 {
		return "", nil
	}
	if out, err := runAt(ctx.repoRoot, "gofmt", append([]string{"-w", "--"}, files...)...); err != nil {
		return out, fmt.Errorf("gofmt -w failed")
	}
	return "", nil
}

// identityMatches reports whether any Signed-off-by trailer value equals the
// commit's author or committer identity. This mirrors the DCO check enforced in
// CI: a mere "Signed-off-by:" line is not enough - the sign-off must belong to
// the author or committer, so a sign-off under a different identity is rejected.
func identityMatches(signers []string, author, committer string) bool {
	for _, s := range signers {
		s = strings.TrimSpace(s)
		if s != "" && (s == author || s == committer) {
			return true
		}
	}
	return false
}

func runDCO(ctx checkContext) (string, error) {
	base, err := baseRef(ctx.repoRoot, ctx.base)
	if err != nil {
		return "", err
	}
	out, err := gitOutput(ctx.repoRoot, "rev-list", "--no-merges", base+"..HEAD")
	if err != nil {
		return out, fmt.Errorf("git rev-list failed")
	}
	var missing []string
	for _, c := range strings.Fields(strings.TrimSpace(out)) {
		trailers, err := gitOutput(ctx.repoRoot, "log", "-1", "--format=%(trailers:key=Signed-off-by,valueonly)", c)
		if err != nil {
			return trailers, fmt.Errorf("git log failed for %s", c)
		}
		author, _ := gitOutput(ctx.repoRoot, "log", "-1", "--format=%an <%ae>", c)
		committer, _ := gitOutput(ctx.repoRoot, "log", "-1", "--format=%cn <%ce>", c)
		author = strings.TrimSpace(author)
		committer = strings.TrimSpace(committer)
		signers := strings.Split(strings.TrimSpace(trailers), "\n")
		if identityMatches(signers, author, committer) || hasRemediation(ctx.repoRoot, base, c, author) {
			continue
		}
		subj, _ := gitOutput(ctx.repoRoot, "log", "-1", "--format=%h %s", c)
		missing = append(missing, strings.TrimSpace(subj))
	}
	if len(missing) > 0 {
		return "missing or mismatched Signed-off-by (must match the commit author or committer):\n" + strings.Join(missing, "\n") + "\nsign commits with: git commit -s", fmt.Errorf("%d commit(s) without a valid sign-off", len(missing))
	}
	return "", nil
}

// hasRemediation reports whether an unsigned commit has a valid DCO remediation:
// a later commit in base..HEAD, by the same author, whose body carries the exact
// declaration line and whose own sign-off matches that author. Meshery allows
// this workflow (.github/dco.yml), mirroring the contract in the Makefile.
func hasRemediation(repoRoot, base, commit, author string) bool {
	declaration := fmt.Sprintf("I, %s, hereby add my Signed-off-by to this commit: %s", author, commit)
	out, err := gitOutput(repoRoot, "log", "-F", "--grep", "hereby add my Signed-off-by to this commit: "+commit, "--format=%H", base+"..HEAD")
	if err != nil {
		return false
	}
	for _, r := range strings.Fields(strings.TrimSpace(out)) {
		ra, _ := gitOutput(repoRoot, "log", "-1", "--format=%an <%ae>", r)
		if strings.TrimSpace(ra) != author {
			continue
		}
		body, _ := gitOutput(repoRoot, "log", "-1", "--format=%B", r)
		trailers, _ := gitOutput(repoRoot, "log", "-1", "--format=%(trailers:key=Signed-off-by,valueonly)", r)
		if !identityMatches(strings.Split(strings.TrimSpace(trailers), "\n"), author, author) {
			continue
		}
		for _, line := range strings.Split(body, "\n") {
			if strings.TrimSpace(line) == declaration {
				return true
			}
		}
	}
	return false
}
