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
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/pkg/errors"

	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/constants"
	c "github.com/meshery/meshery/mesheryctl/pkg/constants"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/handlers"
	"github.com/meshery/meshery/server/models"
	meshkitkube "github.com/meshery/meshkit/utils/kubernetes"
	corev1 "k8s.io/api/core/v1"
	v1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"

	dockerclient "github.com/docker/docker/client"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var (
	failure int
)

type cmdSystemCheckFlags struct {
	Preflight      bool   `json:"preflight" validate:"boolean"`
	Pre            bool   `json:"pre" validate:"boolean"`
	ComponentsFlag bool   `json:"components" validate:"boolean"`
	AdaptersFlag   bool   `json:"adapters" validate:"boolean"`
	OperatorsFlag  bool   `json:"operator" validate:"boolean"`
	Adapter        string `json:"adapter" validate:"omitempty"`
}

func (f cmdSystemCheckFlags) hasTargetedChecks() bool {
	return f.OperatorsFlag || f.AdaptersFlag || f.Adapter != "" || f.ComponentsFlag
}

var systemCheckFlags cmdSystemCheckFlags

type HealthCheckOptions struct {
	// PrintLogs to keep incheck to print logs during a healthcheck
	PrintLogs bool
	// IsPreRunE to keep incheck if healthchecks are triggered as as a PreRunE
	IsPreRunE bool

	// the command under which the healthchecks are being triggered
	Subcommand string
	// Platform overrides the current context platform for preflight checks when set.
	// When empty, NewHealthChecker falls back to utils.PlatformFlag.
	Platform string
	// if RunDockerChecks is true we run docker checks
	RunDockerChecks bool
	// if RunKubernetesChecks is true we run k8s checks
	RunKubernetesChecks bool
	// if RunVersionChecks is true we run version checks
	RunVersionChecks bool
	// if RunComponentChecks is true we run component checks
	RunComponentChecks bool
	// if RunOperatorChecks is true we run operator checks
	RunOperatorChecks bool
	// if SkipKubernetesVersionChecks is true the Kubernetes/kubectl minimum
	// version checks are skipped. Teardown commands set it so an outdated
	// cluster or kubectl cannot block the removal of an existing installation.
	SkipKubernetesVersionChecks bool
	// if AggregateFailures is true (mesheryctl system doctor) a failed server
	// version check is logged and counted toward the consolidated verdict and the
	// independent CLI version check still runs. Ordinary `system check` leaves it
	// false so a server version error is returned and the command exits non-zero.
	AggregateFailures bool
}

type HealthChecker struct {
	Options *HealthCheckOptions

	// Things that being used while running these checks
	context *config.Context
	mctlCfg *config.MesheryCtlConfig
}

func NewHealthChecker(options *HealthCheckOptions) (*HealthChecker, error) {
	hc := &HealthChecker{
		Options: options,
	}
	mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
	if err != nil {
		return nil, err
	}
	err = mctlCfg.SetCurrentContext(tempContext)
	if err != nil {
		return nil, ErrSetCurrentContext(err)
	}
	currCtx, err := mctlCfg.GetCurrentContext()
	if err != nil {
		return nil, ErrGetCurrentContext(err)
	}
	platform := utils.PlatformFlag
	if options != nil && options.Platform != "" {
		platform = options.Platform
	}
	if platform != "" {
		if platform == platformDocker || platform == platformKubernetes {
			currCtx.SetPlatform(platform)
		} else {
			return nil, ErrUnsupportedPlatform(platform, utils.CfgFile)
		}
	}

	hc.context = currCtx
	hc.mctlCfg = mctlCfg

	return hc, nil
}

var linkDocCheck = map[string]string{
	"link":    "![check-usage](../../../images/check.png)",
	"caption": "Usage of mesheryctl system check",
}

var checkUsageMsg = "Usage: mesheryctl system check [flags]\nRun 'mesheryctl system check --help' to see detailed help message"

