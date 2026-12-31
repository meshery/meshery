package stages

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models/pattern/patterns"
	"github.com/meshery/meshery/server/models/pattern/planner"
	"github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/meshmodel/registry"
	"github.com/meshery/schemas/models/core"
	"github.com/meshery/schemas/models/v1beta1/category"
	"github.com/meshery/schemas/models/v1beta1/connection"
	"github.com/meshery/schemas/models/v1beta2/component"
	"github.com/meshery/schemas/models/v1beta2/model"
	componentv1beta3 "github.com/meshery/schemas/models/v1beta3/component"
	pattern "github.com/meshery/schemas/models/v1beta3/design"
)

// The tests below drive the whole deployment chain - Format, Filler, Validator,
// Provision - rather than the Provision stage on its own.
//
// "dependsOn" is not a first-class field of a design, so it survives decoding
// as an untyped entry that holds a []interface{} rather than a []string. A
// suite that constructs a design in memory and enters at Provision never sees
// the stage that has to cope with that, which is why these designs are built by
// decoding JSON, exactly as a design imported or loaded by Meshery Server is.

const (
	chainKind       = "Namespace"
	chainAPIVersion = "v1"
	chainModel      = "kubernetes"
	chainModelVer   = "v1.25.0"
)

// seedChainComponent registers the component definition that the design
// components below declare, so that the Validator stage resolves them and the
// chain reaches Provision.
func seedChainComponent(t *testing.T, reg *registry.RegistryManager) {
	t.Helper()

	seedChainComponentVersion(t, reg, chainModelVer)
}

// seedChainComponentVersion registers that definition under one version of its model.
func seedChainComponentVersion(t *testing.T, reg *registry.RegistryManager, modelVersion string) {
	t.Helper()

	seedChainComponentSchema(t, reg, modelVersion, `{"properties":{}}`)
}

// seedChainComponentSchema registers that definition with the given schema.
func seedChainComponentSchema(t *testing.T, reg *registry.RegistryManager, modelVersion, schema string) {
	t.Helper()

	enabled := componentv1beta3.Enabled
	comp := componentv1beta3.ComponentDefinition{
		DisplayName:   chainKind,
		SchemaVersion: "core.meshery.io/v1beta1",
		Status:        &enabled,
		Component: componentv1beta3.Component{
			Kind:    chainKind,
			Version: chainAPIVersion,
			Schema:  schema,
		},
		Model: &model.ModelDefinition{
			Name:          chainModel,
			DisplayName:   "Kubernetes",
			SchemaVersion: "models.meshery.io/v1beta1",
			Version:       modelVersion,
			Model:         model.Model{Version: modelVersion},
			Category:      category.CategoryDefinition{Name: "Orchestration"},
			Status:        model.Enabled,
		},
	}

	id, err := comp.GenerateID()
	if err != nil {
		t.Fatalf("failed to generate a component id: %v", err)
	}
	comp.ID = id

	registrant := connection.Connection{
		Name:    "chain-test-registrant",
		Kind:    chainModel,
		Type:    "platform",
		SubType: "orchestration",
		Status:  connection.ConnectionStatusConnected,
	}

	if _, _, err := reg.RegisterEntity(registry.RegistrantHostToV1beta3(registrant), &comp); err != nil {
		t.Fatalf("failed to register the component definition: %v", err)
	}
}

// chainComponent describes one component of a design the way it is written in a
// design document, before any decoding.
func chainComponent(displayName string, dependsOn ...string) map[string]interface{} {
	metadata := map[string]interface{}{}
	if len(dependsOn) > 0 {
		metadata["dependsOn"] = dependsOn
	}

	return map[string]interface{}{
		"id":            uuid.Must(uuid.NewV4()).String(),
		"displayName":   displayName,
		"configuration": map[string]interface{}{},
		"metadata":      metadata,
		"component": map[string]interface{}{
			"kind":    chainKind,
			"version": chainAPIVersion,
		},
		"model": map[string]interface{}{
			"name":  chainModel,
			"model": map[string]interface{}{"version": chainModelVer},
		},
	}
}

// chainComponentWithRawDependsOn describes a component whose "dependsOn" is
// written in some shape other than a list of names.
func chainComponentWithRawDependsOn(displayName string, dependsOn interface{}) map[string]interface{} {
	comp := chainComponent(displayName)
	comp["metadata"] = map[string]interface{}{"dependsOn": dependsOn}

	return comp
}

