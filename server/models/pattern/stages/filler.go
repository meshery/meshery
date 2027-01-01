package stages

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/meshery/meshery/server/models/pattern/planner"
	"github.com/meshery/meshery/server/models/pattern/utils"
	mutils "github.com/meshery/meshkit/utils"
	"github.com/meshery/schemas/models/v1beta2/component"
	pattern "github.com/meshery/schemas/models/v1beta3/design"
	"github.com/pkg/errors"
)

const fillerPrefix = "$(#ref."

// FillerPattern matches reference expressions prefixed with fillerPrefix.
// Keep fillerPrefix in sync with this pattern so fillMapString's substring
// fast-path never skips valid matches.
const FillerPattern = `\$\(#ref\.(?P<key>[^)]+)\)`

var (
	FillerRegex    = regexp.MustCompile(FillerPattern)
	fillerKeyGroup = FillerRegex.SubexpIndex("key")
)

// formatScalar formats scalar values (strings, integers, floats, booleans) into strings.
func formatScalar(val interface{}) string {
	switch v := val.(type) {
	case string:
		return v
	case int, int8, int16, int32, int64:
		return fmt.Sprintf("%d", v)
	case uint, uint8, uint16, uint32, uint64:
		return fmt.Sprintf("%d", v)
	case float32:
		return strconv.FormatFloat(float64(v), 'f', -1, 32)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(v)
	default:
		return fmt.Sprintf("%v", v)
	}
}

// Filler resolves references for deployment.
func Filler(skipPrintLogs bool) ChainStageFunction {
	return FillerFor(nil, skipPrintLogs)
}

// Undeploy may need an ignored component's values and dependencies.
// Only active components are validated and sent to the cluster.
func FillerFor(prov ServiceInfoProvider, skipPrintLogs bool) ChainStageFunction {
	return func(data *Data, err error, next ChainStageNextFunction) {
		if err != nil {
			next(data, err)
			return
		}
		isDelete := prov != nil && prov.IsDelete()
		lookup := referenceable(data, isDelete)
		flattenedComponent := map[string]interface{}{}
		utils.FlattenMap("", utils.ToMapStringInterface(lookup), flattenedComponent)
		// Never print the contents of ignored declarations.
		if !skipPrintLogs && lookup == data.Pattern {
			fmt.Printf("%+#v\n", flattenedComponent)
		}
		// Only dependsOn can keep us from removing an ignored component's
		// prerequisites. Leave its other references alone.
		if isDelete && len(data.Pattern.Components) > 0 {
			for _, c := range ignoredComponents(data.declared) {
				if c.Metadata.IsAnnotation {
					continue
				}
				if err := fillDependsOn(data.Pattern.Name, c, flattenedComponent); err != nil {
					next(data, resolveReferenceError(err))
					return
				}
			}
		}
		err = fill(data.Pattern, flattenedComponent)
		if next != nil {
			next(data, err)
		}
	}
}

// Keep the original indexes. Deployment leaves a gap at every ignored
// component. Cleanup can still need its declared value, e.g. a namespace.
func referenceable(data *Data, isDelete bool) *pattern.PatternFile {
	if data.declared == nil || len(data.declared) == len(data.Pattern.Components) {
		return data.Pattern
	}

	design := *data.Pattern
	if isDelete {
		design.Components = data.declared
		return &design
	}

	active := make(map[*component.ComponentDefinition]bool, len(data.Pattern.Components))
	for _, c := range data.Pattern.Components {
		active[c] = true
	}

	design.Components = make([]*component.ComponentDefinition, len(data.declared))
	for i, c := range data.declared {
		if active[c] {
			design.Components[i] = c
		}
	}

	return &design
}

// fill resolves references across all components within the design pattern file.
func fill(p *pattern.PatternFile, flattenedComponent map[string]interface{}) error {
	var errs []error
	for _, component := range p.Components {
		if err := fillDependsOn(p.Name, component, flattenedComponent); err != nil {
			errs = append(errs, resolveReferenceError(err))
		}
		if err := fillNamespace(component, flattenedComponent); err != nil {
			errs = append(errs, resolveReferenceError(err))
		}
		if err := fillVersion(component, flattenedComponent); err != nil {
			errs = append(errs, resolveReferenceError(err))
		}
		if err := fillConfiguration(component, flattenedComponent); err != nil {
			errs = append(errs, resolveReferenceError(err))
		}

		if err := fillType(component, flattenedComponent); err != nil {
			errs = append(errs, resolveReferenceError(err))
		}
	}

	return mergeErrors(errs)
}

// fillDependsOn resolves the references a component's "dependsOn" entries carry
// and leaves the resolved names behind as a []string.
//
// The design arrives here as it was decoded from JSON, where "dependsOn" is not
// a first-class field and so survives as an untyped []interface{}. Normalizing
// it back onto the component is what makes the resolution performed here
// durable: every later reader - the execution plan above all - then sees one
// shape carrying the resolved names rather than the references they started as.
func fillDependsOn(designName string, component *component.ComponentDefinition, flattenedPattern map[string]interface{}) error {
	dependsOn, err := planner.DeclaredDependencies(designName, component)
	if err != nil {
		return err
	}

	if dependsOn == nil {
		return nil
	}

	for i, d := range dependsOn {
		val, ok, err := fillMapString(d, flattenedPattern)
		if err != nil {
			return fmt.Errorf("failed to resolve reference \"%s\": %w", "dependsOn", err)
		}

		if ok {
			dependsOn[i] = val
		}
	}

	component.Metadata.AdditionalProperties["dependsOn"] = dependsOn

	return nil
}

