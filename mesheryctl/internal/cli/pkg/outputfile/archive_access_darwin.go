package outputfile

import (
	"errors"
	"fmt"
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

func preserveArchiveAccess(src, dst *os.File) error {
	if err := checkArchiveACL(dst); err != nil {
		return err
	}
	if err := checkArchiveACL(src); err != nil {
		return err
	}
	info, err := src.Stat()
	if err != nil {
		return err
	}
	srcStat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return errors.New("cannot inspect archive ownership")
	}
	dstInfo, err := dst.Stat()
	if err != nil {
		return err
	}
	dstStat, ok := dstInfo.Sys().(*syscall.Stat_t)
	if !ok {
		return errors.New("cannot inspect staged archive ownership")
	}
	if srcStat.Uid != dstStat.Uid || srcStat.Gid != dstStat.Gid {
		if err := dst.Chown(int(srcStat.Uid), int(srcStat.Gid)); err != nil {
			return fmt.Errorf("cannot preserve archive ownership: %w", err)
		}
	}
	return dst.Chmod(info.Mode() & (os.ModePerm | os.ModeSetuid | os.ModeSetgid | os.ModeSticky))
}

func openArchiveForWrite(path string) (*os.File, error) {
	fd, err := unix.Open(path, unix.O_WRONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), path), nil
}
