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
	"net/url"
	"strconv"
	"strings"

	"github.com/meshery/meshkit/errors"
)

// Please reference the following before contributing an error code:
// https://docs.meshery.io/project/contributing/contributing-error
// https://github.com/meshery/meshkit/blob/master/errors/errors.go
const (
	ErrLogStreamOpenCode                  = "mesheryctl-1308"
	ErrLogStreamOpenSummaryCode           = "mesheryctl-1309"
	ErrLogStreamReadCode                  = "mesheryctl-1310"
	ErrHealthCheckFailedCode              = "mesheryctl-1060"
	ErrStopMesheryCode                    = "mesheryctl-1062"
	ErrResetMeshconfigCode                = "mesheryctl-1063"
	ErrApplyManifestCode                  = "mesheryctl-1064"
	ErrApplyOperatorManifestCode          = "mesheryctl-1065"
	ErrCreateDirCode                      = "mesheryctl-1066"
	ErrUnsupportedPlatformCode            = "mesheryctl-1067"
	ErrRetrievingCurrentContextCode       = "mesheryctl-1068"
	ErrSettingDefaultContextToConfigCode  = "mesheryctl-1069"
	ErrSettingTemporaryContextCode        = "mesheryctl-1070"
	ErrRestartMesheryCode                 = "mesheryctl-1072"
	ErrK8sQueryCode                       = "mesheryctl-1073"
	ErrK8sConfigCode                      = "mesheryctl-1074"
	ErrInitPortForwardCode                = "mesheryctl-1075"
	ErrRunPortForwardCode                 = "mesheryctl-1076"
	ErrFailedGetEphemeralPortCode         = "mesheryctl-1077"
	ErrUnmarshalDockerComposeCode         = "mesheryctl-1078"
	ErrCreatingDockerClientCode           = "mesheryctl-1079"
	ErrWriteConfigCode                    = "mesheryctl-1080"
	ErrContextContentCode                 = "mesheryctl-1081"
	ErrSwitchChannelResponseCode          = "mesheryctl-1082"
	ErrGetCurrentContextCode              = "mesheryctl-1083"
	ErrSetCurrentContextCode              = "mesheryctl-1084"
	ErrTokenContextCode                   = "mesheryctl-1085"
	ErrProviderInfoCode                   = "mesheryctl-1086"
	ErrValidProviderCode                  = "mesheryctl-1087"
	ErrUnmarshallConfigCode               = "mesheryctl-1088"
	ErrUploadFileParamsCode               = "mesheryctl-1089"
	ErrContextNotExistsCode               = "mesheryctl-1196"
	ErrSystemSetInvalidReleaseChannelCode = "mesheryctl-1205"
	ErrSystemSetInvalidEdgeReleaseCode    = "mesheryctl-1206"
	ErrSystemCheckInvalidCliVersionCode   = "mesheryctl-1207"
	ErrDockerNotRunningCode               = "mesheryctl-1208"
	ErrDockerContextCode                  = "mesheryctl-1209"
	ErrDockerStartCode                    = "mesheryctl-1210"
	ErrDockerUnknownCode                  = "mesheryctl-1211"
	ErrOperatorUnsupportedPlatformCode    = "mesheryctl-1219"
	ErrLogoutCode                         = "mesheryctl-1229"
	ErrSystemAzureAksGetCredentialsCode   = "mesheryctl-1234"
	ErrSystemAzureCliNotFoundCode         = "mesheryctl-1235"
	ErrSystemAwsCliNotFoundCode           = "mesheryctl-1236"
	ErrSystemGkeGenerateConfigCode        = "mesheryctl-1237"
	ErrSystemEksGetCredentialsCode        = "mesheryctl-1238"
	ErrSystemMinikubeKubeconfigCode       = "mesheryctl-1239"
	ErrValidateVersionCode                = "mesheryctl-1240"
	ErrUpdateContainersCode               = "mesheryctl-1241"
	ErrFetchContainersCode                = "mesheryctl-1242"
	ErrInvalidComponentCode               = "mesheryctl-1243"
	ErrMesheryEndpointNotAccessibleCode   = "mesheryctl-1244"
	ErrAssignTokenCode                    = "mesheryctl-1257"
	ErrTokenRollbackCode                  = "mesheryctl-1258"
	ErrUninstallMesheryCode               = "mesheryctl-1264"
	ErrSignupLocalProviderCode            = "mesheryctl-1268"
	ErrSignupInvalidInputCode             = "mesheryctl-1269"
	ErrSignupRequestCode                  = "mesheryctl-1270"
	ErrSignupRefusedCode                  = "mesheryctl-1271"
	ErrSignupRateLimitedCode              = "mesheryctl-1272"
	ErrSignupProofOfWorkCode              = "mesheryctl-1273"
	ErrSignupTimeoutCode                  = "mesheryctl-1274"
	ErrSignupTerminalRequiredCode         = "mesheryctl-1275"
	ErrSignupUnexpectedResponseCode       = "mesheryctl-1276"
	ErrSignupPromptCode                   = "mesheryctl-1292"
	ErrPrerequisitesNotMetCode            = "mesheryctl-1279"
	ErrOperatorPodsMissingCode            = "mesheryctl-1280"
	ErrOperatorPodsUnreadyCode            = "mesheryctl-1281"
	ErrMesheryEndpointUnreachableCode     = "mesheryctl-1291"
	ErrLoginEndpointCode                  = "mesheryctl-1303"
	ErrMesheryContainerStoppedCode        = "mesheryctl-1311"
)

