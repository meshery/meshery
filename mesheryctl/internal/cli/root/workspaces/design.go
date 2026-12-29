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
	"github.com/meshery/schemas/models/v1beta3/workspace"
	"github.com/spf13/cobra"
)

type cmdWorkspaceDesignListFlags struct {
	Page     int `json:"page" validate:"min=1"`
	PageSize int `json:"pagesize" validate:"min=1,max=100"`
}

var workspaceDesignListFlags cmdWorkspaceDesignListFlags

var workspaceDesignCmd = &cobra.Command{
	Use:   "design",
	Short: "List, add and remove the designs of a workspace",
	Long: `List the designs of a workspace, add a design to it, or remove one from it.
Find more information at: https://docs.meshery.io/reference/mesheryctl/workspace/design`,
	Example: `
// List the designs of a workspace
mesheryctl workspace design list [workspaceId]

// Add a design to a workspace
mesheryctl workspace design add [workspaceId] [designId]

// Remove a design from a workspace
mesheryctl workspace design remove [workspaceId] [designId]
`,
	Args: func(cmd *cobra.Command, args []string) error {
		if len(args) == 0 {
			return utils.ErrInvalidArgument(errors.New("no subcommand specified. Usage: mesheryctl workspace design [subcommand]\nRun 'mesheryctl workspace design --help' to see detailed help message"))
		}
		return utils.ErrInvalidArgument(fmt.Errorf("'%s' is an invalid subcommand. Use 'mesheryctl workspace design --help' to display usage guide", args[0]))
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		return cmd.Help()
	},
}

var workspaceDesignListCmd = &cobra.Command{
	Use:   "list [workspaceId]",
	Short: "List the designs of a workspace",
	Long: `List the designs of a workspace.
Find more information at: https://docs.meshery.io/reference/mesheryctl/workspace/design/list`,
	Example: `
// List the designs of a workspace
mesheryctl workspace design list [workspaceId]

// List a specific page of the designs of a workspace
mesheryctl workspace design list [workspaceId] --page 2 --pagesize 5
`,
	Args: func(cmd *cobra.Command, args []string) error {
		usage := "Usage: mesheryctl workspace design list [workspaceId]\nRun 'mesheryctl workspace design list --help' to see detailed help message"
		return workspaceDesignArgs(args, 1, usage)
	},
	PreRunE: func(cmd *cobra.Command, args []string) error {
		return mesheryctlflags.ValidateCmdFlags(cmd, &workspaceDesignListFlags)
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		data := display.DisplayDataAsync{
			UrlPath:  workspaceDesignsPath(args[0]),
			DataType: "design",
			Header:   []string{"ID", "Name", "Visibility", "Updated At"},
			Page:     workspaceDesignListFlags.Page,
			PageSize: workspaceDesignListFlags.PageSize,
			IsPage:   cmd.Flags().Changed("page"),
		}
		if err := display.ListAsyncPagination(data, workspaceDesignRows); err != nil {
			var pageErr *display.PaginationError
			if errors.As(err, &pageErr) {
				err = pageErr.Cause
			}
			if isServerRefusal(err) {
				return errWorkspaceDesign("list the designs of", args[0], "", err)
			}
			return err
		}
		return nil
	},
}

var workspaceDesignAddCmd = &cobra.Command{
	Use:   "add [workspaceId] [designId]",
	Short: "Add a design to a workspace",
	Long: `Add a design to a workspace.
Find more information at: https://docs.meshery.io/reference/mesheryctl/workspace/design/add`,
	Example: `
// Add a design to a workspace
mesheryctl workspace design add [workspaceId] [designId]
`,
	Args: func(cmd *cobra.Command, args []string) error {
		return workspaceDesignArgs(args, 2, "Usage: mesheryctl workspace design add [workspaceId] [designId]\nRun 'mesheryctl workspace design add --help' to see detailed help message")
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		resp, err := api.Add(workspaceDesignsPath(args[0])+"/"+args[1], nil, nil)
		if err != nil {
			if isServerRefusal(err) {
				return errWorkspaceDesign("add design to", args[0], args[1], err)
			}
			return err
		}
		defer utils.SafeClose(resp.Body)

		utils.Log.Infof("Design %s added to workspace %s", args[1], args[0])
		return nil
	},
}

var workspaceDesignRemoveCmd = &cobra.Command{
	Use:   "remove [workspaceId] [designId]",
	Short: "Remove a design from a workspace",
	Long: `Remove a design from a workspace. The design itself is not deleted.
Find more information at: https://docs.meshery.io/reference/mesheryctl/workspace/design/remove`,
	Example: `
// Remove a design from a workspace
mesheryctl workspace design remove [workspaceId] [designId]
`,
	Args: func(cmd *cobra.Command, args []string) error {
		return workspaceDesignArgs(args, 2, "Usage: mesheryctl workspace design remove [workspaceId] [designId]\nRun 'mesheryctl workspace design remove --help' to see detailed help message")
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		resp, err := api.Delete(workspaceDesignsPath(args[0]) + "/" + args[1])
		if err != nil {
			if isServerRefusal(err) {
				return errWorkspaceDesign("remove design from", args[0], args[1], err)
			}
			return err
		}
		defer utils.SafeClose(resp.Body)

		utils.Log.Infof("Design %s removed from workspace %s", args[1], args[0])
		return nil
	},
}

// workspaceDesignArgs checks that exactly want IDs were given, the
// workspace ID first, and that each of them is a UUID. It mirrors
// workspaceEnvironmentArgs on purpose: the workspace design and team
// commands were added in parallel PRs, so each keeps its own copy, and the
// copies are to be folded into one helper taking the resource name once
// they have all landed. A fix to these messages belongs in every copy.
func workspaceDesignArgs(args []string, want int, usage string) error {
	names := []string{"workspace", "design"}[:want]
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

func workspaceDesignsPath(workspaceID string) string {
	return fmt.Sprintf("%s/%s/designs", workspacesApiPath, workspaceID)
}

func workspaceDesignRows(page *workspace.MesheryDesignPage) ([][]string, int64) {
	rows := make([][]string, 0, len(page.Designs))
	for _, d := range page.Designs {
		name, visibility, updated := string(d.Name), string(d.Visibility), "N/A"
		if name == "" {
			name = "N/A"
		}
		if visibility == "" {
			visibility = "N/A"
		}
		if !d.UpdatedAt.IsZero() {
			updated = d.UpdatedAt.Format("2006-01-02 15:04:05")
		}
		rows = append(rows, []string{d.ID.String(), name, visibility, updated})
	}
	return rows, int64(page.TotalCount)
}

func init() {
	workspaceDesignListCmd.Flags().IntVarP(&workspaceDesignListFlags.Page, "page", "p", 1, "Page number")
	workspaceDesignListCmd.Flags().IntVarP(&workspaceDesignListFlags.PageSize, "pagesize", "", 10, "Number of designs per page (max 100)")
	workspaceDesignCmd.AddCommand(workspaceDesignListCmd, workspaceDesignAddCmd, workspaceDesignRemoveCmd)
}
