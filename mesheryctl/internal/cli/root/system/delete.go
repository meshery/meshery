// Copyright Meshery Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package system

import (
	"context"
	"fmt"
	"os"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/pkg/errors"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var deleteUsageMsg = "Usage: mesheryctl system delete [flags]\nRun 'mesheryctl system delete --help' to see detailed help message"

// deleteCmd represents the delete command
var deleteCmd = &cobra.Command{
	Use:   "delete",
	Short: "Delete Meshery containers",
	Long: `Delete Meshery containers. This command stops and removes all Meshery containers created by docker-compose.
	Find more information at: https://docs.meshery.io/reference/mesheryctl/system/delete`,
	Example: `
// Delete Meshery containers
mesheryctl system delete

// Delete Meshery containers without confirmation
mesheryctl system delete -y
`,
	Args: func(_ *cobra.Command, args []string) error {
		if len(args) != 0 {
			return utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", deleteUsageMsg))
		}
		return nil
	},
	PreRunE: func(cmd *cobra.Command, args []string) error {
		// Check prerequisite
		hcOptions := &HealthCheckOptions{
			IsPreRunE:  true,
			PrintLogs:  false,
			Subcommand: cmd.Use,
		}
		hc, err := NewHealthChecker(hcOptions)
		if err != nil {
			return ErrHealthCheckFailed(err)
		}
		return hc.RunPreflightHealthChecks()
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := deleteContainers(); err != nil {
			return errors.Wrap(err, utils.SystemError("failed to delete Meshery containers"))
		}
		return nil
	},
}

func deleteContainers() error {
	// Get viper instance used for context
	mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
	if err != nil {
		return errors.Wrap(err, "error processing config")
	}

	// if a temp context is set using the -c flag, use it as the current context
	err = mctlCfg.SetCurrentContext(tempContext)
	if err != nil {
		return errors.Wrap(err, "failed to retrieve current-context")
	}

	currCtx, err := mctlCfg.GetCurrentContext()
	if err != nil {
		return err
	}

	switch currCtx.GetPlatform() {
	case platformDocker:
		// if the platform is docker, then remove all the containers
		if _, err := os.Stat(utils.MesheryFolder); os.IsNotExist(err) {
			if err := os.Mkdir(utils.MesheryFolder, 0777); err != nil {
				return ErrCreateDir(err, utils.MesheryFolder)
			}
		}

		// Ask for confirmation
		userResponse := false
		if utils.SilentFlag {
			userResponse = true
		} else {
			userResponse, err = utils.AskForConfirmation("Meshery containers will be deleted. Are you sure you want to continue")
			if err != nil {
				return err
			}
		}

		if !userResponse {
			utils.Log.Info("Delete aborted.")
			return nil
		}

		utils.Log.Info("Deleting Meshery containers...")

		// Use compose library to remove containers
		composeClient, err := utils.NewComposeClient()
		if err != nil {
			return utils.ErrDockerComposeClient(err)
		}

		// Stop the containers first: Compose only removes stopped containers, and
		// skips running ones without an error.
		if err := composeClient.Stop(context.Background(), utils.DockerComposeFile); err != nil {
			return utils.ErrDockerComposeStop(err)
		}

		// Remove all Docker containers (equivalent to docker compose rm)
		if err := composeClient.Remove(context.Background(), utils.DockerComposeFile); err != nil {
			return utils.ErrDockerComposeRemove(err)
		}
		utils.Log.Info("Meshery containers deleted.")
	case platformKubernetes:
		utils.Log.Info("The 'delete' command is only supported for the Docker platform.")
		utils.Log.Info("For Kubernetes, use 'mesheryctl system stop' to remove Meshery resources.")
	default:
		return ErrUnsupportedPlatform(currCtx.GetPlatform(), utils.CfgFile)
	}

	return nil
}

func init() {
	// No additional flags for delete command
}