var (
	cmdType               string
	errArgMsg             = "only one argument must be provided"
	contextCreateUsageMsg = `Usage: mesheryctl system context create [context-name]`
	contextDeleteUsageMsg = `Usage: mesheryctl system context delete [context name]`
	contextSwitchUsageMsg = "Usage: mesheryctl system context switch [context-name]\nRun 'mesheryctl system context switch --help' to see detailed help message"
	contextdocs           = "See https://docs.meshery.io/reference/mesheryctl/system/context for usage details."
	contextDir            = "See that you have a correct context in your  meshconfig at `$HOME/.meshery/config.yaml`."
)

// FormatErrorReference returns a mesheryctl system docs URL for cmdType, or the general system docs URL if cmdType is unset or unrecognized.
func FormatErrorReference() string {
	baseURL := "https://docs.meshery.io/reference/mesheryctl/system"
	switch cmdType {
	case "channel":
		return fmt.Sprintf("\nSee %s for usage details\n", baseURL+"/channel")
	case "context":
		return fmt.Sprintf("\nSee %s for usage details\n", baseURL+"/context")
	case "config":
		return fmt.Sprintf("\nSee %s for usage details\n", baseURL+"/context")
	case "dashboard":
		return fmt.Sprintf("\nSee %s for usage details\n", baseURL+"/dashboard")
	case "login":
		return fmt.Sprintf("\nSee %s for usage details\n", baseURL+"/login")
	case "logout":
		return fmt.Sprintf("\nSee %s for usage details\n", baseURL+"/logout")
	case "logs":
		return fmt.Sprintf("\nSee %s for usage details\n", baseURL+"/logs")
	case "provider":
		return fmt.Sprintf("\nSee %s for usage details\n", baseURL+"/provider")
	case "reset":
		return fmt.Sprintf("\nSee %s for usage details\n", baseURL+"/reset")
	case "restart":
		return fmt.Sprintf("\nSee %s for usage details\n", baseURL+"/restart")
	case "start":
		return fmt.Sprintf("\nSee %s for usage details\n", baseURL+"/start")
	case "status":
		return fmt.Sprintf("\nSee %s for usage details\n", baseURL+"/status")
	case "stop":
		return fmt.Sprintf("\nSee %s for usage details\n", baseURL+"/stop")
	case "token":
		return fmt.Sprintf("\nSee %s for usage details\n", baseURL+"/token")
	case "update":
		return fmt.Sprintf("\nSee %s for usage details\n", baseURL+"/update")
	}
	return fmt.Sprintf("\nSee %s for usage details\n", baseURL)
}

func ErrHealthCheckFailed(err error) error {
	return errors.New(ErrHealthCheckFailedCode,
		errors.Alert,
		[]string{"Health checks failed"},
		[]string{"Failed to initialize healthchecker: " + err.Error()},
		[]string{"Health checks execution failed in starting Meshery server"},
		[]string{"Ensure Mesheryctl is running and has the right configurations."})
}

func ErrSystemAwsCliNotFound(err error) error {
	return errors.New(ErrSystemAwsCliNotFoundCode, errors.Alert, []string{"[System] AWS CLI not found"}, []string{"The AWS CLI is required to configure an EKS connection but was not found on your system"}, []string{err.Error()}, []string{"Please install the AWS CLI from https://docs.aws.amazon.com/cli/latest/userguide/getting-started-install.html and ensure it is accessible in your system's PATH"})
}

func ErrSystemGkeGenerateConfig(err error) error {
	return errors.New(ErrSystemGkeGenerateConfigCode, errors.Alert, []string{"[System] Failed to generate GKE config"}, []string{"There was an error while generating the GKE cluster configuration"}, []string{err.Error()}, []string{"Ensure you have the necessary Google Cloud permissions and that your gcloud CLI is authenticated properly"})
}

func ErrSystemMinikubeKubeconfig(err error) error {
	return errors.New(ErrSystemMinikubeKubeconfigCode, errors.Alert, []string{"[System] Minikube kubeconfig error"}, []string{"There was an error reading or processing the default minikube kubeconfig"}, []string{err.Error()}, []string{"Ensure minikube is running and that your local kubeconfig file is accessible at the default location"})
}

func ErrSystemEksGetCredentials(err error) error {
	return errors.New(ErrSystemEksGetCredentialsCode, errors.Alert, []string{"[System] Unable to get EKS cluster credentials"}, []string{"There was an error while fetching the EKS cluster credentials or reading inputs"}, []string{err.Error()}, []string{"Ensure that the EKS cluster name and region are correct, and that you have the necessary AWS permissions"})
}

func ErrStopMeshery(err error) error {
	return errors.New(ErrStopMesheryCode, errors.Alert, []string{"Error stopping Meshery"}, []string{err.Error()}, []string{"Meshery server is not stopped, some of the docker containers are still running"}, []string{"Verify all docker containers of Meshery server are stopped"})
}

