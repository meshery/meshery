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

// IsBetaOrStable to determine which release channel is being used
func IsBetaOrStable(str string) bool {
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

		if !IsBetaOrStable(channelNameSeparated[0]) {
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

		if !IsBetaOrStable(channelNameSeparated[0]) {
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
	Long: `Switch release channel and version of context in focus
Find more information at: https://docs.meshery.io/reference/mesheryctl/system/channel/switch`,
	Example: `
// Switch between release channels
mesheryctl system channel switch [stable|stable-version|edge|edge-version]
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

		previous := mctlCfg.Contexts[focusedContext]
		err = setCmd.RunE(cmd, args)
		if err != nil {
			return err
		}
		err = withRestartStartFlags(restart)
		var unchanged *restartUnchangedError
		if errors.As(err, &unchanged) {
			// Nothing was redeployed, so Meshery still runs the previous
			// channel: keep it in the config too.
			if restoreErr := restoreContext(focusedContext, previous); restoreErr != nil {
				// The config now names the new channel, which nothing runs.
				// Say so, and keep why the restart did not run.
				setBack := "mesheryctl system channel set " + channelSetArg(previous)
				if tempContext != "" {
					setBack += " -c " + shellQuote(focusedContext)
				}
				utils.Log.Warnf("Nothing was redeployed, but the config could not be set back to %s-%s and now names the new channel. Once the config can be written, run `%s`.", previous.Channel, previous.Version, setBack)
				return ErrWriteConfig(fmt.Errorf("%w; the channel switch stopped before the restart: %w", restoreErr, unchanged.err))
			}
			utils.Log.Infof("Channel kept at %s-%s", previous.Channel, previous.Version)
			if errors.Is(err, errRestartDeclined) {
				return ErrSwitchChannelResponse()
			}
			return unchanged.err
		}
		return err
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

// shellQuote returns s as one shell word: unchanged when it has only
// characters a shell leaves alone, otherwise in single quotes.
func shellQuote(s string) string {
	if s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._-/:@=+,") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// restoreContext saves ctx as the context named name.
func restoreContext(name string, ctx config.Context) error {
	cfg, err := config.GetMesheryCtl(viper.GetViper())
	if err != nil {
		return err
	}
	return config.WriteConfigWithContextRollback(cfg, func() {
		cfg.Contexts[name] = ctx
		viper.Set("contexts", cfg.Contexts)
	})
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
