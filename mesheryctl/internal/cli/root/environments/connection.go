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

package environments

import (
	"errors"
	"fmt"

	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/api"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/display"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/schemas/models/v1beta3/connection"
	"github.com/spf13/cobra"
)

var environmentConnectionListFlags struct {
	Page     int
	PageSize int
}

var environmentConnectionCmd = &cobra.Command{
	Use:   "connection",
	Short: "List, add and remove the connections of an environment",
	Long: `List the connections assigned to an environment, assign a connection to it, or remove one from it.
Find more information at: https://docs.meshery.io/reference/mesheryctl/environment/connection`,
	Example: `
// List the connections of an environment
mesheryctl environment connection list [environmentId]

// Assign a connection to an environment
mesheryctl environment connection add [environmentId] [connectionId]

// Remove a connection from an environment
mesheryctl environment connection remove [environmentId] [connectionId]
`,
	Args: func(cmd *cobra.Command, args []string) error {
		if len(args) == 0 {
			return nil
		}
		return utils.ErrInvalidArgument(fmt.Errorf("'%s' is an invalid subcommand. Use 'mesheryctl environment connection --help' to display usage guide", args[0]))
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		return cmd.Help()
	},
}

var environmentConnectionListCmd = &cobra.Command{
	Use:   "list [environmentId]",
	Short: "List the connections of an environment",
	Long: `List the connections assigned to an environment.
Find more information at: https://docs.meshery.io/reference/mesheryctl/environment/connection/list`,
	Example: `
// List the connections of an environment
mesheryctl environment connection list [environmentId]

// List a specific page of the connections of an environment
mesheryctl environment connection list [environmentId] --page 2 --pagesize 5
`,
	Args: func(cmd *cobra.Command, args []string) error {
		usage := "Usage: mesheryctl environment connection list [environmentId]\nRun 'mesheryctl environment connection list --help' to see detailed help message"
		if err := environmentConnectionArgs(args, 1, usage); err != nil {
			return err
		}
		if environmentConnectionListFlags.Page < 1 || environmentConnectionListFlags.PageSize < 1 {
			return utils.ErrInvalidArgument(fmt.Errorf("--page and --pagesize must be at least 1\n\n%s", usage))
		}
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		data := display.DisplayDataAsync{
			UrlPath:  environmentConnectionsPath(args[0]),
			DataType: "connection",
			Header:   []string{"ID", "Name", "Type", "Kind", "Status"},
			Page:     environmentConnectionListFlags.Page,
			PageSize: environmentConnectionListFlags.PageSize,
			IsPage:   cmd.Flags().Changed("page"),
		}
		if err := display.ListAsyncPagination(data, environmentConnectionRows); err != nil {
			var pageErr *display.PaginationError
			if errors.As(err, &pageErr) {
				err = pageErr.Cause
			}
			if isServerRefusal(err) {
				return errEnvironmentConnection("list the connections of", args[0], "", err)
			}
			return err
		}
		return nil
	},
}

var environmentConnectionAddCmd = &cobra.Command{
	Use:   "add [environmentId] [connectionId]",
	Short: "Assign a connection to an environment",
	Long: `Assign a connection to an environment. Assigning a connection the
environment already has is not an error.
Find more information at: https://docs.meshery.io/reference/mesheryctl/environment/connection/add`,
	Example: `
// Assign a connection to an environment
mesheryctl environment connection add [environmentId] [connectionId]
`,
	Args: func(cmd *cobra.Command, args []string) error {
		return environmentConnectionArgs(args, 2, "Usage: mesheryctl environment connection add [environmentId] [connectionId]\nRun 'mesheryctl environment connection add --help' to see detailed help message")
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		resp, err := api.Add(environmentConnectionsPath(args[0])+"/"+args[1], nil, nil)
		if err != nil {
			if isServerRefusal(err) {
				return errEnvironmentConnection("assign connection to", args[0], args[1], err)
			}
			return err
		}
		defer utils.SafeClose(resp.Body)

		utils.Log.Infof("Connection %s assigned to environment %s", args[1], args[0])
		return nil
	},
}

var environmentConnectionRemoveCmd = &cobra.Command{
	Use:   "remove [environmentId] [connectionId]",
	Short: "Remove a connection from an environment",
	Long: `Remove a connection from an environment. The connection itself is not deleted.
Find more information at: https://docs.meshery.io/reference/mesheryctl/environment/connection/remove`,
	Example: `
// Remove a connection from an environment
mesheryctl environment connection remove [environmentId] [connectionId]
`,
	Args: func(cmd *cobra.Command, args []string) error {
		return environmentConnectionArgs(args, 2, "Usage: mesheryctl environment connection remove [environmentId] [connectionId]\nRun 'mesheryctl environment connection remove --help' to see detailed help message")
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		resp, err := api.Delete(environmentConnectionsPath(args[0]) + "/" + args[1])
		if err != nil {
			if isServerRefusal(err) {
				return errEnvironmentConnection("remove connection from", args[0], args[1], err)
			}
			return err
		}
		defer utils.SafeClose(resp.Body)

		utils.Log.Infof("Connection %s removed from environment %s", args[1], args[0])
		return nil
	},
}

// environmentConnectionArgs checks that exactly want IDs were given, the
// environment ID first, and that each of them is a UUID.
func environmentConnectionArgs(args []string, want int, usage string) error {
	names := []string{"environment", "connection"}[:want]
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

func environmentConnectionsPath(environmentID string) string {
	return fmt.Sprintf("%s/%s/connections", environmentApiPath, environmentID)
}

func environmentConnectionRows(page *connection.ConnectionPage) ([][]string, int64) {
	rows := make([][]string, 0, len(page.Connections))
	for _, c := range page.Connections {
		if c == nil {
			continue
		}
		name, status := c.Name, string(c.Status)
		if name == "" {
			name = "N/A"
		}
		if status == "" {
			status = "N/A"
		}
		rows = append(rows, []string{c.ID.String(), name, c.ConnectionType, c.Kind, status})
	}
	return rows, int64(page.TotalCount)
}

func init() {
	environmentConnectionListCmd.Flags().IntVarP(&environmentConnectionListFlags.Page, "page", "p", 1, "Page number")
	environmentConnectionListCmd.Flags().IntVarP(&environmentConnectionListFlags.PageSize, "pagesize", "", 10, "Number of connections per page")
	environmentConnectionCmd.AddCommand(environmentConnectionListCmd, environmentConnectionAddCmd, environmentConnectionRemoveCmd)
}
