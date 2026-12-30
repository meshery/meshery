package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshkit/encoding"
	"github.com/meshery/meshkit/logger"
	registry "github.com/meshery/meshkit/models/meshmodel/registry"
	regv1beta1 "github.com/meshery/meshkit/models/meshmodel/registry/v1beta1"
	mutils "github.com/meshery/meshkit/utils"
	"github.com/meshery/meshkit/utils/manifests"
	schemacore "github.com/meshery/schemas/models/core"
	"github.com/meshery/schemas/models/v1beta1/capability"
	"github.com/meshery/schemas/models/v1beta2/component"
	schemav1beta3 "github.com/meshery/schemas/models/v1beta3"
	componentv1beta3 "github.com/meshery/schemas/models/v1beta3/component"
	pattern "github.com/meshery/schemas/models/v1beta3/design"
	cytoscapejs "gonum.org/v1/gonum/graph/formats/cytoscapejs"
	"gopkg.in/yaml.v2"
)

type prettifier bool

/*
This function is deprecated and will be removed in the future. Dont Rely on this function or prettification of schema
Note: We are keeping this function for backward compatibility with older designs
*/
func (p prettifier) DePrettify(m map[string]interface{}, isSchema bool) map[string]interface{} {
	// A current design was never prettified, so a space in one of its keys is
	// part of the key, for example in the values of a HelmRelease.
	if !isSchema && hasUnprettifiedKey(m) {
		out, _ := withStringKeys(m).(map[string]interface{})
		return out
	}

	res := ConvertMapInterfaceMapString(m, false, isSchema)
	// ConvertMapInterfaceMapString returns map[string]interface{} for a map
	// input, so this assertion is not expected to fail. If it ever does, out
	// stays nil, which is the result this function already returned before the
	// debug print was removed.
	out, _ := res.(map[string]interface{})
	return out

}

// ConvertMapInterfaceMapString converts map[interface{}]interface{} => map[string]interface{}
// It will also convert []interface{} => []string
// TODO: migrate this to generate a ui schema
func ConvertMapInterfaceMapString(v interface{}, prettify bool, isSchema bool) interface{} {
	switch x := v.(type) {
	case map[interface{}]interface{}:
		m := map[string]interface{}{}
		for k, v2 := range x {
			switch k2 := k.(type) {
			case string:
				if isSchema && k2 == "enum" { //While schema prettification, ENUMS are end system defined end user input and therefore should not be prettified/deprettified
					m[k2] = v2
					continue
				}
				newmap := ConvertMapInterfaceMapString(v2, prettify, isSchema)
				if isSchema && isSpecialKey(k2) { //Few special keys in schema should not be prettified
					m[k2] = newmap
				} else if prettify {
					m[manifests.FormatToReadableString(k2)] = newmap
				} else {
					m[deFormatReadableString(k2)] = newmap
				}
			default:
				m[fmt.Sprint(k)] = ConvertMapInterfaceMapString(v2, prettify, isSchema)
			}
		}
		return m

	case []interface{}:
		x2 := make([]interface{}, len(x))
		for i, v2 := range x {
			x2[i] = ConvertMapInterfaceMapString(v2, prettify, isSchema)
		}
		return x2
	case map[string]interface{}:
		m := map[string]interface{}{}
		// foundFormatIntOrString := false
		for k, v2 := range x {
			if isSchema && k == "enum" { //While schema prettification, ENUMS are end system defined end user input and therefore should not be prettified/deprettified
				m[k] = v2
				continue
			}
			newmap := ConvertMapInterfaceMapString(v2, prettify, isSchema)
			if isSchema && isSpecialKey(k) {
				m[k] = newmap
			} else if prettify {
				m[manifests.FormatToReadableString(k)] = newmap
			} else {
				m[deFormatReadableString(k)] = newmap
			}
		}
		return m
	case string:
		if isSchema {
			if prettify {
				return manifests.FormatToReadableString(x) //Whitespace formatting should be done at the time of prettification only
			}
			return deFormatReadableString(x)
		}
	}
	return v
}

