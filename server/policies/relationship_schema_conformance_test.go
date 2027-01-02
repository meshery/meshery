package policies

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/Masterminds/semver/v3"
	"github.com/gofrs/uuid"
	"github.com/meshery/schemas/models/v1beta1/component"
	modelv1beta1 "github.com/meshery/schemas/models/v1beta1/model"
	"github.com/meshery/schemas/models/v1beta2/relationship"
)

// A relationship definition's mutatorRef/mutatedRef paths address a component's
// `configuration` document. When a path names a field the component's own JSON
// schema does not define, the evaluation engine happily writes it and the value
// never reaches the rendered resource - meshery/meshery#21482, where the Ingress
// -> Service edge patched the pre-1.22 extensions/v1beta1 `backend.serviceName`
// shape into a networking.k8s.io/v1 component.
//
// These tests resolve every `configuration`-rooted mutation path declared by the
// in-scope models against the component schema shipped in the same model version
// directory, so that class of defect fails here instead of in a user's design.

// relationshipConformanceModels are the models whose relationship definitions are
// held to schema conformance. Every version directory of each is checked.
var relationshipConformanceModels = []string{"kubernetes", "cert-manager", "infisical-operator", "aws-prometheusservice-controller", "aws-elasticache-controller"}

// knownUnresolvedMutationPaths are definitions that already carry the
// meshery/meshery#21482 defect and predate this guard, keyed
// `<model>/<file>|<kind>|<path>` because the model generator fans every row out
// to all of a model's version directories. They are pinned rather than ignored:
// each entry must still fail to resolve, so fixing one forces its removal here.
// Repair of every entry below is tracked in meshery/meshery#21490.
var knownUnresolvedMutationPaths = map[string]bool{
	"kubernetes/edge-non-binding-reference-aatvf.json|ServiceAccount|configuration.spec.signerName":                                  true,
	"kubernetes/edge-non-binding-reference-amdty.json|WatchEvent|configuration.object.kind":                                          true,
	"kubernetes/edge-non-binding-reference-cyynq.json|StorageVersion|configuration.spec.resource.group":                              true,
	"kubernetes/edge-non-binding-reference-djklo.json|Node|configuration.spec.nodeName":                                              true,
	"kubernetes/edge-non-binding-reference-gbkch.json|ClusterRoleBinding|configuration.spec.roleRef.name":                            true,
	"kubernetes/edge-non-binding-reference-keceb.json|RoleBinding|configuration.spec.roleRef.name":                                   true,
	"kubernetes/edge-non-binding-reference-lnrwq.json|Node|configuration.spec.nodeSelector":                                          true,
	"kubernetes/edge-non-binding-reference-mszif.json|PriorityLevelConfiguration|configuration.spec.priorityLevelConfiguration.name": true,
	"kubernetes/edge-non-binding-reference-tvdia.json|ServiceAccount|configuration.spec.audiences":                                   true,
	"kubernetes/edge-non-binding-reference-tvyop.json|Job|configuration.spec.jobTemplate":                                            true,
	"kubernetes/edge-non-binding-reference-ulrah.json|ResourceClaim|configuration.spec.deviceClassName":                              true,
	"kubernetes/edge-non-binding-reference-wasdd.json|StorageClass|configuration.spec.storageClassName":                              true,
}

// modelVersionDirs returns every `models/<model>/<version>/v1.0.0` directory,
// newest version first. Versions that do not parse as semver sort last.
func modelVersionDirs(root, modelName string) ([]string, error) {
	matches, err := filepath.Glob(filepath.Join(root, "models", modelName, "*", "v1.0.0"))
	if err != nil {
		return nil, fmt.Errorf("globbing version directories of %s: %w", modelName, err)
	}
	versionOf := func(dir string) string {
		return filepath.Base(filepath.Dir(dir))
	}
	sort.Slice(matches, func(i, j int) bool {
		left, leftErr := semver.NewVersion(versionOf(matches[i]))
		right, rightErr := semver.NewVersion(versionOf(matches[j]))
		switch {
		case leftErr != nil && rightErr != nil:
			return versionOf(matches[i]) > versionOf(matches[j])
		case leftErr != nil:
			return false
		case rightErr != nil:
			return true
		default:
			return left.GreaterThan(right)
		}
	})
	return matches, nil
}

