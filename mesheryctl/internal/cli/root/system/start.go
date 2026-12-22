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
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/Masterminds/semver/v3"
	"github.com/pkg/errors"
	helmrelease "helm.sh/helm/v3/pkg/release"
	helmstorage "helm.sh/helm/v3/pkg/storage"
	helmdriver "helm.sh/helm/v3/pkg/storage/driver"

	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/constants"
	pkgconstants "github.com/meshery/meshery/mesheryctl/pkg/constants"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"

	meshkitutils "github.com/meshery/meshkit/utils"
	meshkitkube "github.com/meshery/meshkit/utils/kubernetes"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"k8s.io/client-go/kubernetes"
)

// flags
type cmdSystemStart struct {
	SkipUpdate  bool   `json:"skipUpdate" validate:"boolean"`
	SkipBrowser bool   `json:"skipBrowser" validate:"boolean"`
	Reset       bool   `json:"reset" validate:"boolean"`
	Platform    string `json:"platform" validate:"omitempty"`
	Provider    string `json:"provider" validate:"omitempty"`
}

var systemStart cmdSystemStart

var (
	skipUpdateFlag  bool
	skipBrowserFlag bool
)

var startUsageMsg = `Usage: mesheryctl system start [flags]
Run 'mesheryctl system start --help' to see detailed help message`

// startCmd represents the start command
var startCmd = &cobra.Command{
	Use:   "start",
	Short: "Start Meshery",
	Long: `Start Meshery and each of its cloud native components.
	Find more information at: https://docs.meshery.io/reference/mesheryctl/system/start`,
	Args: func(cmd *cobra.Command, args []string) error {
		if len(args) != 0 {
			return utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", startUsageMsg))
		}
		return nil
	},
	Example: `
// Start meshery
mesheryctl system start

// (optional) skip opening of MesheryUI in browser.
mesheryctl system start --skip-browser

// (optional) skip checking for new updates available in Meshery.
mesheryctl system start --skip-update

// Reset Meshery's configuration file to default settings.
mesheryctl system start --reset

// Specify Platform to deploy Meshery to.
mesheryctl system start -p docker

// Specify Provider to use.
mesheryctl system start --provider Meshery
	`,
	PreRunE: func(cmd *cobra.Command, args []string) error {
		if err := mesheryctlflags.ValidateCmdFlags(cmd, &systemStart); err != nil {
			return err
		}
		//Check prerequisite
		hcOptions := &HealthCheckOptions{
			IsPreRunE:  true,
			PrintLogs:  false,
			Subcommand: cmd.Use,
		}
		hc, err := NewHealthChecker(hcOptions)
		if err != nil {
			return ErrHealthCheckFailed(err)
		}
		// execute healthchecks
		err = hc.RunPreflightHealthChecks()
		if err != nil {
			cmd.SilenceUsage = true
			return err
		}
		cfg, err := config.GetMesheryCtl(viper.GetViper())
		if err != nil {
			return err
		}
		// Validate the version of the context Meshery will start with, which is
		// the one given by --context when it is set.
		if tempContext != "" {
			if err := cfg.SetCurrentContext(tempContext); err != nil {
				return ErrGetCurrentContext(err)
			}
		}
		ctx, err := cfg.GetCurrentContext()
		if err != nil {
			return ErrGetCurrentContext(err)
		}
		err = ctx.ValidateVersion()
		if err != nil {
			return ErrValidateVersion(err)
		}
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := start(); err != nil {
			return errors.Wrap(err, utils.SystemError("failed to start Meshery"))
		}
		return nil
	},
	PersistentPreRun: func(cmd *cobra.Command, args []string) {
		mesheryctlflags.InitValidators(cmd)
		utils.CheckMesheryctlClientVersion(constants.GetMesheryctlVersion())
	},
}

