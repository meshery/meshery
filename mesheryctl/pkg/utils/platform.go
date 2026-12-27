package utils

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/constants"

	"github.com/pkg/errors"
	log "github.com/sirupsen/logrus"
	"github.com/spf13/viper"
	"gopkg.in/yaml.v2"

	meshkitutils "github.com/meshery/meshkit/utils"
	meshkitkube "github.com/meshery/meshkit/utils/kubernetes"
	"github.com/meshery/meshkit/utils/walker"
	v1core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	utilerrors "k8s.io/apimachinery/pkg/util/errors"
	"k8s.io/client-go/kubernetes"
	typedappsv1 "k8s.io/client-go/kubernetes/typed/apps/v1"
	"k8s.io/client-go/tools/clientcmd"
)

var (
	// ManifestsFolder is where the Kubernetes manifests are stored
	ManifestsFolder    = "manifests"
	ReleaseTag         string
	githubBaseURL      = "https://api.github.com"
	platformHTTPClient = &http.Client{Timeout: 30 * time.Second}
)

type K8sCompose struct {
	APIVersion interface{} `yaml:"apiVersion,omitempty"`
	Kind       string      `yaml:"kind,omitempty"`
	Metadata   interface{} `yaml:"metadata,omitempty"`
	Spec       Spec        `yaml:"spec,omitempty"`
	Status     interface{} `yaml:"status,omitempty"`
}

type Spec struct {
	Replicas int         `yaml:"replicas,omitempty"`
	Selector interface{} `yaml:"selector,omitempty"`
	Strategy interface{} `yaml:"strategy,omitempty"`
	Template Template    `yaml:"template,omitempty"`
}

type Template struct {
	Metadata interface{}  `yaml:"metadata,omitempty"`
	Spec     TemplateSpec `yaml:"spec,omitempty"`
}

type TemplateSpec struct {
	ServiceAccount     string       `yaml:"serviceAccount,omitempty"`
	ServiceAccountName string       `yaml:"serviceAccountName,omitempty"`
	Containers         []Containers `yaml:"containers,omitempty"`
	RestartPolicy      string       `yaml:"restartPolicy,omitempty"`
}

type Containers struct {
	Env             interface{}      `yaml:"env,omitempty"`
	Image           string           `yaml:"image,omitempty"`
	ImagePullPolicy string           `yaml:"imagePullPolicy"`
	Name            string           `yaml:"name,omitempty"`
	Ports           []map[string]int `yaml:"ports,omitempty"`
	Resources       interface{}      `yaml:"resources,omitempty"`
}

type DockerCompose struct {
	Version  string             `yaml:"version,omitempty"`
	Services map[string]Service `yaml:"services,omitempty"`
	Volumes  Volumes            `yaml:"volumes,omitempty"`
}
type Service struct {
	Image       string   `yaml:"image,omitempty"`
	Labels      []string `yaml:"labels,omitempty"`
	Environment []string `yaml:"environment,omitempty"`
	Volumes     []string `yaml:"volumes,omitempty"`
	Ports       []string `yaml:"ports,omitempty"`
	Command     []string `yaml:"command,omitempty"`
}

type Volumes struct {
	MesheryConfig interface{} `yaml:"meshery-config,omitempty"`
}

type ManifestList struct {
	SHA       string     `json:"sha,omitempty"`
	URL       string     `json:"url,omitempty"`
	Tree      []Manifest `json:"tree,omitempty"`
	Truncated bool       `json:"truncated,omitempty"`
}

type Manifest struct {
	Path string      `json:"path,omitempty"`
	Mode string      `json:"mode,omitempty"`
	Typ  string      `json:"type,omitempty"`
	SHA  string      `json:"sha,omitempty"`
	Size json.Number `json:"size,omitempty"`
	URL  string      `json:"url,omitempty"`
}

// GetManifestTreeURL returns the manifest tree url based on version
func GetManifestTreeURL(version string) (string, error) {
	url := githubBaseURL + "/repos/" + constants.GetMesheryGitHubOrg() + "/" + constants.GetMesheryGitHubRepo() + "/git/trees/" + version + "?recursive=1"
	resp, err := platformHTTPClient.Get(url)
	if err != nil {
		return "", errors.Wrapf(err, "failed to make GET request to %s", url)
	}
	defer SafeClose(resp.Body)

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", errors.Wrap(err, "failed to read response body")
	}

	if resp.StatusCode != http.StatusOK {
		return "", ErrGitHubAPIResponse(resp.StatusCode, url, string(body))
	}

	var manLis ManifestList

	err = json.Unmarshal([]byte(body), &manLis)
	if err != nil {
		return "", errors.Wrap(err, "failed to read response body")
	}
	for i := range manLis.Tree {
		if manLis.Tree[i].Path == "install/deployment_yamls/k8s" {
			return manLis.Tree[i].URL, nil
		}
	}
	return "", errors.New("could not find path: install/deployment_yamls/k8s in the manifest tree")
}

// ListManifests lists the manifest files stored in GitHub
func ListManifests(url string) ([]Manifest, error) {
	resp, err := platformHTTPClient.Get(url)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to make GET request to %s", url)
	}
	defer SafeClose(resp.Body)

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, errors.Wrap(err, "failed to read response body")
	}

	if resp.StatusCode != http.StatusOK {
		return nil, ErrGitHubAPIResponse(resp.StatusCode, url, string(body))
	}

	var manLis ManifestList

	err = json.Unmarshal([]byte(body), &manLis)
	if err != nil {
		return nil, errors.Wrap(err, "failed to read response body")
	}

	return manLis.Tree, nil
}

// GetManifestURL returns the URLs for the manifest files
func GetManifestURL(manifest Manifest, rawManifestsURL string) string {
	var manifestURL string

	if manifest.Typ == "blob" {
		manifestURL = rawManifestsURL + manifest.Path
		return manifestURL
	}
	return ""
}

