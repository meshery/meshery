package utils

import (
	"context"
	"fmt"
	"net/http"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	meshkitkube "github.com/meshery/meshkit/utils/kubernetes"
	"github.com/pkg/errors"

	"github.com/docker/docker/api/types/container"
	appsv1 "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/apimachinery/pkg/version"
	"k8s.io/client-go/kubernetes"
)

var (
	minAPIVersion        = [3]int{1, 12, 0}
	minKubectlVersion    = minAPIVersion
	newComposeClientFunc = NewComposeClient
	newKubeClientFunc    = func() (*meshkitkube.Client, error) { return meshkitkube.New([]byte("")) }
)

// GetK8sVersionInfo returns version.Info for the Kubernetes cluster.
func GetK8sVersionInfo() (*version.Info, error) {
	// create an kubernetes client
	client, err := meshkitkube.New([]byte(""))
	if err != nil {
		return nil, err
	}

	version, err := client.KubeClient.Discovery().ServerVersion()
	if err != nil {
		return nil, Errk8sVersionInfo(err)
	}

	return version, nil
}

func CheckK8sVersion(versionInfo *version.Info) error {
	if versionInfo == nil {
		return ErrK8sInvalidVersionFormat(fmt.Errorf("kubernetes version info is nil"))
	}

	apiVersion, err := getK8sVersion(versionInfo.String())
	if err != nil {
		return err
	}

	if !isCompatibleVersion(minAPIVersion, apiVersion) {
		return fmt.Errorf("kubernetes is on version [%d.%d.%d], but version [%d.%d.%d] or more recent is required",
			apiVersion[0], apiVersion[1], apiVersion[2],
			minAPIVersion[0], minAPIVersion[1], minAPIVersion[2])
	}

	return nil
}

func getK8sVersion(versionString string) ([3]int, error) {
	var version [3]int
	revisionSeparator := regexp.MustCompile("[^0-9.]")

	justTheVersionString := strings.TrimPrefix(versionString, "v")
	justTheMajorMinorRevisionNumbers := revisionSeparator.Split(justTheVersionString, -1)[0]
	split := strings.Split(justTheMajorMinorRevisionNumbers, ".")

	if len(split) < 3 {
		return version, ErrK8sInvalidVersionFormat(fmt.Errorf("unknown version string format [%s]", versionString))
	}

	for i := 0; i < 3; i++ {
		v, err := strconv.Atoi(strings.TrimSpace(split[i]))
		if err != nil {
			return version, ErrK8sInvalidVersionFormat(fmt.Errorf("unknown version string format [%s]", versionString))
		}
		version[i] = v
	}

	return version, nil
}

// CheckKubectlVersion validates whether the installed kubectl version is
// running a minimum kubectl version.
func CheckKubectlVersion() error {
	// --client reads only the local binary. Without it kubectl also asks the cluster for
	// its version and exits non-zero when the cluster is unreachable, after printing the
	// client version.
	cmd := exec.Command("kubectl", "version", "--client")
	bytes, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("kubectl version --client: %w", err)
	}

	clientVersion := fmt.Sprintf("%s\n", bytes)
	kubectlVersion, err := parseKubectlShortVersion(clientVersion)
	if err != nil {
		return err
	}

	if !isCompatibleVersion(minKubectlVersion, kubectlVersion) {
		return fmt.Errorf("kubectl is on version [%d.%d.%d], but version [%d.%d.%d] or more recent is required",
			kubectlVersion[0], kubectlVersion[1], kubectlVersion[2],
			minKubectlVersion[0], minKubectlVersion[1], minKubectlVersion[2])
	}

	return nil
}

func isCompatibleVersion(minimalRequirementVersion [3]int, actualVersion [3]int) bool {
	if minimalRequirementVersion[0] < actualVersion[0] {
		return true
	}

	if (minimalRequirementVersion[0] == actualVersion[0]) && minimalRequirementVersion[1] < actualVersion[1] {
		return true
	}

	if (minimalRequirementVersion[0] == actualVersion[0]) && (minimalRequirementVersion[1] == actualVersion[1]) && (minimalRequirementVersion[2] <= actualVersion[2]) {
		return true
	}

	return false
}