var checkCmd = &cobra.Command{
	Use:   "check",
	Short: "Pre-deployment and post-deployment healthchecks for Meshery",
	Long: `Verify environment pre/post-deployment of Meshery.
Run --preflight (or --pre) separately from --components, --operator, --adapters, and --adapter.
Find more information at: https://docs.meshery.io/reference/mesheryctl/system/check`,
	Args: func(_ *cobra.Command, args []string) error {
		if len(args) != 0 {
			return utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", checkUsageMsg))
		}
		return nil
	},
	Example: `
// Run all system checks for both pre and post-deployment scenarios
mesheryctl system check

// Run pre-deployment checks (Docker and Kubernetes)
mesheryctl system check --preflight

// Run pre-deployment checks (Docker and Kubernetes)
mesheryctl system check --pre

// Run checks for all Meshery adapters
mesheryctl system check --adapters

// Run checks on a specific Meshery adapter
mesheryctl system check --adapter meshery-istio:10000
mesheryctl system check --adapter meshery-istio

// Verify the health of Meshery Operator's deployment with MeshSync and Broker
mesheryctl system check --operator
	`,
	Annotations: linkDocCheck,
	PreRunE: func(cmd *cobra.Command, args []string) error {
		if err := mesheryctlflags.ValidateCmdFlags(cmd, &systemCheckFlags); err != nil {
			return err
		}
		if (systemCheckFlags.Pre || systemCheckFlags.Preflight) && systemCheckFlags.hasTargetedChecks() {
			return utils.ErrInvalidArgument(errors.New("run --preflight or --pre separately from --components, --operator, --adapters, and --adapter"))
		}
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		hco := &HealthCheckOptions{
			PrintLogs:  true,
			IsPreRunE:  false,
			Subcommand: cmd.Use,
		}
		hc, err := NewHealthChecker(hco)
		if err != nil {
			return ErrHealthCheckFailed(err)
		}

		runPreflightCheck := systemCheckFlags.Pre || systemCheckFlags.Preflight
		if runPreflightCheck {
			failure = 0
			err := hc.RunPreflightHealthChecks()
			if err != nil {
				return err
			}

			prefix := "✓✓"
			suffix := "met"
			output := "\n--------------\n--------------\n%s Meshery prerequisites %s"
			if failure > 0 {
				prefix = "!!"
				suffix = "not met"
			}
			utils.Log.Info(fmt.Sprintf(output, prefix, suffix))
			if failure > 0 {
				// The checks above already explain what failed.
				cmd.SilenceUsage = true
				return ErrPrerequisitesNotMet(failure)
			}
			return nil
		}

		if systemCheckFlags.ComponentsFlag {
			// --components is an explicit request to check the adapters, so it
			// keeps the strict adapter check. Only the full check treats an
			// absent or unreachable adapter as a warning.
			if err := hc.runAdapterHealthChecks(""); err != nil {
				return err
			}
		}

		if systemCheckFlags.Adapter != "" {
			if err := hc.runAdapterHealthChecks(systemCheckFlags.Adapter); err != nil {
				return err
			}
		}
		if systemCheckFlags.AdaptersFlag {
			if err := hc.runAdapterHealthChecks(""); err != nil {
				return err
			}
		}

		currContext, err := hc.mctlCfg.GetCurrentContext()
		if err != nil {
			return ErrGetCurrentContext(err)
		}
		currPlatform := currContext.GetPlatform()

		if systemCheckFlags.OperatorsFlag {
			if platformDocker == currPlatform {
				return ErrOperatorUnsupportedPlatform(currPlatform)
			}
			if err := hc.runOperatorHealthChecks(); err != nil {
				return err
			}
		}

		if systemCheckFlags.hasTargetedChecks() {
			return nil
		}

		hc.Options.RunComponentChecks = true
		// if platform is docker only then run docker checks
		hc.Options.RunDockerChecks = currPlatform == platformDocker
		hc.Options.RunVersionChecks = true
		// if platform is kubernetes only then run kubernetes checks
		hc.Options.RunKubernetesChecks = currPlatform == platformKubernetes
		// if platform is kubernetes only then run operator checks as well since operator is only supported on kubernetes
		hc.Options.RunOperatorChecks = currPlatform == platformKubernetes
		return hc.Run()
	},
}

// Run triggers all the healthchecks according to the requirements defined from struct HealthChecks
func (hc *HealthChecker) Run() error {
	// Run meshery docker checks
	if hc.Options.RunDockerChecks {
		if err := hc.runDockerHealthChecks(); err != nil {
			return err
		}
	}
	// Run meshery kubernetes checks
	if hc.Options.RunKubernetesChecks {
		if err := hc.runKubernetesHealthChecks(); err != nil {
			return err
		}
	}
	// Run meshery component version checks
	if hc.Options.RunVersionChecks {
		if err := hc.runMesheryVersionHealthChecks(); err != nil {
			return err
		}
	}
	// Run meshery component health checks
	if hc.Options.RunComponentChecks {
		if err := hc.runComponentsHealthChecks(); err != nil {
			return err
		}
	}

	if hc.Options.RunOperatorChecks {
		if err := hc.runOperatorHealthChecks(); err != nil {
			return err
		}
	}

	return nil
}

