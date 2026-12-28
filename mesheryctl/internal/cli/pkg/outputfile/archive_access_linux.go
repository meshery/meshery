package outputfile

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

func checkArchiveReplacement(_ *os.File, info os.FileInfo) error {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !info.Mode().IsRegular() {
		return errors.New("cannot safely replace a non-regular archive")
	}
	if !ok {
		return errors.New("cannot inspect archive hard links")
	}
	if st.Nlink != 1 {
		return errors.New("cannot safely replace an archive with multiple hard links")
	}
	return nil
}

func archiveAttributes(f *os.File) (map[string][]byte, error) {
	n, err := unix.Flistxattr(int(f.Fd()), nil)
	if errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.ENODATA) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	buf := make([]byte, n)
	if n > 0 {
		n, err = unix.Flistxattr(int(f.Fd()), buf)
		if errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.ENODATA) {
			return nil, nil
		}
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
		if errors.Is(err, unix.ENODATA) {
			continue
		}
		if err != nil {
			return nil, err
		}
		// A zero-length buffer makes Fgetxattr a size query even on the second call.
		// Supply at least one byte so a growing attribute returns data or ERANGE.
		value := make([]byte, max(size, 1))
		n, err := unix.Fgetxattr(int(f.Fd()), name, value)
		if errors.Is(err, unix.ENODATA) {
			continue
		}
		if err != nil {
			return nil, err
		}
		attrs[name] = value[:n]
	}
	return attrs, nil
}

func preserveArchiveAccess(src, dst *os.File) (func() error, error) {
	info, err := src.Stat()
	if err != nil {
		return nil, err
	}
	st := info.Sys().(*syscall.Stat_t)
	attrs, err := archiveAttributes(src)
	if err != nil {
		return nil, err
	}
	dstInfo, err := dst.Stat()
	if err != nil {
		return nil, err
	}
	dstStat, ok := dstInfo.Sys().(*syscall.Stat_t)
	if !ok {
		return nil, errors.New("cannot inspect temporary archive ownership")
	}
	if st.Uid != dstStat.Uid || st.Gid != dstStat.Gid {
		if err := dst.Chown(int(st.Uid), int(st.Gid)); err != nil {
			return nil, err
		}
	}
	if err := dst.Chmod(info.Mode() & archiveAccessMode); err != nil {
		return nil, err
	}
	inherited, err := archiveAttributes(dst)
	if err != nil {
		return nil, err
	}
	for name := range inherited {
		if _, ok := attrs[name]; !ok {
			if err := unix.Fremovexattr(int(dst.Fd()), name); err != nil && !errors.Is(err, unix.ENODATA) {
				return nil, fmt.Errorf("remove attribute %s: %w", name, err)
			}
		}
	}
	for name, value := range attrs {
		if current, ok := inherited[name]; ok && bytes.Equal(current, value) {
			continue
		}
		if err := unix.Fsetxattr(int(dst.Fd()), name, value, 0); err != nil {
			return nil, fmt.Errorf("preserve attribute %s: %w", name, err)
		}
	}
	return func() error {
		if err := checkUnixArchiveAccess(src, info); err != nil {
			return err
		}
		current, err := archiveAttributes(src)
		if err != nil {
			return err
		}
		if !maps.EqualFunc(attrs, current, bytes.Equal) {
			return errArchiveAccessChanged
		}
		return nil
	}, nil
}

func openArchiveForWrite(path string) (*os.File, error) {
	fd, err := unix.Open(path, unix.O_WRONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), path), nil
}

func isProcDescriptorDir(path string) bool {
	if filepath.Base(path) != "fd" {
		return false
	}
	var info unix.Statfs_t
	return unix.Statfs(path, &info) == nil && info.Type == unix.PROC_SUPER_MAGIC
}