func start() error {
	if err := ensureMesheryFolder(); err != nil {
		return err
	}
	utils.Log.Debug("Meshery folder exists. Preparing start context...")
	mctlCfg, currCtx, mesheryImageVersion, callbackURL, providerURL, err := prepareStartContext()
	if err != nil {
		return err
	}

	utils.Log.Debugf("Starting Meshery using platform: %s", currCtx.GetPlatform())
	switch currCtx.GetPlatform() {
	case platformDocker:
		if err := startDockerDeployment(mctlCfg, currCtx, mesheryImageVersion, callbackURL); err != nil {
			return err
		}
	case platformKubernetes:
		if err := startKubernetesDeployment(currCtx, mesheryImageVersion, callbackURL, providerURL); err != nil {
			return err
		}
	default:
		return unsupportedPlatformError(currCtx.GetPlatform())
	}

	if skipBrowserFlag {
		utils.Log.Info("Meshery deployed. Use `mesheryctl system dashboard` to access the UI.")
		return nil
	}
	if err := dashboardCmd.RunE(nil, nil); err != nil {
		utils.Log.Warnf("Meshery deployed successfully, but could not open dashboard: %v\nRun `mesheryctl system dashboard` to access the UI.", err)
	}
	return nil
}

func ensureMesheryFolder() error {
	if _, err := os.Stat(utils.MesheryFolder); os.IsNotExist(err) {
		if err := os.Mkdir(utils.MesheryFolder, 0777); err != nil {
			return ErrCreateDir(err, utils.MesheryFolder)
		}
	}

	return nil
}

func prepareStartContext() (*config.MesheryCtlConfig, *config.Context, string, string, string, error) {
	mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
	if err != nil {
		return nil, nil, "", "", "", errors.Wrap(err, "error processing config")
	}

	if tempContext != "" {
		if err := mctlCfg.SetCurrentContext(tempContext); err != nil {
			return nil, nil, "", "", "", errors.Wrap(err, "failed to set temporary context")
		}
	}

	currCtx, err := mctlCfg.GetCurrentContext()
	if err != nil {
		return nil, nil, "", "", "", err
	}

	if utils.PlatformFlag != "" {
		switch utils.PlatformFlag {
		case platformDocker, platformKubernetes:
			currCtx.SetPlatform(utils.PlatformFlag)
		default:
			return nil, nil, "", "", "", ErrUnsupportedPlatform(utils.PlatformFlag, utils.CfgFile)
		}
	}

	if providerFlag != "" {
		currCtx.SetProvider(providerFlag)
	}

	if err := config.UpdateContextInConfig(currCtx, mctlCfg.GetCurrentContextName()); err != nil {
		return nil, nil, "", "", "", err
	}

	if utils.ResetFlag {
		if err := resetMesheryConfig(); err != nil {
			return nil, nil, "", "", "", ErrResetMeshconfig(err)
		}
	}

	callbackURL := viper.GetString(pkgconstants.CallbackURLENV)
	providerURL := viper.GetString(pkgconstants.ProviderURLsENV)

	return mctlCfg, currCtx, resolveMesheryImageVersion(currCtx), callbackURL, providerURL, nil
}

func resolveMesheryImageVersion(currCtx *config.Context) string {
	if currCtx.GetChannel() == "stable" && currCtx.GetVersion() == "latest" {
		return "latest"
	}

	return currCtx.GetVersion()
}

func startDockerDeployment(mctlCfg *config.MesheryCtlConfig, currCtx *config.Context, mesheryImageVersion, callbackURL string) error {
	if err := utils.DownloadDockerComposeFile(currCtx, true); err != nil {
		return utils.ErrDownloadFile(err, utils.DockerComposeFile)
	}

	utils.ViperCompose.SetConfigFile(utils.DockerComposeFile)
	if err := utils.ViperCompose.ReadInConfig(); err != nil {
		return err
	}

	compose := &utils.DockerCompose{}
	if err := utils.ViperCompose.Unmarshal(&compose); err != nil {
		return ErrUnmarshalDockerCompose(err, utils.DockerComposeFile)
	}

	userPort, err := configureDockerServices(currCtx, mesheryImageVersion, callbackURL)
	if err != nil {
		return err
	}

	if skipUpdateFlag {
		utils.Log.Info("Skipping Meshery update...")
	} else if err := utils.UpdateMesheryContainers(); err != nil {
		return ErrUpdateContainers(err)
	}

	endpoint, err := resolveDockerEndpoint(mctlCfg, currCtx, userPort)
	if err != nil {
		return err
	}

	composeClient, err := utils.NewComposeClient()
	if err != nil {
		return ErrCreatingDockerClient(err)
	}

	if err := startDockerCompose(composeClient); err != nil {
		return err
	}

	if err := waitForMesheryContainer(composeClient); err != nil {
		return err
	}

	waitForMesheryEndpoint(endpoint)
	return nil
}

