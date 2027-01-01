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
	"bytes"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/constants"
	c "github.com/meshery/meshery/mesheryctl/pkg/constants"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkitkube "github.com/meshery/meshkit/utils/kubernetes"
	"github.com/pkg/errors"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"gopkg.in/yaml.v3"
)

var linkDocUpdate = map[string]string{
	"link":    "![update-usage](../../../images/update.png)",
	"caption": "Usage of mesheryctl system update",
}

var updateUsageMsg = "Usage: mesheryctl system update [flags]\nRun 'mesheryctl system update --help' to see detailed help message"

// updateCmd represents the update command
var updateCmd = &cobra.Command{
	Use:   "update",
	Short: "Pull new Meshery images/manifest files.",
	Long: `Pull new Meshery container images and manifests from artifact repository.
	Find more information at: https://docs.meshery.io/reference/mesheryctl/system/update`,
	Example: `
// Pull new Meshery images from Docker Hub. This does not update mesheryctl. This command may be executed while Meshery is running.
mesheryctl system update

// Update Meshery, but keep the current manifest files
mesheryctl system update --skip-reset
	`,
	Annotations: linkDocUpdate,
	Args: func(_ *cobra.Command, args []string) error {
		if len(args) != 0 {
			return utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", updateUsageMsg))
		}
		return nil
	},
	PreRunE: func(cmd *cobra.Command, args []string) error {
		//Check prerequisite
		hcOptions := &HealthCheckOptions{
			IsPreRunE:  true,
			PrintLogs:  false,
			Subcommand: cmd.Use,
		}
		hc, err := NewHealthChecker(hcOptions)
		if err != nil {
			return err
		}
		return hc.RunPreflightHealthChecks()
	},
	RunE: func(cmd *cobra.Command, args []string) error {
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
				return ErrSetCurrentContext(err)
			}
		}
		currCtx, err := mctlCfg.GetCurrentContext()
		if err != nil {
			return err
		}
		err = currCtx.ValidateVersion()
		if err != nil {
			return err
		}
		if currCtx.GetVersion() != "latest" {
			// ask confirmation if user has pinned the version in config
			utils.Log.Infof("You have pinned version: %s in your current context", currCtx.GetVersion())
			userResponse := false
			if utils.SilentFlag {
				userResponse = true
			} else {
				userResponse, err = utils.AskForConfirmation("Updating Meshery container images/manifest files will supersede the version to latest. Are you sure you want to continue")
				if err != nil {
					return err
				}
			}

			if !userResponse {
				utils.Log.Info("Update aborted.")
				return nil
			}
			currCtx.SetVersion("latest")
		}

		utils.Log.Info("Updating Meshery...")

		switch currCtx.GetPlatform() {
		case platformDocker:
			// The compose file still has the image tags of the last start, so
			// write the tags of the new version before pulling.
			if err = updateDockerComposeFile(currCtx); err != nil {
				return err
			}

			utils.Log.Info("Updating Meshery containers")
			err = utils.UpdateMesheryContainers()
			if err != nil {
				return errors.Wrap(err, utils.SystemError("failed to update Meshery containers"))
			}

			err = config.UpdateContextInConfig(currCtx, mctlCfg.GetCurrentContextName())

			if err != nil {
				return err
			}

		case platformKubernetes:
			// create a client
			kubeClient, err := meshkitkube.New([]byte(""))
			if err != nil {
				return err
			}
			mesheryImageVersion := currCtx.GetVersion()
			// If the user skips reset, then just restart the pods else fetch updated manifest files and apply them
			if !utils.SkipResetFlag {

				// Apply the latest helm chart along with the default image tag specified in the charts "stable-latest"
				if err = upgradeMesheryHelmCharts(kubeClient, currCtx, mesheryImageVersion); err != nil {
					return errors.Wrap(err, "cannot update Meshery")
				}
			}

			// run k8s checks to make sure if k8s cluster is running
			hcOptions := &HealthCheckOptions{
				PrintLogs:           false,
				IsPreRunE:           false,
				Subcommand:          "",
				RunKubernetesChecks: true,
			}
			hc, err := NewHealthChecker(hcOptions)
			if err != nil {
				return err
			}
			// If k8s is available in case of platform docker than we deploy operator
			if err = hc.Run(); err != nil {
				return ErrHealthCheckFailed(err)
			}

			if err = saveLatestAndStartIfStopped(currCtx, mctlCfg.GetCurrentContextName()); err != nil {
				return err
			}

			utils.Log.Info("... updated Meshery in the Kubernetes Cluster.")
		}

		utils.Log.Info("Meshery is now up-to-date")
		return nil
	},
	PersistentPreRun: func(cmd *cobra.Command, args []string) {
		utils.CheckMesheryctlClientVersion(constants.GetMesheryctlVersion())
	},
}