// RunPreflightHealthChecks runs preflight healthchecks to verify environment health.
func (hc *HealthChecker) RunPreflightHealthChecks() error {
	// Docker healthchecks are only invoked when it's not a PreRunExecution
	// or it's a PreRunExecution and current platform is docker
	if !hc.Options.IsPreRunE || (hc.Options.IsPreRunE && hc.context.Platform == platformDocker) {
		//Run docker healthchecks
		if err := hc.runDockerHealthChecks(); err != nil {
			return err
		}
	}
	// Kubernetes healthchecks are only
	// invoked when it's not a PreRunExecution
	// or it's a PreRunExecution and current platform is kubernetes
	if !hc.Options.IsPreRunE || (hc.Options.IsPreRunE && hc.context.Platform == platformKubernetes) {
		if err := hc.runKubernetesHealthChecks(); err != nil {
			return err
		}
	}

	return nil
}

func wrapDockerContextError(err error, hc *HealthChecker) error {
	return ErrDockerContext(errors.Wrapf(err, "Meshery is not running locally, please ensure that the appropriate Docker context is selected for Meshery endpoint: %s. To list all configured contexts use `docker context ls`", hc.context.GetEndpoint()))
}

var startDockerDaemonForHealthCheck = utils.Startdockerdaemon

func wrapDockerStartError(err error) error {
	return ErrDockerStart(errors.Wrapf(err, "failed to start Docker "))
}

// dockerPingTimeout keeps an unresponsive remote daemon from blocking the check.
var dockerPingTimeout = 5 * time.Second

// isDockerAccessError reports a permission or certificate error. The Docker client
// calls these connection failures too, the same as when Docker is stopped.
func isDockerAccessError(err error) bool {
	if errors.Is(err, fs.ErrPermission) {
		return true
	}
	var certErr *tls.CertificateVerificationError
	if errors.As(err, &certErr) {
		return true
	}
	// crypto/tls sets this when the server rejects the certificate.
	for err != nil {
		var opErr *net.OpError
		if !errors.As(err, &opErr) {
			return false
		}
		if opErr.Op == "remote error" {
			return true
		}
		err = opErr.Err
	}
	return false
}

// Run healthchecks to verify if docker is running and active
func (hc *HealthChecker) runDockerHealthChecks() error {
	if hc.Options.PrintLogs {
		utils.Log.Info("\nDocker \n--------------")
	}
	isLocalhost := isLocalhostEndpoint(hc.context.GetEndpoint())

	// Check whether docker daemon is running using Docker client API
	dockerCli, err := utils.NewDockerAPIClient()
	if err != nil {
		// Bad Docker settings, like a missing context. Starting Docker won't fix that.
		if hc.Options.IsPreRunE || !hc.Options.PrintLogs {
			return ErrDockerContext(err)
		}
		utils.Log.Warn(fmt.Errorf("!! Docker is not reachable: %w", err))
		if hc.context.Platform == platformDocker {
			failure++
		}
	} else {
		defer func() { _ = dockerCli.Close() }()

		// Try to ping the Docker daemon to verify it's actually running
		ctx, cancel := context.WithTimeout(context.Background(), dockerPingTimeout)
		defer cancel()
		_, err = dockerCli.Ping(ctx)
		if err != nil {
			dockerStarted := false
			connFailed := dockerclient.IsErrConnectionFailed(err)
			// Docker answered with an error, timed out or refused access, so starting it won't help
			startWontHelp := !connFailed || isDockerAccessError(err)
			if hc.Options.IsPreRunE && startWontHelp {
				return ErrDockerContext(err)
			}
			if !isLocalhost && (!hc.Options.PrintLogs || connFailed) {
				return wrapDockerContextError(err, hc)
			}
			if hc.Options.IsPreRunE { // if this is PreRunExec we trigger self installation
				utils.Log.Warn(fmt.Errorf("!! Docker is not running"))
				err = startDockerDaemonForHealthCheck(hc.Options.Subcommand)
				if err != nil {
					return wrapDockerStartError(err)
				}
				dockerStarted = true
			} else if hc.Options.PrintLogs { // warn incase of printing logs
				if startWontHelp {
					utils.Log.Warn(fmt.Errorf("!! Docker is not reachable: %w", err))
				} else {
					utils.Log.Warn(fmt.Errorf("!! Docker is not running"))
				}
			} else { // else we're supposed to grab errors
				return ErrDockerUnknown(err)
			}
			if hc.context.Platform == platformDocker && !dockerStarted {
				failure++
			}
		} else { // if not error we check if we are supposed to print logs
			// logging if we're supposed to
			if hc.Options.PrintLogs {
				utils.Log.Info("✓ Docker is running")
			}
		}
	}

	// Since we now use docker compose sdk, we don't need to check for docker-compose  binary
	if hc.Options.PrintLogs {
		utils.Log.Info("✓ docker-compose is available")
	}

	return nil
}

