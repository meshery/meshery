package helpers

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/image"
	"github.com/docker/docker/api/types/network"
	"github.com/docker/docker/client"
	"github.com/docker/go-connections/nat"
	"github.com/meshery/meshery/server/helpers/utils"
	"github.com/meshery/meshery/server/models"
	meshkitkube "github.com/meshery/meshkit/utils/kubernetes"
	"helm.sh/helm/v3/pkg/storage"
	"helm.sh/helm/v3/pkg/storage/driver"
)

// AdaptersTracker is used to hold the list of known adapters
type AdaptersTracker struct {
	adapters     map[string]models.Adapter
	adaptersLock *sync.Mutex
}

// NewAdaptersTracker returns an instance of AdaptersTracker
func NewAdaptersTracker(adapterURLs []string) *AdaptersTracker {
	initialAdapters := map[string]models.Adapter{}
	for _, u := range adapterURLs {
		loc := NormalizeAdapterLocation(u)
		initialAdapters[loc] = models.Adapter{
			Location: loc,
		}
	}
	a := &AdaptersTracker{
		adapters:     initialAdapters,
		adaptersLock: &sync.Mutex{},
	}

	return a
}

// AddAdapter is used to add new adapters to the collection
func (a *AdaptersTracker) AddAdapter(_ context.Context, adapter models.Adapter) {
	target, bare := trackerLocations(adapter)
	adapter.Location = target
	a.adaptersLock.Lock()
	defer a.adaptersLock.Unlock()
	// Replace any bare startup entry with the reachable Docker alias.
	if bare != "" {
		delete(a.adapters, bare)
	}
	a.adapters[adapter.Location] = adapter
}

// RemoveAdapter is used to remove existing adapters from the collection
func (a *AdaptersTracker) RemoveAdapter(_ context.Context, adapter models.Adapter) {
	target, bare := trackerLocations(adapter)
	a.adaptersLock.Lock()
	defer a.adaptersLock.Unlock()
	delete(a.adapters, target)
	if bare != "" {
		delete(a.adapters, bare)
	}
}

// GetAdapters returns the list of existing adapters
func (a *AdaptersTracker) GetAdapters(_ context.Context) []models.Adapter {
	a.adaptersLock.Lock()
	defer a.adaptersLock.Unlock()

	ad := make([]models.Adapter, 0)
	for _, x := range a.adapters {
		ad = append(ad, x)
	}
	return ad
}

// parseAdapterLocation parses and validates an adapter location such as
// "meshery-istio:10000", "[::1]:10000", or "http://meshery-istio:10000",
// returning the canonical "host:port" address and normalized decimal port.
// Only HTTP and HTTPS schemes are accepted for URL authority extraction;
// non-HTTP(S) gRPC resolver targets (such as dns://...) are rejected here.
func parseAdapterLocation(location string) (string, string, error) {
	loc := strings.TrimSpace(location)
	if loc == "" {
		return "", "", fmt.Errorf("adapter location is empty")
	}

	hostPort := loc
	if strings.Contains(loc, "://") {
		u, err := url.Parse(loc)
		if err != nil || u.Host == "" {
			return "", "", fmt.Errorf("invalid adapter location %q", location)
		}
		if !strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https") {
			return "", "", fmt.Errorf("unsupported adapter location scheme %q in %q", u.Scheme, location)
		}
		hostPort = u.Host
	}

	host, port, err := net.SplitHostPort(hostPort)
	if err != nil {
		return "", "", fmt.Errorf("invalid adapter location %q: %w", location, err)
	}
	host = strings.TrimSpace(host)
	if host == "" {
		return "", "", fmt.Errorf("adapter location %q is missing host", location)
	}
	portNum, err := strconv.Atoi(port)
	if err != nil || portNum < 1 || portNum > 65535 {
		return "", "", fmt.Errorf("invalid adapter port %q in location %q", port, location)
	}
	normalizedPort := strconv.Itoa(portNum)
	return net.JoinHostPort(host, normalizedPort), normalizedPort, nil
}

