package stages

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/meshery/meshery/server/models/pattern/core"
	"github.com/meshery/meshery/server/models/pattern/jsonschema"
	"github.com/meshery/meshery/server/models/pattern/resource/selector"
	"github.com/meshery/schemas/models/v1beta2/component"

	"gopkg.in/yaml.v2"
)

var specialComps = map[string][]string{
	"EnvoyFilter": {"configPatches", "patch", "value"},
	"WasmPlugin":  {"pluginConfig"},
}

func hydrateComponentWithOriginalType(compType string, spec interface{}) error {
	if spec == nil {
		return fmt.Errorf("empty spec provided for component: %s", compType)
	}

	specValue, ok := spec.(map[string]interface{})
	if !ok {
		return fmt.Errorf("invalid spec provided for component: %s", compType)
	}

	switch compType {
	case "EnvoyFilter":
		configPatches, ok := specValue["configPatches"].([]interface{})
		if !ok {
			return fmt.Errorf("empty configpatch provided for component: %s", compType)
		}
		for _, cp := range configPatches {
			patch, ok := cp.(map[string]interface{})
			if ok {
				value, ok := patch["patch"].(map[string]interface{})
				if !ok {
					return fmt.Errorf("cannot hydrate config for comp: %s", compType)
				}
				err := formatValue("value", value)
				if err != nil {
					return fmt.Errorf("cannot hydrate config for comp: %s", compType)
				}
			}
		}
	case "WasmPlugin":
		err := formatValue("pluginConfig", specValue)
		if err != nil {
			return fmt.Errorf("cannot hydrate config for comp: %s", compType)
		}
	}
	return nil
}

func formatValue(path string, val map[string]interface{}) error {
	updatedValue := make(map[string]interface{})
	byt, ok := val[path].(string)
	if !ok {
		return nil
	}
	if err := yaml.Unmarshal([]byte(byt), &updatedValue); err != nil {
		return ErrYAMLUnmarshal(err)
	}
	val[path] = updatedValue
	return nil
}

type validatorSchemaCacheEntry struct {
	raw    string
	schema *jsonschema.Schema
}

func Validator(prov ServiceInfoProvider, act ServiceActionProvider, validate bool) ChainStageFunction {
	s := selector.New(act.GetRegistry())

	return func(data *Data, err error, next ChainStageNextFunction) {
		if err != nil {
			act.Terminate(err)
			return
		}

		schemaCache := map[string]validatorSchemaCacheEntry{}

		for _, component := range data.Pattern.Components {
			// A design may carry only a model reference. Hydration then leaves Model nil when it finds no
			// matching component in the registry, so identify the model by the reference instead.
			modelName, modelVersion := component.ModelReference.Name, component.ModelReference.Model.Version
			if component.Model != nil {
				modelName, modelVersion = component.Model.Name, component.Model.Model.Version
			}

			wc, err := s.GetDefinition(component.Component.Kind, modelVersion, modelName, component.Component.Version, false)
			if err != nil {
				act.Terminate(fmt.Errorf("failed to find the definition of component %q of kind %q: %w", component.DisplayName, component.Component.Kind, err))
				return
			}
			// Later stages read the component's model. Copy it, so that changing the component's
			// model does not change the definition stored below. The copy is shallow: only
			// the model's own fields are ever written on this path.
			if component.Model == nil {
				model := *wc.Model
				component.Model = &model
			}
			act.Log(fmt.Sprintf("%s version for %s: %s", component.Model.Name, component.DisplayName, wc.Model.Model.Version)) //Eg: kubernetes version for Namespace: v1.25.0
			if core.Format {
				component.Configuration = core.Format.DePrettify(component.Configuration, false)
			}
			//Validate component definition
			if validate {
				if err := validateWorkloadWithCache(component.Configuration, wc, schemaCache); err != nil {
					act.Terminate(fmt.Errorf("invalid component configuration for %s: %s", component.DisplayName, err.Error()))
					return
				}
			}

			if _, ok := specialComps[component.Component.Kind]; ok {
				err := hydrateComponentWithOriginalType(component.Component.Kind, component.Configuration["spec"])
				if err != nil {
					act.Terminate(err)
					return
				}
			}

			// Store the corresponding definition
			data.DeclartionToDefinitionMapping[component.ID] = wc
		}

		if next != nil {
			next(data, nil)
		}
	}
}

func validateWorkload(comp map[string]interface{}, wc component.ComponentDefinition) error {
	return validateWorkloadWithCache(comp, wc, nil)
}

func validateWorkloadWithCache(comp map[string]interface{}, wc component.ComponentDefinition, localCache map[string]validatorSchemaCacheEntry) error {
	// skip the validation if the component does not have a schema and has isAnnotation set to true.
	isAnnotation := wc.Metadata.IsAnnotation
	if wc.Component.Schema == "" && isAnnotation {
		return nil
	}

	// Create json settings
	jsonSettings, err := json.Marshal(comp)
	if err != nil {
		return fmt.Errorf("failed to generate schema from the PatternFile settings: %s", err)
	}

	schema, err := loadComponentSchema(wc, localCache)
	if err != nil {
		return err
	}

	// Validate the json against the cached schema
	err = jsonschema.ValidateBytesWithSchema(schema, jsonSettings)
	var invalid *jsonschema.ValidationError
	switch {
	case err == nil:
	case errors.Is(err, jsonschema.ErrSchemaCreate):
		return err
	case errors.As(err, &invalid):
		return fmt.Errorf("invalid settings: %s", invalid)
	default:
		return fmt.Errorf("error occurred during schema validation: %s", err)
	}

	return nil
}

func loadComponentSchema(wc component.ComponentDefinition, localCache map[string]validatorSchemaCacheEntry) (*jsonschema.Schema, error) {
	if localCache != nil {
		key := componentSchemaCacheKey(wc)
		if entry, ok := localCache[key]; ok && entry.raw == wc.Component.Schema && entry.schema != nil {
			return entry.schema, nil
		}
		schema, err := jsonschema.Load([]byte(wc.Component.Schema))
		if err != nil {
			return nil, err
		}
		localCache[key] = validatorSchemaCacheEntry{
			raw:    wc.Component.Schema,
			schema: schema,
		}
		return schema, nil
	}
	return jsonschema.Load([]byte(wc.Component.Schema))
}

func componentSchemaCacheKey(wc component.ComponentDefinition) string {
	modelName := wc.ModelReference.Name
	modelVersion := wc.ModelReference.Model.Version
	if wc.Model != nil {
		modelName = wc.Model.Name
		modelVersion = wc.Model.Model.Version
	}
	return fmt.Sprintf("%s|%s|%s|%s|%s", wc.ID.String(), modelName, modelVersion, wc.Component.Kind, wc.Component.Version)
}
