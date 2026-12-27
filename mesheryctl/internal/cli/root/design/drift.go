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
			utils.PrintToTable([]string{"CLUSTER", "COMPONENT", "STATUS", "FIELD", "DESIGN", "LIVE"}, driftRows(report), nil)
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
		})
		if err != nil {
			return report, err
		}
		if len(deployed.Resources) == 0 {
			continue
		}

		cluster := clusterDrift{ID: clusterID, Name: context.Name, Components: []componentDrift{}}
		for _, comp := range saved.Components {
			result, err := checkComponent(clusterID, comp, deployed.Resources)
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

func checkComponent(clusterID string, comp *component.ComponentDefinition, deployed []model.KubernetesResource) (componentDrift, error) {
	metadata, _ := comp.Configuration["metadata"].(map[string]any)
	namespace, _ := metadata["namespace"].(string)
	if namespace == "" {
		namespace = "default"
	}
	result := componentDrift{ID: comp.ID.String(), Kind: comp.Component.Kind, Name: comp.DisplayName, Namespace: namespace}

	live, err := findLiveResource(clusterID, comp, namespace, deployed)
	if err != nil {
		return result, err
	}
	if live != nil {
		result.Namespace = live.KubernetesResourceMeta.Namespace
		result.Status, result.Reason, result.Fields, err = compareComponent(comp, live)
		if err != nil {
			return result, utils.ErrMarshal(err)
		}
		return result, nil
	}

	// MeshSync watches a configurable set of kinds. Without any resource of
	// this kind, a deleted one cannot be told apart from one it never saw.
	sameKind, err := fetchLiveResources(clusterID, url.Values{"kind": {comp.Component.Kind}, "pageSize": {"all"}})
	if err != nil {
		return result, err
	}
	result.Status = driftMissing
	if !slices.ContainsFunc(sameKind.Resources, func(r model.KubernetesResource) bool {
		return apiGroup(r.APIVersion) == apiGroup(comp.Component.Version)
	}) {
		result.Status = driftUnknown
		result.Reason = fmt.Sprintf("MeshSync has no %s %s in this cluster: it was deleted, or MeshSync does not watch this kind", comp.Component.Version, comp.Component.Kind)
	}
	return result, nil
}

// findLiveResource looks the component up by kind, name and namespace, first
// among the resources labeled with the design and then among all others, for
// one whose Meshery labels were removed.
func findLiveResource(clusterID string, comp *component.ComponentDefinition, namespace string, deployed []model.KubernetesResource) (*model.KubernetesResource, error) {
	if live := matchResource(comp, namespace, deployed); live != nil {
		return live, nil
	}
	candidates, err := fetchLiveResources(clusterID, url.Values{
		"kind": {comp.Component.Kind}, "search": {comp.DisplayName}, "pageSize": {"all"},
	})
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

func fetchLiveResources(clusterID string, query url.Values) (*models.MeshSyncResourcesAPIResponse, error) {
	clusterIDs, err := json.Marshal([]string{clusterID})
	if err != nil {
		return nil, utils.ErrMarshal(err)
	}
	query.Set("clusterIds", string(clusterIDs))
	for _, field := range []string{"spec", "labels", "annotations"} {
		query.Set(field, "true")
	}
	return api.Fetch[models.MeshSyncResourcesAPIResponse]("api/system/meshsync/resources?" + query.Encode())
}

func fetchKubernetesContexts() ([]*models.K8sContext, error) {
	var contexts []*models.K8sContext
	for page := 0; ; page++ {
		response, err := api.Fetch[models.MesheryK8sContextPage](fmt.Sprintf("api/system/kubernetes/contexts?page=%d&pagesize=%d", page, driftContextPageSize))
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
