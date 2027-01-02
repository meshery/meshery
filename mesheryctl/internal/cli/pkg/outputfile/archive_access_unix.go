//go:build linux || darwin

package outputfile

import (
	"os"
	"syscall"
)

const archiveAccessMode = os.ModePerm | os.ModeSetuid | os.ModeSetgid | os.ModeSticky

func checkUnixArchiveAccess(src *os.File, previous os.FileInfo) error {
	current, err := src.Stat()
	if err != nil {
		return err
	}
	oldOwner := previous.Sys().(*syscall.Stat_t)
	newOwner := current.Sys().(*syscall.Stat_t)
	if oldOwner.Uid != newOwner.Uid || oldOwner.Gid != newOwner.Gid || previous.Mode()&archiveAccessMode != current.Mode()&archiveAccessMode {
		return errArchiveAccessChanged
	}
	return nil
}