// isLocalhostEndpoint uses the parsed hostname so an empty or malformed
// endpoint cannot cause an indexing panic when Docker is unavailable.
func isLocalhostEndpoint(endpoint string) bool {
	u, err := url.Parse(endpoint)
	if err != nil {
		return false
	}
	// A loopback IP (127.0.0.0/8, ::1) is as local as localhost, so it must not
	// be treated as a remote Docker endpoint.
	return isLoopbackHost(u.Hostname())
}

// Run healthchecks to verify if kubernetes client can be initialized and can be queried
func (hc *HealthChecker) runKubernetesAPIHealthCheck() error {
	if hc.Options.PrintLogs {
		utils.Log.Info("\nKubernetes API \n--------------")
	}
	//Check whether k8s client can be initialized
	client, err := meshkitkube.New([]byte(""))
	if err != nil {
		if hc.context.Platform == platformKubernetes { // increase failure count
			failure++
		}
		if hc.Options.PrintLogs { // print logs if we're supposed to
			utils.Log.Warn(fmt.Errorf("!! cannot initialize Kubernetes client"))
			utils.Log.Warn(fmt.Errorf("!! cannot query the Kubernetes API"))
			return nil
		}
		// else we're supposed to grab the error
		errMsg := fmt.Errorf("%s. Your %s context is configured to run Meshery on Kubernetes using the %s token",
			err.Error(), hc.mctlCfg.CurrentContext, hc.context.Token)
		return ErrK8sConfig(errMsg)
	}

	if hc.Options.PrintLogs { // print logs if we're supposed to
		utils.Log.Info("✓ can initialize Kubernetes client")
	}

	//Check whether kubernetes can be queried
	podInterface := client.KubeClient.CoreV1().Pods("")
	_, err = podInterface.List(context.TODO(), v1.ListOptions{})
	if err != nil {
		if hc.context.Platform == platformKubernetes { // increase failure count
			failure++
		}
		if hc.Options.PrintLogs { // log incase we're supposed to
			utils.Log.Warn(fmt.Errorf("!! cannot query the Kubernetes API"))
			return nil
		}
		return ErrK8SQuery(err)
	}

	if hc.Options.PrintLogs { // log incase we're supposed to
		utils.Log.Info("✓ can query the Kubernetes API")
	}

	return nil
}

// Run healthchecks to verify kubectl and kubenetes version with
// minimum compatible versions
func (hc *HealthChecker) runKubernetesVersionHealthCheck() error {
	if hc.Options.PrintLogs {
		utils.Log.Info("\nKubernetes Version \n--------------")
	}
	//Check whether system has minimum supported versions of kubernetes and kubectl
	kubeVersion, err := utils.GetK8sVersionInfo()
	if err != nil {
		if hc.context.Platform == platformKubernetes { // increase failure count
			failure++
		}
		// probably kubernetes isn't running
		if hc.Options.PrintLogs { // log if we're supposed to
			utils.Log.Warn(fmt.Errorf("!! cannot check Kubernetes version"))
		} else { // else we're supposed to catch the error
			return err
		}
	} else {
		// kubernetes is running so check the version
		err = utils.CheckK8sVersion(kubeVersion)
		if err != nil {
			if hc.context.Platform == platformKubernetes { // increase failure count
				failure++
			}
			if hc.Options.PrintLogs { // log if we're supposed to
				utils.Log.Warnf("!! %s", err)
			} else { // else we gotta catch the error
				return err
			}
		} else { // if not error we check if we are supposed to print logs
			if hc.Options.PrintLogs { // log if we're supposed to
				utils.Log.Info("✓ running the minimum Kubernetes version")
			}
		}
	}

	err = utils.CheckKubectlVersion()
	if err != nil {
		if hc.context.Platform == platformKubernetes { // increase failure count
			failure++
		}
		if hc.Options.PrintLogs { // log if we're supposed to
			utils.Log.Warnf("!! %s", err)
		} else { // else we gotta catch the error
			return err
		}
	} else { // if not error we check if we are supposed to print logs
		if hc.Options.PrintLogs { // log if we're supposed to
			utils.Log.Info("✓ running the minimum kubectl version")
		}
	}

	return nil
}

