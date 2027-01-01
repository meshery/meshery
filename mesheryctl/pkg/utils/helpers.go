package utils

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"math/rand"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/Masterminds/semver/v3"
	"github.com/briandowns/spinner"
	"github.com/eiannone/keyboard"
	"github.com/fatih/color"
	"github.com/manifoldco/promptui"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/constants"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/encoding"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/schemas/models/core"
	"github.com/pkg/browser"
	"github.com/pkg/errors"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"gopkg.in/yaml.v2"

	meshkitkube "github.com/meshery/meshkit/utils/kubernetes"
)

const (
	// Meshery Docker Deployment URLs
	dockerComposeWebURL         = "https://api.github.com/repos/docker/compose/releases/latest"
	defaultDockerComposeVersion = "1.24.1/docker-compose"
	dockerComposeBinaryURL      = "https://github.com/docker/compose/releases/download/"
	dockerComposeBinary         = "/usr/local/bin/docker-compose"

	// Meshery Kubernetes Deployment URLs
	baseConfigURL = "https://raw.githubusercontent.com/meshery/meshery-operator/master/config/"
	OperatorURL   = baseConfigURL + "manifests/default.yaml"
	BrokerURL     = baseConfigURL + "samples/meshery_v1alpha1_broker.yaml"
	MeshsyncURL   = baseConfigURL + "samples/meshery_v1alpha1_meshsync.yaml"

	// Documentation URLs
	docsBaseURL        = "https://docs.meshery.io/"
	rootUsageURL       = docsBaseURL + "reference/mesheryctl"
	perfUsageURL       = docsBaseURL + "reference/mesheryctl/perf"
	systemUsageURL     = docsBaseURL + "reference/mesheryctl/system"
	systemStopURL      = docsBaseURL + "reference/mesheryctl/system/stop"
	systemUpdateURL    = docsBaseURL + "reference/mesheryctl/system/update"
	systemResetURL     = docsBaseURL + "reference/mesheryctl/system/reset"
	systemStatusURL    = docsBaseURL + "reference/mesheryctl/system/status"
	systemRestartURL   = docsBaseURL + "reference/mesheryctl/system/restart"
	systemUninstallURL = docsBaseURL + "reference/mesheryctl/system/uninstall"
	// No dedicated page exists for `mesheryctl mesh`; point at the command
	// reference index rather than a 404.
	meshUsageURL                   = docsBaseURL + "reference/mesheryctl"
	expUsageURL                    = docsBaseURL + "reference/mesheryctl/exp"
	filterUsageURL                 = docsBaseURL + "reference/mesheryctl/filter"
	filterImportURL                = docsBaseURL + "reference/mesheryctl/filter/import"
	filterDeleteURL                = docsBaseURL + "reference/mesheryctl/filter/delete"
	filterListURL                  = docsBaseURL + "reference/mesheryctl/filter/list"
	filterViewURL                  = docsBaseURL + "reference/mesheryctl/filter/view"
	designUsageURL                 = docsBaseURL + "reference/mesheryctl/design"
	designViewURL                  = docsBaseURL + "reference/mesheryctl/design/view"
	designExportURL                = docsBaseURL + "reference/mesheryctl/design/export"
	contextDeleteURL               = docsBaseURL + "reference/mesheryctl/system/context/delete"
	contextViewURL                 = docsBaseURL + "reference/mesheryctl/system/context/view"
	contextCreateURL               = docsBaseURL + "reference/mesheryctl/system/context/create"
	contextUsageURL                = docsBaseURL + "reference/mesheryctl/system/context"
	channelUsageURL                = docsBaseURL + "reference/mesheryctl/system/channel"
	channelSetURL                  = docsBaseURL + "reference/mesheryctl/system/channel/set"
	channelSwitchURL               = docsBaseURL + "reference/mesheryctl/system/channel/switch"
	channelViewURL                 = docsBaseURL + "reference/mesheryctl/system/channel/view"
	providerUsageURL               = docsBaseURL + "reference/mesheryctl/system/provider"
	providerViewURL                = docsBaseURL + "reference/mesheryctl/system/provider/view"
	providerListURL                = docsBaseURL + "reference/mesheryctl/system/provider/list"
	providerSetURL                 = docsBaseURL + "reference/mesheryctl/system/provider/set"
	providerResetURL               = docsBaseURL + "reference/mesheryctl/system/provider/reset"
	providerSwitchURL              = docsBaseURL + "reference/mesheryctl/system/provider/switch"
	tokenUsageURL                  = docsBaseURL + "reference/mesheryctl/system/token"
	modelUsageURL                  = docsBaseURL + "reference/mesheryctl/model"
	modelListURL                   = docsBaseURL + "reference/mesheryctl/model/list"
	modelImportURl                 = docsBaseURL + "reference/mesheryctl/model/import"
	modelViewURL                   = docsBaseURL + "reference/mesheryctl/model/view"
	registryUsageURL               = docsBaseURL + "reference/mesheryctl/registry"
	registryPublishURL             = docsBaseURL + "reference/mesheryctl/registry/publish"
	registryGenerateURL            = docsBaseURL + "reference/mesheryctl/registry/generate"
	registryUpdateURL              = docsBaseURL + "reference/mesheryctl/registry/update"
	registryPurgeURL               = docsBaseURL + "reference/mesheryctl/registry/purge"
	relationshipUsageURL           = docsBaseURL + "reference/mesheryctl/relationship"
	cmdRelationshipGenerateDocsURL = docsBaseURL + "reference/mesheryctl/relationship/generate"
	relationshipViewURL            = docsBaseURL + "reference/mesheryctl/relationship/view"
	workspaceUsageURL              = docsBaseURL + "reference/mesheryctl/workspace"
	workspaceCreateURL             = docsBaseURL + "reference/mesheryctl/workspace/create"
	workspaceListURL               = docsBaseURL + "reference/mesheryctl/workspace/list"
	environmentUsageURL            = docsBaseURL + "reference/mesheryctl/environment"
	environmentCreateURL           = docsBaseURL + "reference/mesheryctl/environment/create"
	environmentDeleteURL           = docsBaseURL + "reference/mesheryctl/environment/delete"
	environmentListURL             = docsBaseURL + "reference/mesheryctl/environment/list"
	environmentViewURL             = docsBaseURL + "reference/mesheryctl/environment/view"
	componentUsageURL              = docsBaseURL + "reference/mesheryctl/component"
	componentListURL               = docsBaseURL + "reference/mesheryctl/component/list"
	componentSearchURL             = docsBaseURL + "reference/mesheryctl/component/search"
	componentViewURL               = docsBaseURL + "reference/mesheryctl/component/view"
	connectionUsageURL             = docsBaseURL + "reference/mesheryctl/connection"
	connectionDeleteURL            = docsBaseURL + "reference/mesheryctl/connection/delete"
	connectionListURL              = docsBaseURL + "reference/mesheryctl/connection/list"
	expRelationshipUsageURL        = docsBaseURL + "reference/mesheryctl/relationship"
	expRelationshipGenerateURL     = docsBaseURL + "reference/mesheryctl/relationship/generate"
	expRelationshipViewURL         = docsBaseURL + "reference/mesheryctl/relationship/view"
	expRelationshipListURL         = docsBaseURL + "reference/mesheryctl/relationship/list"

	// Meshery Server Location
	EndpointProtocol = "http"
)

type cmdType string

