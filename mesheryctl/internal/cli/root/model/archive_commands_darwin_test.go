package model

import (
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"testing"

	"github.com/jarcoal/httpmock"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/stretchr/testify/require"
)

func TestArchiveDarwinCommands(t *testing.T) {
	for _, command := range []string{"build", "export"} {
		for _, scenario := range []string{"new", "no ACL", "deny ACL", "inherited deny"} {
			t.Run(command+"/"+scenario, func(t *testing.T) {
				var path string
				var run func() error
				if command == "build" {
					models, dir := setupModelBuildSaveTest(t)
					path = filepath.Join(dir, saveTestArchiveName)
					run = func() error { return runModelBuildSave(t, models) }
				} else {
					ctx := utils.InitTestEnvironment(t)
					defer utils.StopMockery(t)
					oldToken := utils.TokenFlag
					defer func() { utils.TokenFlag = oldToken }()
					utils.TokenFlag = utils.GetToken(t)
					mesheryctlflags.InitValidators(ModelCmd)
					defer utils.ResetCommandFlags(ModelCmd, t)
					httpmock.RegisterResponder("GET", fmt.Sprintf("%s/api/registry/export", ctx.BaseURL), httpmock.NewStringResponder(200, "exported archive"))
					dir := t.TempDir()
					path = filepath.Join(dir, "test-model.tar")
					ModelCmd.SetOut(utils.SetupMeshkitLoggerTesting(t, false))
					run = func() error {
						ModelCmd.SetArgs([]string{"export", "test-model", "--output-location", dir})
						return ModelCmd.Execute()
					}
				}
				if scenario != "new" && scenario != "inherited deny" {
					require.NoError(t, os.WriteFile(path, []byte("original"), 0600))
				}
				if scenario == "deny ACL" {
					u, err := user.Current()
					require.NoError(t, err)
					output, err := exec.Command("chmod", "+a", u.Username+" deny read", path).CombinedOutput()
					require.NoError(t, err, string(output))
				}
				if scenario == "inherited deny" {
					dir := filepath.Dir(path)
					t.Cleanup(func() {
						output, err := exec.Command("chmod", "-N", dir).CombinedOutput()
						if err != nil {
							t.Errorf("remove directory ACL: %v: %s", err, output)
						}
					})
					u, err := user.Current()
					require.NoError(t, err)
					output, err := exec.Command("chmod", "+a", u.Username+" deny read,file_inherit", dir).CombinedOutput()
					require.NoError(t, err, string(output))
				}
				err := run()
				succeeds := (scenario == "new" || scenario == "inherited deny") || (archiveCGOEnabled && scenario == "no ACL")
				if succeeds {
					require.NoError(t, err)
					if scenario == "inherited deny" {
						output, err := exec.Command("ls", "-le", path).CombinedOutput()
						require.NoError(t, err, string(output))
						require.Contains(t, string(output), "deny")
						require.Contains(t, string(output), "read")
						output, err = exec.Command("chmod", "-N", path).CombinedOutput()
						require.NoError(t, err, string(output))
					}
					if command == "build" {
						requireValidArchive(t, path)
					} else {
						data, err := os.ReadFile(path)
						require.NoError(t, err)
						require.Equal(t, "exported archive", string(data))
					}
				} else {
					require.Error(t, err)
					if scenario == "deny ACL" {
						output, err := exec.Command("chmod", "-N", path).CombinedOutput()
						require.NoError(t, err, string(output))
					}
					data, err := os.ReadFile(path)
					require.NoError(t, err)
					require.Equal(t, "original", string(data))
				}
			})
		}
	}
}