// componentSchemaLoader resolves a (model version directory, kind) pair to the
// parsed JSON schema shipped for that component, caching each read. A selector
// item is resolved against its own model version directory when it references
// the model the relationship belongs to, and against the newest version
// directory of the referenced model otherwise.
//
// Decoded Kubernetes OpenAPI is large, so the schema cache holds only the
// directory currently being scanned; the caller evicts it between directories.
type componentSchemaLoader struct {
	root       string
	cache      map[string]map[string]any
	newestDirs map[string]string
}

func newComponentSchemaLoader(root string) *componentSchemaLoader {
	return &componentSchemaLoader{
		root:       root,
		cache:      map[string]map[string]any{},
		newestDirs: map[string]string{},
	}
}

// evictSchemas drops every decoded schema, keeping the small version-directory
// index. Called between scanned model version directories to bound peak heap.
func (l *componentSchemaLoader) evictSchemas() {
	l.cache = map[string]map[string]any{}
}

// newestVersionDir returns the newest version directory of a model, or "" when
// the model ships none.
func (l *componentSchemaLoader) newestVersionDir(modelName string) (string, error) {
	if cached, hit := l.newestDirs[modelName]; hit {
		return cached, nil
	}
	dirs, err := modelVersionDirs(l.root, modelName)
	if err != nil {
		return "", err
	}
	newest := ""
	if len(dirs) > 0 {
		newest = dirs[0]
	}
	l.newestDirs[modelName] = newest
	return newest, nil
}

