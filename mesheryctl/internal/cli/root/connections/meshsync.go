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

package connections

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/display"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/models"
	"github.com/spf13/cobra"
)

const meshsyncResourcesApiPath = "api/system/meshsync/resources"

type meshsyncListFlags struct {
	Count     bool     `json:"count" validate:"boolean"`
	Kind      []string `json:"kind"`
	Namespace []string `json:"namespace"`
	Model     []string `json:"model"`
	Search    string   `json:"search"`
	PageSize  int      `json:"pagesize" validate:"gte=1"`
	Page      int      `json:"page" validate:"gte=1"`
}

var meshsyncListFlagsProvided meshsyncListFlags

var meshsyncCmd = &cobra.Command{
	Use:   "meshsync",
	Short: "View the Kubernetes resources discovered by MeshSync",
	Long: `View the Kubernetes resources that MeshSync has discovered in your connected clusters.
Find more information at: https://docs.meshery.io/reference/mesheryctl/connection/meshsync`,
	Example: `
// List the resources discovered by MeshSync
mesheryctl connection meshsync list
`,
	Args: func(cmd *cobra.Command, args []string) error {
		if len(args) == 0 {
			return nil
		}
		return utils.ErrInvalidArgument(fmt.Errorf("'%s' is an invalid subcommand. Use 'mesheryctl connection meshsync --help' to display usage guide", args[0]))
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		return cmd.Help()
	},
}

var meshsyncListCmd = &cobra.Command{
	Use:   "list",
	Short: "List the Kubernetes resources discovered by MeshSync",
	Long: `List the Kubernetes resources that MeshSync has discovered in your connected clusters.
Narrow the list with --kind, --namespace and --model, each of which can be given more
than once, and with --search, which matches resource names.
Find more information at: https://docs.meshery.io/reference/mesheryctl/connection/meshsync/list`,
	Example: `
// List the resources discovered by MeshSync
mesheryctl connection meshsync list

// List the pods and services of the default namespace
mesheryctl connection meshsync list --kind Pod --kind Service --namespace default

// Display only the number of discovered resources
mesheryctl connection meshsync list --count
`,
	Args: func(cmd *cobra.Command, args []string) error {
		if len(args) > 0 {
			return utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\nUsage: mesheryctl connection meshsync list [flags]\nRun 'mesheryctl connection meshsync list --help' to see detailed help message"))
		}
		return nil
	},
	PreRunE: func(cmd *cobra.Command, args []string) error {
		return mesheryctlflags.ValidateCmdFlags(cmd, &meshsyncListFlagsProvided)
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		data := display.DisplayDataAsync{
			UrlPath:          meshsyncResourcesPath(meshsyncListFlagsProvided),
			DataType:         "resource",
			Header:           []string{"ID", "Name", "Namespace", "Kind", "API Version"},
			Page:             meshsyncListFlagsProvided.Page,
			PageSize:         meshsyncListFlagsProvided.PageSize,
			IsPage:           cmd.Flags().Changed("page"),
			DisplayCountOnly: meshsyncListFlagsProvided.Count,
			SearchTerm:       strings.TrimSpace(meshsyncListFlagsProvided.Search),
		}
		return display.ListAsyncPagination(data, meshsyncResourceRows)
	},
}

// meshsyncResourcesPath adds the filters as repeated query parameters
// (kind=a&kind=b), which is how the server reads them; paging and search
// are added by the pagination helper.
func meshsyncResourcesPath(flags meshsyncListFlags) string {
	query := url.Values{}
	for _, kind := range flags.Kind {
		query.Add("kind", kind)
	}
	for _, namespace := range flags.Namespace {
		query.Add("namespace", namespace)
	}
	for _, model := range flags.Model {
		query.Add("model", model)
	}
	if len(query) == 0 {
		return meshsyncResourcesApiPath
	}
	return meshsyncResourcesApiPath + "?" + query.Encode()
}

func meshsyncResourceRows(page *models.MeshSyncResourcesAPIResponse) ([][]string, int64) {
	if page == nil {
		return [][]string{}, 0
	}
	rows := make([][]string, 0, len(page.Resources))
	for _, resource := range page.Resources {
		name, namespace := "N/A", "N/A"
		if meta := resource.KubernetesResourceMeta; meta != nil {
			if meta.Name != "" {
				name = meta.Name
			}
			if meta.Namespace != "" {
				namespace = meta.Namespace
			}
		}
		rows = append(rows, []string{resource.ID, name, namespace, resource.Kind, resource.APIVersion})
	}
	return rows, page.TotalCount
}

func init() {
	meshsyncListCmd.Flags().BoolVarP(&meshsyncListFlagsProvided.Count, "count", "c", false, "Display the number of discovered resources only")
	meshsyncListCmd.Flags().StringSliceVarP(&meshsyncListFlagsProvided.Kind, "kind", "k", []string{}, "Show only resources of this kind (repeatable)")
	meshsyncListCmd.Flags().StringSliceVarP(&meshsyncListFlagsProvided.Namespace, "namespace", "n", []string{}, "Show only resources in this namespace, and the namespace itself (repeatable)")
	meshsyncListCmd.Flags().StringSliceVarP(&meshsyncListFlagsProvided.Model, "model", "m", []string{}, "Show only resources of this model (repeatable)")
	meshsyncListCmd.Flags().StringVarP(&meshsyncListFlagsProvided.Search, "search", "s", "", "Show only resources whose name matches")
	meshsyncListCmd.Flags().IntVarP(&meshsyncListFlagsProvided.Page, "page", "p", 1, "Page number")
	meshsyncListCmd.Flags().IntVarP(&meshsyncListFlagsProvided.PageSize, "pagesize", "", 10, "Number of resources per page")
	meshsyncCmd.AddCommand(meshsyncListCmd)
}
