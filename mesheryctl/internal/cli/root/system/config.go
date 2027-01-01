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
	"encoding/json"
	"fmt"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/api"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/connections"
	"io"
	"os"
	"os/exec"
	"time"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/pkg/errors"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	meshkitkube "github.com/meshery/meshkit/utils/kubernetes"
)

// NOTE: `system config` is deprecated in favor of `connection create` (see
// configCmd.Deprecated below). getContexts/setContext/setToken here duplicate the
// canonical implementation in internal/cli/root/connections/create.go. Do not
// extend this copy; when the deprecation window closes, delete this path and let
// `connection create` be the single Kubernetes-connect implementation. Any fix
// to the connect flow must be made in the connections package (and mirrored here
// only if the deprecated command must keep working).
func getContexts(configFile string) ([]configContext, error) {

	mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
	if err != nil {
		return nil, err
	}

	// GETCONTEXTS endpoint points to the URL return the contexts available
	GETCONTEXTS := mctlCfg.GetBaseMesheryURL() + "/api/system/kubernetes/contexts"

	req, err := utils.UploadFileWithParams(GETCONTEXTS, nil, utils.ParamName, configFile)
	if err != nil {
		return nil, ErrUploadFileParams(err)
	}

	// Preserve the multipart Content-Type header when sending via the api client.
	headers := map[string]string{
		"Content-Type": req.Header.Get("Content-Type"),
	}

	res, err := api.Add("api/system/kubernetes/contexts", req.Body, headers)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, utils.ErrReadResponseBody(err)
	}

	utils.Log.Debugf("Get context API response: %s", string(body))
	var results []map[string]interface{}
	err = json.Unmarshal(body, &results)
	if err != nil {
		return nil, utils.ErrUnmarshal(err)
	}

	if results == nil {
		return nil, ErrUnmarshallConfig(fmt.Errorf("context info is nil, check %s file", configFile))
	}

	var contexts []configContext
	for _, ctx := range results {
		ctxname, ok := ctx["name"].(string)
		if !ok {
			return nil, ErrUnmarshallConfig(fmt.Errorf("invalid context name: context name should be a string"))
		}
		// The id selects the context for import; the server imports every
		// context of the kubeconfig when none is selected.
		id, ok := ctx["id"].(string)
		if !ok || id == "" {
			return nil, ErrUnmarshallConfig(fmt.Errorf("context %q has no id in the server's response", ctxname))
		}
		contexts = append(contexts, configContext{ID: id, Name: ctxname})
	}
	utils.Log.Debugf("Available contexts: %v", contexts)
	return contexts, nil
}

// configContext is a context of the uploaded kubeconfig as the server
// discovered it: the id selects it for import, the name is shown to the user.
type configContext struct {
	ID   string
	Name string
}

// k8sContextImportOutcome is the subset of a server K8sContext entry that
// the deprecated `system config` command needs. The server carries its
// reason for not importing a context in the `error` field, which the schemas
// response type does not expose, so this parse-only DTO mirrors the wire
// shape of SaveK8sContextResponse (as in internal/cli/root/connections).
type k8sContextImportOutcome struct {
	Name  string `json:"name"`
	Error string `json:"error"`
}

type k8sContextImportResponse struct {
	RegisteredContexts []k8sContextImportOutcome `json:"registeredContexts"`
	ConnectedContexts  []k8sContextImportOutcome `json:"connectedContexts"`
	IgnoredContexts    []k8sContextImportOutcome `json:"ignoredContexts"`
	ErroredContexts    []k8sContextImportOutcome `json:"erroredContexts"`
}

func parseK8sContextImportResponse(body []byte) (k8sContextImportResponse, error) {
	var response k8sContextImportResponse
	if err := json.Unmarshal(body, &response); err != nil {
		return response, err
	}
	return response, nil
}