// startMesheryFn and areMesheryComponentsRunningFn start Meshery and report
// whether it is running. Tests replace them.
var (
	startMesheryFn                = start
	areMesheryComponentsRunningFn = utils.AreMesheryComponentsRunning
)

// saveLatestAndStartIfStopped saves version "latest" to the context, then
// starts Meshery if it is not running. The save has to come first: start reads
// the version from the config file, so starting before the save would deploy
// the pinned version over the upgrade. If the running check or start fails,
// keep "latest" in the config so the next start uses the requested version.
func saveLatestAndStartIfStopped(currCtx *config.Context, contextName string) error {
	currCtx.SetVersion("latest")
	if err := config.UpdateContextInConfig(currCtx, contextName); err != nil {
		return err
	}

	running, err := areMesheryComponentsRunningFn(currCtx.GetPlatform())
	if err != nil {
		return err
	}
	if !running {
		if err := startMesheryFn(); err != nil {
			return ErrRestartMeshery(err)
		}
	}
	return nil
}

// applyHelmChartsFn applies the Meshery Helm charts. Tests replace it.
var applyHelmChartsFn = applyHelmCharts

// upgradeMesheryHelmCharts upgrades the Meshery Helm releases with the same
// callback and provider URLs that system start installs them with. A Helm
// upgrade with new values does not keep the release's previous values, so
// leaving the URLs out would drop them from the Meshery deployment.
func upgradeMesheryHelmCharts(kubeClient *meshkitkube.Client, currCtx *config.Context, mesheryImageVersion string) error {
	callbackURL := viper.GetString(c.CallbackURLENV)
	providerURL := viper.GetString(c.ProviderURLsENV)
	return applyHelmChartsFn(kubeClient, currCtx, mesheryImageVersion, false, meshkitkube.UPGRADE, callbackURL, providerURL)
}

// updateDockerComposeFile prepares the compose file for the context's version.
// With --skip-reset, an existing file is kept and only its image tags change.
func updateDockerComposeFile(currCtx *config.Context) error {
	imageVersion := resolveMesheryImageVersion(currCtx)
	callbackURL := viper.GetString(c.CallbackURLENV)

	if utils.SkipResetFlag {
		if _, err := os.Stat(utils.DockerComposeFile); !os.IsNotExist(err) {
			services, err := buildAllowedDockerServices(currCtx, imageVersion, callbackURL)
			if err != nil {
				return err
			}
			return updateDockerComposeImages(utils.DockerComposeFile, services)
		}
	}

	_, _, err := writeDockerComposeFile(currCtx, imageVersion, callbackURL)
	return err
}

// updateDockerComposeImages sets the image tags of the given services that the
// compose file already has, and keeps the file's own registry and repository.
// It edits the YAML nodes, because Viper would drop comments and lowercase the
// names of environment variables.
func updateDockerComposeImages(path string, services map[string]utils.Service) error {
	content, err := os.ReadFile(path)
	if err != nil {
		return err
	}

	var updated bytes.Buffer
	encoder := yaml.NewEncoder(&updated)
	changed := false
	decoder := yaml.NewDecoder(bytes.NewReader(content))
	for {
		var document yaml.Node
		if err := decoder.Decode(&document); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return err
		}

		if len(document.Content) > 0 {
			composeServices := mappingValue(document.Content[0], "services")
			for name, service := range services {
				image := mappingValue(mappingValue(composeServices, name), "image")
				if image == nil {
					continue
				}
				if newImage := withImageTag(image, service.Image); newImage != "" {
					image.SetString(newImage)
					changed = true
				}
			}
		}
		if err := encoder.Encode(&document); err != nil {
			return err
		}
	}
	if err := encoder.Close(); err != nil {
		return err
	}
	if !changed {
		return nil
	}

	if err := os.WriteFile(path, updated.Bytes(), 0o600); err != nil {
		return ErrWriteConfig(err)
	}
	return nil
}

// withImageTag returns the image of a compose file with the tag of newImage, or
// "" when it has to stay as it is: newImage has no tag, the image already has
// that tag, or it contains a variable, whose value may have the tag.
func withImageTag(image *yaml.Node, newImage string) string {
	current := image.Value
	if image.Kind == yaml.AliasNode {
		current = image.Alias.Value
	}
	tag := strings.TrimPrefix(newImage, imageRepository(newImage))
	updated := imageRepository(current) + tag
	if tag == "" || current == "" || strings.Contains(current, "$") || updated == current {
		return ""
	}
	return updated
}

// mappingValue returns the value of a key in a YAML mapping, or nil.
func mappingValue(mapping *yaml.Node, key string) *yaml.Node {
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			return mapping.Content[i+1]
		}
	}
	return nil
}

func init() {
	updateCmd.Flags().BoolVarP(&utils.SkipResetFlag, "skip-reset", "", false, "(optional) skip checking for new Meshery manifest files.")
}