// hasUnprettifiedKey reports whether v holds a key that prettification would
// have split into words, such as "containerPort". Older designs had every key
// prettified, so one such key means the configuration is not from one of them.
func hasUnprettifiedKey(v interface{}) bool {
	switch x := v.(type) {
	case map[string]interface{}:
		for k, v2 := range x {
			if isUnprettifiedKey(k) || hasUnprettifiedKey(v2) {
				return true
			}
		}
	case map[interface{}]interface{}:
		for k, v2 := range x {
			if k2, ok := k.(string); (ok && isUnprettifiedKey(k2)) || hasUnprettifiedKey(v2) {
				return true
			}
		}
	case []interface{}:
		for _, v2 := range x {
			if hasUnprettifiedKey(v2) {
				return true
			}
		}
	}
	return false
}

// withStringKeys copies v, turning non-string map keys into strings and leaving
// every string key as it is.
func withStringKeys(v interface{}) interface{} {
	switch x := v.(type) {
	case map[string]interface{}:
		m := make(map[string]interface{}, len(x))
		for k, v2 := range x {
			m[k] = withStringKeys(v2)
		}
		return m
	case map[interface{}]interface{}:
		m := make(map[string]interface{}, len(x))
		for k, v2 := range x {
			m[fmt.Sprint(k)] = withStringKeys(v2)
		}
		return m
	case []interface{}:
		x2 := make([]interface{}, len(x))
		for i, v2 := range x {
			x2[i] = withStringKeys(v2)
		}
		return x2
	}
	return v
}

func isUnprettifiedKey(k string) bool {
	return !strings.Contains(k, " ") && k != "caBundle" && strings.Contains(manifests.FormatToReadableString(k), " ")
}

// deFormatReadableString is used instead of manifests.DeFormatReadableString,
// which writes to stdout for its dictionary words; design processing must stay silent.
func deFormatReadableString(input string) string {
	if input == "CA Bundle" {
		return "caBundle"
	}
	return strings.ReplaceAll(input, " ", "")
}

// These keys should not be prettified to "any Of", "all Of" and "one Of"
var keysToNotPrettifyOnSchema = []string{"anyOf", "allOf", "oneOf"}

func isSpecialKey(k string) bool {
	for _, k0 := range keysToNotPrettifyOnSchema {
		if k0 == k {
			return true
		}
	}
	return false
}

// In case of any breaking change or bug caused by this,
// set this to false and the whitespace addition in schema generated/consumed would be
// removed (will go back to default behavior).
const Format prettifier = true

type DryRunResponseWrapper struct {
	//When success is true, error will be nil and Component will contain the structure of the component as it will look after deployment
	//When success is false, error will contain the errors. And Component will be set to Nil
	Success   bool                           `json:"success"`
	Error     *DryRunResponse                `json:"error"`
	Component *component.ComponentDefinition `json:"component"` //component.ComponentDefinition is synonymous with Component. Later component.ComponentDefinition is to be changed to "Component"
}
type DryRunResponse struct {
	Status string
	Causes []DryRunFailureCause
}

type DryRunFailureCause struct {
	Type      string //Type of error
	Message   string //Error message
	FieldPath string //Dot separated field path inside service. (For eg: <name>.settings.spec.containers (for pod) or <name>.annotations ) where <name> is the name of service/component
}

// NewPatternFile takes in raw yaml and encodes it into a construct
func NewPatternFile(yml []byte) (patternFile pattern.PatternFile, err error) {
	err = encoding.Unmarshal(yml, &patternFile)
	if err != nil {
		return patternFile, err
	}
	for i, component := range patternFile.Components {
		if component == nil {
			return patternFile, fmt.Errorf("component at index %d of the design is empty", i)
		}
		// If an explicit name is not given to the service then use
		// the service identifier as its name
		if component.DisplayName == "" {
			component.DisplayName = component.ID.String()
		}

		component.Configuration = mutils.RecursiveCastMapStringInterfaceToMapStringInterface(component.Configuration)

		if component.Configuration == nil {
			component.Configuration = map[string]interface{}{}
		}
	}

	return
}