func configureDockerServices(currCtx *config.Context, mesheryImageVersion, callbackURL string) ([]string, error) {
	userPort := strings.Split(currCtx.GetEndpoint(), ":")
	containerPort := strings.Split(utils.Services["meshery"].Ports[0], ":")
	userPortMapping := userPort[len(userPort)-1] + ":" + containerPort[len(containerPort)-1]
	utils.Services["meshery"].Ports[0] = userPortMapping

	allowedServices, err := buildAllowedDockerServices(currCtx, mesheryImageVersion, callbackURL)
	if err != nil {
		return nil, err
	}

	for name, service := range allowedServices {
		utils.ViperCompose.Set(fmt.Sprintf("services.%s", name), service)
		if err := utils.ViperCompose.WriteConfig(); err != nil {
			return nil, ErrWriteConfig(err)
		}
	}

	return userPort, nil
}

func buildAllowedDockerServices(currCtx *config.Context, mesheryImageVersion, callbackURL string) (map[string]utils.Service, error) {
	requiredServices := []string{"meshery", "watchtower"}
	allowedServices := map[string]utils.Service{}

	if err := validateComponents(currCtx.GetComponents()); err != nil {
		return nil, err
	}

	for _, component := range currCtx.GetComponents() {
		service := utils.Services[component]

		spliter := strings.Split(service.Image, ":")
		service.Image = fmt.Sprintf("%s:%s-%s", spliter[0], currCtx.GetChannel(), "latest")
		utils.Services[component] = service
		allowedServices[component] = utils.Services[component]
	}

	for _, serviceName := range requiredServices {
		if serviceName == "watchtower" {
			allowedServices[serviceName] = utils.Services[serviceName]
			continue
		}

		service, ok := utils.Services[serviceName]
		if !ok {
			return nil, errors.New("unable to extract meshery version")
		}

		spliter := strings.Split(service.Image, ":")
		service.Image = fmt.Sprintf("%s:%s-%s", spliter[0], currCtx.GetChannel(), "latest")
		if serviceName == "meshery" {
			service.Environment = upsertServiceEnvVar(service.Environment, pkgconstants.CallbackURLENV, callbackURL)

			providerEnvVar := currCtx.GetProvider()
			if providerFlag != "" {
				providerEnvVar = providerFlag
			}
			service.Environment = upsertServiceEnvVar(service.Environment, pkgconstants.ProviderENV, providerEnvVar)
			service.Image = fmt.Sprintf("%s:%s-%s", spliter[0], currCtx.GetChannel(), mesheryImageVersion)

			for key, value := range currCtx.GetEnvs() {
				service.Environment = append(service.Environment, fmt.Sprintf("%s=%v", strings.ToUpper(key), value))
			}
		}

		utils.Services[serviceName] = service
		allowedServices[serviceName] = utils.Services[serviceName]
	}

	return allowedServices, nil
}

func upsertServiceEnvVar(environment []string, key, value string) []string {
	idx, found := utils.FindInSlice(key, environment)
	if !found {
		return append(environment, fmt.Sprintf("%s=%s", key, value))
	}
	if value != "" {
		environment[idx] = fmt.Sprintf("%s=%s", key, value)
	}
	return environment
}

