package policies

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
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
	// ("Taskdefination" for TaskDefinition, "Api" for API, "NamespaceTopic" for
	// NamespacesTopic), pending the Integrations-sheet correction tracked in
	// meshery/meshery#25107. Unlike the entries below, the model does register
	// the kind under a different spelling.
	"aws-apigatewayv2-controller/Api":                true,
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
	"azure-network/PublicIP":                                true, // Legacy substring-only spelling (model has PublicIPAddress, PublicIPPrefix).
	"kubernetes/APIResource":                                true, // Legacy substring-only spelling (model has APIResourceList).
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

// A selector matches a component only when matchKind accepts the kind and matchName accepts the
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
				// matchKind uses anchored regex matching here, as at runtime, so this
				// proves the kind matches a component kind of the model.
				matched := false
				for _, model := range models {
					for componentKind := range kinds[model] {
						if matchKind(componentKind, kind) {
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
			if matchKind(componentKind, kind) {
				t.Errorf("%s is pinned in knownUnmodelledSelectorKinds but %s now models %s; remove the pin", key, model, kind)
				break
			}
		}
	}
}