// runKubernetesHealthChecks runs checks regarding k8s api and k8s plus kubectl version
func (hc *HealthChecker) runKubernetesHealthChecks() error {
	// Run k8s API healthchecks
	if err := hc.runKubernetesAPIHealthCheck(); err != nil {
		return err
	}
	// Teardown has to work against an outdated cluster or kubectl, so the
	// minimum version checks are skipped there.
	if hc.Options.SkipKubernetesVersionChecks {
		return nil
	}
	// Run k8s plus kubectl minimum version healthchecks
	err = hc.runKubernetesVersionHealthCheck()
	return err
}

// runMesheryVersionHealthChecks runs checks regarding meshery version and mesheryctl version
func (hc *HealthChecker) runMesheryVersionHealthChecks() error {
	skipServerLogs := false

	if hc.Options.PrintLogs {
		utils.Log.Info("\nMeshery Version \n--------------")
	}

	url := hc.mctlCfg.GetBaseMesheryURL()
	var serverVersion *config.Version
	req, err := http.NewRequest("GET", fmt.Sprintf("%s/api/system/version", url), nil)
	if err != nil {
		return err
	}

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	// failed to fetch response for server version
	if err != nil {
		if hc.Options.PrintLogs { // log if we're supposed to
			failure++
			utils.Log.Info("!! failed to check Meshery Server version. try starting Meshery with `mesheryctl system start`")
			skipServerLogs = true
		} else {
			return err
		}
	} else {
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			if hc.Options.PrintLogs {
				failure++
				utils.Log.Info("!! failed to check Meshery Server version. try starting Meshery with `mesheryctl system start`")
				skipServerLogs = true
			} else {
				return utils.ErrResponseStatus(resp.StatusCode)
			}
		}
	}

	if !skipServerLogs {
		serverErr := func() error {
			data, err := io.ReadAll(resp.Body)
			if err != nil {
				return errors.Errorf("\n  Invalid response: %v", err)
			}

			err = json.Unmarshal(data, &serverVersion)
			if err != nil {
				return errors.Errorf("\n  Unable to unmarshal data: %v", err)
			}
			// A body of null decodes without error but leaves serverVersion nil.
			if serverVersion == nil {
				return errors.New("\n  Invalid response: the server returned no version information")
			}

			isOutdated, _, err := handlers.CheckLatestVersionWith(serverVersion.GetBuild(), boundedReleaseLookup)
			if err != nil {
				return err
			}
			if hc.Options.PrintLogs {
				if isOutdated != nil && !*isOutdated {
					utils.Log.Infof("✓ Meshery Server is up-to-date (stable-%s)", serverVersion.GetBuild())
				} else {
					failure++
					utils.Log.Info("!! Meshery Server is not up-to-date")
				}
			} else if isOutdated != nil && *isOutdated {
				return errors.New("!! Meshery Server is not up-to-date")
			}
			return nil
		}()
		if serverErr != nil {
			if shouldSurfaceServerVersionError(hc.Options.PrintLogs, hc.Options.AggregateFailures) {
				return serverErr
			}
			// doctor: fold the failure into the consolidated verdict and keep
			// running the independent CLI version check below.
			failure++
			utils.Log.Infof("!! failed to check Meshery Server version: %s", strings.TrimSpace(serverErr.Error()))
		}
	}

	latestVersions, err := boundedReleaseLookup(c.GetMesheryGitHubOrg(), c.GetMesheryGitHubRepo())
	if err != nil {
		if hc.Options.PrintLogs { // log if we're supposed to
			failure++
			utils.Log.Info("!! failed to fetch latest release tag of mesheryctl")
			// skip further for client as we failed to check latest tag on github
			return nil
		}
		return err
	}
	if len(latestVersions) == 0 {
		return fmt.Errorf("no versions found")
	}
	latest := latestVersions[len(latestVersions)-1]
	version := constants.GetMesheryctlVersion()
	if hc.Options.PrintLogs { // log if we're supposed to
		if latest == version {
			utils.Log.Infof("✓ CLI is up-to-date (stable-%s)", version)
		} else {
			failure++
			utils.Log.Infof("!! CLI is not up-to-date (stable-%s)", version)
		}
	} else { // else we grab the error
		if latest != version {
			return ErrSystemCheckInvalidCliVersion(version)
		}
	}

	return nil
}

// shouldSurfaceServerVersionError reports whether a non-nil server version
// error must be returned (so the command exits non-zero) rather than only
// logged and counted toward a verdict. Ordinary `system check` (PrintLogs, no
// aggregation) surfaces it; `system doctor` sets AggregateFailures to fold it
// into the consolidated verdict and keep running the CLI version check.
func shouldSurfaceServerVersionError(printLogs, aggregateFailures bool) bool {
	return !printLogs || !aggregateFailures
}