// CanonicalizeAdapterLocation validates and normalizes an adapter location.
// HTTP/HTTPS URLs and host:port locations are canonicalized to host:port with
// a validated port (1-65535). Non-HTTP(S) gRPC resolver targets (such as
// dns://...) are trimmed and preserved verbatim if non-empty.
func CanonicalizeAdapterLocation(location string) (string, error) {
	loc := strings.TrimSpace(location)
	if loc == "" {
		return "", fmt.Errorf("adapter location is empty")
	}
	if strings.Contains(loc, "://") {
		u, err := url.Parse(loc)
		if err != nil || u.Host == "" {
			return "", fmt.Errorf("invalid adapter location %q", location)
		}
		if !strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https") {
			return loc, nil
		}
	}
	canonical, _, err := parseAdapterLocation(loc)
	if err != nil {
		return "", err
	}
	return canonical, nil
}

func canonicalBarePort(location string) (string, bool) {
	port, err := strconv.ParseUint(strings.TrimSpace(location), 10, 16)
	if err != nil || port == 0 {
		return "", false
	}
	return strconv.FormatUint(port, 10), true
}

// A bare port alone is not a dialable address. Named Docker adapters use
// their network alias, while startup entries may not yet have a name.
func trackerLocations(adapter models.Adapter) (target, bare string) {
	location := NormalizeAdapterLocation(adapter.Location)
	name := strings.TrimSpace(adapter.Name)
	if name != "" {
		if port, ok := canonicalBarePort(location); ok {
			return net.JoinHostPort(name, port), port
		}
		if host, port, err := net.SplitHostPort(location); err == nil && host == name {
			if port, ok := canonicalBarePort(port); ok {
				return location, port
			}
		}
	}
	return location, ""
}

// NormalizeAdapterLocation returns the canonical location or bare port when valid,
// or the whitespace-trimmed input otherwise.
func NormalizeAdapterLocation(location string) string {
	if port, ok := canonicalBarePort(location); ok {
		return port
	}
	if canonical, err := CanonicalizeAdapterLocation(location); err == nil {
		return canonical
	}
	return strings.TrimSpace(location)
}

// parseDockerAdapterLocation also accepts the bare port defaults in models.Adapter.
// Keep host validation unchanged for other consumers of parseAdapterLocation.
func parseDockerAdapterLocation(location string) (string, string, error) {
	if port, ok := canonicalBarePort(location); ok {
		return port, port, nil
	}
	return parseAdapterLocation(location)
}

func extractAdapterPort(location string) (string, error) {
	_, port, err := parseDockerAdapterLocation(location)
	return port, err
}

// DeployAdapter deploys the adapter on the current platform (Docker or Kubernetes) and then adds it to the collection.
func (a *AdaptersTracker) DeployAdapter(ctx context.Context, adapter models.Adapter) error {
	return a.deployAdapter(ctx, adapter, utils.GetPlatform())
}

