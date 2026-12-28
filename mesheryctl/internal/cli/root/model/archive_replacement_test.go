package model

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/outputfile"
	"github.com/stretchr/testify/require"
)

func refusesArchiveReplacement() bool {
	if noCGOArchiveDarwin {
		return true
	}
	switch runtime.GOOS {
	case "freebsd", "openbsd", "netbsd", "dragonfly", "aix", "solaris":
		return true
	}
	return false
}

func archiveRefusalMessage() string {
	if noCGOArchiveDarwin {
		return "cgo disabled"
	}
	return "cannot guarantee native ACL preservation"
}

func TestArchiveReplacementLongName(t *testing.T) {
	dir := t.TempDir()
	if runtime.GOOS == "windows" && len(dir)+245 > 260 {
		t.Skip("temporary directory leaves insufficient room for a long path on Windows")
	}
	path := filepath.Join(dir, strings.Repeat("a", 240)+".tar")
	err := outputfile.Save(path, 0o644, func(f *os.File) error {
		_, err := f.WriteString("new archive")
		return err
	})
	require.NoError(t, err)
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "new archive", string(got))
}

func TestArchiveReplacementDetectsChangedDestination(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not allow renaming an open destination")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "archive.tar")
	require.NoError(t, os.WriteFile(path, []byte("original"), 0o600))
	writerCalled := false
	err := outputfile.Save(path, 0o600, func(f *os.File) error {
		writerCalled = true
		if _, err := f.WriteString("replacement"); err != nil {
			return err
		}
		if err := os.Rename(path, path+".old"); err != nil {
			return err
		}
		return os.WriteFile(path, []byte("concurrent"), 0o600)
	})
	if refusesArchiveReplacement() {
		require.ErrorContains(t, err, archiveRefusalMessage())
		require.False(t, writerCalled)
	} else {
		require.ErrorContains(t, err, "archive changed")
	}
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	if refusesArchiveReplacement() {
		require.Equal(t, "original", string(got))
	} else {
		require.Equal(t, "concurrent", string(got))
	}
}

func TestArchiveReplacementDetectsChangedSymlink(t *testing.T) {
	dir := t.TempDir()
	first, second := filepath.Join(dir, "first.tar"), filepath.Join(dir, "second.tar")
	link := filepath.Join(dir, "model.tar")
	require.NoError(t, os.WriteFile(first, []byte("first"), 0o600))
	require.NoError(t, os.WriteFile(second, []byte("second"), 0o600))
	if err := os.Symlink(first, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	writerCalled := false
	err := outputfile.Save(link, 0o600, func(f *os.File) error {
		writerCalled = true
		if _, err := f.WriteString("replacement"); err != nil {
			return err
		}
		if err := os.Remove(link); err != nil {
			return err
		}
		return os.Symlink(second, link)
	})
	if refusesArchiveReplacement() {
		require.ErrorContains(t, err, archiveRefusalMessage())
		require.False(t, writerCalled)
	} else {
		require.ErrorContains(t, err, "archive path changed")
	}
	if refusesArchiveReplacement() {
		target, readErr := os.Readlink(link)
		require.NoError(t, readErr)
		require.Equal(t, first, target)
	}
	for _, tc := range []struct{ path, expected string }{{first, "first"}, {second, "second"}} {
		got, err := os.ReadFile(tc.path)
		require.NoError(t, err)
		require.Equal(t, tc.expected, string(got))
	}
}
