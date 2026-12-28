//go:build linux

package model

import (
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/jarcoal/httpmock"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/outputfile"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/stretchr/testify/require"
)

func TestExportPreservesArchiveOnWriteFailure(t *testing.T) {
	caseName := os.Getenv("MESHERY_EXPORT_WRITE_FAILURE_CHILD")
	if caseName == "" {
		for _, name := range []string{"existing", "new"} {
			t.Run(name, func(t *testing.T) {
				cmd := exec.Command(os.Args[0], "-test.run=^TestExportPreservesArchiveOnWriteFailure$")
				cmd.Env = append(os.Environ(), "MESHERY_EXPORT_WRITE_FAILURE_CHILD="+name)
				output, err := cmd.CombinedOutput()
				require.NoError(t, err, "%s", output)
			})
		}
		return
	}

	ctx := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	utils.TokenFlag = utils.GetToken(t)
	mesheryctlflags.InitValidators(ModelCmd)
	ModelCmd.SetOut(utils.SetupMeshkitLoggerTesting(t, false))
	httpmock.RegisterResponder("GET", fmt.Sprintf("%s/api/registry/export", ctx.BaseURL),
		func(*http.Request) (*http.Response, error) {
			return httpmock.NewStringResponse(200, "replacement archive"), nil
		})
	dir := t.TempDir()
	path := filepath.Join(dir, "test-model.tar")
	if caseName == "existing" {
		require.NoError(t, os.WriteFile(path, []byte("original archive"), 0o644))
	}
	var originalLimit syscall.Rlimit
	require.NoError(t, syscall.Getrlimit(syscall.RLIMIT_FSIZE, &originalLimit))
	defer func() {
		require.NoError(t, syscall.Setrlimit(syscall.RLIMIT_FSIZE, &originalLimit))
	}()
	require.NoError(t, syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: 4, Max: originalLimit.Max}))
	ModelCmd.SetArgs([]string{"export", "test-model", "--output-location", dir})
	require.ErrorContains(t, ModelCmd.Execute(), "file too large")
	if caseName == "existing" {
		got, err := os.ReadFile(path)
		require.NoError(t, err)
		require.Equal(t, "original archive", string(got))
	} else {
		_, err := os.Stat(path)
		require.True(t, os.IsNotExist(err), "failed export must not leave an archive")
	}
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	wantEntries := 0
	if caseName == "existing" {
		wantEntries = 1
	}
	require.Len(t, entries, wantEntries, "temporary archive must be removed")
}

func TestExportWithRestrictiveUmask(t *testing.T) {
	caseName := os.Getenv("MESHERY_EXPORT_UMASK_CHILD")
	if caseName == "" {
		for _, name := range []string{"existing", "new"} {
			t.Run(name, func(t *testing.T) {
				cmd := exec.Command(os.Args[0], "-test.run=^TestExportWithRestrictiveUmask$")
				cmd.Env = append(os.Environ(), "MESHERY_EXPORT_UMASK_CHILD="+name)
				output, err := cmd.CombinedOutput()
				require.NoError(t, err, "%s", output)
			})
		}
		return
	}
	ctx := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	utils.TokenFlag = utils.GetToken(t)
	mesheryctlflags.InitValidators(ModelCmd)
	ModelCmd.SetOut(utils.SetupMeshkitLoggerTesting(t, false))
	httpmock.RegisterResponder("GET", fmt.Sprintf("%s/api/registry/export", ctx.BaseURL),
		func(*http.Request) (*http.Response, error) {
			return httpmock.NewStringResponse(200, "replacement archive"), nil
		})
	dir := t.TempDir()
	path := filepath.Join(dir, "test-model.tar")
	if caseName == "existing" {
		require.NoError(t, os.WriteFile(path, []byte("old"), 0o600))
	}
	originalUmask := syscall.Umask(0o200)
	defer syscall.Umask(originalUmask)
	ModelCmd.SetArgs([]string{"export", "test-model", "--output-location", dir})
	require.NoError(t, ModelCmd.Execute())
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "replacement archive", string(got))
}

func TestArchiveReplacementPreservesLinksAndAttributes(t *testing.T) {
	for _, symlink := range []bool{false, true} {
		t.Run(fmt.Sprintf("symlink=%t", symlink), func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "archive.tar")
			link := filepath.Join(dir, "other.tar")
			require.NoError(t, os.WriteFile(path, []byte("original"), 0o640))
			require.NoError(t, os.Link(path, link))
			target := path
			if symlink {
				target = filepath.Join(dir, "symlink.tar")
				require.NoError(t, os.Symlink(path, target))
			}
			err := outputfile.Save(target, 0o644, func(f *os.File) error { _, err := f.WriteString("replacement"); return err })
			require.ErrorContains(t, err, "hard links")
			for _, name := range []string{path, link} {
				got, err := os.ReadFile(name)
				require.NoError(t, err)
				require.Equal(t, "original", string(got))
			}
		})
	}
	t.Run("attributes", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "archive.tar")
		require.NoError(t, os.WriteFile(path, []byte("original"), 0o640))
		err := syscall.Setxattr(path, "user.meshery-test", []byte("restricted"), 0)
		if err == syscall.ENOTSUP {
			t.Skip("filesystem does not support extended attributes")
		}
		require.NoError(t, err)
		before, err := os.Stat(path)
		require.NoError(t, err)
		require.NoError(t, outputfile.Save(path, 0o644, func(f *os.File) error { _, err := f.WriteString("replacement"); return err }))
		after, err := os.Stat(path)
		require.NoError(t, err)
		require.Equal(t, before.Mode(), after.Mode())
		require.Equal(t, before.Sys().(*syscall.Stat_t).Uid, after.Sys().(*syscall.Stat_t).Uid)
		require.Equal(t, before.Sys().(*syscall.Stat_t).Gid, after.Sys().(*syscall.Stat_t).Gid)
		buf := make([]byte, 100)
		n, err := syscall.Getxattr(path, "user.meshery-test", buf)
		require.NoError(t, err)
		require.Equal(t, "restricted", string(buf[:n]))
		got, err := os.ReadFile(path)
		require.NoError(t, err)
		require.Equal(t, "replacement", string(got))
	})
}

func TestArchiveReplacementDropsInheritedACL(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "archive.tar")
	require.NoError(t, os.WriteFile(path, []byte("original"), 0o640))
	// Linux POSIX ACL xattr: owner rwx, named user r--, group r-x, mask r-x, other ---.
	acl := []byte{2, 0, 0, 0, 1, 0, 7, 0, 255, 255, 255, 255, 2, 0, 4, 0, 57, 48, 0, 0, 4, 0, 5, 0, 255, 255, 255, 255, 16, 0, 5, 0, 255, 255, 255, 255, 32, 0, 0, 0, 255, 255, 255, 255}
	err := syscall.Setxattr(dir, "system.posix_acl_default", acl, 0)
	if err == syscall.ENOTSUP || err == syscall.EOPNOTSUPP {
		t.Skip("filesystem does not support POSIX ACLs")
	}
	require.NoError(t, err)
	require.NoError(t, outputfile.Save(path, 0o644, func(f *os.File) error {
		size, err := syscall.Getxattr(f.Name(), "system.posix_acl_access", nil)
		require.NoError(t, err)
		require.Positive(t, size)
		_, err = f.WriteString("replacement")
		return err
	}))
	_, err = syscall.Getxattr(path, "system.posix_acl_access", nil)
	require.ErrorIs(t, err, syscall.ENODATA)
	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o640), info.Mode().Perm())
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "replacement", string(got))
}