func (a *AdaptersTracker) deployAdapter(ctx context.Context, adapter models.Adapter, platform string) (err error) {
	adapter.Location = NormalizeAdapterLocation(adapter.Location)

	// Deploy to current platform
	switch platform {
	case "docker":
		canonicalLoc, portNum, err := parseDockerAdapterLocation(adapter.Location)
		if err != nil {
			return ErrDeployingAdapterInDocker(err)
		}
		adapter.Location = canonicalLoc
		cli, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
		if err != nil {
			return ErrDeployingAdapterInDocker(err)
		}
		defer func() {
			if closeErr := cli.Close(); err == nil && closeErr != nil {
				err = ErrDeployingAdapterInDocker(closeErr)
			}
		}()

		containers, err := cli.ContainerList(ctx, container.ListOptions{All: true})
		if err != nil {
			return ErrDeployingAdapterInDocker(err)
		}
		mesheryNetworkSettings := mesheryServerNetworkSettings(containers)

		adapterImage := "meshery/" + adapter.Name + ":stable-latest"

		resp, err := cli.ImagePull(ctx, adapterImage, image.PullOptions{})
		if err != nil {
			return ErrDeployingAdapterInDocker(err)
		}

		defer func() {
			if closeErr := resp.Close(); err == nil && closeErr != nil {
				err = ErrDeployingAdapterInDocker(closeErr)
			}
		}()
		_, err = io.ReadAll(resp)
		if err != nil {
			return ErrDeployingAdapterInDocker(err)
		}

		if mesheryNetworkSettings == nil {
			return ErrDeployingAdapterInDocker(fmt.Errorf("meshery network not found"))
		}

		nets, err := cli.NetworkList(ctx, network.ListOptions{})
		if err != nil {
			return ErrDeployingAdapterInDocker(err)
		}
		var targets []network.Summary
		for _, net := range nets {
			if _, ok := mesheryNetworkSettings.Networks[net.Name]; ok {
				targets = append(targets, net)
			}
		}
		if len(targets) == 0 {
			return ErrDeployingAdapterInDocker(fmt.Errorf("no matching network found for adapter %q", adapter.Location))
		}

		// Create one container on the first matching network, attach it to
		// the others, and start it once.
		primary := targets[0].Name
		port := nat.Port(portNum + "/tcp")
		adapterContainerCreatedBody, err := cli.ContainerCreate(ctx, &container.Config{
			Image: adapterImage,
			ExposedPorts: nat.PortSet{
				port: struct{}{},
			},
			Labels: map[string]string{"com.centurylinklabs.watchtower.enable": "true"},
		}, &container.HostConfig{
			NetworkMode: container.NetworkMode(primary),
			PortBindings: nat.PortMap{
				port: []nat.PortBinding{
					{
						HostIP:   "",
						HostPort: portNum,
					},
				},
			},
		}, &network.NetworkingConfig{
			EndpointsConfig: map[string]*network.EndpointSettings{
				primary: {
					Aliases: []string{adapter.Name},
				},
			},
		}, nil, adapter.Name+"-"+fmt.Sprint(time.Now().Unix()))
		if err != nil {
			return ErrDeployingAdapterInDocker(err)
		}
		removeCreated := func(cause error) error {
			if rmErr := cli.ContainerRemove(ctx, adapterContainerCreatedBody.ID, container.RemoveOptions{Force: true}); rmErr != nil {
				return ErrDeployingAdapterInDocker(fmt.Errorf("%w (removing container %s also failed: %v)", cause, adapterContainerCreatedBody.ID, rmErr))
			}
			return ErrDeployingAdapterInDocker(cause)
		}
		for _, net := range targets[1:] {
			if err := cli.NetworkConnect(ctx, net.ID, adapterContainerCreatedBody.ID, &network.EndpointSettings{
				Aliases: []string{adapter.Name},
			}); err != nil {
				return removeCreated(err)
			}
		}
		if err := cli.ContainerStart(ctx, adapterContainerCreatedBody.ID, container.StartOptions{}); err != nil {
			return removeCreated(err)
		}

	case "kubernetes":
		mesheryReleaseLock.Lock()
		defer mesheryReleaseLock.Unlock()
		if err := setAdapterInMesheryRelease(ctx, adapter.Name, true); err != nil {
			return ErrDeployingAdapterInK8s(err)
		}

	// switch to default case if the platform specified is not supported
	default:
		return ErrDeployingAdapterInUnknownPlatform(fmt.Errorf("the platform %s is not supported currently. The supported platforms are: Docker and Kubernetes", platform))
	}

	a.AddAdapter(ctx, adapter)
	return nil
}

// mesheryServerNetworkSettings returns the network settings of the Meshery
// Server container. Adapter images such as meshery/meshery-istio are not
// matched, and a running container is preferred over a stopped one.
func mesheryServerNetworkSettings(containers []container.Summary) *container.NetworkSettingsSummary {
	var stopped *container.NetworkSettingsSummary
	for _, c := range containers {
		if !isMesheryServerImage(c.Image) {
			continue
		}
		if c.State == container.StateRunning {
			return c.NetworkSettings
		}
		if stopped == nil {
			stopped = c.NetworkSettings
		}
	}
	return stopped
}

func isMesheryServerImage(img string) bool {
	if i := strings.Index(img, "@"); i >= 0 {
		img = img[:i]
	}
	if i := strings.LastIndex(img, ":"); i > strings.LastIndex(img, "/") {
		img = img[:i]
	}
	return img == "meshery/meshery" || strings.HasSuffix(img, "/meshery/meshery")
}

func hasTCPPublicPort(c container.Summary, portNum string) bool {
	for _, p := range c.Ports {
		if strings.EqualFold(p.Type, "tcp") && strconv.Itoa(int(p.PublicPort)) == portNum {
			return true
		}
	}
	return false
}