// decodeDesign encodes a design and decodes it back into a PatternFile, so that
// the chain is handed a design in the representation it really arrives in.
func decodeDesign(t *testing.T, components ...map[string]interface{}) *pattern.PatternFile {
	t.Helper()

	raw, err := json.Marshal(map[string]interface{}{
		"id":            uuid.Must(uuid.NewV4()).String(),
		"name":          "chain-test",
		"schemaVersion": "designs.meshery.io/v1beta1",
		"version":       "1.0.0",
		"components":    components,
	})
	if err != nil {
		t.Fatalf("failed to encode the design: %v", err)
	}

	design := &pattern.PatternFile{}
	if err := json.Unmarshal(raw, design); err != nil {
		t.Fatalf("failed to decode the design: %v", err)
	}

	for _, comp := range design.Components {
		if _, declared := comp.Metadata.AdditionalProperties["dependsOn"]; !declared {
			continue
		}

		// Guards the premise of these tests: a decoded design carries
		// "dependsOn" as a []interface{}. Should a schemas release start
		// decoding it as a []string, these tests would still pass while no
		// longer covering the shape the chain actually meets.
		if _, isStrings := comp.Metadata.AdditionalProperties["dependsOn"].([]string); isStrings {
			t.Fatalf("a decoded design carried \"dependsOn\" on %q as []string; these tests assume the untyped shape", comp.DisplayName)
		}
	}

	return design
}

// runChain runs the full deployment chain over a design and returns the outcome
// reported for each component, keyed by the component's display name.
func runChain(t *testing.T, act *stubActionProvider, components ...map[string]interface{}) (*pattern.PatternFile, map[string][]patterns.DeploymentMessagePerContext) {
	t.Helper()

	log, err := logger.New("chain-test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to build a logger: %v", err)
	}

	design := decodeDesign(t, components...)

	data := &Data{
		Pattern:                       design,
		DeclartionToDefinitionMapping: map[core.Uuid]component.ComponentDefinition{},
		Other:                         map[string]interface{}{},
	}

	CreateChain().
		Add(Format()).
		Add(Filler(true)).
		Add(Validator(&stubInfoProvider{}, act, false)).
		Add(Provision(&stubInfoProvider{}, act, log)).
		Process(data)

	reported := map[string][]patterns.DeploymentMessagePerContext{}

	data.Lock.Lock()
	defer data.Lock.Unlock()

	names := map[string]string{}
	for _, comp := range design.Components {
		names[comp.ID.String()] = comp.DisplayName
	}

	for key, value := range data.Other {
		id := key[:len(key)-len(ProvisionSuffixKey)]

		msgs, ok := value.([]patterns.DeploymentMessagePerContext)
		if !ok {
			t.Fatalf("data.Other[%q] holds %T, want []patterns.DeploymentMessagePerContext", key, value)
		}

		reported[names[id]] = msgs
	}

	return design, reported
}

func newChainActionProvider(t *testing.T) *stubActionProvider {
	t.Helper()

	act := newStubActionProvider(t)
	seedChainComponent(t, act.GetRegistry())

	return act
}

// A design that declares a dependency is deployed in dependency order when it
// is run through the whole chain, not only when the Provision stage is entered
// directly with a design assembled in memory.
func TestChainDeploysInDependencyOrder(t *testing.T) {
	act := newChainActionProvider(t)

	_, reported := runChain(t, act,
		chainComponent("alpha"),
		chainComponent("beta", "alpha"),
		chainComponent("gamma"),
	)

	if act.terminated != nil {
		t.Fatalf("the chain terminated with %v, want it to reach deployment", act.terminated)
	}

	order := act.order()
	if len(order) != 3 {
		t.Fatalf("dispatched %v, want all three components dispatched", order)
	}

	alpha, beta := -1, -1
	for i, name := range order {
		switch name {
		case "alpha":
			alpha = i
		case "beta":
			beta = i
		}
	}

	if alpha == -1 || beta == -1 {
		t.Fatalf("dispatched %v, want both \"alpha\" and \"beta\" dispatched", order)
	}

	if alpha > beta {
		t.Errorf("dispatched %v, want \"alpha\" before \"beta\": \"beta\" depends on it", order)
	}

	for _, name := range []string{"alpha", "beta", "gamma"} {
		if _, ok := reported[name]; !ok {
			t.Errorf("%q produced no deployment message", name)
		}
	}
}