var semVer = regexp.MustCompile(`(v[0-9]+\.[0-9]+\.[0-9]+)`)

func parseKubectlShortVersion(version string) ([3]int, error) {
	versionString := semVer.FindString(version)
	return getK8sVersion(versionString)
}

// IsMesheryRunning checks if the meshery server of the given context is up and running
func IsMesheryRunning(currCtx *config.Context) (bool, error) {
	return IsMesheryRunningContext(context.Background(), currCtx)
}

// IsMesheryRunningContext is IsMesheryRunning with a caller-supplied context
// bounding the version request, which also carries its own timeout so an
// endpoint that accepts a connection but never answers cannot hang the check.
func IsMesheryRunningContext(ctx context.Context, currCtx *config.Context) (bool, error) {
	currPlatform := currCtx.GetPlatform()
	urlTest := currCtx.GetEndpoint() + "/api/system/version"

	// Checking if Meshery is running with the URL obtained
	req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, urlTest, nil)
	var resp *http.Response
	var err error
	if reqErr != nil {
		err = reqErr
	} else {
		client := *http.DefaultClient
		client.Timeout = providerInfoTimeout
		resp, err = client.Do(req)
	}
	if err != nil {
		Log.Infof("Meshery endpoint from current context is not reachable using the URL: %s\n", urlTest)
		Log.Debugf("Error while reaching Meshery endpoint: %v\n", err)
		Log.Infof("Checking if Meshery is running using the platform: %s\n", currPlatform)
	}

	if resp != nil {
		SafeClose(resp.Body)
		if resp.StatusCode == 200 {
			return true, nil
		}
	}

	// If not, use the platforms to check if Meshery is running or not
	switch currPlatform {
	case "docker":
		{
			// Use compose library instead of exec.Command
			composeClient, err := newComposeClientFunc()
			if err != nil {
				return false, ErrMesheryServerNotRunning(currPlatform)
			}
			running, err := composeClient.IsMesheryRunning(ctx, DockerComposeFile)
			if err != nil {
				return false, errors.Wrap(err, " required dependency, docker-compose, is not present or docker is not available. Please run `mesheryctl system check --preflight` to verify system readiness")
			}
			return running, nil
		}
	case "kubernetes":
		{
			client, err := newKubeClientFunc()
			if err != nil {
				return false, ErrMesheryServerNotRunning(currPlatform)
			}

			// podInterface := client.KubeClient.CoreV1().Pods(MesheryNamespace)
			deploymentInterface := client.KubeClient.AppsV1().Deployments(MesheryNamespace)
			// podList, err := podInterface.List(context.TODO(), v1.ListOptions{})
			deploymentList, err := deploymentInterface.List(ctx, metav1.ListOptions{})
			if err != nil {
				return false, err
			}
			for _, deployment := range deploymentList.Items {
				if deployment.GetName() == "meshery" {
					return true, nil
				}
			}

			return false, err
		}
	}

	return false, nil
}

