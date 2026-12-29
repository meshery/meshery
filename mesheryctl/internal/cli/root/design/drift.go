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

package design

import (
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/api"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/display"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/pattern/core"
	"github.com/meshery/meshery/server/models/pattern/stages"
	"github.com/meshery/meshkit/models/patterns"
	"github.com/meshery/meshkit/orchestration"
	"github.com/meshery/meshsync/pkg/model"
	"github.com/meshery/schemas/models/v1beta2/component"
	"github.com/meshery/schemas/models/v1beta3/design"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

const (
	driftContextPageSize = 100
	driftValueWidth      = 60
)

type clusterDrift struct {
	ID         string           `json:"id"`
	Name       string           `json:"name"`
	Components []componentDrift `json:"components"`
}

type designDrift struct {
	DesignID string         `json:"designId"`
	Name     string         `json:"name"`
	Status   driftStatus    `json:"status"`
	Clusters []clusterDrift `json:"clusters"`
}

var designDriftFlags struct {
	OutputFormat string
}

var driftCmd = &cobra.Command{
	Use:   "drift [design-name | ID]",
	Short: "Detect drift between a deployed design and its clusters",
	Long: `Compare a saved design with the live resources MeshSync recorded for it.
Each component is reported as inSync, drifted, missing, or unknown when it could
not be checked. The command exits with a non-zero status unless every component
is inSync.

Only fields the design sets are compared. Entries added to a ConfigMap, a Secret
or a list are also reported, except for lists of a Pod. Secret values are
compared but never printed. Clusters without resources labeled with the design
are skipped.

The report reflects the last state MeshSync recorded. If a cluster is
disconnected or MeshSync is not running, later changes are not detected.

Find more information at: https://docs.meshery.io/reference/mesheryctl/design/drift`,
	Example: `
// Show how the deployed resources of a design differ from it
mesheryctl design drift [design-name | ID]

// Print the report as JSON
mesheryctl design drift [design-name | ID] --output-format json
`,
	Args: func(_ *cobra.Command, args []string) error {
		if len(args) != 1 || strings.TrimSpace(args[0]) == "" {
			return utils.ErrInvalidArgument(fmt.Errorf("expected exactly one design name or ID (quote names that contain spaces)\n\nUsage: mesheryctl design drift [design-name | ID]\nRun 'mesheryctl design drift --help' to see detailed help message"))
		}
		return nil
	},
	PreRunE: func(_ *cobra.Command, _ []string) error {
		designDriftFlags.OutputFormat = strings.ToLower(designDriftFlags.OutputFormat)
		if designDriftFlags.OutputFormat == "table" {
			return nil
		}
		_, err := (&display.OutputFormatterFactory[designDrift]{}).New(designDriftFlags.OutputFormat, designDrift{})
		return err
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		saved, err := fetchSavedDesign(args[0])
		if err != nil {
			return err
		}
		report, err := detectDrift(saved)
		if err != nil {
			return err
		}

		if designDriftFlags.OutputFormat == "table" {
			utils.FprintTable(cmd.OutOrStdout(), []string{"CLUSTER", "COMPONENT", "STATUS", "FIELD", "DESIGN", "LIVE"}, driftRows(report), nil)
		} else {
			formatter, err := (&display.OutputFormatterFactory[designDrift]{}).New(designDriftFlags.OutputFormat, report)
			if err != nil {
				return err
			}
			if err := formatter.WithOutput(cmd.OutOrStdout()).Display(); err != nil {
				return err
			}
		}
		if report.Status != driftInSync {
			return ErrDesignDrift(report)
		}
		return nil
	},
}

// fetchSavedDesign resolves a design name or ID and prepares its components as
// a deployment does. References use the position of a component in the saved
// design, so they are resolved before annotations are removed.
func fetchSavedDesign(nameOrID string) (*design.PatternFile, error) {
	mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
	if err != nil {
		return nil, err
	}
	baseURL := mctlCfg.GetBaseMesheryURL()
	id, isID, err := utils.ValidId(baseURL, nameOrID, "pattern")
	if err != nil {
		return nil, utils.ErrInvalidNameOrID(err)
	}
	if !isID {
		var found bool
		if _, id, found, err = utils.ValidName(baseURL, nameOrID, "pattern"); err != nil {
			return nil, utils.ErrInvalidNameOrID(err)
		}
		if !found {
			return nil, ErrDesignNotFound(nameOrID)
		}
	}

	saved, err := api.Fetch[models.MesheryPattern]("api/pattern/" + url.PathEscape(id))
	if err != nil {
		return nil, err
	}
	file, err := core.NewPatternFile([]byte(saved.PatternFile))
	if err != nil {
		return nil, ErrParseDesignFile(err)
	}
	// The deployment labels resources with the ID the design is saved under.
	if saved.ID != nil {
		file.ID = *saved.ID
	}
	file.Name = saved.Name
	stages.CreateChain().
		Add(stages.Format()).
		Add(stages.FillerFor(nil, true)).
		Add(func(_ *stages.Data, stageErr error, _ stages.ChainStageNextFunction) { err = stageErr }).
		Process(&stages.Data{Pattern: &file})
	if err != nil {
		return nil, ErrParseDesignFile(err)
	}
	patterns.ProcessAnnotations(&file)
	return &file, nil
}

// detectDrift checks the design on every cluster that has resources labeled
// with it.
func detectDrift(saved *design.PatternFile) (designDrift, error) {
	report := designDrift{DesignID: saved.ID.String(), Name: saved.Name, Status: driftInSync}
	contexts, err := fetchKubernetesContexts()
	if err != nil {
		return report, err
	}

	checked := map[string]bool{}
	for _, context := range contexts {
		if context == nil || context.KubernetesServerID == nil || checked[context.KubernetesServerID.String()] {
			continue
		}
		clusterID := context.KubernetesServerID.String()
		checked[clusterID] = true

		deployed, err := fetchLiveResources(clusterID, url.Values{
			"label":    {orchestration.ResourceSourceDesignIdLabelKey + "=" + report.DesignID},
			"pageSize": {"all"},
		}, true)
		if err != nil {
			return report, err
		}
		if len(deployed.Resources) == 0 {
			continue
		}
		inventory := &clusterInventory{
			clusterID: clusterID, designID: report.DesignID, deployed: deployed.Resources,
			kinds: map[string][]model.KubernetesResource{}, namespaces: map[string]bool{},
		}

		cluster := clusterDrift{ID: clusterID, Name: context.Name, Components: []componentDrift{}}
		for _, comp := range saved.Components {
			result, err := inventory.checkComponent(comp)
			if err != nil {
				return report, err
			}
			cluster.Components = append(cluster.Components, result)
			switch result.Status {
			case driftDrifted, driftMissing:
				report.Status = driftDrifted
			case driftUnknown:
				if report.Status == driftInSync {
					report.Status = driftUnknown
				}
			}
		}
		report.Clusters = append(report.Clusters, cluster)
	}
	if len(report.Clusters) == 0 {
		return report, ErrDesignNotDeployed(saved.Name)
	}
	return report, nil
}

// clusterInventory reads what MeshSync recorded for one cluster. It keeps the
// answers that several components of a design need.
type clusterInventory struct {
	clusterID, designID string
	// deployed holds the resources labeled with the design.
	deployed []model.KubernetesResource
	// kinds holds the resources of a kind, without their contents.
	kinds map[string][]model.KubernetesResource
	// namespaces tells whether MeshSync recorded any resource in a namespace.
	namespaces map[string]bool
}

func (i *clusterInventory) checkComponent(comp *component.ComponentDefinition) (componentDrift, error) {
	metadata, _ := comp.Configuration["metadata"].(map[string]any)
	namespace, _ := metadata["namespace"].(string)
	if namespace == "" {
		namespace = "default"
	}
	result := componentDrift{ID: comp.ID.String(), Kind: comp.Component.Kind, Name: comp.DisplayName, Namespace: namespace}

	live, err := i.findLiveResource(comp, namespace)
	if err != nil {
		return result, err
	}
	if owner := designLabel(live); owner != "" && owner != i.designID {
		result.Namespace = live.KubernetesResourceMeta.Namespace
		result.Status = driftMissing
		result.Reason = "the resource with this name belongs to design " + owner
		return result, nil
	}
	if live != nil {
		result.Namespace = live.KubernetesResourceMeta.Namespace
		result.Status, result.Reason, result.Fields, err = compareComponent(comp, live)
		if err != nil {
			return result, utils.ErrMarshal(err)
		}
		return result, nil
	}

	result.Reason, err = i.unwatchedReason(comp, namespace)
	if err != nil {
		return result, err
	}
	// A kind without namespaces has none to report.
	if slices.ContainsFunc(i.kinds[comp.Component.Kind], func(r model.KubernetesResource) bool {
		return r.KubernetesResourceMeta != nil && r.KubernetesResourceMeta.Namespace == "" && apiGroup(r.APIVersion) == apiGroup(comp.Component.Version)
	}) {
		result.Namespace = ""
	}
	result.Status = driftMissing
	if result.Reason != "" {
		result.Status = driftUnknown
	}
	return result, nil
}

// unwatchedReason tells why a component that was not found may still exist.
// MeshSync watches a configurable set of kinds and namespaces. Without any
// resource of the same kind or namespace, a deleted resource cannot be told
// apart from one MeshSync never saw.
func (i *clusterInventory) unwatchedReason(comp *component.ComponentDefinition, namespace string) (string, error) {
	kind := comp.Component.Kind
	if _, ok := i.kinds[kind]; !ok {
		response, err := fetchLiveResources(i.clusterID, url.Values{"kind": {kind}, "pageSize": {"all"}}, false)
		if err != nil {
			return "", err
		}
		i.kinds[kind] = response.Resources
	}
	kindSeen := false
	for _, r := range i.kinds[kind] {
		if r.KubernetesResourceMeta == nil || apiGroup(r.APIVersion) != apiGroup(comp.Component.Version) {
			continue
		}
		// A kind without namespaces needs no check of the namespace.
		if r.KubernetesResourceMeta.Namespace == "" || r.KubernetesResourceMeta.Namespace == namespace {
			return "", nil
		}
		kindSeen = true
	}
	if !kindSeen {
		return fmt.Sprintf("MeshSync has no %s %s in this cluster: it was deleted, or MeshSync does not watch this kind", comp.Component.Version, kind), nil
	}

	if _, ok := i.namespaces[namespace]; !ok {
		inNamespace := func(r model.KubernetesResource) bool {
			return r.KubernetesResourceMeta != nil && r.KubernetesResourceMeta.Namespace == namespace
		}
		i.namespaces[namespace] = slices.ContainsFunc(i.deployed, inNamespace)
		if !i.namespaces[namespace] {
			// The filter also returns the Namespace itself, so one more is needed.
			response, err := fetchLiveResources(i.clusterID, url.Values{"namespace": {namespace}, "pageSize": {"2"}}, false)
			if err != nil {
				return "", err
			}
			i.namespaces[namespace] = slices.ContainsFunc(response.Resources, inNamespace)
		}
	}
	if !i.namespaces[namespace] {
		return fmt.Sprintf("MeshSync has no resources in namespace %s: they were deleted, or MeshSync does not watch this namespace", namespace), nil
	}
	return "", nil
}

// designLabel returns the ID of the design a resource is labeled with.
func designLabel(r *model.KubernetesResource) string {
	if r == nil {
		return ""
	}
	for _, label := range r.KubernetesResourceMeta.Labels {
		if label.Key == orchestration.ResourceSourceDesignIdLabelKey {
			return label.Value
		}
	}
	return ""
}

// findLiveResource looks the component up by kind, name and namespace, first
// among the resources labeled with the design and then among all others, for
// one whose Meshery labels were removed.
func (i *clusterInventory) findLiveResource(comp *component.ComponentDefinition, namespace string) (*model.KubernetesResource, error) {
	if live := matchResource(comp, namespace, i.deployed); live != nil {
		return live, nil
	}
	candidates, err := fetchLiveResources(i.clusterID, url.Values{
		"kind": {comp.Component.Kind}, "search": {comp.DisplayName}, "pageSize": {"all"},
	}, true)
	if err != nil {
		return nil, err
	}
	return matchResource(comp, namespace, candidates.Resources), nil
}

// matchResource prefers a resource of the component's API version over one of
// another version. Kinds are not unique across API groups, so a resource of
// another group never matches.
func matchResource(comp *component.ComponentDefinition, namespace string, resources []model.KubernetesResource) *model.KubernetesResource {
	var match *model.KubernetesResource
	for i := range resources {
		r := &resources[i]
		meta := r.KubernetesResourceMeta
		if meta == nil || r.Kind != comp.Component.Kind || meta.Name != comp.DisplayName ||
			(meta.Namespace != "" && meta.Namespace != namespace) ||
			apiGroup(r.APIVersion) != apiGroup(comp.Component.Version) {
			continue
		}
		if r.APIVersion == comp.Component.Version {
			return r
		}
		if match == nil {
			match = r
		}
	}
	return match
}

// apiGroup returns the group of an apiVersion, which is empty for the core API.
func apiGroup(apiVersion string) string {
	group, _, found := strings.Cut(apiVersion, "/")
	if !found {
		return ""
	}
	return group
}

// fetchLiveResources lists the resources MeshSync recorded for a cluster. Their
// spec, labels and annotations are included only withContents.
func fetchLiveResources(clusterID string, query url.Values, withContents bool) (*models.MeshSyncResourcesAPIResponse, error) {
	clusterIDs, err := json.Marshal([]string{clusterID})
	if err != nil {
		return nil, utils.ErrMarshal(err)
	}
	query.Set("clusterIds", string(clusterIDs))
	if withContents {
		for _, field := range []string{"spec", "labels", "annotations"} {
			query.Set(field, "true")
		}
	}
	return api.Fetch[models.MeshSyncResourcesAPIResponse]("api/system/meshsync/resources?" + query.Encode())
}

func fetchKubernetesContexts() ([]*models.K8sContext, error) {
	var contexts []*models.K8sContext
	// The default order follows the last update, so a context that is used while
	// the pages are read could move to a page that was already read.
	for page := 0; ; page++ {
		response, err := api.Fetch[models.MesheryK8sContextPage](fmt.Sprintf("api/system/kubernetes/contexts?page=%d&pagesize=%d&order=created_at+asc", page, driftContextPageSize))
		if err != nil {
			return nil, err
		}
		contexts = append(contexts, response.Contexts...)
		if len(response.Contexts) == 0 || len(contexts) >= response.TotalCount {
			return contexts, nil
		}
	}
}

func driftRows(report designDrift) [][]string {
	var rows [][]string
	for _, cluster := range report.Clusters {
		for _, comp := range cluster.Components {
			name := comp.Kind + "/" + comp.Name
			if comp.Namespace != "" {
				name += " (" + comp.Namespace + ")"
			}
			if len(comp.Fields) == 0 || comp.Reason != "" {
				rows = append(rows, []string{cluster.Name, name, string(comp.Status), comp.Reason, "", ""})
			}
			for _, field := range comp.Fields {
				rows = append(rows, []string{cluster.Name, name, string(comp.Status), field.Path, driftValue(field.Design), driftValue(field.Live)})
			}
		}
	}
	return rows
}

// driftValue renders a value for one table cell.
func driftValue(value any) string {
	if value == nil {
		return "(none)"
	}
	text, ok := value.(string)
	if ok {
		quoted := strconv.Quote(text)
		text = quoted[1 : len(quoted)-1]
	} else if raw, err := json.Marshal(value); err == nil {
		text = string(raw)
	}
	if runes := []rune(text); len(runes) > driftValueWidth {
		return string(runes[:driftValueWidth]) + "..."
	}
	return text
}

func init() {
	driftCmd.Flags().StringVarP(&designDriftFlags.OutputFormat, "output-format", "o", "table", "(optional) format to display in [table|json|yaml]")
}