// A reference inside "dependsOn" is resolved by the Filler stage, and the plan
// built afterwards orders on the resolved name.
//
// This is what makes the resolution durable rather than local to the Filler: an
// unresolved reference names no component of the design, so a plan built from
// one is rejected and nothing is deployed at all.
func TestChainResolvesReferencesInDependsOn(t *testing.T) {
	act := newChainActionProvider(t)

	_, _ = runChain(t, act,
		chainComponent("alpha"),
		chainComponent("beta", "$(#ref.components.0.displayName)"),
	)

	if act.terminated != nil {
		t.Fatalf("the chain terminated with %v, want the reference resolved to \"alpha\" and the design deployed", act.terminated)
	}

	order := act.order()
	if len(order) != 2 {
		t.Fatalf("dispatched %v, want both components dispatched", order)
	}

	if order[0] != "alpha" {
		t.Errorf("dispatched %v, want \"alpha\" first: \"beta\" depends on it through a reference", order)
	}
}

// A component whose declared dependency failed to apply is withheld, over the
// whole chain. This is the guarantee the deployment-engine documentation makes.
func TestChainWithholdsDependentsOfAFailedComponent(t *testing.T) {
	act := newChainActionProvider(t)
	act.applyFailures["alpha"] = true

	_, reported := runChain(t, act,
		chainComponent("alpha"),
		chainComponent("beta", "alpha"),
		chainComponent("gamma"),
	)

	if act.terminated != nil {
		t.Fatalf("the chain terminated with %v, want it to reach deployment", act.terminated)
	}

	order := act.order()
	if dispatched(order, "beta") {
		t.Errorf("dispatched %v, want \"beta\" withheld: \"alpha\" failed to apply", order)
	}

	if !dispatched(order, "gamma") {
		t.Errorf("dispatched %v, want \"gamma\" deployed: it declared no dependency on \"alpha\"", order)
	}

	withheld, ok := reported["beta"]
	if !ok {
		t.Fatal("\"beta\" produced no deployment message, want it reported as withheld")
	}

	if succeeded(withheld) {
		t.Error("\"beta\" was reported as successful, want it reported as withheld")
	}

	if !succeeded(reported["gamma"]) {
		t.Error("\"gamma\" was not reported as successful, want it unaffected by \"alpha\"")
	}
}

// A "dependsOn" written in a shape Meshery cannot read is reported as exactly
// that, carrying its own code all the way to where the chain terminates.
//
// The failure is not a reference that could not be resolved, and reporting it
// as one sends the user looking for a reference that was never there.
func TestChainReportsAMalformedDependsOnAsItsOwnError(t *testing.T) {
	act := newChainActionProvider(t)

	runChain(t, act,
		chainComponent("alpha"),
		chainComponentWithRawDependsOn("beta", "alpha"),
	)

	if order := act.order(); len(order) != 0 {
		t.Errorf("dispatched %v, want nothing deployed when the design cannot be read", order)
	}

	if got := errors.GetCode(act.terminated); got != planner.ErrInvalidDependencyCode {
		t.Errorf("the chain terminated with error code %s, want the malformed-dependency code %s", got, planner.ErrInvalidDependencyCode)
	}
}

// Every entry of a "dependsOn" list has to be a component name; a list holding
// something else is reported the same way.
func TestChainReportsANonStringDependsOnEntryAsItsOwnError(t *testing.T) {
	act := newChainActionProvider(t)

	runChain(t, act,
		chainComponent("alpha"),
		chainComponentWithRawDependsOn("beta", []interface{}{"alpha", 7}),
	)

	if got := errors.GetCode(act.terminated); got != planner.ErrInvalidDependencyCode {
		t.Errorf("the chain terminated with error code %s, want the malformed-dependency code %s", got, planner.ErrInvalidDependencyCode)
	}
}

