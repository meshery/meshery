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

package utils

import (
	"context"
	"fmt"
	"io"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/compose-spec/compose-go/v2/cli"
	"github.com/compose-spec/compose-go/v2/types"
	dockerCmd "github.com/docker/cli/cli/command"
	cliflags "github.com/docker/cli/cli/flags"
	"github.com/docker/compose/v2/pkg/api"
	"github.com/docker/compose/v2/pkg/compose"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/filters"
	"k8s.io/client-go/util/homedir"
)

// ComposeClient is a wrapper around the docker compose library
type ComposeClient struct {
	service api.Compose
	cli     *dockerCmd.DockerCli
}

// NewComposeClient creates a new ComposeClient instance
func NewComposeClient() (*ComposeClient, error) {
	// Create Docker CLI with combined streams going to discard
	dockerCli, err := dockerCmd.NewDockerCli(
		dockerCmd.WithCombinedStreams(io.Discard),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to create docker cli: %w", err)
	}

	// Initialize the Docker CLI with default options
	clientOpts := cliflags.NewClientOptions()
	err = dockerCli.Initialize(clientOpts)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize docker cli: %w", err)
	}

	// Create compose service
	service := compose.NewComposeService(dockerCli)

	return &ComposeClient{
		service: service,
		cli:     dockerCli,
	}, nil
}

// HostVolumes returns the volumes of a built-in service in a form Docker can
// mount on this machine. Only Windows needs a change, see windowsVolumes.
func HostVolumes(volumes []string) []string {
	if runtime.GOOS != "windows" {
		return volumes
	}
	return windowsVolumes(homedir.HomeDir(), volumes)
}

// windowsVolumes puts the home folder into volumes that start with $HOME.
// Windows normally does not set HOME, and compose then mounts an empty folder
// instead of the user's .kube folder. HostVolumes finds the home folder the way
// kubectl does. As on other systems, KUBECONFIG is not read.
//
// A volume with $HOME on both sides is left out. That is the .minikube mount: it
// repeats the host path because a minikube kubeconfig holds absolute certificate
// paths, but a Windows path cannot exist inside a Linux container and Docker
// refuses to start one with such a mount.
func windowsVolumes(home string, volumes []string) []string {
	// Not expected in practice: HomeDir falls back to USERPROFILE, and mesheryctl
	// exits at startup when that is not set (SetFileLocation). There is no folder
	// to put in, so the volumes stay as they are.
	if home == "" {
		return volumes
	}
	// compose reads a single $ as the start of a variable
	home = strings.ReplaceAll(home, "$", "$$")

	converted := make([]string, 0, len(volumes))
	for _, volume := range volumes {
		if path, ok := strings.CutPrefix(volume, "$HOME/"); ok {
			if strings.Contains(path, ":$HOME/") {
				continue
			}
			volume = home + "/" + path
		}
		converted = append(converted, volume)
	}
	return converted
}

// LoadProject loads a compose project from the given file path
func LoadProject(ctx context.Context, composefile string) (*types.Project, error) {
	projectOptions, err := cli.NewProjectOptions(
		[]string{composefile},
		cli.WithOsEnv,
		cli.WithDotEnv,
		cli.WithName("meshery"), // Explicitly set project name to match docker-compose behavior
	)
	if err != nil {
		return nil, fmt.Errorf("failed to create project options: %w", err)
	}

	project, err := cli.ProjectFromOptions(ctx, projectOptions)
	if err != nil {
		return nil, fmt.Errorf("failed to load project: %w", err)
	}

	for name, s := range project.Services {
		if s.CustomLabels == nil {
			s.CustomLabels = make(map[string]string)
		}
		s.CustomLabels[api.ProjectLabel] = project.Name
		s.CustomLabels[api.ServiceLabel] = name
		s.CustomLabels[api.VersionLabel] = api.ComposeVersion
		s.CustomLabels[api.WorkingDirLabel] = project.WorkingDir
		s.CustomLabels[api.ConfigFilesLabel] = strings.Join(project.ComposeFiles, ",")
		s.CustomLabels[api.OneoffLabel] = "False"
		project.Services[name] = s
	}

	return project, nil
}

// Up starts the containers defined in the compose file (equivalent to docker-compose up -d)
func (c *ComposeClient) Up(ctx context.Context, composefile string) error {
	project, err := LoadProject(ctx, composefile)
	if err != nil {
		return err
	}

	upOptions := api.UpOptions{
		Create: api.CreateOptions{
			RemoveOrphans: false,
			Recreate:      api.RecreateDiverged, // Recreate containers if config diverged
		},
		Start: api.StartOptions{
			Project: project, // Pass the project to avoid rebuilding from containers
			Attach:  nil,
		},
	}

	return c.service.Up(ctx, project, upOptions)
}

