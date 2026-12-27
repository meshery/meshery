//go:build darwin && cgo

package model

/*
#include <sys/types.h>
#include <sys/acl.h>
#include <errno.h>

static int archive_acl_status(int fd) {
    acl_t acl = acl_get_fd_np(fd, ACL_TYPE_EXTENDED);
    if (acl == NULL) {
        return errno == ENOENT ? 0 : -1;
    }
    acl_free(acl);
    return 1;
}
static int archive_acl_delete(int fd) {
    return acl_delete_fd_np(fd, ACL_TYPE_EXTENDED);
}
*/
import "C"

import (
	"errors"
	"os"
)

func checkArchiveACL(src *os.File) error {
	switch C.archive_acl_status(C.int(src.Fd())) {
	case 0:
		return nil
	case 1:
		return errors.New("cannot safely replace an archive with a native ACL")
	default:
		return errors.New("cannot inspect archive native ACL")
	}
}

func clearArchiveACL(f *os.File) error {
	status := C.archive_acl_status(C.int(f.Fd()))
	if status < 0 {
		return errors.New("cannot inspect staging ACL")
	}
	if status > 0 && C.archive_acl_delete(C.int(f.Fd())) != 0 {
		return errors.New("cannot remove staging ACL")
	}
	if C.archive_acl_status(C.int(f.Fd())) != 0 {
		return errors.New("cannot verify private staging ACL")
	}
	return nil
}