const (
	cmdRoot                     cmdType = "root"
	cmdPerf                     cmdType = "perf"
	cmdMesh                     cmdType = "mesh"
	cmdSystem                   cmdType = "system"
	cmdSystemStop               cmdType = "system stop"
	cmdSystemUpdate             cmdType = "system update"
	cmdSystemReset              cmdType = "system reset"
	cmdSystemStatus             cmdType = "system status"
	cmdSystemRestart            cmdType = "system restart"
	cmdSystemUninstall          cmdType = "system uninstall"
	cmdExp                      cmdType = "exp"
	cmdFilter                   cmdType = "filter"
	cmdFilterImport             cmdType = "filter import"
	cmdFilterDelete             cmdType = "filter delete"
	cmdFilterList               cmdType = "filter list"
	cmdFilterView               cmdType = "filter view"
	cmdDesign                   cmdType = "design"
	cmdDesignView               cmdType = "design view"
	cmdDesignExport             cmdType = "design export"
	cmdContext                  cmdType = "context"
	cmdContextDelete            cmdType = "delete"
	cmdContextCreate            cmdType = "create"
	cmdContextView              cmdType = "context view"
	cmdChannel                  cmdType = "channel"
	cmdChannelSet               cmdType = "channel set"
	cmdChannelSwitch            cmdType = "channel switch"
	cmdChannelView              cmdType = "channel view"
	cmdProvider                 cmdType = "provider"
	cmdProviderSet              cmdType = "provider set"
	cmdProviderSwitch           cmdType = "provider switch"
	cmdProviderView             cmdType = "provider view"
	cmdProviderList             cmdType = "provider list"
	cmdProviderReset            cmdType = "provider reset"
	cmdToken                    cmdType = "token"
	cmdModel                    cmdType = "model"
	cmdModelList                cmdType = "model list"
	cmdModelImport              cmdType = "model import"
	cmdModelView                cmdType = "model view"
	cmdRegistry                 cmdType = "regisry"
	cmdRegistryPublish          cmdType = "registry publish"
	cmdRegistryGenerate         cmdType = "registry generate"
	cmdRegistryUpdate           cmdType = "registry update"
	cmdRegistryPurge            cmdType = "registry purge"
	cmdConnection               cmdType = "connection"
	cmdConnectionList           cmdType = "connection list"
	cmdConnectionDelete         cmdType = "connection delete"
	cmdRelationships            cmdType = "relationships"
	cmdRelationshipGenerateDocs cmdType = "relationships generate docs"
	cmdRelationshipView         cmdType = "relationship view"
	cmdRelationshipSearch       cmdType = "relationship search"
	cmdRelationshipList         cmdType = "relationship list"
	cmdWorkspace                cmdType = "workspace"
	cmdWorkspaceList            cmdType = "workspace list"
	cmdWorkspaceCreate          cmdType = "workspace create"
	cmdEnvironment              cmdType = "environment"
	cmdEnvironmentCreate        cmdType = "environment create"
	cmdEnvironmentDelete        cmdType = "environment delete"
	cmdEnvironmentList          cmdType = "environment list"
	cmdEnvironmentView          cmdType = "environment view"
	cmdComponent                cmdType = "component"
	cmdComponentList            cmdType = "component list"
	cmdComponentSearch          cmdType = "component search"
	cmdComponentView            cmdType = "component view"
	cmdExpRelationship          cmdType = "exp relationship"
	cmdExpRelationshipGenerate  cmdType = "exp relationship generate"
	cmdExpRelationshipView      cmdType = "exp relationship view"
	cmdExpRelationshipList      cmdType = "exp relationship list"
)

const (
	HelmChartURL          = "https://meshery.io/charts/"
	HelmChartName         = "meshery"
	HelmChartOperatorName = "meshery-operator"
)

var (
	// ResetFlag indicates if a reset is required
	ResetFlag bool
	// SkipResetFlag indicates if fetching the updated manifest files is required
	SkipResetFlag bool
	// MesheryDefaultHost is the default host on which Meshery is exposed
	MesheryDefaultHost = "localhost"
	// MesheryDefaultPort is the default port on which Meshery is exposed
	MesheryDefaultPort = 9081
	// MesheryEndpoint is the default URL in which Meshery is exposed
	MesheryEndpoint = fmt.Sprintf("http://%s:%v", MesheryDefaultHost, MesheryDefaultPort)
	// MesheryFolder is the default relative location of the meshery config
	// related configuration files.
	MesheryFolder = ".meshery"
	// DockerComposeFile is the default location within the MesheryFolder
	// where the docker compose file is located.
	DockerComposeFile = "meshery.yaml"
	// AuthConfigFile is the location of the auth file for performing perf testing
	AuthConfigFile = "auth.json"
	// DefaultConfigPath is the detail path to mesheryctl config
	DefaultConfigPath = "config.yaml"
	// MesheryNamespace is the namespace to which Meshery is deployed in the Kubernetes cluster
	MesheryNamespace = "meshery"
	// MesheryDeployment is the name of a Kubernetes manifest file required to setup Meshery
	// check https://github.com/meshery/meshery/tree/master/install/deployment_yamls/k8s
	MesheryDeployment = "meshery-deployment.yaml"
	// MesheryService is the name of a Kubernetes manifest file required to setup Meshery
	// check https://github.com/meshery/meshery/tree/master/install/deployment_yamls/k8s
	MesheryService = "meshery-service.yaml"
	// MesheryOperator is the file for default Meshery operator
	// check https://github.com/meshery/meshery-operator/blob/master/config/manifests/default.yaml
	MesheryOperator = "default.yaml"
	// MesheryOperatorBroker is the file for the Meshery broker
	// check https://github.com/meshery/meshery-operator/blob/master/config/samples/meshery_v1alpha1_broker.yaml
	MesheryOperatorBroker = "meshery_v1alpha1_broker.yaml"
	// MesheryOperatorMeshsync is the file for the Meshery Meshsync Operator
	// check https://github.com/meshery/meshery-operator/blob/master/config/samples/meshery_v1alpha1_meshsync.yaml
	MesheryOperatorMeshsync = "meshery_v1alpha1_meshsync.yaml"
	// ServiceAccount is the name of a Kubernetes manifest file required to setup Meshery
	// check https://github.com/meshery/meshery/tree/master/install/deployment_yamls/k8s
	ServiceAccount = "service-account.yaml"
	// To upload with param name
	ParamName = "k8sfile"
	// kubeconfig file name
	KubeConfigYaml = "kubeconfig.yaml"
	// ViperCompose is an instance of viper for docker-compose
	ViperCompose = viper.New()
	// ViperMeshconfig is an instance of viper for the meshconfig file
	ViperMeshconfig = viper.New()
	// SilentFlag skips waiting for user input and proceeds with default options
	SilentFlag bool
	// PlatformFlag sets the platform for the initial config file
	PlatformFlag string
	// Paths to kubeconfig files
	ConfigPath string
	KubeConfig string
	// KeepNamespace indicates if the namespace should be kept when Meshery is uninstalled
	KeepNamespace bool
	// TokenFlag sets token location passed by user with --token
	TokenFlag = "Not Set"
	// global logger variable
	Log logger.Handler
	// Color for the whiteboard printer
	whiteBoardPrinter = color.New(color.FgHiBlack, color.BgWhite, color.Bold)
)

var CfgFile string

// IsLocalProvider reports whether the given provider name refers to the
// built-in local provider. Accepts both the canonical name ("Local") and the
// legacy alias ("None") so client commands keep working against older Meshery
// servers and pre-rename ~/.meshery/config.yaml entries.
func IsLocalProvider(name string) bool {
	return strings.EqualFold(name, models.LocalProviderName) ||
		strings.EqualFold(name, models.LocalProviderLegacyAlias)
}

// GetActiveConfigPath returns the meshconfig path selected for the current command.
// Prefer the explicit CLI flag value, then the config file Viper has already loaded,
// and finally fall back to the default meshconfig path.
func GetActiveConfigPath() string {
	if CfgFile != "" {
		return CfgFile
	}

	if configPath := viper.ConfigFileUsed(); configPath != "" {
		return configPath
	}

	return DefaultConfigPath
}

// TODO: add "meshery-perf" as a component

// ListOfComponents returns the list of components available
var ListOfComponents = []string{}

// TemplateContext is the template context provided when creating a config file
var TemplateContext = config.Context{
	Endpoint:   EndpointProtocol + "://localhost:9081",
	Token:      "default",
	Platform:   "kubernetes",
	Components: ListOfComponents,
	Channel:    "stable",
	Version:    "latest",
}

