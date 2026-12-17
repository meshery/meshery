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
	"strings"

	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	mesheryctllogger "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/logger"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/adapter"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/components"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/connections"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/design"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/environments"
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
	"github.com/spf13/pflag"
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
		return nil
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
		perf.PerfCmd,
		adapter.AdapterCmd,
		experimental.ExpCmd,
		filter.FilterCmd,
		registry.RegistryCmd,
		components.ComponentCmd,
		model.ModelCmd,
		environments.EnvironmentCmd,
		connections.ConnectionsCmd,
		organizations.OrgCmd,
		relationships.RelationshipCmd,
		workspaces.WorkSpaceCmd,
	}

	RootCmd.AddCommand(availableSubcommands...)
	RootCmd.SetHelpCommand(newHelpCommand())
}

func newHelpCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "help [command]",
		Short: "Show help for any command",
		Long:  "Show help for any command.",
		Run: func(c *cobra.Command, args []string) {
			cmd, _, err := c.Root().Find(args)
			if cmd == nil || err != nil {
				c.Println(c.UsageString())
				return
			}
			cmd.InitDefaultHelpFlag()
			cmd.HelpFunc()(cmd, args)
		},
	}
}

func TreePath() *cobra.Command {
	return RootCmd
}

// initConfig reads in config file and ENV variables if set.
func initConfig() {
	utils.CfgFile = cfgFile
	// initialize the path to the kubeconfig file
	utils.SetKubeConfig()
	// Allow user to override config file with use of --config global flag
	if cfgFile != utils.DefaultConfigPath {
		// Use config file from the flag.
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

	viper.AutomaticEnv() // read in environment variables that match

	if err := viper.ReadInConfig(); err != nil {
		utils.Log.Debugf("unable to read config file: %v", err)
	} else {
		utils.Log.Debug("Using config file:", viper.ConfigFileUsed())
	}
}

// structuredOutputRequested reports whether the command line asks for machine
// readable output, in which case diagnostics must go to stderr so stdout stays
// parseable.
//
// It reads os.Args rather than the parsed flags because -o belongs to the leaf
// command and this runs before RunE. That means it has to follow pflag's own
// rules: the last occurrence wins, `--` ends flag parsing, and a shorthand
// value may be attached (-ojson) or part of a cluster (-vo json).
func structuredOutputRequested(args []string) bool {
	var format string
	for i := 0; i < len(args); i++ {
		// Everything after `--` is positional, even when it looks like a flag,
		// so `mesheryctl ... -- -o json` must not route diagnostics to stderr.
		if args[i] == "--" {
			break
		}
		if value, ok := outputFormatValue(args, &i, args[i]); ok {
			format = value
		}
	}
	return isStructuredFormat(format)
}

// outputFormatValue reports whether arg selects the output format flag and
// returns its value, advancing i past a value written as the next argument.
func outputFormatValue(args []string, i *int, arg string) (string, bool) {
	const long, short = "--output-format", "o"

	switch {
	case arg == long:
		return followingValue(args, i)
	case strings.HasPrefix(arg, long+"="):
		return strings.TrimPrefix(arg, long+"="), true
	case strings.HasPrefix(arg, "--"), !strings.HasPrefix(arg, "-"), len(arg) < 2:
		// Not a shorthand flag, so it cannot carry the value.
		return "", false
	}

	// A shorthand cluster. pflag gives the rest of the cluster to the first
	// shorthand that takes a value, so only shorthands before that one are flags
	// of their own: `-vo json` is -v then -o, while `-ttoken.json` is -t with the
	// value `token.json` and carries no -o at all. Scanning for any `o` in the
	// cluster would read a value such as `token.json` as a flag and lose a real
	// -o written earlier on the command line.
	cluster := strings.TrimPrefix(arg, "-")
	for index := 0; index < len(cluster); index++ {
		if cluster[index] != short[0] {
			if !isBoolShorthand(cluster[index]) {
				return "", false
			}
			continue
		}

		rest := cluster[index+1:]
		if strings.HasPrefix(rest, "=") {
			// `-o=` is an explicitly empty value, not an invitation to consume
			// the next argument.
			return strings.TrimPrefix(rest, "="), true
		}
		if rest != "" {
			return rest, true
		}
		return followingValue(args, i)
	}

	return "", false
}

// isBoolShorthand reports whether ch names a shorthand flag that takes no value,
// and so can be followed by another shorthand in the same cluster. It looks the
// shorthand up across the command tree (cobra adds -h lazily, so it is listed
// explicitly); any other shorthand consumes the remainder of the cluster.
func isBoolShorthand(ch byte) bool {
	if ch == 'h' {
		return true
	}
	found := false
	var walk func(*cobra.Command)
	walk = func(cmd *cobra.Command) {
		visit := func(f *pflag.Flag) {
			if f.Shorthand == string(ch) && f.NoOptDefVal != "" {
				found = true
			}
		}
		cmd.Flags().VisitAll(visit)
		cmd.PersistentFlags().VisitAll(visit)
		for _, c := range cmd.Commands() {
			walk(c)
		}
	}
	walk(RootCmd)
	return found
}

func followingValue(args []string, i *int) (string, bool) {
	if *i+1 >= len(args) || args[*i+1] == "--" {
		return "", false
	}
	*i++
	return args[*i], true
}

func isStructuredFormat(format string) bool {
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
	if structuredOutputRequested(os.Args) || connections.DiagnosticsRequested() || system.SignupJSONOutputRequested() {
		utils.Log.UpdateLogOutput(os.Stderr)
	}
}