// DownloadManifests downloads all the Kubernetes manifest files
func DownloadManifests(manifestArr []Manifest, rawManifestsURL string) error {
	for _, manifest := range manifestArr {
		if manifestFile := GetManifestURL(manifest, rawManifestsURL); manifestFile != "" {
			// download the manifest files to ~/.meshery/manifests folder
			filepath := filepath.Join(MesheryFolder, ManifestsFolder, manifest.Path)
			if err := meshkitutils.DownloadFile(filepath, manifestFile); err != nil {
				return errors.Wrapf(err, "failed to download %s file from %s", filepath, manifestFile)
			}
		}
	}
	return nil
}

// DownloadOperatorManifest downloads the operator manifest files
func DownloadOperatorManifest() error {
	operatorFilepath := filepath.Join(MesheryFolder, ManifestsFolder, MesheryOperator)
	err := meshkitutils.DownloadFile(operatorFilepath, OperatorURL)
	if err != nil {
		return errors.Wrapf(err, "failed to download %s file from %s operator file", operatorFilepath, MesheryOperator)
	}

	brokerFilepath := filepath.Join(MesheryFolder, ManifestsFolder, MesheryOperatorBroker)
	err = meshkitutils.DownloadFile(brokerFilepath, BrokerURL)
	if err != nil {
		return errors.Wrapf(err, "failed to download %s file from %s operator file", brokerFilepath, MesheryOperatorBroker)
	}

	meshsyncFilepath := filepath.Join(MesheryFolder, ManifestsFolder, MesheryOperatorMeshsync)
	err = meshkitutils.DownloadFile(meshsyncFilepath, MeshsyncURL)
	if err != nil {
		return errors.Wrapf(err, "failed to download %s file from %s operator file", meshsyncFilepath, MesheryOperatorMeshsync)
	}

	return nil
}

// GetChannelAndVersion returns the Channel and Version given a context
func GetChannelAndVersion(currCtx *(config.Context)) (string, string, error) {
	var version, channel string
	version = currCtx.GetVersion()
	channel = currCtx.GetChannel()
	if version == "latest" {
		if channel == "edge" {
			version = "master"
		} else {
			versions, err := meshkitutils.GetLatestReleaseTagsSorted(constants.GetMesheryGitHubOrg(), constants.GetMesheryGitHubRepo())
			if err != nil {
				return "", "", err
			}
			if len(versions) == 0 {
				return "", "", fmt.Errorf("no versions found")
			}
			version = versions[len(versions)-1]
		}
	}
	return channel, version, nil
}

// splitImage returns the repository and tag of an image reference.
// The tag is empty when the image has no tag (including digest-only images).
func splitImage(image string) (repo, tag string) {
	if i := strings.Index(image, "@"); i >= 0 {
		image = image[:i]
	}
	if c := strings.LastIndex(image, ":"); c > strings.LastIndex(image, "/") {
		return image[:c], image[c+1:]
	}
	return image, ""
}

func GetDeploymentVersion(filePath string) (string, error) {
	// setting up config type to yaml files
	ViperCompose.SetConfigType("yaml")

	// setting up config file
	ViperCompose.SetConfigFile(filePath)
	err := ViperCompose.ReadInConfig()
	if err != nil {
		return "", fmt.Errorf("unable to read config %s | %s", MesheryDeployment, err)
	}

	compose := K8sCompose{}
	yamlFile, err := os.ReadFile(filePath)
	if err != nil {
		return "", err
	}

	// unmarshal the file into structs
	err = yaml.Unmarshal(yamlFile, &compose)
	if err != nil {
		return "", fmt.Errorf("unable to unmarshal config %s | %s", MesheryDeployment, err)
	}

	if len(compose.Spec.Template.Spec.Containers) == 0 {
		return "", errors.New("deployment spec contains no containers")
	}

	image := compose.Spec.Template.Spec.Containers[0].Image
	_, tag := splitImage(image)
	if tag == "" {
		return "", fmt.Errorf("invalid image format %q: missing tag", image)
	}
	if prefix, rest, found := strings.Cut(tag, "-"); found && (prefix == "stable" || prefix == "edge") {
		if rest == "" {
			return "", fmt.Errorf("invalid image format %q: empty version", image)
		}
		return rest, nil
	}

	return tag, nil
}

// CanUseCachedOperatorManifests returns an error if it is not possible to use cached operator manifests
func CanUseCachedOperatorManifests(_ *config.Context) error {
	if _, err := os.Stat(filepath.Join(MesheryFolder, ManifestsFolder, MesheryOperator)); os.IsNotExist(err) {
		return errors.New("operator manifest file does not exist")
	}

	if _, err := os.Stat(filepath.Join(MesheryFolder, ManifestsFolder, MesheryOperatorBroker)); os.IsNotExist(err) {
		return errors.New("broker manifest file does not exist")
	}

	if _, err := os.Stat(filepath.Join(MesheryFolder, ManifestsFolder, MesheryOperatorMeshsync)); os.IsNotExist(err) {
		return errors.New("meshsync manifest file does not exist")
	}

	return nil
}

