package model

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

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

func TestArchiveReplacementCloseFailure(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "archive.tar")
	require.NoError(t, os.WriteFile(path, []byte("original"), 0o600))
	closeErr := errors.New("delayed close failure")
	oldClose := closeArchiveTempFile
	closeArchiveTempFile = func(f *os.File) error {
		if err := f.Close(); err != nil {
			return err
		}
		return closeErr
	}
	t.Cleanup(func() { closeArchiveTempFile = oldClose })
	writerCalled := false
	err := saveArchiveFile(path, 0o600, func(f *os.File) error {
		writerCalled = true
		_, err := f.WriteString("replacement")
		return err
	})
	if refusesArchiveReplacement() {
		require.ErrorContains(t, err, archiveRefusalMessage())
		require.False(t, writerCalled)
	} else {
		require.ErrorIs(t, err, closeErr)
	}
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "original", string(got))
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1)
}

func TestNewArchiveCloseFailure(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "archive.tar")
	closeErr := errors.New("delayed close failure")
	oldClose := closeArchiveTempFile
	closeArchiveTempFile = func(f *os.File) error {
		if err := f.Close(); err != nil {
			return err
		}
		return closeErr
	}
	t.Cleanup(func() { closeArchiveTempFile = oldClose })
	err := saveArchiveFile(path, 0o600, func(f *os.File) error {
		_, err := f.WriteString("archive")
		return err
	})
	require.ErrorIs(t, err, closeErr)
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Empty(t, entries)
}

func TestArchiveReplacementLongName(t *testing.T) {
	dir := t.TempDir()
	if runtime.GOOS == "windows" && len(dir)+245 > 260 {
		t.Skip("temporary directory leaves insufficient room for a long path on Windows")
	}
	path := filepath.Join(dir, strings.Repeat("a", 240)+".tar")
	err := saveArchiveFile(path, 0o644, func(f *os.File) error {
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
	err := saveArchiveFile(path, 0o600, func(f *os.File) error {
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
	err := saveArchiveFile(link, 0o600, func(f *os.File) error {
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
