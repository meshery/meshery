package outputfile

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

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