// AreMesheryComponentsRunning checks if the meshery containers are up and running
func AreMesheryComponentsRunning(currPlatform string) (bool, error) {
	// If not, use the platforms to check if Meshery is running or not
	switch currPlatform {
	case "docker":
		{
			// Use compose library instead of exec.Command
			composeClient, err := NewComposeClient()
			if err != nil {
				return false, ErrMesheryServerNotRunning(currPlatform)
			}
			containers, err := composeClient.Ps(context.Background(), DockerComposeFile)
			if err != nil {
				return false, errors.Wrap(err, " required dependency, docker-compose, is not present or docker is not available. Please run `mesheryctl system check --preflight` to verify system readiness")
			}

			// containers will be empty slice if meshery is spun up using the
			// meshery/docker-extension-meshery extension in docker desktop.
			if len(containers) != 0 {
				return ContainsMesheryContainer(containers), nil
			}

			dockerCliClient := composeClient.cli.Client()
			listOptionFilters := map[string]string{
				"name":  "meshery",
				"label": "com.docker.compose.project",
			}
			containersSummary, err := dockerCliClient.ContainerList(context.Background(), container.ListOptions{All: true, Filters: setContainerListOptionsFilter(listOptionFilters)})
			if err != nil {
				return false, err
			}
			containers = convertToComposeSummaries(containersSummary)
			return ContainsMesheryContainer(containers), nil
		}
	case "kubernetes":
		{
			client, err := meshkitkube.New([]byte(""))
			if err != nil {
				return false, ErrMesheryServerNotRunning(currPlatform)
			}

			deploymentInterface := client.KubeClient.AppsV1().Deployments(MesheryNamespace)
			deploymentList, err := deploymentInterface.List(context.TODO(), metav1.ListOptions{})
			if err != nil {
				return false, err
			}
			for _, deployment := range deploymentList.Items {
				if strings.Contains(string(deployment.GetName()), "meshery") {
					return true, nil
				}
			}

			return false, err
		}
	}

	return false, nil
}

// AreAllPodsRunning checks if all the deployment pods under kubernetes are running
func AreAllPodsRunning() (bool, error) {
	// create an kubernetes client
	client, err := meshkitkube.New([]byte(""))
	if err != nil {
		return false, err
	}

	// List the pods in the MesheryNamespace
	podList, err := GetPodList(client, MesheryNamespace)
	if err != nil {
		return false, err
	}

	// List all the pods similar to kubectl get pods -n MesheryNamespace
	for _, pod := range podList.Items {
		// Check the status of each of the pods
		if pod.Status.Phase != "Running" {
			return false, nil
		}
	}
	return true, nil
}

// CheckMesheryNsDelete waits for Meshery namespace to be deleted, returns (done, error)
func CheckMesheryNsDelete() (bool, error) {
	client, err := meshkitkube.New([]byte(""))
	if err != nil {
		return false, err
	}

	if err := WaitForNamespaceDeleted(client, MesheryNamespace, 300); err != nil {
		return false, err
	}

	return true, nil
}

// return a condition function that indicates whether the given pod is
// currently running
func isPodRunning(c *meshkitkube.Client, podName, namespace string) wait.ConditionFunc {
	return func() (bool, error) {
		pod, err := c.KubeClient.CoreV1().Pods(namespace).Get(context.TODO(), podName, metav1.GetOptions{})
		if err != nil {
			return false, err
		}

		switch pod.Status.Phase {
		case v1.PodRunning:
			return true, nil
		case v1.PodFailed, v1.PodSucceeded:
			return false, fmt.Errorf("%s failed to start or never reached Running state", podName)
		}
		return false, nil
	}
}

// Poll up to timeout seconds for pod to enter running state.
// Returns an error if the pod never enters the running state.
func pollForPodRunning(c *meshkitkube.Client, namespace, podName string, timeout time.Duration) error {
	// return wait.PollImmediate(time.Second, timeout, isPodRunning(c, podName, namespace))
	return wait.PollUntilContextTimeout(context.Background(), time.Second, timeout, true, func(ctx context.Context) (done bool, err error) {
		conditionFunc := isPodRunning(c, podName, namespace)
		return conditionFunc()
	})
}

