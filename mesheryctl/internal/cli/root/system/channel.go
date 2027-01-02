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
	"path/filepath"
	"strings"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/pkg/errors"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var mctlCfg *config.MesheryCtlConfig
var err error

var showForAllContext bool

// PrintChannelAndVersionToStdout to return current release channel details
func PrintChannelAndVersionToStdout(ctx config.Context, contextName string) string {
	return fmt.Sprintf("Context: %v\nChannel: %v\nVersion: %v", contextName, ctx.Channel, ctx.Version)
}

// IsValidReleaseChannel reports whether str is a valid Meshery release channel.
// Meshery supports two release channels: "stable" and "edge".
func IsValidReleaseChannel(str string) bool {
	return str == "edge" || str == "stable"
}

// validateChannelArgs validates the channel and version arguments upfront
// before any PreRunE health checks or confirmation prompts are executed.
func validateChannelArgs(subcommand string) func(cmd *cobra.Command, args []string) error {
	return func(_ *cobra.Command, args []string) error {
		if len(args) == 0 {
			return utils.ErrInvalidArgument(errors.New(utils.SystemChannelSubError("A release channel is required.\n", subcommand)))
		}
		if len(args) > 1 {
			return utils.ErrInvalidArgument(errors.New(utils.SystemChannelSubError("Only one release channel can be specified as an argument.\n", subcommand)))
		}

		channelVersion := args[0]
		channelNameSeparated := strings.SplitN(channelVersion, "-", 2)

		if !IsValidReleaseChannel(channelNameSeparated[0]) {
			return ErrSystemSetInvalidReleaseChannel(channelNameSeparated[0])
		}

		if len(channelNameSeparated) > 1 {
			switch channelNameSeparated[0] {
			case "edge":
				if channelNameSeparated[1] != "latest" {
					return ErrSystemSetInvalidEdgeRelease(channelNameSeparated[1])
				}
			case "stable":
				// valid stable channel
			}
		}

		return nil
	}
}

var viewCmd = &cobra.Command{
	Use:   "view",
	Short: "View release channel and version",
	Long: `View release channel and version of context in focus
Find more information at: https://docs.meshery.io/reference/mesheryctl/system/channel/view`,
	Example: `
// View current release channel
mesheryctl system channel view

// View release channel for all contexts
mesheryctl system channel view --all
	`,
	Args: func(cmd *cobra.Command, args []string) error {
		if len(args) != 0 {
			return utils.ErrInvalidArgument(errors.New(utils.SystemChannelSubError("No argument expected.\n", "view")))
		}
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		return viewContextDetails(cmd, showForAllContext, PrintChannelAndVersionToStdout)
	},
}

var setCmd = &cobra.Command{
	Use:   "set [stable|stable-version|edge|edge-version]",
	Short: "Set release channel and version",
	Long: `Set release channel and version of context in focus
Find more information at: https://docs.meshery.io/reference/mesheryctl/system/channel/set`,
	Example: `
// Subscribe to release channel or version
mesheryctl system channel set [stable|stable-version|edge|edge-version]
	`,
	Args: validateChannelArgs("set"),
	RunE: func(cmd *cobra.Command, args []string) error {
		mctlCfg, err = config.GetMesheryCtl(viper.GetViper())
		if err != nil {
			return err
		}

		focusedContext := mctlCfg.CurrentContext

		if len(tempContext) > 0 {
			focusedContext = tempContext
		}

		channelVersion := args[0]

		channelNameSeparated := strings.SplitN(channelVersion, "-", 2)

		if !IsValidReleaseChannel(channelNameSeparated[0]) {
			return ErrSystemSetInvalidReleaseChannel(channelNameSeparated[0])
		}

		version := "latest"

		if len(channelNameSeparated) > 1 {
			switch channelNameSeparated[0] {
			case "edge":
				if channelNameSeparated[1] != "latest" {
					return ErrSystemSetInvalidEdgeRelease(channelNameSeparated[1])
				}
			case "stable":
				// version is set after the switch block
			}
			version = channelNameSeparated[1]
		}

		ContextContent, ok := mctlCfg.Contexts[focusedContext]
		if !ok {
			return ErrContextContent()
		}

		ContextContent.Version = version
		ContextContent.Channel = channelNameSeparated[0]

		err = ContextContent.ValidateVersion()
		if err != nil {
			return ErrValidateVersion(err)
		}

		err = config.WriteConfigWithContextRollback(mctlCfg, func() {
			mctlCfg.Contexts[focusedContext] = ContextContent
			viper.Set("contexts", mctlCfg.Contexts)
		})
		if err != nil {
			return ErrWriteConfig(err)
		}
		utils.Log.Infof("Channel set to %s-%s", ContextContent.Channel, ContextContent.Version)
		return nil
	},
}