// Stop stops containers (equivalent to docker-compose stop)
func (c *ComposeClient) Stop(ctx context.Context, composefile string) error {
	project, err := LoadProject(ctx, composefile)
	if err != nil {
		return err
	}

	// With no containers there is nothing to stop, and compose-go has a data race
	// when Compose builds the project from an empty container list.
	containers, err := c.service.Ps(ctx, project.Name, api.PsOptions{All: true})
	if err != nil {
		return err
	}
	if len(containers) == 0 {
		return nil
	}

	stopOptions := api.StopOptions{}

	return c.service.Stop(ctx, project.Name, stopOptions)
}

// Down stops and removes containers (equivalent to docker-compose rm -f)
func (c *ComposeClient) Down(ctx context.Context, composefile string) error {
	project, err := LoadProject(ctx, composefile)
	if err != nil {
		return err
	}

	downOptions := api.DownOptions{
		RemoveOrphans: false,
	}

	return c.service.Down(ctx, project.Name, downOptions)
}

// Remove removes stopped containers (equivalent to docker-compose rm -f)
func (c *ComposeClient) Remove(ctx context.Context, composefile string) error {
	project, err := LoadProject(ctx, composefile)
	if err != nil {
		return err
	}

	removeOptions := api.RemoveOptions{
		Force: true,
	}

	return c.service.Remove(ctx, project.Name, removeOptions)
}

// Ps returns status of containers (equivalent to docker-compose ps)
func (c *ComposeClient) Ps(ctx context.Context, composefile string) ([]api.ContainerSummary, error) {
	project, err := LoadProject(ctx, composefile)
	if err != nil {
		return nil, err
	}

	psOptions := api.PsOptions{
		All: true,
	}

	return c.service.Ps(ctx, project.Name, psOptions)
}

// Pull pulls images for services (equivalent to docker-compose pull)
func (c *ComposeClient) Pull(ctx context.Context, composefile string) error {
	project, err := LoadProject(ctx, composefile)
	if err != nil {
		return err
	}

	pullOptions := api.PullOptions{}

	return c.service.Pull(ctx, project, pullOptions)
}

// LogConsumer implements the api.LogConsumer interface
type LogConsumer struct {
	Out io.Writer
	mu  sync.Mutex
}

// Log implements api.LogConsumer
func (l *LogConsumer) Log(containerName, message string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	_, _ = fmt.Fprintf(l.Out, "%s | %s\n", containerName, message)
}

// Err implements api.LogConsumer
func (l *LogConsumer) Err(containerName, message string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	_, _ = fmt.Fprintf(l.Out, "%s | %s\n", containerName, message)
}

// Status implements api.LogConsumer
func (l *LogConsumer) Status(containerName, msg string) {
	// Skip status messages
}

// Register implements api.LogConsumer
func (l *LogConsumer) Register(containerName string) {
	// Skip registration
}

// LogsOptions selects which logs ComposeClient.Logs prints. The zero value
// prints all existing logs.
type LogsOptions struct {
	Follow bool
	// Tail limits the existing lines printed per container; nil prints all of them.
	Tail *int64
	// Since prints only logs newer than this duration; 0 sets no time limit.
	Since time.Duration
}

// composeLogOptions converts opts to the options of the compose library, which
// takes Tail and Since as strings and treats an empty string as no limit.
func composeLogOptions(opts LogsOptions, services []string) api.LogOptions {
	logOptions := api.LogOptions{
		Follow:   opts.Follow,
		Services: services,
	}
	if opts.Tail != nil {
		logOptions.Tail = strconv.FormatInt(*opts.Tail, 10)
	}
	if opts.Since > 0 {
		logOptions.Since = opts.Since.String()
	}
	return logOptions
}

// Logs streams logs from containers (equivalent to docker-compose logs -f).
// When services are given, only their logs are streamed, and a service that
// isn't in the project is an error.
func (c *ComposeClient) Logs(ctx context.Context, composefile string, opts LogsOptions, out io.Writer, services ...string) error {
	project, err := LoadProject(ctx, composefile)
	if err != nil {
		return err
	}

	for _, service := range services {
		if _, ok := project.Services[service]; !ok {
			return fmt.Errorf("service %q specified, does not exist in the Meshery deployment; available services: %s",
				service, strings.Join(project.ServiceNames(), ", "))
		}
	}

	logConsumer := &LogConsumer{Out: out}

	return c.service.Logs(ctx, project.Name, logConsumer, composeLogOptions(opts, services))
}

