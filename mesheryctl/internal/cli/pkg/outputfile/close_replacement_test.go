//go:build linux || windows || (darwin && cgo)

package outputfile

import (
	"errors"
	"os"
	"path/filepath"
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
	err := Save(path, 0o600, func(f *os.File) error {
		_, err := f.WriteString("replacement")
		return err
	})
	require.ErrorIs(t, err, closeErr)
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "original", string(got))
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1)
}
