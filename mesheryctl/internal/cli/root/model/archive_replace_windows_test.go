package model

import (
	"io"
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

func TestReplaceArchiveBackupCleanupWarning(t *testing.T) {
	dir := t.TempDir()
	destination := filepath.Join(dir, "archive")
	staged := filepath.Join(dir, "staged")
	backup := filepath.Join(dir, "backup")
	require.NoError(t, os.WriteFile(destination, []byte("original"), 0o600))
	require.NoError(t, os.WriteFile(staged, []byte("new"), 0o600))
	original := replaceFileW
	t.Cleanup(func() { replaceFileW = original })
	replaceFileW = func(_ ...uintptr) (uintptr, uintptr, error) {
		require.NoError(t, os.Mkdir(backup, 0o700))
		require.NoError(t, os.Rename(destination, filepath.Join(backup, "original")))
		require.NoError(t, os.Rename(staged, destination))
		return 1, 0, nil
	}
	reader, writer, err := os.Pipe()
	require.NoError(t, err)
	stderr := os.Stderr
	os.Stderr = writer
	t.Cleanup(func() { os.Stderr = stderr; _ = reader.Close(); _ = writer.Close() })
	err = replaceArchive(staged, destination, true)
	os.Stderr = stderr
	require.NoError(t, writer.Close())
	warning, readErr := io.ReadAll(reader)
	require.NoError(t, readErr)
	require.NoError(t, err)
	require.Contains(t, string(warning), backup)
	data, err := os.ReadFile(destination)
	require.NoError(t, err)
	require.Equal(t, "new", string(data))
	data, err = os.ReadFile(filepath.Join(backup, "original"))
	require.NoError(t, err)
	require.Equal(t, "original", string(data))
}

func TestReplaceArchiveRetainsBackupWhenRestoreFails(t *testing.T) {
	dir := t.TempDir()
	destination := filepath.Join(dir, "archive")
	staged := filepath.Join(dir, "staged")
	backup := filepath.Join(dir, "backup")
	require.NoError(t, os.WriteFile(destination, []byte("original"), 0o600))
	require.NoError(t, os.WriteFile(staged, []byte("new"), 0o600))
	original := replaceFileW
	t.Cleanup(func() { replaceFileW = original })
	replaceFileW = func(_ ...uintptr) (uintptr, uintptr, error) {
		require.NoError(t, os.Rename(destination, backup))
		require.NoError(t, os.Mkdir(destination, 0o700))
		return 0, 0, syscall.Errno(1177)
	}
	err := replaceArchive(staged, destination, true)
	require.ErrorContains(t, err, backup)
	data, err := os.ReadFile(backup)
	require.NoError(t, err)
	require.Equal(t, "original", string(data))
}

func TestReplaceArchiveOtherPartialFailures(t *testing.T) {
	for _, code := range []syscall.Errno{1175, 1176} {
		t.Run(code.Error(), func(t *testing.T) {
			dir := t.TempDir()
			destination := filepath.Join(dir, "archive")
			staged := filepath.Join(dir, "staged")
			require.NoError(t, os.WriteFile(destination, []byte("original"), 0o600))
			require.NoError(t, os.WriteFile(staged, []byte("new"), 0o600))
			original := replaceFileW
			t.Cleanup(func() { replaceFileW = original })
			replaceFileW = func(_ ...uintptr) (uintptr, uintptr, error) { return 0, 0, code }
			require.ErrorIs(t, replaceArchive(staged, destination, true), code)
			data, err := os.ReadFile(destination)
			require.NoError(t, err)
			require.Equal(t, "original", string(data))
		})
	}
}