// A design whose dependency names no component of it is rejected before
// anything is deployed, rather than being read as a reference that failed to
// resolve.
func TestChainRejectsAnUnresolvableDependency(t *testing.T) {
	act := newChainActionProvider(t)

	runChain(t, act,
		chainComponent("alpha"),
		chainComponent("beta", "nowhere"),
	)

	if order := act.order(); len(order) != 0 {
		t.Errorf("dispatched %v, want nothing deployed when the plan cannot be built", order)
	}

	if got := errors.GetCode(act.terminated); got != planner.ErrUnresolvedDependencyCode {
		t.Errorf("the chain terminated with error code %s, want the unresolvable-dependency code %s", got, planner.ErrUnresolvedDependencyCode)
	}
}

// A component that names its model only by reference is validated against the
// registry, and reaches deployment carrying the model found there.
func TestChainResolvesAMissingModelFromItsReference(t *testing.T) {
	act := newChainActionProvider(t)
	comp := chainComponent("alpha")
	delete(comp, "model")
	comp["modelReference"] = map[string]interface{}{
		"name":  chainModel,
		"model": map[string]interface{}{"version": chainModelVer},
	}

	design, reported := runChain(t, act, comp)

	if act.terminated != nil {
		t.Fatalf("the chain terminated with %v, want it to reach deployment", act.terminated)
	}
	if got := design.Components[0].Model; got == nil || got.Name != chainModel {
		t.Errorf("got model %+v, want %q from the registry", got, chainModel)
	}
	if !succeeded(reported["alpha"]) {
		t.Error("\"alpha\" was not reported as successful")
	}
}

// The model version a reference carries is resolved before the registry lookup,
// so the lookup selects that version rather than whichever one comes last.
func TestChainSelectsTheReferencedModelVersion(t *testing.T) {
	versions := []string{chainModelVer, "v1.26.0"}
	// Both versions are wanted in turn: a lookup that ignored the version would
	// return the same definition for each.
	for _, want := range versions {
		for name, declared := range map[string]string{
			"literal":  want,
			"variable": "$(#ref.components.0.configuration.modelVersion)",
		} {
			t.Run(name+" "+want, func(t *testing.T) {
				act := newStubActionProvider(t)
				for _, version := range versions {
					seedChainComponentVersion(t, act.GetRegistry(), version)
				}
				comp := chainComponent("alpha")
				delete(comp, "model")
				comp["configuration"] = map[string]interface{}{"modelVersion": want}
				comp["modelReference"] = map[string]interface{}{
					"name":  chainModel,
					"model": map[string]interface{}{"version": declared},
				}

				design, _ := runChain(t, act, comp)

				if act.terminated != nil {
					t.Fatalf("the chain terminated with %v, want it to reach deployment", act.terminated)
				}
				if got := design.Components[0].Model; got == nil || got.Model.Version != want {
					t.Errorf("got model %+v, want version %s", got, want)
				}
			})
		}
	}
}

// A component that carries its model is identified by it, whatever its model
// reference says.
func TestChainPrefersTheModelOverItsReference(t *testing.T) {
	act := newChainActionProvider(t)
	comp := chainComponent("alpha")
	comp["modelReference"] = map[string]interface{}{
		"name":  "unknown",
		"model": map[string]interface{}{"version": "$(#ref.nowhere)"},
	}

	design, _ := runChain(t, act, comp)

	if act.terminated != nil {
		t.Fatalf("the chain terminated with %v, want it to reach deployment", act.terminated)
	}
	if got := design.Components[0].Model; got.Name != chainModel || got.Model.Version != chainModelVer {
		t.Errorf("got model %s %s, want %s %s", got.Name, got.Model.Version, chainModel, chainModelVer)
	}
}

// A model reference that identifies nothing stops the chain with an error that
// says why.
func TestChainRejectsAnUnusableModelReference(t *testing.T) {
	tests := []struct {
		name      string
		reference map[string]interface{}
		want      string
	}{
		{"missing", nil, "model name is required"},
		{"unknown model", map[string]interface{}{"name": "unknown"}, "model: unknown"},
		{"unresolvable version", map[string]interface{}{
			"name":  chainModel,
			"model": map[string]interface{}{"version": "$(#ref.nowhere)"},
		}, "nowhere"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			act := newChainActionProvider(t)
			comp := chainComponent("alpha")
			delete(comp, "model")
			if tt.reference != nil {
				comp["modelReference"] = tt.reference
			}

			runChain(t, act, comp)

			if act.terminated == nil || !strings.Contains(act.terminated.Error(), tt.want) {
				t.Errorf("the chain terminated with %v, want an error mentioning %q", act.terminated, tt.want)
			}
			if order := act.order(); len(order) != 0 {
				t.Errorf("dispatched %v, want nothing deployed", order)
			}
		})
	}
}

