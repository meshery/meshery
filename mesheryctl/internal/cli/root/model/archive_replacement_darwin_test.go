//go:build cgo

package model

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/jarcoal/httpmock"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/stretchr/testify/require"
)

func TestArchiveReplacementDarwinReruns(t *testing.T) {
	t.Run("build", func(t *testing.T) {
		modelsDir, dir := setupModelBuildSaveTest(t)
		path := filepath.Join(dir, saveTestArchiveName)
		require.NoError(t, os.WriteFile(path, []byte("original"), 0600))
		for i := 0; i < 2; i++ {
			require.NoError(t, runModelBuildSave(t, modelsDir))
			requireValidArchive(t, path)
			info, err := os.Stat(path)
			require.NoError(t, err)
			require.Equal(t, os.FileMode(0600), info.Mode().Perm())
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
		httpmock.RegisterResponder("GET", fmt.Sprintf("%s/api/registry/export", ctx.BaseURL), httpmock.NewStringResponder(200, "exported archive"))
		dir := t.TempDir()
		path := filepath.Join(dir, "test-model.tar")
		require.NoError(t, os.WriteFile(path, []byte("original"), 0600))
		ModelCmd.SetOut(utils.SetupMeshkitLoggerTesting(t, false))
		for i := 0; i < 2; i++ {
			ModelCmd.SetArgs([]string{"export", "test-model", "--output-location", dir})
			require.NoError(t, ModelCmd.Execute())
			data, err := os.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, "exported archive", string(data))
			info, err := os.Stat(path)
			require.NoError(t, err)
			require.Equal(t, os.FileMode(0600), info.Mode().Perm())
		}
	})
}