func ErrUninstallMeshery(err error) error {
	return errors.New(
		ErrUninstallMesheryCode,
		errors.Alert,
		[]string{"Error uninstalling Meshery"},
		[]string{err.Error()},
		[]string{"Meshery may be partially removed from the cluster: some Meshery resources are still present"},
		[]string{"Verify the cluster state with `mesheryctl system check`, then retry `mesheryctl system uninstall --force` to clean up the remaining Meshery resources in the cluster" + FormatErrorReference()})
}

func ErrResetMeshconfig(err error) error {
	return errors.New(
		ErrResetMeshconfigCode,
		errors.Alert,
		[]string{"Error resetting meshconfig to default settings"},
		[]string{err.Error()},
		[]string{"Meshery server config file is not reset to default settings"},
		[]string{"Verify Meshery server config file is reset to default settings by executing `mesheryctl system context view`" + FormatErrorReference()})
}

// MeshKit joins the strings of a field with ".", and the error reference exports
// only string literals. So keep the fixed text as a literal and give a value its
// own sentence. The value string starts with a space on purpose: the join
// adds the period, but not the space after it.
func ErrApplyManifest(err error, deleteStatus, updateStatus bool) error {
	return errors.New(ErrApplyManifestCode, errors.Alert, []string{"Error applying manifest", fmt.Sprintf(" Update: %t, delete: %t", updateStatus, deleteStatus)}, []string{err.Error()}, []string{}, []string{})
}

func ErrApplyOperatorManifest(err error, deleteStatus, updateStatus bool) error {
	return errors.New(ErrApplyOperatorManifestCode, errors.Alert, []string{"Error applying operator manifests", fmt.Sprintf(" Update: %t, delete: %t", updateStatus, deleteStatus)}, []string{err.Error()}, []string{}, []string{})
}

func ErrCreateDir(err error, obj string) error {
	return errors.New(ErrCreateDirCode, errors.Alert, []string{"Error creating directory", fmt.Sprintf(" Path: %s", obj)}, []string{err.Error()}, []string{"You do not have permission to write to this path, the disk is full or read-only, or a file with the same name is in the way"}, []string{"Check the permissions on the path and the free disk space, and move any file that is in the way. Then run the command again"})
}

func ErrSystemAzureCliNotFound(err error) error {
	return errors.New(ErrSystemAzureCliNotFoundCode, errors.Alert, []string{"[System] Azure CLI not found"}, []string{"The Azure CLI is required but was not found on your system"}, []string{err.Error()}, []string{"Please install the Azure CLI from https://learn.microsoft.com/en-us/cli/azure/install-azure-cli and ensure it is accessible in your system's PATH"})
}

func ErrSystemAzureAksGetCredentials(err error) error {
	return errors.New(ErrSystemAzureAksGetCredentialsCode, errors.Alert, []string{"[System] Unable to get AKS cluster credentials"}, []string{"There was an error while fetching the AKS cluster credentials"}, []string{err.Error()}, []string{"Ensure that the AKS cluster name and resource group are correct, and that you have the necessary permissions to access the cluster"})
}

func ErrUnmarshalDockerCompose(err error, obj string) error {
	return errors.New(
		ErrUnmarshalDockerComposeCode,
		errors.Alert,
		[]string{"Error processing JSON response from Meshery Server", fmt.Sprintf(" File: %s", obj)},
		[]string{err.Error()},
		[]string{"Either the JSON response is invalid or the Response is distorted"},
		[]string{"Ensure Meshery Server is running and you have a strong network connection"})
}

// ErrPrerequisitesNotMet is returned by `mesheryctl system check --preflight`
// when one or more prerequisites for the current context's platform fail, so
// the command exits non-zero.
func ErrPrerequisitesNotMet(failed int) error {
	e := errors.New(
		ErrPrerequisitesNotMetCode,
		errors.Alert,
		[]string{"Meshery prerequisites not met"},
		[]string{"One or more preflight checks failed for the platform of the current context"},
		[]string{"Docker is not running or not reachable, or the Kubernetes cluster in your kubeconfig is not reachable or below the minimum supported version."},
		[]string{"Fix the checks marked `!!` in the output above, then run `mesheryctl system check --preflight` again. Verify the platform of your current context with `mesheryctl system context view`."})
	// Instance text is appended after New returns: errorutil extracts only
	// string literals from the description lists. MeshKit joins the entries
	// with ".", so the appended text starts with a space.
	e.LongDescription = append(e.LongDescription, fmt.Sprintf(" Failed checks: %d.", failed))
	return e
}

func ErrUnsupportedPlatform(platform string, config string) error {
	return errors.New(
		ErrUnsupportedPlatformCode,
		errors.Alert,
		[]string{"Unsupported platform"},
		[]string{"The provided platform is not supported."},
		[]string{"The platform is not supported for the deployment of Meshery", fmt.Sprintf(" Platform: %s", platform)},
		[]string{"Use `docker` or `kubernetes` as the platform. If you passed `--platform`, correct its value. Otherwise, set `platform` in your meshconfig for the context you are using. To see its current value, run `mesheryctl system context view`", fmt.Sprintf(" Meshconfig: %s", config)})
}

