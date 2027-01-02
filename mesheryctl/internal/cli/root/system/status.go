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
	"strings"
	"time"

	"github.com/pkg/errors"

	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkitutils "github.com/meshery/meshkit/utils"
	meshkitkube "github.com/meshery/meshkit/utils/kubernetes"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

type cmdSystemStatusFlags struct {
	Verbose bool `json:"verbose" validate:"boolean"`
}

var systemStatusFlags cmdSystemStatusFlags

var statusUsageMsg = `Usage: mesheryctl system status [flags]
Run 'mesheryctl system status --help' to see detailed help message`

var linkDocStatus = map[string]string{
	"link":    "![status-usage](../../../images/status.png)",
	"caption": "Usage of mesheryctl system status",
}

// statusCmd represents the status command
var statusCmd = &cobra.Command{
	Use:   "status",
	Short: "Check Meshery status",
	Long: `Check status of Meshery and Meshery components.
	Find more information at: https://docs.meshery.io/reference/mesheryctl/system/status`,
	Args: func(_ *cobra.Command, args []string) error {
		if len(args) != 0 {
			return utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", statusUsageMsg))
		}
		return nil
	},
	Example: `
// Check status of Meshery, Meshery adapters, Meshery Operator and its controllers.
mesheryctl system status

// (optional) Extra data in status table
mesheryctl system status --verbose
	`,
	Annotations: linkDocStatus,
	PreRunE: func(cmd *cobra.Command, args []string) error {
		// Check prerequisite
		if err := mesheryctlflags.ValidateCmdFlags(cmd, &systemStatusFlags); err != nil {
			return err
		}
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
		}

		return err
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
				return ErrSetCurrentContext(errors.Wrap(err, "failed to set temporary context"))
			}
		}

		currCtx, err := mctlCfg.GetCurrentContext()
		if err != nil {
			return ErrGetCurrentContext(err)
		}

		currPlatform := currCtx.GetPlatform()
		// An unsupported platform would otherwise be reported as "not running".
		if err := validatePlatform(currPlatform); err != nil {
			return err
		}

		ok, err := utils.AreMesheryComponentsRunning(currPlatform)
		if err != nil {
			return err
		}

		// If Meshery is not running, print the status and return
		if !ok {
			utils.Log.Infof("Context: %s\nPlatform: %s\nStatus: Meshery is not running", mctlCfg.GetCurrentContextName(), currPlatform)
			return nil
		}

		configuredEndpoint := currCtx.GetEndpoint()
		displayEndpoint := configuredEndpoint

		switch currPlatform {
		case platformDocker:
			// List the running Meshery containers using compose library
			outputString, err := dockerPsOutput(cmd.Context())
			if err != nil {
				return err
			}

			if strings.Contains(outputString, "meshery") {
				utils.Log.Info(outputString)
			}

			hcOptions := &HealthCheckOptions{
				PrintLogs:           false,
				IsPreRunE:           false,
				Subcommand:          "status",
				RunKubernetesChecks: false,
			}
			hc, err := NewHealthChecker(hcOptions)
			if err != nil {
				return ErrHealthCheckFailed(err)
			}
			if err = hc.Run(); err != nil && systemStatusFlags.Verbose {
				utils.Log.Warnf("Health check reported an issue: %v", err)
			}

		case platformKubernetes:
			// if the platform is kubernetes, use kubernetes go-client to
			// display pod status in the MesheryNamespace

			// create an kubernetes client
			client, err := meshkitkube.New([]byte(""))
			if err != nil {
				return err
			}

			// List the pods in the MesheryNamespace
			podList, err := utils.GetPodList(client, utils.MesheryNamespace)
			if err != nil {
				return err
			}

			var data [][]string
			columnNames := []string{"Name", "Ready", "Status", "Restarts", "Age"}
			// List all the pods similar to kubectl get pods -n MesheryNamespace
			for _, pod := range podList.Items {
				// Calculate the age of the pod
				podCreationTime := pod.GetCreationTimestamp()
				age := time.Since(podCreationTime.Time).Round(time.Second)

				// Get the status of each of the pods
				podStatus := pod.Status
				totalContainers := len(pod.Spec.Containers)
				var containerRestarts int32
				var containerReady int

				for _, cs := range podStatus.ContainerStatuses {
					containerRestarts += cs.RestartCount
					if cs.Ready {
						containerReady++
					}
				}

				// Get the values from the pod status
				name := utils.GetCleanPodName(pod.GetName())
				ready := fmt.Sprintf("%d/%d", containerReady, totalContainers)
				status := fmt.Sprintf("%v", podStatus.Phase)
				restarts := fmt.Sprintf("%v", containerRestarts)
				ageS := age.String()
				row := []string{name, ready, status, restarts, ageS}

				// Append this to data to be printed in a table
				if systemStatusFlags.Verbose {
					row = append(row, pod.Name)
					row = append(row, podStatus.PodIP)
				}
				data = append(data, row)
			}
			if systemStatusFlags.Verbose {
				columnNames = append(columnNames, "Pod-Names")
				columnNames = append(columnNames, "Pod-IP")
			}
			// Print the data to a table for readability
			utils.PrintToTable(columnNames, data, nil)

			// Endpoint discovery needs the Kubernetes client, so it stays
			// Kubernetes-only; Docker deployments show the configured endpoint.
			endpoint, err := utils.GetMesheryEndpoint(cmd.Context(), client)
			if err != nil && systemStatusFlags.Verbose {
				utils.Log.Warnf("Could not discover Meshery service endpoint: %v", err)
			}
			if err == nil {
				displayEndpoint = resolveDisplayEndpoint(configuredEndpoint, endpoint)
			}
		}

		utils.Log.Info(fmt.Sprintf("\nMeshery endpoint is %s", displayEndpoint))
		if displayEndpoint != configuredEndpoint {
			utils.Log.Info(fmt.Sprintf("Note: Your configured endpoint (%s) differs from the discovered endpoint.", configuredEndpoint))
			utils.Log.Info("Run 'mesheryctl system dashboard' to update your configuration.")
		}

		return nil
	},
}

