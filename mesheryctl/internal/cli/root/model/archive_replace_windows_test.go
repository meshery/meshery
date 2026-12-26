package model

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestReplaceArchiveRestoresBackupOnPartialFailure(t *testing.T) {
	dir := t.TempDir()
	destination := filepath.Join(dir, "archive")
	staged := filepath.Join(dir, "staged")
	require.NoError(t, os.WriteFile(destination, []byte("original"), 0o600))
	require.NoError(t, os.WriteFile(staged, []byte("new"), 0o600))
	original := replaceFileW
	t.Cleanup(func() { replaceFileW = original })
	replaceFileW = func(_ ...uintptr) (uintptr, uintptr, error) {
		require.NoError(t, os.Rename(destination, filepath.Join(dir, "backup")))
		return 0, 0, syscall.Errno(1177)
	}
	require.Error(t, replaceArchive(staged, destination, true))
	data, err := os.ReadFile(destination)
	require.NoError(t, err)
	require.Equal(t, "original", string(data))
}
