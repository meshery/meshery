//go:build freebsd || openbsd || netbsd || dragonfly || aix || solaris

package outputfile

import (
	"errors"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

func checkArchiveReplacement(_ *os.File, info os.FileInfo) error {
	if !info.Mode().IsRegular() {
		return errors.New("cannot safely replace a non-regular archive")
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return errors.New("cannot inspect archive hard links")
	}
	if st.Nlink != 1 {
		return errors.New("cannot safely replace an archive with multiple hard links")
	}
	return nil
}

func checkExistingArchiveBeforeStaging(_ *os.File) error {
	return errors.New("cannot guarantee native ACL preservation on this platform")
}

func preserveArchiveAccess(src, dst *os.File) (func() error, error) {
	// The native ACL APIs differ across these operating systems and are not
	// exposed by x/sys/unix. Replacing an archive without copying its ACL could
	// silently broaden access, so leave the original intact when ACL preservation
	// cannot be guaranteed.
	return nil, checkExistingArchiveBeforeStaging(src)
}

func openArchiveForWrite(path string) (*os.File, error) {
	fd, err := unix.Open(path, unix.O_WRONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), path), nil
}
