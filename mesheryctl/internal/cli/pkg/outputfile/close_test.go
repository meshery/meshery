package outputfile

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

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
	err := Save(path, 0o600, func(f *os.File) error {
		writerCalled = true
		_, err := f.WriteString("replacement")
		return err
	})
	if noCGOArchiveDarwin {
		require.ErrorContains(t, err, "cgo disabled")
		require.False(t, writerCalled)
	} else if runtime.GOOS == "freebsd" || runtime.GOOS == "netbsd" || runtime.GOOS == "openbsd" || runtime.GOOS == "dragonfly" || runtime.GOOS == "aix" || runtime.GOOS == "solaris" {
		require.ErrorContains(t, err, "cannot guarantee native ACL preservation")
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
	err := Save(path, 0o600, func(f *os.File) error {
		_, err := f.WriteString("archive")
		return err
	})
	require.ErrorIs(t, err, closeErr)
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Empty(t, entries)
}
