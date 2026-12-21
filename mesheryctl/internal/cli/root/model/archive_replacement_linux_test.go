package model

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

func TestArchiveReplacementRejectsFIFO(t *testing.T) {
	path := filepath.Join(t.TempDir(), "archive.tar")
	require.NoError(t, unix.Mkfifo(path, 0o600))
	err := saveArchiveFile(path, 0o600, func(*os.File) error {
		t.Fatal("writer must not run for a FIFO")
		return nil
	})
	require.ErrorContains(t, err, "non-regular")
}
