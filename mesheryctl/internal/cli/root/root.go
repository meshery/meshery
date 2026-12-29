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

package root

import (
	"errors"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"

	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	mesheryctllogger "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/logger"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/adapter"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/components"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/connections"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/design"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/dev"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/environments"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/events"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/experimental"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/filter"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/model"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/organizations"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/perf"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/registry"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/relationships"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/system"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/workspaces"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	logrus "github.com/sirupsen/logrus"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var (
	cfgFile string
	verbose = false
)

var (
	availableSubcommands = []*cobra.Command{}
)

// RootCmd represents the base command when called without any subcommands
var RootCmd = &cobra.Command{
	Use:   "mesheryctl",
	Short: "Meshery Command Line tool",
	Long: `As a self-service engineering platform, Meshery enables collaborative design and operation of cloud native infrastructure.
Find more information at: https://docs.meshery.io/reference/mesheryctl#command-reference`,
	Example: `
// Base command:
mesheryctl

// Display help about command/subcommand:
mesheryctl --help
mesheryctl system start --help

// For viewing verbose output:
mesheryctl --verbose
`,
	PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
		// Initialize a validator and add it to the command context
		// This allows us to use the same validator instance across all subcommands and avoid initializing multiple instances of the validator
		mesheryctlflags.InitValidators(cmd)
		return checkExplicitConfig(cmd)
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		if len(args) == 0 {
			return cmd.Help()
		}

		if ok := utils.IsValidSubcommand(availableSubcommands, args[0]); !ok {
			return errors.New(utils.RootError(fmt.Sprintf("'%s' is an invalid command. Use 'mesheryctl --help' to display usage guide.\n", args[0])))
		}

		return nil
	},
}

// Execute adds all child commands to the root command and sets flags appropriately.
// This is called by main.main(). It only needs to happen once to the RootCmd.
func Execute() error {
	//log formatter for improved UX
	// Removing printing command usage on error
	RootCmd.SilenceUsage = true
	err := RootCmd.Execute()
	logErrorCode(err)
	return err
}

// logErrorCode prints the MeshKit error code of a failed command beneath the
// "Error: <message>" line cobra has already printed for it.
//
// A MeshKit error's message already carries its probable cause and suggested
// remediation, so cobra's line renders those; the code is the only structured
// field it drops. The mesheryctl terminal log formatter drops it too, so
// utils.Log.Error(err) would only repeat the message. Printing just the code
// keeps the error rendered exactly once and leaves cobra's output, including
// its usage hint for unknown commands, unchanged. Errors that are not MeshKit
// errors carry no code and print nothing further.
func logErrorCode(err error) {
	if err == nil || utils.Log == nil {
		return
	}

	code := meshkiterrors.GetCode(err)
	if code == "" || code == strings.Join(meshkiterrors.NoneString, "") {
		return
	}

	utils.Log.Errorf("Error code: %s", code)
}

func init() {
	err := utils.SetFileLocation()
	if err != nil {
		log.Fatal(err)
	}

	cobra.OnInitialize(setupLogger)
	cobra.OnInitialize(initConfig)

	RootCmd.PersistentFlags().StringVar(&cfgFile, "config", utils.DefaultConfigPath, "path to config file")

	// Preparing for an "edge" channel
	// RootCmd.PersistentFlags().StringVar(&cfgFile, "edge", "", "flag to run Meshery as edge (one-time)")

	// global verbose flag for verbose logs
	RootCmd.PersistentFlags().BoolVarP(&verbose, "verbose", "v", false, "verbose output")

	availableSubcommands = []*cobra.Command{
		completionCmd,
		versionCmd,
		system.SystemCmd,
		design.DesignCmd,
		dev.DevCmd,
		perf.PerfCmd,
		adapter.AdapterCmd,
		experimental.ExpCmd,
		filter.FilterCmd,
		registry.RegistryCmd,
		components.ComponentCmd,
		model.ModelCmd,
		environments.EnvironmentCmd,
		events.EventCmd,
		connections.ConnectionsCmd,
		organizations.OrgCmd,
		relationships.RelationshipCmd,
		workspaces.WorkSpaceCmd,
	}

	RootCmd.AddCommand(availableSubcommands...)
	RootCmd.SetHelpCommand(newHelpCommand())
	checkConfigInOwnHooks(RootCmd)
}