// A model supplied by the registry is the component's own copy: it carries
// everything the definition does, and changing it leaves the definition alone.
func TestValidatorCopiesTheRegistryModel(t *testing.T) {
	act := newChainActionProvider(t)
	raw := chainComponent("alpha")
	delete(raw, "model")
	raw["modelReference"] = map[string]interface{}{"name": chainModel}
	design := decodeDesign(t, raw)
	comp := design.Components[0]
	data := &Data{
		Pattern:                       design,
		DeclartionToDefinitionMapping: map[core.Uuid]component.ComponentDefinition{},
	}

	Validator(&stubInfoProvider{}, act, false)(data, nil, nil)

	if act.terminated != nil {
		t.Fatalf("the Validator stage terminated with %v", act.terminated)
	}
	definition := data.DeclartionToDefinitionMapping[comp.ID]
	if !reflect.DeepEqual(comp.Model, definition.Model) {
		t.Errorf("got model %+v, want a copy of %+v", comp.Model, definition.Model)
	}

	comp.Model.Name = "changed"
	comp.Model.Model.Version = "changed"

	if definition.Model.Name != chainModel || definition.Model.Model.Version != chainModelVer {
		t.Errorf("the definition became %s %s, want it unchanged", definition.Model.Name, definition.Model.Model.Version)
	}
}

// The text of a free-form field becomes an object in the design itself, whether
// or not the design is validated. The schema says the field is a string, so a
// validated design is still checked with the text.
func TestValidatorConvertsFreeFormFieldsInPlace(t *testing.T) {
	const schema = `{"type":"object","properties":{"spec":{"type":"object","properties":{"values":{"type":"string","format":"textarea"}}}}}`

	for _, validate := range []bool{false, true} {
		t.Run(fmt.Sprintf("validate=%t", validate), func(t *testing.T) {
			act := newStubActionProvider(t)
			seedChainComponentSchema(t, act.GetRegistry(), chainModelVer, schema)
			raw := chainComponent("alpha")
			raw["configuration"] = map[string]interface{}{"spec": map[string]interface{}{"values": "a: b"}}
			design := decodeDesign(t, raw)
			data := &Data{
				Pattern:                       design,
				DeclartionToDefinitionMapping: map[core.Uuid]component.ComponentDefinition{},
			}

			Validator(&stubInfoProvider{}, act, validate)(data, nil, nil)

			if act.terminated != nil {
				t.Fatalf("the Validator stage terminated with %v", act.terminated)
			}
			want := map[string]interface{}{"values": map[string]interface{}{"a": "b"}}
			if got := design.Components[0].Configuration["spec"]; !reflect.DeepEqual(got, want) {
				t.Errorf("got spec %#v, want %#v", got, want)
			}
		})
	}
}

// A spec that is not an object is an error of the design, not a panic.
func TestHydrateComponentWithOriginalTypeRejectsANonObjectSpec(t *testing.T) {
	for kind := range specialComps {
		err := hydrateComponentWithOriginalType(kind, "not an object")
		if err == nil || err.Error() != "invalid spec provided for component: "+kind {
			t.Errorf("%s: got error %v, want the spec reported as invalid", kind, err)
		}
	}
}

func TestChainSkipsIgnoredComponents(t *testing.T) {
	for _, tt := range []struct {
		name, status string
		dependsOn    any
		want         []string
	}{
		{"ignored", "ignored", []string{"api"}, []string{"api"}},
		{"enabled", "enabled", []string{"api"}, []string{"api", "worker"}},
		{"invalid reference on an ignored component", "ignored", "not-a-list", []string{"api"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			act := newChainActionProvider(t)
			api := chainComponent("api")
			worker := chainComponentWithRawDependsOn("worker", tt.dependsOn)
			worker["status"] = tt.status
			runChain(t, act, api, worker)
			if got := act.order(); act.terminated != nil || !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("deployed %v, want %v, error %v", got, tt.want, act.terminated)
			}
			data := &Data{Pattern: decodeDesign(t, api, worker)}
			CreateChain().Add(Format()).Add(DryRun(&stubInfoProvider{}, act)).Process(data)
			if !reflect.DeepEqual(act.dryRun, tt.want) {
				t.Errorf("dry run included %v, want %v", act.dryRun, tt.want)
			}
		})
	}
}