// CanUseCachedManifests returns an error if it is not possible to use cached manifests
func CanUseCachedManifests(currCtx *(config.Context)) error {
	// checks if meshery folder are present
	if _, err := os.Stat(MesheryFolder); os.IsNotExist(err) {
		return errors.New("Manifests folder does not exist")
	}

	// check if meshery deployment file is present
	deploymentsPath := filepath.Join(MesheryFolder, ManifestsFolder, MesheryDeployment)
	if _, err := os.Stat(deploymentsPath); os.IsNotExist(err) {
		return errors.New("Deployments file does not exist")
	}

	// compare versions in currCtx and meshery-deployment.yaml
	deploymentVersion, err := GetDeploymentVersion(deploymentsPath)
	if err != nil {
		return errors.Wrap(err, "could not get deployment file version")
	}
	var currVersion string
	if currCtx.GetVersion() != "latest" {
		currVersion = currCtx.GetVersion()
		if currVersion != deploymentVersion {
			return errors.New("deployment version mismatch")
		}
	}

	switch currCtx.GetPlatform() {
	case "kubernetes":
		// check if component manifests are present
		for _, component := range currCtx.GetComponents() {
			serviceFile := filepath.Join(MesheryFolder, ManifestsFolder, component+"-service.yaml")
			if _, err := os.Stat(serviceFile); os.IsNotExist(err) {
				return errors.New("service file does not exist")
			}

			componentDeploymentFile := filepath.Join(MesheryFolder, ManifestsFolder, component+"-deployment.yaml")
			if _, err := os.Stat(componentDeploymentFile); os.IsNotExist(err) {
				return errors.New("component deployment file does not exist")
			}
		}
	}

	return nil
}

// FetchManifests is a wrapper function that identifies and downloads the required manifest files
func FetchManifests(currCtx *config.Context) ([]Manifest, error) {
	// Get version information
	_, version, err := GetChannelAndVersion(currCtx)
	if err != nil {
		return []Manifest{}, ErrGetChannelVersion(err)
	}
	log.Infof("Retrieved version information: %s", version)

	log.Debug("Fetching required Kubernetes manifest files...")

	// Create manifests folder first
	if err := CreateManifestsFolder(); err != nil {
		return nil, ErrCreateManifestsFolder(err)
	}
	log.Debug("Successfully created manifests folder")

	// Store downloaded manifest information
	var downloadedManifests []Manifest

	// Create Github Walker instance
	gitWalker := walker.NewGithub().
		Owner(constants.GetMesheryGitHubOrg()).
		Repo(constants.GetMesheryGitHubRepo()).
		Branch(version).
		Root("install/deployment_yamls/k8s/**")

	log.Debugf("Initialized GitHub walker with org: %s, repo: %s, branch: %s",
		constants.GetMesheryGitHubOrg(),
		constants.GetMesheryGitHubRepo(),
		version)

	// Register file interceptor to handle manifest files
	gitWalker.RegisterFileInterceptor(func(content walker.GithubContentAPI) error {
		// Create the local file path
		localPath := filepath.Join(MesheryFolder, ManifestsFolder, content.Name)
		log.Debugf("Attempting to download manifest to: %s", localPath)

		if err := meshkitutils.DownloadFile(localPath, content.DownloadURL); err != nil {
			return ErrDownloadFile(err, content.Name)
		}

		// Store manifest information thread-safely
		downloadedManifests = append(downloadedManifests, Manifest{
			Path: content.Path,
			Size: json.Number(fmt.Sprintf("%d", content.Size)),
			SHA:  content.SHA,
			URL:  content.URL,
		})
		log.Debugf("Downloaded manifest: %s (size: %d bytes)", content.Name, content.Size)
		return nil
	})

	// Log the source of manifests
	gitHubFolder := fmt.Sprintf("https://github.com/%s/%s/tree/%s/install/deployment_yamls/k8s",
		constants.GetMesheryGitHubOrg(),
		constants.GetMesheryGitHubRepo(),
		version)
	log.Info("Downloading manifest files from ", gitHubFolder)

	// Start the walking process
	if err := gitWalker.Walk(); err != nil {
		return nil, ErrWalkManifests(err)
	}

	if len(downloadedManifests) == 0 {
		return nil, ErrNoManifestFilesFound(gitHubFolder)
	}

	log.Infof("Total manifest files: %d", len(downloadedManifests))
	return downloadedManifests, nil
}

// IsAdapterValid checks if the component mentioned by the user is a valid component
func IsAdapterValid(manifestArr []Manifest, componentManifest string) bool {
	for _, v := range manifestArr {
		if v.Path == componentManifest {
			return true
		}
	}

	return false
}

// DownloadDockerComposeFile fetches docker-compose.yaml based on passed context if it does not exists.
// Use force to override download anyway
func DownloadDockerComposeFile(ctx *config.Context, force bool) error {
	if _, err := os.Stat(DockerComposeFile); os.IsNotExist(err) || force {
		fileURL := ""

		switch ctx.Channel {
		case "edge":
			fileURL = "https://raw.githubusercontent.com/" + constants.GetMesheryGitHubOrg() + "/" + constants.GetMesheryGitHubRepo() + "/master/install/docker/docker-compose.yaml"
		case "stable":
			// An empty version means latest, as in Context.ValidateVersion.
			if ctx.Version == "" || ctx.Version == "latest" {
				versions, err := meshkitutils.GetLatestReleaseTagsSorted(constants.GetMesheryGitHubOrg(), constants.GetMesheryGitHubRepo())
				if err != nil {
					return errors.Wrapf(err, "failed to fetch latest stable release tag")
				}
				if len(versions) == 0 {
					return fmt.Errorf("no versions found")
				}
				ReleaseTag = versions[len(versions)-1]
			} else { // else we use the version pinned in the given context
				ReleaseTag = ctx.GetVersion()
			}

			fileURL = "https://raw.githubusercontent.com/" + constants.GetMesheryGitHubOrg() + "/" + constants.GetMesheryGitHubRepo() + "/" + ReleaseTag + "/install/docker/docker-compose.yaml"
		default:
			return errors.Errorf("unknown channel %s", ctx.Channel)
		}

		if err := meshkitutils.DownloadFile(DockerComposeFile, fileURL); err != nil {
			return errors.Wrapf(err, "failed to download %s file from %s", DockerComposeFile, fileURL)
		}
	}
	return nil
}

