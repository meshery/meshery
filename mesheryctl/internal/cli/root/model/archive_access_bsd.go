//go:build freebsd || openbsd || netbsd || dragonfly || aix || solaris

package model

import (
	"errors"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

func checkArchiveReplacement(info os.FileInfo) error {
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
	info, err := src.Stat()
	if err != nil {
		return err
	}
	dstInfo, err := dst.Stat()
	if err != nil {
		return err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return errors.New("cannot inspect archive ownership")
	}
	dstStat, ok := dstInfo.Sys().(*syscall.Stat_t)
	if !ok {
		return errors.New("cannot inspect temporary archive ownership")
	}
	if st.Uid != dstStat.Uid || st.Gid != dstStat.Gid {
		if err := dst.Chown(int(st.Uid), int(st.Gid)); err != nil {
			return err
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