// runComponentsHealthChecks runs health checks for Adapters, Operator, and all deployments in meshery ecosystem
func (hc *HealthChecker) runComponentsHealthChecks() error {
	if hc.Options.PrintLogs {
		utils.Log.Info("\nMeshery Components \n--------------")
	}
	// Adapters are optional components: Meshery is healthy without any, so
	// their status is reported without failing the full system check or
	// doctor. Explicitly requested checks (--components, --adapters, --adapter)
	// go through runAdapterHealthChecks and stay strict.
	hc.runAdapterStatusChecks()
	return nil
}

// brokerPodNames are the cleaned pod names the Meshery Broker runs under.
//
// Meshery Operator >= 1.0.0 renders the broker from the official NATS chart, so
// the workload is meshery-nats (pod meshery-nats-0); before that it was
// meshery-broker. Both are accepted because a given cluster's operator version
// is not ours to assume - matching only the old name reported a healthy broker
// as "!! Meshery Broker is not running" on every current cluster.
//
// Only the *workload* was renamed. The Broker custom resource is still named
// meshery-broker (see the CR lookup below, and system/stop.go), so those must
// not be changed to match.
var brokerPodNames = []string{"meshery-nats", "meshery-broker"}

// isBrokerPodName reports whether a cleaned pod name (see utils.GetCleanPodName)
// belongs to the Meshery Broker.
func isBrokerPodName(cleanedName string) bool {
	return slices.Contains(brokerPodNames, cleanedName)
}

// isPodHealthy reports whether a pod is Running with a true Ready condition.
// Presence of a pod is not enough: a Pending or Failed pod is not healthy.
func isPodHealthy(pod corev1.Pod) bool {
	if pod.Status.Phase != corev1.PodRunning {
		return false
	}
	for _, cond := range pod.Status.Conditions {
		if cond.Type == corev1.PodReady {
			return cond.Status == corev1.ConditionTrue
		}
	}
	return false
}

func isMesheryOperatorPod(pod *corev1.Pod, owner *v1.OwnerReference, cleanName string) bool {
	if owner == nil || owner.APIVersion != "apps/v1" || owner.Kind != "ReplicaSet" {
		return false
	}

	const operatorRepository = "meshery/meshery-operator"
	hasOperatorName := cleanName == operatorPod || pod.Labels["app.kubernetes.io/name"] == operatorPod

	return slices.ContainsFunc(pod.Spec.Containers, func(container corev1.Container) bool {
		repository, _, _ := strings.Cut(container.Image, "@")
		if tag := strings.LastIndex(repository, ":"); tag > strings.LastIndex(repository, "/") {
			repository = repository[:tag]
		}

		mirroredImage := strings.HasSuffix(repository, "/"+operatorRepository)
		if strings.TrimPrefix(repository, "docker.io/") == operatorRepository ||
			(hasOperatorName && mirroredImage) {
			return true
		}

		return slices.Equal(container.Command, []string{"/manager"}) &&
			(hasOperatorName || (container.Name == "manager" && mirroredImage))
	})
}

const (
	operatorPod = "meshery-operator"
	meshSyncPod = "meshery-meshsync"
	brokerPod   = "meshery-broker"
)

func componentPodStatus(pods []corev1.Pod) map[string]bool {
	// A missing key means no pod matched. Keep a component ready if any of its
	// replicas is ready, regardless of the order in which the pods are listed.
	podReadiness := make(map[string]bool)
	for _, pod := range pods {
		owner := v1.GetControllerOfNoCopy(&pod)
		if owner != nil && owner.Kind == "Job" {
			continue
		}

		name := utils.GetCleanPodName(pod.GetName())
		switch {
		case isMesheryOperatorPod(&pod, owner, name):
			name = operatorPod
		case slices.ContainsFunc(pod.Spec.Containers, func(container corev1.Container) bool {
			return container.Name == "meshery"
		}):
			continue
		case isBrokerPodName(name):
			name = brokerPod
		case name == meshSyncPod:
		default:
			continue
		}
		if !podReadiness[name] {
			podReadiness[name] = pod.DeletionTimestamp == nil && isPodHealthy(pod)
		}
	}
	return podReadiness
}

