//go:build darwin && cgo

package outputfile

/*
#include <sys/types.h>
#include <sys/acl.h>
#include <sys/stat.h>
#include <fcntl.h>
#include <errno.h>
#include <string.h>

static int archive_acl_status(int fd) {
    acl_t acl = acl_get_fd_np(fd, ACL_TYPE_EXTENDED);
    if (acl == NULL) {
        return errno == ENOENT ? 0 : -1;
    }
    acl_entry_t entry;
    int result = acl_get_entry(acl, ACL_FIRST_ENTRY, &entry);
    int error = errno;
    acl_free(acl);
    if (result == 0) return 1;
    return error == EINVAL ? 0 : -1;
}
static int archive_acl_copy(int src, int dst) {
    acl_t acl = acl_get_fd_np(src, ACL_TYPE_EXTENDED);
    if (acl == NULL) return errno == ENOENT ? 0 : -1;
    if (acl_set_fd_np(dst, acl, ACL_TYPE_EXTENDED) != 0) { acl_free(acl); return -1; }
    acl_t actual = acl_get_fd_np(dst, ACL_TYPE_EXTENDED);
    if (actual == NULL) { acl_free(acl); return -1; }
    char *expected_text = acl_to_text(acl, NULL);
    char *actual_text = acl_to_text(actual, NULL);
    int ok = expected_text && actual_text && strcmp(expected_text, actual_text) == 0;
    if (expected_text) acl_free(expected_text);
    if (actual_text) acl_free(actual_text);
    acl_free(actual);
    acl_free(acl);
    return ok ? 0 : -1;
}
static int archive_acl_delete(int fd) {
    acl_t acl = acl_get_fd_np(fd, ACL_TYPE_EXTENDED);
    if (acl == NULL) return errno == ENOENT ? 0 : -1;
    acl_entry_t entry;
    int result;
    // Darwin returns 0 for an entry and EINVAL when the index is exhausted.
    while ((result = acl_get_entry(acl, ACL_FIRST_ENTRY, &entry)) == 0) {
        if (acl_delete_entry(acl, entry) != 0) { acl_free(acl); return -1; }
    }
    if (errno != EINVAL) { acl_free(acl); return -1; }
    result = acl_set_fd_np(fd, acl, ACL_TYPE_EXTENDED);
    acl_free(acl);
    return result;
}
*/
import "C"

import (
	"errors"
	"os"
	"path/filepath"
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

func inheritNewArchiveAccess(dst *os.File, archivePath string) error {
	probe, err := os.CreateTemp(filepath.Dir(archivePath), ".meshery-acl-")
	if err != nil {
		return err
	}
	defer func() { _ = probe.Close(); _ = os.Remove(probe.Name()) }()
	if C.archive_acl_copy(C.int(probe.Fd()), C.int(dst.Fd())) != 0 {
		return errors.New("cannot capture, apply, or verify inherited archive ACL")
	}
	return nil
}
