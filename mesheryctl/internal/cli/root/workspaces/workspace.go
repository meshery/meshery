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

package workspaces

import (
	"fmt"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"

	"github.com/spf13/cobra"
)

var (
	availableSubcommands = []*cobra.Command{listWorkspaceCmd, createWorkspaceCmd, viewWorkspaceCmd, workspaceEnvironmentCmd, workspaceDesignCmd, workspaceTeamCmd}
	workspacesApiPath    = "api/workspaces"
)

var WorkSpaceCmd = &cobra.Command{
	Use:   "workspace",
	Short: "Manage workspaces under an organization",
	Long: `Create, list, and view workspaces under an organization, and manage the environments, designs and teams of a workspace
Find more information at: https://docs.meshery.io/reference/mesheryctl/workspace`,
	Example: `

// List workspaces under a specific organization
mesheryctl workspace list --orgId [orgId]

// Create a workspace
mesheryctl workspace create --orgId [orgId] --name [name] --description [description]

// View details of a specific workspace by ID
mesheryctl workspace view [workspace-id] --orgId [orgId]

// View details of a specific workspace by name
mesheryctl workspace view [workspace-name] --orgId [orgId]

// List the environments of a workspace
mesheryctl workspace environment list [workspaceId]

// List the designs of a workspace
mesheryctl workspace design list [workspaceId]

// List the teams of a workspace
mesheryctl workspace team list [workspaceId]
	`,
	Args: func(cmd *cobra.Command, args []string) error {
		// Extra arguments after an unknown subcommand are reported in RunE,
		// which names the subcommand instead of saying none was given.
		if len(args) == 0 {
			return returnInvalidArgumentProvidedError()
		}
		return nil
	},

	RunE: func(cmd *cobra.Command, args []string) error {
		if ok := utils.IsValidSubcommand(availableSubcommands, args[0]); !ok {
			return utils.ErrInvalidArgument(fmt.Errorf("'%s' is an invalid subcommand. Please provide required options from [%s]. Use 'mesheryctl workspace --help' to display usage guide", args[0], utils.SubcommandNames(availableSubcommands)))
		}

		// A known subcommand only gets here after "--", which stops cobra
		// from running it, so the arguments were not used.
		return errUnusedArguments(args)
	},
}

const workspaceUsageMsg = "Usage: mesheryctl workspace [subcommand]\nRun 'mesheryctl workspace --help' to see detailed help message"

func returnInvalidArgumentProvidedError() error {
	return utils.ErrInvalidArgument(fmt.Errorf("no subcommand specified. %s", workspaceUsageMsg))
}

func errUnusedArguments(args []string) error {
	return utils.ErrInvalidArgument(fmt.Errorf("unexpected argument(s) %q. %s", args, workspaceUsageMsg))
}

func init() {
	WorkSpaceCmd.AddCommand(availableSubcommands...)
}