// runOperatorHealthChecks executes health-checks for Operators
func (hc *HealthChecker) runOperatorHealthChecks() error {
	if hc.Options.PrintLogs {
		utils.Log.Info("\nMeshery Operators \n--------------")
	}
	clientMesh, err := meshkitkube.New([]byte(""))
	if err != nil {
		return err
	}

	// List the pods in the `meshery` Namespace
	podList, err := utils.GetPodList(clientMesh, utils.MesheryNamespace)
	if err != nil {
		return err
	}

	podReadiness := componentPodStatus(podList.Items)
	if ready, found := podReadiness[operatorPod]; !ready {
		if found {
			return ErrOperatorPodsUnready()
		}
		return ErrOperatorPodsMissing()
	}
	utils.Log.Info("✓ Meshery Operator is running")

	checkDependency := func(name, component string) bool {
		ready, found := podReadiness[name]
		switch {
		case ready:
			utils.Log.Infof("✓ %s is running", component)
		case found:
			utils.Log.Infof("!! %s has no ready pods", component)
		default:
			utils.Log.Infof("!! %s is not running", component)
		}
		if !ready {
			failure++
		}
		return ready
	}
	checkDependency(meshSyncPod, "Meshsync")
	if checkDependency(brokerPod, "Meshery Broker") {
		// Check if broker CR contains Status.Endpoint object with External and Internal parts
		const (
			brokerGroup    = "meshery.io"
			brokerVersion  = "v1alpha1"
			brokerResource = "brokers"
			brokerName     = "meshery-broker"
		)
		brokerGVR := schema.GroupVersionResource{
			Group:    brokerGroup,
			Version:  brokerVersion,
			Resource: brokerResource,
		}

		brokerCR, err := clientMesh.DynamicKubeClient.Resource(brokerGVR).Namespace(utils.MesheryNamespace).Get(context.Background(), brokerName, v1.GetOptions{})
		if err != nil {
			failure++
			utils.Log.Info("!! Could not retrieve Meshery Broker CR")
		} else {
			// Check if status.endpoint exists with external and internal parts
			status, found, err := unstructured.NestedMap(brokerCR.Object, "status")
			if err != nil {
				failure++
				utils.Log.Infof("!! Error parsing Meshery Broker CR status: %v", err)
			} else if !found {
				failure++
				utils.Log.Info("!! Meshery Broker CR does not contain Status section")
			} else {
				endpoint, endpointFound, err := unstructured.NestedMap(status, "endpoint")
				if err != nil {
					failure++
					utils.Log.Infof("!! Error parsing Meshery Broker CR status.endpoint: %v", err)
				} else if !endpointFound {
					failure++
					utils.Log.Info("!! Meshery Broker CR does not contain Status.Endpoint")
				} else {
					external, externalFound, _ := unstructured.NestedString(endpoint, "external")
					internal, internalFound, _ := unstructured.NestedString(endpoint, "internal")

					if externalFound && internalFound && external != "" && internal != "" {
						utils.Log.Infof("✓ Meshery Broker CR contains Status.Endpoint (External: %s, Internal: %s)", external, internal)
					} else {
						failure++
						missingParts := []string{}
						if !externalFound || external == "" {
							missingParts = append(missingParts, "External")
						}
						if !internalFound || internal == "" {
							missingParts = append(missingParts, "Internal")
						}
						utils.Log.Infof("!! Meshery Broker CR Status.Endpoint missing: %s", strings.Join(missingParts, ", "))
					}
				}
			}
		}
	}

	return nil
}

// fetchConfiguredAdapters returns the adapters registered with the Meshery
// server for the current session.
func (hc *HealthChecker) fetchConfiguredAdapters() ([]*models.Adapter, error) {
	// Bound session discovery so a server that accepts the connection but never
	// answers /api/system/sync fails the diagnostic instead of hanging it. The
	// deadline is scoped to this request; it does not change GetSessionData for
	// other mesheryctl commands.
	sessionCtx, cancelSession := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelSession()
	prefs, err := utils.GetSessionDataWithContext(sessionCtx, hc.mctlCfg)
	if err != nil {
		return nil, err
	}
	return prefs.MeshAdapters, nil
}