// Services is the built-in fallback docker-compose definition used when the install
// docker-compose file cannot be downloaded. The provider list is sourced from the
// canonical install/providers.env via DefaultProviderBaseURLs (see providers_gen.go);
// edit providers.env and run `make providers-propagate` rather than hardcoding URLs here.
//
//go:generate python3 ../../../install/scripts/sync-provider-urls.py
var Services = map[string]Service{
	"meshery": {
		Image:  "meshery/meshery:stable-latest",
		Labels: []string{"com.centurylinklabs.watchtower.enable=true"},
		Environment: []string{
			"PROVIDER_BASE_URLS=" + DefaultProviderBaseURLs,
			"EVENT=mesheryLocal",
			"KUBECONFIG_FOLDER=/home/appuser/.kube",
			"PORT=9081",
		},
		Volumes: []string{"$HOME/.kube:/home/appuser/.kube:ro", "$HOME/.minikube:$HOME/.minikube:ro", "/var/run/docker.sock:/var/run/docker.sock", "meshery-config:/home/appuser/.meshery/config"},
		Ports:   []string{"9081:9081"},
	},
	"meshery-istio": {
		Image:  "meshery/meshery-istio:stable-latest",
		Labels: []string{"com.centurylinklabs.watchtower.enable=true"},
		Ports:  []string{"10000:10000"},
	},
	"meshery-linkerd": {
		Image:  "meshery/meshery-linkerd:stable-latest",
		Labels: []string{"com.centurylinklabs.watchtower.enable=true"},
		Ports:  []string{"10001:10001"},
	},
	"meshery-consul": {
		Image:  "meshery/meshery-consul:stable-latest",
		Labels: []string{"com.centurylinklabs.watchtower.enable=true"},
		Ports:  []string{"10002:10002"},
	},
	"meshery-nsm": {
		Image:  "meshery/meshery-nsm:stable-latest",
		Labels: []string{"com.centurylinklabs.watchtower.enable=true"},
		Ports:  []string{"10004:10004"},
	},
	"meshery-traefik-mesh": {
		Image:  "meshery/meshery-traefik-mesh:stable-latest",
		Labels: []string{"com.centurylinklabs.watchtower.enable=true"},
		Ports:  []string{"10006:10006"},
	},
	"meshery-kuma": {
		Image:  "meshery/meshery-kuma:stable-latest",
		Labels: []string{"com.centurylinklabs.watchtower.enable=true"},
		Ports:  []string{"10007:10007"},
	},
	"meshery-cilium": {
		Image:  "meshery/meshery-cilium:stable-latest",
		Labels: []string{"com.centurylinklabs.watchtower.enable=true"},
		Ports:  []string{"10012:10012"},
	},
	"watchtower": {
		Image:   "containrrr/watchtower",
		Labels:  []string{"com.centurylinklabs.watchtower.enable=true"},
		Volumes: []string{"/var/run/docker.sock:/var/run/docker.sock"},
		Command: []string{"--label-enable"},
	},
}

// TemplateToken is the template token provided when creating a config file
var TemplateToken = config.Token{
	Name:     "default",
	Location: AuthConfigFile,
}

// BackupConfigFile moves cfgFile to <name>.bak.yaml next to it and leaves an
// empty config at cfgFile to fill in: an empty file, or {} for a .json file,
// which viper can't read when empty. An existing backup is never replaced:
// the next free <name>.bak.<n>.yaml is used instead.
func BackupConfigFile(cfgFile string) {
	dir, file := filepath.Split(cfgFile)
	extension := filepath.Ext(file)
	stem := file[:len(file)-len(extension)]
	bakLocation := filepath.Join(dir, stem+".bak.yaml")
	for n := 1; ; n++ {
		// Stop at the first free name. Any other error is reported by Rename below.
		if _, err := os.Lstat(bakLocation); err != nil {
			break
		}
		bakLocation = filepath.Join(dir, fmt.Sprintf("%s.bak.%d.yaml", stem, n))
	}
	err := os.Rename(cfgFile, bakLocation)
	if err != nil {
		Log.Fatal(err)
	}
	f, err := os.Create(cfgFile)
	if err != nil {
		Log.Fatal(err)
	}
	if strings.EqualFold(extension, ".json") {
		if _, err := f.WriteString("{}\n"); err != nil {
			_ = f.Close()
			Log.Fatal(err)
		}
	}
	if err := f.Close(); err != nil {
		Log.Fatal(err)
	}
}

const (
	tokenName    = "token"
	providerName = "meshery-provider"
)

var seededRand = rand.New(
	rand.NewSource(time.Now().UnixNano()))

// StringWithCharset generates a random string with a given length
func StringWithCharset(length int) string {
	const charset = "abcdefghijklmnopqrstuvwxyz"
	// + "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	b := make([]byte, length)
	for i := range b {
		b[i] = charset[seededRand.Intn(len(charset))]
	}
	return string(b)
}

// SafeClose closes the given io.Closer safely. If co is nil or a typed nil pointer,
// SafeClose returns immediately. If closing returns an error and Log is initialized,
// the error is logged; if Log is nil, the error is dropped silently.
func SafeClose(co io.Closer) {
	if co == nil {
		return
	}
	val := reflect.ValueOf(co)
	switch val.Kind() {
	case reflect.Chan, reflect.Func, reflect.Map, reflect.Pointer, reflect.Slice, reflect.UnsafePointer:
		if val.IsNil() {
			return
		}
	}
	if cerr := co.Close(); cerr != nil {
		if Log != nil {
			Log.Error(cerr)
		}
	}
}

func prereq() ([]byte, []byte, error) {
	ostype, err := exec.Command("uname", "-s").Output()
	if err != nil {
		return nil, nil, errors.Wrap(err, "could not find os type")
	}

	osarch, err := exec.Command("uname", "-m").Output()
	if err != nil {
		return nil, nil, errors.Wrap(err, "could not find os arch type")
	}

	return ostype, osarch, nil
}

// SetFileLocation to set absolute path
func SetFileLocation() error {
	// Find home directory.
	home, err := os.UserHomeDir()
	if err != nil {
		return errors.Wrap(err, "failed to get users home directory")
	}
	MesheryFolder = filepath.Join(home, MesheryFolder)
	DockerComposeFile = filepath.Join(MesheryFolder, DockerComposeFile)
	AuthConfigFile = filepath.Join(MesheryFolder, AuthConfigFile)
	DefaultConfigPath = filepath.Join(MesheryFolder, DefaultConfigPath)
	return nil
}

// openURL opens the given URL in the browser. It is a variable (rather than a direct call to browser.OpenURL) so tests can substitute a fake.
// It must not be swapped from parallel tests.
var openURL = browser.OpenURL

// NavigateToBrowser navigates to the endpoint displaying the Meshery UI in the browser.
func NavigateToBrowser(endpoint string) error {
	return openURL(endpoint)
}

// UploadFileWithParams returns a request configured to upload files with other values
func UploadFileWithParams(uri string, params map[string]string, paramName, path string) (*http.Request, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = file.Close()
	}()
	fileContents, err := io.ReadAll(file)
	if err != nil {
		return nil, err
	}
	// Discovery and registration both send the kubeconfig as "k8sfile".
	if paramName == ParamName {
		fileContents, err = withoutNativeEKS(fileContents)
		if err != nil {
			return nil, err
		}
	}
	fi, err := file.Stat()
	if err != nil {
		return nil, err
	}

	body := new(bytes.Buffer)
	writer := multipart.NewWriter(body)
	part, err := writer.CreateFormFile(paramName, fi.Name())
	if err != nil {
		return nil, err
	}
	_, err = part.Write(fileContents)
	if err != nil {
		return nil, err
	}

	for key, val := range params {
		_ = writer.WriteField(key, val)
	}
	err = writer.Close()
	if err != nil {
		return nil, err
	}

	request, err := NewRequest("POST", uri, body)
	if err != nil {
		return nil, err
	}
	request.Header.Add("Content-Type", writer.FormDataContentType())
	return request, nil
}

// IsValidSubcommand checks if the passed subcommand is supported by the parent command
func IsValidSubcommand(available []*cobra.Command, sub string) bool {
	if sub == "" {
		return false
	}
	for _, s := range available {
		if s != nil && (sub == s.Name() || s.HasAlias(sub)) {
			return true
		}
	}
	return false
}

