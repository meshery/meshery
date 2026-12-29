package connections

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/api"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/display"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/schemas/models/v1beta3/connection"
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
		clusterIDs, err := meshsyncClusterIDs()
		if err != nil {
			return err
		}
		// With no cluster to ask for, the server would answer with an empty
		// list that looks like a cluster with nothing discovered yet.
		if len(clusterIDs) == 0 {
			_, err := fmt.Fprintln(cmd.OutOrStdout(), "No Kubernetes connection with a discovered cluster is registered yet. Connect a cluster to Meshery and try again.")
			return err
		}
		path, err := meshsyncResourcesPath(meshsyncListFlagsProvided, clusterIDs)
		if err != nil {
			return err
		}
		data := display.DisplayDataAsync{
			UrlPath:          path,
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

// meshsyncClusterIDs returns the server IDs of the Kubernetes connections,
// each once: the same cluster can be registered as more than one connection.
// A cluster that was unreachable when it was registered has an empty or all-zero
// server ID, and is left out.
// The server lists only the resources of the clusterIds it is sent, so like the
// UI the command asks for every Kubernetes connection.
func meshsyncClusterIDs() ([]string, error) {
	page, err := api.Fetch[connection.ConnectionPage](connectionApiPath + "?kind=kubernetes&pagesize=all")
	if err != nil {
		return nil, err
	}
	ids := []string{}
	if page != nil {
		seen := map[string]bool{}
		for _, c := range filterNonNilConnections(page.Connections) {
			if id, ok := c.Metadata["kubernetesServerId"].(string); ok && id != "" && id != uuid.Nil.String() && !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	return ids, nil
}

// meshsyncResourcesPath adds the clusters (a JSON array) and the filters as
// query parameters, repeated for each filter value (kind=a&kind=b) as the
// server reads them; paging and search are added by the pagination helper.
// Filter values are trimmed, and empty ones are skipped, like --search.
func meshsyncResourcesPath(flags meshsyncListFlags, clusterIDs []string) (string, error) {
	ids, err := json.Marshal(clusterIDs)
	if err != nil {
		return "", err
	}
	query := url.Values{"clusterIds": {string(ids)}}
	for key, values := range map[string][]string{"kind": flags.Kind, "namespace": flags.Namespace, "model": flags.Model} {
		for _, value := range values {
			if value = strings.TrimSpace(value); value != "" {
				query.Add(key, value)
			}
		}
	}
	return meshsyncResourcesApiPath + "?" + query.Encode(), nil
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