func TestChainRejectsAnIgnoredDependency(t *testing.T) {
	act := newChainActionProvider(t)
	worker := chainComponent("worker")
	worker["status"] = "ignored"
	runChain(t, act, chainComponent("api", "worker"), worker)
	if act.terminated == nil || len(act.order()) != 0 {
		t.Errorf("expected an unresolved dependency, got %v and dispatched %v", act.terminated, act.order())
	}
}

// Undeploy dispatches only active components. An ignored component may never
// have been deployed by Meshery, and this path records no prior deployment, so
// switching a component to ignored does not remove an already running resource.
func TestUndeploySkipsIgnoredComponents(t *testing.T) {
	log, err := logger.New("chain-test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to build a logger: %v", err)
	}
	for _, tt := range []struct {
		status string
		want   []string
	}{
		{"ignored", []string{"api"}},
		{"enabled", []string{"api", "worker"}},
	} {
		t.Run(tt.status, func(t *testing.T) {
			act := newChainActionProvider(t)
			worker := chainComponent("worker")
			worker["status"] = tt.status
			data := &Data{
				Pattern:                       decodeDesign(t, chainComponent("api"), worker),
				DeclartionToDefinitionMapping: map[core.Uuid]component.ComponentDefinition{},
				Other:                         map[string]interface{}{},
			}
			undeploy := &stubInfoProvider{isDelete: true}
			CreateChain().
				Add(Format()).
				Add(Filler(true)).
				Add(Validator(undeploy, act, false)).
				Add(Provision(undeploy, act, log)).
				Process(data)
			got := act.order()
			sort.Strings(got)
			if act.terminated != nil || !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("undeployed %v, want %v, error %v", got, tt.want, act.terminated)
			}
		})
	}
}

func TestChainKeepsDeclaredPositionsPastIgnoredComponents(t *testing.T) {
	for _, tt := range []struct {
		name, ref string
		wantErr   bool
	}{
		{"active target after ignored component", "components.1.configuration.spec.port", false},
		{"ignored target", "components.0.configuration.spec.port", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			act := newChainActionProvider(t)
			a, b, c := chainComponent("a"), chainComponent("b"), chainComponent("c")
			a["status"] = "ignored"
			a["configuration"] = map[string]any{"bad": "$(#ref.components.9.displayName)"}
			b["configuration"] = map[string]any{"spec": map[string]any{"port": 222}}
			c["configuration"] = map[string]any{"spec": map[string]any{"port": 333, "targetPort": "$(#ref." + tt.ref + ")"}}
			design, reported := runChain(t, act, a, b, c)
			if tt.wantErr {
				if act.terminated == nil || !strings.Contains(act.terminated.Error(), tt.ref) || len(act.order()) != 0 {
					t.Fatalf("dispatched %v with error %v, want an unresolved reference to %s", act.order(), act.terminated, tt.ref)
				}
				return
			}
			if act.terminated != nil || len(reported) != 2 || len(design.Components) != 2 {
				t.Fatalf("dispatched %v with error %v, want b and c", act.order(), act.terminated)
			}
			spec, _ := design.Components[1].Configuration["spec"].(map[string]any)
			if got := spec["targetPort"]; got != "222" {
				t.Errorf("targetPort = %v, want b's port 222", got)
			}
		})
	}
}

// Without ignored components, dry run still reports per-component
// diagnostics even when a real deployment would have no valid plan.
func TestDryRunWithoutIgnoredComponents(t *testing.T) {
	for _, dependency := range []string{"ghost", "api"} {
		t.Run(dependency, func(t *testing.T) {
			act := newChainActionProvider(t)
			prov := &stubInfoProvider{}
			data := &Data{
				Pattern:                       decodeDesign(t, chainComponent("api", dependency), chainComponent("worker")),
				DeclartionToDefinitionMapping: map[core.Uuid]component.ComponentDefinition{},
			}
			CreateChain().Add(Format()).Add(FillerFor(prov, true)).
				Add(Validator(prov, act, false)).Add(DryRun(prov, act)).Process(data)
			if act.terminated != nil || !reflect.DeepEqual(act.dryRun, []string{"api", "worker"}) {
				t.Fatalf("dry run reached %v with error %v, want both components", act.dryRun, act.terminated)
			}
		})
	}
}