func resolveDockerEndpoint(mctlCfg *config.MesheryCtlConfig, currCtx *config.Context, userPort []string) (meshkitutils.HostPort, error) {
	var endpoint meshkitutils.HostPort

	userResponse := false
	if utils.SilentFlag || strings.HasSuffix(userPort[1], "localhost") {
		userResponse = true
	} else {
		var err error
		userResponse, err = utils.AskForConfirmation("The endpoint address will be changed to localhost. Are you sure you want to continue?")
		if err != nil {
			return endpoint, err
		}
	}

	// endpoint is dialed by TcpCheck as "<Address>:<Port>", so Address holds
	// the host only. The endpoint saved in the context keeps its scheme.
	if userResponse {
		endpoint.Address = "localhost"
		currCtx.SetEndpoint(utils.EndpointProtocol + "://localhost:" + userPort[len(userPort)-1])
		if err := config.UpdateContextInConfig(currCtx, mctlCfg.GetCurrentContextName()); err != nil {
			return endpoint, err
		}
	} else {
		host, err := endpointHost(currCtx.GetEndpoint())
		if err != nil {
			return endpoint, err
		}
		endpoint.Address = host
	}

	tempPort, err := strconv.Atoi(userPort[len(userPort)-1])
	if err != nil {
		return endpoint, err
	}
	endpoint.Port = int32(tempPort)

	return endpoint, nil
}