// ToCytoscapeJS converts pattern file into cytoscape object
func ToCytoscapeJS(patternFile *pattern.PatternFile, log logger.Handler) (cytoscapejs.GraphElem, error) {
	var cy cytoscapejs.GraphElem

	// Not specifying any cytoscapejs layout
	// should fallback to "default" layout

	// Not specifying styles, may get applied on the
	// client side

	// Set up the nodes
	for _, cmp := range patternFile.Components {
		elemData := cytoscapejs.ElemData{
			ID: getCytoscapeElementID(cmp.ID.String(), cmp, log),
		}

		elemPosition, err := getCytoscapeJSPosition(cmp, log)
		if err != nil {
			return cy, err
		}

		elem := cytoscapejs.Element{
			Data:       elemData,
			Position:   &elemPosition,
			Selectable: true,
			Grabbable:  true,
			Scratch: map[string]component.ComponentDefinition{
				"_data": *cmp,
			},
		}

		cy.Elements = append(cy.Elements, elem)
	}

	return cy, nil
}

// NewPatternFileFromCytoscapeJSJSON builds a design from CytoscapeJS elements.
// An element's position, when present, overrides the position in scratch._data.
// Conversion failures return a MeshKit error and may leave a partial design.
func NewPatternFileFromCytoscapeJSJSON(name string, byt []byte) (pattern.PatternFile, error) {
	// Unmarshal data into cytoscape struct
	var cy cytoscapejs.GraphElem
	if err := json.Unmarshal(byt, &cy); err != nil {
		return pattern.PatternFile{}, ErrPatternFromCytoscape(err)
	}

	if name == "" {
		name = "MesheryGeneratedPattern"
	}

	id := uuid.Must(uuid.NewV4())
	// Convert cytoscape struct to patternfile
	pf := pattern.PatternFile{
		ID:         id,
		Name:       name,
		Components: []*component.ComponentDefinition{},
	}

	err := processCytoElementsWithPattern(cy.Elements, func(comp component.ComponentDefinition, ele cytoscapejs.Element) error {
		pf.Components = append(pf.Components, &comp)
		return nil
	})

	if err != nil {
		return pf, ErrPatternFromCytoscape(err)
	}

	return pf, nil
}

// processCytoElementsWithPattern requires a named component in each element's scratch._data.
func processCytoElementsWithPattern(eles []cytoscapejs.Element, callback func(svc component.ComponentDefinition, ele cytoscapejs.Element) error) error {
	for _, elem := range eles {
		// Try to create component.ComponentDefinition object from the elem.scratch's _data field
		// if this fails then immediately fail the process and return an error
		castedScratch, ok := elem.Scratch.(map[string]interface{})
		if !ok {
			return fmt.Errorf("empty scratch field is not allowed, must contain \"_data\" field holding metadata")
		}

		data, ok := castedScratch["_data"]
		if !ok {
			return fmt.Errorf("\"_data\" cannot be empty")
		}

		// Convert data to JSON for easy serialization
		declarationByt, err := json.Marshal(&data)
		if err != nil {
			return fmt.Errorf("failed to serialize component declaration from the metadata in the scratch")
		}

		// Unmarshal the JSON into a component declaration
		declaration := component.ComponentDefinition{
			Configuration: map[string]interface{}{},
		}

		if err := json.Unmarshal(declarationByt, &declaration); err != nil {
			return fmt.Errorf("failed to create component declaration from the metadata in the scratch")
		}

		// Add position only when the element carries one; Styles may be nil
		if elem.Position != nil {
			if declaration.Styles == nil {
				declaration.Styles = &schemacore.ComponentStyles{}
			}
			declaration.Styles.Position = &struct {
				X float64 `json:"x" yaml:"x"`
				Y float64 `json:"y" yaml:"y"`
			}{X: elem.Position.X, Y: elem.Position.Y}
		}
		if declaration.DisplayName == "" {
			return fmt.Errorf("cannot save design with empty name")
		}
		err = callback(declaration, elem)
		if err != nil {
			return err
		}
	}
	return nil
}

