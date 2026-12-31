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
	"errors"
	"fmt"

	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/api"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/display"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/schemas/models/v1beta2/team"
	"github.com/spf13/cobra"
)

type cmdWorkspaceTeamListFlags struct {
	Page     int `json:"page" validate:"min=1"`
	PageSize int `json:"pagesize" validate:"min=1,max=100"`
}

var workspaceTeamListFlags cmdWorkspaceTeamListFlags

var workspaceTeamCmd = &cobra.Command{
	Use:   "team",
	Short: "List, add and remove the teams of a workspace",
	Long: `List the teams of a workspace, add a team to it, or remove one from it.
Find more information at: https://docs.meshery.io/reference/mesheryctl/workspace/team`,
	Example: `
// List the teams of a workspace
mesheryctl workspace team list [workspaceId]

// Add a team to a workspace
mesheryctl workspace team add [workspaceId] [teamId]

// Remove a team from a workspace
mesheryctl workspace team remove [workspaceId] [teamId]
`,
	Args: func(cmd *cobra.Command, args []string) error {
		if len(args) == 0 {
			return utils.ErrInvalidArgument(errors.New("no subcommand specified. Usage: mesheryctl workspace team [subcommand]\nRun 'mesheryctl workspace team --help' to see detailed help message"))
		}
		return utils.ErrInvalidArgument(fmt.Errorf("'%s' is an invalid subcommand. Use 'mesheryctl workspace team --help' to display usage guide", args[0]))
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		return cmd.Help()
	},
}

var workspaceTeamListCmd = &cobra.Command{
	Use:   "list [workspaceId]",
	Short: "List the teams of a workspace",
	Long: `List the teams of a workspace.
Find more information at: https://docs.meshery.io/reference/mesheryctl/workspace/team/list`,
	Example: `
// List the teams of a workspace
mesheryctl workspace team list [workspaceId]

// List a specific page of the teams of a workspace
mesheryctl workspace team list [workspaceId] --page 2 --pagesize 5
`,
	Args: func(cmd *cobra.Command, args []string) error {
		usage := "Usage: mesheryctl workspace team list [workspaceId]\nRun 'mesheryctl workspace team list --help' to see detailed help message"
		return workspaceTeamArgs(args, 1, usage)
	},
	PreRunE: func(cmd *cobra.Command, args []string) error {
		return mesheryctlflags.ValidateCmdFlags(cmd, &workspaceTeamListFlags)
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		data := display.DisplayDataAsync{
			UrlPath:  workspaceTeamsPath(args[0]),
			DataType: "team",
			Header:   []string{"ID", "Name", "Updated At"},
			Page:     workspaceTeamListFlags.Page,
			PageSize: workspaceTeamListFlags.PageSize,
			IsPage:   cmd.Flags().Changed("page"),
		}
		if err := display.ListAsyncPagination(data, workspaceTeamRows); err != nil {
			var pageErr *display.PaginationError
			if errors.As(err, &pageErr) {
				err = pageErr.Cause
			}
			if isServerRefusal(err) {
				return errWorkspaceTeam("list the teams of", args[0], "", err)
			}
			return err
		}
		return nil
	},
}

var workspaceTeamAddCmd = &cobra.Command{
	Use:   "add [workspaceId] [teamId]",
	Short: "Add a team to a workspace",
	Long: `Add a team to a workspace.
Find more information at: https://docs.meshery.io/reference/mesheryctl/workspace/team/add`,
	Example: `
// Add a team to a workspace
mesheryctl workspace team add [workspaceId] [teamId]
`,
	Args: func(cmd *cobra.Command, args []string) error {
		return workspaceTeamArgs(args, 2, "Usage: mesheryctl workspace team add [workspaceId] [teamId]\nRun 'mesheryctl workspace team add --help' to see detailed help message")
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		resp, err := api.Add(workspaceTeamsPath(args[0])+"/"+args[1], nil, nil)
		if err != nil {
			if isServerRefusal(err) {
				return errWorkspaceTeam("add team to", args[0], args[1], err)
			}
			return err
		}
		defer utils.SafeClose(resp.Body)

		utils.Log.Infof("Team %s added to workspace %s", args[1], args[0])
		return nil
	},
}

var workspaceTeamRemoveCmd = &cobra.Command{
	Use:   "remove [workspaceId] [teamId]",
	Short: "Remove a team from a workspace",
	Long: `Remove a team from a workspace. The team itself is not deleted.
Find more information at: https://docs.meshery.io/reference/mesheryctl/workspace/team/remove`,
	Example: `
// Remove a team from a workspace
mesheryctl workspace team remove [workspaceId] [teamId]
`,
	Args: func(cmd *cobra.Command, args []string) error {
		return workspaceTeamArgs(args, 2, "Usage: mesheryctl workspace team remove [workspaceId] [teamId]\nRun 'mesheryctl workspace team remove --help' to see detailed help message")
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		resp, err := api.Delete(workspaceTeamsPath(args[0]) + "/" + args[1])
		if err != nil {
			if isServerRefusal(err) {
				return errWorkspaceTeam("remove team from", args[0], args[1], err)
			}
			return err
		}
		defer utils.SafeClose(resp.Body)

		utils.Log.Infof("Team %s removed from workspace %s", args[1], args[0])
		return nil
	},
}

// workspaceTeamArgs checks that exactly want IDs were given, the
// workspace ID first, and that each of them is a UUID. It mirrors
// workspaceEnvironmentArgs on purpose: the workspace design and team
// commands were added in parallel PRs, so each keeps its own copy, and the
// copies are to be folded into one helper taking the resource name once
// they have all landed. A fix to these messages belongs in every copy.
func workspaceTeamArgs(args []string, want int, usage string) error {
	names := []string{"workspace", "team"}[:want]
	if len(args) < want {
		return utils.ErrInvalidArgument(fmt.Errorf("[ %s ID ] isn't specified\n\n%s", names[len(args)], usage))
	}
	if len(args) > want {
		return utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", usage))
	}
	for i, id := range args {
		if !utils.IsUUID(id) {
			return utils.ErrInvalidUUID(fmt.Errorf("invalid %s ID: %s", names[i], id))
		}
	}
	return nil
}

func workspaceTeamsPath(workspaceID string) string {
	return fmt.Sprintf("%s/%s/teams", workspacesApiPath, workspaceID)
}

func workspaceTeamRows(page *team.TeamPage) ([][]string, int64) {
	rows := make([][]string, 0, len(page.Teams))
	for _, t := range page.Teams {
		name, updated := t.Name, "N/A"
		if name == "" {
			name = "N/A"
		}
		if !t.UpdatedAt.IsZero() {
			updated = t.UpdatedAt.Format("2006-01-02 15:04:05")
		}
		rows = append(rows, []string{t.ID.String(), name, updated})
	}
	var total int64
	if page.TotalCount != nil {
		total = int64(*page.TotalCount)
	}
	return rows, total
}

func init() {
	workspaceTeamListCmd.Flags().IntVarP(&workspaceTeamListFlags.Page, "page", "p", 1, "Page number")
	workspaceTeamListCmd.Flags().IntVarP(&workspaceTeamListFlags.PageSize, "pagesize", "", 10, "Number of teams per page (max 100)")
	workspaceTeamCmd.AddCommand(workspaceTeamListCmd, workspaceTeamAddCmd, workspaceTeamRemoveCmd)
}
