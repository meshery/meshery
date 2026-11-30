package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models/pattern/utils"
	"github.com/meshery/meshkit/encoding"
	"github.com/meshery/meshkit/logger"
	registry "github.com/meshery/meshkit/models/meshmodel/registry"
	regv1beta1 "github.com/meshery/meshkit/models/meshmodel/registry/v1beta1"
	mutils "github.com/meshery/meshkit/utils"
	"github.com/meshery/meshkit/utils/manifests"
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
*/
func (p prettifier) Prettify(m map[string]interface{}, isSchema bool) map[string]interface{} {
	return m

}

/*
This function is deprecated and will be removed in the future. Dont Rely on this function or prettification of schema
Note: We are keeping this function for backward compatibility with older designs
*/
func (p prettifier) DePrettify(m map[string]interface{}, isSchema bool) map[string]interface{} {
	res := ConvertMapInterfaceMapString(m, false, isSchema)
	out, ok := res.(map[string]interface{})
	if !ok {
		fmt.Println("failed to cast")
	}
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
					m[manifests.DeFormatReadableString(k2)] = newmap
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
				m[manifests.DeFormatReadableString(k)] = newmap
			}
		}
		return m
	case string:
		if isSchema {
			if prettify {
				return manifests.FormatToReadableString(x) //Whitespace formatting should be done at the time of prettification only
			}
			return manifests.DeFormatReadableString(x)
		}
	}
	return v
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
	for _, component := range patternFile.Components {
		// If an explicit name is not given to the service then use
		// the service identifier as its name
		if component.DisplayName == "" {
			component.DisplayName = component.ID.String()
		}

		component.Configuration = utils.RecursiveCastMapStringInterfaceToMapStringInterface(component.Configuration)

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

// NewPatternFileFromCytoscapeJSJSON takes in CytoscapeJS JSON
// and creates a PatternFile from it.
// This function always returns meshkit error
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

	// dependsOnMap := make(map[string][]string, 0) //used to figure out dependencies from componentmetadata.additionalProperties["dependsOn"]
	// eleToSvc := make(map[string]string)          //used to map cyto element ID uniquely to the name of the service created.
	countDuplicates := make(map[string]int)
	//store the names of services and their count
	err := processCytoElementsWithPattern(cy.Elements, func(comp component.ComponentDefinition, ele cytoscapejs.Element) error {
		name := comp.DisplayName
		countDuplicates[name]++
		return nil
	})

	if err != nil {
		return pf, ErrPatternFromCytoscape(err)
	}

	//Populate the dependsOn field with appropriate unique service names
	// err = processCytoElementsWithPattern(cy.Elements, func(declaration component.ComponentDefinition, ele cytoscapejs.Element) error {
	//Extract dependsOn, if present

	// dependencies, err := mutils.Cast[[]string](declaration.Metadata.AdditionalProperties["dependsOn"])

	// if err == nil {
	// 	declId := declaration.Id.String()
	// 	dependsOnMap[declId] = append(dependsOnMap[declId], dependencies...)
	// }

	// As client and server both depends on Id for determining uniqueness.
	// It isn't a problem if declaration have the same name.

	// Only make the name unique when duplicates are encountered. This allows clients to preserve and propagate the unique name they want to give to their workload
	// uniqueName := declaration.DisplayName
	// if countDuplicates[uniqueName] > 1 {
	// 	//set appropriate unique service name
	// 	uniqueName = strings.ToLower(uniqueName)
	// 	uniqueName += "-" + utils.GetRandomAlphabetsOfDigit(5)
	// }
	// eleToSvc[ele.Data.ID] = uniqueName //will be used while adding depends-on
	// pf.Services[uniqueName] = &svc
	// 	return nil
	// })

	// if err != nil {
	// 	return pf, ErrPatternFromCytoscape(err)
	// }

	// // add depends-on field
	// for child, parents := range dependsOnMap {
	// 	childSvc := eleToSvc[child]
	// 	if childSvc != "" {
	// 		for _, parent := range parents {
	// 			if eleToSvc[parent] != "" {
	// 				pf.Services[childSvc].DependsOn = append(pf.Services[childSvc].DependsOn, eleToSvc[parent])
	// 			}
	// 		}
	// 	}
	// }
	return pf, nil
}

// processCytoElementsWithPattern iterates over all the cyto elements, convert each into a patternfile service and exposes a callback to handle that service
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

		// Add position
		declaration.Styles.Position.X = elem.Position.X
		declaration.Styles.Position.Y = elem.Position.Y

		if err := json.Unmarshal(declarationByt, &declaration); err != nil {
			return fmt.Errorf("failed to create component declaration from the metadata in the scratch")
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
	name := strings.TrimSuffix(fileName, ".tar.gz")
	return strings.TrimSuffix(name, filepath.Ext(name))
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

		manifest = utils.RecursiveCastMapStringInterfaceToMapStringInterface(manifest)
		if manifest == nil {
			if ignoreErrors {
				continue
			}
			return pattern, ErrParseK8sManifest(fmt.Errorf("failed to parse manifest into an internal representation"))
		}

		// Process regular manifests or List items immediately
		kind, _ := mutils.Cast[string](manifest["kind"])
		if kind == "List" {
			if items, ok := manifest["items"].([]interface{}); ok {
				for _, item := range items {
					if itemMap, ok := item.(map[string]interface{}); ok {
						resourceCount++
						declaration, err := createPatternDeclarationFromK8s(itemMap, reg, registryCache)
						if err != nil {
							if ignoreErrors {
								unmatchedResources = append(unmatchedResources, k8sResourceRef(itemMap))
								continue
							}
							return pattern, ErrCreatePatternService(fmt.Errorf("failed to create design service from kubernetes component: %s", err))
						}
						pattern.Components = append(pattern.Components, &declaration)
					}
				}
			}
			continue
		}

		resourceCount++
		// Process single manifest
		declaration, err := createPatternDeclarationFromK8s(manifest, reg, registryCache)
		if err != nil {
			if ignoreErrors {
				unmatchedResources = append(unmatchedResources, k8sResourceRef(manifest))
				continue
			}
			return pattern, ErrCreatePatternService(fmt.Errorf("failed to create design service from kubernetes component: %s", err))
		}
		pattern.Components = append(pattern.Components, &declaration)
	}

	if resourceCount == 0 {
		return pattern, ErrParseK8sManifest(fmt.Errorf("kubernetes manifest is empty"))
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

	rest = Format.Prettify(rest, false)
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
	if declaration == nil {
		return nil
	}
	if declaration.Configuration == nil {
		declaration.Configuration = map[string]interface{}{}
	}
	if isNamespacedComponent(compDef) {
		if metadata == nil {
			metadata = map[string]interface{}{}
		}
		namespace, _ := mutils.Cast[string](metadata["namespace"])
		if namespace == "" {
			metadata["namespace"] = "default"
		}
	}

	if metadata != nil {
		declaration.Configuration["metadata"] = metadata
	}
	return declaration
}

// isNamespacedComponent reports whether comp is namespace-scoped.
// Because Metadata.IsNamespaced is a non-pointer bool, its zero value (false)
// cannot distinguish an explicit cluster-scoped false from an unset field on a
// legacy in-memory struct. For migration compatibility this check therefore uses
// OR semantics: Metadata.IsNamespaced || legacy AdditionalProperties["isNamespaced"].
// Components deserialized via JSON/registry never carry the legacy key because
// ComponentDefinition_Metadata.UnmarshalJSON deletes "isNamespaced" from
// AdditionalProperties.
func isNamespacedComponent(comp *component.ComponentDefinition) bool {
	if comp == nil {
		return false
	}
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