// contextImportError returns an error unless the server reports the chosen
// context as registered or connected without an error. The server answers 200 either way: it
// lists a context it did not import under erroredContexts or
// ignoredContexts, and a context whose connection is in any other state
// (for example disconnected) under none of the four lists, so the status
// code alone does not show the outcome. Only the chosen context decides the
// result: a failure of another context in the same kubeconfig is not an
// error here.
func contextImportError(response k8sContextImportResponse, cname string) error {
	for _, ctx := range response.ErroredContexts {
		if ctx.Name != cname {
			continue
		}
		if ctx.Error == "" {
			return fmt.Errorf("context %q was not imported", cname)
		}
		return fmt.Errorf("context %q was not imported: %s", cname, ctx.Error)
	}
	for _, ctx := range response.IgnoredContexts {
		if ctx.Name != cname {
			continue
		}
		if ctx.Error == "" {
			return fmt.Errorf("context %q was not imported", cname)
		}
		return fmt.Errorf("context %q was not imported: %s", cname, ctx.Error)
	}
	for _, ctx := range response.RegisteredContexts {
		if ctx.Name == cname {
			if ctx.Error != "" {
				return fmt.Errorf("context %q was not imported: %s", cname, ctx.Error)
			}
			return nil
		}
	}
	for _, ctx := range response.ConnectedContexts {
		if ctx.Name == cname {
			if ctx.Error != "" {
				return fmt.Errorf("context %q was not imported: %s", cname, ctx.Error)
			}
			return nil
		}
	}
	return fmt.Errorf("the server did not report context %q as registered or connected", cname)
}

func setContext(configFile string, kctx configContext) error {
	cname := kctx.Name
	body, err := setContextResponse(configFile, kctx)
	if err != nil {
		return err
	}
	response, err := parseK8sContextImportResponse(body)
	if err != nil {
		// A 200 does not show that the context was imported (see
		// contextImportError), so an answer that cannot be read leaves the
		// outcome unknown.
		return fmt.Errorf("unable to read the server's answer for context %q: %w", cname, err)
	}
	return contextImportError(response, cname)
}

func setContextResponse(configFile string, kctx configContext) ([]byte, error) {
	// The server reads the contexts to import from selectedContexts, by the
	// id it gave each one in discovery. Without it every context of the
	// kubeconfig is imported, not only the one the user chose.
	selected, err := json.Marshal([]string{kctx.ID})
	if err != nil {
		return nil, utils.ErrMarshal(err)
	}
	extraParams1 := map[string]string{
		"selectedContexts": string(selected),
	}
	mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
	if err != nil {
		return nil, err
	}

	// SETCONTEXT endpoint points to set context
	SETCONTEXT := mctlCfg.GetBaseMesheryURL() + "/api/system/kubernetes"
	req, err := utils.UploadFileWithParams(SETCONTEXT, extraParams1, utils.ParamName, configFile)
	if err != nil {
		return nil, ErrUploadFileParams(err)
	}
	headers := map[string]string{
		"Content-Type": req.Header.Get("Content-Type"),
	}
	res, err := api.Add("api/system/kubernetes", req.Body, headers)
	if err != nil {
		return nil, utils.ErrRequestResponse(err)
	}
	defer func() { _ = res.Body.Close() }()

	body, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, utils.ErrReadResponseBody(err)
	}
	utils.Log.Debugf("Set context API response: %s", string(body))
	return body, nil
}

func classifyMinikubeContextOutcome(body []byte, cname string) (bool, error) {
	response, err := parseK8sContextImportResponse(body)
	if err != nil {
		return false, fmt.Errorf("unable to read the server's answer for context %q: %w", cname, err)
	}
	if err := contextImportError(response, cname); err != nil {
		return false, err
	}
	for _, ctx := range response.RegisteredContexts {
		if ctx.Name == cname {
			return true, nil
		}
	}
	return false, nil
}

var (
	aksConfigUsageMsg      = "Usage: mesheryctl system config aks [flags]\nRun 'mesheryctl system config aks --help' to see detailed help message"
	eksConfigUsageMsg      = "Usage: mesheryctl system config eks [flags]\nRun 'mesheryctl system config eks --help' to see detailed help message"
	gkeConfigUsageMsg      = "Usage: mesheryctl system config gke [flags]\nRun 'mesheryctl system config gke --help' to see detailed help message"
	minikubeConfigUsageMsg = "Usage: mesheryctl system config minikube [flags]\nRun 'mesheryctl system config minikube --help' to see detailed help message"
)