// DesignNameFromFileName strips archive and file extensions from a filename
// to derive a clean design name. Returns empty string for empty input.
func DesignNameFromFileName(fileName string) string {
	if fileName == "" {
		return ""
	}
	if len(fileName) >= len(".tar.gz") &&
		strings.EqualFold(fileName[len(fileName)-len(".tar.gz"):], ".tar.gz") {
		return fileName[:len(fileName)-len(".tar.gz")]
	}
	return strings.TrimSuffix(fileName, filepath.Ext(fileName))
}

// maxUnmatchedResourcesInError caps how many unmatched resource references
// are inlined into the all-resources-dropped error, so a large manifest
// cannot produce an unbounded error message.
const maxUnmatchedResourcesInError = 5

// k8sResourceRef returns an "apiVersion Kind" identifier for a manifest,
// for naming unmatched resources in error messages.
func k8sResourceRef(manifest map[string]interface{}) string {
	apiVersion, _ := mutils.Cast[string](manifest["apiVersion"])
	kind, _ := mutils.Cast[string](manifest["kind"])
	switch {
	case apiVersion == "" && kind == "":
		return "unknown resource"
	case apiVersion == "":
		return kind
	default:
		return apiVersion + " " + kind
	}
}

// ErrEmptyK8sManifest distinguishes an empty render from resources the registry could not match.
var ErrEmptyK8sManifest = ErrParseK8sManifest(fmt.Errorf("kubernetes manifest is empty"))

// joinK8sOrigin chains a list position onto the position of the list that
// contained it, so a nested item reads as the path that reached it.
func joinK8sOrigin(origin, ref string) string {
	if origin == "" {
		return ref
	}
	return origin + " > " + ref
}

// expandedK8sResource is one resource produced by expanding a manifest,
// carrying the list position it came from (for example "v1 List item 0",
// chained through nesting) so a conversion failure can name the item
// instead of only the resource. Origin is empty for a top-level resource
// that was not a list item.
type expandedK8sResource struct {
	manifest map[string]interface{}
	origin   string
}