var switchCmd = &cobra.Command{
	Use:   "switch [stable|stable-version|edge|edge-version]",
	Short: "Switch release channel and version",
	Long: `Switch release channel and version of context in focus.
If you decline or do not answer the Kubernetes restart confirmation, the previous channel and version are restored.
Find more information at: https://docs.meshery.io/reference/mesheryctl/system/channel/switch`,
	Example: `
// Switch between release channels
mesheryctl system channel switch [stable|stable-version|edge|edge-version]

// If the restart confirmation is declined or unanswered, the previous channel is restored

// If the restart fails, retry for the same context
mesheryctl system start --context [context]
	`,
	PreRunE: func(cmd *cobra.Command, args []string) error {
		//Check prerequisite
		hcOptions := &HealthCheckOptions{
			IsPreRunE:  true,
			PrintLogs:  false,
			Subcommand: cmd.Use,
		}
		hc, err := NewHealthChecker(hcOptions)
		if err != nil {
			return err
		}
		return hc.RunPreflightHealthChecks()
	},
	Args: validateChannelArgs("switch"),
	RunE: func(cmd *cobra.Command, args []string) error {
		userResponse := false
		mctlCfg, err = config.GetMesheryCtl(viper.GetViper())
		if err != nil {
			return err
		}

		focusedContext := tempContext
		if focusedContext == "" {
			focusedContext = mctlCfg.CurrentContext
		}

		//skip asking confirmation if -y flag used
		if utils.SilentFlag {
			userResponse = true
		} else {
			// ask user for confirmation
			userResponse, err = utils.AskForConfirmation("The Meshery deployment in context '" + focusedContext + "' will be replaced with a new Meshery deployment and channel subscription. Are you sure you want to continue")
			if err != nil {
				return err
			}
		}

		if !userResponse {
			return ErrSwitchChannelResponse()
		}

		// backup the old context
		old := mctlCfg.Contexts[focusedContext]

		// save the new channel
		err = setCmd.RunE(cmd, args)
		if err != nil {
			return err
		}

		// restart
		restartErr := withRestartStartFlags(restart)
		var unanswered unansweredPromptError
		declined := errors.Is(restartErr, errRestartAborted)
		if declined || errors.As(restartErr, &unanswered) {
			// restart not confirmed: put the old channel back. Only the
			// channel and version, read against the file as it is now.
			if err := restoreChannel(focusedContext, old.Channel, old.Version); err != nil {
				if errors.Is(err, errContextGone) {
					// Nothing to set back, and a set-back command would
					// change another context.
					return ErrWriteConfig(fmt.Errorf("%w (also failed to restore the previous channel: %v)", restartErr, err))
				}
				utils.Log.Warnf("Nothing was redeployed, but the config could not be set back to %s-%s and now names the new channel. Once the config can be written, run `%s`.", old.Channel, old.Version, channelSetBackCommand(old, focusedContext))
				return ErrWriteConfig(fmt.Errorf("%w (also failed to restore the previous channel: %v)", restartErr, err))
			}
			utils.Log.Infof("Channel restored to %s-%s", old.Channel, old.Version)
			if declined {
				return nil
			}
			return unanswered.error
		}
		if restartErr != nil {
			utils.Log.Infof("Restart failed. The new channel is kept. Run `%s` to retry.", startRetryCommand(focusedContext))
		}
		return restartErr
	},
}