// ApplyManifest is a wrapper function for client.ApplyManifest
func ApplyManifest(manifest []byte, client *meshkitkube.Client, update bool, delete bool) error {
	// ApplyManifest applies/updates/deletes the given manifest file to/from the Kubernetes cluster
	err := client.ApplyManifest(manifest, meshkitkube.ApplyOptions{
		Namespace: MesheryNamespace,
		Update:    update,
		Delete:    delete,
	})

	if err != nil {
		return errors.Wrap(err, "failed to apply manifests")
	}
	return nil
}

// ApplyManifestFiles applies/updates/deletes all the required manifests into the Kubernetes cluster
func ApplyManifestFiles(manifestArr []Manifest, requestedAdapters []string, client *meshkitkube.Client, update bool, delete bool) error {
	// path to the manifest files ~/.meshery/manifests
	manifestFiles := filepath.Join(MesheryFolder, ManifestsFolder)

	// read the manifest files as strings
	// other than the components, meshery-deployment.yaml, meshery-service.yaml and service-account.yaml should be applied
	MesheryDeploymentManifest, err := meshkitutils.ReadLocalFile(filepath.Join(manifestFiles, MesheryDeployment))
	if err != nil {
		return errors.Wrap(err, "failed to read manifest files")
	}
	mesheryServiceManifest, err := meshkitutils.ReadLocalFile(filepath.Join(manifestFiles, MesheryService))
	if err != nil {
		return errors.Wrap(err, "failed to read manifest files")
	}
	serviceAccountManifest, err := meshkitutils.ReadLocalFile(filepath.Join(manifestFiles, ServiceAccount))
	if err != nil {
		return errors.Wrap(err, "failed to read manifest files")
	}

	// Transform Manifests for custom configurations
	MesheryDeploymentManifestByt, err := TransformYAML([]byte(MesheryDeploymentManifest), func(i interface{}) (interface{}, error) {
		envVarI, ok := i.([]interface{})
		if !ok {
			return i, fmt.Errorf("unexpected data type")
		}

		return append(envVarI, map[string]interface{}{
			"name":  constants.CallbackURLENV,
			"value": viper.GetString(constants.CallbackURLENV),
		}), nil
	}, "spec", "template", "spec", "containers", "0", "env")
	if err != nil {
		log.Error(err)
		return errors.Wrap(err, "failed to transform manifest")
	}

	// apply/update/delete the manifest files
	if err = ApplyManifest(MesheryDeploymentManifestByt, client, update, delete); err != nil {
		return err
	}
	if err = ApplyManifest([]byte(mesheryServiceManifest), client, update, delete); err != nil {
		return err
	}
	if err = ApplyManifest([]byte(serviceAccountManifest), client, update, delete); err != nil {
		return err
	}

	// loop through the required components as specified in the config.yaml file and apply/update/delete each
	for _, component := range requestedAdapters {
		// for each component, there is a meshery-componentName-deployment.yaml and meshery-componentName-service.yaml
		// manifest file. See- https://github.com/meshery/meshery/tree/master/install/deployment_yamls/k8s
		componentFile := filepath.Join(manifestFiles, component)
		componentDeployment := componentFile + "-deployment.yaml"
		componentService := componentFile + "-service.yaml"

		if !IsAdapterValid(manifestArr, component+"-deployment.yaml") {
			return fmt.Errorf("invalid component %s specified. Please check %s/config.yaml file", component, MesheryFolder)
		}

		// read manifest files as strings and apply/update/delete
		manifestDepl, err := meshkitutils.ReadLocalFile(componentDeployment)
		if err != nil {
			return errors.Wrap(err, "failed to read manifest files")
		}
		manifestService, err := meshkitutils.ReadLocalFile(componentService)
		if err != nil {
			return errors.Wrap(err, "failed to read manifest files")
		}

		if err = ApplyManifest([]byte(manifestDepl), client, update, delete); err != nil {
			return err
		}
		if err = ApplyManifest([]byte(manifestService), client, update, delete); err != nil {
			return err
		}
	}

	log.Debug("applied manifests to the Kubernetes cluster.")

	return nil
}

// ApplyOperatorManifest applies/updates/deletes the operator manifest
func ApplyOperatorManifest(client *meshkitkube.Client, update bool, delete bool) error {
	// path to the manifest files ~/.meshery/manifests
	manifestFiles := filepath.Join(MesheryFolder, ManifestsFolder)

	//applying meshery operator file
	MesheryOperatorManifest, err := meshkitutils.ReadLocalFile(filepath.Join(manifestFiles, MesheryOperator))

	if err != nil {
		return errors.Wrap(err, "failed to read operator manifest files")
	}

	if err = ApplyManifest([]byte(MesheryOperatorManifest), client, update, delete); err != nil {
		return err
	}

	//condition to check for system stop
	if !delete {
		MesheryBrokerManifest, err := meshkitutils.ReadLocalFile(filepath.Join(manifestFiles, MesheryOperatorBroker))

		if err != nil {
			return errors.Wrap(err, "failed to read broker manifest files")
		}

		if err = ApplyManifest([]byte(MesheryBrokerManifest), client, update, delete); err != nil {
			return err
		}

		MesheryMeshsyncManifest, err := meshkitutils.ReadLocalFile(filepath.Join(manifestFiles, MesheryOperatorMeshsync))

		if err != nil {
			return errors.Wrap(err, "failed to read meshsync manifest files")
		}

		if err = ApplyManifest([]byte(MesheryMeshsyncManifest), client, update, delete); err != nil {
			return err
		}
	}

	log.Debug("applied operator manifest.")

	return nil
}

