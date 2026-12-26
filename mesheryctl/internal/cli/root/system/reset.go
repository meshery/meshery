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
	"fmt"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var linkDocReset = map[string]string{
	"link":    "![reset-usage](../../../images/reset.png)",
	"caption": "Usage of mesheryctl system reset",
}

// resetCmd represents the reset command
var resetCmd = &cobra.Command{
	Use:   "reset",
	Short: "Reset Meshery's configuration",
	Long: `Reset Meshery to its default configuration.
	Find more information at: https://docs.meshery.io/reference/mesheryctl/system/reset`,
	Example: `
// Resets meshery.yaml file with a copy from Meshery repo
mesheryctl system reset
	`,
	Annotations: linkDocReset,
	Args: func(cmd *cobra.Command, args []string) error {
		if len(args) != 0 {
			return utils.ErrInvalidArgument(fmt.Errorf("this command takes no arguments. See '%s --help' for more information", cmd.CommandPath()))
		}
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		return resetMesheryConfig("")
	},
}

// resets meshery config, skips conirmation if skipConfirmation is true
func resetMesheryConfig(platformOverride string) error {
	var err error
	userResponse := false
	if utils.SilentFlag {
		userResponse = true
	} else {
		// ask user for confirmation
		userResponse, err = utils.AskForConfirmation("Meshery config file will be reset to system defaults. Are you sure you want to continue")
		if err != nil {
			return err
		}
	}
	if !userResponse {
		utils.Log.Info("Reset aborted.")
		return nil
	}

	// Get viper instance used for context
	mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
	if err != nil {
		return err
	}
	// get the platform, channel and the version of the current context
	// if a temp context is set using the -c flag, use it as the current context
	if tempContext != "" {
		err = mctlCfg.SetCurrentContext(tempContext)
		if err != nil {
			return ErrSettingTemporaryContext(err)
		}
	}

	currCtx, err := mctlCfg.GetCurrentContext()
	if err != nil {
		return ErrRetrievingCurrentContext(err)
	}

	utils.Log.Info("Meshery resetting...\n")
	utils.Log.Infof("Current Context: %s", mctlCfg.GetCurrentContextName())
	utils.Log.Infof("Channel: %s", currCtx.GetChannel())
	utils.Log.Infof("Version: %s", currCtx.GetVersion())
	utils.Log.Infof("Platform: %s\n", currCtx.GetPlatform())

	// Reset the config file to the default context
	platform := currCtx.Platform
	if platformOverride != "" {
		platform = platformOverride
	}
	err = resetContextInConfig(mctlCfg.GetCurrentContextName(), platform)
	if err != nil {
		return ErrSettingDefaultContextToConfig(err)
	}

	// Reload configuration from viper to reflect the reset context
	mctlCfg, err = config.GetMesheryCtl(viper.GetViper())
	if err != nil {
		return err
	}

	// If a temporary context was set via -c/--context, re-apply it to the refreshed in-memory config
	if tempContext != "" {
		err = mctlCfg.SetCurrentContext(tempContext)
		if err != nil {
			return ErrSettingTemporaryContext(err)
		}
	}

	return fetchManifestsFunc(mctlCfg)
}

// fetchManifestsFunc allows tests to observe or mock manifest fetching without network calls.
var fetchManifestsFunc = fetchManifests

// resetContextInConfig replaces the named context with the default context,
// keeping its platform. It writes to the meshconfig the command runs with:
// the file given by --config, or the default meshconfig.
func resetContextInConfig(contextName, platform string) error {
	defaultContext := utils.TemplateContext
	defaultContext.Platform = platform
	// Leave current-context as it is: a context picked with --context is only
	// used for this command, and without --context it already is the current one.
	return config.AddContextToConfig(contextName, defaultContext, utils.GetActiveConfigPath(), false, true)
}

// Fetches manifests for meshery components based on the current context
func fetchManifests(mctlCfg *config.MesheryCtlConfig) error {
	currCtx, err := mctlCfg.GetCurrentContext()
	if err != nil {
		return ErrRetrievingCurrentContext(err)
	}

	switch currCtx.GetPlatform() {
	case platformDocker:

		utils.Log.Infof("Fetching default docker-compose file as per current-context: %s...", mctlCfg.GetCurrentContextName())
		err = utils.DownloadDockerComposeFile(currCtx, true)
		if err != nil {
			return utils.ErrDownloadFile(err, utils.DockerComposeFile)
		}

		err = utils.CreateManifestsFolder()

		if err != nil {
			return utils.ErrCreateManifestsFolder(err)
		}

		utils.Log.Infof("...fetching Meshery Operator manifests for Kubernetes...")
		err = utils.DownloadOperatorManifest()

		if err != nil {
			return utils.ErrDownloadFile(err, "operator manifest")
		}

		utils.Log.Info("...meshconfig (" + utils.DockerComposeFile + ") now reset to default settings.")

	case platformKubernetes:

		utils.Log.Infof("Fetching Meshery Server and Meshery Operator manifests for  %s context...", mctlCfg.GetCurrentContextName())
		// fetch the manifest files corresponding to the version specified
		_, err := utils.FetchManifests(currCtx)

		if err != nil {
			return err
		}

		utils.Log.Info("...meshconfig has been reset to default settings.")

	default:
		return ErrUnsupportedPlatform(currCtx.Platform, utils.MesheryFolder)
	}

	return nil
}