var aksConfigCmd = &cobra.Command{
	Use:   "aks",
	Short: "Configure Meshery to use AKS cluster",
	Long:  `Configure Meshery to connect to AKS cluster`,
	Example: `
// Configure Meshery to connect to AKS cluster using auth token
mesheryctl system config aks --token auth.json

// Configure Meshery to connect to AKS cluster (if session is logged in using login subcommand)
mesheryctl system config aks
	`,
	Args: func(_ *cobra.Command, args []string) error {
		if len(args) != 0 {
			return utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", aksConfigUsageMsg))
		}
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		aksCheck := exec.Command("az", "version")
		aksCheck.Stdout = os.Stdout
		aksCheck.Stderr = os.Stderr
		err := aksCheck.Run()
		if err != nil {
			return ErrSystemAzureCliNotFound(fmt.Errorf("azure CLI not found. Please install Azure CLI and try again"))
		}
		utils.Log.Info("Configuring Meshery to access AKS...")
		var resourceGroup, aksName string

		// Prompt user for Azure resource name
		utils.Log.Info("Please enter the Azure resource group name:")
		_, err = fmt.Scanf("%s", &resourceGroup)
		if err != nil {
			utils.Log.Warnf("Error reading Azure resource group name: %v", err)
			utils.Log.Info("Let's try again. Please enter the Azure resource group name:")
			_, err = fmt.Scanf("%s", &resourceGroup)
			if err != nil {
				return ErrSystemAzureAksGetCredentials(fmt.Errorf("error reading Azure resource group name: %w", err))
			}
		}

		// Prompt user for AKS cluster name
		utils.Log.Info("Please enter the AKS cluster name:")
		_, err = fmt.Scanf("%s", &aksName)
		if err != nil {
			utils.Log.Warn(fmt.Errorf("error reading AKS cluster name: %s", err.Error()))
			utils.Log.Info("Let's try again. Please enter the AKS cluster name:")
			_, err = fmt.Scanf("%s", &aksName)
			if err != nil {
				return ErrSystemAzureAksGetCredentials(fmt.Errorf("error reading AKS cluster name: %w", err))
			}
		}

		// Build the Azure CLI syntax to fetch cluster config in kubeconfig.yaml file
		aksCmd := exec.Command("az", "aks", "get-credentials", "--resource-group", resourceGroup, "--name", aksName, "--file", utils.ConfigPath)
		aksCmd.Stdout = os.Stdout
		aksCmd.Stderr = os.Stderr
		// Write AKS compatible config to the filesystem
		err = aksCmd.Run()
		if err != nil {
			return ErrK8sConfig(fmt.Errorf("error generating kubeconfig: %s", err.Error()))
		}
		utils.Log.Debugf("AKS configuration is written to: %s", utils.ConfigPath)

		// set the token in the chosen context
		return setToken()
	},
}

// createEKSConnection delegates the deprecated command to the shared EKS
// connection workflow while preserving its existing prompts and registration.
var createEKSConnection = func(ctx context.Context) error {
	utils.Log.Info("Configuring Meshery to access EKS...")

	var regionName, clusterName string

	// Prompt user for AWS region name.
	utils.Log.Info("Please enter the AWS region name:")
	_, err := fmt.Scanf("%s", &regionName)
	if err != nil {
		utils.Log.Warnf("Error reading AWS region name: %v", err)
		utils.Log.Info("Let's try again. Please enter the AWS region name:")
		_, err = fmt.Scanf("%s", &regionName)
		if err != nil {
			return ErrSystemEksGetCredentials(
				fmt.Errorf("error reading AWS region name: %w", err),
			)
		}
	}

	// Prompt user for EKS cluster name.
	utils.Log.Info("Please enter the EKS cluster name:")
	_, err = fmt.Scanf("%s", &clusterName)
	if err != nil {
		utils.Log.Warnf("Error reading EKS cluster name: %v", err)
		utils.Log.Info("Let's try again. Please enter the EKS cluster name:")
		_, err = fmt.Scanf("%s", &clusterName)
		if err != nil {
			return ErrSystemEksGetCredentials(
				fmt.Errorf("error reading EKS cluster name: %w", err),
			)
		}
	}

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if requestedContext, err := utils.ProvisionEKSCluster(
		ctx,
		regionName,
		clusterName,
		utils.ConfigPath,
	); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return ErrSystemAwsCliNotFound(err)
		}
		return ErrSystemEksGetCredentials(
			fmt.Errorf("error generating kubeconfig: %w", err),
		)
	} else {
		utils.Log.Debugf("EKS configuration is written to: %s", utils.ConfigPath)
		_, err := connections.RegisterEKSContext(utils.ConfigPath, requestedContext)
		return err
	}

}