// endpointHost returns the host of a Meshery endpoint. Contexts normally store
// a URL with a scheme, such as "http://meshery.example.com:9081", but an
// endpoint saved as "meshery.example.com:9081" is accepted too.
func endpointHost(endpoint string) (string, error) {
	raw := endpoint
	if !strings.Contains(raw, "://") {
		// Without "//", url.Parse reads the host as the scheme.
		raw = "//" + raw
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Hostname() == "" {
		return "", utils.ErrInvalidArgument(fmt.Errorf("invalid Meshery endpoint %q in the current context", endpoint))
	}
	return parsed.Hostname(), nil
}

func startDockerCompose(composeClient *utils.ComposeClient) error {
	spinner := utils.CreateDefaultSpinner("Starting Meshery...", "\nMeshery containers started.")
	spinner.Start()

	if err := composeClient.Up(context.Background(), utils.DockerComposeFile); err != nil {
		spinner.Stop()
		return errors.Wrap(err, utils.SystemError("failed to run Meshery Server"))
	}

	spinner.Stop()
	return nil
}

func waitForMesheryContainer(composeClient *utils.ComposeClient) error {
	spinner := utils.CreateDefaultSpinner("Waiting for Meshery containers to be ready...", "\nMeshery containers are ready.")
	spinner.Start()

	mesheryRunning := false
	const maxRetries = 60
	for i := 0; i < maxRetries; i++ {
		time.Sleep(5 * time.Second)

		containers, err := composeClient.Ps(context.Background(), utils.DockerComposeFile)
		if err != nil {
			spinner.Stop()
			return errors.Wrap(err, utils.SystemError("failed to fetch the list of containers"))
		}

		for _, container := range containers {
			if container.Service == "meshery" && container.State == "running" {
				mesheryRunning = true
				break
			}
		}

		if mesheryRunning {
			spinner.Stop()
			return nil
		}

		if i > 0 && i%6 == 0 {
			spinner.Stop()
			utils.Log.Infof("Still waiting for Meshery to start... (%d seconds elapsed)", i*5)
			spinner = utils.CreateDefaultSpinner("Waiting for Meshery containers to be ready...", "\nMeshery containers are ready.")
			spinner.Start()
		}
	}

	spinner.Stop()
	utils.Log.Info("Timeout waiting for Meshery container to start. Checking container status...")
	containers, err := composeClient.Ps(context.Background(), utils.DockerComposeFile)
	if err != nil {
		return ErrFetchContainers(err)
	}

	utils.Log.Info("Container status:")
	for _, container := range containers {
		utils.Log.Infof("  %s: %s", container.Service, container.State)
	}

	utils.Log.Info("\nShowing Meshery logs:")
	if err := composeClient.Logs(context.Background(), utils.DockerComposeFile, false, os.Stdout); err != nil {
		return errors.Wrap(err, utils.SystemError("failed to get logs"))
	}

	return errors.New("timeout: Meshery container did not start within the expected time. Please check the logs above for more details")
}

func waitForMesheryEndpoint(endpoint meshkitutils.HostPort) {
	spinner := utils.CreateDefaultSpinner("Verifying Meshery endpoint accessibility...", "\nMeshery endpoint is accessible.")
	spinner.Start()
	defer spinner.Stop()

	const maxEndpointRetries = 30
	for i := 0; i < maxEndpointRetries; i++ {
		time.Sleep(2 * time.Second)
		if meshkitutils.TcpCheck(&endpoint, nil) {
			utils.Log.Info("Meshery is now running!")
			return
		}
	}

	utils.Log.Warn(ErrMesheryEndpointNotAccessible())
	utils.Log.Info("You can check the status later with: mesheryctl system status")
}

func startKubernetesDeployment(currCtx *config.Context, mesheryImageVersion, callbackURL, providerURL string) error {
	kubeClient, err := meshkitkube.New([]byte(""))
	if err != nil {
		return err
	}

	spinner := utils.CreateDefaultSpinner("Deploying Meshery on Kubernetes", "\nMeshery deployed on Kubernetes.")
	spinner.Start()
	defer spinner.Stop()

	if err := utils.CreateManifestsFolder(); err != nil {
		return utils.ErrCreateManifestsFolder(err)
	}

	if err = applyHelmCharts(kubeClient, currCtx, mesheryImageVersion, false, meshkitkube.INSTALL, callbackURL, providerURL); err != nil {
		return err
	}

	time.Sleep(20 * time.Second)
	ready, err := mesheryReadinessHealthCheck()
	if err != nil {
		return err
	}

	if !ready {
		utils.Log.Info("\nTimeout. Meshery pod(s) is not running, yet.\nCheck status of Meshery pod(s) by executing “mesheryctl system status`. Expose Meshery UI with `mesheryctl system dashboard` as needed.")
		return nil
	}
	utils.Log.Info("Meshery is starting...")

	return nil
}

func init() {
	startCmd.PersistentFlags().StringVarP(&utils.PlatformFlag, "platform", "p", "", "platform to deploy Meshery to.")
	startCmd.Flags().BoolVarP(&skipUpdateFlag, "skip-update", "", false, "(optional) skip checking for new Meshery's container images.")
	startCmd.Flags().BoolVarP(&utils.ResetFlag, "reset", "", false, "(optional) reset Meshery's configuration file to default settings.")
	startCmd.Flags().BoolVarP(&skipBrowserFlag, "skip-browser", "", false, "(optional) skip opening of MesheryUI in browser.")
	startCmd.PersistentFlags().StringVar(&providerFlag, "provider", "", "(optional) Defaults to the provider specified in the current context")
}

// installedHelmChartVersion looks up the chart version of an installed Helm
// release. It is a variable so tests can exercise downgrade handling without a
// cluster.
var installedHelmChartVersion = func(client *meshkitkube.Client, namespace, releaseName string) (string, error) {
	if client == nil || client.KubeClient == nil {
		return "", nil
	}
	return helmReleaseChartVersion(client.KubeClient, namespace, releaseName)
}

// helmReleaseChartVersion returns the chart version of the active revision of
// releaseName in namespace when the latest revision is deployed or failed
// (preferring the latest deployed revision when the latest revision failed),
// or "" if absent.
func helmReleaseChartVersion(client kubernetes.Interface, namespace, releaseName string) (string, error) {
	if client == nil {
		return "", nil
	}
	store := helmstorage.Init(helmdriver.NewSecrets(client.CoreV1().Secrets(namespace)))
	rel, err := store.Last(releaseName)
	if errors.Is(err, helmdriver.ErrReleaseNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if rel == nil || rel.Info == nil {
		return "", nil
	}
	switch rel.Info.Status {
	case helmrelease.StatusDeployed:
		return releaseChartVersion(rel), nil
	case helmrelease.StatusFailed:
		deployed, err := store.Deployed(releaseName)
		if err == nil {
			return releaseChartVersion(deployed), nil
		}
		if errors.Is(err, helmdriver.ErrNoDeployedReleases) {
			return releaseChartVersion(rel), nil
		}
		return "", err
	default:
		return "", nil
	}
}

func releaseChartVersion(rel *helmrelease.Release) string {
	if rel == nil || rel.Chart == nil || rel.Chart.Metadata == nil {
		return ""
	}
	return strings.TrimSpace(rel.Chart.Metadata.Version)
}

// shouldSkipOperatorDowngrade reports whether both versions are valid semver
// and requestedVersion is strictly older than installedVersion.
func shouldSkipOperatorDowngrade(installedVersion, requestedVersion string) bool {
	inst, err := semver.NewVersion(strings.TrimSpace(installedVersion))
	if err != nil {
		return false
	}
	req, err := semver.NewVersion(strings.TrimSpace(requestedVersion))
	if err != nil {
		return false
	}
	return req.LessThan(inst)
}

// Apply Meshery helm charts
func applyHelmCharts(kubeClient *meshkitkube.Client, currCtx *config.Context, mesheryImageVersion string, dryRun bool, act meshkitkube.HelmChartAction, callbackURL, providerURL string) error {
	// Validate component references before starting
	if act != meshkitkube.UNINSTALL {
		if err := validateComponents(currCtx.GetComponents()); err != nil {
			return err
		}
	}

	// get value overrides to install the helm chart
	overrideValues := utils.SetOverrideValues(currCtx, mesheryImageVersion, callbackURL, providerURL)

	// install the helm charts with specified override values
	var chartVersion string
	if mesheryImageVersion != "latest" {
		chartVersion = mesheryImageVersion
	}
	action := "install"
	switch act {
	case meshkitkube.UPGRADE:
		action = "upgrade"
	case meshkitkube.UNINSTALL:
		action = "uninstall"
	}
	upgradeIfInstalled := act == meshkitkube.INSTALL
	errServer := applyHelmChart(kubeClient, meshkitkube.ApplyHelmChartConfig{
		Namespace:       utils.MesheryNamespace,
		ReleaseName:     mesheryReleaseName,
		CreateNamespace: true,
		ChartLocation: meshkitkube.HelmChartLocation{
			Repository: utils.HelmChartURL,
			Chart:      utils.HelmChartName,
			Version:    chartVersion,
		},
		OverrideValues:     overrideValues,
		Action:             act,
		UpgradeIfInstalled: upgradeIfInstalled,
		// the helm chart will be downloaded to ~/.meshery/manifests if it doesn't exist
		DownloadLocation: path.Join(utils.MesheryFolder, utils.ManifestsFolder),
		DryRun:           dryRun,
	})
	var errOperator error
	operatorSkipped := false
	if act == meshkitkube.INSTALL && chartVersion != "" {
		installedVer, err := installedHelmChartVersion(kubeClient, utils.MesheryNamespace, mesheryOperatorReleaseName)
		if err != nil {
			errOperator = fmt.Errorf("cannot check installed %s chart version: %w", mesheryOperatorReleaseName, err)
		} else if shouldSkipOperatorDowngrade(installedVer, chartVersion) {
			utils.Log.Warnf("Skipping %s chart version %s because a newer release (%s) is already installed; system start left %s untouched.",
				mesheryOperatorReleaseName, chartVersion, installedVer, mesheryOperatorReleaseName)
			operatorSkipped = true
		}
	}
	if errOperator == nil && !operatorSkipped {
		errOperator = applyHelmChart(kubeClient, meshkitkube.ApplyHelmChartConfig{
			Namespace:       utils.MesheryNamespace,
			ReleaseName:     mesheryOperatorReleaseName,
			CreateNamespace: true,
			ChartLocation: meshkitkube.HelmChartLocation{
				Repository: utils.HelmChartURL,
				Chart:      utils.HelmChartOperatorName,
				Version:    chartVersion,
			},
			Action:             act,
			UpgradeIfInstalled: upgradeIfInstalled,
			// the helm chart will be downloaded to ~/.meshery/manifests if it doesn't exist
			DownloadLocation: path.Join(utils.MesheryFolder, utils.ManifestsFolder),
			DryRun:           dryRun,
		})
	}
	if errServer != nil && errOperator != nil {
		return fmt.Errorf("could not %s Meshery Server: %s\ncould not %s meshery-operator: %s", action, errServer.Error(), action, errOperator.Error())
	}
	if errServer != nil && operatorSkipped {
		return fmt.Errorf("could not %s Meshery Server: %s (skipped %s)", action, errServer.Error(), mesheryOperatorReleaseName)
	}
	if errServer != nil {
		return fmt.Errorf("%s success for Meshery Operator, but failed for Meshery Server: %s", action, errServer.Error())
	}
	if errOperator != nil {
		return fmt.Errorf("%s success for Meshery Server, but failed for Meshery Operator: %s", action, errOperator.Error())
	}
	return nil
}
