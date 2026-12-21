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
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() {
		return errors.New("cannot safely replace a non-regular archive")
	}
	if st.Nlink != 1 {
		return errors.New("cannot safely replace an archive with multiple hard links")
	}
	return nil
}

func archiveAttributes(f *os.File) (map[string][]byte, error) {
	n, err := unix.Flistxattr(int(f.Fd()), nil)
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
	for _, name := range strings.Split(strings.TrimRight(string(buf), "\x00"), "\x00") {
		if name == "" {
			continue
		}
		size, err := unix.Fgetxattr(int(f.Fd()), name, nil)
		if err != nil {
			return nil, err
		}
		value := make([]byte, size)
		n, err := unix.Fgetxattr(int(f.Fd()), name, value)
		if err != nil {
			return nil, err
		}
		attrs[name] = value[:n]
	}
	return attrs, nil
}

func preserveArchiveAccess(src, dst *os.File) error {
	info, err := src.Stat()
	if err != nil {
		return err
	}
	if err := checkArchiveReplacement(info); err != nil {
		return err
	}
	st := info.Sys().(*syscall.Stat_t)
	attrs, err := archiveAttributes(src)
	if err != nil {
		return err
	}
	inherited, err := archiveAttributes(dst)
	if err != nil {
		return err
	}
	if err := dst.Chown(int(st.Uid), int(st.Gid)); err != nil {
		return err
	}
	if err := dst.Chmod(info.Mode() & (os.ModePerm | os.ModeSetuid | os.ModeSetgid | os.ModeSticky)); err != nil {
		return err
	}
	for name := range inherited {
		if _, ok := attrs[name]; !ok {
			if err := unix.Fremovexattr(int(dst.Fd()), name); err != nil && !errors.Is(err, unix.ENODATA) {
				return fmt.Errorf("remove attribute %s: %w", name, err)
			}
		}
	}
	for name, value := range attrs {
		if err := unix.Fsetxattr(int(dst.Fd()), name, value, 0); err != nil {
			return fmt.Errorf("preserve attribute %s: %w", name, err)
		}
	}
	return nil
}