// SubcommandNames renders the names of available subcommands for use in an
// "invalid subcommand" message, e.g. "generate, list, search, view".
//
// Callers pass the same slice they hand IsValidSubcommand, so the set a command
// advertises cannot drift from the set it accepts. Hand-listing the names in the
// message string is how `mesheryctl relationship` came to offer only "[view]"
// while accepting four subcommands.
func SubcommandNames(available []*cobra.Command) string {
	names := make([]string, 0, len(available))
	for _, s := range available {
		if name := s.Name(); name != "" {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

// ContentTypeIsHTML Checks if the response is an HTML resposnse
func ContentTypeIsHTML(resp *http.Response) bool {
	ctString := strings.Split(resp.Header.Get("Content-Type"), ";")
	if len(ctString) < 1 {
		return false
	}
	if ctString[0] == "text/html" {
		return true
	}
	return false
}

// UpdateMesheryContainers runs the update command for meshery client
func UpdateMesheryContainers() error {
	Log.Info("Updating Meshery now...")

	// Use compose library instead of exec.Command
	composeClient, err := NewComposeClient()
	if err != nil {
		return errors.Wrap(err, SystemError("failed to create compose client"))
	}
	if err := composeClient.Pull(context.Background(), DockerComposeFile); err != nil {
		return errors.Wrap(err, SystemError("failed to start meshery"))
	}
	return nil
}

// AskForConfirmation asks the user for confirmation. A user must type in "yes" or "no" and then press enter. It has fuzzy matching, so "y", "Y", "yes", "YES", and "Yes" all count as confirmations. If the input is not recognized, it will ask again. The function does not return until it gets a valid response from the user.
// A failure to read from stdin (for example EOF in a non-interactive shell) is returned as an error instead of terminating the process.
func AskForConfirmation(s string) (bool, error) {
	return askForConfirmation(os.Stdin, s)
}

// AskForConfirmationContext also returns when the caller cancels while waiting for input.
func AskForConfirmationContext(ctx context.Context, s string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if ctx.Done() == nil {
		return AskForConfirmation(s)
	}

	confirmed, err := askForConfirmation(confirmationInput{ctx: ctx, file: os.Stdin}, s)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return false, ctxErr
	}
	return confirmed, err
}

type confirmationInput struct {
	ctx  context.Context
	file *os.File
}

func askForConfirmation(input io.Reader, s string) (bool, error) {
	reader := bufio.NewReader(input)

	for {
		fmt.Printf("%s [y/n]? ", s)

		// An answer typed just before the input ends, with no newline after
		// it (printf y | ...), is still an answer.
		response, err := reader.ReadString('\n')
		if err != nil && (response == "" || !errors.Is(err, io.EOF)) {
			return false, ErrReadInput(err)
		}

		response = strings.ToLower(strings.TrimSpace(response))

		switch response {
		case "y", "yes":
			return true, nil
		case "n", "no":
			return false, nil
		}
		if err != nil {
			return false, ErrReadInput(err)
		}
	}
}

// CreateConfigFile creates config file in Meshery Folder
func CreateConfigFile() error {
	if _, err := os.Stat(DefaultConfigPath); os.IsNotExist(err) {
		file, err := os.Create(DefaultConfigPath)
		if err != nil {
			return err
		}
		if err := file.Close(); err != nil {
			return err
		}
	}
	return nil
}

// ValidateURL validates url provided for meshery backend to mesheryctl context
func ValidateURL(URL string) error {
	ParsedURL, err := url.ParseRequestURI(URL)
	if err != nil {
		return ErrParsingUrl(err)
	}
	// Without "//", a host:port such as localhost:9081 parses as scheme
	// "localhost" and no host. Host keeps the port, so check Hostname.
	if ParsedURL.Hostname() == "" {
		return ErrParsingUrl(fmt.Errorf("%s has no host; start the URL with http:// or https://", URL))
	}
	if ParsedURL.Scheme != "http" && ParsedURL.Scheme != "https" {
		return ErrParsingUrl(fmt.Errorf("%s is not a supported protocol", ParsedURL.Scheme))
	}
	// A Docker system start rejects such a port later (endpointHostPort), so
	// reject it before it is saved.
	if port := ParsedURL.Port(); port != "" {
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			// Name only the port: the URL may carry credentials.
			return ErrParsingUrl(fmt.Errorf("port %s is not between 1 and 65535", port))
		}
	}
	return nil
}

// TruncateID shortens an id to at most 8 characters.
func TruncateID(id string) string {
	if len(id) <= 8 {
		return id
	}
	return id[:8]
}

// FormatTime formats a nullable timestamp with layout, returning fallback when t is nil or zero.
func FormatTime(t *time.Time, layout, fallback string) string {
	// A zero time is an unset timestamp (a non-pointer field the server left
	// empty), so it is missing just like a nil one, not 0001-01-01 00:00:00.
	if t == nil || t.IsZero() {
		return fallback
	}
	return t.Format(layout)
}

// FormatUUID returns the string form of a nullable UUID, or fallback when id is nil.
func FormatUUID(id *core.Uuid, fallback string) string {
	if id == nil {
		return fallback
	}
	return id.String()
}

func BoldString(s string) string {
	return fmt.Sprintf("\033[1m%s\033[0m", s)
}

// ClearLine clears the last line from output
func ClearLine() {
	clearCmd := exec.Command("clear", "-x") // for UNIX-like systems
	if runtime.GOOS == "windows" {
		clearCmd = exec.Command("cmd", "/c", "cls") // for Windows
	}
	clearCmd.Stdout = os.Stdout
	err := clearCmd.Run()
	if err != nil {
		Log.Error(ErrClearLine(err))
		return
	}
}

// StringInSlice checks if a string is present in a slice
func StringInSlice(str string, slice []string) bool {
	for _, ele := range slice {
		if ele == str {
			return true
		}
	}
	return false
}

// GetID returns a array of IDs from meshery server endpoint /api/{configurations}
func GetID(mesheryServerUrl, configuration string) ([]string, error) {
	populatePrefix := ""
	if configuration == "pattern" {
		populatePrefix = "populate=pattern_file&"
	}
	configType := configuration + "s"
	var idList []string
	seen := map[string]bool{}

	const pageSize = 10000
	const maxPages = 50

	var totalCount int64
	var hasTotalCount bool
	completed := false

	for page := 0; page < maxPages; page++ {
		var url string
		if page == 0 {
			url = fmt.Sprintf("%s/api/%s?%spagesize=%d", mesheryServerUrl, configuration, populatePrefix, pageSize)
		} else {
			url = fmt.Sprintf("%s/api/%s?%spagesize=%d&page=%d", mesheryServerUrl, configuration, populatePrefix, pageSize, page)
		}

		req, err := NewRequest("GET", url, nil)
		if err != nil {
			return idList, err
		}

		res, err := MakeRequest(req)
		if err != nil {
			return idList, err
		}

		body, err := io.ReadAll(res.Body)
		_ = res.Body.Close()
		if err != nil {
			return idList, ErrReadResponseBody(err)
		}

		var dat map[string]interface{}
		if err = encoding.Unmarshal(body, &dat); err != nil {
			return idList, ErrUnmarshal(errors.Wrap(err, "failed to unmarshal response body"))
		}
		if dat == nil {
			if page == 0 {
				return idList, ErrNotFound(errors.New("no data found"))
			}
			completed = true
			break
		}
		if dat[configType] == nil {
			if page == 0 {
				return idList, ErrNotFound(errors.New("no results found"))
			}
			completed = true
			break
		}

		configs, ok := dat[configType].([]interface{})
		if !ok {
			if page == 0 {
				return idList, ErrNotFound(errors.New("no results found"))
			}
			return idList, ErrInvalidAPIResponse(errors.New("expected an array of results"))
		}

		for _, config := range configs {
			m, ok := config.(map[string]interface{})
			if !ok {
				continue
			}
			id, ok := m["id"].(string)
			if !ok || id == "" || seen[id] {
				continue
			}
			seen[id] = true
			idList = append(idList, id)
		}

		if count, ok := ParseTotalCount(dat); ok {
			totalCount, hasTotalCount = count, true
		}
		if hasTotalCount {
			if int64(len(idList)) >= totalCount || len(configs) == 0 {
				completed = true
				break
			}
		} else if len(configs) < pageSize {
			completed = true
			break
		}
	}

	if hasTotalCount && int64(len(idList)) < totalCount {
		return idList, ErrIDLookupIncomplete(totalCount, int64(len(idList)))
	}
	if !completed {
		return idList, ErrIDLookupPageLimit(int64(len(idList)))
	}

	return idList, nil
}

// ParseTotalCount reads the total item count from a paginated list response,
// accepting both the current "totalCount" field and the legacy "total_count" field.
func ParseTotalCount(dat map[string]interface{}) (int64, bool) {
	for _, key := range []string{"totalCount", "total_count"} {
		if v, ok := dat[key]; ok && v != nil {
			switch val := v.(type) {
			case float64:
				return int64(val), true
			case int:
				return int64(val), true
			case int64:
				return val, true
			case string:
				if parsed, err := strconv.ParseInt(val, 10, 64); err == nil {
					return parsed, true
				}
			}
		}
	}
	return 0, false
}

// getNameIDs reads every page of the list once. It rejects a list that changes
// while it is read: a page that reports a different total, or repeats an ID
// already seen, means the pages do not describe one list.
//
// search, when set, is passed to the server, which matches it against item
// names. A name lookup uses it to re-read only the part of the list that can
// match the name, instead of transferring every stored item a second time.
func getNameIDs(mesheryServerUrl, configuration, search string) (map[string][]string, error) {
	return scanNamePages(mesheryServerUrl, configuration, search, 10000, 50)
}

// scanNamePages is getNameIDs with explicit page bounds so tests can drive the
// page-size and page-limit boundaries without a huge fixture.
func scanNamePages(mesheryServerUrl, configuration, search string, pageSize, maxPages int) (map[string][]string, error) {
	configType := configuration + "s"
	nameIdMap := make(map[string][]string)
	seen := map[string]bool{}

	var (
		totalCount    int64
		hasTotalCount bool
		firstTotal    int64
		hasFirstTotal bool
	)
	// exhausted records that the server confirmed the end of the list with an
	// empty page, or with a short page after the reported total was reached.
	exhausted := false
	// stable records that every page so far described the same list. A page
	// that changes the reported total, or repeats an ID, breaks that.
	stable := true

	// maxPages full pages are read, plus one confirmation page: a full page
	// that reaches totalCount can still hide a row moved by a concurrent
	// insert, so the next page must confirm the list ended.
	for page := 0; page <= maxPages; page++ {
		endpoint := fmt.Sprintf("%s/api/%s?pagesize=%d", mesheryServerUrl, configuration, pageSize)
		if search != "" {
			endpoint += "&search=" + url.QueryEscape(search)
		}
		if page > 0 {
			endpoint += fmt.Sprintf("&page=%d", page)
		}

		req, err := NewRequest("GET", endpoint, nil)
		if err != nil {
			return nil, err
		}

		res, err := MakeRequest(req)
		if err != nil {
			return nil, err
		}

		body, err := io.ReadAll(res.Body)
		_ = res.Body.Close()
		if err != nil {
			return nil, ErrReadResponseBody(err)
		}

		var dat map[string]interface{}
		if err = encoding.Unmarshal(body, &dat); err != nil {
			return nil, ErrUnmarshal(errors.Wrap(err, "failed to unmarshal response body"))
		}
		if dat == nil || dat[configType] == nil {
			if page == 0 {
				return nil, ErrNotFound(errors.New("no results found"))
			}
			exhausted = true
			break
		}

		configs, ok := dat[configType].([]interface{})
		if !ok {
			return nil, ErrInvalidAPIResponse(errors.New("expected an array of results"))
		}

		added := 0
		for _, config := range configs {
			m, ok := config.(map[string]interface{})
			if !ok {
				continue
			}
			// An empty name is a stored value: the import path accepts a
			// filter whose YAML name is empty. Keep its ID under "" so the
			// number of IDs still matches the reported total.
			name, _ := m["name"].(string)
			id, ok := m["id"].(string)
			if !ok || id == "" {
				continue
			}
			if seen[id] {
				// Offset paging cannot repeat an ID unless the list shifted
				// between requests, so the pages are not one consistent view.
				stable = false
				continue
			}
			seen[id] = true
			nameIdMap[name] = append(nameIdMap[name], id)
			added++
		}

		if count, ok := ParseTotalCount(dat); ok {
			if !hasFirstTotal {
				firstTotal, hasFirstTotal = count, true
			} else if count != firstTotal {
				// A changed total means items were added or removed while the
				// pages were being read.
				stable = false
			}
			totalCount, hasTotalCount = count, true
		}
		if len(configs) == 0 {
			exhausted = true
			break
		}
		if hasTotalCount {
			// A full page can end at totalCount while a concurrent insert
			// moved an older row behind the next offset. Only a short page
			// can end the list once totalCount is reached.
			if len(configs) < pageSize && int64(len(seen)) >= totalCount {
				exhausted = true
				break
			}
		} else if len(configs) < pageSize {
			exhausted = true
			break
		}
		// A page that adds nothing new would repeat forever; stop and let the
		// checks below report whether the list is known to be incomplete.
		if added == 0 {
			break
		}
	}

	if !stable {
		return nil, ErrIDLookupUnstable(int64(len(seen)))
	}
	// A truncated list cannot prove that a name is unique, so refuse to
	// resolve from it rather than accepting a match that might have a
	// same-named sibling on a later page.
	if hasTotalCount && int64(len(seen)) < totalCount {
		return nil, ErrIDLookupIncomplete(totalCount, int64(len(seen)))
	}
	// An unconfirmed final page at the scan limit is refused even when its
	// count matches the reported total: a full page reaching the total can
	// hide a row moved by a concurrent write, so only the confirmation page
	// proves the list ended.
	if !exhausted && len(seen) >= maxPages*pageSize {
		return nil, ErrIDLookupPageLimit(int64(len(seen)))
	}
	return nameIdMap, nil
}

// relevantNames keeps only the names a query for args can resolve: the exact
// name and every longer name sharing it as a prefix.
func relevantNames(m map[string][]string, args string) map[string][]string {
	relevant := make(map[string][]string)
	for name, ids := range m {
		if name == args || strings.HasPrefix(name, args) {
			relevant[name] = ids
		}
	}
	return relevant
}

// searchableName reports whether the server's name search can be trusted to
// find every literal match of args. The Local provider lowercases stored names
// in SQL, and SQLite's built-in lower folds ASCII only, so a non-ASCII argument
// could be folded differently there than in Go and be left out of the results.
func searchableName(args string) bool {
	for _, r := range args {
		if r > unicode.MaxASCII {
			return false
		}
	}
	return true
}

// countNameIDs returns the number of IDs across every name.
func countNameIDs(m map[string][]string) int {
	n := 0
	for _, ids := range m {
		n += len(ids)
	}
	return n
}

// DeleteConfiguration deletes configuration from meshery server endpoint /api/{configurations}/{id}
func DeleteConfiguration(mesheryServerUrl, id, configuration string) error {
	url := mesheryServerUrl + "/api/" + configuration + "/" + id
	req, err := NewRequest("DELETE", url, nil)
	if err != nil {
		return err
	}

	res, err := MakeRequest(req)
	if err != nil {
		return err
	}
	defer SafeClose(res.Body)
	if res.StatusCode < http.StatusOK || res.StatusCode >= http.StatusMultipleChoices {
		return ErrResponseStatus(res.StatusCode)
	}
	return nil
}

// ValidId - Check if args is a valid ID or a valid ID prefix and returns the full ID.
// An exact ID match wins; a prefix shared by more than one ID is rejected as ambiguous.
func ValidId(mesheryServerUrl, args string, configuration string) (string, bool, error) {
	isID := false
	if strings.TrimSpace(args) == "" {
		return "", false, ErrInvalidArgument(errors.New("name or ID cannot be empty"))
	}
	configID, err := GetID(mesheryServerUrl, configuration)
	if err == nil {
		var matches []string
		for _, id := range configID {
			if id == args {
				matches = []string{id}
				break
			}
			if strings.HasPrefix(id, args) {
				matches = append(matches, id)
			}
		}
		if len(matches) > 1 {
			return "", false, ErrAmbiguousID(args, matches)
		}
		if len(matches) == 1 {
			args = matches[0]
		}
	} else {
		return "", false, err
	}
	isID, err = regexp.MatchString("^[a-fA-F0-9]{8}-[a-fA-F0-9]{4}-4[a-fA-F0-9]{3}-[8|9|aA|bB][a-fA-F0-9]{3}-[a-fA-F0-9]{12}$", args)
	if err != nil {
		return "", false, ErrInvalidNameOrID(err)
	}
	return args, isID, nil
}

// resolveName picks the one resource a name query identifies in one view of
// the list.
func resolveName(nameIdMap map[string][]string, args string) (string, string, bool, error) {
	// An exact name is not ambiguous with the prefixes that extend it,
	// mirroring ValidId's exact-match precedence - but only when exactly one
	// resource carries it. Duplicate names are allowed, so several IDs for
	// the exact name are an ambiguity too.
	if ids := nameIdMap[args]; len(ids) == 1 {
		return args, ids[0], true, nil
	} else if len(ids) > 1 {
		return "", "", false, ErrDuplicateName(args, ids)
	}

	// A map iteration has no stable order, so collecting every prefix match
	// and only deciding once the set is known is what keeps a shared prefix
	// from selecting a different resource on each run.
	type matchedName struct{ name, id string }
	var found []matchedName
	for name, ids := range nameIdMap {
		if strings.HasPrefix(name, args) {
			for _, id := range ids {
				found = append(found, matchedName{name: name, id: id})
			}
		}
	}
	sort.Slice(found, func(i, j int) bool {
		if found[i].name != found[j].name {
			return found[i].name < found[j].name
		}
		return found[i].id < found[j].id
	})

	switch len(found) {
	case 0:
		return "", "", false, nil
	case 1:
		return found[0].name, found[0].id, true, nil
	default:
		names := make([]string, len(found))
		ids := make([]string, len(found))
		for i, match := range found {
			names[i] = match.name
			ids[i] = match.id
		}
		return "", "", false, ErrAmbiguousName(args, names, ids)
	}
}

// ValidName - Check if args is a valid name or a valid name prefix and returns the full name and ID.
//
// Name resolution feeds a destructive command, so a successful answer must
// describe one consistent list. Offset paging alone cannot prove a name
// unique: a write between page requests can move an unread item behind an
// offset already fetched while the reported total stays the same.
func ValidName(mesheryServerUrl, args string, configuration string) (string, string, bool, error) {
	first, err := getNameIDs(mesheryServerUrl, configuration, "")
	if err != nil {
		return "", "", false, err
	}

	name, id, ok, err := resolveName(first, args)
	if err != nil || !ok {
		// An unresolved query deletes nothing, so it does not pay for the
		// second read that a resolution uses for confirmation.
		return name, id, ok, err
	}

	// The resolved name is about to delete something, so confirm that a
	// second read still resolves the query to the same resource. Comparing
	// the resolution rather than the raw match set keeps a longer name that
	// appears later from blocking an exact-match delete, while a prefix that
	// became ambiguous still stops it.
	search := ""
	if searchableName(args) {
		// Asking the server to search keeps the confirmation to the names
		// that can match instead of transferring the whole list again.
		search = args
	}
	second, err := getNameIDs(mesheryServerUrl, configuration, search)
	if err != nil {
		return "", "", false, err
	}
	confirmedName, confirmedID, confirmed, confirmErr := resolveName(second, args)
	if confirmErr != nil {
		return "", "", false, confirmErr
	}
	if !confirmed || confirmedName != name || confirmedID != id {
		return "", "", false, ErrIDLookupUnstable(int64(countNameIDs(relevantNames(first, args))))
	}
	return name, id, true, nil
}

// AskForInput asks the user for an input and checks if it is in the available values.
// It asks again when the input is not one of the allowed values. A failure to read from stdin is returned as an error instead of terminating the process.
func AskForInput(prompt string, allowed []string) (string, error) {
	reader := bufio.NewReader(os.Stdin)

	for {
		fmt.Printf("%s %s: ", prompt, allowed)

		// As in askForConfirmation, an answer before the end of input counts.
		response, err := reader.ReadString('\n')
		if err != nil && (response == "" || !errors.Is(err, io.EOF)) {
			return "", ErrReadInput(err)
		}

		response = strings.ToLower(strings.TrimSpace(response))

		if StringInSlice(response, allowed) {
			return response, nil
		}
		if err != nil {
			return "", ErrReadInput(err)
		}
		fmt.Printf("Invalid response %q. Allowed responses: %s\n", response, allowed)
	}
}

// RunSelectPrompt displays a selection prompt with the given label and items.
// Returns the selected index or ErrPromptCancelled if the user cancels (Ctrl+C/Ctrl+D).
func RunSelectPrompt(label string, items []string) (int, error) {
	prompt := promptui.Select{
		Label: label,
		Items: items,
	}
	i, _, err := prompt.Run()
	if err != nil {
		return 0, ErrPromptCancelled()
	}
	return i, nil
}

// ParseURLGithub checks URL and returns raw repo, path, error
func ParseURLGithub(URL string) (string, string, error) {
	// GitHub URL:
	// - https://github.com/meshery/meshery/blob/master/.goreleaser.yml
	parsedURL, err := url.Parse(URL)
	if err != nil {
		return "", "", ErrParsingUrl(fmt.Errorf("failed to retrieve file from URL: %s", URL))
	}
	host := strings.ToLower(parsedURL.Hostname())
	scheme := strings.ToLower(parsedURL.Scheme)
	if port := parsedURL.Port(); port != "" && (port != "443" || scheme != "https") {
		return URL, "", ErrParsingUrl(errors.New("only github urls are supported"))
	}
	path := parsedURL.Path
	paths := strings.Split(path, "/") // "", owner, repo, ...
	switch host {
	case "github.com":
		// owner/repo/{blob|raw}/ref/file: drop only the marker that follows
		// owner/repo. A directory named blob further down the path is part of the
		// file path and must be kept. blob is always a marker, so
		// owner/repo/blob/main (no file) still fails the length check below. raw
		// is a marker only when a ref and a file follow it; otherwise, as before,
		// owner/repo/raw/file.yaml means ref "raw" and file file.yaml.
		if len(paths) > 3 && (paths[3] == "blob" || (paths[3] == "raw" && len(paths) >= 6)) {
			paths = append(paths[:3:3], paths[4:]...)
		}
		if len(paths) < 5 {
			return "", "", ErrParsingUrl(fmt.Errorf("failed to retrieve file from URL: %s", URL))
		}
		resURL := "https://" + host + strings.Join(paths[:4], "/")
		return resURL, strings.Join(paths[4:], "/"), nil
	case "raw.githubusercontent.com":
		if len(paths) < 5 {
			return "", "", ErrParsingUrl(fmt.Errorf("failed to retrieve file from URL: %s", URL))
		}
		resURL := "https://" + "raw.githubusercontent.com" + path
		return resURL, "", nil
	}
	return URL, "", ErrParsingUrl(errors.New("only github urls are supported"))
}

// CreateDefaultSpinner creates a spinner that indicates an ongoing process on the CLI
func CreateDefaultSpinner(suffix string, finalMsg string) *spinner.Spinner {
	s := spinner.New(spinner.CharSets[11], 100*time.Millisecond)

	s.Suffix = " " + suffix
	s.FinalMSG = finalMsg + "\n"
	return s
}

// GetSessionData gets Meshery session data/details (adapters)
func GetSessionData(mctlCfg *config.MesheryCtlConfig) (*models.Preference, error) {
	return GetSessionDataWithContext(context.Background(), mctlCfg)
}

// GetSessionDataWithContext is GetSessionData bounded by ctx. A diagnostic such
// as `mesheryctl system doctor`/`system check` passes a context with a deadline
// so a server that accepts the connection but never answers /api/system/sync
// fails instead of hanging the run. The deadline rides on the request, so the
// shared request client honours it without changing the timeout for every other
// caller of GetSessionData.
func GetSessionDataWithContext(ctx context.Context, mctlCfg *config.MesheryCtlConfig) (*models.Preference, error) {
	path := mctlCfg.GetBaseMesheryURL() + "/api/system/sync"
	req, err := NewRequest("GET", path, nil)
	if err != nil {
		// NewRequest already returns coded errors (auth vs. request creation); preserve them.
		return nil, err
	}

	res, err := MakeRequest(req.WithContext(ctx))
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()

	body, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, ErrReadResponseBody(err)
	}

	prefs := &models.Preference{}
	if err := encoding.Unmarshal(body, prefs); err != nil {
		return nil, ErrUnmarshal(err)
	}

	return prefs, nil
}

