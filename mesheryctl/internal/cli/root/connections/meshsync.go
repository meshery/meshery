package connections

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/api"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/display"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/models"
	"github.com/spf13/cobra"
)

const (
	meshsyncResourcesApiPath = "api/system/meshsync/resources"
	k8sContextsApiPath       = "api/system/kubernetes/contexts"
	k8sContextsPageSize      = 100
)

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
		data := display.DisplayDataAsync{
			UrlPath:          meshsyncResourcesPath(meshsyncListFlagsProvided, clusterIDs),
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

// meshsyncClusterIDs returns the server IDs of the registered Kubernetes contexts
// as a JSON array. The server lists only the resources of the clusterIds it is
// sent, so like the UI the command asks for every cluster Meshery knows.
func meshsyncClusterIDs() (string, error) {
	ids := []string{}
	for page := 0; ; page++ {
		contexts, err := api.Fetch[models.MesheryK8sContextPage](fmt.Sprintf("%s?page=%d&pagesize=%d", k8sContextsApiPath, page, k8sContextsPageSize))
		if err != nil {
			return "", err
		}
		if contexts == nil || len(contexts.Contexts) == 0 {
			break
		}
		for _, ctx := range contexts.Contexts {
			if ctx != nil && ctx.KubernetesServerID != nil {
				ids = append(ids, ctx.KubernetesServerID.String())
			}
		}
		if (page+1)*k8sContextsPageSize >= contexts.TotalCount {
			break
		}
	}
	data, err := json.Marshal(ids)
	return string(data), err
}

// meshsyncResourcesPath adds the clusters and the filters as query parameters,
// repeated for each filter value (kind=a&kind=b) as the server reads them;
// paging and search are added by the pagination helper.
func meshsyncResourcesPath(flags meshsyncListFlags, clusterIDs string) string {
	query := url.Values{"clusterIds": {clusterIDs}}
	for _, kind := range flags.Kind {
		query.Add("kind", kind)
	}
	for _, namespace := range flags.Namespace {
		query.Add("namespace", namespace)
	}
	for _, model := range flags.Model {
		query.Add("model", model)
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