// IsMesheryRunning checks if meshery containers are running using the compose library
func (c *ComposeClient) IsMesheryRunning(ctx context.Context, composefile string) (bool, error) {
	containers, err := c.Ps(ctx, composefile)
	if err != nil {
		return false, err
	}

	for _, container := range containers {
		if (container.Name == "meshery" || container.Service == "meshery") && container.State == "running" {
			return true, nil
		}
	}

	return false, nil
}

// GetPsOutput returns a formatted string of container status (similar to docker-compose ps output)
func (c *ComposeClient) GetPsOutput(ctx context.Context, composefile string) (string, error) {
	containers, err := c.Ps(ctx, composefile)
	if err != nil {
		return "", err
	}

	// If this is true then meshery is not spun up using:
	// `mesheryctl system start -p docker`. So check for meshery extension in
	// docker desktop.
	if len(containers) == 0 {
		dockerClient := c.cli.Client()
		listOptionFilters := map[string]string{
			"name":  "meshery",
			"label": "com.docker.compose.project",
		}
		containersSummary, err := dockerClient.ContainerList(context.Background(), container.ListOptions{All: true, Filters: setContainerListOptionsFilter(listOptionFilters)})
		if err != nil {
			return "", err
		}
		containers = convertToComposeSummaries(containersSummary)

		// If this is true then meshery extension is not installed or running.
		if len(containers) == 0 {
			return "", nil
		}
	}

	output := "NAME\tIMAGE\tCOMMAND\tSERVICE\tCREATED\tSTATUS\tPORTS\n"
	for _, container := range containers {
		ports := ""
		for _, p := range container.Publishers {
			if ports != "" {
				ports += ", "
			}
			ports += fmt.Sprintf("%s:%d->%d/%s", p.URL, p.PublishedPort, p.TargetPort, p.Protocol)
		}
		// Convert Unix timestamp to time.Time for formatting
		createdTime := time.Unix(container.Created, 0)
		output += fmt.Sprintf("%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			container.Name,
			container.Image,
			container.Command,
			container.Service,
			createdTime.Format(time.RFC3339),
			container.State,
			ports,
		)
	}

	return output, nil
}

// ContainsMesheryContainer checks if the containers include any meshery-related container
func ContainsMesheryContainer(containers []api.ContainerSummary) bool {
	for _, container := range containers {
		if strings.Contains(container.Name, "meshery") || strings.Contains(container.Service, "meshery") {
			return true
		}
	}
	return false
}

// convertToComposeSummaries takes []container.Sumamry type and returns
// a []api.ContainerSummary.
func convertToComposeSummaries(containersSummary []container.Summary) []api.ContainerSummary {
	containerSummaries := make([]api.ContainerSummary, 0, len(containersSummary))

	for _, containerSummary := range containersSummary {
		ports := append([]container.Port(nil), containerSummary.Ports...)
		sort.Slice(ports, func(i, j int) bool { return ports[i].PrivatePort < ports[j].PrivatePort })

		publishers := make(api.PortPublishers, 0, len(ports))
		for _, port := range ports {
			publishers = append(publishers, api.PortPublisher{
				URL:           port.IP,
				TargetPort:    int(port.PrivatePort),
				PublishedPort: int(port.PublicPort),
				Protocol:      port.Type,
			})
		}

		containerSummaries = append(containerSummaries, api.ContainerSummary{
			Name:       canonicalContainerName(containerSummary),
			Image:      containerSummary.Image,
			Command:    containerSummary.Command,
			Service:    containerSummary.Labels[api.ServiceLabel],
			Created:    containerSummary.Created,
			State:      string(containerSummary.State),
			Publishers: publishers,
		})
	}

	return containerSummaries
}

// canonicalContainerName resolves a human-readable identifier for a container.
// It prioritizes a "canonical" name (a single-level name starting with a slash),
// then falls back to the first available name with the prefix trimmed.
// If no names are present, it returns a 12-character short ID or the full ID
// if the ID is shorter than 12 characters.
func canonicalContainerName(containerSummary container.Summary) string {
	if len(containerSummary.Names) == 0 {
		if len(containerSummary.ID) > 12 {
			return containerSummary.ID[:12]
		}
		return containerSummary.ID
	}
	for _, name := range containerSummary.Names {
		if strings.LastIndex(name, "/") == 0 {
			return name[1:]
		}
	}
	return strings.TrimPrefix(containerSummary.Names[0], "/")
}

// setContainerListOptionsFilter sets filters used in container.ListOptions{}
func setContainerListOptionsFilter(filterMap map[string]string) filters.Args {
	filterArgs := filters.NewArgs()
	for key, value := range filterMap {
		filterArgs.Add(key, value)
	}
	return filterArgs
}