// ContainsStringPrefix takes a string slice and a string and returns true if it is present
func ContainsStringPrefix(arr []string, str string) bool {
	for _, el := range arr {
		if strings.HasPrefix(el, str) {
			return true
		}
	}

	return false
}

// TransformYAML takes in:
//
//	yamlByt - YAML Byte slice that needs to be modified
//	transform - function that will be executed on that value, the returned value will replace the current value
//	keys - takes in a series of keys which are supposed to be nested, numbers can also be passed to access an array
func TransformYAML(yamlByt []byte, transform func(interface{}) (interface{}, error), keys ...string) ([]byte, error) {
	var data map[string]interface{}

	err := yaml.Unmarshal(yamlByt, &data)
	if err != nil {
		return nil, err
	}

	data = RecursiveCastMapStringInterfaceToMapStringInterface(data)

	val, ok := MapGet(data, keys...)
	if !ok {
		return nil, fmt.Errorf("invalid path")
	}

	transformed, err := transform(val)
	if err != nil {
		return nil, err
	}

	MapSet(data, transformed, keys...)

	return yaml.Marshal(data)
}

// MapGet takes in the map keys - each key goes one level deeper in the map
func MapGet(mp map[string]interface{}, key ...string) (interface{}, bool) {
	if mp == nil {
		return nil, false
	}

	if len(key) == 0 {
		return mp, true
	}

	if len(key) == 1 {
		val, ok := mp[key[0]]
		return val, ok
	}

	val, ok := mp[key[0]]
	if !ok {
		return mp, false
	}

	switch v := val.(type) {
	case map[string]interface{}:
		return MapGet(v, key[1:]...)
	case []interface{}:
		// Check if we can find key in the nested structure
		if len(key) < 2 {
			return mp, false
		}

		// Check if the key[1] is of type uint, if it is then
		keyNum, err := strconv.Atoi(key[1])
		if err != nil {
			return mp, false
		}

		if keyNum >= len(v) {
			return mp, false
		}

		valMapM, ok := v[keyNum].(map[string]interface{})
		if !ok {
			return mp, false
		}

		return MapGet(valMapM, key[2:]...)
	case []map[string]interface{}:
		// Check if we can find key in the nested structure
		if len(key) < 2 {
			return mp, false
		}

		// Check if the key[1] is of type uint, if it is then
		keyNum, err := strconv.Atoi(key[1])
		if err != nil {
			return mp, false
		}

		if keyNum >= len(v) {
			return mp, false
		}

		return MapGet(v[keyNum], key[2:]...)
	}

	return mp, true
}

