package stages

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/meshery/meshery/server/models/pattern/core"
	"github.com/meshery/meshery/server/models/pattern/jsonschema"
	"github.com/meshery/meshery/server/models/pattern/resource/selector"
	mutils "github.com/meshery/meshkit/utils"
	"github.com/meshery/schemas/models/v1beta2/component"

	"gopkg.in/yaml.v2"
	k8sjson "k8s.io/apimachinery/pkg/util/json"
	k8syaml "sigs.k8s.io/yaml"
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
	val[path] = mutils.ConvertToJSONCompatible(updatedValue)
	return nil
}

// freeFormFormat is the format MeshKit gives a field that accepts any content
// (x-kubernetes-preserve-unknown-fields), so that the UI shows it as a text box.
const freeFormFormat = "textarea"

// hydrateFreeFormFields replaces the text of the free-form fields in the
// configuration with the object it describes, because Kubernetes expects an
// object there. Text that does not describe an object is kept as it is.
//
// It changes the configuration in place, for the stages that send it to the
// cluster; the text is not available to them anymore.
func hydrateFreeFormFields(schema string, configuration map[string]interface{}) {
	if !strings.Contains(schema, freeFormFormat) {
		return
	}
	var parsed map[string]interface{}
	// Reporting a broken schema is up to validateWorkload.
	if err := json.Unmarshal([]byte(schema), &parsed); err != nil {
		return
	}
	hydrateFreeFormValue(parsed, configuration)
}

// hydrateFreeFormValue follows properties, additionalProperties and items only.
// Kubernetes does not accept a CRD that has $ref, patternProperties or
// definitions, or x-kubernetes-preserve-unknown-fields inside allOf, anyOf,
// oneOf or not, so a free-form field cannot be behind any of these.
func hydrateFreeFormValue(schema map[string]interface{}, value interface{}) interface{} {
	switch v := value.(type) {
	case string:
		if schema["type"] != "string" || schema["format"] != freeFormFormat {
			return v
		}
		if object := parseFreeFormObject(v); object != nil {
			return object
		}
		return v
	case map[string]interface{}:
		properties, _ := schema["properties"].(map[string]interface{})
		additional, _ := schema["additionalProperties"].(map[string]interface{})
		for key, item := range v {
			itemSchema, ok := properties[key].(map[string]interface{})
			if !ok {
				itemSchema = additional
			}
			v[key] = hydrateFreeFormValue(itemSchema, item)
		}
	case []interface{}:
		itemSchema, _ := schema["items"].(map[string]interface{})
		for i, item := range v {
			v[i] = hydrateFreeFormValue(itemSchema, item)
		}
	}
	return value
}

// parseFreeFormObject returns the object that the text describes, or nil if the
// text is not exactly one YAML or JSON object. It reads the text as kubectl reads
// a manifest, so that a value means the same in both. A duplicate key is an
// error, because one of its values would be lost.
func parseFreeFormObject(text string) map[string]interface{} {
	documents := yaml.NewDecoder(strings.NewReader(text))
	var document interface{}
	if err := documents.Decode(&document); err != nil {
		return nil
	}
	if err := documents.Decode(&document); err != io.EOF {
		return nil
	}

	encoded, err := k8syaml.YAMLToJSONStrict([]byte(text))
	if err != nil {
		return nil
	}
	var object map[string]interface{}
	// Unlike encoding/json, this keeps integers exact.
	if err := k8sjson.Unmarshal(encoded, &object); err != nil {
		return nil
	}
	return object
}

func Validator(prov ServiceInfoProvider, act ServiceActionProvider, validate bool) ChainStageFunction {
	s := selector.New(act.GetRegistry())

	return func(data *Data, err error, next ChainStageNextFunction) {
		if err != nil {
			act.Terminate(err)
			return
		}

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
				if err := validateWorkload(component.Configuration, wc); err != nil {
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

			// This also runs when the design is not validated: "validate" only decides
			// about the check above, and the cluster needs the object either way. It has
			// to come after the check, because the schema says the field is a string.
			hydrateFreeFormFields(wc.Component.Schema, component.Configuration)

			// Store the corresponding definition
			data.DeclartionToDefinitionMapping[component.ID] = wc
		}

		if next != nil {
			next(data, nil)
		}
	}
}

func validateWorkload(comp map[string]interface{}, wc component.ComponentDefinition) error {
	// skip the validation if the component does not have a schema and has isAnnotation set to true.
	isAnnotation := wc.Metadata.IsAnnotation
	if wc.Component.Schema == "" && isAnnotation {
		return nil
	}
	schemaByt := []byte(wc.Component.Schema)

	// Create json settings
	jsonSettings, err := json.Marshal(comp)
	if err != nil {
		return fmt.Errorf("failed to generate schema from the PatternFile settings: %s", err)
	}

	// Validate the json against the schema
	err = jsonschema.ValidateBytes(context.TODO(), schemaByt, jsonSettings)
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