// schema returns the component's parsed schema. ok is false when the model ships
// no version directory, the component ships no JSON file, or its schema is empty
// - all cases where conformance cannot be decided rather than cases that fail.
func (l *componentSchemaLoader) schema(modelDir, kind string) (schema map[string]any, ok bool, err error) {
	key := modelDir + "|" + kind
	if cached, hit := l.cache[key]; hit {
		return cached, cached != nil, nil
	}

	path := filepath.Join(modelDir, "components", kind+".json")
	raw, readErr := os.ReadFile(path)
	if readErr != nil {
		if os.IsNotExist(readErr) {
			l.cache[key] = nil
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("reading %s: %w", path, readErr)
	}

	var definition component.ComponentDefinition
	if err := json.Unmarshal(raw, &definition); err != nil {
		return nil, false, fmt.Errorf("parsing %s: %w", path, err)
	}
	if strings.TrimSpace(definition.Component.Schema) == "" {
		l.cache[key] = nil
		return nil, false, nil
	}

	parsed := map[string]any{}
	if err := json.Unmarshal([]byte(definition.Component.Schema), &parsed); err != nil {
		return nil, false, fmt.Errorf("parsing embedded schema of %s: %w", path, err)
	}
	l.cache[key] = parsed
	return parsed, true, nil
}

var arrayIndexSegment = regexp.MustCompile(`^\d+$`)

// schemaAlternatives flattens allOf/oneOf/anyOf wrappers into the set of nodes a
// segment may be looked up in.
func schemaAlternatives(node map[string]any) []map[string]any {
	alternatives := []map[string]any{node}
	for _, combiner := range []string{"allOf", "oneOf", "anyOf"} {
		entries, isList := node[combiner].([]any)
		if !isList {
			continue
		}
		for _, entry := range entries {
			sub, isObject := entry.(map[string]any)
			if !isObject {
				continue
			}
			alternatives = append(alternatives, schemaAlternatives(sub)...)
		}
	}
	return alternatives
}

// openSchema stands in for a schema that permits any value (`additionalProperties:
// true`). Every segment below it resolves, because the schema constrains nothing.
var openSchema = map[string]any{"additionalProperties": true}

// isOpenSchema reports whether a node permits any value at all.
func isOpenSchema(node map[string]any) bool {
	permissive, isBool := node["additionalProperties"].(bool)
	return isBool && permissive
}

// descendSchema resolves one mutation path segment. A numeric segment or the
// wildcard `_` descends into an array's item schema first, then falls back to a
// property name, because a numeric segment is also a legal map key. Any segment
// falls back to additionalProperties for maps.
func descendSchema(node map[string]any, segment string) (map[string]any, bool) {
	descendsIntoItem := segment == "_" || arrayIndexSegment.MatchString(segment)
	for _, alternative := range schemaAlternatives(node) {
		if isOpenSchema(alternative) {
			return openSchema, true
		}
		if descendsIntoItem {
			if items, isObject := alternative["items"].(map[string]any); isObject {
				return items, true
			}
		}
		if properties, isObject := alternative["properties"].(map[string]any); isObject {
			if next, isObject := properties[segment].(map[string]any); isObject {
				return next, true
			}
		}
		if additional, isObject := alternative["additionalProperties"].(map[string]any); isObject {
			return additional, true
		}
	}
	return nil, false
}

func resolveSchemaPath(schema map[string]any, segments []string) bool {
	node := schema
	for _, segment := range segments {
		next, resolved := descendSchema(node, segment)
		if !resolved {
			return false
		}
		node = next
	}
	return true
}

// schemaCheckedSegments reports the segments of a mutation path that the
// component schema is expected to define, and whether the path is checkable at
// all. Paths outside `configuration` (displayName, component.kind) address the
// component envelope, and the whole `configuration.metadata` subtree is
// Kubernetes ObjectMeta, which Meshery strips from the shipped schema.
func schemaCheckedSegments(path []string) ([]string, bool) {
	if len(path) < 2 || path[0] != "configuration" {
		return nil, false
	}
	segments := path[1:]
	if segments[0] == "metadata" {
		return nil, false
	}
	return segments, true
}

// loadRelationshipDefinition decodes one relationship definition file.
func loadRelationshipDefinition(path string) (*relationship.RelationshipDefinition, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	definition := &relationship.RelationshipDefinition{}
	if err := json.Unmarshal(raw, definition); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	return definition, nil
}

// selectorItems flattens a definition's allow.from and allow.to selector items.
func selectorItems(definition *relationship.RelationshipDefinition) []relationship.SelectorItem {
	if definition.Selectors == nil {
		return nil
	}
	items := []relationship.SelectorItem{}
	for _, selector := range *definition.Selectors {
		items = append(items, selector.Allow.From...)
		items = append(items, selector.Allow.To...)
	}
	return items
}

// mutatorPaths returns the selector item's mutatorRef paths - the values the
// engine reads from.
func mutatorPaths(item relationship.SelectorItem) [][]string {
	patch := item.RelationshipDefinitionSelectorsPatch
	if patch == nil || patch.MutatorRef == nil {
		return nil
	}
	return *patch.MutatorRef
}

// mutatedPaths returns the selector item's mutatedRef paths - the fields the
// engine writes to.
func mutatedPaths(item relationship.SelectorItem) [][]string {
	patch := item.RelationshipDefinitionSelectorsPatch
	if patch == nil || patch.MutatedRef == nil {
		return nil
	}
	return *patch.MutatedRef
}

// mutationPaths returns every mutatorRef and mutatedRef path of a selector item.
func mutationPaths(item relationship.SelectorItem) [][]string {
	paths := [][]string{}
	paths = append(paths, mutatorPaths(item)...)
	paths = append(paths, mutatedPaths(item)...)
	return paths
}

func TestRelationshipMutationPathsResolveAgainstComponentSchemas(t *testing.T) {
	root := repoRoot(t)
	loader := newComponentSchemaLoader(root)

	unresolved := map[string]bool{}
	checked := 0
	scanned := 0

	for _, modelName := range relationshipConformanceModels {
		versionDirs, err := modelVersionDirs(root, modelName)
		if err != nil {
			t.Fatal(err)
		}
		if len(versionDirs) == 0 {
			t.Fatalf("model %q ships no version directories - the scope list is stale", modelName)
		}

		for _, modelDir := range versionDirs {
			loader.evictSchemas()

			files, err := filepath.Glob(filepath.Join(modelDir, "relationships", "*.json"))
			if err != nil {
				t.Fatalf("globbing relationships in %s: %v", modelDir, err)
			}
			scanned += len(files)

			for _, file := range files {
				definition, err := loadRelationshipDefinition(file)
				if err != nil {
					t.Fatal(err)
				}

				for _, item := range selectorItems(definition) {
					if item.Kind == nil || *item.Kind == "" || *item.Kind == "*" || item.Model == nil {
						continue
					}
					// A wildcard model has no single version directory to
					// resolve against, so the selector is not checkable.
					if item.Model.Name == "" || item.Model.Name == "*" {
						continue
					}
					kind := *item.Kind

					targetDir := modelDir
					if item.Model.Name != modelName {
						targetDir, err = loader.newestVersionDir(item.Model.Name)
						if err != nil {
							t.Fatal(err)
						}
						if targetDir == "" {
							continue
						}
					}

					for _, path := range mutationPaths(item) {
						segments, checkable := schemaCheckedSegments(path)
						if !checkable {
							continue
						}
						schema, ok, err := loader.schema(targetDir, kind)
						if err != nil {
							t.Fatalf("%s: %v", file, err)
						}
						if !ok {
							continue
						}
						checked++
						if resolveSchemaPath(schema, segments) {
							continue
						}
						key := fmt.Sprintf("%s/%s|%s|%s", modelName, filepath.Base(file), kind, strings.Join(path, "."))
						unresolved[key] = true
						if !knownUnresolvedMutationPaths[key] {
							relFile, relErr := filepath.Rel(root, file)
							if relErr != nil {
								relFile = file
							}
							t.Errorf("%s: %s mutates %q, which the %s component schema shipped in %s does not define",
								filepath.ToSlash(relFile), kind, strings.Join(path, "."), kind, filepath.Base(filepath.Dir(targetDir)))
						}
					}
				}
			}
		}
	}

	if scanned == 0 {
		t.Fatal("no relationship definitions were scanned - the scope list is stale")
	}
	if checked == 0 {
		t.Fatal("no configuration-rooted mutation paths were checked - the scope list is stale")
	}

	stale := make([]string, 0, len(knownUnresolvedMutationPaths))
	for key := range knownUnresolvedMutationPaths {
		if !unresolved[key] {
			stale = append(stale, key)
		}
	}
	sort.Strings(stale)
	for _, key := range stale {
		t.Errorf("knownUnresolvedMutationPaths entry no longer fails and must be deleted: %s", key)
	}
}

// TestIngressToServiceEdgeUsesNetworkingV1BackendShape pins meshery/meshery#21482
// in the artifact the fix changed: the Ingress -> Service edge must mutate the
// networking.k8s.io/v1 backend shape, in every kubernetes version directory the
// definition is fanned out to. Both roles are pinned separately and in order,
// because patchMutatorsAction pairs mutatorRefs[i] with mutatedRefs[i] and
// resolveMutatorMutatedRefs decides edge direction from which side declares
// which ref - reordering one side, or swapping the two roles, silently inverts
// what the engine writes where.
func TestIngressToServiceEdgeUsesNetworkingV1BackendShape(t *testing.T) {
	root := repoRoot(t)

	wantMutated := [][]string{
		{"configuration", "spec", "rules", "0", "http", "paths", "0", "backend", "service", "name"},
		{"configuration", "spec", "rules", "0", "http", "paths", "0", "backend", "service", "port", "number"},
	}
	wantMutator := [][]string{
		{"displayName"},
		{"configuration", "spec", "ports", "0", "port"},
	}

	versionDirs, err := modelVersionDirs(root, "kubernetes")
	if err != nil {
		t.Fatal(err)
	}
	if len(versionDirs) == 0 {
		t.Fatal("kubernetes ships no version directories")
	}

	covered := 0
	for _, modelDir := range versionDirs {
		file := filepath.Join(modelDir, "relationships", "edge-non-binding-network-jccsr.json")
		if _, err := os.Stat(file); os.IsNotExist(err) {
			continue
		}
		covered++

		definition, err := loadRelationshipDefinition(file)
		if err != nil {
			t.Fatal(err)
		}

		ingressMutated := [][]string{}
		ingressMutator := [][]string{}
		serviceMutator := [][]string{}
		serviceMutated := [][]string{}
		for _, item := range selectorItems(definition) {
			switch {
			case item.Kind == nil:
			case *item.Kind == "Ingress":
				ingressMutated = append(ingressMutated, mutatedPaths(item)...)
				ingressMutator = append(ingressMutator, mutatorPaths(item)...)
			case *item.Kind == "Service":
				serviceMutator = append(serviceMutator, mutatorPaths(item)...)
				serviceMutated = append(serviceMutated, mutatedPaths(item)...)
			}
		}

		version := filepath.Base(filepath.Dir(modelDir))
		assertPathsInOrder(t, version, "Ingress mutatedRef", ingressMutated, wantMutated)
		assertPathsInOrder(t, version, "Service mutatorRef", serviceMutator, wantMutator)
		assertPathsInOrder(t, version, "Ingress mutatorRef", ingressMutator, nil)
		assertPathsInOrder(t, version, "Service mutatedRef", serviceMutated, nil)
	}

	if covered == 0 {
		t.Fatal("edge-non-binding-network-jccsr.json is absent from every kubernetes version directory")
	}
}

// azureBatchVersions are the model version directories of azure-batch that ship
// the edge. Upstream normalised the Azure seeded directories to the release they
// were generated from, so v2.13.0 no longer exists as a model version.
var azureBatchVersions = []string{"v2.14.0"}

// TestAzureBatchStorageReferenceTargetsKubernetesName pins the BatchAccount ->
// StorageAccount edge (meshery/meshery#21403). BatchAccount's
// autoStorage.storageAccountReference.name is the Kubernetes name of the
// resource, so the StorageAccount side (mutatorRef, the value read) must be
// configuration.metadata.name. The StorageAccount schema defines no spec.name
// (only spec.azureName, the Azure resource name, a different identifier).
//
// The edge is found by selector: exactly one allow selector per azure-batch
// version directory whose from is azure-batch/BatchAccount and whose to is
// azure-storage/StorageAccount, in an edge / non-binding / reference
// definition. Its roles are pinned in order because patchMutatorsAction pairs
// mutatorRefs[i] with mutatedRefs[i].
func TestAzureBatchStorageReferenceTargetsKubernetesName(t *testing.T) {
	root := repoRoot(t)

	wantTarget := []string{"configuration", "spec", "autoStorage", "storageAccountReference", "name"}
	wantSource := []string{"configuration", "metadata", "name"}

	isItem := func(item relationship.SelectorItem, model, kind string) bool {
		return item.Kind != nil && *item.Kind == kind && item.Model != nil && item.Model.Name == model
	}

	for _, version := range azureBatchVersions {
		modelDir := filepath.Join(root, "models", "azure-batch", version, "v1.0.0")
		files, err := filepath.Glob(filepath.Join(modelDir, "relationships", "*.json"))
		if err != nil {
			t.Fatalf("globbing relationships in %s: %v", modelDir, err)
		}

		matches := 0
		for _, file := range files {
			definition, err := loadRelationshipDefinition(file)
			if err != nil {
				t.Fatal(err)
			}
			if definition.Selectors == nil {
				continue
			}

			for _, selector := range *definition.Selectors {
				if len(selector.Allow.From) != 1 || len(selector.Allow.To) != 1 {
					continue
				}
				from, to := selector.Allow.From[0], selector.Allow.To[0]
				if !isItem(from, "azure-batch", "BatchAccount") || !isItem(to, "azure-storage", "StorageAccount") {
					continue
				}
				matches++
				label := fmt.Sprintf("%s (%s)", version, filepath.Base(file))

				if definition.Model.Model.Version != version {
					t.Errorf("%s: declared model version %q does not match its directory %q", label, definition.Model.Model.Version, version)
				}
				if definition.Kind != relationship.Edge || string(definition.RelationshipType) != "non-binding" || string(definition.SubType) != "reference" {
					t.Errorf("%s: relationship is %v/%v/%v, want edge/non-binding/reference", label, definition.Kind, definition.RelationshipType, definition.SubType)
				}

				sources := mutatorPaths(to)
				names := 0
				for i, target := range mutatedPaths(from) {
					if slices.Equal(target, wantTarget) {
						names++
						if i >= len(sources) || !slices.Equal(sources[i], wantSource) {
							t.Errorf("%s: expected StorageAccount %v at index %d, got sources %v", label, wantSource, i, sources)
						}
					}
				}
				if names != 1 {
					t.Errorf("%s: found %d BatchAccount reference name targets, want exactly 1", label, names)
				}
				assertPathsInOrder(t, label, "BatchAccount mutatorRef", mutatorPaths(from), nil)
				assertPathsInOrder(t, label, "StorageAccount mutatedRef", mutatedPaths(to), nil)
			}
		}

		if matches != 1 {
			t.Errorf("%s: found %d azure-batch BatchAccount -> azure-storage StorageAccount selectors, want exactly 1", version, matches)
		}
	}
}

// TestAzureBatchStorageReferenceSchemaConformance decides the BatchAccount ->
// StorageAccount edge against the component schemas the model ships
// (meshery/meshery#21403). The shared conformance test above holds only the
// kubernetes-family models to their schemas, so the Azure edge is decided here,
// against the schemas that share its own model version directory.
//
// Two things are pinned. First the premise: the StorageAccount schema defines
// spec.azureName (the Azure resource name) and no spec.name, so metadata.name is
// the only identifier the edge can read as the Kubernetes name. Second the
// consequence: every configuration-rooted mutation path the edge declares
// resolves in the schema of the component it names.
func TestAzureBatchStorageReferenceSchemaConformance(t *testing.T) {
	root := repoRoot(t)
	loader := newComponentSchemaLoader(root)

	batchDir, err := loader.newestVersionDir("azure-batch")
	if err != nil {
		t.Fatal(err)
	}
	if batchDir == "" {
		t.Fatal("azure-batch ships no version directories")
	}
	storageDir, err := loader.newestVersionDir("azure-storage")
	if err != nil {
		t.Fatal(err)
	}
	if storageDir == "" {
		t.Fatal("azure-storage ships no version directories")
	}

	batchSchema, ok, err := loader.schema(batchDir, "BatchAccount")
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatalf("azure-batch ships no BatchAccount component schema in %s", batchDir)
	}
	storageSchema, ok, err := loader.schema(storageDir, "StorageAccount")
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatalf("azure-storage ships no StorageAccount component schema in %s", storageDir)
	}

	storageVersion := filepath.Base(filepath.Dir(storageDir))
	if !resolveSchemaPath(storageSchema, []string{"spec", "azureName"}) {
		t.Errorf("StorageAccount schema in %s no longer defines spec.azureName", storageVersion)
	}
	if resolveSchemaPath(storageSchema, []string{"spec", "name"}) {
		t.Errorf("StorageAccount schema in %s now defines spec.name, so the metadata.name mapping must be re-checked", storageVersion)
	}

	schemaOf := map[string]map[string]any{
		"azure-batch":   batchSchema,
		"azure-storage": storageSchema,
	}

	checked := 0
	for _, version := range azureBatchVersions {
		file := filepath.Join(root, "models", "azure-batch", version, "v1.0.0", "relationships", "edge-non-binding-reference-btstr.json")
		definition, err := loadRelationshipDefinition(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range selectorItems(definition) {
			if item.Model == nil {
				continue
			}
			schema, known := schemaOf[item.Model.Name]
			if !known {
				continue
			}
			for _, path := range mutationPaths(item) {
				segments, checkable := schemaCheckedSegments(path)
				if !checkable {
					continue
				}
				// The API group of an Azure reference is read from the component
				// identity, which no component schema carries as a field: the engine
				// copies mutator values verbatim, so this write stays unresolved until
				// the identity exposes its own API group (meshery/meshery#26177).
				if len(segments) == 1 && segments[0] == "group" {
					continue
				}
				checked++
				if !resolveSchemaPath(schema, segments) {
					t.Errorf("%s: %s mutates %q, which the %s component schema does not define", version, item.Model.Name, strings.Join(path, "."), item.Model.Name)
				}
			}
		}
	}
	if checked == 0 {
		t.Fatal("no mutation paths were checked - the edge no longer declares any the schemas can decide")
	}
}

