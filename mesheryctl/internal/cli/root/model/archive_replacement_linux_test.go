package model

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/outputfile"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

func TestArchiveReplacementPreservesSecurityCapability(t *testing.T) {
	path := filepath.Join(t.TempDir(), "archive.tar")
	require.NoError(t, os.WriteFile(path, []byte("old"), 0o600))
	capability := make([]byte, 20)
	binary.LittleEndian.PutUint32(capability, 0x02000001)
	binary.LittleEndian.PutUint32(capability[4:], 1<<10)
	if err := unix.Setxattr(path, "security.capability", capability, 0); err != nil {
		t.Skipf("cannot set security capability: %v", err)
	}
	require.NoError(t, outputfile.Save(path, 0o600, func(f *os.File) error {
		_, err := f.WriteString("new")
		return err
	}))
	got := make([]byte, 64)
	n, err := unix.Getxattr(path, "security.capability", got)
	require.NoError(t, err)
	require.Equal(t, capability, got[:n])
}

func TestArchiveReplacementRejectsFIFO(t *testing.T) {
	path := filepath.Join(t.TempDir(), "archive.tar")
	require.NoError(t, unix.Mkfifo(path, 0o600))
	err := outputfile.Save(path, 0o600, func(*os.File) error {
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
	require.NoError(t, outputfile.Save(path, 0o644, func(f *os.File) error {
		_, err := f.WriteString("archive")
		return err
	}))
	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, refStat.Gid, info.Sys().(*syscall.Stat_t).Gid)
}
