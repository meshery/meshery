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
	"net"
	"os"
	"sort"
	"strings"

	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/pkg/errors"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

type cmdProviderViewFlags struct {
	All bool `json:"all" validate:"boolean"`
}

var providerViewFlags cmdProviderViewFlags

// PrintProviderToStdout to return provider details for a context
func PrintProviderToStdout(ctx config.Context, contextName string) string {
	return fmt.Sprintf("Context: %v\nProvider: %v", contextName, ctx.Provider)
}

var viewProviderUsageMsg = "Usage: mesheryctl system provider view\nRun 'mesheryctl system provider view --help' to see detailed help message"

var viewProviderCmd = &cobra.Command{
	Use:   "view",
	Short: "View provider",
	Long: `View provider of context in focus.
	Find more information at: https://docs.meshery.io/reference/mesheryctl/system/provider/view`,
	Example: `
// View current provider
mesheryctl system provider view
	`,
	Args: func(cmd *cobra.Command, args []string) error {
		if len(args) != 0 {
			return utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", viewProviderUsageMsg))
		}
		return nil
	},
	PreRunE: func(cmd *cobra.Command, args []string) error {
		return mesheryctlflags.ValidateCmdFlags(cmd, &providerViewFlags)
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		return viewContextDetails(cmd, providerViewFlags.All, PrintProviderToStdout)
	},
}

var listProviderUsageMsg = "Usage: mesheryctl system provider list\nRun 'mesheryctl system provider list --help' to see detailed help message"

