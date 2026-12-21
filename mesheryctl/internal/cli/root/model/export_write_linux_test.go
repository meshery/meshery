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
	require.NoError(t, syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: 4, Max: 4}))
	ModelCmd.SetArgs([]string{"export", "test-model", "--output-location", dir})
	require.Error(t, ModelCmd.Execute())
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
	syscall.Umask(0o200)
	ModelCmd.SetArgs([]string{"export", "test-model", "--output-location", dir})
	require.NoError(t, ModelCmd.Execute())
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "replacement archive", string(got))
}