// expandK8sListManifest expands a List or typed List manifest (for example
// DeploymentList, as emitted by `kubectl get deployments -o yaml`) into one
// manifest per item. Typed-list items commonly omit kind and apiVersion, so
// both are filled in from the list: DeploymentList items become
// apps/v1 Deployments. A typed kind without items is returned unchanged, so
// a resource whose kind merely ends in "List" still imports as itself.
// Malformed items and empty lists are reported by reference instead of
// being silently skipped, so the caller can name them in its error.
func expandK8sListManifest(manifest map[string]interface{}, origin string) (resources []expandedK8sResource, malformed, empty []string) {
	kind, _ := mutils.Cast[string](manifest["kind"])
	itemsValue, hasItems := manifest["items"]
	isTypedList := hasItems && len(kind) > len("List") && strings.HasSuffix(kind, "List")
	if kind != "List" && !isTypedList {
		return []expandedK8sResource{{manifest: manifest, origin: origin}}, nil, nil
	}

	if itemsValue == nil {
		// An empty list contributes no resources.
		return nil, nil, []string{k8sResourceRef(manifest)}
	}
	items, ok := itemsValue.([]interface{})
	if !ok {
		return nil, []string{joinK8sOrigin(origin, fmt.Sprintf("%s items", k8sResourceRef(manifest)))}, nil
	}
	if len(items) == 0 {
		return nil, nil, []string{k8sResourceRef(manifest)}
	}

	apiVersion, _ := mutils.Cast[string](manifest["apiVersion"])
	for i, item := range items {
		itemOrigin := joinK8sOrigin(origin, fmt.Sprintf("%s item %d", k8sResourceRef(manifest), i))
		itemMap, ok := item.(map[string]interface{})
		if !ok || len(itemMap) == 0 {
			malformed = append(malformed, itemOrigin)
			continue
		}

		// A present-but-non-string kind/apiVersion is malformed: filling
		// in the list defaults would silently turn it into a valid
		// resource. Only an absent or empty-string field may be filled.
		malformedItem := false
		for _, field := range []string{"kind", "apiVersion"} {
			if value, present := itemMap[field]; present {
				if _, isString := value.(string); !isString {
					malformedItem = true
				}
			}
		}
		if malformedItem {
			malformed = append(malformed, itemOrigin)
			continue
		}

		// Copy before filling in kind/apiVersion so the decoded
		// manifest is never mutated.
		resource := make(map[string]interface{}, len(itemMap)+2)
		for k, v := range itemMap {
			resource[k] = v
		}
		if kind != "List" {
			if itemKind, _ := mutils.Cast[string](resource["kind"]); itemKind == "" {
				resource["kind"] = strings.TrimSuffix(kind, "List")
			}
			if itemAPIVersion, _ := mutils.Cast[string](resource["apiVersion"]); itemAPIVersion == "" && apiVersion != "" {
				resource["apiVersion"] = apiVersion
			}
		}

		// Items may themselves be lists; expand them the same way.
		nested, nestedMalformed, nestedEmpty := expandK8sListManifest(resource, itemOrigin)
		resources = append(resources, nested...)
		malformed = append(malformed, nestedMalformed...)
		empty = append(empty, nestedEmpty...)
	}

	return resources, malformed, empty
}

