//go:build darwin && !cgo

package model

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestArchiveDarwinNoCGO(t *testing.T) {
	path := filepath.Join(t.TempDir(), "archive.tar")
	write := func(f *os.File) error { _, err := f.WriteString("original"); return err }
	require.NoError(t, saveArchiveFile(path, 0600, write))
	err := saveArchiveFile(path, 0600, func(f *os.File) error { _, err := f.WriteString("replacement"); return err })
	require.ErrorContains(t, err, "cgo disabled")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "original", string(data))
}