func matchesAdapterIdentity(c container.Summary, adapterName string) bool {
	name := strings.TrimSpace(adapterName)
	if name == "" {
		return false
	}

	for _, n := range c.Names {
		trimmed := strings.TrimPrefix(n, "/")
		if trimmed == name {
			return true
		}
		if suffix, ok := strings.CutPrefix(trimmed, name+"-"); ok && suffix != "" {
			if _, err := strconv.ParseUint(suffix, 10, 64); err == nil {
				return true
			}
		}
	}

	repo := c.Image
	if at := strings.Index(repo, "@"); at != -1 {
		repo = repo[:at]
	}
	if lastSlash := strings.LastIndex(repo, "/"); lastSlash != -1 {
		if colon := strings.Index(repo[lastSlash+1:], ":"); colon != -1 {
			repo = repo[:lastSlash+1+colon]
		}
	} else if colon := strings.Index(repo, ":"); colon != -1 {
		repo = repo[:colon]
	}
	if repo == "meshery/"+name || strings.HasSuffix(repo, "/meshery/"+name) {
		return true
	}

	if c.NetworkSettings != nil && matchesNetworkAliases(c.NetworkSettings.Networks, name) {
		return true
	}

	return false
}

func matchesNetworkAliases(networks map[string]*network.EndpointSettings, adapterName string) bool {
	name := strings.TrimSpace(adapterName)
	if name == "" {
		return false
	}
	for _, ep := range networks {
		if ep == nil {
			continue
		}
		for _, alias := range ep.Aliases {
			if alias == name {
				return true
			}
		}
	}
	return false
}

func findAdapterContainerID(containers []container.Summary, adapter models.Adapter, portNum string) (string, error) {
	if strings.TrimSpace(adapter.Name) == "" {
		return "", fmt.Errorf("adapter name is required to identify container for port %s", portNum)
	}
	for _, c := range containers {
		if matchesAdapterIdentity(c, adapter.Name) && hasTCPPublicPort(c, portNum) {
			return c.ID, nil
		}
	}
	return "", fmt.Errorf("no container found for adapter %q on TCP port %s", adapter.Name, portNum)
}

func findAdapterContainerIDWithInspect(
	ctx context.Context,
	containers []container.Summary,
	adapter models.Adapter,
	portNum string,
	inspectFn func(context.Context, string) (container.InspectResponse, error),
) (string, error) {
	if id, err := findAdapterContainerID(containers, adapter, portNum); err == nil {
		return id, nil
	} else if strings.TrimSpace(adapter.Name) == "" {
		return "", err
	}

	if inspectFn != nil {
		for _, c := range containers {
			if !hasTCPPublicPort(c, portNum) {
				continue
			}
			resp, err := inspectFn(ctx, c.ID)
			if err != nil || resp.NetworkSettings == nil {
				continue
			}
			if matchesNetworkAliases(resp.NetworkSettings.Networks, adapter.Name) {
				return c.ID, nil
			}
		}
	}

	return "", fmt.Errorf("no container found for adapter %q on TCP port %s", adapter.Name, portNum)
}

// UndeployAdapter undeploys the adapter from the current platform (Docker or Kubernetes) and then removes it from the collection.
func (a *AdaptersTracker) UndeployAdapter(ctx context.Context, adapter models.Adapter) error {
	return a.undeployAdapter(ctx, adapter, utils.GetPlatform())
}

