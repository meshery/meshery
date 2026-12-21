package model

import (
	"os"
	"path/filepath"
	"syscall"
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

func TestNewArchiveInheritsDestinationGroup(t *testing.T) {
	groups, err := os.Getgroups()
	require.NoError(t, err)
	if os.Geteuid() == 0 {
		groups = append(groups, os.Getegid()+1)
	}
	group := -1
	for _, candidate := range groups {
		if candidate != os.Getegid() {
			group = candidate
			break
		}
	}
	if group == -1 {
		t.Skip("no alternate group available to test setgid inheritance")
	}
	dir := t.TempDir()
	if err := os.Chown(dir, -1, group); err != nil {
		t.Skipf("cannot set test directory group: %v", err)
	}
	require.NoError(t, os.Chmod(dir, 0o700|os.ModeSetgid))
	reference := filepath.Join(dir, "reference")
	require.NoError(t, os.WriteFile(reference, []byte("reference"), 0o644))
	refInfo, err := os.Stat(reference)
	require.NoError(t, err)
	refStat := refInfo.Sys().(*syscall.Stat_t)
	if int(refStat.Gid) != group {
		t.Skip("filesystem does not inherit the setgid directory group")
	}
	path := filepath.Join(dir, "archive.tar")
	require.NoError(t, saveArchiveFile(path, 0o644, func(f *os.File) error {
		_, err := f.WriteString("archive")
		return err
	}))
	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, refStat.Gid, info.Sys().(*syscall.Stat_t).Gid)
}