// ChangeManifestVersion changes the tag of the images in the manifest according to the pinned version
func ChangeManifestVersion(channel, version, filePath string) error {
	// setting up config type to yaml files
	ViperCompose.SetConfigType("yaml")

	// setting up config file
	ViperCompose.SetConfigFile(filePath)
	err := ViperCompose.ReadInConfig()
	if err != nil {
		return fmt.Errorf("unable to read config %s | %s", filePath, err)
	}

	compose := K8sCompose{}
	yamlFile, err := os.ReadFile(filePath)
	if err != nil {
		return err
	}

	// unmarshal the file into structs
	err = yaml.Unmarshal(yamlFile, &compose)
	if err != nil {
		return fmt.Errorf("unable to unmarshal config %s | %s", filePath, err)
	}

	// for edge channel only the latest tag exist in Docker Hub
	if channel == "edge" {
		version = "latest"
	}

	if len(compose.Spec.Template.Spec.Containers) == 0 {
		return fmt.Errorf("deployment spec in %s contains no containers", filePath)
	}

	image := compose.Spec.Template.Spec.Containers[0].Image
	repo, _ := splitImage(image)
	if repo == "" {
		return fmt.Errorf("invalid image %q in %s: repository is empty", image, filePath)
	}
	if channel == "" || version == "" {
		return fmt.Errorf("invalid channel %q or version %q for %s", channel, version, filePath)
	}
	compose.Spec.Template.Spec.Containers[0].Image = fmt.Sprintf("%s:%s-%s", repo, channel, version)

	log.Debug(image, " changed to ", compose.Spec.Template.Spec.Containers[0].Image)

	ViperCompose.Set("apiVersion", compose.APIVersion)
	ViperCompose.Set("kind", compose.Kind)
	ViperCompose.Set("metadata", compose.Metadata)
	ViperCompose.Set("spec", compose.Spec)
	ViperCompose.Set("status", compose.Status)

	// Marshal the structs
	newConfig, err := yaml.Marshal(compose)
	if err != nil {
		return fmt.Errorf("unable to marshal config %s | %s", filePath, err)
	}
	err = os.WriteFile(filePath, newConfig, 0644)
	if err != nil {
		return fmt.Errorf("unable to update config %s | %s", filePath, err)
	}

	return nil
}

// CreateManifestsFolder creates a new folder (.meshery/manifests)
func CreateManifestsFolder() error {
	log.Debug("Deleting " + filepath.Join(MesheryFolder, ManifestsFolder) + " folder...")
	// delete manifests folder if it already exists
	if err := os.RemoveAll(filepath.Join(MesheryFolder, ManifestsFolder)); err != nil {
		return err
	}
	log.Debug("Creating " + ManifestsFolder + " folder...")
	// create a manifests folder under ~/.meshery to store the manifest files
	if err := os.MkdirAll(filepath.Join(MesheryFolder, ManifestsFolder), os.ModePerm); err != nil {
		return errors.Wrapf(err, "failed to make %s directory", ManifestsFolder)
	}
	log.Debug("Created manifests folder.")

	return nil
}

// GetPodList lists all the available pods in the MesheryNamespace
func GetPodList(client *meshkitkube.Client, namespace string) (*v1core.PodList, error) {
	// Create a pod interface for the given namespace
	podInterface := client.KubeClient.CoreV1().Pods(namespace)

	// List the pods in the given namespace
	podList, err := podInterface.List(context.TODO(), metav1.ListOptions{})

	if err != nil {
		return nil, ErrListMesheryPods(err)
	}
	return podList, nil
}

// GetRequiredPods checks whether the pods specified by the user are valid and returns a map of the required pods.
func GetRequiredPods(specifiedPods []string, availablePods []v1core.Pod) (map[string]string, error) {
	requiredPodsMap := make(map[string]string)
	for _, sp := range specifiedPods {
		var exact, clean, partial []string
		for _, pod := range availablePods {
			name := pod.GetName()
			if name == sp {
				exact = append(exact, name)
			} else if GetCleanPodName(name) == sp {
				clean = append(clean, name)
			} else if strings.Contains(name, sp) {
				partial = append(partial, name)
			}
		}
		matches := partial
		if len(clean) > 0 {
			matches = clean
		}
		if len(exact) > 0 {
			matches = exact
		}
		switch len(matches) {
		case 0:
			return nil, fmt.Errorf("pod %q specified, does not exist in the 'meshery' namespace. Please run `mesheryctl system status` to view the available pods", sp)
		case 1:
			requiredPodsMap[matches[0]] = matches[0]
		default:
			return nil, fmt.Errorf("pod %q is ambiguous; matches: %s", sp, strings.Join(matches, ", "))
		}
	}

	return requiredPodsMap, nil
}

// GetCleanPodName cleans the pod names in the MesheryNamespace to make it more readable
func GetCleanPodName(name string) string {
	// The pod names are of the form meshery-<component name>-dasd67qwe-jka244asd where the last characters are generated by kubernetes
	// Only the first two splits contain useful information
	segments := strings.Split(name, "-")

	// Pod names created outside the usual Deployment/StatefulSet convention (e.g. a
	// bare Pod, or a Job pod) may not have two hyphen-separated segments. Fall back to
	// returning the name unchanged instead of panicking with a slice-bounds error.
	if len(segments) < 2 {
		return name
	}
	split := segments[:2]

	// Checks if the string in the split contains any useful info
	var IsRequired = regexp.MustCompile(`^[a-zA-Z]+$`).MatchString

	if IsRequired(split[1]) {
		return strings.Join(split, "-")
	}

	return split[0]
}

func Startdockerdaemon(subcommand string) error {
	userResponse := false
	// read user input on whether to start Docker daemon or not.
	if SilentFlag {
		userResponse = true
	} else {
		var promptErr error
		userResponse, promptErr = AskForConfirmation("Start Docker now")
		if promptErr != nil {
			return promptErr
		}
	}
	if !userResponse {
		return errors.Errorf("Please start Docker, then run the command `mesheryctl system %s`", subcommand)
	}

	log.Info("Attempting to start Docker...")
	return startDockerDaemon(runtime.GOOS, subcommand)
}