// fillVersion resolves references declared in a component's model or component version.
func fillVersion(component *component.ComponentDefinition, flattenedPattern map[string]interface{}) error {
	// Model is nil when the design omits it and the registry could not supply it.
	// The Validator stage then looks the model up by its reference, so that is the
	// version to resolve.
	modelVersion := &component.ModelReference.Model.Version
	if component.Model != nil {
		modelVersion = &component.Model.Model.Version
	}

	val, ok, err := fillMapString(*modelVersion, flattenedPattern)
	if err != nil {
		return fmt.Errorf("failed to resolve reference \"%s\": %w", "model version", err)
	}
	if ok {
		*modelVersion = val
	}

	val, ok, err = fillMapString(component.Component.Version, flattenedPattern)
	if err != nil {
		return fmt.Errorf("failed to resolve reference \"%s\": %w", "component version", err)
	}
	if ok {
		component.Component.Version = val
	}

	return nil
}

// fillNamespace resolves namespace references declared within a component's metadata configuration.
func fillNamespace(component *component.ComponentDefinition, flattenedPattern map[string]interface{}) error {
	_metadata, ok := component.Configuration["metadata"]
	if !ok || mutils.IsInterfaceNil(_metadata) {
		return nil
	}

	configurationMetadata, err := mutils.Cast[map[string]interface{}](_metadata)
	if err != nil {
		return errors.Wrapf(err, "failed to resolve namespace reference for \"%s: %s\"", component.DisplayName, component.Component.Kind)
	}

	_namespace, ok := configurationMetadata["namespace"]
	if !ok || mutils.IsInterfaceNil(_namespace) {
		return nil
	}

	namespaceKey, err := mutils.Cast[string](_namespace)
	if err != nil {
		return errors.Wrapf(err, "failed to resolve namespace reference for \"%s: %s\"", component.DisplayName, component.Component.Kind)
	}

	namespace, ok, err := fillMapString(namespaceKey, flattenedPattern)
	if err != nil {
		return errors.Wrapf(err, "failed to resolve namespace reference for \"%s: %s\"", component.DisplayName, component.Component.Kind)
	}
	if !ok {
		return nil
	}

	configurationMetadata["namespace"] = namespace
	component.Configuration["metadata"] = configurationMetadata
	return nil
}

// fillType resolves references declared in a component's kind definition.
func fillType(component *component.ComponentDefinition, flattenedPattern map[string]interface{}) error {
	val, ok, err := fillMapString(component.Component.Kind, flattenedPattern)
	if err != nil {
		return errors.Wrapf(err, "failed to resolve \"kind\" reference for \"%s: %s\"", component.DisplayName, component.Component.Kind)
	}
	if ok {
		component.Component.Kind = val
	}
	return nil
}

// fillConfiguration resolves references within a component's configuration dictionary.
func fillConfiguration(component *component.ComponentDefinition, flattenedPattern map[string]interface{}) (err error) {
	component.Configuration, err = fillMap(component.Configuration, flattenedPattern)
	return
}

// fillMap recursively processes maps and slices to interpolate references in strings.
func fillMap(mp map[string]interface{}, flattenedPattern map[string]interface{}) (map[string]interface{}, error) {
	var _fillMap func(mp map[string]interface{}) (map[string]interface{}, error)
	var _fillSlice func(s []interface{}) ([]interface{}, error)

	_fillSlice = func(s []interface{}) ([]interface{}, error) {
		for i, el := range s {
			switch ccNode := el.(type) {
			case string:
				val, ok, err := fillMapString(ccNode, flattenedPattern)
				if err != nil {
					return s, err
				}
				if ok {
					s[i] = val
				}
			case map[string]interface{}:
				val, err := _fillMap(ccNode)
				if err != nil {
					return s, err
				}
				s[i] = val
			case []interface{}:
				val, err := _fillSlice(ccNode)
				if err != nil {
					return s, err
				}
				s[i] = val
			}
		}
		return s, nil
	}

	_fillMap = func(mp map[string]interface{}) (map[string]interface{}, error) {
		for k, v := range mp {
			switch cNode := v.(type) {
			case string:
				val, ok, err := fillMapString(cNode, flattenedPattern)
				if err != nil {
					return mp, err
				}

				if !ok {
					continue
				}

				mp[k] = val
			case []interface{}:
				val, err := _fillSlice(cNode)
				if err != nil {
					return mp, err
				}
				mp[k] = val
			case map[string]interface{}:
				var err error
				mp[k], err = _fillMap(cNode)
				if err != nil {
					return mp, err
				}
			}
		}

		return mp, nil
	}

	return _fillMap(mp)
}

// fillMapString substitutes all references in a string in a single pass without reprocessing substituted values.
func fillMapString(str string, flattenedPattern map[string]interface{}) (string, bool, error) {
	if !strings.Contains(str, fillerPrefix) {
		return "", false, nil
	}

	matches := FillerRegex.FindAllStringSubmatchIndex(str, -1)
	if len(matches) == 0 {
		return "", false, nil
	}

	resolve := func(m []int) (string, error) {
		key := str[m[2*fillerKeyGroup]:m[2*fillerKeyGroup+1]]
		val, found := flattenedPattern[key]
		if !found || mutils.IsInterfaceNil(val) {
			return "", fmt.Errorf("invalid reference query: %s", key)
		}
		return formatScalar(val), nil
	}

	if len(matches) == 1 && matches[0][0] == 0 && matches[0][1] == len(str) {
		val, err := resolve(matches[0])
		if err != nil {
			return "", false, err
		}
		return val, true, nil
	}

	var b strings.Builder
	b.Grow(len(str))
	last := 0
	for _, m := range matches {
		b.WriteString(str[last:m[0]])
		val, err := resolve(m)
		if err != nil {
			return "", false, err
		}
		b.WriteString(val)
		last = m[1]
	}
	b.WriteString(str[last:])

	return b.String(), true, nil
}
