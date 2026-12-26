package model

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"unsafe"

	"github.com/jarcoal/httpmock"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/windows"
)

func setArchiveTestDACL(t *testing.T, path string) string {
	t.Helper()
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;WD)(A;;FR;;;AU)")
	require.NoError(t, err)
	acl, _, err := sd.DACL()
	require.NoError(t, err)
	require.NoError(t, windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil))
	// Windows can add control flags when applying a DACL; compare the actual
	// descriptor before and after replacement while checking its distinctive ACEs.
	expected := archiveTestDACL(t, path)
	require.Contains(t, expected, "(A;;FA;;;WD)")
	require.Contains(t, expected, "(A;;FR;;;AU)")
	return expected
}

func archiveTestDACL(t *testing.T, path string) string {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	require.NoError(t, err)
	return sd.String()
}

func archiveTestEffectiveACEs(t *testing.T, path string) string {
	t.Helper()
	dacl := archiveTestDACL(t, path)
	start := strings.IndexByte(dacl, '(')
	require.NotEqual(t, -1, start)
	return strings.ReplaceAll(dacl[start:], ";ID;", ";;")
}

func TestArchiveReplacementWindowsDACL(t *testing.T) {
	t.Run("build", func(t *testing.T) {
		modelsDir, workDir := setupModelBuildSaveTest(t)
		path := filepath.Join(workDir, saveTestArchiveName)
		require.NoError(t, os.WriteFile(path, []byte("original"), 0600))
		expected := setArchiveTestDACL(t, path)
		for i := 0; i < 2; i++ {
			require.NoError(t, runModelBuildSave(t, modelsDir))
			require.Equal(t, expected, archiveTestDACL(t, path))
			requireValidArchive(t, path)
		}
	})
	t.Run("export", func(t *testing.T) {
		ctx := utils.InitTestEnvironment(t)
		defer utils.StopMockery(t)
		oldToken := utils.TokenFlag
		defer func() { utils.TokenFlag = oldToken }()
		utils.TokenFlag = utils.GetToken(t)
		mesheryctlflags.InitValidators(ModelCmd)
		defer utils.ResetCommandFlags(ModelCmd, t)
		httpmock.RegisterResponder("GET", fmt.Sprintf("%s/api/registry/export", ctx.BaseURL), func(*http.Request) (*http.Response, error) {
			return httpmock.NewStringResponse(200, "exported archive"), nil
		})
		dir := t.TempDir()
		path := filepath.Join(dir, "test-model.tar")
		require.NoError(t, os.WriteFile(path, []byte("original"), 0600))
		expected := setArchiveTestDACL(t, path)
		ModelCmd.SetOut(utils.SetupMeshkitLoggerTesting(t, false))
		for i := 0; i < 2; i++ {
			ModelCmd.SetArgs([]string{"export", "test-model", "--output-location", dir})
			require.NoError(t, ModelCmd.Execute())
			require.Equal(t, expected, archiveTestDACL(t, path))
			data, err := os.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, "exported archive", string(data))
		}
	})
}

func TestArchiveReplacementWindowsNewFileInheritance(t *testing.T) {
	setup := func(t *testing.T, dir string) string {
		t.Helper()
		sd, err := windows.SecurityDescriptorFromString("D:P(D;OINPIO;GX;;;AU)(A;OICI;FA;;;WD)")
		require.NoError(t, err)
		acl, _, err := sd.DACL()
		require.NoError(t, err)
		require.NoError(t, windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil))
		probe := filepath.Join(dir, "direct")
		require.NoError(t, os.WriteFile(probe, nil, 0600))
		expected := archiveTestEffectiveACEs(t, probe)
		require.Contains(t, expected, "AU")
		return expected
	}
	checkUpdate := func(t *testing.T, dir, path string) {
		t.Helper()
		sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;WD)")
		require.NoError(t, err)
		acl, _, err := sd.DACL()
		require.NoError(t, err)
		require.NoError(t, windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil))
		probe := filepath.Join(dir, "after-update")
		require.NoError(t, os.WriteFile(probe, nil, 0600))
		require.NotContains(t, archiveTestDACL(t, path), ";;;AU)")
		require.Equal(t, archiveTestEffectiveACEs(t, probe), archiveTestEffectiveACEs(t, path))
	}
	t.Run("build", func(t *testing.T) {
		modelsDir, dir := setupModelBuildSaveTest(t)
		expected := setup(t, dir)
		require.NoError(t, runModelBuildSave(t, modelsDir))
		path := filepath.Join(dir, saveTestArchiveName)
		require.Equal(t, expected, archiveTestEffectiveACEs(t, path))
		checkUpdate(t, dir, path)
	})
	t.Run("export", func(t *testing.T) {
		ctx := utils.InitTestEnvironment(t)
		defer utils.StopMockery(t)
		oldToken := utils.TokenFlag
		defer func() { utils.TokenFlag = oldToken }()
		utils.TokenFlag = utils.GetToken(t)
		mesheryctlflags.InitValidators(ModelCmd)
		defer utils.ResetCommandFlags(ModelCmd, t)
		httpmock.RegisterResponder("GET", fmt.Sprintf("%s/api/registry/export", ctx.BaseURL), func(*http.Request) (*http.Response, error) {
			return httpmock.NewStringResponse(200, "exported archive"), nil
		})
		dir := t.TempDir()
		expected := setup(t, dir)
		ModelCmd.SetOut(utils.SetupMeshkitLoggerTesting(t, false))
		ModelCmd.SetArgs([]string{"export", "test-model", "--output-location", dir})
		require.NoError(t, ModelCmd.Execute())
		path := filepath.Join(dir, "test-model.tar")
		require.Equal(t, expected, archiveTestEffectiveACEs(t, path))
		checkUpdate(t, dir, path)
	})
}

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
	require.NoError(t, saveArchiveFile(path, 0600, write))
	require.True(t, archivePrincipalCanRead(t, path))
	private, err := windows.SecurityDescriptorFromString(fmt.Sprintf("D:P(A;;FA;;;%s)(A;;FA;;;SY)", user.User.Sid.String()))
	require.NoError(t, err)
	privateACL, _, err := private.DACL()
	require.NoError(t, err)
	require.NoError(t, windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, privateACL, nil))
	require.False(t, archivePrincipalCanRead(t, path))
	require.NoError(t, saveArchiveFile(path, 0600, write))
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
	require.Error(t, saveArchiveFile(path, 0600, write))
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
	err = saveArchiveFile(path, 0600, write)
	require.ErrorContains(t, err, retained)
	require.NotEmpty(t, retained)
	t.Cleanup(func() { _ = os.Remove(retained); _ = os.Remove(filepath.Dir(retained)) })
	require.False(t, archivePrincipalCanRead(t, retained))
	data, err := os.ReadFile(retained)
	require.NoError(t, err)
	require.Equal(t, "private archive", string(data))
}
