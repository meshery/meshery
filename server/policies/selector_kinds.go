package policies

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	meshkitutils "github.com/meshery/meshkit/utils"
	"github.com/meshery/schemas/models/v1beta2/relationship"
)

// This file holds the rule that every relationship selector names a component
// kind of the model it names. TestRelationshipSelectorKindsExistInTheirModel
// asserts it over the seeded models, and cmd/selectorkindguard applies it to
// what the scheduled model sync writes before the sync commits, so the test
// and the sync can never disagree about which selectors are invalid.

// knownUnmodelledSelectorKinds pins selectors, keyed `<model>/<kind>`, whose
// kind is not modelled by the model they name at all, as opposed to being a
// misspelling of a kind it does model. Whether to drop these selectors or add
// the missing components is a maintainer decision tracked in
// meshery/meshery#23093. They are pinned rather than ignored: each pinned kind
// must still be missing from its model, so modelling one forces its removal
// here. Keys use the registered model name, so they stay valid whether a
// selector spells that name exactly or matches it through matchName.
var knownUnmodelledSelectorKinds = map[string]bool{
	"aws-applicationautoscaling-controller/AdoptedResource": true,
	"aws-cloudfront-controller/AdoptedResource":             true,
	"aws-cloudtrail-controller/AdoptedResource":             true,
	"aws-cloudwatch-controller/AdoptedResource":             true,
	"aws-cloudwatchlogs-controller/AdoptedResource":         true,
	"aws-documentdb-controller/AdoptedResource":             true,
	"aws-dynamodb-controller/AdoptedResource":               true,
	"aws-ec2-controller/SpotFleetRequest":                   true,
	"aws-mq-controller/AdoptedResource":                     true,
	"aws-opensearchservice-controller/AdoptedResource":      true,
	"aws-prometheusservice-controller/AdoptedResource":      true,
	"aws-route53-controller/AdoptedResource":                true,
	"aws-route53resolver-controller/AdoptedResource":        true,
	"aws-s3-controller/AdoptedResource":                     true,
	"aws-secretsmanager-controller/AdoptedResource":         true,
	"aws-sfn-controller/AdoptedResource":                    true,
	"aws-sqs-controller/AdoptedResource":                    true,
	"aws-ssm-controller/AdoptedResource":                    true,
	"aws-vpc-cni/PolicyEndpoint":                            true,
	"azure-compute/KeyVault":                                true,
	"kubernetes/KubernetesConnection":                       true,
	"kubernetes/KubernetesCredential":                       true,
	"kubernetes/PodSecurityPolicy":                          true,
	"meshery-shapes/Section":                                true,
}

// seededModelDefDir is one model definition directory the server seeds, with
// the model name it registers under.
type seededModelDefDir struct {
	name string
	dir  string
}

// seededDefinitionDirs returns the definition directories inside each model's
// newest version directory, picking the newest version with the same meshkit
// ordering that server/models.GetModelDirectoryPaths uses for seeding. Seeding
// takes the most recently modified definition directory of that version; every
// one is returned here so the result does not depend on checkout timestamps,
// and they must all register the same model name, so that whichever one is
// seeded registers the model the rule checks against.
func seededDefinitionDirs(modelsDir string) ([]seededModelDefDir, error) {
	entries, err := os.ReadDir(modelsDir)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", modelsDir, err)
	}
	seeded := []seededModelDefDir{}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		versionDirs, err := meshkitutils.GetAllVersionDirsSortedDesc(filepath.Join(modelsDir, entry.Name()))
		if err != nil || len(versionDirs) == 0 {
			continue
		}
		defDirs, err := os.ReadDir(versionDirs[0])
		if err != nil {
			return nil, fmt.Errorf("reading %s: %w", versionDirs[0], err)
		}
		versionModel, sawVersionModel := "", false
		for _, defDir := range defDirs {
			if !defDir.IsDir() {
				continue
			}
			dir := filepath.Join(versionDirs[0], defDir.Name())
			raw, err := os.ReadFile(filepath.Join(dir, "model.json"))
			if err != nil {
				return nil, fmt.Errorf("reading model definition in %s: %w", dir, err)
			}
			var model struct {
				Name string `json:"name"`
			}
			if err := json.Unmarshal(raw, &model); err != nil {
				return nil, fmt.Errorf("parsing model definition in %s: %w", dir, err)
			}
			if sawVersionModel && model.Name != versionModel {
				return nil, fmt.Errorf("definition directories in %s register different models (%q and %q), but seeding loads only one of them", versionDirs[0], versionModel, model.Name)
			}
			versionModel, sawVersionModel = model.Name, true
			seeded = append(seeded, seededModelDefDir{name: model.Name, dir: dir})
		}
	}
	return seeded, nil
}

// allSelectorItems flattens a definition's allow and deny selector items, from
// and to. The engine matches both against components (feasibility.go).
func allSelectorItems(definition *relationship.RelationshipDefinition) []relationship.SelectorItem {
	if definition.Selectors == nil {
		return nil
	}
	items := []relationship.SelectorItem{}
	for _, selector := range *definition.Selectors {
		items = append(items, selector.Allow.From...)
		items = append(items, selector.Allow.To...)
		if selector.Deny != nil {
			items = append(items, selector.Deny.From...)
			items = append(items, selector.Deny.To...)
		}
	}
	return items
}