func ErrRetrievingCurrentContext(err error) error {
	return errors.New(
		ErrRetrievingCurrentContextCode,
		errors.Alert,
		[]string{"Error retrieving current-context"},
		[]string{err.Error()},
		[]string{"current-context is not retrieved"},
		[]string{"Verify current-context is retrieved and valid" + FormatErrorReference()})
}

func ErrSettingDefaultContextToConfig(err error) error {
	return errors.New(ErrSettingDefaultContextToConfigCode, errors.Alert, []string{"Error setting default context to config"}, []string{err.Error()}, []string{"Mesheryctl config file may not exist or is invalid"}, []string{"Make sure the Mesheryctl config file exists"})
}

func ErrSettingTemporaryContext(err error) error {
	return errors.New(ErrSettingTemporaryContextCode, errors.Alert, []string{"Error setting temporary context"}, []string{err.Error()}, []string{"temporary context is not set properly"}, []string{"Verify the temporary context is set properly using the -c flag provided"})
}

func ErrRestartMeshery(err error) error {
	return errors.New(ErrRestartMesheryCode, errors.Alert, []string{"Error restarting Meshery"}, []string{err.Error()}, []string{"Meshery is not running"}, []string{"Restart Meshery instance"})
}

func ErrK8sConfig(err error) error {
	return errors.New(ErrK8sConfigCode, errors.Alert, []string{"The Kubernetes cluster is not accessible."}, []string{err.Error(), "\nThe Kubernetes cluster is not accessible", " Please confirm that the cluster is running", " See https://docs.meshery.io/installation/quick-start for additional instructions."}, []string{"Kubernetes cluster isn't running or inaccessible"}, []string{"Verify kubernetes and Meshery connectivity or Verify kubeconfig certificates."})
}

func ErrK8SQuery(err error) error {
	return errors.New(ErrK8sQueryCode, errors.Alert, []string{"The Kubernetes cluster is not accessible."}, []string{err.Error(), "\nThe Kubernetes cluster is not accessible", " Please confirm that the token is valid", " See https://docs.meshery.io/installation/quick-start for additional instructions"}, []string{"Kubernetes cluster is unavailable and that the token is invalid"}, []string{"Please confirm that your cluster is available and that the token is valid. See https://docs.meshery.io/installation/quick-start for additional instructions"})
}

// The port-forward errors below put the cause in the first description part
// and start later parts with a space: MeshKit joins parts with "." and no space.

func ErrInitPortForward(err error) error {
	e := errors.New(
		ErrInitPortForwardCode,
		errors.Alert,
		[]string{"Failed to initialize port-forward"},
		[]string{"Failed to create new Port Forward instance"},
		[]string{"Connection not established"},
		[]string{"Ensure you have a strong network connection"})
	e.LongDescription[0] += ": " + err.Error()
	return e
}

func ErrRunPortForward(err error) error {
	e := errors.New(
		ErrRunPortForwardCode,
		errors.Fatal,
		[]string{"Failed to run port-forward"},
		[]string{"Error running port-forward for Meshery"},
		[]string{"Meshery pod is not in running phase", " mesheryctl can't connect to kubernetes with client-go"},
		[]string{"Make sure Meshery pod exists and is in running state",
			" Check if mesheryctl is connected to kubernetes with `mesheryctl system check`"},
	)
	e.LongDescription[0] += ": " + err.Error()
	return e
}

func ErrFailedGetEphemeralPort(err error) error {
	e := errors.New(
		ErrFailedGetEphemeralPortCode,
		errors.Fatal,
		[]string{"Failed to get a free port"},
		[]string{"Failed to start port-forwarding"},
		[]string{"Unable to provide a free port to connect to a kubernetes cluster"},
		[]string{"Ensure your Meshery Server is running", " Ensure mesheryctl is connected to kubernetes cluster with `mesheryctl system check`"},
	)
	e.LongDescription[0] += ": " + err.Error()
	return e
}

func ErrCreatingDockerClient(err error) error {
	return errors.New(
		ErrCreatingDockerClientCode,
		errors.Critical,
		[]string{"Failed to create Docker client"},
		[]string{"Error occurred while creating Docker client from config file", fmt.Sprintf(" Cause: %v", err)},
		[]string{"Missing or invalid docker config"},
		[]string{"Please check the Docker config file for any errors or missing information. Make sure it is correctly formatted and contains all the required fields."})
}

func ErrContextContent() error {
	return errors.New(
		ErrContextContentCode,
		errors.Fatal,
		[]string{"Failed to detect context"},
		[]string{"Unable to detect current-context"},
		[]string{"Error while trying to fetch current-context in YML file"},
		[]string{"Ensure a valid context name is provided"})
}

func ErrContextNotExists(err error) error {
	return errors.New(
		ErrContextNotExistsCode,
		errors.Fatal,
		[]string{"Unable to get context details"},
		[]string{err.Error()},
		[]string{"Non exists context name is provided"},
		[]string{"Run `mesheryctl system context list` to see available context name"})
}