// MapSet takes in the map that needs to be manipulated, the value that needs to
// be assgined to be assigned and the key - each key goes one level deeper in the map
func MapSet(mp map[string]interface{}, value interface{}, key ...string) {
	var _mapSet func(map[string]interface{}, interface{}, ...string) map[string]interface{}

	_mapSet = func(mp map[string]interface{}, value interface{}, key ...string) map[string]interface{} {
		if mp == nil {
			return nil
		}

		if len(key) == 0 {
			return mp
		}

		if len(key) == 1 {
			mp[key[0]] = value
			return mp
		}

		val, ok := mp[key[0]]
		if !ok {
			return mp
		}

		switch v := val.(type) {
		case map[string]interface{}:
			mp[key[0]] = _mapSet(v, value, key[1:]...)
			return mp
		case []interface{}:
			// Check if we can find key in the nested structure
			if len(key) < 2 {
				return mp
			}

			// Check if the key[1] is of type uint, if it is then
			keyNum, err := strconv.Atoi(key[1])
			if err != nil {
				return mp
			}

			if keyNum >= len(v) {
				return mp
			}

			valMapM, ok := v[keyNum].(map[string]interface{})
			if !ok {
				return mp
			}

			v[keyNum] = _mapSet(valMapM, value, key[2:]...)

			mp[key[0]] = v

			return mp
		case []map[string]interface{}:
			// Check if we can find key in the nested structure
			if len(key) < 2 {
				return mp
			}

			// Check if the key[1] is of type uint, if it is then
			keyNum, err := strconv.Atoi(key[1])
			if err != nil {
				return mp
			}

			if keyNum >= len(v) {
				return mp
			}

			v[keyNum] = _mapSet(v[keyNum], value, key[2:]...)

			mp[key[0]] = v

			return mp
		}

		return mp
	}

	_mapSet(mp, value, key...)
}