const (
	dockerDaemonReadyTimeout      = 60 * time.Second
	dockerDaemonReadyPollInterval = 2 * time.Second
	dockerDaemonProbeWaitDelay    = 100 * time.Millisecond
)

type dockerDaemonRunner func(ctx context.Context, name string, args ...string) error

type dockerDaemonDependencies struct {
	run      dockerDaemonRunner
	probe    dockerDaemonRunner
	apiProbe func(ctx context.Context) error
	sleep    func(time.Duration)
	now      func() time.Time
}

type syncBuffer struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func runCommandWithStderr(ctx context.Context, name string, args ...string) error {
	var stderr syncBuffer
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stderr = &stderr
	cmd.WaitDelay = dockerDaemonProbeWaitDelay
	if err := cmd.Run(); err != nil {
		output := strings.TrimSpace(stderr.String())
		if output == "" {
			return err
		}
		return errors.Wrapf(err, "%s failed: %s", strings.Join(append([]string{name}, args...), " "), output)
	}
	return nil
}

func startDockerDaemon(goos, subcommand string) error {
	return startDockerDaemonWith(goos, subcommand, dockerDaemonDependencies{
		run: func(ctx context.Context, name string, args ...string) error {
			return exec.CommandContext(ctx, name, args...).Run()
		},
		probe: runCommandWithStderr,
		sleep: time.Sleep,
		now:   time.Now,
	})
}

func startDockerDaemonWith(goos, subcommand string, deps dockerDaemonDependencies) error {
	run := func(name string, args ...string) error {
		return deps.run(context.Background(), name, args...)
	}
	switch goos {
	case "linux":
		if err := run("sudo", "service", "docker", "start"); err != nil {
			return errors.Wrapf(err, "please start Docker then run the command `mesheryctl system %s`", subcommand)
		}
		if err := waitForDockerDaemonAPI(deps); err != nil {
			return errors.Wrapf(err, "please start Docker then run the command `mesheryctl system %s`", subcommand)
		}
	case "darwin":
		if err := run("open", "-a", "Docker"); err != nil {
			return errors.Wrapf(err, "please start Docker then run the command `mesheryctl system %s`", subcommand)
		}
		if err := waitForDockerDaemon(deps); err != nil {
			return errors.Wrapf(err, "please start Docker then run the command `mesheryctl system %s`", subcommand)
		}
	case "windows":
		dockerDesktopPath, err := findWindowsDockerDesktop(os.Getenv("ProgramFiles"), os.Getenv("LocalAppData"), os.Stat)
		if err != nil {
			return errors.Wrapf(err, "please start Docker Desktop then run the command `mesheryctl system %s`", subcommand)
		}
		if err := run("cmd", "/C", "start", "", dockerDesktopPath); err != nil {
			return errors.Wrapf(err, "please start Docker Desktop then run the command `mesheryctl system %s`", subcommand)
		}
		if err := waitForDockerDaemon(deps); err != nil {
			return errors.Wrapf(err, "please start Docker Desktop then run the command `mesheryctl system %s`", subcommand)
		}
	default:
		return errors.Errorf("starting Docker automatically is not supported on %s; please start Docker then run the command `mesheryctl system %s`", goos, subcommand)
	}
	log.Info("Prerequisite Docker started.")
	return nil
}

func waitForDockerDaemonAPI(deps dockerDaemonDependencies) error {
	probe := deps.apiProbe
	if probe == nil {
		cli, err := NewDockerAPIClient()
		if err != nil {
			return err
		}
		defer func() { _ = cli.Close() }()
		probe = func(ctx context.Context) error {
			_, err := cli.Ping(ctx)
			return err
		}
	}
	return waitForDockerDaemonProbe(deps, probe)
}

func waitForDockerDaemon(deps dockerDaemonDependencies) error {
	runner := deps.probe
	if runner == nil {
		runner = deps.run
	}
	return waitForDockerDaemonProbe(deps, func(ctx context.Context) error {
		return runner(ctx, "docker", "ps")
	})
}

func waitForDockerDaemonProbe(deps dockerDaemonDependencies, probe func(context.Context) error) error {
	deadline := deps.now().Add(dockerDaemonReadyTimeout)
	var lastErr error
	for {
		remaining := deadline.Sub(deps.now())
		if remaining <= 0 {
			if lastErr != nil {
				return lastErr
			}
			return errors.Errorf("timed out waiting %s for Docker daemon to become ready", dockerDaemonReadyTimeout)
		}

		ctx, cancel := context.WithTimeout(context.Background(), remaining)
		err := probe(ctx)
		ctxErr := ctx.Err()
		cancel()
		if err == nil {
			return nil
		}
		lastErr = err
		if ctxErr != nil {
			if err == ctxErr {
				lastErr = ctxErr
			} else {
				lastErr = fmt.Errorf("%w: %w", ctxErr, err)
			}
		}

		remaining = deadline.Sub(deps.now())
		if remaining <= 0 {
			return lastErr
		}
		wait := dockerDaemonReadyPollInterval
		if remaining < wait {
			wait = remaining
		}
		deps.sleep(wait)
	}
}

func findWindowsDockerDesktop(programFiles, localAppData string, stat func(string) (os.FileInfo, error)) (string, error) {
	var candidates []string
	if programFiles != "" {
		candidates = append(candidates, filepath.Join(programFiles, "Docker", "Docker", "Docker Desktop.exe"))
	}
	if localAppData != "" {
		candidates = append(candidates, filepath.Join(localAppData, "Programs", "DockerDesktop", "Docker Desktop.exe"))
	}
	if len(candidates) == 0 {
		return "", errors.New("Docker Desktop executable not found (neither ProgramFiles nor LocalAppData is set)")
	}

	var checked []string
	var statErr error
	for _, candidate := range candidates {
		info, err := stat(candidate)
		if err == nil && info != nil && !info.IsDir() {
			return candidate, nil
		}
		checked = append(checked, candidate)
		if err != nil && !os.IsNotExist(err) && statErr == nil {
			statErr = errors.Wrapf(err, "unable to check Docker Desktop executable at %s", candidate)
		}
	}
	if statErr != nil {
		return "", statErr
	}
	return "", errors.Errorf("Docker Desktop executable not found at %s", strings.Join(checked, " or "))
}