func ErrWriteConfig(err error) error {
	return errors.New(
		ErrWriteConfigCode,
		errors.Fatal,
		[]string{"Error in writing config"},
		[]string{err.Error()},
		[]string{"Unable to write to config file"},
		[]string{"Ensure the right context is set. " + FormatErrorReference()})
}

func ErrSwitchChannelResponse() error {
	return errors.New(
		ErrSwitchChannelResponseCode,
		errors.Alert,
		[]string{"Unable to execute command"},
		[]string{"Channel switch aborted"},
		[]string{"No user response provided"},
		[]string{"Provide a response or use the -y flag for confirmation. " + FormatErrorReference()})
}

func ErrGetCurrentContext(err error) error {
	return errors.New(
		ErrGetCurrentContextCode,
		errors.Fatal,
		[]string{"Unable to get current-context"},
		[]string{err.Error()},
		[]string{"Invalid context name provided"},
		[]string{"Ensure a valid context name is provided. " + contextdocs + "Also " + contextDir})
}

func ErrSetCurrentContext(err error) error {
	return errors.New(
		ErrSetCurrentContextCode,
		errors.Fatal,
		[]string{"Unable to set current-context"},
		[]string{err.Error()},
		[]string{"Invalid context name provided"},
		[]string{"Ensure a valid context name is provided. " + contextdocs + "Also " + contextDir})
}

func ErrTokenContext(err error) error {
	return errors.New(
		ErrTokenContextCode,
		errors.Fatal,
		[]string{"Unable to get token"},
		[]string{err.Error()},
		[]string{"No token found for the Current context"},
		[]string{"Ensure your Meshconfig file has valid token provided." + FormatErrorReference()})
}

func ErrProviderInfo(err error) error {
	return errors.New(
		ErrProviderInfoCode,
		errors.Fatal,
		[]string{"Unable to verify provider"},
		[]string{err.Error()},
		[]string{"Unable to verify provider  as Meshery server was unreachable"},
		[]string{"Start Meshery to verify provider. Run `mesheryctl system provider set [provider] --force` to force set the provider" + FormatErrorReference()})
}

func ErrValidProvider() error {
	return errors.New(
		ErrValidProviderCode,
		errors.Fatal,
		[]string{"Invalid provider"},
		[]string{"Unable to validate provider"},
		[]string{"A wrong provider was specified"},
		[]string{"Specify a valid provider" + FormatErrorReference()})
}

func ErrUnmarshallConfig(err error) error {
	return errors.New(
		ErrUnmarshallConfigCode,
		errors.Fatal,
		[]string{"Invalid config"},
		[]string{err.Error()},
		[]string{"Unable to decode Meshconfig."},
		[]string{"Ensure you have the right configuration set in your Meshconfig file." + FormatErrorReference()})
}

func ErrUploadFileParams(err error) error {
	return errors.New(
		ErrUploadFileParamsCode,
		errors.Fatal,
		[]string{"Unable to upload"},
		[]string{err.Error()},
		[]string{"Unable to upload parameters from config file with provided context"},
		[]string{"Ensure you have a strong network connection and the right configuration set in your Meshconfig file." + FormatErrorReference()})
}

func ErrSystemSetInvalidReleaseChannel(channel string) error {
	return errors.New(
		ErrSystemSetInvalidReleaseChannelCode,
		errors.Fatal,
		[]string{"Invalid release channel"},
		[]string{fmt.Sprintf("Unable to set release channel to %s", channel)},
		[]string{"A wrong release channel was specified"},
		[]string{"Specify a valid release channel. Valid channels are 'stable' and 'edge'. "})
}

func ErrSystemSetInvalidEdgeRelease(channel string) error {
	return errors.New(
		ErrSystemSetInvalidEdgeReleaseCode,
		errors.Fatal,
		[]string{"Invalid edge release version"},
		[]string{fmt.Sprintf("Unable to set edge release channel to %s", channel)},
		[]string{"A wrong edge release version was specified"},
		[]string{"The edge release channel only supports 'latest' as version argument. "})
}

func ErrSystemCheckInvalidCliVersion(version string) error {
	return errors.New(
		ErrSystemCheckInvalidCliVersionCode,
		errors.Fatal,
		[]string{"Invalid CLI version"},
		[]string{fmt.Sprintf("The CLI version %s is not supported", version)},
		[]string{"The CLI version is incompatible with the Meshery Server version"},
		[]string{"Please upgrade your CLI to the latest version or to a version compatible with your Meshery Server. "})
}

func ErrDockerNotRunning(err error) error {
	return errors.New(
		ErrDockerNotRunningCode,
		errors.Fatal,
		[]string{"Docker is not running"},
		[]string{err.Error()},
		[]string{"Docker daemon is not running"},
		[]string{"Please start Docker and run the command again. "})
}

func ErrDockerContext(err error) error {
	return errors.New(
		ErrDockerContextCode,
		errors.Fatal,
		[]string{"Docker context issue"},
		[]string{err.Error()},
		[]string{"The Docker context selected is not configured properly to connect to the Docker daemon"},
		[]string{"Please ensure that the correct Docker context is selected and configured properly to connect to the Docker daemon. Use `docker context ls` to list all available contexts and `docker context inspect [context-name]` to inspect the configuration of a specific context."})
}