func TestDryRunChecksDependencies(t *testing.T) {
	for _, tt := range []struct {
		name, dependency  string
		isDelete, wantErr bool
	}{
		{"deploy needs the worker", "worker", false, true},
		{"undeploy leaves the worker alone", "worker", true, false},
		{"unknown dependency on deploy", "ghost", false, true},
		{"unknown dependency on undeploy", "ghost", true, true},
		{"cycle", "api", false, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			act := newChainActionProvider(t)
			prov := &stubInfoProvider{isDelete: tt.isDelete}
			worker := chainComponent("worker")
			worker["status"] = "ignored"
			data := &Data{
				Pattern:                       decodeDesign(t, chainComponent("api", tt.dependency), worker),
				DeclartionToDefinitionMapping: map[core.Uuid]component.ComponentDefinition{},
			}
			CreateChain().Add(Format()).Add(FillerFor(prov, true)).
				Add(Validator(prov, act, false)).Add(DryRun(prov, act)).Process(data)
			if tt.wantErr {
				if act.terminated == nil || len(act.dryRun) != 0 {
					t.Fatalf("dry run reached %v with error %v, want planning to fail", act.dryRun, act.terminated)
				}
				return
			}
			if act.terminated != nil || !reflect.DeepEqual(act.dryRun, []string{"api"}) {
				t.Fatalf("dry run reached %v with error %v, want only api", act.dryRun, act.terminated)
			}
		})
	}
}

func TestUndeployReadsIgnoredDeclaration(t *testing.T) {
	log, err := logger.New("chain-test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}
	prov := &stubInfoProvider{isDelete: true}
	act := newChainActionProvider(t)
	worker, api := chainComponent("worker"), chainComponent("api")
	worker["status"] = "ignored"
	worker["configuration"] = map[string]any{"spec": map[string]any{"target Port": 8080}, "unused": "$(#ref.nowhere)"}
	api["configuration"] = map[string]any{"spec": map[string]any{"targetPort": "$(#ref.components.0.configuration.spec.targetPort)"}}
	data := &Data{
		Pattern:                       decodeDesign(t, worker, api),
		DeclartionToDefinitionMapping: map[core.Uuid]component.ComponentDefinition{},
		Other:                         map[string]interface{}{},
	}
	CreateChain().Add(Format()).Add(FillerFor(prov, true)).
		Add(Validator(prov, act, false)).Add(Provision(prov, act, log)).Process(data)
	if got := act.order(); act.terminated != nil || !reflect.DeepEqual(got, []string{"api"}) {
		t.Fatalf("undeployed %v with error %v, want only api", got, act.terminated)
	}
	spec, _ := data.Pattern.Components[0].Configuration["spec"].(map[string]any)
	if got := spec["targetPort"]; got != "8080" {
		t.Errorf("targetPort = %v, want 8080", got)
	}
}

// An undeploy leaves ignored components in place, so a name that refers to one
// orders nothing. It must not stop the enabled components from being removed.
func TestUndeployDependencyOnIgnoredComponent(t *testing.T) {
	log, err := logger.New("chain-test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to build a logger: %v", err)
	}
	ignored := func(c map[string]interface{}) map[string]interface{} {
		c["status"] = "ignored"
		return c
	}
	for _, tt := range []struct {
		name       string
		components []map[string]interface{}
		want       []string
		wantErr    string
	}{
		{"unrelated ignored component", []map[string]interface{}{chainComponent("api"), ignored(chainComponent("worker", "another"))}, []string{"api"}, ""},
		{"ignored dependent", []map[string]interface{}{chainComponent("api"), ignored(chainComponent("worker", "api"))}, nil, "worker"},
		{"ignored dependent through a reference", []map[string]interface{}{chainComponent("api"), ignored(chainComponent("worker", "$(#ref.components.0.displayName)"))}, nil, "worker"},
		{"two ignored components", []map[string]interface{}{chainComponent("api"), ignored(chainComponent("worker", "cache")), ignored(chainComponent("cache"))}, []string{"api"}, ""},
		{"indirect dependency", []map[string]interface{}{chainComponent("api"), ignored(chainComponent("worker", "cache")), ignored(chainComponent("cache", "api"))}, nil, "cache"},
		{"enabled dependent", []map[string]interface{}{chainComponent("api", "worker"), ignored(chainComponent("worker"))}, []string{"api"}, ""},
		{"order among enabled components", []map[string]interface{}{chainComponent("db"), chainComponent("api", "db", "cache"), ignored(chainComponent("cache"))}, []string{"api", "db"}, ""},
		{"enabled and ignored share a name", []map[string]interface{}{chainComponent("api", "worker"), chainComponent("worker"), ignored(chainComponent("worker"))}, []string{"api", "worker"}, ""},
		{"unknown name", []map[string]interface{}{chainComponent("api", "ghost"), ignored(chainComponent("worker"))}, nil, "ghost"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			act := newChainActionProvider(t)
			data := &Data{
				Pattern:                       decodeDesign(t, tt.components...),
				DeclartionToDefinitionMapping: map[core.Uuid]component.ComponentDefinition{},
				Other:                         map[string]interface{}{},
			}
			undeploy := &stubInfoProvider{isDelete: true}
			CreateChain().
				Add(Format()).
				Add(FillerFor(undeploy, true)).
				Add(Validator(undeploy, act, false)).
				Add(Provision(undeploy, act, log)).
				Process(data)
			got := act.order()
			if tt.wantErr != "" {
				if act.terminated == nil || !strings.Contains(act.terminated.Error(), tt.wantErr) || len(got) != 0 {
					t.Fatalf("undeployed %v with error %v, want a dependency error naming %s", got, act.terminated, tt.wantErr)
				}
				return
			}
			if act.terminated != nil || !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("undeployed %v with error %v, want %v", got, act.terminated, tt.want)
			}
		})
	}
}

