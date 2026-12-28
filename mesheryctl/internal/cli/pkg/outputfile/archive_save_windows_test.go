package outputfile

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/windows"
)

func TestArchiveSaveRefusesWindowsHardLinks(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "archive.tar")
	link := filepath.Join(dir, "other.tar")
	require.NoError(t, os.WriteFile(path, []byte("original"), 0o600))
	require.NoError(t, os.Link(path, link))

	err := Save(path, 0o600, func(f *os.File) error {
		_, err := f.WriteString("replacement")
		return err
	})
	require.ErrorContains(t, err, "hard link")
	for _, name := range []string{path, link} {
		data, err := os.ReadFile(name)
		require.NoError(t, err)
		require.Equal(t, "original", string(data))
	}
}

func TestArchiveSaveRefusesWindowsOwnerChange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "archive.tar")
	require.NoError(t, os.WriteFile(path, []byte("original"), 0o600))

	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	require.NoError(t, err)
	defaultOwner, _, err := sd.Owner()
	require.NoError(t, err)
	otherOwner, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	require.NoError(t, err)
	if defaultOwner.Equals(otherOwner) {
		user, err := windows.GetCurrentProcessToken().GetTokenUser()
		require.NoError(t, err)
		otherOwner = user.User.Sid
	}
	err = windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION, otherOwner, nil, nil, nil)
	switch err {
	case windows.ERROR_INVALID_OWNER, windows.ERROR_ACCESS_DENIED, windows.ERROR_PRIVILEGE_NOT_HELD:
		t.Skipf("cannot assign a different file owner: %v", err)
	}
	require.NoError(t, err)

	err = Save(path, 0o600, func(f *os.File) error {
		_, err := f.WriteString("replacement")
		return err
	})
	require.ErrorContains(t, err, "cannot preserve archive owner")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "original", string(data))
	sd, err = windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	require.NoError(t, err)
	owner, _, err := sd.Owner()
	require.NoError(t, err)
	require.True(t, owner.Equals(otherOwner))
}
