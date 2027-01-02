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

package dev

import (
	"fmt"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/spf13/cobra"
)

// availableSubcommands lists the subcommands registered under `dev` so the
// parent command can validate the first argument.
var availableSubcommands = []*cobra.Command{}

// DevCmd groups developer-workflow commands for people working on the Meshery
// codebase itself, as opposed to the user-facing commands that operate a
// running Meshery deployment.
var DevCmd = &cobra.Command{
	Use:   "dev",
	Short: "Developer workflow commands for contributing to Meshery",
	Long: `Dev groups commands that help contributors work on the Meshery codebase
itself, such as reproducing the required CI checks locally before pushing.
Find more information at: https://docs.meshery.io/reference/mesheryctl/dev`,
	Example: `
// Run the required Go checks locally before pushing
mesheryctl dev check`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if len(args) == 0 {
			return cmd.Help()
		}
		if ok := utils.IsValidSubcommand(availableSubcommands, args[0]); !ok {
			return utils.ErrInvalidArgument(fmt.Errorf("'%s' is an invalid command. Use 'mesheryctl dev --help' to display the usage guide", args[0]))
		}
		return nil
	},
}

func init() {
	availableSubcommands = []*cobra.Command{
		checkCmd,
	}
	DevCmd.AddCommand(availableSubcommands...)
}
