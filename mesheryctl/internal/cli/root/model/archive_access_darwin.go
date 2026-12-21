package model

import (
	"errors"
	"fmt"
	"os"
	"strings"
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

// macOS ACLs are separate from ordinary xattrs and are not copied by this function.
func darwinArchiveAttributes(f *os.File) (map[string][]byte, error) {
	n, err := unix.Flistxattr(int(f.Fd()), nil)
	if errors.Is(err, unix.ENOTSUP) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	buf := make([]byte, n)
	if n > 0 {
		n, err = unix.Flistxattr(int(f.Fd()), buf)
		if err != nil {
			return nil, err
		}
		buf = buf[:n]
	}
	attrs := make(map[string][]byte)
	for _, key := range strings.Split(strings.TrimRight(string(buf), "\x00"), "\x00") {
		if key == "" {
			continue
		}
		n, err := unix.Fgetxattr(int(f.Fd()), key, nil)
		if errors.Is(err, unix.ENOATTR) || errors.Is(err, unix.ENOTSUP) {
			continue
		}
		if err != nil {
			return nil, err
		}
		data := make([]byte, n)
		n, err = unix.Fgetxattr(int(f.Fd()), key, data)
		if errors.Is(err, unix.ENOATTR) || errors.Is(err, unix.ENOTSUP) {
			continue
		}
		if err != nil {
			return nil, err
		}
		attrs[key] = data[:n]
	}
	return attrs, nil
}

func preserveArchiveAccess(src, dst *os.File) error {
	info, err := src.Stat()
	if err != nil {
		return err
	}
	st := info.Sys().(*syscall.Stat_t)
	dstInfo, err := dst.Stat()
	if err != nil {
		return err
	}
	dstStat, ok := dstInfo.Sys().(*syscall.Stat_t)
	if !ok {
		return errors.New("cannot inspect temporary archive ownership")
	}
	attrs, err := darwinArchiveAttributes(src)
	if err != nil {
		return err
	}
	if st.Uid != dstStat.Uid || st.Gid != dstStat.Gid {
		if err := dst.Chown(int(st.Uid), int(st.Gid)); err != nil {
			return err
		}
	}
	if err := dst.Chmod(info.Mode() & (os.ModePerm | os.ModeSetuid | os.ModeSetgid | os.ModeSticky)); err != nil {
		return err
	}
	for key, value := range attrs {
		if err := unix.Fsetxattr(int(dst.Fd()), key, value, 0); err != nil {
			return fmt.Errorf("preserve attribute %s: %w", key, err)
		}
	}
	return nil
}

func openArchiveForWrite(path string) (*os.File, error) {
	fd, err := unix.Open(path, unix.O_WRONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), path), nil
}