func NewPatternFileFromK8sManifest(data string, fileName string, ignoreErrors bool, reg *registry.RegistryManager) (pattern.PatternFile, error) {
	fileName = DesignNameFromFileName(fileName)

	registryCache := &registry.RegistryEntityCache{}

	pattern := pattern.PatternFile{
		SchemaVersion: schemav1beta3.DesignSchemaVersion,
		Name:          fileName,
		Components:    []*component.ComponentDefinition{},
	}

	decoder := yaml.NewDecoder(bytes.NewBufferString(data))
	resourceCount := 0
	var unmatchedResources []string
	var emptyLists []string

	for {
		manifest := map[string]interface{}{}
		err := decoder.Decode(manifest)
		if err != nil {
			if err == io.EOF {
				break
			}
			return pattern, ErrParseK8sManifest(fmt.Errorf("kubernetes manifest is invalid: %v", err))
		}

		// Skip empty manifests
		if len(manifest) == 0 {
			continue
		}

		manifest = mutils.RecursiveCastMapStringInterfaceToMapStringInterface(manifest)
		if manifest == nil {
			if ignoreErrors {
				continue
			}
			return pattern, ErrParseK8sManifest(fmt.Errorf("failed to parse manifest into an internal representation"))
		}

		// Expand List and typed List kinds (e.g. DeploymentList) into
		// their items; every other manifest is a single resource.
		resources, malformed, empty := expandK8sListManifest(manifest, "")
		emptyLists = append(emptyLists, empty...)
		for _, ref := range malformed {
			resourceCount++
			if ignoreErrors {
				unmatchedResources = append(unmatchedResources, ref)
				continue
			}
			return pattern, ErrCreatePatternService(fmt.Errorf("malformed item in kubernetes list manifest: %s", ref))
		}

		for _, resource := range resources {
			resourceCount++
			declaration, err := createPatternDeclarationFromK8s(resource.manifest, reg, registryCache)
			if err != nil {
				if ignoreErrors {
					// Name the list position the resource came from
					// when it has one; the resource reference alone
					// cannot identify an item that lost its kind.
					ref := resource.origin
					if ref == "" {
						ref = k8sResourceRef(resource.manifest)
					}
					unmatchedResources = append(unmatchedResources, ref)
					continue
				}
				if resource.origin != "" {
					return pattern, ErrCreatePatternService(fmt.Errorf("failed to create design service from kubernetes component %s: %s", resource.origin, err))
				}
				return pattern, ErrCreatePatternService(fmt.Errorf("failed to create design service from kubernetes component: %s", err))
			}
			pattern.Components = append(pattern.Components, &declaration)
		}
	}

	if resourceCount == 0 {
		// A manifest holding only empty lists is still an empty manifest,
		// but name the list(s) so the user can see what was empty instead
		// of getting a bare "manifest is empty".
		if len(emptyLists) > 0 {
			named := emptyLists
			if len(emptyLists) > maxUnmatchedResourcesInError {
				named = append([]string{}, emptyLists[:maxUnmatchedResourcesInError]...)
				named = append(named, fmt.Sprintf("and %d more", len(emptyLists)-maxUnmatchedResourcesInError))
			}
			return pattern, fmt.Errorf("kubernetes manifest contains only empty list(s) with no items: %s: %w", strings.Join(named, ", "), ErrEmptyK8sManifest)
		}
		return pattern, ErrEmptyK8sManifest
	}

	// A non-empty manifest that produced zero components means every resource
	// was dropped (e.g. the registry has not finished model registration yet).
	// Fail loudly and name the unmatched resources instead of returning an
	// empty design that would be saved as if the import had succeeded.
	if len(pattern.Components) == 0 {
		named := unmatchedResources
		if len(unmatchedResources) > maxUnmatchedResourcesInError {
			named = append([]string{}, unmatchedResources[:maxUnmatchedResourcesInError]...)
			named = append(named, fmt.Sprintf("and %d more", len(unmatchedResources)-maxUnmatchedResourcesInError))
		}
		return pattern, ErrCreatePatternService(fmt.Errorf("no resources in the manifest matched a registered component: %s", strings.Join(named, ", ")))
	}

	return pattern, nil
}