func (a *AdaptersTracker) undeployAdapter(ctx context.Context, adapter models.Adapter, platform string) (err error) {
	adapter.Location = NormalizeAdapterLocation(adapter.Location)

	// Undeploy from current platform
	switch platform {
	case "docker":
		canonicalLoc, portNum, err := parseDockerAdapterLocation(adapter.Location)
		if err != nil {
			return ErrUnDeployingAdapterInDocker(err)
		}
		adapter.Location = canonicalLoc
		cli, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
		if err != nil {
			return ErrUnDeployingAdapterInDocker(err)
		}
		defer func() {
			if closeErr := cli.Close(); err == nil && closeErr != nil {
				err = ErrUnDeployingAdapterInDocker(closeErr)
			}
		}()

		containers, err := cli.ContainerList(ctx, container.ListOptions{})
		if err != nil {
			return ErrUnDeployingAdapterInDocker(err)
		}
		containerID, err := findAdapterContainerIDWithInspect(ctx, containers, adapter, portNum, func(ctx context.Context, id string) (container.InspectResponse, error) {
			return cli.ContainerInspect(ctx, id)
		})
		if err != nil {
			return ErrUnDeployingAdapterInDocker(err)
		}

		// Stop and remove the container
		err = cli.ContainerRemove(ctx, containerID, container.RemoveOptions{
			Force:         true,
			RemoveVolumes: true,
		})
		if err != nil {
			return ErrUnDeployingAdapterInDocker(err)
		}

	case "kubernetes":
		mesheryReleaseLock.Lock()
		defer mesheryReleaseLock.Unlock()
		if err := setAdapterInMesheryRelease(ctx, adapter.Name, false); err != nil {
			return ErrUnDeployingAdapterInK8s(err)
		}

	// switch to default case if the platform specified is not supported
	default:
		return ErrUnDeployingAdapterInUnknownPlatform(fmt.Errorf("the platform %s is not supported currently. The supported platforms are: Docker and Kubernetes", platform))
	}

	a.RemoveAdapter(ctx, adapter)
	return nil
}

const (
	mesheryReleaseName = "meshery"
	mesheryNamespace   = "meshery"
)

var (
	// chartRepository is a variable so that tests can replace it.
	chartRepository = utils.HelmChartURL

	// mesheryReleaseLock covers the release and the tracker update, so that concurrent
	// adapter changes can't undo each other or leave the two out of sync.
	mesheryReleaseLock sync.Mutex
)

// setAdapterInMesheryRelease enables or disables one adapter in the deployed Meshery release,
// keeping its other values and chart version. Callers must hold mesheryReleaseLock.
func setAdapterInMesheryRelease(ctx context.Context, name string, enabled bool) error {
	allContexts, ok := ctx.Value(models.AllKubeClusterKey).([]*models.K8sContext)
	if !ok || len(allContexts) == 0 {
		return fmt.Errorf("no context found")
	}
	var k8scontext models.K8sContext
	found := false
	for _, k8sctx := range allContexts {
		if k8sctx != nil && k8sctx.Name == "in-cluster" {
			k8scontext = *k8sctx
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("no in-cluster context found")
	}
	kubeclient, err := k8scontext.GenerateKubeHandler()
	if err != nil {
		return err
	}

	// Meshery's Helm installs use MeshKit's default driver, Secrets, as does ApplyHelmChart below.
	releases := storage.Init(driver.NewSecrets(kubeclient.KubeClient.CoreV1().Secrets(mesheryNamespace)))
	current, err := releases.Deployed(mesheryReleaseName)
	if err != nil {
		return fmt.Errorf("reading release %q from Helm's Secrets storage in namespace %q: %w", mesheryReleaseName, mesheryNamespace, err)
	}
	version := current.Chart.Metadata.Version

	// Helm silently ignores values for unknown subcharts.
	known := slices.ContainsFunc(models.ListAvailableAdapters, func(a models.Adapter) bool { return a.Name == name })
	if _, inChart := current.Chart.Values[name]; !known || !inChart {
		return fmt.Errorf("%q is not an adapter in the installed Meshery chart %s", name, version)
	}

	values := current.Config
	if values == nil {
		values = map[string]any{}
	}
	adapterValues, ok := values[name].(map[string]any)
	if !ok {
		if existing := values[name]; existing != nil {
			return fmt.Errorf("values for %q are %T, not a map; refusing to replace them", name, existing)
		}
		adapterValues = map[string]any{}
		values[name] = adapterValues
	}
	adapterValues["enabled"] = enabled

	// The chart is downloaded again because the stored release has no subcharts.
	return kubeclient.ApplyHelmChart(meshkitkube.ApplyHelmChartConfig{
		Namespace:   mesheryNamespace,
		ReleaseName: mesheryReleaseName,
		ChartLocation: meshkitkube.HelmChartLocation{
			Repository: chartRepository,
			Chart:      utils.HelmChartName,
			Version:    version,
		},
		OverrideValues: values,
		Action:         meshkitkube.UPGRADE,
	})
}