// resolveDisplayEndpoint returns the external Meshery UI endpoint URL when a
// non-localhost external address and positive port are discovered, formatting
// IPv6 hosts with net.JoinHostPort via formatHostPort. Otherwise it falls back
// to configuredEndpoint.
func resolveDisplayEndpoint(configuredEndpoint string, endpoint *meshkitutils.Endpoint) string {
	if endpoint == nil || endpoint.External == nil {
		return configuredEndpoint
	}
	addr := strings.TrimSpace(endpoint.External.Address)
	// localhost and loopback IPs (127.0.0.0/8, ::1) are not usable external
	// addresses, so they fall back to the configured endpoint alike.
	if addr == "" || isLoopbackHost(addr) || endpoint.External.Port <= 0 {
		return configuredEndpoint
	}
	return fmt.Sprintf("%s://%s", utils.EndpointProtocol, formatHostPort(addr, endpoint.External.Port))
}

func init() {
	statusCmd.Flags().BoolVarP(&systemStatusFlags.Verbose, "verbose", "v", false, "(optional) Extra data in status table")
}

// psOutputClient is the subset of utils.ComposeClient used to list the Meshery
// containers. Tests replace it with a fake.
type psOutputClient interface {
	GetPsOutput(ctx context.Context, composefile string) (string, error)
}

// newPsOutputClient creates the compose client of system status. Tests replace
// it to avoid requiring Docker.
var newPsOutputClient = func() (psOutputClient, error) {
	client, err := utils.NewComposeClient()
	if err != nil {
		return nil, err
	}
	return client, nil
}

// dockerPsOutput lists the Meshery containers of the Docker deployment with the
// context of the command, so that canceling it stops the request.
func dockerPsOutput(ctx context.Context) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	client, err := newPsOutputClient()
	if err != nil {
		return "", errors.Wrap(err, utils.SystemError("failed to create compose client"))
	}

	output, err := client.GetPsOutput(ctx, utils.DockerComposeFile)
	if err != nil {
		return "", errors.Wrap(err, utils.SystemError("failed to get Meshery status"))
	}
	return output, nil
}
