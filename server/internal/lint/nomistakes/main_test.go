package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeRunner struct {
	outputs map[string][]byte
	errors  map[string]error
	calls   []string
}

func (f *fakeRunner) key(name string, args ...string) string {
	return name + " " + strings.Join(args, " ")
}

func (f *fakeRunner) output(name string, args ...string) ([]byte, error) {
	k := f.key(name, args...)
	f.calls = append(f.calls, k)
	if err, ok := f.errors[k]; ok {
		return f.outputs[k], err
	}
	if out, ok := f.outputs[k]; ok {
		return out, nil
	}
	return nil, nil
}

func (f *fakeRunner) run(name string, args ...string) error {
	k := f.key(name, args...)
	f.calls = append(f.calls, k)
	return f.errors[k]
}

func TestRunCLI_ArgValidation(t *testing.T) {
	r := &fakeRunner{}
	assert.Error(t, runCLI(nil, r, os.Stdout))
	assert.Error(t, runCLI([]string{"unknown"}, r, os.Stdout))
	assert.Error(t, runCLI([]string{"lint", "extra"}, r, os.Stdout))
}

func TestFilterGoFiles(t *testing.T) {
	in := []string{
		`server\handlers\load_test_handler.go`,
		`server\handlers\backslash_only.go`,
		`mesheryctl/internal/cli/root/system/check.go`,
		`server/tools/gen.go`,
		`server/policies/wasm/main.go`,
		`server/internal/graphql/generated/gen.go`,
		`server/meshes/meshops.pb.go`,
		`server/models/foo.generated.go`,
		`ui/pages/index.tsx`,
		`server/handlers/load_test_handler.go`,
	}
	got := filterGoFiles(in)
	assert.Equal(t, []string{
		"mesheryctl/internal/cli/root/system/check.go",
		"server/handlers/backslash_only.go",
		"server/handlers/load_test_handler.go",
	}, got)
}

func TestPackageDirs_NormalizesBackslashes(t *testing.T) {
	tmp := t.TempDir()
	origWD, err := os.Getwd()
	require.NoError(t, err)
	require.NoError(t, os.Chdir(tmp))
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	pkgDir := filepath.Join(tmp, "server", "handlers")
	require.NoError(t, os.MkdirAll(pkgDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(pkgDir, "a.go"), []byte("package handlers\n"), 0o644))

	dirs := packageDirs([]string{
		`server\handlers\a.go`,
		`server/handlers/b.go`,
	})
	assert.Equal(t, []string{"./server/handlers"}, dirs)
}

func TestRunLint_EmptyDiff(t *testing.T) {
	r := &fakeRunner{
		outputs: map[string][]byte{
			"git merge-base upstream/master HEAD": []byte("abc123\n"),
		},
	}
	require.NoError(t, runCLI([]string{"lint"}, r, os.Stdout))
	assert.Len(t, r.calls, 2)
}

func TestRunLint_PropagatesToolFailure(t *testing.T) {
	tmp := t.TempDir()
	origWD, err := os.Getwd()
	require.NoError(t, err)
	require.NoError(t, os.Chdir(tmp))
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	pkgDir := filepath.Join(tmp, "server", "handlers")
	require.NoError(t, os.MkdirAll(pkgDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(pkgDir, "a.go"), []byte("package handlers\n"), 0o644))

	r := &fakeRunner{
		outputs: map[string][]byte{
			"git merge-base upstream/master HEAD":                                                       []byte("abc123\n"),
			"git diff --name-only --no-renames --diff-filter=ACMRD abc123..HEAD -- server/ mesheryctl/": []byte("server/handlers/a.go\n"),
		},
		errors: map[string]error{
			"golangci-lint run --config=.github/.golangci.yml ./server/handlers": errors.New("exit status 1"),
		},
	}

	err = runCLI([]string{"lint"}, r, os.Stdout)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "exit status 1")
}

func TestMergeBase_EmptyOutput(t *testing.T) {
	r := &fakeRunner{
		outputs: map[string][]byte{
			"git merge-base upstream/master HEAD": []byte("   \n"),
			"git merge-base origin/master HEAD":   []byte(""),
			"git rev-parse HEAD~1":                []byte("\n"),
		},
	}

	base, err := mergeBase(r)
	require.Error(t, err)
	assert.Empty(t, base)
	assert.Contains(t, err.Error(), "git returned an empty base commit")
}

func TestMergeBase_FallbackOrder(t *testing.T) {
	t.Run("uses upstream/master when available", func(t *testing.T) {
		r := &fakeRunner{
			outputs: map[string][]byte{
				"git merge-base upstream/master HEAD": []byte("upstream-sha\n"),
			},
		}
		base, err := mergeBase(r)
		require.NoError(t, err)
		assert.Equal(t, "upstream-sha", base)
		assert.Equal(t, []string{
			"git merge-base upstream/master HEAD",
		}, r.calls)
	})

	t.Run("falls back to origin/master when upstream/master fails", func(t *testing.T) {
		r := &fakeRunner{
			errors: map[string]error{
				"git merge-base upstream/master HEAD": errors.New("unknown revision"),
			},
			outputs: map[string][]byte{
				"git merge-base origin/master HEAD": []byte("origin-sha\n"),
			},
		}
		base, err := mergeBase(r)
		require.NoError(t, err)
		assert.Equal(t, "origin-sha", base)
		assert.Equal(t, []string{
			"git merge-base upstream/master HEAD",
			"git merge-base origin/master HEAD",
		}, r.calls)
	})

	t.Run("falls back to HEAD~1 when upstream and origin fail", func(t *testing.T) {
		r := &fakeRunner{
			errors: map[string]error{
				"git merge-base upstream/master HEAD": errors.New("unknown revision"),
				"git merge-base origin/master HEAD":   errors.New("unknown revision"),
			},
			outputs: map[string][]byte{
				"git rev-parse HEAD~1": []byte("head-parent-sha\n"),
			},
		}
		base, err := mergeBase(r)
		require.NoError(t, err)
		assert.Equal(t, "head-parent-sha", base)
		assert.Equal(t, []string{
			"git merge-base upstream/master HEAD",
			"git merge-base origin/master HEAD",
			"git rev-parse HEAD~1",
		}, r.calls)
	})
}

func TestRunFormat_RunsGofmt(t *testing.T) {
	r := &fakeRunner{
		outputs: map[string][]byte{
			"git merge-base upstream/master HEAD":                                   []byte("abc123\n"),
			"git diff --name-only --diff-filter=ACMR abc123 -- server/ mesheryctl/": []byte("server\\handlers\\a.go\n"),
			"git ls-files --others --exclude-standard -- server/ mesheryctl/":       []byte("mesheryctl/cmd/b.go\n"),
		},
	}
	require.NoError(t, runCLI([]string{"format"}, r, os.Stdout))
	assert.Contains(t, r.calls, "gofmt -w mesheryctl/cmd/b.go server/handlers/a.go")
}
