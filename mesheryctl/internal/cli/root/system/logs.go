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
	"bufio"
	"context"
	stderrors "errors"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/pkg/errors"

	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"

	meshkitkube "github.com/meshery/meshkit/utils/kubernetes"
	apiCorev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// IsPodRequired checks if a given pod is specified in the required pods
func IsPodRequired(requiredPods []string, pod string) bool {
	for _, rp := range requiredPods {
		if rp == pod {
			return true
		}
	}
	return false
}

func printLogs(logs string, source string) {
	for _, logMsg := range strings.Split(logs, "\n") {
		logStr := fmt.Sprintf("%s\t|\t%s", source, logMsg)

		utils.Log.Info(logStr)
	}
}

// printLogStream buffers across reads so a stream read boundary does not split a log line.
func printLogStream(stream io.Reader, source string) error {
	reader := bufio.NewReader(stream)
	for {
		line, err := reader.ReadString('\n')
		if len(line) > 0 {
			printLogs(strings.TrimSuffix(line, "\n"), source)
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// streamPodLogs opens the log stream of a container in a pod. The request is
// bound to ctx: cancelling ctx aborts it, including any read still pending on
// a followed stream.
func streamPodLogs(ctx context.Context, client kubernetes.Interface, namespace, podName string, opts *apiCorev1.PodLogOptions) (io.ReadCloser, error) {
	return client.CoreV1().Pods(namespace).GetLogs(podName, opts).Stream(ctx)
}

// printPodLogs prints the logs of every container in pods. A container whose
// logs cannot be opened, such as one that is still waiting to start, is reported
// at once and does not hide the logs of the others; the returned error then says
// that the output is incomplete. Without --follow the first read error ends the
// command. Cancelling ctx is not a failure.
func printPodLogs(ctx context.Context, client kubernetes.Interface, pods []apiCorev1.Pod, flags cmdSystemLogsFlags) error {
	var wg sync.WaitGroup
	var readMu sync.Mutex
	var readErrors []error
	var openErr error

pods:
	for _, pod := range pods {
		// If a pod has multiple containers, get the logs from all the containers
		for _, container := range pod.Spec.Containers {
			source := formatLogSource(pod.GetName(), container.Name)
			logs, err := streamPodLogs(ctx, client, utils.MesheryNamespace, pod.GetName(), podLogOptions(container.Name, flags))
			if err != nil {
				if isLogStreamCancellation(ctx, err) {
					break pods
				}
				sourceErr := fmt.Errorf("%s: %w", source, err)
				utils.Log.Error(errLogStreamOpen(sourceErr))
				if openErr == nil {
					openErr = sourceErr
				}
				continue
			}
			if !flags.Follow {
				err := printLogStream(logs, source)
				_ = logs.Close()
				if err != nil {
					return errLogStreamRead(fmt.Errorf("%s: %w", source, err))
				}
				continue
			}

			wg.Add(1)
			go func(stream io.ReadCloser, source string) {
				defer wg.Done()
				defer func() { _ = stream.Close() }()
				// A cancelled command context ends the stream; it is not a failure.
				if err := printLogStream(stream, source); err != nil && !isLogStreamCancellation(ctx, err) {
					sourceErr := fmt.Errorf("%s: %w", source, err)
					readMu.Lock()
					readErrors = append(readErrors, sourceErr)
					readMu.Unlock()
				}
			}(logs, source)
		}
	}
	wg.Wait()
	if readErr := stderrors.Join(readErrors...); readErr != nil {
		return errLogStreamRead(readErr)
	}
	if openErr != nil {
		return errLogStreamOpenSummary(openErr)
	}
	return nil
}

func isLogStreamCancellation(ctx context.Context, err error) bool {
	return errors.Is(err, ctx.Err()) || errors.Is(err, context.Cause(ctx))
}

func formatLogSource(podName, containerName string) string {
	return fmt.Sprintf("%s/%s", podName, containerName)
}

type cmdSystemLogsFlags struct {
	Follow bool          `json:"follow" validate:"boolean"`
	Tail   int           `json:"tail"`
	Since  time.Duration `json:"since"`
}

var systemLogsFlags cmdSystemLogsFlags

// allLogLines is the --tail value that prints every line.
const allLogLines = -1

// maxSinceSeconds is the most whole seconds that fit in a time.Duration.
// Kubernetes converts SinceSeconds back to one, so more would overflow.
const maxSinceSeconds = int64(math.MaxInt64 / time.Second)

// validateLogsFlags rejects --tail and --since values that cannot limit the
// logs. sinceSet tells an explicit --since 0s, which is an error, from an unset
// flag, which means no time limit.
func validateLogsFlags(flags cmdSystemLogsFlags, sinceSet bool) error {
	if flags.Tail < allLogLines {
		return utils.ErrFlagsInvalid(fmt.Errorf("Invalid value for --tail '%d': must be 0 or more, or %d for all lines", flags.Tail, allLogLines))
	}
	if sinceSet && flags.Since <= 0 {
		return utils.ErrFlagsInvalid(fmt.Errorf("Invalid value for --since '%s': must be a duration greater than 0, such as 30s, 10m or 1h", flags.Since))
	}
	return nil
}

// tailLines returns the line limit per container, or nil for all lines.
func (f cmdSystemLogsFlags) tailLines() *int64 {
	if f.Tail < 0 {
		return nil
	}
	lines := int64(f.Tail)
	return &lines
}

// composeLogsOptions returns the options for reading logs on Docker.
func composeLogsOptions(flags cmdSystemLogsFlags) utils.LogsOptions {
	return utils.LogsOptions{
		Follow: flags.Follow,
		Tail:   flags.tailLines(),
		Since:  flags.Since,
	}
}

// podLogOptions returns the options for reading a container's logs on Kubernetes.
func podLogOptions(containerName string, flags cmdSystemLogsFlags) *apiCorev1.PodLogOptions {
	opts := &apiCorev1.PodLogOptions{
		Container: containerName,
		Follow:    flags.Follow,
		TailLines: flags.tailLines(),
	}
	if flags.Since > 0 {
		// The API takes whole seconds. Round up so that 500ms does not become 0.
		seconds := int64(flags.Since / time.Second)
		if flags.Since%time.Second > 0 && seconds < maxSinceSeconds {
			seconds++
		}
		opts.SinceSeconds = &seconds
	}
	return opts
}

// logsCmd represents the logs command
var logsCmd = &cobra.Command{
	Use:   "logs [component...]",
	Short: "Print logs",
	Long: `Print existing Meshery logs. Use --follow to continue streaming new log entries.

Pass a component name to print only that component's logs.
If a component name matches multiple Kubernetes pods, use the full pod name.

On Kubernetes, a container whose logs cannot be opened, such as one that is still waiting to start, does not hide the logs of the others.
With --follow on Kubernetes, healthy streams continue after another stream fails to open or read.
When active streams end, the command reports all read errors with their pod/container names.
Open errors are reported as they occur. If only opens failed, the command exits with a summary.
Press Ctrl-C to cancel log requests while they are opening or streaming. The command exits successfully after a clean end or request cancellation if no stream failed.
Kubernetes credential helpers run outside request cancellation. If a helper fails during an interrupt, the command reports the open error.

Use --tail to limit the number of existing lines and --since to print only recent logs.
The --tail limit applies to each container, not to the whole output.
The --since limit works in whole seconds, so it can also print lines up to a second older.`,
	Args: cobra.ArbitraryArgs,
	Example: `
// Print existing Meshery logs
mesheryctl system logs

// Continue streaming new log entries (works with components also)
mesheryctl system logs --follow

// Print existing logs for the named component, for example on a default Docker installation
mesheryctl system logs meshery

// Print the last 100 lines of each container
mesheryctl system logs --tail 100

// Print the logs of the last 10 minutes
mesheryctl system logs --since 10m

// Print the last 100 lines of each container from the last 10 minutes
mesheryctl system logs --tail 100 --since 10m

// Print the last 20 lines of the named component, then continue streaming new log entries
mesheryctl system logs --tail 20 --follow meshery
	`,
	PreRunE: func(cmd *cobra.Command, args []string) error {

		if err := mesheryctlflags.ValidateCmdFlags(cmd, &systemLogsFlags); err != nil {
			return err
		}
		if err := validateLogsFlags(systemLogsFlags, cmd.Flags().Changed("since")); err != nil {
			return err
		}
		//Check prerequisite
		hcOptions := &HealthCheckOptions{
			IsPreRunE:  true,
			PrintLogs:  false,
			Subcommand: cmd.Name(),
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
				return ErrSetCurrentContext(err)
			}
		}

		currCtx, err := mctlCfg.GetCurrentContext()
		if err != nil {
			return ErrGetCurrentContext(err)
		}

		currPlatform := currCtx.GetPlatform()
		if err := validatePlatform(currPlatform); err != nil {
			return err
		}

		// switch statement for multiple platform
		switch currPlatform {
		case platformDocker:
			ok, err := utils.AreMesheryComponentsRunning(currPlatform)
			if err != nil {
				return err
			}
			if !ok {
				return utils.ErrMesheryServerNotRunning(currPlatform)
			}
			utils.Log.Info("Starting Meshery logging...")

			if _, err := os.Stat(utils.DockerComposeFile); os.IsNotExist(err) {
				return utils.ErrDockerComposeFileMissing(err)
			}

			// Use compose library instead of exec.Command
			composeClient, err := utils.NewComposeClient()
			if err != nil {
				return utils.ErrDockerComposeClient(err)
			}

			if err := composeClient.Logs(cmd.Context(), utils.DockerComposeFile, composeLogsOptions(systemLogsFlags), os.Stdout, args...); err != nil {
				return errors.Wrap(err, utils.SystemError("failed to get logs"))
			}
		case platformKubernetes:
			// if the platform is kubernetes, use kubernetes go-client to
			// display pod status in the MesheryNamespace

			ok, err := utils.AreMesheryComponentsRunning(currPlatform)
			if err != nil {
				return err
			}
			if !ok {
				return utils.ErrMesheryServerNotRunning(currPlatform)
			}

			// create an kubernetes client
			client, err := meshkitkube.New([]byte(""))

			if err != nil {
				return err
			}

			// Get and display current context
			currentContext, err := utils.GetCurrentK8sContext(client)
			if err != nil {
				utils.Log.Warn(err)
			} else {
				utils.Log.Info("Using Kubernetes context: ", currentContext)
			}

			// List the pods in the MesheryNamespace
			podList, err := utils.GetPodList(client, utils.MesheryNamespace)
			if err != nil {
				return err
			}

			availablePods := podList.Items

			requiredPodsMap := make(map[string]string)

			// If the user specified logs from any particular pods, then show only that
			if len(args) > 0 {
				// Get the actual pod names even when the user specifes incomplete pod names
				requiredPodsMap, err = utils.GetRequiredPods(args, availablePods)
				// error when the specified pod is invalid
				if err != nil {
					return err
				}
			}

			utils.Log.Info("Starting Meshery logging...")
			streamCtx := cmd.Context()
			if systemLogsFlags.Follow {
				var stop context.CancelFunc
				streamCtx, stop = interruptibleContext(streamCtx)
				defer stop()
			}

			// List all the pods similar to kubectl get pods -n MesheryNamespace
			var pods []apiCorev1.Pod
			for _, pod := range podList.Items {
				// Only print the logs from the required pods
				if len(requiredPodsMap) > 0 {
					if _, ok := requiredPodsMap[pod.GetName()]; !ok {
						continue
					}
				}
				pods = append(pods, pod)
			}

			return printPodLogs(streamCtx, client.KubeClient, pods, systemLogsFlags)
		}
		return nil
	},
}

func init() {
	logsCmd.Flags().BoolVarP(&systemLogsFlags.Follow, "follow", "f", false, "(Optional) Follow the stream of the Meshery's logs. Defaults to false.")
	logsCmd.Flags().IntVar(&systemLogsFlags.Tail, "tail", allLogLines, "(Optional) Number of most recent log lines to print per container. Use 0 for no existing lines and -1 for all lines.")
	logsCmd.Flags().DurationVar(&systemLogsFlags.Since, "since", 0, "(Optional) Print only logs newer than this duration, such as 30s, 10m or 1h. Defaults to no time limit.")
}