// errUnknownSubcommand reports that cmd has no subcommand called name and
// suggests close matches the way cobra does for an unknown top-level
// command. The suggestion stays on the same line, because the MeshKit
// error is printed as one line.
func errUnknownSubcommand(cmd *cobra.Command, name string) error {
	msg := fmt.Sprintf("unknown command %q for %q", name, cmd.CommandPath())
	// Cobra applies the same default before suggesting top-level commands.
	if cmd.SuggestionsMinimumDistance <= 0 {
		cmd.SuggestionsMinimumDistance = 2
	}
	if suggestions := cmd.SuggestionsFor(name); !cmd.DisableSuggestions && len(suggestions) > 0 {
		quoted := make([]string, len(suggestions))
		for i, suggestion := range suggestions {
			quoted[i] = strconv.Quote(suggestion)
		}
		msg += fmt.Sprintf(". Did you mean %s?", strings.Join(quoted, " or "))
	}
	return utils.ErrInvalidArgument(errors.New(msg))
}

func newHelpCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "help [command]",
		Short: "Show help for any command",
		Long:  "Show help for any command.",
		RunE: func(c *cobra.Command, args []string) error {
			cmd, rest, err := c.Root().Find(args)
			if err != nil {
				// The same unknown command error, with suggestions, that
				// mesheryctl <unknown> returns.
				return err
			}
			// A word left over after a command with subcommands names a
			// subcommand that does not exist, such as "model lst". Leaf
			// commands, such as completion, take positional arguments.
			if cmd.HasSubCommands() && len(rest) > 0 {
				return errUnknownSubcommand(cmd, rest[0])
			}
			cmd.InitDefaultHelpFlag()
			cmd.HelpFunc()(cmd, args)
			return nil
		},
	}
}

func TreePath() *cobra.Command {
	return RootCmd
}

// initConfig reads in config file and ENV variables if set.
func initConfig() {
	utils.CfgFile = cfgFile
	if cmd, _, err := RootCmd.Find(os.Args[1:]); err == nil && isLocalDesignDiffCommand(cmd) {
		return
	}
	// initialize the path to the kubeconfig file
	utils.SetKubeConfig()
	// Allow user to override config file with use of --config global flag
	if cfgFile != utils.DefaultConfigPath {
		// Use config file from the flag. checkExplicitConfig, run before the
		// command, rejects a path that is not a file.
		viper.SetConfigFile(cfgFile)
		// Otherwise, use the default `config.yaml` config file
	} else {
		stat, err := os.Stat(utils.DefaultConfigPath)
		createDefaultConfig := false

		switch {
		case os.IsNotExist(err):
			utils.Log.Info("Missing Meshery config file.")
			createDefaultConfig = true

		case err == nil && stat.Size() == 0:
			utils.Log.Info("Empty meshconfig. Please populate it before running a command")
			createDefaultConfig = true

		case err != nil:
			utils.Log.Infof("Cannot access Meshery config file. Please check permissions. Error: %v", err)
			return
		}

		// Only create + mutate config when needed
		if createDefaultConfig {
			if err := os.MkdirAll(utils.MesheryFolder, 0o775); err != nil {
				utils.Log.Fatal(err)
			}

			if err := utils.CreateConfigFile(); err != nil {
				utils.Log.Fatal(err)
			}

			if err := config.AddTokenToConfig(utils.TemplateToken, utils.DefaultConfigPath); err != nil {
				utils.Log.Fatal(err)
			}

			if err := config.AddContextToConfig("local", utils.TemplateContext, utils.DefaultConfigPath, true, false); err != nil {
				utils.Log.Fatal(err)
			}

			utils.Log.Infof("Default config file created at %s", utils.DefaultConfigPath)
		}
	}

	viper.SetConfigFile(cfgFile)

	// Read matching environment variables, except for the meshconfig's own
	// top-level keys: CONTEXTS and TOKENS are common names, and either would
	// replace the whole section. viper passes each key through this replacer
	// before the lookup, and no variable name can contain "=", so these keys
	// and the ones nested under them never match.
	viper.SetEnvKeyReplacer(strings.NewReplacer("CONTEXTS", "CONTEXTS=", "TOKENS", "TOKENS="))
	viper.AutomaticEnv()

	if err := viper.ReadInConfig(); err != nil {
		utils.Log.Debugf("unable to read config file: %v", err)
	} else {
		utils.Log.Debug("Using config file:", viper.ConfigFileUsed())
	}
}