// RecursiveCastMapStringInterfaceToMapStringInterface will convert a
// map[string]interface{} recursively => map[string]interface{}
func RecursiveCastMapStringInterfaceToMapStringInterface(in map[string]interface{}) map[string]interface{} {
	res := ConvertMapInterfaceMapString(in)
	out, ok := res.(map[string]interface{})
	if !ok {
		fmt.Println("failed to cast")
	}

	return out
}

// ConvertMapInterfaceMapString converts map[interface{}]interface{} => map[string]interface{}
//
// It will also convert []interface{} => []string
func ConvertMapInterfaceMapString(v interface{}) interface{} {
	switch x := v.(type) {
	case map[interface{}]interface{}:
		m := map[string]interface{}{}
		for k, v2 := range x {
			switch k2 := k.(type) {
			case string:
				m[k2] = ConvertMapInterfaceMapString(v2)
			default:
				m[fmt.Sprint(k)] = ConvertMapInterfaceMapString(v2)
			}
		}
		v = m

	case []interface{}:
		for i, v2 := range x {
			x[i] = ConvertMapInterfaceMapString(v2)
		}

	case map[string]interface{}:
		for k, v2 := range x {
			x[k] = ConvertMapInterfaceMapString(v2)
		}
	}

	return v
}

// SetOverrideValues returns the value overrides based on current context to install/upgrade helm chart
func SetOverrideValues(ctx *config.Context, mesheryImageVersion, callbackURL, providerURL string) map[string]interface{} {
	// first initialize all the components' "enabled" field to false
	// this matches to the components listed in install/kubernetes/helm/meshery/values.yaml
	valueOverrides := map[string]interface{}{
		"meshery-istio": map[string]interface{}{
			"enabled": false,
		},
		"meshery-cilium": map[string]interface{}{
			"enabled": false,
		},
		"meshery-linkerd": map[string]interface{}{
			"enabled": false,
		},
		"meshery-consul": map[string]interface{}{
			"enabled": false,
		},
		"meshery-kuma": map[string]interface{}{
			"enabled": false,
		},
		"meshery-nsm": map[string]interface{}{
			"enabled": false,
		},
		"meshery-traefik-mesh": map[string]interface{}{
			"enabled": false,
		},
	}

	envOverrides := make(map[string]any)
	chartQuotesEnv := chartQuotesEnvValues(mesheryImageVersion)

	setToEnvMap := func(key string, value any) {
		// Ensure the environment variable value is a string.
		// If the value is not a string (e.g., an int or bool), Helm will render it as a raw type,
		// causing Kubernetes to fail with an error like:
		// "Deployment in version 'v1' cannot be handled as a Deployment:
		//  json: cannot unmarshal number into Go struct field
		//  EnvVar.spec.template.spec.containers.env.value of type string"
		strVal := ""
		switch v := value.(type) {
		case string:
			strVal = v
		default:
			strVal = fmt.Sprintf("%v", v)
		}

		// Helper to detect numeric strings
		isNumeric := func(s string) bool {
			_, err := strconv.ParseFloat(s, 64)
			return err == nil
		}

		// Define values that need quoting (even if already strings)
		shouldQuote := func(s string) bool {
			lower := strings.ToLower(s)
			return lower == "true" || lower == "false" ||
				lower == "yes" || lower == "no" ||
				isNumeric(s)
		}

		// we need this because even if value is a string, but contains numeric or boolean
		// when pass to helm error described above occurs. Charts that quote env values
		// themselves would quote it a second time, so the pod would get "true" with the
		// quotes, which the server does not read as true.
		if !chartQuotesEnv && shouldQuote(strVal) {
			envOverrides[key] = fmt.Sprintf("\"%s\"", strVal)
		} else {
			envOverrides[key] = strVal
		}
	}

	// set the "enabled" field to true only for the components listed in the context
	for _, component := range ctx.GetComponents() {
		if _, ok := valueOverrides[component]; ok {
			valueOverrides[component] = map[string]interface{}{
				"enabled": true,
			}
		}
	}

	// set the meshery image version
	valueOverrides["image"] = map[string]interface{}{
		"tag": ctx.GetChannel() + "-" + mesheryImageVersion,
	}

	// set the provider
	if ctx.GetProvider() != "" {
		setToEnvMap(constants.ProviderENV, ctx.GetProvider())
	}

	if callbackURL != "" {
		setToEnvMap(constants.CallbackURLENV, callbackURL)
	}

	if providerURL != "" {
		setToEnvMap(constants.ProviderURLsENV, providerURL)
	}

	// disable the operator
	if ctx.GetOperatorStatus() == "disabled" {
		setToEnvMap("DISABLE_OPERATOR", "true")
	}

	if len(ctx.GetEnvs()) > 0 {
		for k, v := range ctx.GetEnvs() {
			// use to upper here, as meshery keeps its context yaml lowercased
			setToEnvMap(strings.ToUpper(k), v)
		}
	}

	if len(envOverrides) > 0 {
		valueOverrides["env"] = envOverrides
	}

	return valueOverrides
}

