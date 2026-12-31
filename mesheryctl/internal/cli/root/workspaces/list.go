// Copyright Meshery Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
package workspaces

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/display"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/schemas/models/v1beta3/workspace"

	"github.com/spf13/cobra"
)

var listUsageMsg = "Usage: mesheryctl workspace list --orgId [orgId]\nRun 'mesheryctl workspace list --help' to see detailed help message"

type cmdWorkspaceListFlags struct {
	Page     int    `json:"page" validate:"min=1"`
	PageSize int    `json:"pagesize" validate:"min=1,max=100"`
	Count    bool   `json:"count" validate:"boolean"`
	OrgId    string `json:"orgId" validate:"required,uuid"`
	Search   string `json:"search"`
}

var workspaceListFlags cmdWorkspaceListFlags

var listWorkspaceCmd = &cobra.Command{
	Use:   "list",
	Short: "List registered workspaces",
	Long: `List name of all registered workspaces
Find more information at: https://docs.meshery.io/reference/mesheryctl/workspace/list`,
	Example: `
// List of workspaces under a specific organization
mesheryctl workspace list --orgId [orgId]

// List of workspaces under a specific organization for a specified page
mesheryctl workspace list --orgId [orgId] --page [page-number]

// Display number of available workspaces under a specific organization
mesheryctl workspace list --orgId [orgId] --count

// List only the workspaces whose name contains a text
mesheryctl workspace list --orgId [orgId] --search [text]
`,
	Args: func(cmd *cobra.Command, args []string) error {
		if len(args) != 0 {
			return utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", listUsageMsg))
		}
		return nil
	},
	PreRunE: func(cmd *cobra.Command, args []string) error {
		// Accept an organization ID padded with surrounding whitespace by
		// trimming it before validation and before it reaches the query.
		workspaceListFlags.OrgId = strings.TrimSpace(workspaceListFlags.OrgId)
		return mesheryctlflags.ValidateCmdFlags(cmd, &workspaceListFlags)
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		urlQueryParams := url.Values{}
		urlQueryParams.Add("orgId", workspaceListFlags.OrgId)
		if cmd.Flags().Changed("page") {
			// Adjusting page number to be zero-based index for API compatibility,
			// while keeping the user-facing flag as one-based index for better UX
			urlQueryParams.Add("page", fmt.Sprint(workspaceListFlags.Page-1))
		}
		// API will use default page size if pagesize flag is not provided,
		// so only add pagesize to query params if the flag is explicitly set by the user
		if cmd.Flags().Changed("pagesize") {
			urlQueryParams.Add("pagesize", fmt.Sprint(workspaceListFlags.PageSize))
		}
		urlPath := fmt.Sprintf("%s?%s", workspacesApiPath, urlQueryParams.Encode())

		modelData := display.DisplayDataAsync{
			UrlPath:          urlPath,
			DataType:         "workspace",
			Header:           []string{"ID", "Name", "Organization ID", "Description", "Created At", "Updated At"},
			Page:             workspaceListFlags.Page,
			PageSize:         workspaceListFlags.PageSize,
			IsPage:           cmd.Flags().Changed("page"),
			DisplayCountOnly: workspaceListFlags.Count,
			SearchTerm:       strings.TrimSpace(workspaceListFlags.Search),
		}

		return display.ListAsyncPagination(modelData, processDataToDisplay)
	},
}

func init() {
	listWorkspaceCmd.Flags().BoolVarP(&workspaceListFlags.Count, "count", "", false, "total number of registered workspaces")
	listWorkspaceCmd.Flags().StringVarP(&workspaceListFlags.OrgId, "orgId", "o", "", "Organization ID")
	listWorkspaceCmd.Flags().IntVarP(&workspaceListFlags.Page, "page", "", 1, "page number for paginated results. (default: 1)")
	listWorkspaceCmd.Flags().IntVarP(&workspaceListFlags.PageSize, "pagesize", "", 10, "number of items to be displayed per page for paginated results. (default: 10, max limit: 100)")
	listWorkspaceCmd.Flags().StringVarP(&workspaceListFlags.Search, "search", "", "", "(optional) list only the workspaces whose name contains this text")
}

func processDataToDisplay(workspaceResponse *workspace.WorkspacePage) ([][]string, int64) {
	if workspaceResponse == nil {
		return [][]string{}, 0
	}

	rows := [][]string{}

	for _, workspace := range workspaceResponse.Workspaces {
		description := "N/A"
		if workspace.Description != "" {
			description = workspace.Description
		}
		rows = append(rows, []string{
			workspace.ID.String(),
			workspace.Name,
			utils.FormatUUID(workspace.OrganizationID, "N/A"),
			description,
			utils.FormatTime(&workspace.CreatedAt, "2006-01-02 15:04:05", "N/A"),
			utils.FormatTime(&workspace.UpdatedAt, "2006-01-02 15:04:05", "N/A"),
		})
	}

	return rows, int64(workspaceResponse.TotalCount)
}