// SelectorKindIndex holds the component kinds of every model the server seeds
// from one models directory.
type SelectorKindIndex struct {
	seeded []seededModelDefDir
	kinds  map[string]map[string]bool
}

// NewSelectorKindIndex reads the component kinds of every seeded model under
// modelsDir.
func NewSelectorKindIndex(modelsDir string) (*SelectorKindIndex, error) {
	seeded, err := seededDefinitionDirs(modelsDir)
	if err != nil {
		return nil, err
	}
	kinds := map[string]map[string]bool{}
	for _, s := range seeded {
		if kinds[s.name] == nil {
			kinds[s.name] = map[string]bool{}
		}
		files, err := filepath.Glob(filepath.Join(s.dir, "components", "*.json"))
		if err != nil {
			return nil, fmt.Errorf("globbing components in %s: %w", s.dir, err)
		}
		for _, file := range files {
			raw, err := os.ReadFile(file)
			if err != nil {
				return nil, fmt.Errorf("reading %s: %w", file, err)
			}
			var definition struct {
				Component struct {
					Kind string `json:"kind"`
				} `json:"component"`
			}
			if err := json.Unmarshal(raw, &definition); err != nil {
				return nil, fmt.Errorf("parsing %s: %w", file, err)
			}
			if definition.Component.Kind != "" {
				kinds[s.name][definition.Component.Kind] = true
			}
		}
	}
	return &SelectorKindIndex{seeded: seeded, kinds: kinds}, nil
}

// resolveSelectorModels returns every seeded model whose name matchName
// accepts for a selector's model.name, as isRelationshipFeasible does.
func (x *SelectorKindIndex) resolveSelectorModels(name string) []string {
	resolved := []string{}
	for model := range x.kinds {
		if matchName(model, name) {
			resolved = append(resolved, model)
		}
	}
	sort.Strings(resolved)
	return resolved
}

// modelHasKind reports whether matchName accepts kind for some component kind
// of model.
func (x *SelectorKindIndex) modelHasKind(model, kind string) bool {
	for componentKind := range x.kinds[model] {
		if matchName(componentKind, kind) {
			return true
		}
	}
	return false
}

// UnknownSelectorKinds returns one `<model>/<kind>` key for each selector item
// of definition whose kind matches no component kind of the model it names.
// A selector matches a component only when matchName accepts both the
// component's model name and its kind (isRelationshipFeasible), so such a
// selector can never match. Selectors with a wildcard or empty kind or model,
// selectors naming a model that is not seeded (left to
// TestRelationshipSelectorsNameRegisteredModels), and pinned
// knownUnmodelledSelectorKinds are not reported.
func (x *SelectorKindIndex) UnknownSelectorKinds(definition *relationship.RelationshipDefinition) []string {
	unknown := []string{}
	for _, item := range allSelectorItems(definition) {
		kind := selectorItemKind(item)
		if kind == "" || kind == "*" || item.Model == nil {
			continue
		}
		name := item.Model.Name
		if name == "" || name == "*" {
			continue
		}
		models := x.resolveSelectorModels(name)
		if len(models) == 0 {
			continue
		}
		// matchName is an unanchored regex here, as at runtime, so this
		// proves the kind matches some component kind of the model (Api
		// would also match ApiMapping), not the intended one.
		matched := false
		for _, model := range models {
			if x.modelHasKind(model, kind) {
				matched = true
				break
			}
		}
		if matched {
			continue
		}
		// Pins are keyed by the model the selector names when it is
		// registered, otherwise by the first model it matches.
		keyModel := models[0]
		if _, exact := x.kinds[name]; exact {
			keyModel = name
		}
		key := keyModel + "/" + kind
		if knownUnmodelledSelectorKinds[key] {
			continue
		}
		unknown = append(unknown, key)
	}
	return unknown
}

// SeededViolations returns, keyed by file path, the UnknownSelectorKinds of
// every seeded relationship definition that has any.
func (x *SelectorKindIndex) SeededViolations() (map[string][]string, error) {
	violations := map[string][]string{}
	for _, s := range x.seeded {
		files, err := filepath.Glob(filepath.Join(s.dir, "relationships", "*.json"))
		if err != nil {
			return nil, fmt.Errorf("globbing relationships in %s: %w", s.dir, err)
		}
		for _, file := range files {
			raw, err := os.ReadFile(file)
			if err != nil {
				return nil, fmt.Errorf("reading %s: %w", file, err)
			}
			definition := &relationship.RelationshipDefinition{}
			if err := json.Unmarshal(raw, definition); err != nil {
				return nil, fmt.Errorf("parsing %s: %w", file, err)
			}
			if unknown := x.UnknownSelectorKinds(definition); len(unknown) > 0 {
				violations[file] = unknown
			}
		}
	}
	return violations, nil
}