func ErrDockerStart(err error) error {
	return errors.New(
		ErrDockerStartCode,
		errors.Fatal,
		[]string{"Failed to start Docker"},
		[]string{err.Error()},
		[]string{"Docker daemon failed to start"},
		[]string{"Please check the Docker installation and try starting Docker manually. If the issue persists, refer to Docker's documentation or support for troubleshooting steps."})
}

func ErrDockerUnknown(err error) error {
	return errors.New(
		ErrDockerUnknownCode,
		errors.Fatal,
		[]string{"Docker error"},
		[]string{err.Error()},
		[]string{"An unknown error occurred while trying to connect / interact with Docker"},
		[]string{"Please ensure Docker is installed and running. If the issue persists, check the Docker configuration and logs for more details."})
}

func ErrOperatorUnsupportedPlatform(platform string) error {
	return errors.New(
		ErrOperatorUnsupportedPlatformCode,
		errors.Fatal,
		[]string{"Operator unsupported platform"},
		[]string{fmt.Sprintf("The platform %s is not supported for operator health checks", platform)},
		[]string{"The operator health checks can only be run on Kubernetes platform"},
		[]string{"Please switch to a Kubernetes context to run operator health checks. "})
}

func ErrLogout(err error) error {
	return errors.New(ErrLogoutCode, errors.Fatal,
		[]string{"Logout failed"},
		[]string{err.Error()},
		[]string{"Unable to complete the logout operation"},
		[]string{"Check the token file path and permissions. The underlying error will provide more details."})
}

func ErrValidateVersion(err error) error {
	return errors.New(
		ErrValidateVersionCode,
		errors.Alert,
		[]string{"Error validating Meshery version"},
		[]string{err.Error()},
		[]string{"The version in the context is invalid or unsupported"},
		[]string{"Verify the version in your context is valid. " + FormatErrorReference()})
}

func ErrUpdateContainers(err error) error {
	return errors.New(
		ErrUpdateContainersCode,
		errors.Alert,
		[]string{"Error updating Meshery containers"},
		[]string{err.Error()},
		[]string{"Failed to update Meshery container images"},
		[]string{"Ensure Docker is running and you have a stable network connection"})
}

func ErrFetchContainers(err error) error {
	return errors.New(
		ErrFetchContainersCode,
		errors.Alert,
		[]string{"Error fetching container status"},
		[]string{err.Error()},
		[]string{"Failed to fetch the list of running containers"},
		[]string{"Ensure Docker is running and docker-compose is available"})
}

func ErrInvalidComponent(component string) error {
	return errors.New(
		ErrInvalidComponentCode,
		errors.Alert,
		[]string{"Invalid component specified"},
		[]string{fmt.Sprintf("The component '%s' is not a valid Meshery component", component)},
		[]string{"An invalid or unsupported component name was provided in the context"},
		[]string{"Verify the component name in your meshconfig context. Run `mesheryctl system context view` to check configured components."})
}

func ErrLoginEndpoint(err error, endpoint string) error {
	return wrapMeshkitError(errors.New(
		ErrLoginEndpointCode,
		errors.Alert,
		[]string{"Unable to reach Meshery Server"},
		[]string{fmt.Sprintf("Unable to reach Meshery Server at %s: %v", redactEndpoint(endpoint), err)},
		[]string{"Meshery Server is not running, the endpoint in the selected context is incorrect, or the TLS connection to it failed"},
		[]string{"If the server is stopped, run `mesheryctl system start`. Verify the endpoint in the selected context and run `mesheryctl system check`"},
	), err)
}

func ErrMesheryEndpointNotAccessible() error {
	return errors.New(
		ErrMesheryEndpointNotAccessibleCode,
		errors.Alert,
		[]string{"Meshery endpoint is not yet accessible"},
		[]string{"Meshery endpoint did not become accessible within the expected time"},
		[]string{"Meshery server may still be initializing or failed to start"},
		[]string{"Check the status later with `mesheryctl system status`"})
}

func ErrMesheryContainerStopped(exitCode int) error {
	e := errors.New(
		ErrMesheryContainerStoppedCode,
		errors.Alert,
		[]string{"Meshery failed to start"},
		[]string{"The Meshery container stopped while starting"},
		[]string{"Meshery Server exited, for example because of an invalid provider or environment variable in the current context"},
		[]string{"Check the Meshery logs for the reason. Review the current context with `mesheryctl system context view`, correct it, and run `mesheryctl system start` again"})
	e.LongDescription = append(e.LongDescription, fmt.Sprintf(" Exit code: %d", exitCode))
	return e
}

// wrappedMeshkitError pairs a MeshKit error with one or more underlying causes
// so callers can inspect causes with errors.Is/As while MeshKit utilities
// (errors.GetCode, utils.Log.Error) still read the MeshKit metadata via Unwrap.
type wrappedMeshkitError struct {
	meshkitErr error
	causes     []error
}

func wrapMeshkitError(meshkitErr error, causes ...error) error {
	if meshkitErr == nil {
		return nil
	}
	nonNil := make([]error, 0, len(causes))
	for _, cause := range causes {
		if cause != nil {
			nonNil = append(nonNil, cause)
		}
	}
	if len(nonNil) == 0 {
		return meshkitErr
	}
	return &wrappedMeshkitError{
		meshkitErr: meshkitErr,
		causes:     nonNil,
	}
}

