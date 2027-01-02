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

func preserveArchiveAccess(src, dst *os.File) (func() error, error) {
	if err := checkArchiveACL(dst); err != nil {
		return nil, err
	}
	if err := checkArchiveACL(src); err != nil {
		return nil, err
	}
	info, err := src.Stat()
	if err != nil {
		return nil, err
	}
	srcStat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return nil, errors.New("cannot inspect archive ownership")
	}
	dstInfo, err := dst.Stat()
	if err != nil {
		return nil, err
	}
	dstStat, ok := dstInfo.Sys().(*syscall.Stat_t)
	if !ok {
		return nil, errors.New("cannot inspect staged archive ownership")
	}
	if srcStat.Uid != dstStat.Uid || srcStat.Gid != dstStat.Gid {
		if err := dst.Chown(int(srcStat.Uid), int(srcStat.Gid)); err != nil {
			return nil, fmt.Errorf("cannot preserve archive ownership: %w", err)
		}
	}
	if err := dst.Chmod(info.Mode() & archiveAccessMode); err != nil {
		return nil, err
	}
	return func() error {
		if err := checkUnixArchiveAccess(src, info); err != nil {
			return err
		}
		return checkArchiveACL(src)
	}, nil
}

func openArchiveForWrite(path string) (*os.File, error) {
	fd, err := unix.Open(path, unix.O_WRONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), path), nil
}