func InstallprereqDocker() error {
	log.Info("Attempting Docker-Compose installation...")
	ostype, osarch, err := prereq()
	if err != nil {
		return errors.Wrap(err, "failed to get prerequisites")
	}

	osdetails := strings.TrimRight(string(ostype), "\r\n") + "-" + strings.TrimRight(string(osarch), "\r\n")

	dockerComposeBinaryURL := dockerComposeBinaryURL
	//checks for the latest docker-compose
	resp, err := platformHTTPClient.Get(dockerComposeWebURL)
	if resp != nil {
		defer SafeClose(resp.Body)
	}
	if err != nil {
		dockerComposeBinaryURL = dockerComposeBinaryURL + defaultDockerComposeVersion
	} else {
		var dat map[string]interface{}
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			return errors.Wrap(err, "failed to read response body")
		}
		if err := json.Unmarshal(body, &dat); err != nil {
			return errors.Wrap(err, "failed to unmarshal json into object")
		}
		num := dat["tag_name"]
		dockerComposeBinaryURL = fmt.Sprintf(dockerComposeBinaryURL+"%v/docker-compose", num)
	}
	dockerComposeBinaryURL = dockerComposeBinaryURL + "-" + osdetails
	if err := meshkitutils.DownloadFile(dockerComposeBinary, dockerComposeBinaryURL); err != nil {
		return errors.Wrapf(err, "failed to download %s from %s", dockerComposeBinary, dockerComposeBinaryURL)
	}
	if err := exec.Command("chmod", "+x", dockerComposeBinary).Run(); err != nil {
		return errors.Wrap(err, "failed to execute command")
	}
	log.Info("Prerequisite Docker Compose is installed.")
	return nil
}

// SetKubeConfig sets the path to user's kubeconfig file into global variables
func SetKubeConfig() {
	// Define the path where the kubeconfig.yaml will be written to
	usr, err := user.Current()
	if err != nil {
		ConfigPath = filepath.Join(".meshery", KubeConfigYaml)
		KubeConfig = filepath.Join(".kube", "config")
	} else {
		ConfigPath = filepath.Join(usr.HomeDir, ".meshery", KubeConfigYaml)
		KubeConfig = filepath.Join(usr.HomeDir, ".kube", "config")
	}

	// KUBECONFIG takes precedence, as in kubectl. When it lists several files,
	// the first one that exists is used.
	if os.Getenv(clientcmd.RecommendedConfigPathEnvVar) != "" {
		KubeConfig = clientcmd.NewDefaultPathOptions().GetDefaultFilename()
	}
}

func ForceCleanupCluster() error {
	client, err := meshkitkube.New([]byte(""))
	if err != nil {
		return errors.Wrap(err, "failed to create new client")
	}

	return cleanupCluster(client.KubeClient)
}

// ForceCleanupClusterWithClient deletes the Meshery resources visible through
// an already-resolved client, so callers that resolved their configuration
// once (for example, `system uninstall`) do not re-read the kubeconfig and
// risk cleaning up a different cluster than the teardown began on. Callers
// without a resolved client keep using ForceCleanupCluster.
func ForceCleanupClusterWithClient(kube kubernetes.Interface) error {
	return cleanupCluster(kube)
}