// firstChartQuotingEnv is the first Meshery chart version whose Deployment
// renders each env value with `| quote`. Older charts write the value as is, so a
// value such as true or 8080 has to arrive already quoted to stay a string. The
// "-0" prerelease is the lowest v1.0.88 version, so release candidates of
// v1.0.88, which already carry the quoting template, count as quoting too.
var firstChartQuotingEnv = semver.MustParse("v1.0.88-0")

// chartQuotesEnvValues reports whether the Meshery chart installed for version
// quotes env values itself. "latest" and an empty version install the newest chart.
// A version that is not semver is treated the same way: Helm chart versions are
// semver, so such a version cannot select an older chart.
func chartQuotesEnvValues(version string) bool {
	if version == "" || version == "latest" {
		return true
	}
	v, err := semver.NewVersion(version)
	if err != nil {
		return true
	}
	return !v.LessThan(firstChartQuotingEnv)
}

// CheckFileExists checks if the given file exists in system or not
func CheckFileExists(name string) (bool, error) {
	_, err := os.Stat(name)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return false, fmt.Errorf("%s does not exist", name)
	}
	return false, errors.Wrap(err, fmt.Sprintf("Failed to read/fetch the file %s", name))
}

// HandlePagination handles interactive pagination and prints the content in the terminal.
// If no footer is provided, it will be omitted.
// Pagination allows users to navigate through the data using Enter or ↓ to continue,
// Esc or Ctrl+C (Ctrl+Cmd for OS users) to exit.
func HandlePagination(pageSize int, component string, totalCount int64, data [][]string, header []string, footer ...[]string) error {
	startIndex := 0
	endIndex := min(len(data), startIndex+pageSize)

	for {
		// Clear the entire terminal screen
		ClearLine()
		remaining := len(data) - endIndex

		DisplayCount(component, max(totalCount, int64(len(data))))
		_, _ = whiteBoardPrinter.Fprintln(os.Stdout, "Page:", startIndex/pageSize+1)

		if len(footer) > 0 {
			PrintToTable(header, data[startIndex:endIndex], footer[0])
		} else {
			PrintToTable(header, data[startIndex:endIndex], nil)
		}

		// No user interaction required if no more data to display
		if !hasDataToDisplay(len(data), remaining, startIndex, pageSize) {
			break
		}

		// Same reasoning as display.listPageHandler: without a terminal there is
		// nobody to press the key, and keyboard.GetKeys fails on /dev/tty rather
		// than blocking. Stop after this page instead of turning a successful
		// listing into a non-zero exit.
		if !IsInteractiveTerminal() {
			Log.Infof(
				"Showing page %d only: paging through results needs an interactive terminal. Use --page to select a page.",
				startIndex/pageSize+1,
			)
			break
		}

		keysEvents, err := keyboard.GetKeys(10)
		if err != nil {
			return err
		}

		defer func() {
			_ = keyboard.Close()
		}()

		event := <-keysEvents
		if event.Err != nil {
			Log.Error(fmt.Errorf("unable to capture keyboard events"))
			break
		}

		if event.Key == keyboard.KeyEsc || event.Key == keyboard.KeyCtrlC {
			break
		}

		if event.Key == keyboard.KeyEnter || event.Key == keyboard.KeyArrowDown {
			startIndex += pageSize
			endIndex = min(len(data), startIndex+pageSize)
		}

		if startIndex >= len(data) {
			break
		}
	}
	return nil
}

func hasDataToDisplay(length int, remaining int, startIndex int, pageSize int) bool {
	if length <= pageSize {
		return false
	}
	if remaining <= pageSize && startIndex+pageSize >= length {
		return false
	}
	return true
}

func FindInSlice(key string, items []string) (int, bool) {
	for idx, item := range items {
		if item == key {
			return idx, true
		}
	}
	return -1, false
}

func DisplayCount(component string, count int64) {
	display := fmt.Sprintf("Total number of %ss: %d", strings.TrimSuffix(component, "s"), count)
	if count == 0 {
		display = fmt.Sprintf("No %ss found", strings.TrimSuffix(component, "s"))
	}
	_, _ = whiteBoardPrinter.Fprintln(os.Stdout, display)
}

func GetPageQueryParameter(cmd *cobra.Command, page int) string {
	if !cmd.Flags().Changed("page") {
		return "pagesize=all"
	}
	return fmt.Sprintf("page=%d", page-1)
}

func IsValidUrl(path string) bool {
	u, err := url.Parse(path)
	if err != nil {
		return false
	}
	return u.Scheme != "" && u.Host != ""
}

// IsRemoteURL reports whether path is an absolute HTTP(S) URL.
//
// Unlike IsValidUrl, which accepts any scheme that carries a host, this helper
// distinguishes an unsupported scheme from a local path, so callers can report
// a clear error instead of handing the value to the server as a fetchable URL or
// reading it from disk as a file.
//
// A URL scheme only marks a remote value when it is followed by "//": without
// that, the colon is part of a local file name such as model:v1.tar. The
// exception is http and https, which always name a URL, so a value without a
// host is an error rather than a local path. A single-letter scheme is treated
// as a Windows drive letter, not a scheme.
func IsRemoteURL(path string) (bool, error) {
	u, err := url.Parse(path)
	if err != nil {
		scheme, rest, hasScheme := strings.Cut(path, ":")
		if hasScheme {
			if strings.EqualFold(scheme, "http") || strings.EqualFold(scheme, "https") {
				return false, ErrParsingUrl(err)
			}
			if len(scheme) > 1 && strings.HasPrefix(rest, "//") {
				return false, ErrParsingUrl(fmt.Errorf("unsupported URL scheme %q: only http and https are supported", scheme))
			}
		}
		return false, nil
	}
	if u.Scheme == "" {
		return false, nil
	}

	// Windows drive letter, e.g. C:\designs\app.yaml or C:/designs/app.yaml.
	if len(u.Scheme) == 1 {
		return false, nil
	}

	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		// An HTTP(S) value always names a URL, with or without "//", so a
		// missing host is an error rather than a local path.
		if u.Hostname() == "" {
			return false, ErrParsingUrl(fmt.Errorf("URL %q has no host: use a remote address such as https://example.com/model", path))
		}
		return true, nil
	}

	// Any other scheme only marks a URL when "//" immediately follows its colon;
	// otherwise the colon belongs to a local file name such as backup:2026.tar.
	schemeEnd := strings.IndexByte(path, ':')
	if schemeEnd < 0 || !strings.HasPrefix(path[schemeEnd+1:], "//") {
		return false, nil
	}

	return false, ErrParsingUrl(fmt.Errorf("unsupported URL scheme %q: only http and https are supported", u.Scheme))
}

// GetCurrentK8sContext gets current k8s context
func GetCurrentK8sContext(client *meshkitkube.Client) (string, error) {
	if client == nil {
		return "", fmt.Errorf("kubernetes client is nil")
	}
	config, err := client.GetKubeConfig()
	if err != nil {
		return "", err
	}
	return config.CurrentContext, nil
}

// TrimFileExtension returns name with its final file extension removed
func TrimFileExtension(name string) string {
	return strings.TrimSuffix(name, filepath.Ext(name))
}

// TrimKnownExtension removes the final extension from name only when it is one
// of exts (compared case-insensitively). Display names such as "istio-1.20" or
// "app.v2" contain dots that are not file extensions and are left unchanged.
func TrimKnownExtension(name string, exts ...string) string {
	ext := filepath.Ext(name)
	for _, known := range exts {
		if ext != "" && strings.EqualFold(ext, known) {
			return strings.TrimSuffix(name, ext)
		}
	}
	return name
}

var fileNameSanitizer = strings.NewReplacer(
	"/", "_",
	"\\", "_",
	":", "_",
	"*", "_",
	"?", "_",
	"\"", "_",
	"<", "_",
	">", "_",
	"|", "_",
	" ", "_",
)

// SanitizeFileName sanitizes filesystem-unsafe characters, control characters (0x00-0x1F and 0x7F),
// and whitespace into underscores and trims leading/trailing whitespace.
func SanitizeFileName(name string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return '_'
		}
		return r
	}, fileNameSanitizer.Replace(strings.TrimSpace(name)))
}
