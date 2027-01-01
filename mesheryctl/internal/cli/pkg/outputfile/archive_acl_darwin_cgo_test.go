//go:build darwin && cgo

package outputfile

import (
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestArchiveDarwinACL(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "archive.tar")
	write := func(f *os.File) error { _, err := f.WriteString("replacement"); return err }
	require.NoError(t, Save(path, 0600, write))
	require.NoError(t, Save(path, 0600, write))
	u, err := user.Current()
	require.NoError(t, err)
	output, err := exec.Command("chmod", "+a", u.Username+" deny read", path).CombinedOutput()
	require.NoError(t, err, string(output))
	err = Save(path, 0600, func(f *os.File) error { _, err := f.WriteString("changed"); return err })
	require.ErrorContains(t, err, "native ACL")
	output, err = exec.Command("chmod", "-N", path).CombinedOutput()
	require.NoError(t, err, string(output))
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "replacement", string(data))
}

func TestArchiveDarwinInheritedStagingACL(t *testing.T) {
	dir := t.TempDir()
	t.Cleanup(func() {
		output, err := exec.Command("chmod", "-N", dir).CombinedOutput()
		if err != nil {
			t.Errorf("remove directory ACL: %v: %s", err, output)
		}
	})
	path := filepath.Join(dir, "archive.tar")
	require.NoError(t, os.WriteFile(path, []byte("original"), 0600))
	u, err := user.Current()
	require.NoError(t, err)
	output, err := exec.Command("chmod", "+a", u.Username+" allow read,execute,file_inherit,directory_inherit", dir).CombinedOutput()
	require.NoError(t, err, string(output))
	err = Save(path, 0600, func(f *os.File) error {
		staging, err := os.Open(filepath.Dir(f.Name()))
		if err != nil {
			return err
		}
		defer func() { require.NoError(t, staging.Close()) }()
		if err := checkArchiveACL(staging); err != nil {
			return err
		}
		if err := checkArchiveACL(f); err != nil {
			return err
		}
		_, err = f.WriteString("replacement")
		return err
	})
	require.NoError(t, err)
	f, err := os.Open(path)
	require.NoError(t, err)
	defer func() { require.NoError(t, f.Close()) }()
	require.NoError(t, checkArchiveACL(f))
}

func TestArchiveDarwinNewArchiveInheritsACL(t *testing.T) {
	dir := t.TempDir()
	t.Cleanup(func() {
		output, err := exec.Command("chmod", "-N", dir).CombinedOutput()
		if err != nil {
			t.Errorf("remove directory ACL: %v: %s", err, output)
		}
	})
	u, err := user.Current()
	require.NoError(t, err)
	output, err := exec.Command("chmod", "+a", u.Username+" deny read,file_inherit", dir).CombinedOutput()
	require.NoError(t, err, string(output))
	path := filepath.Join(dir, "archive.tar")
	err = Save(path, 0600, func(f *os.File) error {
		require.NoError(t, checkArchiveACL(f))
		_, err := f.WriteString("archive")
		return err
	})
	require.NoError(t, err)
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	require.NoError(t, err)
	defer func() { require.NoError(t, f.Close()) }()
	require.ErrorContains(t, checkArchiveACL(f), "native ACL")
}
