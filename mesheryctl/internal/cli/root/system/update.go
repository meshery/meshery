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
	"context"
	"fmt"
	"io"
	"os"
	"strconv"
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
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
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

			if err := updateKubernetesDeployment(kubeClient, currCtx, mctlCfg.GetCurrentContextName()); err != nil {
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

// Tests replace these to run without a cluster.
var (
	startFn                  = start
	componentsRunningFn      = utils.AreMesheryComponentsRunning
	helmReleasesUpgradableFn = func(kubeClient *meshkitkube.Client) (bool, error) {
		return helmReleasesUpgradable(kubeClient.KubeClient)
	}
)

// updateKubernetesDeployment upgrades the Helm releases of Meshery, or starts
// Meshery when it is not installed, because Helm cannot upgrade a release that
// is not installed. It then saves the version in currCtx to the meshconfig.
func updateKubernetesDeployment(kubeClient *meshkitkube.Client, currCtx *config.Context, contextName string) error {
	running, err := componentsRunningFn(currCtx.GetPlatform())
	if err != nil {
		return err
	}
	installed := running
	if !running {
		// The releases can still be installed when their deployments were
		// deleted. Helm refuses to install them again, but an upgrade brings
		// the deployments back.
		installed, err = helmReleasesUpgradableFn(kubeClient)
		if err != nil {
			return err
		}
	}
	if !installed {
		return startNewVersion(contextName, currCtx.GetVersion())
	}

	if !running || !utils.SkipResetFlag {
		// The charts are downloaded to this folder. It does not exist when
		// Meshery was not started by mesheryctl on this machine.
		if err := utils.CreateManifestsFolder(); err != nil {
			return utils.ErrCreateManifestsFolder(err)
		}
		if err := upgradeMesheryHelmCharts(kubeClient, currCtx, currCtx.GetVersion()); err != nil {
			return errors.Wrap(err, "cannot update Meshery")
		}
	}
	_, err = saveContextVersion(contextName, currCtx.GetVersion())
	return err
}

// startNewVersion starts Meshery with the given version. start reads the version
// from the meshconfig, which can still hold the pinned one that the user agreed
// to supersede, so the new version is saved first. When start fails, the update
// did not complete and the previous version is put back. The charts can be
// installed by then, and the next update only upgrades them, so the user is told
// how to save the endpoint that start did not get to.
func startNewVersion(contextName, version string) error {
	previous, err := saveContextVersion(contextName, version)
	if err != nil {
		return err
	}
	if err := startFn(); err != nil {
		if _, restoreErr := saveContextVersion(contextName, previous); restoreErr != nil {
			utils.Log.Warnf("Could not set the version of context %q back to %q: %v", contextName, previous, restoreErr)
		}
		utils.Log.Warnf("Meshery may be installed without its endpoint in the meshconfig. When it is running, `mesheryctl system dashboard` saves the endpoint.")
		return ErrRestartMeshery(err)
	}
	return nil
}

// saveContextVersion saves the version of a context to the meshconfig and
// returns the one it replaces. The other settings are kept as they are now,
// because start saves the endpoint that it finds for Meshery Server.
func saveContextVersion(contextName, version string) (string, error) {
	mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
	if err != nil {
		return "", err
	}
	ctx, err := mctlCfg.CheckIfGivenContextIsValid(contextName)
	if err != nil {
		return "", err
	}
	previous := ctx.GetVersion()
	ctx.SetVersion(version)
	return previous, config.UpdateContextInConfig(ctx, contextName)
}

// helmReleasesUpgradable reports whether Helm can upgrade both Meshery releases.
// Helm keeps each revision in a secret with these labels.
func helmReleasesUpgradable(client kubernetes.Interface) (bool, error) {
	for _, release := range []string{"meshery", "meshery-operator"} {
		secrets, err := client.CoreV1().Secrets(utils.MesheryNamespace).List(context.TODO(), metav1.ListOptions{
			LabelSelector: "owner=helm,name=" + release,
		})
		if err != nil {
			return false, ErrK8SQuery(err)
		}
		if !revisionsUpgradable(secrets.Items) {
			return false, nil
		}
	}
	return true, nil
}

// revisionsUpgradable follows the rule of helm upgrade: it needs a deployed
// revision, or a latest revision that failed or was superseded. Installing is no
// way out of a failed release, because Helm refuses a name that is still in use.
func revisionsUpgradable(revisions []corev1.Secret) bool {
	latest, latestStatus := 0, ""
	for _, revision := range revisions {
		status := revision.Labels["status"]
		if status == "deployed" {
			return true
		}
		if version, err := strconv.Atoi(revision.Labels["version"]); err == nil && version > latest {
			latest, latestStatus = version, status
		}
	}
	return latestStatus == "failed" || latestStatus == "superseded"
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
