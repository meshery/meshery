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
	"io"
	"net/url"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Masterminds/semver/v3"
	"github.com/docker/compose/v2/pkg/api"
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
	Platform    string `json:"platform" validate:"omitempty,oneof=docker kubernetes"`
	Provider    string `json:"provider" validate:"omitempty"`
}

var systemStart cmdSystemStart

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
			Platform:   systemStart.Platform,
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
		// --reset replaces the saved context with defaults, so an invalid saved
		// version must not block the reset in PreRunE.
		if !systemStart.Reset {
			err = ctx.ValidateVersion()
			if err != nil {
				return ErrValidateVersion(err)
			}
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

	if systemStart.SkipBrowser {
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
	if systemStart.Reset {
		if err := resetMesheryConfig(systemStart.Platform); err != nil {
			return nil, nil, "", "", "", ErrResetMeshconfig(err)
		}
		// Reset writes config through viper.Set overrides, which survive
		// ReadInConfig. Reset viper before re-reading so a context changed in
		// another terminal during the manifest fetch is kept.
		configPath := viper.ConfigFileUsed()
		viper.Reset()
		viper.SetConfigFile(configPath)
		viper.AutomaticEnv()
		if err := viper.ReadInConfig(); err != nil {
			return nil, nil, "", "", "", errors.Wrap(err, "error reloading config after reset")
		}
	}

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

	if systemStart.Platform != "" {
		switch systemStart.Platform {
		case platformDocker, platformKubernetes:
			currCtx.SetPlatform(systemStart.Platform)
		default:
			return nil, nil, "", "", "", ErrUnsupportedPlatform(systemStart.Platform, utils.CfgFile)
		}
	}

	if systemStart.Provider != "" {
		currCtx.SetProvider(systemStart.Provider)
	}

	if err := config.UpdateContextInConfig(currCtx, mctlCfg.GetCurrentContextName()); err != nil {
		return nil, nil, "", "", "", err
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
	host, port, err := writeDockerComposeFile(currCtx, mesheryImageVersion, callbackURL)
	if err != nil {
		return err
	}

	if systemStart.SkipUpdate {
		utils.Log.Info("Skipping Meshery update...")
	} else if err := utils.UpdateMesheryContainers(); err != nil {
		return ErrUpdateContainers(err)
	}

	endpoint, err := resolveDockerEndpoint(mctlCfg, currCtx, host, port)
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

// writeDockerComposeFile downloads the compose file for the context's version
// and writes the services of the context into it. To keep an existing file, see
// updateDockerComposeImages.
func writeDockerComposeFile(currCtx *config.Context, mesheryImageVersion, callbackURL string) (string, string, error) {
	if err := utils.DownloadDockerComposeFile(currCtx, true); err != nil {
		return "", "", utils.ErrDownloadFile(err, utils.DockerComposeFile)
	}

	utils.ViperCompose.SetConfigFile(utils.DockerComposeFile)
	if err := utils.ViperCompose.ReadInConfig(); err != nil {
		return "", "", err
	}

	compose := &utils.DockerCompose{}
	if err := utils.ViperCompose.Unmarshal(&compose); err != nil {
		return "", "", ErrUnmarshalDockerCompose(err, utils.DockerComposeFile)
	}

	return configureDockerServices(currCtx, mesheryImageVersion, callbackURL)
}

func configureDockerServices(currCtx *config.Context, mesheryImageVersion, callbackURL string) (string, string, error) {
	host, port, err := endpointHostPort(currCtx.GetEndpoint())
	if err != nil {
		return "", "", err
	}
	containerPort := strings.Split(utils.Services["meshery"].Ports[0], ":")
	userPortMapping := port + ":" + containerPort[len(containerPort)-1]
	utils.Services["meshery"].Ports[0] = userPortMapping

	allowedServices, err := buildAllowedDockerServices(currCtx, mesheryImageVersion, callbackURL)
	if err != nil {
		return "", "", err
	}

	// The compose file declares meshery-config without options. Viper drops such
	// empty keys when it writes the file, and compose then rejects the mount as
	// an undefined volume, so set the (default) driver explicitly. A volume that
	// already has a driver or is external keeps its own settings.
	if utils.ViperCompose.GetString("volumes.meshery-config.driver") == "" && !utils.ViperCompose.GetBool("volumes.meshery-config.external") {
		utils.ViperCompose.Set("volumes.meshery-config.driver", "local")
	}

	for name, service := range allowedServices {
		service.Volumes = utils.HostVolumes(service.Volumes)
		utils.ViperCompose.Set(fmt.Sprintf("services.%s", name), service)
		if err := utils.ViperCompose.WriteConfig(); err != nil {
			return "", "", ErrWriteConfig(err)
		}
	}

	return host, port, nil
}

func buildAllowedDockerServices(currCtx *config.Context, mesheryImageVersion, callbackURL string) (map[string]utils.Service, error) {
	requiredServices := []string{"meshery", "watchtower"}
	allowedServices := map[string]utils.Service{}

	if err := validateComponents(currCtx.GetComponents()); err != nil {
		return nil, err
	}

	var adapterURLs []string
	seenAdapter := map[string]bool{}
	for _, component := range currCtx.GetComponents() {
		if component == "watchtower" {
			continue
		}
		service := utils.Services[component]

		repo := imageRepository(service.Image)
		service.Image = fmt.Sprintf("%s:%s-%s", repo, currCtx.GetChannel(), "latest")
		utils.Services[component] = service
		allowedServices[component] = utils.Services[component]

		// Point the server only at the adapters that are actually started. The
		// built-in service no longer hardcodes ADAPTER_URLS, matching the
		// published compose when no adapter components are selected. meshery and
		// watchtower are not adapters, so skip the required services, skip a
		// repeated component, and skip anything without a port to advertise.
		if slices.Contains(requiredServices, component) || seenAdapter[component] || len(service.Ports) == 0 {
			continue
		}
		seenAdapter[component] = true
		ports := strings.Split(service.Ports[0], ":")
		adapterURLs = append(adapterURLs, component+":"+ports[len(ports)-1])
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

		repo := imageRepository(service.Image)
		service.Image = fmt.Sprintf("%s:%s-%s", repo, currCtx.GetChannel(), "latest")
		if serviceName == "meshery" {
			service.Environment = upsertServiceEnvVar(service.Environment, pkgconstants.CallbackURLENV, callbackURL)

			providerEnvVar := currCtx.GetProvider()
			if systemStart.Provider != "" {
				providerEnvVar = systemStart.Provider
			}
			service.Environment = upsertServiceEnvVar(service.Environment, pkgconstants.ProviderENV, providerEnvVar)
			service.Image = fmt.Sprintf("%s:%s-%s", repo, currCtx.GetChannel(), mesheryImageVersion)

			for key, value := range currCtx.GetEnvs() {
				service.Environment = setServiceEnvVar(service.Environment, strings.ToUpper(key), fmt.Sprintf("%v", value))
			}

			// ADAPTER_URLS must reflect the adapters actually started, so derive
			// it from the selected adapter components rather than inheriting a
			// stale value. The service is cached in utils.Services across calls
			// and a context env may also set the key, so drop every existing
			// entry first and set exactly one when adapters are selected.
			service.Environment = removeServiceEnvVar(service.Environment, "ADAPTER_URLS")
			if len(adapterURLs) > 0 {
				service.Environment = setServiceEnvVar(service.Environment, "ADAPTER_URLS", strings.Join(adapterURLs, " "))
			}
		}

		utils.Services[serviceName] = service
		allowedServices[serviceName] = utils.Services[serviceName]
	}

	return allowedServices, nil
}

// imageRepository returns the image reference without any digest or tag,
// preserving colons that belong to a registry port.
func imageRepository(image string) string {
	// Strip digest first so a ':' inside "@sha256:..." is not treated as a tag separator.
	if idx := strings.Index(image, "@"); idx != -1 {
		image = image[:idx]
	}
	if lastColon := strings.LastIndex(image, ":"); lastColon > strings.LastIndex(image, "/") {
		return image[:lastColon]
	}
	return image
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

// removeServiceEnvVar returns environment without any "key=..." entry. Unlike
// FindInSlice (which matches a whole element), it compares the key before the
// "=", so it removes every entry that sets key.
func removeServiceEnvVar(environment []string, key string) []string {
	out := environment[:0:0]
	for _, kv := range environment {
		if k, _, _ := strings.Cut(kv, "="); k == key {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// setServiceEnvVar sets key to value, leaving exactly one entry for key by
// first removing any existing ones.
func setServiceEnvVar(environment []string, key, value string) []string {
	return append(removeServiceEnvVar(environment, key), fmt.Sprintf("%s=%s", key, value))
}

func resolveDockerEndpoint(mctlCfg *config.MesheryCtlConfig, currCtx *config.Context, host, port string) (meshkitutils.HostPort, error) {
	var endpoint meshkitutils.HostPort

	// A localhost endpoint that already has a scheme is rewritten without asking.
	// A scheme-less one is saved back with http:// added, so it still asks first,
	// as it did before the host and port were read from the parsed URL.
	hasScheme := strings.Contains(currCtx.GetEndpoint(), "://")

	// localhost, its .localhost subdomains and loopback IPs (127.0.0.0/8, ::1)
	// are local; a hostname that merely ends in "localhost" (notlocalhost) is not.
	isLocal := isLoopbackHost(host) || strings.HasSuffix(host, ".localhost")

	userResponse := false
	if utils.SilentFlag || (hasScheme && isLocal) {
		userResponse = true
	} else {
		var err error
		userResponse, err = utils.AskForConfirmation("The endpoint address will be changed to localhost. Are you sure you want to continue?")
		if err != nil {
			return endpoint, err
		}
	}

	// MeshKit adds IPv6 brackets when dialing. Keep the raw host here.
	if userResponse {
		endpoint.Address = "localhost"
		currCtx.SetEndpoint(utils.EndpointProtocol + "://localhost:" + port)
		if err := config.UpdateContextInConfig(currCtx, mctlCfg.GetCurrentContextName()); err != nil {
			return endpoint, err
		}
	} else {
		endpoint.Address = host
	}

	tempPort, err := strconv.Atoi(port)
	if err != nil {
		return endpoint, err
	}
	endpoint.Port = int32(tempPort)

	return endpoint, nil
}

// endpointHostPort returns the host and port of a Meshery endpoint. Contexts
// normally store a scheme (http://localhost:9081) but may omit it
// (meshery.example.com:9081). A missing port falls back to the scheme default,
// 443 for https and 80 otherwise, so an endpoint such as http://localhost does
// not yield a bogus port from a text split on ":".
func endpointHostPort(endpoint string) (string, string, error) {
	raw := endpoint
	if !strings.Contains(raw, "://") {
		// Without "//", url.Parse reads the host as the scheme.
		raw = "//" + raw
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Hostname() == "" {
		return "", "", utils.ErrInvalidArgument(fmt.Errorf("invalid Meshery endpoint %q in the current context", endpoint))
	}
	port := parsed.Port()
	if port == "" {
		port = "80"
		if parsed.Scheme == "https" {
			port = "443"
		}
	}
	// A port outside 1-65535 would otherwise reach the compose port mapping and
	// fail later with an error that does not name the endpoint.
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return "", "", utils.ErrInvalidArgument(fmt.Errorf("invalid Meshery endpoint %q in the current context: port %q is not between 1 and 65535", endpoint, port))
	}
	return parsed.Hostname(), port, nil
}

// sleepFn pauses between retries. Tests replace it to avoid real waits.
var sleepFn = time.Sleep

// dockerComposeClient is the subset of utils.ComposeClient used to start and
// wait for Meshery containers. Tests replace it with a fake.
type dockerComposeClient interface {
	Up(ctx context.Context, composefile string) error
	Ps(ctx context.Context, composefile string) ([]api.ContainerSummary, error)
	Logs(ctx context.Context, composefile string, opts utils.LogsOptions, out io.Writer, services ...string) error
}

func startDockerCompose(client dockerComposeClient) error {
	spinner := newSystemSpinner("Starting Meshery...", "\nMeshery containers started.")
	spinner.Start()

	if err := client.Up(context.Background(), utils.DockerComposeFile); err != nil {
		stopSpinnerWithResult(spinner, false)
		return errors.Wrap(err, utils.SystemError("failed to run Meshery Server"))
	}

	stopSpinnerWithResult(spinner, true)
	return nil
}

func waitForMesheryContainer(client dockerComposeClient) error {
	spinner := newSystemSpinner("Waiting for Meshery containers to be ready...", "\nMeshery containers are ready.")
	spinner.Start()

	mesheryRunning := false
	const maxRetries = 60
	for i := 0; i < maxRetries; i++ {
		sleepFn(5 * time.Second)

		containers, err := client.Ps(context.Background(), utils.DockerComposeFile)
		if err != nil {
			stopSpinnerWithResult(spinner, false)
			return errors.Wrap(err, utils.SystemError("failed to fetch the list of containers"))
		}

		for _, container := range containers {
			if container.Service == "meshery" && container.State == "running" {
				mesheryRunning = true
				break
			}
		}

		if mesheryRunning {
			stopSpinnerWithResult(spinner, true)
			return nil
		}

		if i > 0 && i%6 == 0 {
			stopSpinnerWithResult(spinner, false)
			utils.Log.Infof("Still waiting for Meshery to start... (%d seconds elapsed)", i*5)
			spinner = newSystemSpinner("Waiting for Meshery containers to be ready...", "\nMeshery containers are ready.")
			spinner.Start()
		}
	}

	stopSpinnerWithResult(spinner, false)
	utils.Log.Info("Timeout waiting for Meshery container to start. Checking container status...")
	containers, err := client.Ps(context.Background(), utils.DockerComposeFile)
	if err != nil {
		return ErrFetchContainers(err)
	}

	utils.Log.Info("Container status:")
	for _, container := range containers {
		utils.Log.Infof("  %s: %s", container.Service, container.State)
	}

	utils.Log.Info("\nShowing Meshery logs:")
	if err := client.Logs(context.Background(), utils.DockerComposeFile, utils.LogsOptions{}, os.Stdout); err != nil {
		return errors.Wrap(err, utils.SystemError("failed to get logs"))
	}

	return errors.New("timeout: Meshery container did not start within the expected time. Please check the logs above for more details")
}

// tcpCheckEndpoint probes whether the Meshery endpoint accepts connections.
// Tests replace it to control the probe.
var tcpCheckEndpoint = meshkitutils.TcpCheck

func waitForMesheryEndpoint(endpoint meshkitutils.HostPort) {
	spinner := newSystemSpinner("Verifying Meshery endpoint accessibility...", "\nMeshery endpoint is accessible.")
	spinner.Start()
	accessible := false
	defer func() { stopSpinnerWithResult(spinner, accessible) }()

	const maxEndpointRetries = 30
	for i := 0; i < maxEndpointRetries; i++ {
		sleepFn(2 * time.Second)
		if tcpCheckEndpoint(&endpoint, nil) {
			accessible = true
			utils.Log.Info("Meshery is now running!")
			return
		}
	}

	utils.Log.Warn(ErrMesheryEndpointNotAccessible())
	utils.Log.Info("You can check the status later with: mesheryctl system status")
}

// newKubeClient creates the Kubernetes client used to deploy Meshery. Tests
// replace it to avoid requiring a cluster.
var newKubeClient = meshkitkube.New

// mesheryReadinessHealthCheckFn waits for the Meshery pod to be running. Tests
// replace it to control the readiness result.
var mesheryReadinessHealthCheckFn = mesheryReadinessHealthCheck

func startKubernetesDeployment(currCtx *config.Context, mesheryImageVersion, callbackURL, providerURL string) error {
	kubeClient, err := newKubeClient([]byte(""))
	if err != nil {
		return err
	}

	spinner := newSystemSpinner("Deploying Meshery on Kubernetes", "\nMeshery deployed on Kubernetes.")
	spinner.Start()
	deployed := false
	defer func() { stopSpinnerWithResult(spinner, deployed) }()

	if err := utils.CreateManifestsFolder(); err != nil {
		return utils.ErrCreateManifestsFolder(err)
	}

	if err = applyHelmChartsFn(kubeClient, currCtx, mesheryImageVersion, false, meshkitkube.INSTALL, callbackURL, providerURL); err != nil {
		return err
	}

	sleepFn(20 * time.Second)
	ready, err := mesheryReadinessHealthCheckFn()
	if err != nil {
		return err
	}

	if !ready {
		utils.Log.Info("\nTimeout. Meshery pod(s) is not running, yet.\nCheck status of Meshery pod(s) by executing “mesheryctl system status`. Expose Meshery UI with `mesheryctl system dashboard` as needed.")
		return nil
	}
	deployed = true
	utils.Log.Info("Meshery is starting...")

	return nil
}

func init() {
	startCmd.PersistentFlags().StringVarP(&systemStart.Platform, "platform", "p", "", "platform to deploy Meshery to (docker or kubernetes).")
	startCmd.Flags().BoolVarP(&systemStart.SkipUpdate, "skip-update", "", false, "(optional) skip checking for new Meshery's container images.")
	startCmd.Flags().BoolVarP(&systemStart.Reset, "reset", "", false, "(optional) reset Meshery's configuration file to default settings.")
	startCmd.Flags().BoolVarP(&systemStart.SkipBrowser, "skip-browser", "", false, "(optional) skip opening of MesheryUI in browser.")
	startCmd.PersistentFlags().StringVar(&systemStart.Provider, "provider", "", "(optional) Defaults to the provider specified in the current context")
}

// installedHelmRelease looks up the active Helm release (deployed or failed,
// preferring deployed when the latest revision failed). It is a variable so
// tests can exercise value merging and downgrade handling without a cluster.
var installedHelmRelease = func(client *meshkitkube.Client, namespace, releaseName string) (*helmrelease.Release, error) {
	if client == nil || client.KubeClient == nil {
		return nil, nil
	}
	return helmActiveRelease(client.KubeClient, namespace, releaseName)
}

// helmActiveRelease returns the active revision of releaseName in namespace
// when the latest revision is deployed or failed (preferring the latest
// deployed revision when the latest revision failed), or nil if absent.
func helmActiveRelease(client kubernetes.Interface, namespace, releaseName string) (*helmrelease.Release, error) {
	if client == nil {
		return nil, nil
	}
	store := helmstorage.Init(helmdriver.NewSecrets(client.CoreV1().Secrets(namespace)))
	rel, err := store.Last(releaseName)
	if errors.Is(err, helmdriver.ErrReleaseNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if rel == nil || rel.Info == nil {
		return nil, nil
	}
	switch rel.Info.Status {
	case helmrelease.StatusDeployed:
		return rel, nil
	case helmrelease.StatusFailed:
		deployed, err := store.Deployed(releaseName)
		if err == nil {
			return deployed, nil
		}
		if errors.Is(err, helmdriver.ErrNoDeployedReleases) {
			return rel, nil
		}
		return nil, err
	default:
		return nil, nil
	}
}

func releaseChartVersion(rel *helmrelease.Release) string {
	if rel == nil || rel.Chart == nil || rel.Chart.Metadata == nil {
		return ""
	}
	return strings.TrimSpace(rel.Chart.Metadata.Version)
}

// isSemverDowngrade reports whether both versions are valid semver and
// requestedVersion is strictly older than installedVersion.
func isSemverDowngrade(installedVersion, requestedVersion string) bool {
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

// mergeHelmValues returns a new map containing base recursively overlaid with
// override so context-derived settings win while existing release values not
// managed by the context (such as persistence.enabled) are preserved.
func mergeHelmValues(base, override map[string]interface{}) map[string]interface{} {
	out := make(map[string]interface{}, len(base)+len(override))
	for k, v := range base {
		out[k] = cloneHelmValue(v)
	}
	for k, ov := range override {
		if ovMap, ok := ov.(map[string]interface{}); ok {
			if baseMap, ok := out[k].(map[string]interface{}); ok {
				out[k] = mergeHelmValues(baseMap, ovMap)
				continue
			}
		}
		out[k] = cloneHelmValue(ov)
	}
	return out
}

func cloneHelmValue(v interface{}) interface{} {
	switch typed := v.(type) {
	case map[string]interface{}:
		cp := make(map[string]interface{}, len(typed))
		for k, item := range typed {
			cp[k] = cloneHelmValue(item)
		}
		return cp
	case []interface{}:
		cp := make([]interface{}, len(typed))
		for i, item := range typed {
			cp[i] = cloneHelmValue(item)
		}
		return cp
	default:
		return v
	}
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

	var serverRelease, operatorRelease *helmrelease.Release
	if act == meshkitkube.INSTALL {
		var err error
		serverRelease, err = installedHelmRelease(kubeClient, utils.MesheryNamespace, mesheryReleaseName)
		if err != nil {
			return fmt.Errorf("cannot check installed %s release: %w", mesheryReleaseName, err)
		}
		if chartVersion != "" {
			operatorRelease, err = installedHelmRelease(kubeClient, utils.MesheryNamespace, mesheryOperatorReleaseName)
			if err != nil {
				return fmt.Errorf("cannot check installed %s chart version: %w", mesheryOperatorReleaseName, err)
			}
		}
		if serverRelease != nil {
			if len(serverRelease.Config) > 0 {
				overrideValues = mergeHelmValues(serverRelease.Config, overrideValues)
			}
			if chartVersion != "" {
				if installedServerVer := releaseChartVersion(serverRelease); isSemverDowngrade(installedServerVer, chartVersion) {
					utils.Log.Warnf("Downgrading %s from chart version %s to %s to match the current context.",
						mesheryReleaseName, installedServerVer, chartVersion)
				}
			}
		}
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
		if installedVer := releaseChartVersion(operatorRelease); isSemverDowngrade(installedVer, chartVersion) {
			utils.Log.Warnf("Skipping %s chart version %s because a newer release (%s) is already installed; system start left %s untouched.",
				mesheryOperatorReleaseName, chartVersion, installedVer, mesheryOperatorReleaseName)
			operatorSkipped = true
		}
	}
	if !operatorSkipped {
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