// listProviderCmd represents the list command
var listProviderCmd = &cobra.Command{
	Use:   "list",
	Short: "List available providers",
	Long:  "List current provider and available providers",
	Example: `
// List all available providers
mesheryctl system provider list
	`,
	Args: func(cmd *cobra.Command, args []string) error {
		if len(args) != 0 {
			return utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", listProviderUsageMsg))
		}
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {

		mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
		if err != nil {
			return err
		}

		focusedContext := tempContext
		if focusedContext == "" {
			focusedContext = mctlCfg.CurrentContext
		}

		err = mctlCfg.SetCurrentContext(focusedContext)
		if err != nil {
			return ErrSetCurrentContext(err)
		}

		currCtx, err := mctlCfg.GetCurrentContext()
		if err != nil {
			return ErrGetCurrentContext(err)
		}

		utils.Log.Infof("Current provider: %s", currCtx.Provider)

		providers, err := utils.GetProviderInfo(mctlCfg)
		if err != nil {
			// A failed request (*url.Error) or a body that stopped arriving
			// is a net.Error. A structured error, such as a status other
			// than 200, already names its cause. Anything else means the
			// server answered with something that is not JSON.
			var netErr net.Error
			if errors.As(err, &netErr) {
				return utils.ErrFailRequest(err)
			}
			var structured *meshkiterrors.Error
			if errors.As(err, &structured) {
				return err
			}
			return utils.ErrUnmarshal(err)
		}

		utils.Log.Info("Available providers:\n")

		//sorting the contexts to get a consistent order on each subsequent run
		keys := make([]string, 0, len(providers))
		for k := range providers {
			keys = append(keys, k)
		}
		sort.Strings(keys)

		for _, k := range keys {
			utils.Log.Infof("- %s", k)
		}

		if currCtx.Provider == "" {
			if tempContext == "" {
				utils.Log.Info("\nRun `mesheryctl system provider set [provider]` to set the provider\n")
			} else {
				utils.Log.Infof("\nRun `mesheryctl system provider set [provider] --context %s` to set the provider\n", tempContext)
			}
		}
		return nil
	},
}

type cmdProviderSetFlags struct {
	Force bool `json:"force" validate:"boolean"`
}

var providerSetFlags cmdProviderSetFlags

func extractProviderArg(args []string) (string, error) {
	if len(args) == 0 {
		return "", utils.ErrInvalidArgument(fmt.Errorf("provider not specified"))
	}
	provider := strings.TrimSpace(args[0])
	if provider == "" {
		return "", utils.ErrInvalidArgument(fmt.Errorf("provider not specified"))
	}
	return provider, nil
}

// validateProviderArgs rejects missing, extra, empty, or whitespace-only
// provider positional arguments before PreRunE or RunE execute.
func validateProviderArgs(subcommand string) cobra.PositionalArgs {
	return func(_ *cobra.Command, args []string) error {
		errMsg := fmt.Sprintf("Usage: mesheryctl system provider %s [provider]\nRun 'mesheryctl system provider list' to see the available providers", subcommand)
		if len(args) > 1 {
			return utils.ErrInvalidArgument(fmt.Errorf("too many arguments\n\n%v", errMsg))
		}
		if _, err := extractProviderArg(args); err != nil {
			return utils.ErrInvalidArgument(fmt.Errorf("provider not specified\n\n%v", errMsg))
		}
		return nil
	}
}

var setProviderCmd = &cobra.Command{
	Use:   "set [provider]",
	Short: "Set provider",
	Long:  "Set provider of context in focus. Run `mesheryctl system provider list` to see the available providers.",
	Example: `
// Set provider
mesheryctl system provider set [provider]
	`,
	Args: validateProviderArgs("set"),
	PreRunE: func(cmd *cobra.Command, args []string) error {
		return mesheryctlflags.ValidateCmdFlags(cmd, &providerSetFlags)
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		provider, err := extractProviderArg(args)
		if err != nil {
			return err
		}

		mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
		if err != nil {
			return err
		}

		focusedContext := tempContext
		if focusedContext == "" {
			focusedContext = mctlCfg.CurrentContext
		}

		err = mctlCfg.SetCurrentContext(focusedContext)
		if err != nil {
			return ErrSetCurrentContext(err)
		}

		currCtx, err := mctlCfg.GetCurrentContext()
		if err != nil {
			return ErrGetCurrentContext(err)
		}

		if !providerSetFlags.Force {
			if err := validateProvider(mctlCfg, provider); err != nil {
				return err
			}
		}

		err = config.WriteConfigWithContextRollback(mctlCfg, func() {
			currCtx.Provider = provider
			mctlCfg.Contexts[focusedContext] = *currCtx
			viper.Set("contexts", mctlCfg.Contexts)
		})
		if err != nil {
			return ErrWriteConfig(err)
		}

		utils.Log.Infof("Provider set to %s", currCtx.Provider)
		return nil
	},
}

// runSwitchRestart restarts Meshery with provider. The provider reaches start
// through the restart's --provider flag, and start saves it to the context
// when it begins to start Meshery, before it deploys anything; a later
// deployment failure keeps it saved. A restart the user declines never gets
// to start, so it leaves the saved provider as it was.
var runSwitchRestart = func(cmd *cobra.Command, provider string) error {
	previous := systemRestartFlags.Provider
	systemRestartFlags.Provider = provider
	defer func() { systemRestartFlags.Provider = previous }()
	return restartCmd.RunE(cmd, nil)
}

var switchProviderCmd = &cobra.Command{
	Use:   "switch [provider]",
	Short: "Switch provider and redeploy",
	Long:  "Switch provider of context in focus and redeploy Meshery. Run `mesheryctl system provider list` to see the available providers.",
	Example: `
// Switch provider and redeploy Meshery
mesheryctl system provider switch [provider]
	`,
	Args: validateProviderArgs("switch"),
	PreRunE: func(cmd *cobra.Command, args []string) error {
		//Check prerequisite
		hcOptions := &HealthCheckOptions{
			IsPreRunE:  true,
			PrintLogs:  false,
			Subcommand: cmd.Use,
		}
		hc, err := NewHealthChecker(hcOptions)
		if err != nil {
			return ErrHealthCheckFailed(err)
		}
		return hc.RunPreflightHealthChecks()
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		provider, err := extractProviderArg(args)
		if err != nil {
			return err
		}

		userResponse := false

		mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
		if err != nil {
			return err
		}

		focusedContext := tempContext
		if focusedContext == "" {
			focusedContext = mctlCfg.CurrentContext
		}
		// Ask the Meshery server of the context in focus for its providers. This
		// changes only the in-memory config, not the saved current-context.
		if err := mctlCfg.SetCurrentContext(focusedContext); err != nil {
			return ErrSettingTemporaryContext(err)
		}

		// Check the provider before asking to replace the deployment, so an
		// unknown provider fails without a confirmation prompt.
		if err := validateProvider(mctlCfg, provider); err != nil {
			return err
		}

		//skip asking confirmation if -y flag used
		if utils.SilentFlag {
			userResponse = true
		} else {
			// ask user for confirmation
			userResponse, err = utils.AskForConfirmation("The Meshery deployment in context '" + focusedContext + "' will be replaced with a new Meshery deployment with provider set to '" + provider + "'. Are you sure you want to continue")
			if err != nil {
				return err
			}
		}

		if !userResponse {
			return errors.New("provider switch aborted")
		}

		// Do not save the provider here: the restart asks for confirmation
		// again on Kubernetes, and a declined restart must keep the provider
		// the running deployment uses. start saves it after the restart has
		// stopped Meshery, so make sure now that it can.
		if err := checkConfigWritable(); err != nil {
			return ErrWriteConfig(err)
		}
		return runSwitchRestart(cmd, provider)
	},
}

// checkConfigWritable returns an error if the meshconfig cannot be opened for
// writing. It does not change the file.
func checkConfigWritable() error {
	f, err := os.OpenFile(viper.ConfigFileUsed(), os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	return f.Close()
}

// validateProvider returns an error unless provider is one of the providers
// offered by the Meshery server.
func validateProvider(mctlCfg *config.MesheryCtlConfig, provider string) error {
	availableProviders, err := utils.GetProviderInfo(mctlCfg)
	if err != nil {
		return ErrProviderInfo(err)
	}

	if _, ok := availableProviders[provider]; !ok {
		return ErrValidProvider()
	}

	return nil
}

var resetProviderUsageMsg = "Usage: mesheryctl system provider reset\nRun 'mesheryctl system provider reset --help' to see detailed help message"

// resetProviderCmd represents the reset command
var resetProviderCmd = &cobra.Command{
	Use:   "reset",
	Short: "Clear the configured provider",
	Long:  "Clear the configured provider for the current context. This allows users to select a provider on the next Meshery start. This clears the enforced provider so that users are presented with the provider selection UI on next start.",
	Example: `
// Clear the configured provider
mesheryctl system provider reset
	`,
	SilenceUsage: true,
	Args: func(cmd *cobra.Command, args []string) error {
		if len(args) != 0 {
			return utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", resetProviderUsageMsg))
		}
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
		if err != nil {
			return err
		}

		focusedContext := tempContext
		if focusedContext == "" {
			focusedContext = mctlCfg.CurrentContext
		}

		err = mctlCfg.SetCurrentContext(focusedContext)
		if err != nil {
			return ErrSetCurrentContext(err)
		}

		currCtx, err := mctlCfg.GetCurrentContext()
		if err != nil {
			return ErrGetCurrentContext(err)
		}

		err = config.WriteConfigWithContextRollback(mctlCfg, func() {
			currCtx.Provider = ""
			mctlCfg.Contexts[focusedContext] = *currCtx
			viper.Set("contexts", mctlCfg.Contexts)
		})
		if err != nil {
			return ErrWriteConfig(err)
		}

		utils.Log.Info("Provider has been reset. You will be prompted to select a provider on next Meshery start. If not, log out or clear existing browser sessions.")
		return nil
	},
}

// providerCmd represents the provider command
var providerCmd = &cobra.Command{
	Use:   "provider",
	Short: "Switch between providers",
	Long:  `Enforce a provider. Choose between available Meshery providers`,
	Example: `
// To view provider
mesheryctl system provider view
// To list all available providers
mesheryctl system provider list
// To set a provider
mesheryctl system provider set [provider]
// To switch provider and redeploy Meshery
mesheryctl system provider switch [provider]
// To clear the configured provider
mesheryctl system provider reset
	`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if len(args) == 0 {
			return errors.New(utils.SystemProviderSubError("please specify a flag or subcommand. Use 'mesheryctl system provider --help' to display user guide.\n", "provider"))
		}
		if ok := utils.IsValidSubcommand(availableSubcommands, args[0]); !ok {
			return errors.New(utils.SystemProviderSubError(fmt.Sprintf("'%s' is an invalid subcommand. Please provide required options from [view]. Use 'mesheryctl system provider --help' to display usage guide.\n", args[0]), "provider"))
		}
		_, err := config.GetMesheryCtl(viper.GetViper())
		if err != nil {
			return err
		}
		err = viewProviderCmd.RunE(cmd, args)
		if err != nil {
			return err
		}
		err = cmd.Usage()
		if err != nil {
			return err
		}
		return nil
	},
}

func init() {
	viewProviderCmd.Flags().BoolVarP(&providerViewFlags.All, "all", "a", false, "Show provider for all contexts")
	setProviderCmd.Flags().BoolVarP(&providerSetFlags.Force, "force", "f", false, "Force set provider")
	providerCmd.AddCommand(viewProviderCmd, listProviderCmd, setProviderCmd, switchProviderCmd, resetProviderCmd)
}