// TestResolveSchemaPath covers the resolver semantics the corpus does not
// currently exercise, so the gate cannot start rejecting valid paths.
func TestResolveSchemaPath(t *testing.T) {
	openMap := map[string]any{
		"properties": map[string]any{
			"spec": map[string]any{
				"allOf": []any{
					map[string]any{
						"properties": map[string]any{
							"config":  map[string]any{"additionalProperties": true},
							"labels":  map[string]any{"additionalProperties": map[string]any{"type": "string"}},
							"entries": map[string]any{"items": map[string]any{"properties": map[string]any{"name": map[string]any{"type": "string"}}}},
							"data":    map[string]any{"additionalProperties": map[string]any{"type": "string"}},
							"closed":  map[string]any{"type": "object"},
						},
					},
				},
			},
		},
	}

	tests := []struct {
		name     string
		segments []string
		want     bool
	}{
		{"through allOf wrapper", []string{"spec", "entries", "_", "name"}, true},
		{"numeric array index", []string{"spec", "entries", "0", "name"}, true},
		{"typed additionalProperties map", []string{"spec", "labels", "anything"}, true},
		{"numeric map key on a non-array", []string{"spec", "data", "0"}, true},
		{"wildcard map key on a non-array", []string{"spec", "data", "_"}, true},
		{"open schema one level", []string{"spec", "config", "anything"}, true},
		{"open schema many levels", []string{"spec", "config", "a", "b", "c"}, true},
		{"open schema array descent", []string{"spec", "config", "a", "0", "b"}, true},
		{"undefined property", []string{"spec", "missing"}, false},
		{"below a closed object", []string{"spec", "closed", "anything"}, false},
		{"array descent on a non-array", []string{"spec", "closed", "0"}, false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := resolveSchemaPath(openMap, test.segments); got != test.want {
				t.Errorf("resolveSchemaPath(%q) = %v, want %v", strings.Join(test.segments, "."), got, test.want)
			}
		})
	}
}

