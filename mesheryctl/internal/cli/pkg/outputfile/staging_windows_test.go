package outputfile

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"unsafe"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/windows"
)

var archiveAuthz = windows.NewLazySystemDLL("authz.dll")

func archivePrincipalCanRead(t *testing.T, path string) bool {
	t.Helper()
	sid, err := windows.StringToSid("S-1-5-21-100-200-300-1234")
	require.NoError(t, err)
	everyone, err := windows.StringToSid("S-1-1-0")
	require.NoError(t, err)
	var manager, context, expanded windows.Handle
	ok, _, callErr := archiveAuthz.NewProc("AuthzInitializeResourceManager").Call(1, 0, 0, 0, 0, uintptr(unsafe.Pointer(&manager)))
	require.NotZero(t, ok, "%v", callErr)
	defer archiveAuthz.NewProc("AuthzFreeResourceManager").Call(uintptr(manager))
	ok, _, callErr = archiveAuthz.NewProc("AuthzInitializeContextFromSid").Call(2, uintptr(unsafe.Pointer(sid)), uintptr(manager), 0, 0, 0, uintptr(unsafe.Pointer(&context)))
	require.NotZero(t, ok, "%v", callErr)
	defer archiveAuthz.NewProc("AuthzFreeContext").Call(uintptr(context))
	group := windows.SIDAndAttributes{Sid: everyone, Attributes: 4}
	ok, _, callErr = archiveAuthz.NewProc("AuthzAddSidsToContext").Call(uintptr(context), uintptr(unsafe.Pointer(&group)), 1, 0, 0, uintptr(unsafe.Pointer(&expanded)))
	require.NotZero(t, ok, "%v", callErr)
	defer archiveAuthz.NewProc("AuthzFreeContext").Call(uintptr(expanded))
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.GROUP_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	require.NoError(t, err)
	type request struct {
		DesiredAccess        uint32
		PrincipalSelfSid     uintptr
		ObjectTypeList       uintptr
		ObjectTypeListLength uint32
		OptionalArguments    uintptr
	}
	type reply struct {
		ResultListLength      uint32
		GrantedAccessMask     *uint32
		SaclEvaluationResults uintptr
		Error                 *uint32
	}
	var granted, result uint32
	req := request{DesiredAccess: windows.FILE_READ_DATA}
	rep := reply{ResultListLength: 1, GrantedAccessMask: &granted, Error: &result}
	ok, _, callErr = archiveAuthz.NewProc("AuthzAccessCheck").Call(0, uintptr(expanded), uintptr(unsafe.Pointer(&req)), 0, uintptr(unsafe.Pointer(sd)), 0, 0, uintptr(unsafe.Pointer(&rep)), 0)
	require.NotZero(t, ok, "%v", callErr)
	require.True(t, result == 0 || result == uint32(windows.ERROR_ACCESS_DENIED), "access check: %d", result)
	return result == 0 && granted&windows.FILE_READ_DATA != 0
}

func TestArchiveWindowsPrivateStaging(t *testing.T) {
	dir := t.TempDir()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	require.NoError(t, err)
	sd, err := windows.SecurityDescriptorFromString(fmt.Sprintf("D:P(A;OICI;FA;;;%s)(A;OICI;FR;;;WD)", user.User.Sid.String()))
	require.NoError(t, err)
	acl, _, err := sd.DACL()
	require.NoError(t, err)
	require.NoError(t, windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil))
	path := filepath.Join(dir, "archive.tar")
	write := func(f *os.File) error {
		_, err := f.WriteString("private archive")
		require.False(t, archivePrincipalCanRead(t, f.Name()))
		return err
	}
	require.NoError(t, Save(path, 0600, write))
	require.True(t, archivePrincipalCanRead(t, path))
	private, err := windows.SecurityDescriptorFromString(fmt.Sprintf("D:P(A;;FA;;;%s)(A;;FA;;;SY)", user.User.Sid.String()))
	require.NoError(t, err)
	privateACL, _, err := private.DACL()
	require.NoError(t, err)
	require.NoError(t, windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, privateACL, nil))
	require.False(t, archivePrincipalCanRead(t, path))
	require.NoError(t, Save(path, 0600, write))
	require.False(t, archivePrincipalCanRead(t, path))
	original := replaceFileW
	t.Cleanup(func() { replaceFileW = original })
	replaceFileW = func(_ ...uintptr) (uintptr, uintptr, error) {
		matches, err := filepath.Glob(filepath.Join(dir, ".meshery-*", "archive.tar"))
		require.NoError(t, err)
		require.Len(t, matches, 1)
		backup := filepath.Join(filepath.Dir(matches[0]), "backup")
		require.NoError(t, os.Rename(path, backup))
		require.False(t, archivePrincipalCanRead(t, backup))
		return 0, 0, syscall.Errno(1177)
	}
	require.Error(t, Save(path, 0600, write))
	require.False(t, archivePrincipalCanRead(t, path))

	var retained string
	replaceFileW = func(_ ...uintptr) (uintptr, uintptr, error) {
		matches, err := filepath.Glob(filepath.Join(dir, ".meshery-*", "archive.tar"))
		require.NoError(t, err)
		require.Len(t, matches, 1)
		require.False(t, archivePrincipalCanRead(t, matches[0]))
		retained = filepath.Join(filepath.Dir(matches[0]), "backup")
		require.NoError(t, os.Rename(path, retained))
		require.NoError(t, os.Mkdir(path, 0700))
		return 0, 0, syscall.Errno(1177)
	}
	err = Save(path, 0600, write)
	require.Error(t, err)
	_, reported, ok := strings.Cut(err.Error(), "; backup retained at ")
	require.True(t, ok, "missing recovery path in %v", err)
	require.NotEmpty(t, retained)
	t.Cleanup(func() { _ = os.Remove(retained); _ = os.Remove(filepath.Dir(retained)) })
	expected, err := os.Stat(retained)
	require.NoError(t, err)
	actual, err := os.Stat(reported)
	require.NoError(t, err)
	require.True(t, os.SameFile(expected, actual), "reported backup %q does not identify %q", reported, retained)
	require.False(t, archivePrincipalCanRead(t, reported))
	data, err := os.ReadFile(reported)
	require.NoError(t, err)
	require.Equal(t, "private archive", string(data))
}
