package policies

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/schemas/models/v1beta1/component"
	modelv1beta1 "github.com/meshery/schemas/models/v1beta1/model"
	"github.com/meshery/schemas/models/v1beta1/pattern"
	"github.com/meshery/schemas/models/v1beta2/relationship"
)

// knownUnmodelledSelectorKinds pins selectors, keyed `<model>/<kind>`, whose
// kind the named model does not model under that spelling: either a kind it
// does not model at all (whether to drop those selectors or add the missing
// components is tracked in meshery/meshery#23093), or a legacy spelling of one
// it does model (pending the Integrations-sheet fix in meshery/meshery#25107).
// They are pinned rather than ignored: each pinned kind must still match no
// component kind of its model, so modelling a pinned spelling forces its
// removal here. Keys use the registered model name, so they stay valid whether
// a selector spells that name exactly or matches it through matchName.
var knownUnmodelledSelectorKinds = map[string]bool{
	// Kinds the model sync writes under a spelling the model does not register
	// ("Taskdefination" for TaskDefinition, "NamespaceTopic" for
	// NamespacesTopic), pending the Integrations-sheet correction tracked in
	// meshery/meshery#25107. Unlike the entries below, the model does register
	// the kind under a different spelling.
	"aws-apigatewayv2-controller/ApiMapping":         true,
	"aws-ec2-controller/TransitGatewayVpcAttachment": true,
	"aws-ecs-controller/Taskdefination":              true,
	"azure-compute/virtualMachineScaleSet":           true,
	"azure-service-bus/NamespaceTopic":               true,
	"azure-service-bus/NamespaceTopicsSubscription":  true,
	"azure-storage/StorageAccountBlobService":        true,
	"azure-storage/StorageAccountFileService":        true,
	"azure-storage/StorageAccountQueueService":       true,
	"azure-storage/StorageAccountTableService":       true,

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

// seededComponentKinds returns, per seeded model name, the set of component
// kinds shipped in its seeded definition directories.
func seededComponentKinds(t *testing.T, seeded []seededModelDefDir) map[string]map[string]bool {
	t.Helper()
	kinds := map[string]map[string]bool{}
	for _, s := range seeded {
		if kinds[s.name] == nil {
			kinds[s.name] = map[string]bool{}
		}
		files, err := filepath.Glob(filepath.Join(s.dir, "components", "*.json"))
		if err != nil {
			t.Fatalf("globbing components in %s: %v", s.dir, err)
		}
		for _, file := range files {
			raw, err := os.ReadFile(file)
			if err != nil {
				t.Fatalf("reading %s: %v", file, err)
			}
			var definition struct {
				Component struct {
					Kind string `json:"kind"`
				} `json:"component"`
			}
			if err := json.Unmarshal(raw, &definition); err != nil {
				t.Fatalf("parsing %s: %v", file, err)
			}
			if definition.Component.Kind != "" {
				kinds[s.name][definition.Component.Kind] = true
			}
		}
	}
	return kinds
}

// resolveSelectorModels returns every seeded model whose name matchName
// accepts for a selector's model.name, as isRelationshipFeasible does.
func resolveSelectorModels(name string, kinds map[string]map[string]bool) []string {
	resolved := []string{}
	for model := range kinds {
		if matchName(model, name) {
			resolved = append(resolved, model)
		}
	}
	sort.Strings(resolved)
	return resolved
}

// A selector matches a component only when matchName accepts both the
// component's model name and its kind (isRelationshipFeasible). A selector
// whose kind is not a component of the model it names can therefore never
// match. Every selector kind in the seeded relationships must be a component
// kind of the model the selector names (meshery/meshery#23093). Selectors
// naming a model that does not exist are left to
// TestRelationshipSelectorsNameRegisteredModels.
func TestRelationshipSelectorKindsExistInTheirModel(t *testing.T) {
	root := repoRoot(t)
	seeded := seededModelDefDirs(t, root)
	kinds := seededComponentKinds(t, seeded)

	unknown := map[string]int{}
	for _, s := range seeded {
		files, err := filepath.Glob(filepath.Join(s.dir, "relationships", "*.json"))
		if err != nil {
			t.Fatalf("globbing relationships in %s: %v", s.dir, err)
		}
		for _, file := range files {
			definition, err := loadRelationshipDefinition(file)
			if err != nil {
				t.Fatal(err)
			}
			for _, item := range allSelectorItems(definition) {
				kind := selectorItemKind(item)
				if kind == "" || kind == "*" || item.Model == nil {
					continue
				}
				name := item.Model.Name
				if name == "" || name == "*" {
					continue
				}
				models := resolveSelectorModels(name, kinds)
				if len(models) == 0 {
					continue
				}
				// matchName is an unanchored regex here, as at runtime, so this
				// proves the kind matches some component kind of the model
				// (Api would also match ApiMapping), not the intended one.
				matched := false
				for _, model := range models {
					for componentKind := range kinds[model] {
						if matchName(componentKind, kind) {
							matched = true
							break
						}
					}
					if matched {
						break
					}
				}
				if matched {
					continue
				}
				// Pins are keyed by the model the selector names when it is
				// registered, otherwise by the first model it matches.
				keyModel := models[0]
				if _, exact := kinds[name]; exact {
					keyModel = name
				}
				key := keyModel + "/" + kind
				if knownUnmodelledSelectorKinds[key] {
					continue
				}
				unknown[key]++
			}
		}
	}

	if len(unknown) > 0 {
		total, summary := summarizeCounts(unknown)
		t.Errorf("%d selectors use a kind their model does not have: %s", total, summary)
	}
	for key := range knownUnmodelledSelectorKinds {
		model, kind, _ := strings.Cut(key, "/")
		for componentKind := range kinds[model] {
			if matchName(componentKind, kind) {
				t.Errorf("%s is pinned in knownUnmodelledSelectorKinds but %s now models %s; remove the pin", key, model, kind)
				break
			}
		}
	}
}

func TestAPIGatewaySelectorsUseExactAPIKindAndRouteInventoryDirection(t *testing.T) {
	root := repoRoot(t)
	versions := []string{"v1.9.0", "v1.10.0"}
	editedFiles := []string{
		"edge-binding-reference-uryus.json",
		"edge-non-binding-reference-zvnap.json",
		"hierarchical-parent-inventory-figxk.json",
		"hierarchical-parent-inventory-khlfj.json",
	}

	for _, version := range versions {
		for _, fileName := range editedFiles {
			path := filepath.Join(
				root,
				"models",
				"aws-apigatewayv2-controller",
				version,
				"v1.0.0",
				"relationships",
				fileName,
			)
			definition, err := loadRelationshipDefinition(path)
			if err != nil {
				t.Fatalf("%s/%s: %v", version, fileName, err)
			}

			checkedAPI := 0
			for _, item := range allSelectorItems(definition) {
				kind := selectorItemKind(item)
				if strings.EqualFold(kind, "api") || kind == "^API$" {
					checkedAPI++
					if kind != "^API$" {
						t.Errorf("%s/%s: API selector kind = %q, want %q", version, fileName, kind, "^API$")
					}
					if !matchName("API", kind) {
						t.Errorf("%s/%s: selector %q should match API", version, fileName, kind)
					}
					if matchName("APIMapping", kind) {
						t.Errorf("%s/%s: selector %q must not match APIMapping", version, fileName, kind)
					}
				}
				if item.Match != nil {
					for _, ms := range []*[]relationship.MatchSelectorItem{item.Match.From, item.Match.To} {
						if ms == nil {
							continue
						}
						for _, mItem := range *ms {
							if strings.EqualFold(mItem.Kind, "api") || mItem.Kind == "^API$" {
								checkedAPI++
								if mItem.Kind != "^API$" {
									t.Errorf("%s/%s: match selector kind = %q, want %q", version, fileName, mItem.Kind, "^API$")
								}
							}
						}
					}
				}
			}
			if checkedAPI == 0 {
				t.Errorf("%s/%s: expected at least one API selector to verify", version, fileName)
			}
		}

		figxkPath := filepath.Join(
			root,
			"models",
			"aws-apigatewayv2-controller",
			version,
			"v1.0.0",
			"relationships",
			"hierarchical-parent-inventory-figxk.json",
		)
		definition, err := loadRelationshipDefinition(figxkPath)
		if err != nil {
			t.Fatal(err)
		}
		if definition.Selectors == nil || len(*definition.Selectors) != 1 {
			t.Fatalf("%s: expected one selector set, got %v", version, definition.Selectors)
		}

		selector := (*definition.Selectors)[0]
		if len(selector.Allow.From) != 1 || len(selector.Allow.To) != 1 {
			t.Fatalf("%s: expected one from and one to selector", version)
		}

		route := selector.Allow.From[0]
		api := selector.Allow.To[0]

		if got := selectorItemKind(route); got != "Route" {
			t.Fatalf("%s: from selector kind = %q, want Route", version, got)
		}
		if got := selectorItemKind(api); got != "^API$" {
			t.Fatalf("%s: to selector kind = %q, want %q", version, got, "^API$")
		}

		if route.RelationshipDefinitionSelectorsPatch == nil || route.RelationshipDefinitionSelectorsPatch.MutatedRef == nil {
			t.Fatalf("%s: Route selector must have a mutatedRef", version)
		}
		if api.RelationshipDefinitionSelectorsPatch == nil || api.RelationshipDefinitionSelectorsPatch.MutatorRef == nil {
			t.Fatalf("%s: API selector must have a mutatorRef", version)
		}

		wantAPIID := [][]string{{"configuration", "spec", "apiID"}}
		wantDisplayName := [][]string{{"displayName"}}
		if !reflect.DeepEqual(*route.RelationshipDefinitionSelectorsPatch.MutatedRef, wantAPIID) {
			t.Errorf("%s: Route mutatedRef = %v, want %v", version, *route.RelationshipDefinitionSelectorsPatch.MutatedRef, wantAPIID)
		}
		if !reflect.DeepEqual(*api.RelationshipDefinitionSelectorsPatch.MutatorRef, wantDisplayName) {
			t.Errorf("%s: API mutatorRef = %v, want %v", version, *api.RelationshipDefinitionSelectorsPatch.MutatorRef, wantDisplayName)
		}

		log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
		if err != nil {
			t.Fatalf("create logger: %v", err)
		}
		engine := NewGoEngine(log)

		// An API-only design must not synthesize a Route.
		apiOnlyComp := &component.ComponentDefinition{
			ID:             uuid.Must(uuid.NewV4()),
			DisplayName:    "orders",
			Component:      component.Component{Kind: "API"},
			ModelReference: modelv1beta1.ModelReference{Name: "aws-apigatewayv2-controller"},
		}
		apiOnlyResp, err := engine.EvaluateDesign(
			context.Background(),
			pattern.PatternFile{Components: []*component.ComponentDefinition{apiOnlyComp}},
			[]*relationship.RelationshipDefinition{definition},
		)
		if err != nil {
			t.Fatalf("%s: EvaluateDesign(API-only) failed: %v", version, err)
		}
		if len(apiOnlyResp.Design.Components) != 1 {
			t.Errorf("%s: API-only design created unexpected components: got %d, want 1", version, len(apiOnlyResp.Design.Components))
		}

		// A Route referencing an API by spec.apiID must synthesize a concrete API parent (not Route or "^API$").
		routeOnlyComp := &component.ComponentDefinition{
			ID:             uuid.Must(uuid.NewV4()),
			DisplayName:    "get-orders",
			Component:      component.Component{Kind: "Route"},
			ModelReference: modelv1beta1.ModelReference{Name: "aws-apigatewayv2-controller"},
			Configuration: map[string]interface{}{
				"spec": map[string]interface{}{
					"apiID": "orders",
				},
			},
		}
		routeOnlyResp, err := engine.EvaluateDesign(
			context.Background(),
			pattern.PatternFile{Components: []*component.ComponentDefinition{routeOnlyComp}},
			[]*relationship.RelationshipDefinition{definition},
		)
		if err != nil {
			t.Fatalf("%s: EvaluateDesign(Route-only) failed: %v", version, err)
		}
		if len(routeOnlyResp.Design.Components) != 2 {
			t.Fatalf("%s: Route-only design component count = %d, want 2", version, len(routeOnlyResp.Design.Components))
		}
		var addedAPI *component.ComponentDefinition
		for _, c := range routeOnlyResp.Design.Components {
			if c.ID != routeOnlyComp.ID {
				addedAPI = c
				break
			}
		}
		if addedAPI == nil || addedAPI.Component.Kind != "API" || string(addedAPI.DisplayName) != "orders" {
			t.Errorf("%s: synthesized parent = %#v, want Kind=%q DisplayName=%q", version, addedAPI, "API", "orders")
		}
	}
}