// assertPathsInOrder compares a selector's declared mutation paths against the
// expected list positionally, because the engine pairs the two sides by index.
func assertPathsInOrder(t *testing.T, version, side string, got, want [][]string) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("kubernetes %s: %s selector declares %d mutation paths, want %d (%v)", version, side, len(got), len(want), got)
		return
	}
	for i, path := range want {
		if strings.Join(got[i], ".") != strings.Join(path, ".") {
			t.Errorf("kubernetes %s: %s path %d is %q, want %q",
				version, side, i, strings.Join(got[i], "."), strings.Join(path, "."))
		}
	}
}

// TestAzureBatchStorageReferenceEvaluatesToKubernetesName runs the shipped
// BatchAccount -> StorageAccount edge through the policy evaluator
// (meshery/meshery#21403). It proves the evaluator takes the value from the
// StorageAccount's configuration.metadata.name (not spec.name or
// spec.azureName) and writes it to the BatchAccount's
// autoStorage.storageAccountReference.name. It does not load the component
// schemas; those are covered by the schema-conformance tests above.
func TestAzureBatchStorageReferenceEvaluatesToKubernetesName(t *testing.T) {
	root := repoRoot(t)

	batchID := uuid.Must(uuid.FromString("00000000-0000-0000-0000-0000000000b1"))
	storageID := uuid.Must(uuid.FromString("00000000-0000-0000-0000-0000000000b2"))
	wantPath := "configuration.spec.autoStorage.storageAccountReference.name"
	wantKindPath := "configuration.spec.autoStorage.storageAccountReference.kind"
	// The reference also carries a group, and ASO rejects a reference that is
	// missing it. Nothing in the stored component identity holds the API group
	// on its own: component.version is "storage.azure.com/v1api20210401", and
	// the engine copies values verbatim with no transform, so no mutatorRef can
	// produce "storage.azure.com". The group write therefore stays unresolved
	// until the engine can transform a mutator value or the generated component
	// identity carries the API group as its own field. This test pins what does
	// resolve today, and nothing more.

	evaluate := func(t *testing.T, definition *relationship.RelationshipDefinition) []PolicyAction {
		t.Helper()
		batch := &component.ComponentDefinition{
			Component:      component.Component{Kind: "BatchAccount"},
			ModelReference: modelv1beta1.ModelReference{Name: "azure-batch"},
			Configuration:  map[string]interface{}{},
		}
		batch.ID = batchID
		storage := &component.ComponentDefinition{
			Component:      component.Component{Kind: "StorageAccount"},
			ModelReference: modelv1beta1.ModelReference{Name: "azure-storage"},
			Configuration: map[string]interface{}{
				"metadata": map[string]interface{}{"name": "mystorage"},
				"spec":     map[string]interface{}{"azureName": "azurestorage123", "name": "wrong-name"},
			},
		}
		storage.ID = storageID
		design := makePatternFile([]*component.ComponentDefinition{batch, storage}, nil)

		for _, set := range *definition.Selectors {
			for i := range set.Allow.From {
				if set.Allow.From[i].Kind != nil && *set.Allow.From[i].Kind == "BatchAccount" {
					set.Allow.From[i].ID = &batchID
				}
			}
			for i := range set.Allow.To {
				if set.Allow.To[i].Kind != nil && *set.Allow.To[i].Kind == "StorageAccount" {
					set.Allow.To[i].ID = &storageID
				}
			}
		}
		return patchMutatorsAction(definition, design)
	}

	for _, version := range azureBatchVersions {
		file := filepath.Join(root, "models", "azure-batch", version, "v1.0.0", "relationships", "edge-non-binding-reference-btstr.json")

		t.Run(version, func(t *testing.T) {
			definition, err := loadRelationshipDefinition(file)
			if err != nil {
				t.Fatal(err)
			}

			var named []PolicyAction
			for _, action := range evaluate(t, definition) {
				if strings.Join(action.UpdatePath, ".") == wantPath {
					named = append(named, action)
				}
			}
			if len(named) != 1 || named[0].UpdateValue != "mystorage" || named[0].ID != batchID.String() {
				t.Fatalf("%s: want exactly one update of %s on the BatchAccount to %q, got %+v", version, wantPath, "mystorage", named)
			}

			var kinded []PolicyAction
			for _, action := range evaluate(t, definition) {
				if strings.Join(action.UpdatePath, ".") == wantKindPath {
					kinded = append(kinded, action)
				}
			}
			if len(kinded) != 1 || kinded[0].UpdateValue != "StorageAccount" || kinded[0].ID != batchID.String() {
				t.Fatalf("%s: want exactly one update of %s on the BatchAccount to %q, got %+v", version, wantKindPath, "StorageAccount", kinded)
			}
		})
	}
}