// cleanupCluster deletes the Meshery resources visible through kube. A list or
// deletion failure does not abort the cleanup: every resource kind is attempted
// and all genuine failures are aggregated, while resources that are already
// gone (NotFound) count as deleted so cleanup can be repeated.
func cleanupCluster(kube kubernetes.Interface) error {
	// Deleting resources via kube-client
	// Deployments
	// Services
	// StatefulSets
	// ClusterRoleBindings
	// ClusterRoles
	// ServiceAccount
	// Secrets
	// ConfigMaps
	// Roles
	// RoleBindings

	var cleanupErrs []error

	deploymentInterface := kube.AppsV1().Deployments(MesheryNamespace)
	cleanupErrs = append(cleanupErrs, deleteDeployments(context.TODO(), deploymentInterface))

	serviceInterface := kube.CoreV1().Services(MesheryNamespace)
	serviceList, err := serviceInterface.List(context.TODO(), metav1.ListOptions{})
	if err != nil {
		cleanupErrs = append(cleanupErrs, errors.Wrap(err, "cannot list services"))
	} else {
		for i := range serviceList.Items {
			cleanupErrs = append(cleanupErrs, deleteResource(context.TODO(), "service", serviceList.Items[i].GetName(), serviceInterface.Delete))
		}
	}

	statefulSetInterface := kube.AppsV1().StatefulSets(MesheryNamespace)
	statefulSetList, err := statefulSetInterface.List(context.TODO(), metav1.ListOptions{})
	if err != nil {
		cleanupErrs = append(cleanupErrs, errors.Wrap(err, "cannot list statefulsets"))
	} else {
		for i := range statefulSetList.Items {
			cleanupErrs = append(cleanupErrs, deleteResource(context.TODO(), "statefulset", statefulSetList.Items[i].GetName(), statefulSetInterface.Delete))
		}
	}

	// clusterrolebindings aren't namespaced, so only the Meshery ones are deleted
	clusterRoleBindingInterface := kube.RbacV1().ClusterRoleBindings()
	clusterRoleBindingList, err := clusterRoleBindingInterface.List(context.TODO(), metav1.ListOptions{})
	if err != nil {
		cleanupErrs = append(cleanupErrs, errors.Wrap(err, "cannot list clusterrolebindings"))
	} else {
		for i := range clusterRoleBindingList.Items {
			name := clusterRoleBindingList.Items[i].GetName()
			if !strings.Contains(name, "meshery") {
				continue
			}
			cleanupErrs = append(cleanupErrs, deleteResource(context.TODO(), "clusterrolebinding", name, clusterRoleBindingInterface.Delete))
		}
	}

	// clusterroles aren't namespaced, so only the Meshery ones are deleted
	clusterRoleInterface := kube.RbacV1().ClusterRoles()
	clusterRoleList, err := clusterRoleInterface.List(context.TODO(), metav1.ListOptions{})
	if err != nil {
		cleanupErrs = append(cleanupErrs, errors.Wrap(err, "cannot list clusterroles"))
	} else {
		for i := range clusterRoleList.Items {
			name := clusterRoleList.Items[i].GetName()
			if !strings.Contains(name, "meshery") {
				continue
			}
			cleanupErrs = append(cleanupErrs, deleteResource(context.TODO(), "clusterrole", name, clusterRoleInterface.Delete))
		}
	}

	serviceAccountInterface := kube.CoreV1().ServiceAccounts(MesheryNamespace)
	serviceAccountList, err := serviceAccountInterface.List(context.TODO(), metav1.ListOptions{})
	if err != nil {
		cleanupErrs = append(cleanupErrs, errors.Wrap(err, "cannot list serviceaccounts"))
	} else {
		for i := range serviceAccountList.Items {
			cleanupErrs = append(cleanupErrs, deleteResource(context.TODO(), "serviceaccount", serviceAccountList.Items[i].GetName(), serviceAccountInterface.Delete))
		}
	}

	secretsInterface := kube.CoreV1().Secrets(MesheryNamespace)
	secretsList, err := secretsInterface.List(context.TODO(), metav1.ListOptions{})
	if err != nil {
		cleanupErrs = append(cleanupErrs, errors.Wrap(err, "cannot list secrets"))
	} else {
		for i := range secretsList.Items {
			cleanupErrs = append(cleanupErrs, deleteResource(context.TODO(), "secret", secretsList.Items[i].GetName(), secretsInterface.Delete))
		}
	}

	configMapsInterface := kube.CoreV1().ConfigMaps(MesheryNamespace)
	configMapsList, err := configMapsInterface.List(context.TODO(), metav1.ListOptions{})
	if err != nil {
		cleanupErrs = append(cleanupErrs, errors.Wrap(err, "cannot list configmaps"))
	} else {
		for i := range configMapsList.Items {
			cleanupErrs = append(cleanupErrs, deleteResource(context.TODO(), "configmap", configMapsList.Items[i].GetName(), configMapsInterface.Delete))
		}
	}

	rolesInterface := kube.RbacV1().Roles(MesheryNamespace)
	rolesList, err := rolesInterface.List(context.TODO(), metav1.ListOptions{})
	if err != nil {
		cleanupErrs = append(cleanupErrs, errors.Wrap(err, "cannot list roles"))
	} else {
		for i := range rolesList.Items {
			cleanupErrs = append(cleanupErrs, deleteResource(context.TODO(), "role", rolesList.Items[i].GetName(), rolesInterface.Delete))
		}
	}

	roleBindingsInterface := kube.RbacV1().RoleBindings(MesheryNamespace)
	roleBindingsList, err := roleBindingsInterface.List(context.TODO(), metav1.ListOptions{})
	if err != nil {
		cleanupErrs = append(cleanupErrs, errors.Wrap(err, "cannot list rolebindings"))
	} else {
		for i := range roleBindingsList.Items {
			cleanupErrs = append(cleanupErrs, deleteResource(context.TODO(), "rolebinding", roleBindingsList.Items[i].GetName(), roleBindingsInterface.Delete))
		}
	}

	return utilerrors.NewAggregate(cleanupErrs)
}

// deleteDeployments deletes every deployment visible through deployments,
// ignoring ones that are already gone and aggregating genuine deletion
// failures (Forbidden, Unauthorized, API errors) per deployment.
func deleteDeployments(ctx context.Context, deployments typedappsv1.DeploymentInterface) error {
	deploymentList, err := deployments.List(ctx, metav1.ListOptions{})
	if err != nil {
		return errors.Wrap(err, "cannot list deployments")
	}

	var errs []error
	for i := range deploymentList.Items {
		errs = append(errs, deleteResource(ctx, "deployment", deploymentList.Items[i].GetName(), deployments.Delete))
	}

	return utilerrors.NewAggregate(errs)
}

// deleteResource deletes a single resource. A resource that is already gone is
// not a failure; every other deletion failure is returned so the caller can
// collect it and keep cleaning up the rest.
func deleteResource(ctx context.Context, kind, name string, deleteFn func(context.Context, string, metav1.DeleteOptions) error) error {
	deletePolicy := metav1.DeletePropagationForeground

	err := deleteFn(ctx, name, metav1.DeleteOptions{PropagationPolicy: &deletePolicy})
	if err == nil || apierrors.IsNotFound(err) {
		return nil
	}

	return errors.Wrapf(err, "cannot delete %s %s", kind, name)
}

// GetMesheryEndpoint discovers the Meshery service endpoint from Kubernetes.
// This function centralizes the service discovery logic used across multiple commands.
func GetMesheryEndpoint(ctx context.Context, client *meshkitkube.Client) (*meshkitutils.Endpoint, error) {
	var opts meshkitkube.ServiceOptions
	opts.Name = "meshery"
	opts.Namespace = MesheryNamespace
	opts.APIServerURL = client.RestConfig.Host
	Log.Debugf("Discovering Meshery service endpoint from Kubernetes...\nOptions: %v", opts)
	return meshkitkube.GetServiceEndpoint(ctx, client.KubeClient, &opts)
}