func createPatternDeclarationFromK8s(manifest map[string]interface{}, regManager *registry.RegistryManager, registryCache *registry.RegistryEntityCache) (component.ComponentDefinition, error) {
	// fmt.Printf("%+#v\n", manifest)

	apiVersion, err := mutils.Cast[string](manifest["apiVersion"])
	if err != nil {
		return component.ComponentDefinition{}, ErrCreatePatternService(fmt.Errorf("invalid or empty apiVersion in manifest"))
	}

	kind, err := mutils.Cast[string](manifest["kind"])
	if err != nil {
		return component.ComponentDefinition{}, ErrCreatePatternService(fmt.Errorf("invalid or empty kind in manifest"))
	}

	metadata, _ := manifest["metadata"].(map[string]interface{})
	name, _ := metadata["name"].(string)

	rest := map[string]interface{}{}
	// rest will store a map of everything other than the above mentioned fields

	// Labels and annotations are stored inside the "component.Coonfiguration" hence not skipped while assiging manifest properties.
	for k, v := range manifest {
		// Ignore a few fields
		if k == "apiVersion" || k == "kind" || k == "status" {
			continue
		}

		rest[k] = v
	}

	componentFilter := regv1beta1.ComponentFilter{
		Name:       kind,
		APIVersion: apiVersion,
	}

	componentList, _, _, _ := regManager.GetEntitiesMemoized(&componentFilter, registryCache)

	if len(componentList) == 0 {
		return component.ComponentDefinition{}, ErrCreatePatternService(fmt.Errorf("no resources found for APIVersion: %s Kind: %s", apiVersion, kind))
	}

	// just needs the first entry to grab meshmodel-metadata and other model
	// requirements. Registry stores v1beta3/component.ComponentDefinition
	// (the canonical-casing version implementing entity.Entity); pattern
	// storage is v1beta2 (per v1beta3/design's type graph), so we cast to
	// v1beta3 here and then write through the v1beta2 declaration.
	comp, ok := componentList[0].(*componentv1beta3.ComponentDefinition)
	if !ok {
		return component.ComponentDefinition{}, ErrCreatePatternService(fmt.Errorf("cannot cast to the component-definition for APIVersion: %s Kind: %s", apiVersion, kind))
	}

	uuidV4 := uuid.Must(uuid.NewV4())
	defaultCapabilities := []capability.Capability{} // only assign empty capabilities for component declarations
	status := (*component.ComponentDefinitionStatus)(nil)
	if comp.Status != nil {
		st := component.ComponentDefinitionStatus(*comp.Status)
		status = &st
	}
	declaration := component.ComponentDefinition{
		ID:            uuidV4,
		SchemaVersion: comp.SchemaVersion,
		Version:       comp.Version,
		DisplayName:   name,
		Component: component.Component{
			Version: comp.Component.Version,
			Kind:    comp.Component.Kind,
		},
		Model:         comp.Model,
		Configuration: rest,
		Capabilities:  &defaultCapabilities,
		Metadata: component.ComponentDefinition_Metadata{
			Genealogy:             comp.Metadata.Genealogy,
			IsAnnotation:          comp.Metadata.IsAnnotation,
			IsNamespaced:          comp.Metadata.IsNamespaced,
			Published:             comp.Metadata.Published,
			InstanceDetails:       comp.Metadata.InstanceDetails,
			ConfigurationUISchema: comp.Metadata.ConfigurationUISchema,
			AdditionalProperties:  comp.Metadata.AdditionalProperties,
		},
		Styles: comp.Styles,
		Status: status,
	}

	assignNamespaceForNamespacedScopedComp(&declaration, metadata, &declaration)
	return declaration, nil
}

func assignNamespaceForNamespacedScopedComp(declaration *component.ComponentDefinition, metadata map[string]interface{}, compDef *component.ComponentDefinition) *component.ComponentDefinition {
	// A resource without metadata (for example a typed-list item carrying
	// only spec) arrives here with a nil map; writing the default
	// namespace into it would panic.
	if metadata == nil {
		metadata = map[string]interface{}{}
	}
	if isNamespacedComponent(compDef) {
		namespace, _ := mutils.Cast[string](metadata["namespace"])
		if namespace == "" {
			metadata["namespace"] = "default"
		}
	}

	if declaration.Configuration == nil {
		declaration.Configuration = map[string]interface{}{}
	}
	declaration.Configuration["metadata"] = metadata
	return declaration
}

// Checks whether the component is namespaced scope or not.
// While determining if an error occurs, the conversion process skips assigning a namespace value. If comp is originally namespaced scope, then k8s automatically assign a "default" namespace.
func isNamespacedComponent(comp *component.ComponentDefinition) bool {
	// Registration records the scope in AdditionalProperties, but a
	// registry round-trip unmarshals it into the typed IsNamespaced
	// field, so check both.
	if comp.Metadata.IsNamespaced {
		return true
	}
	isNamespaced, _ := mutils.Cast[bool](comp.Metadata.AdditionalProperties["isNamespaced"])
	return isNamespaced
}

// getCytoscapeElementID returns the element id for a given service
func getCytoscapeElementID(name string, component *component.ComponentDefinition, log logger.Handler) string {
	return component.ID.String()
}

func getCytoscapeJSPosition(component *component.ComponentDefinition, log logger.Handler) (cytoscapejs.Position, error) {

	x, y := component.Styles.Position.X, component.Styles.Position.Y

	X := float64(x)
	Y := float64(y)

	pos := cytoscapejs.Position{
		X: X,
		Y: Y,
	}

	return pos, nil
}
