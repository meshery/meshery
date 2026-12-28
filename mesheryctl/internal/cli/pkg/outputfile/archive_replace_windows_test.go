package outputfile

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/windows"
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

func TestReplaceArchiveNewInheritanceFailure(t *testing.T) {
	for _, fallback := range []bool{false, true} {
		t.Run(fmt.Sprintf("fallback=%t", fallback), func(t *testing.T) {
			dir := t.TempDir()
			staged := filepath.Join(dir, "staged")
			destination := filepath.Join(dir, "archive")
			unrelated := filepath.Join(dir, "unrelated")
			require.NoError(t, os.WriteFile(staged, []byte("private"), 0600))
			require.NoError(t, os.WriteFile(unrelated, []byte("keep"), 0600))
			oldInheritance, oldDisposition := setArchiveInheritance, setArchiveDisposition
			t.Cleanup(func() { setArchiveInheritance, setArchiveDisposition = oldInheritance, oldDisposition })
			setArchiveInheritance = func(_ windows.Handle, path string) error {
				p, err := windows.UTF16PtrFromString(path)
				require.NoError(t, err)
				h, err := windows.CreateFile(p, windows.DELETE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, 0, 0)
				if err == nil {
					_ = windows.CloseHandle(h)
				}
				require.ErrorIs(t, err, windows.ERROR_SHARING_VIOLATION)
				return syscall.EACCES
			}
			if fallback {
				setArchiveDisposition = func(windows.Handle, uint32, *byte, uint32) error { return syscall.EACCES }
			}
			err := replaceArchive(staged, destination, false)
			require.ErrorIs(t, err, syscall.EACCES)
			_, err = os.Lstat(destination)
			require.True(t, os.IsNotExist(err))
			data, err := os.ReadFile(unrelated)
			require.NoError(t, err)
			require.Equal(t, "keep", string(data))
			if fallback {
				data, err = os.ReadFile(staged)
				require.NoError(t, err)
				require.Equal(t, "private", string(data))
			}
		})
	}
}

func TestReplaceArchiveHandleRoundTrip(t *testing.T) {
	dir := t.TempDir()
	stageDir := filepath.Join(dir, "private")
	require.NoError(t, os.Mkdir(stageDir, 0700))
	staged := filepath.Join(stageDir, "staged")
	destination := filepath.Join(dir, "archive-模型.tar")
	require.NoError(t, os.WriteFile(staged, []byte("archive"), 0600))
	path, err := windows.UTF16PtrFromString(staged)
	require.NoError(t, err)
	h, err := windows.CreateFile(path, windows.DELETE|windows.READ_CONTROL|windows.WRITE_DAC, 0, nil, windows.OPEN_EXISTING, 0, 0)
	require.NoError(t, err)
	require.NoError(t, renameArchiveHandle(h, destination))
	require.NoError(t, renameArchiveHandle(h, staged))
	require.NoError(t, windows.CloseHandle(h))
	data, err := os.ReadFile(staged)
	require.NoError(t, err)
	require.Equal(t, "archive", string(data))
	_, err = os.Lstat(destination)
	require.True(t, os.IsNotExist(err))
}