func (e *wrappedMeshkitError) Error() string {
	return e.meshkitErr.Error()
}

func (e *wrappedMeshkitError) Unwrap() []error {
	errs := make([]error, 0, 1+len(e.causes))
	errs = append(errs, e.meshkitErr)
	errs = append(errs, e.causes...)
	return errs
}

func ErrAssignToken(err error, tokenName, targetContext string) error {
	if err == nil {
		return nil
	}
	return wrapMeshkitError(
		errors.New(
			ErrAssignTokenCode,
			errors.Fatal,
			[]string{"Unable to assign token to context"},
			[]string{fmt.Sprintf("Could not set token %q on context %s: %v", tokenName, targetContext, err)},
			[]string{"The token or the target context may not exist in meshconfig, or meshconfig could not be read or written."},
			[]string{"Verify the token exists with `mesheryctl system token list` (create it with `mesheryctl system token create <token-name>`), verify the target context exists with `mesheryctl system context view`, and ensure your meshconfig file is accessible."}),
		err,
	)
}

func ErrTokenRollback(tokenName, targetContext string, assignErr, cleanupErr error) error {
	if assignErr == nil && cleanupErr == nil {
		return nil
	}
	return wrapMeshkitError(
		errors.New(
			ErrTokenRollbackCode,
			errors.Fatal,
			[]string{"Unable to assign token or roll back created token"},
			[]string{fmt.Sprintf(
				"Could not set token %q on context %s: %v; additionally failed to remove created token %q (manual cleanup may be required): %v",
				tokenName, targetContext, assignErr, tokenName, cleanupErr,
			)},
			[]string{"Assigning the token to the target context failed, and deleting the newly created token during rollback also failed."},
			[]string{"Remove the orphaned token from meshconfig or run `mesheryctl system token delete <token-name>`, and verify the target context exists with `mesheryctl system context view`."}),
		assignErr,
		cleanupErr,
	)
}

// ErrSignupLocalProvider is returned when `system signup` is pointed at a
// provider that has no Cloud URL, such as the Local provider.
func ErrSignupLocalProvider(providerName string) error {
	return errors.New(
		ErrSignupLocalProviderCode,
		errors.Alert,
		[]string{"Provider does not support account sign-up"},
		[]string{fmt.Sprintf("Provider %q has no remote URL, so there is no Cloud service to create an account on.", providerName)},
		[]string{"The Local provider does not have accounts", "The Meshery Server is pinned to the Local provider"},
		[]string{"Choose a remote provider with --provider (run `mesheryctl system provider list` to see options)", "Omit --provider to choose one interactively"})
}

// ErrSignupInvalidInput is returned when a value the user supplied cannot be
// used to sign up.
func ErrSignupInvalidInput(detail string) error {
	return errors.New(
		ErrSignupInvalidInputCode,
		errors.Alert,
		[]string{"Invalid sign-up input"},
		[]string{detail},
		[]string{"A required value is missing or does not meet the sign-up requirements"},
		[]string{"Correct the value and run `mesheryctl system signup` again"})
}

// ErrSignupRequest is returned when a sign-up request could not be sent or its
// answer could not be read.
func ErrSignupRequest(operation string, err error) error {
	return wrapMeshkitError(errors.New(
		ErrSignupRequestCode,
		errors.Alert,
		[]string{"Unable to complete sign-up request"},
		[]string{fmt.Sprintf("The sign-up request %q to the provider failed: %v", operation, err)},
		[]string{"The provider is unreachable or the network connection was interrupted", "The provider answered with a body that is not valid JSON"},
		[]string{"Check your network connection and the provider URL, then try again"}), err)
}

// ErrSignupRefused is returned when the provider refuses a sign-up operation.
// message is the user-facing explanation and remediation the suggested next step.
func ErrSignupRefused(code, message, remediation string) error {
	return errors.New(
		ErrSignupRefusedCode,
		errors.Alert,
		[]string{"Sign-up was refused"},
		[]string{message},
		[]string{fmt.Sprintf("The provider answered with the sign-up error code %q", code)},
		[]string{remediation})
}

// ErrSignupRateLimited is returned when the provider answers 429.
func ErrSignupRateLimited(retryAfter string) error {
	wait := "a little while"
	if secs, err := strconv.Atoi(strings.TrimSpace(retryAfter)); err == nil && secs > 0 {
		wait = fmt.Sprintf("%d seconds", secs)
	}
	return errors.New(
		ErrSignupRateLimitedCode,
		errors.Alert,
		[]string{"Too many sign-up requests"},
		[]string{"The provider is rate limiting sign-up requests from this network."},
		[]string{"Sign-up requests are limited per client network and globally"},
		[]string{fmt.Sprintf("Wait %s and try again.", wait)})
}

// ErrSignupProofOfWork is returned when the proof-of-work challenge cannot be solved.
func ErrSignupProofOfWork(detail string) error {
	return errors.New(
		ErrSignupProofOfWorkCode,
		errors.Alert,
		[]string{"Unable to solve the sign-up proof-of-work challenge"},
		[]string{detail},
		[]string{"The challenge uses an algorithm this mesheryctl does not support, expired, or was cancelled"},
		[]string{"Run `mesheryctl system signup` again; if the algorithm is unsupported, upgrade mesheryctl"})
}

