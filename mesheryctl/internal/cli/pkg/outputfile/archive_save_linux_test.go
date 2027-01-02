package outputfile

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

func TestArchiveSaveFollowsDanglingSymlinkInFilesystemOrder(t *testing.T) {
	dir := t.TempDir()
	exports := filepath.Join(dir, "exports")
	require.NoError(t, os.MkdirAll(filepath.Join(exports, "subdir"), 0o700))
	require.NoError(t, os.Symlink("exports/subdir", filepath.Join(dir, "redirect")))
	path := filepath.Join(dir, "save.yaml")
	require.NoError(t, os.Symlink("redirect/../out.yaml", path))
	unrelated := filepath.Join(dir, "out.yaml")
	require.NoError(t, os.WriteFile(unrelated, []byte("unrelated"), 0o600))

	require.NoError(t, Save(path, 0o600, func(f *os.File) error {
		_, err := f.WriteString("saved")
		return err
	}))

	data, err := os.ReadFile(filepath.Join(exports, "out.yaml"))
	require.NoError(t, err)
	require.Equal(t, "saved", string(data))
	data, err = os.ReadFile(unrelated)
	require.NoError(t, err)
	require.Equal(t, "unrelated", string(data))
	target, err := os.Readlink(path)
	require.NoError(t, err)
	require.Equal(t, "redirect/../out.yaml", target)
}

func TestArchiveSaveRefusesHardLinkAddedDuringWrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "archive.tar")
	link := filepath.Join(dir, "snapshot.tar")
	require.NoError(t, os.WriteFile(path, []byte("original"), 0o600))

	err := Save(path, 0o600, func(f *os.File) error {
		_, err := f.WriteString("replacement")
		require.NoError(t, err)
		require.NoError(t, os.Link(path, link))
		return nil
	})

	require.ErrorContains(t, err, "multiple hard links")
	for _, name := range []string{path, link} {
		data, err := os.ReadFile(name)
		require.NoError(t, err)
		require.Equal(t, "original", string(data))
	}
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 2)
}

func TestArchiveSaveRefusesLateAccessChanges(t *testing.T) {
	for _, change := range []string{"mode", "attribute"} {
		t.Run(change, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "archive.tar")
			require.NoError(t, os.WriteFile(path, []byte("original"), 0o644))
			require.NoError(t, os.Chmod(path, 0o644))
			const attr = "user.meshery-test"
			if change == "attribute" {
				err := unix.Setxattr(path, attr, []byte("before"), 0)
				if err == unix.ENOTSUP {
					t.Skip("filesystem does not support extended attributes")
				}
				require.NoError(t, err)
			}

			oldClose := closeArchiveTempFile
			t.Cleanup(func() { closeArchiveTempFile = oldClose })
			closeArchiveTempFile = func(f *os.File) error {
				if err := f.Close(); err != nil {
					return err
				}
				if change == "mode" {
					return os.Chmod(path, 0o600)
				}
				return unix.Setxattr(path, attr, []byte("after"), 0)
			}
			err := Save(path, 0o644, func(f *os.File) error {
				_, err := f.WriteString("replacement")
				return err
			})

			require.ErrorContains(t, err, "access controls changed")
			data, err := os.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, "original", string(data))
			if change == "mode" {
				info, err := os.Stat(path)
				require.NoError(t, err)
				require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
			} else {
				buf := make([]byte, 16)
				n, err := unix.Getxattr(path, attr, buf)
				require.NoError(t, err)
				require.Equal(t, "after", string(buf[:n]))
			}
			entries, err := os.ReadDir(dir)
			require.NoError(t, err)
			require.Len(t, entries, 1)
		})
	}
}