// checkConfigFile returns an error unless path names an existing file.
func checkConfigFile(path string) error {
	stat, err := os.Stat(path)
	if err != nil {
		return utils.ErrReadConfigFile(err)
	}
	if stat.IsDir() {
		return utils.ErrReadConfigFile(fmt.Errorf("%s is a directory", path))
	}
	return nil
}

// checkExplicitConfig returns an error when --config names a path that is
// not a file, so the command does not run with an empty config. Commands
// that do not read the meshconfig still run.
func checkExplicitConfig(cmd *cobra.Command) error {
	if cfgFile == utils.DefaultConfigPath || configFreeCommand(cmd) {
		return nil
	}
	return checkConfigFile(cfgFile)
}

// configFreeCommand reports whether cmd does not read the meshconfig.
// Without a subcommand, mesheryctl only prints help. Shell completion
// (__complete) disables flag parsing, so --config never reaches it.
func configFreeCommand(cmd *cobra.Command) bool {
	return !cmd.HasParent() || cmd.Name() == "help" || cmd.Name() == "completion" || isLocalDesignDiffCommand(cmd)
}

// isLocalDesignDiffCommand reports whether cmd is the offline local-vs-local
// form of `mesheryctl design diff` (no -f, --against, or --evaluated flags).
func isLocalDesignDiffCommand(cmd *cobra.Command) bool {
	if cmd == nil || cmd.CommandPath() != "mesheryctl design diff" {
		return false
	}
	for _, name := range []string{"file", "against", "evaluated"} {
		if f := cmd.Flags().Lookup(name); f != nil && f.Changed {
			return false
		}
	}
	return true
}

// checkConfigInOwnHooks makes commands under c that define their own
// persistent pre-run hook run checkExplicitConfig first: cobra runs only the
// nearest such hook, so the root one is skipped for them.
func checkConfigInOwnHooks(c *cobra.Command) {
	for _, sub := range c.Commands() {
		pre, preE := sub.PersistentPreRun, sub.PersistentPreRunE
		if pre != nil || preE != nil {
			sub.PersistentPreRun = nil
			sub.PersistentPreRunE = func(cmd *cobra.Command, args []string) error {
				if err := checkExplicitConfig(cmd); err != nil {
					return err
				}
				if preE != nil {
					return preE(cmd, args)
				}
				pre(cmd, args)
				return nil
			}
		}
		checkConfigInOwnHooks(sub)
	}
}

// Cobra parses flags before running OnInitialize. Look up the selected
// command so -o is interpreted according to its own flags (it can also
// mean a file path or organization ID).
func structuredOutputRequested(args []string) bool {
	cmd, _, err := RootCmd.Find(args)
	if err != nil {
		return false
	}
	output := cmd.Flags().Lookup("output-format")
	if output == nil || !output.Changed {
		return false
	}
	format := strings.TrimSpace(output.Value.String())
	return strings.EqualFold(format, "json") || strings.EqualFold(format, "yaml")
}

func setupLogger() {
	// default log level is info
	logLevel := logrus.InfoLevel

	// log level to debug if the -v flag is set
	if verbose {
		logLevel = logrus.DebugLevel
	}

	utils.Log = mesheryctllogger.GetMeshkitLogger(logLevel)
	if structuredOutputRequested(os.Args[1:]) || connections.DiagnosticsRequested() || system.SignupJSONOutputRequested() {
		utils.Log.UpdateLogOutput(os.Stderr)
	}
}