func TestDryRunProtectsIgnoredDependency(t *testing.T) {
	prov := &stubInfoProvider{isDelete: true}
	act := newChainActionProvider(t)
	worker := chainComponent("worker", "api")
	worker["status"] = "ignored"
	data := &Data{Pattern: decodeDesign(t, chainComponent("api"), worker), DeclartionToDefinitionMapping: map[core.Uuid]component.ComponentDefinition{}}
	CreateChain().Add(Format()).Add(FillerFor(prov, true)).Add(Validator(prov, act, false)).Add(DryRun(prov, act)).Process(data)
	if len(act.dryRun) != 0 || act.terminated == nil || !strings.Contains(act.terminated.Error(), "api") || !strings.Contains(act.terminated.Error(), "worker") {
		t.Fatalf("dry run reached %v with %v, want both names and no cluster requests", act.dryRun, act.terminated)
	}
}

// A design whose components omit IDs is rejected before any component is dispatched.
func TestChainRejectsComponentsWithMissingIDs(t *testing.T) {
	act := newChainActionProvider(t)

	compA := chainComponent("web-a")
	compB := chainComponent("web-b")
	compC := chainComponent("web-c")
	delete(compA, "id")
	delete(compB, "id")
	delete(compC, "id")

	runChain(t, act, compA, compB, compC)

	if order := act.order(); len(order) != 0 {
		t.Errorf("dispatched %v, want nothing deployed when components have no id", order)
	}

	if got := errors.GetCode(act.terminated); got != planner.ErrInvalidComponentIDCode {
		t.Errorf("the chain terminated with error code %s, want %s", got, planner.ErrInvalidComponentIDCode)
	}
}

// A design whose components share an ID is rejected before any component is dispatched.
func TestChainRejectsComponentsWithDuplicateIDs(t *testing.T) {
	act := newChainActionProvider(t)
	sharedID := uuid.Must(uuid.NewV4()).String()

	frontend := chainComponent("frontend")
	backend := chainComponent("backend")
	frontend["id"] = sharedID
	backend["id"] = sharedID

	runChain(t, act, frontend, backend)

	if order := act.order(); len(order) != 0 {
		t.Errorf("dispatched %v, want nothing deployed when components share an id", order)
	}

	if got := errors.GetCode(act.terminated); got != planner.ErrInvalidComponentIDCode {
		t.Errorf("the chain terminated with error code %s, want %s", got, planner.ErrInvalidComponentIDCode)
	}
}