var eksConfigCmd = &cobra.Command{
	Use:   "eks",
	Short: "Configure Meshery to use EKS cluster",
	Long:  `Configure Meshery to connect to EKS cluster`,
	Example: `
// Configure Meshery to connect to EKS cluster using auth token
mesheryctl system config eks --token auth.json

// Configure Meshery to connect to EKS cluster (if session is logged in using login subcommand)
mesheryctl system config eks
	`,
	Args: func(_ *cobra.Command, args []string) error {
		if len(args) != 0 {
			return utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", eksConfigUsageMsg))
		}
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		return createEKSConnection(cmd.Context())
	},
}

var gkeConfigCmd = &cobra.Command{
	Use:   "gke",
	Short: "Configure Meshery to use GKE cluster",
	Long:  `Configure Meshery to connect to GKE cluster`,
	Example: `
// Configure Meshery to connect to GKE cluster using auth token
mesheryctl system config gke --token auth.json

// Configure Meshery to connect to GKE cluster (if session is logged in using login subcommand)
mesheryctl system config gke
	`,
	Args: func(_ *cobra.Command, args []string) error {
		if len(args) != 0 {
			return utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", gkeConfigUsageMsg))
		}
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		// TODO: move the GenerateConfigGKE logic to meshkit/client-go
		utils.Log.Info("Configuring Meshery to access GKE...")
		SAName := "sa-meshery-" + utils.StringWithCharset(8)
		if err := utils.GenerateConfigGKE(utils.ConfigPath, SAName, "default"); err != nil {
			return ErrSystemGkeGenerateConfig(fmt.Errorf("error generating config: %w", err))
		}
		utils.Log.Debugf("GKE configuration is written to: %s", utils.ConfigPath)

		// set the token in the chosen context
		return setToken()
	},
}

var minikubeConfigCmd = &cobra.Command{
	Use:   "minikube",
	Short: "Configure Meshery to use minikube cluster",
	Long:  `Configure Meshery to connect to minikube cluster`,
	Example: `
// Configure Meshery to connect to minikube cluster using auth token
mesheryctl system config minikube --token auth.json

// Configure Meshery to connect to minikube cluster (if session is logged in using login subcommand)
mesheryctl system config minikube
	`,
	Args: func(_ *cobra.Command, args []string) error {
		if len(args) != 0 {
			return utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", minikubeConfigUsageMsg))
		}
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		utils.Log.Info("Configuring Meshery to access Minikube...")
		// Get the config from the default config path
		if _, err := os.Stat(utils.KubeConfig); err != nil {
			return ErrSystemMinikubeKubeconfig(fmt.Errorf("could not find the default kube config: %w", err))
		}

		// Minifies and flattens kubeconfig and writes it to kubeconfig.yaml
		_, _, err := meshkitkube.ProcessConfig(utils.KubeConfig, utils.ConfigPath)
		if err != nil {
			return ErrSystemMinikubeKubeconfig(fmt.Errorf("error writing config to file: %w", err))
		}

		utils.Log.Infof("A flattened Minikube kubeconfig file available at: %s", utils.ConfigPath)
		registered, err := setMinikubeToken()
		if err != nil {
			return err
		}

		if registered {
			utils.Log.Info("Kubernetes context registered with Meshery. Run `mesheryctl connection list` for details.")
		}
		return nil
	},
}

