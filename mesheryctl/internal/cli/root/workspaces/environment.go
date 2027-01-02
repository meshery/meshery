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
	"strings"

	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/api"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/display"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/schemas/models/v1beta3/environment"
	"github.com/spf13/cobra"
)

type cmdWorkspaceEnvironmentListFlags struct {
	Page     int `json:"page" validate:"min=1"`
	PageSize int `json:"pagesize" validate:"min=1,max=100"`
}

var workspaceEnvironmentListFlags cmdWorkspaceEnvironmentListFlags

var workspaceEnvironmentCmd = &cobra.Command{
	Use:   "environment",
	Short: "List, add and remove the environments of a workspace",
	Long: `List the environments of a workspace, add an environment to it, or remove one from it.
Find more information at: https://docs.meshery.io/reference/mesheryctl/workspace/environment`,
	Example: `
// List the environments of a workspace
mesheryctl workspace environment list [workspaceId]

// Add an environment to a workspace
mesheryctl workspace environment add [workspaceId] [environmentId]

// Remove an environment from a workspace
mesheryctl workspace environment remove [workspaceId] [environmentId]
`,
	Args: func(cmd *cobra.Command, args []string) error {
		if len(args) == 0 {
			return utils.ErrInvalidArgument(errors.New("no subcommand specified. Usage: mesheryctl workspace environment [subcommand]\nRun 'mesheryctl workspace environment --help' to see detailed help message"))
		}
		return utils.ErrInvalidArgument(fmt.Errorf("'%s' is an invalid subcommand. Use 'mesheryctl workspace environment --help' to display usage guide", args[0]))
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		return cmd.Help()
	},
}

var workspaceEnvironmentListCmd = &cobra.Command{
	Use:   "list [workspaceId]",
	Short: "List the environments of a workspace",
	Long: `List the environments of a workspace.
Find more information at: https://docs.meshery.io/reference/mesheryctl/workspace/environment/list`,
	Example: `
// List the environments of a workspace
mesheryctl workspace environment list [workspaceId]

// List a specific page of the environments of a workspace
mesheryctl workspace environment list [workspaceId] --page 2 --pagesize 5
`,
	Args: func(cmd *cobra.Command, args []string) error {
		usage := "Usage: mesheryctl workspace environment list [workspaceId]\nRun 'mesheryctl workspace environment list --help' to see detailed help message"
		return workspaceEnvironmentArgs(args, 1, usage)
	},
	PreRunE: func(cmd *cobra.Command, args []string) error {
		return mesheryctlflags.ValidateCmdFlags(cmd, &workspaceEnvironmentListFlags)
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		data := display.DisplayDataAsync{
			UrlPath:  workspaceEnvironmentsPath(args[0]),
			DataType: "environment",
			Header:   []string{"ID", "Name", "Organization ID", "Description"},
			Page:     workspaceEnvironmentListFlags.Page,
			PageSize: workspaceEnvironmentListFlags.PageSize,
			IsPage:   cmd.Flags().Changed("page"),
		}
		if err := display.ListAsyncPagination(data, workspaceEnvironmentRows); err != nil {
			var pageErr *display.PaginationError
			if errors.As(err, &pageErr) {
				err = pageErr.Cause
			}
			if isServerRefusal(err) {
				return errWorkspaceEnvironment("list the environments of", args[0], "", err)
			}
			return err
		}
		return nil
	},
}

var workspaceEnvironmentAddCmd = &cobra.Command{
	Use:   "add [workspaceId] [environmentId]",
	Short: "Add an environment to a workspace",
	Long: `Add an environment to a workspace.
Find more information at: https://docs.meshery.io/reference/mesheryctl/workspace/environment/add`,
	Example: `
// Add an environment to a workspace
mesheryctl workspace environment add [workspaceId] [environmentId]
`,
	Args: func(cmd *cobra.Command, args []string) error {
		return workspaceEnvironmentArgs(args, 2, "Usage: mesheryctl workspace environment add [workspaceId] [environmentId]\nRun 'mesheryctl workspace environment add --help' to see detailed help message")
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		resp, err := api.Add(workspaceEnvironmentsPath(args[0])+"/"+args[1], nil, nil)
		if err != nil {
			if isServerRefusal(err) {
				return errWorkspaceEnvironment("add environment to", args[0], args[1], err)
			}
			return err
		}
		defer utils.SafeClose(resp.Body)

		utils.Log.Infof("Environment %s added to workspace %s", args[1], args[0])
		return nil
	},
}

var workspaceEnvironmentRemoveCmd = &cobra.Command{
	Use:   "remove [workspaceId] [environmentId]",
	Short: "Remove an environment from a workspace",
	Long: `Remove an environment from a workspace. The environment itself is not deleted.
Find more information at: https://docs.meshery.io/reference/mesheryctl/workspace/environment/remove`,
	Example: `
// Remove an environment from a workspace
mesheryctl workspace environment remove [workspaceId] [environmentId]
`,
	Args: func(cmd *cobra.Command, args []string) error {
		return workspaceEnvironmentArgs(args, 2, "Usage: mesheryctl workspace environment remove [workspaceId] [environmentId]\nRun 'mesheryctl workspace environment remove --help' to see detailed help message")
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		resp, err := api.Delete(workspaceEnvironmentsPath(args[0]) + "/" + args[1])
		if err != nil {
			if isServerRefusal(err) {
				return errWorkspaceEnvironment("remove environment from", args[0], args[1], err)
			}
			return err
		}
		defer utils.SafeClose(resp.Body)

		utils.Log.Infof("Environment %s removed from workspace %s", args[1], args[0])
		return nil
	},
}

// workspaceEnvironmentArgs checks that exactly want IDs were given, the
// workspace ID first, and that each of them is a UUID.
func workspaceEnvironmentArgs(args []string, want int, usage string) error {
	names := []string{"workspace", "environment"}[:want]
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

// isServerRefusal reports whether err is Meshery Server turning the request
// down (a 404 or another failed status). Login, network and internal server
// errors keep their own code and remedy instead.
func isServerRefusal(err error) bool {
	switch meshkiterrors.GetCode(err) {
	case utils.ErrFailReqStatusCode, utils.ErrNotFoundCode:
		return true
	}
	return false
}

func workspaceEnvironmentsPath(workspaceID string) string {
	return fmt.Sprintf("%s/%s/environments", workspacesApiPath, workspaceID)
}

func workspaceEnvironmentRows(page *environment.EnvironmentPage) ([][]string, int64) {
	rows := make([][]string, 0, len(page.Environments))
	for _, e := range page.Environments {
		description := strings.TrimSpace(e.Description)
		if description == "" {
			description = "N/A"
		}
		rows = append(rows, []string{e.ID.String(), e.Name, e.OrganizationID.String(), description})
	}
	return rows, int64(page.TotalCount)
}

func init() {
	workspaceEnvironmentListCmd.Flags().IntVarP(&workspaceEnvironmentListFlags.Page, "page", "p", 1, "Page number")
	workspaceEnvironmentListCmd.Flags().IntVarP(&workspaceEnvironmentListFlags.PageSize, "pagesize", "", 10, "Number of environments per page (max 100)")
	workspaceEnvironmentCmd.AddCommand(workspaceEnvironmentListCmd, workspaceEnvironmentAddCmd, workspaceEnvironmentRemoveCmd)
}