// ErrSignupTimeout is returned when account provisioning does not finish in time.
func ErrSignupTimeout(waited string) error {
	return errors.New(
		ErrSignupTimeoutCode,
		errors.Alert,
		[]string{"Account provisioning is taking too long"},
		[]string{fmt.Sprintf("The account was still being provisioned after %s.", waited)},
		[]string{"The provider is under load"},
		[]string{"Verify your email address through the link in the verification email, then run `mesheryctl system login`"})
}

// ErrSignupTerminalRequired is returned when sign-up needs input but there is no terminal.
func ErrSignupTerminalRequired() error {
	return errors.New(
		ErrSignupTerminalRequiredCode,
		errors.Alert,
		[]string{"Sign-up needs an interactive terminal"},
		[]string{"The password and the emailed verification code are read from the terminal, and none is attached."},
		[]string{"mesheryctl is running in a script, a pipeline or with redirected input"},
		[]string{"Run `mesheryctl system signup` from an interactive terminal"})
}

// ErrSignupPrompt is returned when a sign-up prompt fails for a reason other
// than Ctrl+C, so the cause is not reported as a cancelled prompt.
func ErrSignupPrompt(err error) error {
	return errors.New(
		ErrSignupPromptCode,
		errors.Alert,
		[]string{"Could not read sign-up input"},
		[]string{err.Error()},
		[]string{"The terminal input closed or could not be read, for example because it is not an interactive terminal"},
		[]string{"Run `mesheryctl system signup` from an interactive terminal, or use `mesheryctl system signup start` with flags in scripts"})
}

// ErrSignupUnexpectedResponse is returned when the provider answers outside the sign-up contract.
func ErrSignupUnexpectedResponse(operation string, status int, body string) error {
	return errors.New(
		ErrSignupUnexpectedResponseCode,
		errors.Alert,
		[]string{"Unexpected answer to sign-up request"},
		[]string{fmt.Sprintf("The provider answered sign-up request %q with HTTP %d: %s", operation, status, body)},
		[]string{"The provider does not implement the account sign-up API", "The provider is misconfigured or temporarily unavailable"},
		[]string{"Verify the provider supports sign-up and try again later"})
}

func ErrOperatorPodsMissing() error {
	return errors.New(ErrOperatorPodsMissingCode, errors.Alert,
		[]string{"Meshery Operator is not running"},
		[]string{"Meshery Operator is not running. No matching pods were found in the meshery namespace."},
		[]string{"The Operator may be missing or its Deployment may not have created pods yet."},
		[]string{"Check the Meshery Operator Deployment and pod events in the meshery namespace."})
}

func ErrOperatorPodsUnready() error {
	return errors.New(ErrOperatorPodsUnreadyCode, errors.Alert,
		[]string{"Meshery Operator has no ready pods"},
		[]string{"Meshery Operator has no ready pods. Matching pods exist, but none are ready and non-terminating."},
		[]string{"The Operator pods may be starting, restarting, or terminating."},
		[]string{"Check the Operator pod events and logs, then rerun mesheryctl system check --operator."})
}

func ErrMesheryEndpointUnreachable(detail string) error {
	e := errors.New(
		ErrMesheryEndpointUnreachableCode,
		errors.Alert,
		[]string{"Meshery endpoint is unreachable"},
		[]string{"Unable to reach the Meshery UI endpoint in the Kubernetes cluster"},
		[]string{"None of the discovered internal, external, or Kubernetes API host endpoints for Meshery are reachable from this host"},
		[]string{"Run `mesheryctl system dashboard --port-forward` to access Meshery UI via port-forwarding"})
	if detail != "" {
		e.LongDescription = append(e.LongDescription, " "+detail)
	}
	return e
}

// redactEndpoint hides a password embedded in the endpoint URL, so it does not
// appear in terminal output or logs.
func redactEndpoint(endpoint string) string {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "<invalid endpoint>"
	}
	return u.Redacted()
}

func errLogStreamOpen(cause error) error {
	return errors.New(ErrLogStreamOpenCode, errors.Alert,
		[]string{"Failed to open Kubernetes container logs"}, []string{cause.Error()},
		[]string{"The container log request could not be completed"},
		[]string{"Check the named pod and container status and verify access to pods/log in the Meshery namespace."},
	).WithCause(cause)
}

func errLogStreamOpenSummary(cause error) error {
	return errors.New(ErrLogStreamOpenSummaryCode, errors.Alert, []string{},
		[]string{"Failed to open one or more Kubernetes log streams"}, []string{}, []string{},
	).WithCause(cause)
}

func errLogStreamRead(cause error) error {
	return errors.New(ErrLogStreamReadCode, errors.Alert,
		[]string{"Failed to read Kubernetes container logs"}, []string{cause.Error()},
		[]string{"The Kubernetes API log stream failed while reading container logs."},
		[]string{"Check connectivity to the Kubernetes API server and retry logs for the named pod and container."},
	).WithCause(cause)
}