var configCmd = &cobra.Command{
	Use:        "config",
	Short:      "Configure Meshery",
	Long:       `Configure the Kubernetes cluster used by Meshery.`,
	Deprecated: "Please use 'mesheryctl connection create --type <k8s-type>' instead.",
	Args: func(_ *cobra.Command, args []string) error {
		const errMsg = `Usage: mesheryctl system config [aks|eks|gke|minikube]
Example: mesheryctl system config eks
Description: Configure the Kubernetes cluster used by Meshery.
NOTE: This command is deprecated. Please use 'mesheryctl connection create --type <k8s-type>' instead.`
		if len(args) == 0 {
			return fmt.Errorf("name of kubernetes cluster to configure Meshery not provided\n\n%v", errMsg)
		} else if len(args) > 1 {
			return fmt.Errorf("expected one argument received multiple arguments")
		}
		return nil
	},
	Example: `
// Set configuration according to k8s cluster (DEPRECATED: use 'mesheryctl connection create' instead)
mesheryctl system config [aks|eks|gke|minikube]

// Path to token for authenticating to Meshery API (optional, can be done alternatively using "login")
mesheryctl system config gke --token "~/Downloads/auth.json"

// NEW: Use the connection create command instead
mesheryctl connection create --type [aks|eks|gke|minikube]
	`,
	RunE: func(cmd *cobra.Command, args []string) error {

		if ok := utils.IsValidSubcommand(availableSubcommands, args[0]); !ok {
			return errors.New(utils.SystemError(fmt.Sprintf("invalid command: \"%s\".", args[0])))
		}
		return nil
	},
}

func init() {
	availableSubcommands = []*cobra.Command{
		aksConfigCmd,
		eksConfigCmd,
		gkeConfigCmd,
		minikubeConfigCmd,
	}

	aksConfigCmd.Flags().StringVarP(&utils.TokenFlag, "token", "t", "", "Path to token for authenticating to Meshery API")
	eksConfigCmd.Flags().StringVarP(&utils.TokenFlag, "token", "t", "", "Path to token for authenticating to Meshery API")
	gkeConfigCmd.Flags().StringVarP(&utils.TokenFlag, "token", "t", "", "Path to token for authenticating to Meshery API")
	minikubeConfigCmd.Flags().StringVarP(&utils.TokenFlag, "token", "t", "", "Path to token for authenticating to Meshery API")

	configCmd.AddCommand(availableSubcommands...)
}

// chooseContextIndex validates a 1-based user choice against the number of
// available contexts and returns the 0-based slice index. It returns an
// error if choice is outside [1, numContexts].
func chooseContextIndex(choice, numContexts int) (int, error) {
	if choice < 1 || choice > numContexts {
		return 0, fmt.Errorf("choice must be between 1 and %d, got %d", numContexts, choice)
	}
	return choice - 1, nil
}

func selectContext() (configContext, error) {
	utils.Log.Debugf("Token path: %s", utils.TokenFlag)
	contexts, err := getContexts(utils.ConfigPath)
	if err != nil {
		return configContext{}, ErrGetCurrentContext(err)
	}
	if len(contexts) < 1 {
		return configContext{}, ErrGetCurrentContext(fmt.Errorf("no contexts found"))
	}
	choosenCtx := contexts[0]
	if len(contexts) > 1 {
		fmt.Println("List of available contexts: ")
		for i, ctx := range contexts {
			fmt.Printf("(%d) %s \n", i+1, ctx.Name)
		}
		var choice int
		fmt.Print("Enter choice (number): ")
		_, err = fmt.Scanf("%d", &choice)
		if err != nil {
			return configContext{}, ErrSetCurrentContext(fmt.Errorf("error reading input: %s", err.Error()))
		}
		idx, err := chooseContextIndex(choice, len(contexts))
		if err != nil {
			return configContext{}, ErrSetCurrentContext(err)
		}
		choosenCtx = contexts[idx]
	}

	utils.Log.Debugf("Chosen context : %s out of the %d available contexts", choosenCtx.Name, len(contexts))
	return choosenCtx, nil
}

// Given the token path, get the context and set the token in the chosen context
func setToken() error {
	choosenCtx, err := selectContext()
	if err != nil {
		return err
	}
	err = setContext(utils.ConfigPath, choosenCtx)
	if err != nil {
		return ErrSetCurrentContext(fmt.Errorf("error setting context: %s", err.Error()))
	}
	return nil
}

func setMinikubeToken() (bool, error) {
	choosenCtx, err := selectContext()
	if err != nil {
		return false, err
	}
	body, err := setContextResponse(utils.ConfigPath, choosenCtx)
	if err != nil {
		return false, ErrSetCurrentContext(fmt.Errorf("error setting context: %s", err.Error()))
	}
	registered, err := classifyMinikubeContextOutcome(body, choosenCtx.Name)
	if err != nil {
		return false, ErrSetCurrentContext(fmt.Errorf("error setting context: %s", err.Error()))
	}
	return registered, nil
}
