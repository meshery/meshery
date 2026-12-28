package outputfile

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestArchiveSaveRefusesWindowsHardLinks(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "archive.tar")
	link := filepath.Join(dir, "other.tar")
	require.NoError(t, os.WriteFile(path, []byte("original"), 0o600))
	require.NoError(t, os.Link(path, link))

	err := Save(path, 0o600, func(f *os.File) error {
		_, err := f.WriteString("replacement")
		return err
	})
	require.ErrorContains(t, err, "hard link")
	for _, name := range []string{path, link} {
		data, err := os.ReadFile(name)
		require.NoError(t, err)
		require.Equal(t, "original", string(data))
	}
}
