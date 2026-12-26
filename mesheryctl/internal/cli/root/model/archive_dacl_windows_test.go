package model

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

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

func TestArchiveWindowsPrivateStaging(t *testing.T) {
	dir := t.TempDir()
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;WD)(A;OICI;FR;;;AU)")
	require.NoError(t, err)
	acl, _, err := sd.DACL()
	require.NoError(t, err)
	require.NoError(t, windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil))
	file, err := createModelArchiveTempFile(filepath.Join(dir, "archive.tar"), 0600)
	require.NoError(t, err)
	path := file.Name()
	require.NoError(t, file.Close())
	t.Cleanup(func() { _ = os.Remove(path); _ = os.Remove(filepath.Dir(path)) })
	require.NotContains(t, archiveTestDACL(t, filepath.Dir(path)), ";;;AU)")
	require.NotContains(t, archiveTestDACL(t, path), ";;;AU)")
	require.NotContains(t, archiveTestDACL(t, path), ";;;WD)")
}
