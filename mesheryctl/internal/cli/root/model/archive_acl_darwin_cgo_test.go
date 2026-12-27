//go:build darwin && cgo

package model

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
	require.NoError(t, saveArchiveFile(path, 0600, write))
	require.NoError(t, saveArchiveFile(path, 0600, write))
	u, err := user.Current()
	require.NoError(t, err)
	output, err := exec.Command("chmod", "+a", u.Username+" deny read", path).CombinedOutput()
	require.NoError(t, err, string(output))
	err = saveArchiveFile(path, 0600, func(f *os.File) error { _, err := f.WriteString("changed"); return err })
	require.ErrorContains(t, err, "native ACL")
	output, err = exec.Command("chmod", "-N", path).CombinedOutput()
	require.NoError(t, err, string(output))
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "replacement", string(data))
}
