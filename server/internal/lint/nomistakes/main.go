package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

type runner interface {
	output(name string, args ...string) ([]byte, error)
	run(name string, args ...string) error
}

type execRunner struct{}

func (execRunner) output(name string, args ...string) ([]byte, error) {
	cmd := exec.Command(name, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if stderr.Len() > 0 {
			return out, fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
		}
		return out, fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return out, nil
}

func (execRunner) run(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return nil
}

func main() {
	// The repository targets Go 1.26.4, but developer machines may have a
	// newer toolchain installed. golangci-lint's type checker cannot read the
	// export data produced by a newer Go, so force the toolchain used by the
	// lint/format subprocesses to the module's declared version.
	if toolchain := os.Getenv("GOTOOLCHAIN"); toolchain == "" || toolchain == "auto" {
		_ = os.Setenv("GOTOOLCHAIN", "go1.26.4")
	}
	if err := runCLI(os.Args[1:], execRunner{}, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func runCLI(args []string, r runner, stdout *os.File) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: nomistakes <lint|format>")
	}
	switch args[0] {
	case "lint":
		return runLint(r, stdout)
	case "format":
		return runFormat(r)
	default:
		return fmt.Errorf("unknown subcommand %q (expected lint or format)", args[0])
	}
}

func mergeBase(r runner) (string, error) {
	candidates := [][]string{
		{"merge-base", "upstream/master", "HEAD"},
		{"merge-base", "origin/master", "HEAD"},
		{"rev-parse", "HEAD~1"},
	}
	var lastErr error
	for _, args := range candidates {
		out, err := r.output("git", args...)
		if err == nil {
			base := strings.TrimSpace(string(out))
			if base != "" {
				return base, nil
			}
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("git returned an empty base commit")
	}
	return "", fmt.Errorf("failed to determine base commit: %w", lastErr)
}

func toSlash(p string) string {
	return strings.ReplaceAll(p, "\\", "/")
}

func filterGoFiles(paths []string) []string {
	seen := make(map[string]struct{}, len(paths))
	var out []string
	for _, raw := range paths {
		p := strings.TrimSpace(toSlash(raw))
		if p == "" || !strings.HasSuffix(p, ".go") {
			continue
		}
		if !strings.HasPrefix(p, "server/") && !strings.HasPrefix(p, "mesheryctl/") {
			continue
		}
		if strings.HasPrefix(p, "server/tools/") ||
			strings.HasPrefix(p, "server/policies/wasm/") ||
			strings.HasPrefix(p, "server/internal/graphql/generated/") {
			continue
		}
		if strings.HasSuffix(p, ".pb.go") || strings.HasSuffix(p, ".generated.go") {
			continue
		}
		if _, ok := seen[p]; !ok {
			seen[p] = struct{}{}
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

func splitLines(b []byte) []string {
	raw := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
	var out []string
	for _, line := range raw {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func existingFiles(paths []string) []string {
	var out []string
	for _, raw := range paths {
		p := toSlash(raw)
		if info, err := os.Stat(filepath.FromSlash(p)); err == nil && !info.IsDir() {
			out = append(out, p)
		}
	}
	return out
}

func packageDirs(paths []string) []string {
	seen := make(map[string]struct{})
	var dirs []string
	for _, p := range paths {
		d := path.Dir(toSlash(p))
		if _, ok := seen[d]; ok {
			continue
		}
		seen[d] = struct{}{}
		matches, err := filepath.Glob(filepath.Join(filepath.FromSlash(d), "*.go"))
		if err == nil && len(matches) > 0 {
			dirs = append(dirs, "./"+d)
		}
	}
	sort.Strings(dirs)
	return dirs
}

func runLint(r runner, stdout *os.File) error {
	base, err := mergeBase(r)
	if err != nil {
		return err
	}
	out, err := r.output("git", "diff", "--name-only", "--no-renames", "--diff-filter=ACMRD", base+"..HEAD", "--", "server/", "mesheryctl/")
	if err != nil {
		return err
	}
	changed := filterGoFiles(splitLines(out))
	if len(changed) == 0 {
		return nil
	}

	if existing := existingFiles(changed); len(existing) > 0 {
		args := append([]string{"-l"}, existing...)
		unformatted, err := r.output("gofmt", args...)
		if err != nil {
			return err
		}
		if trimmed := strings.TrimSpace(string(unformatted)); trimmed != "" {
			_, _ = fmt.Fprintln(stdout, trimmed)
			return fmt.Errorf("gofmt found unformatted files")
		}
	}

	if pkgs := packageDirs(changed); len(pkgs) > 0 {
		lintArgs := append([]string{"run", "--config=.github/.golangci.yml"}, pkgs...)
		if err := r.run("golangci-lint", lintArgs...); err != nil {
			return err
		}
		orderArgs := append([]string{"run", "./server/internal/lint/orderby/cmd/orderbylint"}, pkgs...)
		if err := r.run("go", orderArgs...); err != nil {
			return err
		}
	}
	return nil
}

func runFormat(r runner) error {
	base, err := mergeBase(r)
	if err != nil {
		return err
	}
	diffOut, err := r.output("git", "diff", "--name-only", "--diff-filter=ACMR", base, "--", "server/", "mesheryctl/")
	if err != nil {
		return err
	}
	untrackedOut, err := r.output("git", "ls-files", "--others", "--exclude-standard", "--", "server/", "mesheryctl/")
	if err != nil {
		return err
	}
	all := append(splitLines(diffOut), splitLines(untrackedOut)...)
	changed := filterGoFiles(all)
	if len(changed) == 0 {
		return nil
	}
	args := append([]string{"-w"}, changed...)
	return r.run("gofmt", args...)
}