// channelSetArg returns the argument of `mesheryctl system channel set` that
// selects the channel and version of ctx.
func channelSetArg(ctx config.Context) string {
	if ctx.Version == "" || ctx.Version == "latest" {
		return ctx.Channel
	}
	return ctx.Channel + "-" + ctx.Version
}

// channelSetBackCommand returns the command that sets the context named
// contextName back to the channel and version of previous, in the config
// file this run uses.
func channelSetBackCommand(previous config.Context, contextName string) string {
	// Always name the context: the current context may have changed while
	// the restart prompt was open.
	return "mesheryctl system channel set " + channelSetArg(previous) + " -c " + utils.ShellQuote(contextName) + configFlag()
}

// startRetryCommand returns the command that retries the restart for
// contextName with the config file the switch used.
func startRetryCommand(contextName string) string {
	return "mesheryctl system start --context " + utils.ShellQuote(contextName) + configFlag()
}

// configFlag returns the --config flag for the config file in use, or ""
// when it is the default one, so a printed command acts on the same file.
func configFlag() string {
	if file := viper.ConfigFileUsed(); file != "" && filepath.Clean(file) != filepath.Clean(utils.DefaultConfigPath) {
		return " --config " + utils.ShellQuote(file)
	}
	return ""
}

// errContextGone means the context was removed from the config file while
// the restart prompt was open.
var errContextGone = errors.New("the context is no longer in the config")

// restoreChannel sets the channel and version of the context named name back
// in the config file. It reads the file again first and changes only those
// two fields, so edits made to the file while the restart prompt was open are
// kept.
func restoreChannel(name, channel, version string) error {
	onDisk := viper.New()
	onDisk.SetConfigFile(viper.ConfigFileUsed())
	if err := onDisk.ReadInConfig(); err != nil {
		return err
	}
	cfg, err := config.GetMesheryCtl(onDisk)
	if err != nil {
		return err
	}
	ctx, ok := cfg.Contexts[name]
	if !ok {
		return fmt.Errorf("%w: %q", errContextGone, name)
	}
	ctx.Channel, ctx.Version = channel, version
	cfg.Contexts[name] = ctx
	onDisk.Set("contexts", cfg.Contexts)
	if err := onDisk.WriteConfig(); err != nil {
		return err
	}
	// Keep this run's view of the config in step with the file.
	viper.Set("contexts", cfg.Contexts)
	return nil
}

// channelCmd represents the channel command
var channelCmd = &cobra.Command{
	Use:   "channel",
	Short: "Switch between release channels",
	Long: `Subscribe to a release channel. Choose between either 'stable' or 'edge' channels.
Find more information at: https://docs.meshery.io/reference/mesheryctl/system/channel`,
	Example: `
// Subscribe to release channel or version
mesheryctl system channel

// To set the channel
mesheryctl system channel set [stable|stable-version|edge|edge-version]

// To pin/set the channel to a specific version
mesheryctl system channel set stable-v0.6.0

// To view release channel and version
mesheryctl system channel view

// To switch release channel and version
mesheryctl system channel switch [stable|stable-version|edge|edge-version]
	`,
	RunE: func(cmd *cobra.Command, args []string) error {
		mctlCfg, err = config.GetMesheryCtl(viper.GetViper())
		if err != nil {
			return err
		}

		// If no subcommands are provided, show usage
		if len(args) == 0 {
			return cmd.Help()
		}

		// If an invalid subcommand is provided, return error
		if !utils.IsValidSubcommand(availableSubcommands, args[0]) {
			return utils.ErrInvalidArgument(errors.New(utils.SystemChannelSubError(fmt.Sprintf("'%s' is an invalid subcommand. Please provide required options from [set/switch/view]. Use 'mesheryctl system channel --help' to display usage guide.\n", args[0]), "channel")))
		}
		return nil
	},
}

func init() {
	viewCmd.Flags().BoolVarP(&showForAllContext, "all", "a", false, "Show release channel for all contexts")
	channelCmd.AddCommand(viewCmd, setCmd, switchCmd)
}