// runAdapterStatusChecks reports the status of the adapters that are deployed.
// Meshery runs without adapters, so an unavailable adapter list or an
// unreachable adapter is only a warning: it is never counted as a failure of
// the surrounding system check.
func (hc *HealthChecker) runAdapterStatusChecks() {
	adapters, err := hc.fetchConfiguredAdapters()
	if err != nil {
		utils.Log.Warnf("!! unable to check adapters: %s", err)
		return
	}
	if len(adapters) == 0 {
		utils.Log.Info("- No components configured in current context")
		return
	}

	baseURL := hc.mctlCfg.GetBaseMesheryURL()
	client := &http.Client{Timeout: 10 * time.Second}
	for _, adapter := range adapters {
		name := adapter.Location
		req, err := utils.NewRequest("GET", fmt.Sprintf("%s/api/system/adapters?adapter=%s", baseURL, url.QueryEscape(name)), nil)
		if err != nil {
			utils.Log.Warnf("!! unable to check Meshery Adapter for %s ", name)
			continue
		}
		resp, err := client.Do(req)
		if err != nil {
			utils.Log.Warnf("!! failed to connect to Meshery Adapter for %s ", name)
			continue
		}

		statusCode := resp.StatusCode
		_ = resp.Body.Close()

		if statusCode != http.StatusOK {
			utils.Log.Warnf("!! Meshery Adapter for %s returned status %d", name, statusCode)
			continue
		}
		utils.Log.Infof("✓ %s adapter is running and reachable", name)
	}
}

// runAdapterHealthChecks executes health-checks for Adapters
// If no adapter is specified all the adapters are checked
func (hc *HealthChecker) runAdapterHealthChecks(adapterName string) error {
	baseURL := hc.mctlCfg.GetBaseMesheryURL()
	client := &http.Client{Timeout: 10 * time.Second}
	var adapters []*models.Adapter
	meshAdapters, err := hc.fetchConfiguredAdapters()
	if err != nil {
		return err
	}
	for _, adapter := range meshAdapters {
		if adapterName != "" {
			name := strings.Split(adapter.Location, ":")[0]
			if adapterName == name || adapterName == adapter.Location {
				adapters = append(adapters, adapter)
				break
			}
		} else {
			adapters = append(adapters, adapter)
		}
	}
	if len(adapters) == 0 {
		if adapterName != "" {
			return utils.ErrInvalidArgument(fmt.Errorf("adapter %q is not configured in the current context", adapterName))
		}
		utils.Log.Info("- No components configured in current context")
		return nil
	}
	for _, adapter := range adapters {
		name := adapter.Location
		req, err := utils.NewRequest("GET", fmt.Sprintf("%s/api/system/adapters?adapter=%s", baseURL, url.QueryEscape(name)), nil)
		if err != nil {
			return err
		}
		resp, err := client.Do(req)
		if err != nil {
			if hc.Options.PrintLogs { // incase we're printing logs
				failure++
				utils.Log.Infof("!! failed to connect to Meshery Adapter for %s ", name)
			} else { // or we're supposed to grab the errors
				return utils.ErrFailedToConnectAdapter(name, err)
			}
			continue
		}

		statusCode := resp.StatusCode
		_ = resp.Body.Close()

		if statusCode != http.StatusOK {
			if hc.Options.PrintLogs { // incase we're printing logs
				failure++
				utils.Log.Infof("!! Meshery Adapter for %s returned status %d", name, statusCode)
			} else { // or we're supposed to grab the errors
				return utils.ErrAdapterNotReachable(name)
			}
		} else { // if status == 200 we check if we are supposed to print logs
			if hc.Options.PrintLogs { // incase we're printing logs
				utils.Log.Infof("✓ %s adapter is running and reachable", name)
			}
		}
	}
	return nil
}

// mesheryReadinessHealthCheck is waiting for Meshery to start, returns (ready, error)
func mesheryReadinessHealthCheck() (bool, error) {
	kubeClient, err := meshkitkube.New([]byte(""))
	if err != nil {
		return false, err
	}
	if err := utils.WaitForPodRunning(kubeClient, "meshery", utils.MesheryNamespace, 300); err != nil {
		return false, err
	}

	return true, nil
}

func init() {
	checkCmd.Flags().BoolVarP(&systemCheckFlags.Preflight, "preflight", "", false, "Verify environment readiness to deploy Meshery")
	checkCmd.Flags().BoolVarP(&systemCheckFlags.Pre, "pre", "", false, "Verify environment readiness to deploy Meshery")
	checkCmd.Flags().BoolVarP(&systemCheckFlags.ComponentsFlag, "components", "", false, "Check status of Meshery components")
	checkCmd.Flags().BoolVarP(&systemCheckFlags.AdaptersFlag, "adapters", "", false, "Check status of meshery adapters")
	checkCmd.Flags().StringVarP(&systemCheckFlags.Adapter, "adapter", "", "", "Check status of specified meshery adapter")
	checkCmd.Flags().BoolVarP(&systemCheckFlags.OperatorsFlag, "operator", "", false, "Verify the health of Meshery Operator's deployment with MeshSync and Broker")
}