// WaitForPodRunning waits up to timeout seconds for the pod matching desiredPod in namespace to enter running state.
// It returns an error if namespace has no pods, if desiredPod is not found among them, or if it does not reach running state in time.
func WaitForPodRunning(c *meshkitkube.Client, desiredPod, namespace string, timeout int) error {
	podList, err := GetPodList(c, namespace)
	if err != nil {
		return err
	}
	if len(podList.Items) == 0 {
		return ErrNoMesheryPodsFound(namespace)
	}
	var desiredPodName string
	for _, pod := range podList.Items {
		if GetCleanPodName(pod.Name) == desiredPod {
			desiredPodName = pod.Name
			break
		}
	}

	if desiredPodName == "" {
		return ErrMissingMesheryPod(desiredPod)
	}

	return pollForPodRunning(c, namespace, desiredPodName, time.Duration(timeout)*time.Second)
}

// WaitForDeploymentRollout waits up to timeout seconds for deploymentName in
// namespace to complete its rollout, verifying observed generation and replica
// counts rather than checking whether an arbitrary pod is Running. It fails
// early if Kubernetes reports ProgressDeadlineExceeded.
func WaitForDeploymentRollout(c *meshkitkube.Client, deploymentName, namespace string, timeout int) error {
	if c == nil || c.KubeClient == nil {
		return errors.New("kubernetes client is nil")
	}
	return waitForDeploymentRollout(context.Background(), c.KubeClient, deploymentName, namespace, time.Second, time.Duration(timeout)*time.Second)
}

func waitForDeploymentRollout(ctx context.Context, client kubernetes.Interface, deploymentName, namespace string, pollInterval, timeout time.Duration) error {
	if client == nil {
		return errors.New("kubernetes client is nil")
	}

	err := wait.PollUntilContextTimeout(ctx, pollInterval, timeout, true, func(pollCtx context.Context) (bool, error) {
		dep, err := client.AppsV1().Deployments(namespace).Get(pollCtx, deploymentName, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}

		if dep.Generation > dep.Status.ObservedGeneration {
			return false, nil
		}

		for _, cond := range dep.Status.Conditions {
			if cond.Type == appsv1.DeploymentProgressing && cond.Status == v1.ConditionFalse && cond.Reason == "ProgressDeadlineExceeded" {
				return false, fmt.Errorf("deployment %q in namespace %q exceeded its progress deadline: %s", deploymentName, namespace, cond.Message)
			}
		}

		desired := int32(1)
		if dep.Spec.Replicas != nil {
			desired = *dep.Spec.Replicas
		}

		if dep.Status.UpdatedReplicas < desired || dep.Status.Replicas > dep.Status.UpdatedReplicas || dep.Status.AvailableReplicas < desired || dep.Status.ReadyReplicas < desired {
			return false, nil
		}

		return true, nil
	})
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("timed out waiting for deployment %q rollout in namespace %q: %w", deploymentName, namespace, err)
	}
	return err
}

// Returns condition function to indicate that the `namespace` does not exist anymore.
func isNamespaceDeleted(c *meshkitkube.Client, namespace string) wait.ConditionFunc {
	return func() (bool, error) {
		namespaces, err := c.KubeClient.CoreV1().Namespaces().List(context.TODO(), metav1.ListOptions{})
		if err != nil {
			return false, err
		}

		// Check if namespace exists in namespaces list
		for _, ns := range namespaces.Items {
			if ns.Name == namespace {
				return false, nil
			}
		}

		return true, nil
	}
}

// Poll up to timeout seconds every 5 seconds until the namespace no more exists.
func pollForNamespaceDeleted(c *meshkitkube.Client, namespace string, timeout time.Duration) error {
	// return wait.Poll(5*time.Second, timeout, isNamespaceDeleted(c, namespace))
	return wait.PollUntilContextTimeout(context.Background(), time.Second, timeout, false, func(ctx context.Context) (done bool, err error) {
		conditionFunc := isNamespaceDeleted(c, namespace)
		return conditionFunc()
	})
}

// WaitForNamespaceDeleted waits up to timeout seconds for `namespace` to be deleted.
func WaitForNamespaceDeleted(c *meshkitkube.Client, namespace string, timeout int) error {
	return pollForNamespaceDeleted(c, namespace, time.Duration(timeout)*time.Second)
}
