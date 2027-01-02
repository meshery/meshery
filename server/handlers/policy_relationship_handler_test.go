package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
	gopolicies "github.com/meshery/meshery/server/policies"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/events"
	policyv1beta1 "github.com/meshery/meshkit/models/meshmodel/core/v1beta1"
	"github.com/meshery/meshkit/models/meshmodel/registry"
	regv1beta1 "github.com/meshery/meshkit/models/meshmodel/registry/v1beta1"
	"github.com/meshery/schemas/models/core"
	relationshipv1alpha3 "github.com/meshery/schemas/models/v1alpha3/relationship"
	"github.com/meshery/schemas/models/v1beta1/capability"
	"github.com/meshery/schemas/models/v1beta1/category"
	"github.com/meshery/schemas/models/v1beta1/component"
	"github.com/meshery/schemas/models/v1beta1/connection"
	"github.com/meshery/schemas/models/v1beta1/model"
	"github.com/meshery/schemas/models/v1beta1/pattern"
	modelv1beta2 "github.com/meshery/schemas/models/v1beta2/model"
	"github.com/meshery/schemas/models/v1beta2/relationship"
	v1beta3comp "github.com/meshery/schemas/models/v1beta3/component"
	"github.com/sirupsen/logrus"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestRegistryManager(t *testing.T) (*registry.RegistryManager, *database.Handler) {
	t.Helper()
	db, err := database.New(database.Options{
		Filename: ":memory:",
		Engine:   "sqlite",
	})
	require.NoError(t, err, "failed to create in-memory database")
	rm, err := registry.NewRegistryManager(&db)
	require.NoError(t, err, "failed to create registry manager")
	return rm, &db
}

func TestRunRelationshipEvaluation_RecoversPanic(t *testing.T) {
	// Production regression: an unrecovered panic in this goroutine used
	// to crash the whole Meshery process, which manifested in CI as the
	// e2e suite cascading from one bad /relationships/evaluate call to
	// 120 ECONNREFUSEDs. Verify the panic is converted to an error sent
	// to the requesting client AND broadcast to coalesced followers.
	tracker := newEvaluationTracker()
	leader, _ := tracker.acquire("design-1")
	if !leader {
		t.Fatalf("expected leader on first acquire")
	}
	// A follower joins before the leader publishes.
	_, waitCh := tracker.acquire("design-1")

	respCh := make(chan pattern.EvaluationResponse, 1)
	errCh := make(chan error, 1)

	done := make(chan struct{})
	go func() {
		defer close(done)
		runRelationshipEvaluation(
			context.Background(),
			newTestLogger(t),
			tracker,
			"design-1",
			time.Second,
			func() (pattern.EvaluationResponse, error) {
				panic("synthetic engine explosion")
			},
			respCh,
			errCh,
		)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("goroutine did not return — recover path is broken")
	}

	select {
	case err := <-errCh:
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "panic during relationship evaluation")
		assert.Contains(t, err.Error(), "synthetic engine explosion")
	default:
		t.Fatal("leader did not receive an error on errCh after panic")
	}

	select {
	case res := <-waitCh:
		assert.Error(t, res.err, "follower must observe the panic as an error, not block forever")
		assert.Contains(t, res.err.Error(), "synthetic engine explosion")
	case <-time.After(time.Second):
		t.Fatal("follower never unblocked — coalesced clients would hang")
	}

	select {
	case resp := <-respCh:
		t.Fatalf("respCh should be empty on panic, got %+v", resp)
	default:
	}
}

func TestRunRelationshipEvaluation_PanicDoesNotDeadlock(t *testing.T) {
	// If the leader has already given up — typically via the surrounding
	// handler's request-cancellation case returning before this goroutine
	// finishes — the request handler is no longer reading errCh. Use
	// buffered channels with no reader, as the handler does, and trigger a
	// real panic so the recover path is what's actually under test (the
	// early ctx-cancellation guard short-circuits before eval() is called
	// and exercises a different path).
	tracker := newEvaluationTracker()
	tracker.acquire("design-2")

	respCh := make(chan pattern.EvaluationResponse, 1)
	errCh := make(chan error, 1)

	done := make(chan struct{})
	go func() {
		defer close(done)
		runRelationshipEvaluation(
			context.Background(),
			newTestLogger(t),
			tracker,
			"design-2",
			time.Second,
			func() (pattern.EvaluationResponse, error) {
				panic("synthetic engine explosion with no receiver")
			},
			respCh,
			errCh,
		)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("goroutine deadlocked on panic with no receiver")
	}
}

func TestRunRelationshipEvaluation_PassesThroughEvalError(t *testing.T) {
	// Non-panic eval errors must still flow through the same channels so
	// the existing happy-error path is unchanged by the recovery wrapper.
	tracker := newEvaluationTracker()
	tracker.acquire("design-3")

	respCh := make(chan pattern.EvaluationResponse, 1)
	errCh := make(chan error, 1)

	sentinel := errors.New("eval failed cleanly")

	go runRelationshipEvaluation(
		context.Background(),
		newTestLogger(t),
		tracker,
		"design-3",
		time.Second,
		func() (pattern.EvaluationResponse, error) {
			return pattern.EvaluationResponse{}, sentinel
		},
		respCh,
		errCh,
	)

	select {
	case err := <-errCh:
		assert.ErrorIs(t, err, sentinel)
	case <-time.After(2 * time.Second):
		t.Fatal("eval error never delivered")
	}
}

// seedTestComponent registers a v1beta3.ComponentDefinition into the given
// RegistryManager using the registry's own RegisterEntity API — no raw SQL.
// The returned component has Kind/Version matching the evalResp fixture so
// that ComponentFilter.Get finds it and returns the canonical registry type.
func seedTestComponent(t *testing.T, rm *registry.RegistryManager) {
	t.Helper()
	seedTestComponentOfKind(t, rm, "Job", "batch/v1")
}

func seedTestComponentOfKind(t *testing.T, rm *registry.RegistryManager, kind, apiVersion string) {
	t.Helper()
	conn := connection.Connection{
		Name:    "test-registrant",
		Kind:    "kubernetes",
		Type:    "platform",
		SubType: "orchestration",
		Status:  connection.ConnectionStatusConnected,
	}
	enabled := v1beta3comp.Enabled
	bgColor := "#123456"
	shape := core.Shape("round-rectangle")
	comp := v1beta3comp.ComponentDefinition{
		DisplayName:   kind,
		Metadata:      v1beta3comp.ComponentDefinition_Metadata{IsNamespaced: true},
		SchemaVersion: "core.meshery.io/v1beta1",
		Status:        &enabled,
		Component: v1beta3comp.Component{
			Kind:    kind,
			Version: apiVersion,
			Schema:  `{"properties":{}}`, // non-empty required by Create
		},
		Model: &modelv1beta2.ModelDefinition{
			Name:          "kubernetes",
			DisplayName:   "Kubernetes",
			SchemaVersion: "models.meshery.io/v1beta1",
			Version:       "v1.25.0",
			Model:         modelv1beta2.Model{Version: "v1.25.0"},
			Category:      category.CategoryDefinition{Name: "Orchestration"},
			Status:        modelv1beta2.Enabled,
		},
		Styles: &core.ComponentStyles{
			BackgroundColor: &bgColor,
			PrimaryColor:    "#123456",
			Shape:           &shape,
		},
	}
	id, err := comp.GenerateID()
	require.NoError(t, err)
	comp.ID = id
	_, _, err = rm.RegisterEntity(registry.RegistrantHostToV1beta3(conn), &comp)
	require.NoError(t, err, "seedTestComponentOfKind: RegisterEntity failed")
}

// Regression test for #18915: nil pointer dereference in processEvaluationResponse.
//
// Original root cause: ComponentFilter.Get (meshkit v1beta1 filter package)
// returns *v1beta3.ComponentDefinition, while this handler works with
// v1beta1 evaluation payloads. The conversion must be explicit so the handler
// neither panics nor treats valid registry-backed components as unknown.
//
// Real production panic (guard absent):
//
//	panic: runtime error: invalid memory address or nil pointer dereference
//	[signal SIGSEGV: segmentation violation code=0x2 addr=0x0 pc=0x107496bb0]
//
//	goroutine 10388 [running]:
//	github.com/meshery/meshery/server/handlers.processEvaluationResponse(...)
//		policy_relationship_handler.go:447 +0x410
//	github.com/meshery/meshery/server/handlers.(*Handler).EvaluateDesign(...)
//		policy_relationship_handler.go:351 +0x660
//	github.com/meshery/meshery/server/handlers.(*Handler).EvaluateRelationshipPolicy.func2()
//		policy_relationship_handler.go:581 +0xb8
func TestProcessEvaluationResponse_NilPointerGuard(t *testing.T) {
	t.Parallel()

	makeResp := func(displayName string) *pattern.EvaluationResponse {
		return &pattern.EvaluationResponse{
			Design: pattern.PatternFile{Version: "0.0.1"},
			Trace: pattern.Trace{
				ComponentsAdded: []component.ComponentDefinition{
					{Component: component.Component{Kind: "Job", Version: "batch/v1"}, DisplayName: displayName},
				},
			},
		}
	}

	t.Run("empty registry routes to unknownComponents", func(t *testing.T) {
		t.Parallel()
		// len(entities)==0 guard: registry has no match → unknownComponents, no panic.
		rm, _ := newTestRegistryManager(t)
		var got []*component.ComponentDefinition
		require.NotPanics(t, func() {
			got = processEvaluationResponse(rm, makeResp("test-job"))
		}, "must not panic when registry returns no entities")
		require.Len(t, got, 1)
		assert.Equal(t, "Job", got[0].Component.Kind)
	})

	t.Run("v1beta3 registry component hydrates v1beta1 evaluation response", func(t *testing.T) {
		t.Parallel()
		rm, _ := newTestRegistryManager(t)
		seedTestComponent(t, rm)
		id, err := uuid.NewV4()
		require.NoError(t, err)
		position := &struct {
			X float64 `json:"x" yaml:"x"`
			Y float64 `json:"y" yaml:"y"`
		}{X: 10, Y: 20}
		partial := &component.ComponentDefinition{
			ID:             id,
			Component:      component.Component{Kind: "Job", Version: "batch/v1"},
			DisplayName:    "test-job",
			ModelReference: model.ModelReference{Name: "kubernetes"},
			Styles:         &core.ComponentStyles{Position: position},
		}
		resp := &pattern.EvaluationResponse{
			Design: pattern.PatternFile{
				Version:    "0.0.1",
				Components: []*component.ComponentDefinition{partial},
			},
			Trace: pattern.Trace{
				ComponentsAdded: []component.ComponentDefinition{*partial},
			},
			Actions: []pattern.Action{
				{
					Op: "add_component",
					Value: map[string]interface{}{
						"item": map[string]interface{}{
							"id": id.String(),
						},
					},
				},
			},
		}
		var got []*component.ComponentDefinition
		require.NotPanics(t, func() {
			got = processEvaluationResponse(rm, resp)
		}, "must not panic when registry returns canonical v1beta3 components")
		require.Empty(t, got)
		require.Len(t, resp.Design.Components, 1)
		require.NotNil(t, resp.Design.Components[0].Styles)
		require.NotNil(t, resp.Design.Components[0].Styles.BackgroundColor)
		assert.Equal(t, "#123456", *resp.Design.Components[0].Styles.BackgroundColor)
		require.NotNil(t, resp.Design.Components[0].Styles.Position)
		assert.Equal(t, float64(10), resp.Design.Components[0].Styles.Position.X)
		assert.Equal(t, float64(20), resp.Design.Components[0].Styles.Position.Y)
		require.Len(t, resp.Actions, 1)
		item, ok := resp.Actions[0].Value["item"].(map[string]interface{})
		require.True(t, ok)
		styles, ok := item["styles"].(map[string]interface{})
		require.True(t, ok)
		assert.Equal(t, "#123456", styles["background-color"])
	})

	t.Run("explicit DisplayName is preserved on unknown component", func(t *testing.T) {
		t.Parallel()
		// When the registry has no match (empty), the component is routed to
		// unknownComponents. The original DisplayName on the eval-trace entry
		// must be preserved so callers can identify the component.
		rm, _ := newTestRegistryManager(t)
		var got []*component.ComponentDefinition
		require.NotPanics(t, func() {
			got = processEvaluationResponse(rm, makeResp("my-custom-job"))
		})
		require.Len(t, got, 1)
		assert.Equal(t, "my-custom-job", got[0].DisplayName)
		assert.Equal(t, "Job", got[0].Component.Kind)
	})

	t.Run("IsAnnotation metadata is copied to hydrated component", func(t *testing.T) {
		t.Parallel()
		// Annotation flag on the eval-trace entry must propagate to the registry
		// component after hydration (line: _component.Metadata.IsAnnotation = _c.Metadata.IsAnnotation).
		// With an empty registry the component is unknown, but the metadata copy
		// code path is reachable once the guard passes — documented here.
		rm, _ := newTestRegistryManager(t)
		resp := &pattern.EvaluationResponse{
			Design: pattern.PatternFile{Version: "0.0.1"},
			Trace: pattern.Trace{
				ComponentsAdded: []component.ComponentDefinition{
					{
						Component:   component.Component{Kind: "Job", Version: "batch/v1"},
						DisplayName: "annotation-job",
						Metadata:    component.ComponentDefinition_Metadata{IsAnnotation: true},
					},
				},
			},
		}
		var got []*component.ComponentDefinition
		require.NotPanics(t, func() {
			got = processEvaluationResponse(rm, resp)
		})
		require.Len(t, got, 1)
		assert.True(t, got[0].Metadata.IsAnnotation)
	})
}

// seedNamespaceComponent registers a second styled component (Namespace)
// alongside the Job from seedTestComponent so multi-component hydration
// scenarios have two distinct kinds with two distinct styles to
// disambiguate. Reuses the same connection/model identity as
// seedTestComponent (kubernetes v1.25.0) to keep the model_dbs row
// shared — RegisterEntity rejects two components claiming the same
// generated model ID via separate registrations otherwise.
func seedNamespaceComponent(t *testing.T, rm *registry.RegistryManager) {
	t.Helper()
	seedKubernetesComponent(t, rm, "Namespace")
}

// seedKubernetesComponent registers a component of the given kind under the kubernetes model.
func seedKubernetesComponent(t *testing.T, rm *registry.RegistryManager, kind string) {
	t.Helper()
	conn := connection.Connection{
		Name:    "test-registrant",
		Kind:    "kubernetes",
		Type:    "platform",
		SubType: "orchestration",
		Status:  connection.ConnectionStatusConnected,
	}
	enabled := v1beta3comp.Enabled
	bgColor := "#326CE5"
	primary := "#326CE5"
	shape := core.Shape("rectangle")
	comp := v1beta3comp.ComponentDefinition{
		DisplayName:   kind,
		SchemaVersion: "core.meshery.io/v1beta1",
		Status:        &enabled,
		Component: v1beta3comp.Component{
			Kind:    kind,
			Version: "v1",
			Schema:  `{"properties":{}}`,
		},
		Model: &modelv1beta2.ModelDefinition{
			Name:          "kubernetes",
			DisplayName:   "Kubernetes",
			SchemaVersion: "models.meshery.io/v1beta1",
			Version:       "v1.25.0",
			Model:         modelv1beta2.Model{Version: "v1.25.0"},
			Category:      category.CategoryDefinition{Name: "Orchestration"},
			Status:        modelv1beta2.Enabled,
		},
		Styles: &core.ComponentStyles{
			BackgroundColor: &bgColor,
			PrimaryColor:    primary,
			Shape:           &shape,
		},
	}
	id, err := comp.GenerateID()
	require.NoError(t, err)
	comp.ID = id
	_, _, err = rm.RegisterEntity(registry.RegistrantHostToV1beta3(conn), &comp)
	require.NoError(t, err, "seedKubernetesComponent: RegisterEntity failed")
}

// Per-instance preservation invariant: when the evaluator adds a new
// component (e.g. Namespace auto-added for a Pod), the user's custom
// styling on EXISTING design components (e.g. a Pod whose color the user
// changed from green to red) must not be overwritten. Hydration is for
// new components only — existing components flow through unmodified.
//
// This is the contract that lets users customize node appearance without
// losing those customizations every time the evaluator runs (and the
// evaluator runs after almost every UI mutation: ADD_COMPONENT,
// UPDATE_CONFIGURATION, MERGE_DESIGN, …).
//
// Regression guard: a future "improvement" that loops over
// Design.Components and applies registry styles to all of them — rather
// than only to Trace.ComponentsAdded — would silently destroy every
// per-instance customization in the design. This test fails fast if that
// happens.
func TestProcessEvaluationResponse_PreservesUserCustomizationsOnExistingComponents(t *testing.T) {
	t.Parallel()

	rm, _ := newTestRegistryManager(t)
	seedTestComponent(t, rm)      // Job, registry BackgroundColor "#123456"
	seedNamespaceComponent(t, rm) // Namespace, registry BackgroundColor "#326CE5"

	existingPodID, err := uuid.NewV4()
	require.NoError(t, err)
	addedNamespaceID, err := uuid.NewV4()
	require.NoError(t, err)

	// User customization on the existing component: red background. The
	// registry's default for "Job" is "#123456"; if hydration accidentally
	// touched existing components it would overwrite this with "#123456".
	userBg := "#FF0000"
	existingPod := &component.ComponentDefinition{
		ID:          existingPodID,
		Component:   component.Component{Kind: "Job", Version: "batch/v1"},
		DisplayName: "user-customized-job",
		Styles:      &core.ComponentStyles{BackgroundColor: &userBg},
	}

	// New component the evaluator just added — bare, no styles.
	addedNamespace := &component.ComponentDefinition{
		ID:             addedNamespaceID,
		Component:      component.Component{Kind: "Namespace", Version: "v1"},
		DisplayName:    "default",
		ModelReference: model.ModelReference{Name: "kubernetes"},
	}

	resp := &pattern.EvaluationResponse{
		Design: pattern.PatternFile{
			Version:    "0.0.1",
			Components: []*component.ComponentDefinition{existingPod, addedNamespace},
		},
		Trace: pattern.Trace{
			ComponentsAdded: []component.ComponentDefinition{*addedNamespace},
		},
	}

	got := processEvaluationResponse(rm, resp)
	require.Empty(t, got, "Namespace must hydrate from registry, not strand into unknownComponents")

	require.Len(t, resp.Design.Components, 2)
	var hydratedPod, hydratedNs *component.ComponentDefinition
	for _, c := range resp.Design.Components {
		switch c.ID {
		case existingPodID:
			hydratedPod = c
		case addedNamespaceID:
			hydratedNs = c
		}
	}
	require.NotNil(t, hydratedPod, "existing user-customized component must remain in design")
	require.NotNil(t, hydratedNs, "evaluator-added component must be present in design")

	// Invariant 1: existing user customization survives unmodified.
	require.NotNil(t, hydratedPod.Styles)
	require.NotNil(t, hydratedPod.Styles.BackgroundColor)
	assert.Equal(t, "#FF0000", *hydratedPod.Styles.BackgroundColor,
		"user-customized BackgroundColor must not be overwritten by hydration")
	assert.Equal(t, "user-customized-job", string(hydratedPod.DisplayName),
		"user-set DisplayName must not be overwritten by hydration")

	// Invariant 2: newly-added component is hydrated from the registry.
	require.NotNil(t, hydratedNs.Styles, "new component must have registry styles after hydration")
	require.NotNil(t, hydratedNs.Styles.BackgroundColor)
	assert.Equal(t, "#326CE5", *hydratedNs.Styles.BackgroundColor,
		"new component must carry the registry's BackgroundColor")
}

// Multi-component hydration: the evaluator may add several components
// in a single pass (e.g. a Pod referencing both a missing Namespace and
// a missing ServiceAccount). Each must hydrate to its own registry-defined
// styles, and the registry-cache reuse across the loop must not bleed
// styles from one kind into another.
//
// Regression guard for any future change that breaks the per-iteration
// filter construction, the registry-cache scoping, or the ID-match
// loop in the design-component swap.
func TestProcessEvaluationResponse_HydratesMultipleAddedComponents(t *testing.T) {
	t.Parallel()

	rm, _ := newTestRegistryManager(t)
	seedTestComponent(t, rm)      // Job → BackgroundColor "#123456"
	seedNamespaceComponent(t, rm) // Namespace → BackgroundColor "#326CE5"

	jobID, err := uuid.NewV4()
	require.NoError(t, err)
	nsID, err := uuid.NewV4()
	require.NoError(t, err)

	bareJob := &component.ComponentDefinition{
		ID:             jobID,
		Component:      component.Component{Kind: "Job", Version: "batch/v1"},
		DisplayName:    "auto-job",
		ModelReference: model.ModelReference{Name: "kubernetes"},
	}
	bareNs := &component.ComponentDefinition{
		ID:             nsID,
		Component:      component.Component{Kind: "Namespace", Version: "v1"},
		DisplayName:    "auto-ns",
		ModelReference: model.ModelReference{Name: "kubernetes"},
	}

	resp := &pattern.EvaluationResponse{
		Design: pattern.PatternFile{
			Version:    "0.0.1",
			Components: []*component.ComponentDefinition{bareJob, bareNs},
		},
		Trace: pattern.Trace{
			ComponentsAdded: []component.ComponentDefinition{*bareJob, *bareNs},
		},
	}

	got := processEvaluationResponse(rm, resp)
	require.Empty(t, got, "all known kinds must hydrate; nothing should fall to unknownComponents")
	require.Len(t, resp.Design.Components, 2)

	byID := map[core.Uuid]*component.ComponentDefinition{}
	for _, c := range resp.Design.Components {
		byID[c.ID] = c
	}

	// Each kind hydrates to ITS OWN registry colour — no cross-bleed
	// from registry-cache reuse.
	require.NotNil(t, byID[jobID].Styles)
	require.NotNil(t, byID[jobID].Styles.BackgroundColor)
	assert.Equal(t, "#123456", *byID[jobID].Styles.BackgroundColor, "Job must hydrate to its own colour")

	require.NotNil(t, byID[nsID].Styles)
	require.NotNil(t, byID[nsID].Styles.BackgroundColor)
	assert.Equal(t, "#326CE5", *byID[nsID].Styles.BackgroundColor, "Namespace must hydrate to its own colour")
}

func TestParseRelationshipToAlias(t *testing.T) {
	fromID := uuid.Must(uuid.NewV4())
	toID := uuid.Must(uuid.NewV4())
	relID := uuid.Must(uuid.NewV4())

	tests := []struct {
		name   string
		input  relationship.RelationshipDefinition
		wantOk bool
	}{
		{
			name: "wrong subtype returns false",
			input: relationship.RelationshipDefinition{
				SubType: "not-alias",
			},
			wantOk: false,
		},
		{
			name: "nil Selectors returns false",
			input: relationship.RelationshipDefinition{
				SubType:   RELATIONSHIP_SUBTYPE_ALIAS,
				Selectors: nil,
			},
			wantOk: false,
		},
		{
			name: "empty Selectors returns false",
			input: relationship.RelationshipDefinition{
				SubType:   RELATIONSHIP_SUBTYPE_ALIAS,
				Selectors: &relationship.SelectorSet{},
			},
			wantOk: false,
		},
		{
			name: "empty From set returns false",
			input: func() relationship.RelationshipDefinition {
				ss := relationship.SelectorSet{
					{
						Allow: relationship.Selector{
							From: []relationship.SelectorItem{},
							To:   []relationship.SelectorItem{{ID: &toID}},
						},
					},
				}
				return relationship.RelationshipDefinition{
					SubType:   RELATIONSHIP_SUBTYPE_ALIAS,
					Selectors: &ss,
				}
			}(),
			wantOk: false,
		},
		{
			name: "empty To set returns false",
			input: func() relationship.RelationshipDefinition {
				ss := relationship.SelectorSet{
					{
						Allow: relationship.Selector{
							From: []relationship.SelectorItem{{ID: &fromID}},
							To:   []relationship.SelectorItem{},
						},
					},
				}
				return relationship.RelationshipDefinition{
					SubType:   RELATIONSHIP_SUBTYPE_ALIAS,
					Selectors: &ss,
				}
			}(),
			wantOk: false,
		},
		{
			name: "nil Patch returns false",
			input: func() relationship.RelationshipDefinition {
				ss := relationship.SelectorSet{
					{
						Allow: relationship.Selector{
							From: []relationship.SelectorItem{{ID: &fromID, RelationshipDefinitionSelectorsPatch: nil}},
							To:   []relationship.SelectorItem{{ID: &toID}},
						},
					},
				}
				return relationship.RelationshipDefinition{
					SubType:   RELATIONSHIP_SUBTYPE_ALIAS,
					Selectors: &ss,
				}
			}(),
			wantOk: false,
		},
		{
			name: "nil MutatedRef returns false",
			input: func() relationship.RelationshipDefinition {
				ss := relationship.SelectorSet{
					{
						Allow: relationship.Selector{
							From: []relationship.SelectorItem{
								{
									ID: &fromID,
									RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
										MutatedRef: nil,
									},
								},
							},
							To: []relationship.SelectorItem{{ID: &toID}},
						},
					},
				}
				return relationship.RelationshipDefinition{
					SubType:   RELATIONSHIP_SUBTYPE_ALIAS,
					Selectors: &ss,
				}
			}(),
			wantOk: false,
		},
		{
			name: "empty MutatedRef returns false",
			input: func() relationship.RelationshipDefinition {
				emptyRefs := [][]string{}
				ss := relationship.SelectorSet{
					{
						Allow: relationship.Selector{
							From: []relationship.SelectorItem{
								{
									ID: &fromID,
									RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
										MutatedRef: &emptyRefs,
									},
								},
							},
							To: []relationship.SelectorItem{{ID: &toID}},
						},
					},
				}
				return relationship.RelationshipDefinition{
					SubType:   RELATIONSHIP_SUBTYPE_ALIAS,
					Selectors: &ss,
				}
			}(),
			wantOk: false,
		},
		{
			name: "nil to.ID returns false",
			input: func() relationship.RelationshipDefinition {
				refs := [][]string{{"configuration", "spec", "containers"}}
				ss := relationship.SelectorSet{
					{
						Allow: relationship.Selector{
							From: []relationship.SelectorItem{
								{
									ID: &fromID,
									RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
										MutatedRef: &refs,
									},
								},
							},
							To: []relationship.SelectorItem{{ID: nil}},
						},
					},
				}
				return relationship.RelationshipDefinition{
					SubType:   RELATIONSHIP_SUBTYPE_ALIAS,
					Selectors: &ss,
				}
			}(),
			wantOk: false,
		},
		{
			name: "nil from.ID returns false",
			input: func() relationship.RelationshipDefinition {
				refs := [][]string{{"configuration", "spec", "containers"}}
				ss := relationship.SelectorSet{
					{
						Allow: relationship.Selector{
							From: []relationship.SelectorItem{
								{
									ID: nil,
									RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
										MutatedRef: &refs,
									},
								},
							},
							To: []relationship.SelectorItem{{ID: &toID}},
						},
					},
				}
				return relationship.RelationshipDefinition{
					SubType:   RELATIONSHIP_SUBTYPE_ALIAS,
					Selectors: &ss,
				}
			}(),
			wantOk: false,
		},
		{
			name: "valid alias relationship returns true",
			input: func() relationship.RelationshipDefinition {
				refs := [][]string{{"configuration", "spec", "containers"}}
				ss := relationship.SelectorSet{
					{
						Allow: relationship.Selector{
							From: []relationship.SelectorItem{
								{
									ID: &fromID,
									RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
										MutatedRef: &refs,
									},
								},
							},
							To: []relationship.SelectorItem{{ID: &toID}},
						},
					},
				}
				rd := relationship.RelationshipDefinition{
					SubType:   RELATIONSHIP_SUBTYPE_ALIAS,
					Selectors: &ss,
				}
				rd.ID = relID
				return rd
			}(),
			wantOk: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			alias, ok := parseRelationshipToAlias(tt.input)
			assert.Equal(t, tt.wantOk, ok, "parseRelationshipToAlias() ok mismatch")

			if tt.wantOk {
				assert.Equal(t, toID, alias.ImmediateParentId, "ImmediateParentId should match to.ID")
				assert.Equal(t, fromID, alias.AliasComponentId, "AliasComponentId should match from.ID")
				assert.Equal(t, relID, alias.RelationshipId, "RelationshipId should match the relationship's Id")
				assert.Equal(t, []string{"configuration", "spec", "containers"}, alias.ImmediateRefFieldPath, "ImmediateRefFieldPath should match first mutatedRef entry")
			}
		})
	}
}

// TestBuildPolicyEvaluationEventMetadata_UsesCanonicalCamelCaseKeys pins
// the canonical camelCase keys emitted into event_trackers.metadata on the
// relationship-evaluation success event, and that the event carries the
// design's identity and an evaluation summary - never the design, its trace
// or the raw evaluation response (#22764).
func TestBuildPolicyEvaluationEventMetadata_UsesCanonicalCamelCaseKeys(t *testing.T) {
	now := time.Now()
	designID := uuid.Must(uuid.NewV4())
	resp := pattern.EvaluationResponse{
		Design: pattern.PatternFile{
			ID:      designID,
			Name:    "evaluated-design",
			Version: "1.2.3",
			Components: []*component.ComponentDefinition{
				{DisplayName: "must-not-leak"},
			},
		},
		Actions: []pattern.Action{
			{Op: gopolicies.AddRelationshipOp},
			{Op: gopolicies.AddRelationshipOp},
			{Op: gopolicies.DeleteRelationshipOp},
			{Op: gopolicies.UpdateRelationshipOp},
			{Op: gopolicies.UpdateRelationshipOp},
			{Op: gopolicies.UpdateRelationshipOp},
			{Op: gopolicies.AddComponentOp},
		},
		Trace: pattern.Trace{
			PolicyActions: []string{"must-not-leak"},
		},
		Timestamp: &now,
	}

	metadata := buildPolicyEvaluationEventMetadata(resp, "http://meshery.test", 1500*time.Millisecond)

	for _, key := range []string{
		"historyTitle", "evaluatedAt", "relationshipsAdded", "relationshipsRemoved",
		"relationshipsUpdated", "evaluationStatus", "evaluationDurationMs",
		"designId", "designName", "designVersion", "designLink",
	} {
		require.Contains(t, metadata, key)
	}

	// Legacy snake_case keys MUST NOT be present.
	require.NotContains(t, metadata, "history_title")
	require.NotContains(t, metadata, "evaluation_response")
	require.NotContains(t, metadata, "evaluated_at")
	assertNoBannedDesignEventMetadataKeys(t, metadata)
	assertMetadataExcludes(t, metadata, "must-not-leak")

	// Spot-check that historyTitle reflects the action count + version
	// so future contributors don't repurpose the helper without keeping
	// the user-visible label coherent.
	assert.Contains(t, metadata["historyTitle"], "7 changes")
	assert.Contains(t, metadata["historyTitle"], "1.2.3")
	assert.Equal(t, now, metadata["evaluatedAt"])
	assert.Equal(t, 2, metadata["relationshipsAdded"])
	assert.Equal(t, 1, metadata["relationshipsRemoved"])
	assert.Equal(t, 3, metadata["relationshipsUpdated"])
	assert.Equal(t, "completed", metadata["evaluationStatus"])
	assert.Equal(t, int64(1500), metadata["evaluationDurationMs"])
	assert.Equal(t, designID, metadata["designId"])
	assert.Equal(t, "evaluated-design", metadata["designName"])
	assert.Equal(t, "1.2.3", metadata["designVersion"])
	assert.Equal(t, "http://meshery.test/extension/meshmap?mode=design&design="+designID.String(), metadata["designLink"])
}

// TestBuildPolicyEvaluationEventMetadata_NilTimestamp pins that a response
// without a timestamp no longer panics and simply omits evaluatedAt, and that
// an empty design version is omitted.
func TestBuildPolicyEvaluationEventMetadata_NilTimestamp(t *testing.T) {
	var metadata map[string]interface{}
	require.NotPanics(t, func() {
		metadata = buildPolicyEvaluationEventMetadata(pattern.EvaluationResponse{}, "", 0)
	})
	assert.NotContains(t, metadata, "evaluatedAt")
	assert.NotContains(t, metadata, "designVersion")
	assert.Equal(t, 0, metadata["relationshipsAdded"])
}

func seedAnnotationComponent(t *testing.T, rm *registry.RegistryManager) {
	t.Helper()
	conn := connection.Connection{
		Name:    "test-registrant",
		Kind:    "meshery",
		Type:    "core",
		SubType: "whiteboard",
		Status:  connection.ConnectionStatusConnected,
	}
	enabled := v1beta3comp.Enabled
	comp := v1beta3comp.ComponentDefinition{
		DisplayName:   "Comment",
		SchemaVersion: "core.meshery.io/v1beta1",
		Status:        &enabled,
		Component: v1beta3comp.Component{
			Kind:    "Comment",
			Version: "v1.0.0",
			Schema:  `{"properties":{}}`,
		},
		Model: &modelv1beta2.ModelDefinition{
			Name:          "meshery-core",
			DisplayName:   "Meshery Core",
			SchemaVersion: "models.meshery.io/v1beta1",
			Version:       "v1.0.0",
			Model:         modelv1beta2.Model{Version: "v1.0.0"},
			Category:      category.CategoryDefinition{Name: "Core"},
			Status:        modelv1beta2.Enabled,
		},
		Metadata: v1beta3comp.ComponentDefinition_Metadata{
			IsAnnotation: true,
		},
	}
	id, err := comp.GenerateID()
	require.NoError(t, err)
	comp.ID = id
	_, _, err = rm.RegisterEntity(registry.RegistrantHostToV1beta3(conn), &comp)
	require.NoError(t, err, "seedAnnotationComponent: RegisterEntity failed")
}

// TestProcessEvaluationResponse_PreservesRegistryAnnotationClassification tests that
// component hydration preserves the authoritative IsAnnotation classification from the registry
// in both directions:
// 1. Workload components (registry IsAnnotation=false) retain IsAnnotation=false even if synthesized without annotation flag.
// 2. Genuine annotation components (registry IsAnnotation=true) retain IsAnnotation=true even if synthesized without annotation flag.
func TestProcessEvaluationResponse_PreservesRegistryAnnotationClassification(t *testing.T) {
	t.Parallel()

	rm, _ := newTestRegistryManager(t)
	seedTestComponent(t, rm)       // Job -> Metadata.IsAnnotation = false
	seedAnnotationComponent(t, rm) // Comment -> Metadata.IsAnnotation = true

	jobID, err := uuid.NewV4()
	require.NoError(t, err)
	commentID, err := uuid.NewV4()
	require.NoError(t, err)

	// Synthesized workload component with IsAnnotation: false
	bareJob := &component.ComponentDefinition{
		ID:             jobID,
		Component:      component.Component{Kind: "Job", Version: "batch/v1"},
		DisplayName:    "spec.template.spec.containers.0",
		ModelReference: model.ModelReference{Name: "kubernetes"},
		Metadata:       component.ComponentDefinition_Metadata{IsAnnotation: false},
	}

	// Synthesized annotation component with IsAnnotation: false (simulating synthesized component without explicit annotation flag)
	bareComment := &component.ComponentDefinition{
		ID:             commentID,
		Component:      component.Component{Kind: "Comment", Version: "v1.0.0"},
		DisplayName:    "user-note",
		ModelReference: model.ModelReference{Name: "meshery-core"},
		Metadata:       component.ComponentDefinition_Metadata{IsAnnotation: false},
	}

	resp := &pattern.EvaluationResponse{
		Design: pattern.PatternFile{
			Version:    "0.0.1",
			Components: []*component.ComponentDefinition{bareJob, bareComment},
		},
		Trace: pattern.Trace{
			ComponentsAdded: []component.ComponentDefinition{*bareJob, *bareComment},
		},
	}

	got := processEvaluationResponse(rm, resp)
	require.Empty(t, got)
	require.Len(t, resp.Design.Components, 2)

	byID := map[core.Uuid]*component.ComponentDefinition{}
	for _, c := range resp.Design.Components {
		byID[c.ID] = c
	}

	// 1. Workload component Job must preserve IsAnnotation=false from registry
	assert.False(t, byID[jobID].Metadata.IsAnnotation, "Workload component Job must preserve IsAnnotation=false from registry")

	// 2. Genuine annotation component Comment must preserve IsAnnotation=true from registry
	assert.True(t, byID[commentID].Metadata.IsAnnotation, "Annotation component Comment must preserve IsAnnotation=true from registry")
}

func seedTestPolicies(t *testing.T, rm *registry.RegistryManager) {
	t.Helper()

	conn := connection.Connection{
		Name:    "test-policy-registrant",
		Kind:    "kubernetes",
		Type:    "platform",
		SubType: "orchestration",
		Status:  connection.ConnectionStatusConnected,
	}

	host := registry.RegistrantHostToV1beta3(conn)

	for _, version := range []string{"v1", "v2"} {
		policy := policyv1beta1.PolicyDefinition{
			Kind:    "TestPolicy",
			Version: version,
			Model: modelv1beta2.ModelDefinition{
				Name:          "test-policy-model",
				DisplayName:   "Test Policy Model",
				SchemaVersion: "models.meshery.io/v1beta1",
				Version:       "1.0.0",
				Model:         modelv1beta2.Model{Version: "1.0.0"},
				Category:      category.CategoryDefinition{Name: "Orchestration"},
				Status:        modelv1beta2.Enabled,
			},
		}

		_, _, err := rm.RegisterEntity(host, &policy)
		require.NoError(t, err, "failed to register test policy")
	}
}

func TestGetAllMeshmodelPoliciesPagination(t *testing.T) {
	tests := []struct {
		name    string
		handler func(*Handler, http.ResponseWriter, *http.Request)
		vars    map[string]string
	}{
		{
			name:    "all policies",
			handler: (*Handler).GetAllMeshmodelPolicies,
			vars:    map[string]string{"model": "test-policy-model"},
		},
		{
			name:    "policies by name",
			handler: (*Handler).GetAllMeshmodelPoliciesByName,
			vars: map[string]string{
				"model": "test-policy-model",
				"name":  "TestPolicy",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rm, _ := newTestRegistryManager(t)
			seedTestPolicies(t, rm)

			h := &Handler{
				registryManager: rm,
				log:             newTestLogger(t),
			}

			request := func(page int) struct {
				Page       int               `json:"page"`
				PageSize   int               `json:"pageSize"`
				TotalCount int64             `json:"totalCount"`
				Policies   []json.RawMessage `json:"policies"`
			} {
				req := httptest.NewRequest(
					http.MethodGet,
					fmt.Sprintf("/?page=%d&pageSize=1", page),
					nil,
				)
				req = mux.SetURLVars(req, tt.vars)

				recorder := httptest.NewRecorder()
				tt.handler(h, recorder, req)

				require.Equal(t, http.StatusOK, recorder.Code)

				var response struct {
					Page       int               `json:"page"`
					PageSize   int               `json:"pageSize"`
					TotalCount int64             `json:"totalCount"`
					Policies   []json.RawMessage `json:"policies"`
				}

				require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response))
				return response
			}

			firstPage := request(0)
			secondPage := request(1)

			assert.Equal(t, 0, firstPage.Page)
			assert.Equal(t, 1, firstPage.PageSize)
			assert.Equal(t, int64(2), firstPage.TotalCount)
			require.Len(t, firstPage.Policies, 1)

			assert.Equal(t, 1, secondPage.Page)
			assert.Equal(t, 1, secondPage.PageSize)
			assert.Equal(t, int64(2), secondPage.TotalCount)
			require.Len(t, secondPage.Policies, 1)

			assert.NotEqual(
				t,
				string(firstPage.Policies[0]),
				string(secondPage.Policies[0]),
			)
		})
	}
}

// TestDoesntNeedReeval covers the predicate that ends the re-evaluation loop.
// Side effects for every relationship are generated against the pre-patch
// design and applied afterwards, so any action a later pass could depend on has
// to keep the loop running. update_component is included for the same reason as
// update_component_configuration: the two differ only in whether the mutated
// path addresses the component envelope or its configuration.
func TestDoesntNeedReeval(t *testing.T) {
	tests := []struct {
		name     string
		ops      []string
		expected bool
	}{
		{"no actions", nil, true},
		{"only relationship ops", []string{"add_relationship", "update_relationship", "delete_relationship"}, true},
		{"envelope mutation", []string{"update_component"}, false},
		{"configuration mutation", []string{"update_component_configuration"}, false},
		{"component added", []string{"add_component"}, false},
		{"component deleted", []string{"delete_component"}, false},
		{"envelope mutation among relationship ops", []string{"add_relationship", "update_component"}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var resp pattern.EvaluationResponse
			for _, op := range tt.ops {
				resp.Actions = append(resp.Actions, pattern.Action{Op: op})
			}
			assert.Equal(t, tt.expected, doesntNeedReeval(resp))
		})
	}
}

// TestDeduplicateActionsKeepsPathAndLatestValue covers the two ways the old
// (op, id) key misreported a multi-pass evaluation: it collapsed distinct paths
// on one component into the first, and it reported the first pass's
// intermediate value for a path a later pass mutated again.
func TestDeduplicateActionsKeepsPathAndLatestValue(t *testing.T) {
	const id = "00000000-0000-0000-0000-0000000000c1"
	update := func(path []string, value string) pattern.Action {
		return pattern.Action{
			Op:    gopolicies.UpdateComponentOp,
			Value: map[string]interface{}{"id": id, "path": path, "value": value},
		}
	}

	t.Run("distinct paths on one component are kept", func(t *testing.T) {
		got := deduplicateActions([]pattern.Action{
			update([]string{"displayName"}, "bus-alpha"),
			update([]string{"metadata", "labels"}, "team-a"),
		})
		require.Len(t, got, 2)
		assert.Equal(t, "bus-alpha", got[0].Value["value"])
		assert.Equal(t, "team-a", got[1].Value["value"])
	})

	t.Run("later pass wins and keeps the earlier position", func(t *testing.T) {
		got := deduplicateActions([]pattern.Action{
			update([]string{"displayName"}, "stale"),
			{Op: gopolicies.AddRelationshipOp, Value: map[string]interface{}{}},
			update([]string{"displayName"}, "settled"),
		})
		require.Len(t, got, 2)
		assert.Equal(t, gopolicies.UpdateComponentOp, got[0].Op)
		assert.Equal(t, "settled", got[0].Value["value"],
			"the reported value must match the design the response ships with")
	})

	t.Run("segment boundaries do not collide", func(t *testing.T) {
		// Rendering the path with %v makes both of these "[spec a b]", which
		// would drop one of the two updates.
		got := deduplicateActions([]pattern.Action{
			update([]string{"spec", "a b"}, "first"),
			update([]string{"spec a", "b"}, "second"),
		})
		require.Len(t, got, 2, "distinct segment arrays must not share a dedup key")
		assert.Equal(t, "first", got[0].Value["value"])
		assert.Equal(t, "second", got[1].Value["value"])
	})

	t.Run("pathless ops still dedup on op and id", func(t *testing.T) {
		del := pattern.Action{Op: gopolicies.DeleteComponentOp, Value: map[string]interface{}{"id": id}}
		got := deduplicateActions([]pattern.Action{del, del})
		assert.Len(t, got, 1)
	})
}

// TestMergeTraceUniqueKeepsLatestComponentSnapshot verifies that a component
// mutated again by a later pass reports its newer state, so the trace does not
// describe an older design than the one it ships with.
func TestMergeTraceUniqueKeepsLatestComponentSnapshot(t *testing.T) {
	compID, err := uuid.FromString("00000000-0000-0000-0000-0000000000c2")
	require.NoError(t, err)

	snapshot := func(displayName string) pattern.Trace {
		c := component.ComponentDefinition{DisplayName: core.InputString(displayName)}
		c.ID = compID
		return pattern.Trace{ComponentsUpdated: []component.ComponentDefinition{c}}
	}

	var dst pattern.Trace
	first := snapshot("stale")
	second := snapshot("settled")
	mergeTraceUnique(&dst, &first)
	mergeTraceUnique(&dst, &second)

	require.Len(t, dst.ComponentsUpdated, 1, "the component must not be reported twice")
	assert.Equal(t, "settled", string(dst.ComponentsUpdated[0].DisplayName))
}

// TestEvaluateDesignConvergesEnvelopeChain drives a two-relationship envelope
// chain through the handler's re-evaluation loop, which is what
// doesntNeedReeval governs. Rule sets EventBus B's displayName from its
// configuration, and B sets EventBus C's displayName from its own. Side effects
// for both relationships are generated against the pre-patch design, so C can
// only settle on a later pass - the loop has to keep going for the response to
// carry the settled value.
func TestEvaluateDesignConvergesEnvelopeChain(t *testing.T) {
	ruleID, err := uuid.FromString("00000000-0000-0000-0000-0000000000e1")
	require.NoError(t, err)
	busBID, err := uuid.FromString("00000000-0000-0000-0000-0000000000e2")
	require.NoError(t, err)
	busCID, err := uuid.FromString("00000000-0000-0000-0000-0000000000e3")
	require.NoError(t, err)

	comp := func(id uuid.UUID, kind, displayName string, config map[string]interface{}) *component.ComponentDefinition {
		c := &component.ComponentDefinition{
			Component:      component.Component{Kind: kind},
			ModelReference: model.ModelReference{Name: "kubernetes"},
			DisplayName:    core.InputString(displayName),
			Configuration:  config,
		}
		c.ID = id
		return c
	}

	// envelopeRel copies mutator on from into displayName on to.
	envelopeRel := func(relID, fromID, toID uuid.UUID, fromKind string, mutator []string) *relationship.RelationshipDefinition {
		mRef := relationship.MutatorRef{mutator}
		tRef := relationship.MutatedRef{[]string{"displayName"}}
		status := relationship.RelationshipDefinitionStatus("approved")
		from, to := fromID, toID
		fromKindCopy, toKind := fromKind, "EventBus"
		selectors := relationship.SelectorSet{
			relationship.SelectorSetItem{
				Allow: relationship.Selector{
					From: []relationship.SelectorItem{{
						ID:   &from,
						Kind: &fromKindCopy,
						RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
							MutatorRef: &mRef,
						},
					}},
					To: []relationship.SelectorItem{{
						ID:   &to,
						Kind: &toKind,
						RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
							MutatedRef: &tRef,
						},
					}},
				},
			},
		}
		rel := &relationship.RelationshipDefinition{
			Kind:             relationship.Edge,
			RelationshipType: "non-binding",
			SubType:          "network",
			Status:           &status,
			Model:            model.ModelReference{Name: "kubernetes"},
			Selectors:        &selectors,
		}
		rel.ID = relID
		return rel
	}

	rel1ID, err := uuid.FromString("00000000-0000-0000-0000-0000000000e8")
	require.NoError(t, err)
	rel2ID, err := uuid.FromString("00000000-0000-0000-0000-0000000000e9")
	require.NoError(t, err)

	design := pattern.PatternFile{
		Version: "0.0.1",
		Components: []*component.ComponentDefinition{
			comp(ruleID, "Rule", "rule-1", map[string]interface{}{
				"spec": map[string]interface{}{"eventBusName": "bus-alpha"},
			}),
			comp(busBID, "EventBus", "b-original", map[string]interface{}{}),
			comp(busCID, "EventBus", "c-original", map[string]interface{}{}),
		},
		Relationships: []*relationship.RelationshipDefinition{
			envelopeRel(rel1ID, ruleID, busBID, "Rule", []string{"configuration", "spec", "eventBusName"}),
			envelopeRel(rel2ID, busBID, busCID, "EventBus", []string{"displayName"}),
		},
	}

	rm, _ := newTestRegistryManager(t)
	log := newTestLogger(t)
	h := &Handler{
		log:             log,
		registryManager: rm,
		GoEngine:        gopolicies.NewGoEngine(log),
	}

	resp, err := h.EvaluateDesign(context.Background(), pattern.EvaluationRequest{Design: design}, MAX_RE_EVALUATION_DEPTH)
	require.NoError(t, err)

	byID := map[uuid.UUID]string{}
	for _, c := range resp.Design.Components {
		byID[c.ID] = string(c.DisplayName)
	}
	assert.Equal(t, "bus-alpha", byID[busBID], "B takes its displayName from the Rule's configuration")
	assert.Equal(t, "bus-alpha", byID[busCID],
		"C depends on B's mutated displayName, so the loop must run again for the response to carry the settled value")
}

func TestEvaluateRelationshipPolicy_NilUser_ReturnsUnauthorized(t *testing.T) {
	h := &Handler{}
	req := httptest.NewRequest(http.MethodPost, "/api/policy/relationship/evaluate", strings.NewReader(`{}`))
	rec := httptest.NewRecorder()

	provider := &models.DefaultLocalProvider{}
	h.EvaluateRelationshipPolicy(rec, req, nil, nil, provider)

	require.Equal(t, http.StatusUnauthorized, rec.Code)
	var jsonErr map[string]string
	err := json.Unmarshal(rec.Body.Bytes(), &jsonErr)
	require.NoError(t, err, "unauthorized response body must decode as valid JSON")
	assert.Equal(t, "user unauthorized", jsonErr["error"])
}

func TestEvaluateRelationshipPolicy_NilProvider_ReturnsInternalServerError(t *testing.T) {
	h := &Handler{}
	req := httptest.NewRequest(http.MethodPost, "/api/policy/relationship/evaluate", strings.NewReader(`{}`))
	rec := httptest.NewRecorder()

	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	h.EvaluateRelationshipPolicy(rec, req, nil, user, nil)

	require.Equal(t, http.StatusInternalServerError, rec.Code)
	errBody := decodeErrorBody(t, rec.Body.Bytes())
	assert.Equal(t, ErrNilProviderCode, errBody.Code)
	assert.NotEmpty(t, errBody.Error)
	assert.NotEmpty(t, errBody.ProbableCause)
	assert.NotEmpty(t, errBody.SuggestedRemediation)
}

func TestEvaluateRelationshipPolicy_EmptyRequestBody_ReturnsBadRequest(t *testing.T) {
	h := &Handler{
		log: newTestLogger(t),
	}
	req := httptest.NewRequest(http.MethodPost, "/api/policy/relationship/evaluate", strings.NewReader(""))
	rec := httptest.NewRecorder()

	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	provider := &models.DefaultLocalProvider{}
	h.EvaluateRelationshipPolicy(rec, req, nil, user, provider)

	require.Equal(t, http.StatusBadRequest, rec.Code)
	errBody := decodeErrorBody(t, rec.Body.Bytes())
	assert.Equal(t, ErrRequestBodyCode, errBody.Code)
	assert.NotEmpty(t, errBody.Error)
	assert.NotEmpty(t, errBody.ProbableCause)
	assert.NotEmpty(t, errBody.SuggestedRemediation)
}

func TestEvaluateRelationshipPolicy_PayloadTooLarge_ReturnsRequestEntityTooLarge(t *testing.T) {
	h := &Handler{
		log: newTestLogger(t),
	}
	// 4MB + 1 byte payload
	largePayload := bytes.Repeat([]byte("a"), (4<<20)+1)
	req := httptest.NewRequest(http.MethodPost, "/api/policy/relationship/evaluate", bytes.NewReader(largePayload))
	rec := httptest.NewRecorder()

	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	provider := &models.DefaultLocalProvider{}
	h.EvaluateRelationshipPolicy(rec, req, nil, user, provider)

	require.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
	errBody := decodeErrorBody(t, rec.Body.Bytes())
	assert.Equal(t, ErrRequestBodyCode, errBody.Code)
	assert.NotEmpty(t, errBody.Error)
}

func TestEvaluateRelationshipPolicy_MalformedJSON_ReturnsBadRequest(t *testing.T) {
	h := &Handler{
		log: newTestLogger(t),
	}
	req := httptest.NewRequest(http.MethodPost, "/api/policy/relationship/evaluate", strings.NewReader("invalid json"))
	rec := httptest.NewRecorder()

	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	provider := &models.DefaultLocalProvider{}
	h.EvaluateRelationshipPolicy(rec, req, nil, user, provider)

	require.Equal(t, http.StatusBadRequest, rec.Code)
	errBody := decodeErrorBody(t, rec.Body.Bytes())
	assert.Equal(t, ErrDecodingCode, errBody.Code)
	assert.NotEmpty(t, errBody.Error)
	assert.NotEmpty(t, errBody.ProbableCause)
	assert.NotEmpty(t, errBody.SuggestedRemediation)
}

func TestEvaluateRelationshipPolicy_NilSystemID_DoesNotPanic(t *testing.T) {
	h := &Handler{
		log:         newTestLogger(t),
		evalTracker: newEvaluationTracker(),
	}
	validJSON := `{"design":{"id":"11111111-1111-1111-1111-111111111111","name":"test","version":"v1"}}`
	req := httptest.NewRequest(http.MethodPost, "/api/policy/relationship/evaluate", strings.NewReader(validJSON))
	ctx, cancel := context.WithCancel(req.Context())
	cancel()
	req = req.WithContext(ctx)
	rec := httptest.NewRecorder()

	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	provider := &models.DefaultLocalProvider{}

	// SystemID is nil on h; must not panic and must return 500 on canceled context
	h.EvaluateRelationshipPolicy(rec, req, nil, user, provider)

	require.Equal(t, http.StatusInternalServerError, rec.Code)
	errBody := decodeErrorBody(t, rec.Body.Bytes())
	assert.Equal(t, ErrPolicyEvalCode, errBody.Code)
	assert.NotEmpty(t, errBody.Error)
}

type panickingPersistEventProvider struct {
	*models.DefaultLocalProvider
	persisted chan struct{}
}

func (p *panickingPersistEventProvider) PersistEvent(event events.Event, token string) (models.PersistedEvent, error) {
	if p.persisted != nil {
		select {
		case <-p.persisted:
		default:
			close(p.persisted)
		}
	}
	panic("synthetic panic in PersistEvent")
}

// assertSuccessResponseKeys verifies the raw JSON envelope contains the
// required success payload keys and that trace/actions decode with the
// expected shape. A typed decode into pattern.EvaluationResponse alone
// cannot prove key presence: absent keys decode to zero values without
// error. Empty results are valid, so actions may be null.
func assertSuccessResponseKeys(t *testing.T, body []byte) {
	t.Helper()

	var raw map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(body, &raw))
	for _, key := range []string{"design", "trace", "actions"} {
		_, ok := raw[key]
		assert.True(t, ok, "response JSON must contain %q key", key)
	}

	var trace pattern.Trace
	if payload, ok := raw["trace"]; ok {
		require.NoError(t, json.Unmarshal(payload, &trace), "trace must decode as an object")
	}
	var actions []pattern.Action
	if payload, ok := raw["actions"]; ok {
		require.NoError(t, json.Unmarshal(payload, &actions), "actions must decode as an array")
	}
}

func TestEvaluateRelationshipPolicy_PersistEventPanicRecovered(t *testing.T) {
	logger := newTestLogger(t)
	h := &Handler{
		log:         logger,
		evalTracker: newEvaluationTracker(),
		GoEngine:    gopolicies.NewGoEngine(logger),
	}

	persistedCh := make(chan struct{})
	provider := &panickingPersistEventProvider{
		DefaultLocalProvider: &models.DefaultLocalProvider{},
		persisted:            persistedCh,
	}

	validJSON := `{"design":{"id":"11111111-1111-1111-1111-111111111111","name":"test","version":"v1"}}`
	req := httptest.NewRequest(http.MethodPost, "/api/policy/relationship/evaluate", strings.NewReader(validJSON))
	rec := httptest.NewRecorder()

	user := &models.User{ID: uuid.Must(uuid.NewV4())}

	h.EvaluateRelationshipPolicy(rec, req, nil, user, provider)

	// Wait for the detached persistence goroutine to run and panic (which is safely recovered)
	select {
	case <-persistedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("PersistEvent was never called before timeout")
	}

	// Verify that the handler returns HTTP 200 OK without crashing the process
	require.Equal(t, http.StatusOK, rec.Code)

	var resp pattern.EvaluationResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.Equal(t, "test", resp.Design.Name)
	assert.Equal(t, "1.0.1", resp.Design.Version)
	assert.NotNil(t, resp.Timestamp)
	assertSuccessResponseKeys(t, rec.Body.Bytes())
}

func TestEvaluateRelationshipPolicy_Success_ResponsePayloadStructure(t *testing.T) {
	logger := newTestLogger(t)
	h := &Handler{
		log:         logger,
		evalTracker: newEvaluationTracker(),
		GoEngine:    gopolicies.NewGoEngine(logger),
	}

	provider := &models.DefaultLocalProvider{}
	provider.Initialize()

	designID := uuid.Must(uuid.NewV4())
	validJSON := fmt.Sprintf(`{"design":{"id":"%s","name":"eval-payload-test","version":"1.0.0"}}`, designID)
	req := httptest.NewRequest(http.MethodPost, "/api/policy/relationship/evaluate", strings.NewReader(validJSON))
	rec := httptest.NewRecorder()

	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	h.EvaluateRelationshipPolicy(rec, req, nil, user, provider)

	require.Equal(t, http.StatusOK, rec.Code)

	var resp pattern.EvaluationResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.Equal(t, designID, resp.Design.ID)
	assert.Equal(t, "eval-payload-test", resp.Design.Name)
	assert.Equal(t, "1.0.1", resp.Design.Version)
	assert.NotNil(t, resp.Timestamp)
	assertSuccessResponseKeys(t, rec.Body.Bytes())
}

func TestEvaluateRelationshipPolicy_EndpointSliceUsesServiceName(t *testing.T) {
	logger := newTestLogger(t)
	h := &Handler{
		log:         logger,
		evalTracker: newEvaluationTracker(),
		GoEngine:    gopolicies.NewGoEngine(logger),
	}

	provider := &models.DefaultLocalProvider{}
	provider.Initialize()
	user := &models.User{ID: uuid.Must(uuid.NewV4())}

	epID := uuid.Must(uuid.FromString("00000000-0000-0000-0000-000000000001"))
	svcID := uuid.Must(uuid.FromString("00000000-0000-0000-0000-000000000002"))
	ep := &component.ComponentDefinition{
		Component:      component.Component{Kind: "EndpointSlice"},
		DisplayName:    "web-1",
		ModelReference: model.ModelReference{Name: "kubernetes"},
		Configuration: map[string]interface{}{
			"metadata": map[string]interface{}{
				"labels": map[string]interface{}{
					"kubernetes.io/service-name": "other",
				},
			},
		},
	}
	ep.ID = epID

	svc := &component.ComponentDefinition{
		Component:      component.Component{Kind: "Service"},
		DisplayName:    "web",
		ModelReference: model.ModelReference{Name: "kubernetes"},
		Configuration: map[string]interface{}{
			"metadata": map[string]interface{}{"name": "web"},
		},
	}
	svc.ID = svcID

	mutatedRef := relationship.MutatedRef{{"configuration", "metadata", "labels", "kubernetes.io/service-name"}}
	mutatorRef := relationship.MutatorRef{{"configuration", "metadata", "name"}}
	status := relationship.RelationshipDefinitionStatus("approved")
	rel := &relationship.RelationshipDefinition{
		Kind:             relationship.Hierarchical,
		RelationshipType: "parent",
		SubType:          "wallet",
		Status:           &status,
		Model:            model.ModelReference{Name: "kubernetes"},
		Selectors: &relationship.SelectorSet{
			relationship.SelectorSetItem{
				Allow: relationship.Selector{
					From: []relationship.SelectorItem{{
						ID:   &svcID,
						Kind: strPtr("Service"),
						RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
							MutatorRef: &mutatorRef,
						},
					}},
					To: []relationship.SelectorItem{{
						ID:   &epID,
						Kind: strPtr("EndpointSlice"),
						RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
							MutatedRef: &mutatedRef,
						},
					}},
				},
			},
		},
	}

	design := pattern.PatternFile{
		Components:    []*component.ComponentDefinition{ep, svc},
		Relationships: []*relationship.RelationshipDefinition{rel},
	}
	payload, err := json.Marshal(pattern.EvaluationRequest{Design: design})
	require.NoError(t, err)

	evaluate := func() pattern.EvaluationResponse {
		req := httptest.NewRequest(http.MethodPost, "/api/policy/relationship/evaluate", bytes.NewReader(payload))
		rec := httptest.NewRecorder()
		h.EvaluateRelationshipPolicy(rec, req, nil, user, provider)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var resp pattern.EvaluationResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		payload, err = json.Marshal(pattern.EvaluationRequest{Design: resp.Design})
		require.NoError(t, err)
		return resp
	}

	first := evaluate()
	firstLabel := ""
	for _, comp := range first.Design.Components {
		if comp.Component.Kind == "EndpointSlice" {
			meta := comp.Configuration["metadata"].(map[string]interface{})
			labels := meta["labels"].(map[string]interface{})
			firstLabel = labels["kubernetes.io/service-name"].(string)
		}
	}
	require.Equal(t, "web", firstLabel)
	t.Logf("conflicting EndpointSlice label -> evaluated service-name=%q", firstLabel)

	secondPayload := pattern.EvaluationRequest{}
	require.NoError(t, json.Unmarshal(payload, &secondPayload))
	for _, comp := range secondPayload.Design.Components {
		if comp.Component.Kind == "Service" {
			meta := comp.Configuration["metadata"].(map[string]interface{})
			meta["name"] = "web-v2"
		}
	}
	payload, err = json.Marshal(secondPayload)
	require.NoError(t, err)

	second := evaluate()
	secondLabel := ""
	for _, comp := range second.Design.Components {
		if comp.Component.Kind == "EndpointSlice" {
			meta := comp.Configuration["metadata"].(map[string]interface{})
			labels := meta["labels"].(map[string]interface{})
			secondLabel = labels["kubernetes.io/service-name"].(string)
		}
	}
	require.Equal(t, "web-v2", secondLabel)
	t.Logf("Service metadata.name=web-v2 -> EndpointSlice service-name=%q", secondLabel)
}

// A relationship registered while the server is running must apply to the next
// evaluation, without restarting the server or reloading the engine.
func TestEvaluateDesign_UsesRelationshipsRegisteredAtRuntime(t *testing.T) {
	logger := newTestLogger(t)
	rm, db := newTestRegistryManager(t)
	h := &Handler{log: logger, registryManager: rm, GoEngine: gopolicies.NewGoEngine(logger)}

	namespaceNames := func() []string {
		var req pattern.EvaluationRequest
		require.NoError(t, json.Unmarshal([]byte(`{"design":{
			"id":"11111111-1111-1111-1111-111111111111","name":"runtime","version":"0.0.1",
			"components":[{
				"id":"22222222-2222-2222-2222-222222222222","displayName":"web",
				"component":{"kind":"Pod","version":"v1"},
				"modelReference":{"name":"kubernetes","version":"v1.25.0","model":{"version":"v1.25.0"}},
				"configuration":{"metadata":{"namespace":"prod"}}
			}]}}`), &req))
		res, err := h.EvaluateDesign(context.Background(), req, MAX_RE_EVALUATION_DEPTH)
		require.NoError(t, err)
		names := []string{}
		for _, c := range res.Design.Components {
			if c.Component.Kind == "Namespace" {
				names = append(names, c.DisplayName)
			}
		}
		return names
	}

	require.Empty(t, namespaceNames(), "no relationship is registered yet")

	var rel relationshipv1alpha3.RelationshipDefinition
	require.NoError(t, json.Unmarshal([]byte(`{
		"schemaVersion":"relationships.meshery.io/v1alpha3","version":"v1.0.0",
		"kind":"hierarchical","type":"parent","subType":"inventory","status":"enabled",
		"model":{"name":"kubernetes","version":"v1.0.0","model":{"version":"v1.0.0"}},
		"selectors":[{"allow":{
			"from":[{"kind":"Pod","model":{"name":"kubernetes","model":{"version":""}},
				"patch":{"patchStrategy":"replace","mutatedRef":[["configuration","metadata","namespace"]]}}],
			"to":[{"kind":"Namespace","model":{"name":"kubernetes","model":{"version":""}},
				"patch":{"patchStrategy":"replace","mutatorRef":[["displayName"]]}}]
		}}]}`), &rel))
	seedTestExportModel(t, rm, "kubernetes")
	var kubernetes model.ModelDefinition
	require.NoError(t, db.Table("model_dbs").Select("id").Where("name = ?", "kubernetes").Take(&kubernetes).Error)
	rel.ModelId = &kubernetes.ID
	_, _, err := rm.RegisterEntity(registry.RegistrantHostToV1beta3(connection.Connection{
		Name: "test-registrant", Kind: "kubernetes", Type: "platform", SubType: "orchestration",
		Status: connection.ConnectionStatusConnected,
	}), &rel)
	require.NoError(t, err)

	require.Equal(t, []string{"prod"}, namespaceNames())
}

type gatedLogger struct {
	logger.Handler
	entered chan struct{}
	release chan struct{}
	open    func()
}

func (l *gatedLogger) Info(description ...interface{}) {
	if len(description) > 0 && description[0] == "Evaluation completed in iteration " {
		l.entered <- struct{}{}
		<-l.release
	}
}

func setViperForTest(t *testing.T, key string, value interface{}) {
	t.Helper()
	previous := viper.Get(key)
	viper.Set(key, value)
	t.Cleanup(func() {
		viper.Set(key, previous)
	})
}

func newGatedEvalHandler(t *testing.T) (*Handler, *gatedLogger) {
	t.Helper()
	base := newTestLogger(t)
	gate := &gatedLogger{
		Handler: base,
		entered: make(chan struct{}, 2),
		release: make(chan struct{}),
	}
	gate.open = sync.OnceFunc(func() { close(gate.release) })
	t.Cleanup(gate.open)
	return &Handler{
		log:         gate,
		evalTracker: newEvaluationTracker(),
		GoEngine:    gopolicies.NewGoEngine(base),
	}, gate
}

func serveEvaluation(ctx context.Context, h *Handler, body string) <-chan *httptest.ResponseRecorder {
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		req := httptest.NewRequest(http.MethodPost, "/api/policy/relationship/evaluate", strings.NewReader(body)).WithContext(ctx)
		rec := httptest.NewRecorder()
		h.EvaluateRelationshipPolicy(rec, req, nil, &models.User{}, &models.DefaultLocalProvider{})
		done <- rec
	}()
	return done
}

func awaitResponse(t *testing.T, done <-chan *httptest.ResponseRecorder) *httptest.ResponseRecorder {
	t.Helper()
	select {
	case rec := <-done:
		return rec
	case <-time.After(5 * time.Second):
		t.Fatal("handler did not return")
		return nil
	}
}

func awaitEvaluation(t *testing.T, gate *gatedLogger) {
	t.Helper()
	select {
	case <-gate.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("evaluation did not start")
	}
}

func trackerCounts(tr *evaluationTracker) (keys, followers int) {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	for _, waiters := range tr.inFlight {
		keys++
		followers += len(waiters)
	}
	return keys, followers
}

type expirableContext struct {
	context.Context
	done chan struct{}
}

func newExpirableContext() (ctx context.Context, expire func()) {
	c := &expirableContext{Context: context.Background(), done: make(chan struct{})}
	return c, func() { close(c.done) }
}

func (c *expirableContext) Done() <-chan struct{} { return c.done }

func (c *expirableContext) Err() error {
	select {
	case <-c.done:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

func receive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(5 * time.Second):
		t.Fatal("nothing received on channel")
		var zero T
		return zero
	}
}

func TestEvaluateRelationshipPolicy_DifferentBodiesAreNotCoalesced(t *testing.T) {
	h, gate := newGatedEvalHandler(t)
	designID := uuid.Must(uuid.NewV4())
	body := func(name string) string {
		return fmt.Sprintf(`{"design":{"id":"%s","name":"%s","version":"1.0.0"}}`, designID, name)
	}

	first := serveEvaluation(context.Background(), h, body("first"))
	awaitEvaluation(t, gate)
	second := serveEvaluation(context.Background(), h, body("second"))
	awaitEvaluation(t, gate)
	gate.open()

	for name, done := range map[string]<-chan *httptest.ResponseRecorder{"first": first, "second": second} {
		rec := awaitResponse(t, done)
		require.Equal(t, http.StatusOK, rec.Code)
		var resp pattern.EvaluationResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		assert.Equal(t, name, resp.Design.Name)
	}
}

func TestAcquireSlot_RejectsEndedContextEvenWithFreeSlot(t *testing.T) {
	tracker := newEvaluationTracker()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	for range 200 {
		require.ErrorIs(t, tracker.acquireSlot(ctx), context.Canceled)
		require.Empty(t, tracker.slots)
	}
}

func TestEvaluateRelationshipPolicy_EvaluationWaitsForFreeSlot(t *testing.T) {
	h, gate := newGatedEvalHandler(t)
	h.evalTracker.slots = make(chan struct{}, 1)
	designID := uuid.Must(uuid.NewV4())
	body := func(name string) string {
		return fmt.Sprintf(`{"design":{"id":"%s","name":"%s","version":"1.0.0"}}`, designID, name)
	}

	first := serveEvaluation(context.Background(), h, body("first"))
	awaitEvaluation(t, gate)
	second := serveEvaluation(context.Background(), h, body("second"))

	select {
	case <-gate.entered:
		t.Fatal("second evaluation started while the only slot was taken")
	case <-time.After(300 * time.Millisecond):
	}
	gate.open()

	for _, done := range []<-chan *httptest.ResponseRecorder{first, second} {
		assert.Equal(t, http.StatusOK, awaitResponse(t, done).Code)
	}
}

func TestEvaluateRelationshipPolicy_WaitingForSlotTimesOutWithoutRunning(t *testing.T) {
	setViperForTest(t, "POLICY_EVAL_TIMEOUT", "300ms")
	h, gate := newGatedEvalHandler(t)
	h.evalTracker.slots = make(chan struct{}, 1)
	h.evalTracker.slots <- struct{}{}
	body := fmt.Sprintf(`{"design":{"id":"%s","name":"queued","version":"1.0.0"}}`, uuid.Must(uuid.NewV4()))

	rec := awaitResponse(t, serveEvaluation(context.Background(), h, body))

	assert.Equal(t, http.StatusGatewayTimeout, rec.Code)
	assert.Empty(t, gate.entered)
	assert.Len(t, h.evalTracker.slots, 1)
}

func TestEvaluateRelationshipPolicy_LeaderCancelDoesNotFailFollower(t *testing.T) {
	h, gate := newGatedEvalHandler(t)
	body := fmt.Sprintf(`{"design":{"id":"%s","name":"shared","version":"1.0.0"}}`, uuid.Must(uuid.NewV4()))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	leader := serveEvaluation(ctx, h, body)
	awaitEvaluation(t, gate)
	follower := serveEvaluation(context.Background(), h, body)
	require.Eventually(t, func() bool {
		_, followers := trackerCounts(h.evalTracker)
		return followers == 1
	}, 5*time.Second, time.Millisecond)

	cancel()
	awaitResponse(t, leader)
	gate.open()

	rec := awaitResponse(t, follower)
	require.Equal(t, http.StatusOK, rec.Code)
	var resp pattern.EvaluationResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.Equal(t, "shared", resp.Design.Name)
}

func TestEvaluateRelationshipPolicy_FollowerReceivesSharedTimeoutAfterLeaderCancel(t *testing.T) {
	setViperForTest(t, "POLICY_EVAL_TIMEOUT", "3s")
	h, gate := newGatedEvalHandler(t)
	body := fmt.Sprintf(`{"design":{"id":"%s","name":"slow","version":"1.0.0"}}`, uuid.Must(uuid.NewV4()))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	leader := serveEvaluation(ctx, h, body)
	awaitEvaluation(t, gate)
	follower := serveEvaluation(context.Background(), h, body)
	require.Eventually(t, func() bool {
		_, followers := trackerCounts(h.evalTracker)
		return followers == 1
	}, 5*time.Second, time.Millisecond)
	cancel()
	awaitResponse(t, leader)

	rec := awaitResponse(t, follower)
	require.Equal(t, http.StatusGatewayTimeout, rec.Code)
	assert.Equal(t, ErrPolicyEvalTimeoutCode, decodeErrorBody(t, rec.Body.Bytes()).Code)
	keys, _ := trackerCounts(h.evalTracker)
	assert.Equal(t, 0, keys)
}

func TestEvaluateRelationshipPolicy_IdenticalBodiesAreCoalesced(t *testing.T) {
	h, gate := newGatedEvalHandler(t)
	body := fmt.Sprintf(`{"design":{"id":"%s","name":"same","version":"1.0.0"}}`, uuid.Must(uuid.NewV4()))
	const requests = 10

	responses := []<-chan *httptest.ResponseRecorder{serveEvaluation(context.Background(), h, body)}
	awaitEvaluation(t, gate)
	for i := 1; i < requests; i++ {
		responses = append(responses, serveEvaluation(context.Background(), h, body))
	}
	require.Eventually(t, func() bool {
		_, followers := trackerCounts(h.evalTracker)
		return followers == requests-1
	}, 5*time.Second, time.Millisecond)
	gate.open()

	for _, done := range responses {
		rec := awaitResponse(t, done)
		require.Equal(t, http.StatusOK, rec.Code)
		var resp pattern.EvaluationResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		assert.Equal(t, "same", resp.Design.Name)
	}
	assert.Empty(t, gate.entered)
}

func TestEvaluateRelationshipPolicy_LeaderAndFollowerShareTimeout(t *testing.T) {
	setViperForTest(t, "POLICY_EVAL_TIMEOUT", "3s")
	h, gate := newGatedEvalHandler(t)
	body := fmt.Sprintf(`{"design":{"id":"%s","name":"slow","version":"1.0.0"}}`, uuid.Must(uuid.NewV4()))

	leader := serveEvaluation(context.Background(), h, body)
	awaitEvaluation(t, gate)
	follower := serveEvaluation(context.Background(), h, body)
	require.Eventually(t, func() bool {
		_, followers := trackerCounts(h.evalTracker)
		return followers == 1
	}, 5*time.Second, time.Millisecond)

	for _, done := range []<-chan *httptest.ResponseRecorder{leader, follower} {
		rec := awaitResponse(t, done)
		require.Equal(t, http.StatusGatewayTimeout, rec.Code)
		assert.Equal(t, ErrPolicyEvalTimeoutCode, decodeErrorBody(t, rec.Body.Bytes()).Code)
	}
}

func TestEvaluateRelationshipPolicy_FollowerWaitsBeyondItsOwnTimeout(t *testing.T) {
	setViperForTest(t, "POLICY_EVAL_TIMEOUT", "1m")
	h, gate := newGatedEvalHandler(t)
	body := fmt.Sprintf(`{"design":{"id":"%s","name":"shared","version":"1.0.0"}}`, uuid.Must(uuid.NewV4()))

	leader := serveEvaluation(context.Background(), h, body)
	awaitEvaluation(t, gate)

	// The shared evaluation keeps its 1m budget; only the follower gets 1s.
	viper.Set("POLICY_EVAL_TIMEOUT", "1s")
	follower := serveEvaluation(context.Background(), h, body)
	require.Eventually(t, func() bool {
		_, followers := trackerCounts(h.evalTracker)
		return followers == 1
	}, 5*time.Second, time.Millisecond)

	select {
	case rec := <-follower:
		t.Fatalf("follower returned %d before the shared evaluation finished", rec.Code)
	case <-time.After(1500 * time.Millisecond):
	}
	gate.open()

	for _, done := range []<-chan *httptest.ResponseRecorder{leader, follower} {
		assert.Equal(t, http.StatusOK, awaitResponse(t, done).Code)
	}
}

func TestRunRelationshipEvaluation_ResultAfterDeadlineIsDiscarded(t *testing.T) {
	tracker := newEvaluationTracker()
	tracker.acquire("design-5")
	_, waitCh := tracker.acquire("design-5")

	ctx, expire := newExpirableContext()
	respCh := make(chan pattern.EvaluationResponse, 1)
	errCh := make(chan error, 1)

	published := runRelationshipEvaluation(
		ctx,
		newTestLogger(t),
		tracker,
		"design-5",
		2*time.Second,
		func() (pattern.EvaluationResponse, error) {
			expire()
			return pattern.EvaluationResponse{}, nil
		},
		respCh,
		errCh,
	)

	assert.ErrorIs(t, published.err, errEvalTimeout)
	assert.Empty(t, respCh)
	assert.ErrorIs(t, receive(t, errCh), errEvalTimeout)
	followerRes := receive(t, waitCh)
	assert.ErrorIs(t, followerRes.err, errEvalTimeout)
	assert.Equal(t, 2*time.Second, followerRes.timeout)
}

func TestEvaluateDesign_StopsWhenContextEnded(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	h := &Handler{log: newTestLogger(t)}
	_, err := h.EvaluateDesign(ctx, pattern.EvaluationRequest{}, MAX_RE_EVALUATION_DEPTH)

	assert.ErrorIs(t, err, context.Canceled)
}

func TestWriteEvaluationResult_ReportsTimeoutUsedByEvaluation(t *testing.T) {
	setViperForTest(t, "POLICY_EVAL_TIMEOUT", "5s")
	h := &Handler{log: newTestLogger(t)}
	rec := httptest.NewRecorder()

	h.writeEvaluationResult(rec, evalResult{err: errEvalTimeout, timeout: time.Second})

	assert.Equal(t, http.StatusGatewayTimeout, rec.Code)
	assert.Contains(t, rec.Body.String(), "1s")
	assert.NotContains(t, rec.Body.String(), "5s")
}

func TestRunRelationshipEvaluation_LateResultDoesNotReachNewGroup(t *testing.T) {
	tracker := newEvaluationTracker()
	tracker.acquire("design-4")

	release := make(chan struct{})
	started := make(chan struct{})
	evaluated := make(chan struct{})

	ctx, expire := newExpirableContext()

	done := make(chan struct{})
	go func() {
		defer close(done)
		runRelationshipEvaluation(
			ctx,
			newTestLogger(t),
			tracker,
			"design-4",
			time.Second,
			func() (pattern.EvaluationResponse, error) {
				defer close(evaluated)
				close(started)
				<-release
				return pattern.EvaluationResponse{}, nil
			},
			make(chan pattern.EvaluationResponse, 1),
			make(chan error, 1),
		)
	}()

	receive(t, started)
	expire()
	receive(t, done)

	leader, _ := tracker.acquire("design-4")
	assert.Equal(t, true, leader)
	_, waitCh := tracker.acquire("design-4")
	close(release)
	receive(t, evaluated)

	select {
	case res := <-waitCh:
		t.Fatalf("new group received the timed-out evaluation's result: %+v", res)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestRunRelationshipEvaluation_ContextTerminationMapping(t *testing.T) {
	t.Run("pre-start deadline maps to errEvalTimeout", func(t *testing.T) {
		tracker := newEvaluationTracker()
		tracker.acquire("design-pre-deadline")
		_, waitCh := tracker.acquire("design-pre-deadline")

		ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer cancel()

		respCh := make(chan pattern.EvaluationResponse, 1)
		errCh := make(chan error, 1)
		evalCalled := false

		runRelationshipEvaluation(
			ctx,
			newTestLogger(t),
			tracker,
			"design-pre-deadline",
			time.Second,
			func() (pattern.EvaluationResponse, error) {
				evalCalled = true
				return pattern.EvaluationResponse{}, nil
			},
			respCh,
			errCh,
		)

		assert.False(t, evalCalled)
		assert.ErrorIs(t, receive(t, errCh), errEvalTimeout)
		assert.ErrorIs(t, receive(t, waitCh).err, errEvalTimeout)
	})

	t.Run("pre-start cancel maps to context.Canceled", func(t *testing.T) {
		tracker := newEvaluationTracker()
		tracker.acquire("design-pre-cancel")
		_, waitCh := tracker.acquire("design-pre-cancel")

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		respCh := make(chan pattern.EvaluationResponse, 1)
		errCh := make(chan error, 1)
		evalCalled := false

		runRelationshipEvaluation(
			ctx,
			newTestLogger(t),
			tracker,
			"design-pre-cancel",
			time.Second,
			func() (pattern.EvaluationResponse, error) {
				evalCalled = true
				return pattern.EvaluationResponse{}, nil
			},
			respCh,
			errCh,
		)

		assert.False(t, evalCalled)
		err := receive(t, errCh)
		assert.ErrorIs(t, err, context.Canceled)
		assert.NotErrorIs(t, err, errEvalTimeout)
		followerRes := receive(t, waitCh)
		assert.ErrorIs(t, followerRes.err, context.Canceled)
		assert.NotErrorIs(t, followerRes.err, errEvalTimeout)
	})

	t.Run("mid-evaluation deadline maps to errEvalTimeout", func(t *testing.T) {
		tracker := newEvaluationTracker()
		tracker.acquire("design-mid-deadline")
		_, waitCh := tracker.acquire("design-mid-deadline")

		started := make(chan struct{})
		release := make(chan struct{})
		defer close(release)

		ctx, expire := newExpirableContext()

		respCh := make(chan pattern.EvaluationResponse, 1)
		errCh := make(chan error, 1)

		go runRelationshipEvaluation(
			ctx,
			newTestLogger(t),
			tracker,
			"design-mid-deadline",
			time.Second,
			func() (pattern.EvaluationResponse, error) {
				close(started)
				<-release
				return pattern.EvaluationResponse{}, nil
			},
			respCh,
			errCh,
		)

		receive(t, started)
		expire()
		assert.ErrorIs(t, receive(t, errCh), errEvalTimeout)
		assert.ErrorIs(t, receive(t, waitCh).err, errEvalTimeout)
	})

	t.Run("mid-evaluation cancel maps to context.Canceled", func(t *testing.T) {
		tracker := newEvaluationTracker()
		tracker.acquire("design-mid-cancel")
		_, waitCh := tracker.acquire("design-mid-cancel")

		started := make(chan struct{})
		release := make(chan struct{})
		defer close(release)

		ctx, cancel := context.WithCancel(context.Background())

		respCh := make(chan pattern.EvaluationResponse, 1)
		errCh := make(chan error, 1)

		go runRelationshipEvaluation(
			ctx,
			newTestLogger(t),
			tracker,
			"design-mid-cancel",
			time.Second,
			func() (pattern.EvaluationResponse, error) {
				close(started)
				<-release
				return pattern.EvaluationResponse{}, nil
			},
			respCh,
			errCh,
		)

		receive(t, started)
		cancel()

		err := receive(t, errCh)
		assert.ErrorIs(t, err, context.Canceled)
		assert.NotErrorIs(t, err, errEvalTimeout)
		followerRes := receive(t, waitCh)
		assert.ErrorIs(t, followerRes.err, context.Canceled)
		assert.NotErrorIs(t, followerRes.err, errEvalTimeout)
	})
}

func TestParsePolicyEvalTimeout(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		want    time.Duration
		wantErr bool
	}{
		{name: "go duration", raw: "5m", want: 5 * time.Minute},
		{name: "surrounding spaces uses default", raw: " 90s ", want: defaultPolicyEvalTimeout, wantErr: true},
		{name: "empty uses default", raw: "", want: defaultPolicyEvalTimeout},
		{name: "bare number uses default", raw: "300", want: defaultPolicyEvalTimeout, wantErr: true},
		{name: "not a duration", raw: "abc", want: defaultPolicyEvalTimeout, wantErr: true},
		{name: "negative", raw: "-1s", want: defaultPolicyEvalTimeout, wantErr: true},
		{name: "zero", raw: "0s", want: defaultPolicyEvalTimeout, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parsePolicyEvalTimeout(tt.raw)
			assert.Equal(t, tt.want, got)
			if tt.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

// TestPolicyEvalTimeout_BareNumberUsesDefault pins #24330: viper.GetDuration
// read POLICY_EVAL_TIMEOUT=300 as 300ns, so every evaluation timed out at once.
func TestPolicyEvalTimeout_BareNumberUsesDefault(t *testing.T) {
	prev := viper.Get("POLICY_EVAL_TIMEOUT")
	t.Cleanup(func() { viper.Set("POLICY_EVAL_TIMEOUT", prev) })

	h := &Handler{}
	viper.Set("POLICY_EVAL_TIMEOUT", "300")
	assert.Equal(t, defaultPolicyEvalTimeout, h.policyEvalTimeout())

	viper.Set("POLICY_EVAL_TIMEOUT", "5m")
	assert.Equal(t, 5*time.Minute, h.policyEvalTimeout())
}

// TestPolicyEvalTimeout_WarnsOncePerHandler checks that an invalid value is
// logged once per Handler, not once per evaluation, and that a new Handler
// warns again.
func TestPolicyEvalTimeout_WarnsOncePerHandler(t *testing.T) {
	prev := viper.Get("POLICY_EVAL_TIMEOUT")
	t.Cleanup(func() { viper.Set("POLICY_EVAL_TIMEOUT", prev) })
	viper.Set("POLICY_EVAL_TIMEOUT", "300")

	newHandler := func() (*Handler, *bytes.Buffer) {
		var buf bytes.Buffer
		log, err := logger.New("policy-eval-timeout-test", logger.Options{Output: &buf, LogLevel: int(logrus.WarnLevel)})
		require.NoError(t, err)
		return &Handler{log: log}, &buf
	}

	h, buf := newHandler()
	for i := 0; i < 3; i++ {
		assert.Equal(t, defaultPolicyEvalTimeout, h.policyEvalTimeout())
	}
	assert.Equal(t, 1, strings.Count(buf.String(), "ignoring POLICY_EVAL_TIMEOUT"))

	other, otherBuf := newHandler()
	assert.Equal(t, defaultPolicyEvalTimeout, other.policyEvalTimeout())
	assert.Equal(t, 1, strings.Count(otherBuf.String(), "ignoring POLICY_EVAL_TIMEOUT"))
}

// TestEvaluateDesignStopsWhenPassLeavesDesignUnchanged drives the Go policy
// engine with a mutatedRef of ["name"], a top-level key ComponentDefinition does
// not model (shipped aws-secretsmanager-controller relationships use it).
// Decoding the design drops that key, so an update to it could never take
// effect: the engine must not report one, and the loop must stop after the
// first pass instead of running to the depth limit.
func TestEvaluateDesignStopsWhenPassLeavesDesignUnchanged(t *testing.T) {
	ruleID, err := uuid.FromString("00000000-0000-0000-0000-0000000000f1")
	require.NoError(t, err)
	secretID, err := uuid.FromString("00000000-0000-0000-0000-0000000000f2")
	require.NoError(t, err)
	relID, err := uuid.FromString("00000000-0000-0000-0000-0000000000f3")
	require.NoError(t, err)

	rule := &component.ComponentDefinition{
		Component:      component.Component{Kind: "Rule"},
		ModelReference: model.ModelReference{Name: "kubernetes"},
		DisplayName:    "rule-1",
		Configuration: map[string]interface{}{
			"spec": map[string]interface{}{"eventBusName": "bus-alpha"},
		},
	}
	rule.ID = ruleID
	secret := &component.ComponentDefinition{
		Component:      component.Component{Kind: "Secret"},
		ModelReference: model.ModelReference{Name: "kubernetes"},
		DisplayName:    "secret-1",
		Configuration:  map[string]interface{}{},
	}
	secret.ID = secretID

	mRef := relationship.MutatorRef{[]string{"configuration", "spec", "eventBusName"}}
	tRef := relationship.MutatedRef{[]string{"name"}}
	status := relationship.RelationshipDefinitionStatus("approved")
	fromKind, toKind := "Rule", "Secret"
	selectors := relationship.SelectorSet{
		relationship.SelectorSetItem{
			Allow: relationship.Selector{
				From: []relationship.SelectorItem{{
					ID:   &ruleID,
					Kind: &fromKind,
					RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
						MutatorRef: &mRef,
					},
				}},
				To: []relationship.SelectorItem{{
					ID:   &secretID,
					Kind: &toKind,
					RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
						MutatedRef: &tRef,
					},
				}},
			},
		},
	}
	rel := &relationship.RelationshipDefinition{
		Kind:             relationship.Edge,
		RelationshipType: "non-binding",
		SubType:          "network",
		Status:           &status,
		Model:            model.ModelReference{Name: "kubernetes"},
		Selectors:        &selectors,
	}
	rel.ID = relID

	design := pattern.PatternFile{
		Version:       "0.0.1",
		Components:    []*component.ComponentDefinition{rule, secret},
		Relationships: []*relationship.RelationshipDefinition{rel},
	}

	rm, _ := newTestRegistryManager(t)
	var buf bytes.Buffer
	log, err := logger.New("policy-eval-unchanged-test", logger.Options{Output: &buf, LogLevel: int(logrus.InfoLevel)})
	require.NoError(t, err)
	h := &Handler{log: log, registryManager: rm, GoEngine: gopolicies.NewGoEngine(log)}

	resp, err := h.EvaluateDesign(context.Background(), pattern.EvaluationRequest{Design: design}, MAX_RE_EVALUATION_DEPTH)
	require.NoError(t, err)

	for _, a := range resp.Actions {
		assert.NotEqual(t, "update_component", a.Op,
			"an update to a key the envelope cannot hold must not be reported")
	}

	assert.Contains(t, buf.String(), "Evaluation completed in iteration 1",
		"a pass that changes nothing must end the loop rather than repeat until the iteration limit")

	for _, c := range resp.Design.Components {
		if c.ID == secretID {
			assert.Equal(t, "secret-1", string(c.DisplayName))
			assert.Empty(t, c.Configuration, "an envelope reference must not be written into configuration")
		}
	}
}

// TestEvaluateDesignStopsWhenPatchCannotApply drives the Go policy engine with a
// mutatedRef of ["configuration"], which leaves an empty path inside the
// configuration that meshkit's patching rejects. The patch cannot be applied, yet
// the engine still reports the update_component_configuration action, so only
// the unchanged-design check stops the loop before MAX_RE_EVALUATION_DEPTH.
func TestEvaluateDesignStopsWhenPatchCannotApply(t *testing.T) {
	ruleID, err := uuid.FromString("00000000-0000-0000-0000-0000000000e1")
	require.NoError(t, err)
	secretID, err := uuid.FromString("00000000-0000-0000-0000-0000000000e2")
	require.NoError(t, err)
	relID, err := uuid.FromString("00000000-0000-0000-0000-0000000000e3")
	require.NoError(t, err)

	rule := &component.ComponentDefinition{
		Component:      component.Component{Kind: "Rule"},
		ModelReference: model.ModelReference{Name: "kubernetes"},
		DisplayName:    "rule-1",
		Configuration: map[string]interface{}{
			"spec": map[string]interface{}{"eventBusName": "bus-alpha"},
		},
	}
	rule.ID = ruleID
	secret := &component.ComponentDefinition{
		Component:      component.Component{Kind: "Secret"},
		ModelReference: model.ModelReference{Name: "kubernetes"},
		DisplayName:    "secret-1",
		Configuration: map[string]interface{}{
			"spec": map[string]interface{}{"x": "scalar"},
		},
	}
	secret.ID = secretID

	mRef := relationship.MutatorRef{[]string{"configuration", "spec", "eventBusName"}}
	tRef := relationship.MutatedRef{[]string{"configuration"}}
	status := relationship.RelationshipDefinitionStatus("approved")
	fromKind, toKind := "Rule", "Secret"
	selectors := relationship.SelectorSet{
		relationship.SelectorSetItem{
			Allow: relationship.Selector{
				From: []relationship.SelectorItem{{
					ID:   &ruleID,
					Kind: &fromKind,
					RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
						MutatorRef: &mRef,
					},
				}},
				To: []relationship.SelectorItem{{
					ID:   &secretID,
					Kind: &toKind,
					RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
						MutatedRef: &tRef,
					},
				}},
			},
		},
	}
	rel := &relationship.RelationshipDefinition{
		Kind:             relationship.Edge,
		RelationshipType: "non-binding",
		SubType:          "network",
		Status:           &status,
		Model:            model.ModelReference{Name: "kubernetes"},
		Selectors:        &selectors,
	}
	rel.ID = relID

	design := pattern.PatternFile{
		Version:       "0.0.1",
		Components:    []*component.ComponentDefinition{rule, secret},
		Relationships: []*relationship.RelationshipDefinition{rel},
	}

	rm, _ := newTestRegistryManager(t)
	var buf bytes.Buffer
	log, err := logger.New("policy-eval-patch-fails-test", logger.Options{Output: &buf, LogLevel: int(logrus.InfoLevel)})
	require.NoError(t, err)
	h := &Handler{log: log, registryManager: rm, GoEngine: gopolicies.NewGoEngine(log)}

	resp, err := h.EvaluateDesign(context.Background(), pattern.EvaluationRequest{Design: design}, MAX_RE_EVALUATION_DEPTH)
	require.NoError(t, err)

	reported := false
	for _, a := range resp.Actions {
		if a.Op == "update_component_configuration" {
			reported = true
		}
	}
	require.True(t, reported, "the engine reports the update even though its patch cannot apply")

	assert.Contains(t, buf.String(), "Evaluation completed in iteration 1",
		"a pass that changes nothing must end the loop rather than repeat until the iteration limit")

	for _, c := range resp.Design.Components {
		if c.ID == secretID {
			assert.Equal(t, map[string]interface{}{"spec": map[string]interface{}{"x": "scalar"}}, c.Configuration)
		}
	}
}

func TestLookupAddedComponents_BatchesPerModelAndReusesCache(t *testing.T) {
	t.Parallel()

	rm, _ := newTestRegistryManager(t)
	seedTestComponent(t, rm)      // Job (batch/v1, kubernetes)
	seedNamespaceComponent(t, rm) // Namespace (v1, kubernetes)

	cache := &registry.RegistryEntityCache{}
	added := []component.ComponentDefinition{
		{
			Component:      component.Component{Kind: "Job", Version: "batch/v1"},
			ModelReference: model.ModelReference{Name: "kubernetes"},
		},
		{
			Component:      component.Component{Kind: "Namespace", Version: "v1"},
			ModelReference: model.ModelReference{Name: "kubernetes"},
		},
		{
			Component:      component.Component{Kind: "MissingKind", Version: "v1"},
			ModelReference: model.ModelReference{Name: "other-model"},
		},
	}

	got := lookupAddedComponents(rm, added, cache)
	require.Len(t, got, 3)

	jobDef, ok := got[0].(*v1beta3comp.ComponentDefinition)
	require.True(t, ok)
	assert.Equal(t, "Job", jobDef.Component.Kind)

	nsDef, ok := got[1].(*v1beta3comp.ComponentDefinition)
	require.True(t, ok)
	assert.Equal(t, "Namespace", nsDef.Component.Kind)

	assert.Nil(t, got[2])

	// Multiple distinct kinds under "kubernetes" must have been fetched in a single batched model query.
	batchCached, hasBatch := cache.Get(&regv1beta1.ComponentFilter{
		ModelName: "kubernetes",
		Trim:      true,
	})
	assert.True(t, hasBatch, "expected batched model query in cache")
	assert.GreaterOrEqual(t, len(batchCached.Entities), 2)

	_, hasJobSingle := cache.Get(&regv1beta1.ComponentFilter{
		Name:       "Job",
		APIVersion: "batch/v1",
		ModelName:  "kubernetes",
		Limit:      1,
		Trim:       true,
	})
	assert.False(t, hasJobSingle, "expected no per-component Job query when batched")

	_, hasNsSingle := cache.Get(&regv1beta1.ComponentFilter{
		Name:       "Namespace",
		APIVersion: "v1",
		ModelName:  "kubernetes",
		Limit:      1,
		Trim:       true,
	})
	assert.False(t, hasNsSingle, "expected no per-component Namespace query when batched")

	// A subsequent single-kind lookup for the same model must reuse the cached batch entry.
	singleJob := []component.ComponentDefinition{
		{
			Component:      component.Component{Kind: "Job", Version: "batch/v1"},
			ModelReference: model.ModelReference{Name: "kubernetes"},
		},
	}
	singleGot := lookupAddedComponents(rm, singleJob, cache)
	require.Len(t, singleGot, 1)
	singleJobDef, ok := singleGot[0].(*v1beta3comp.ComponentDefinition)
	require.True(t, ok)
	assert.Equal(t, "Job", singleJobDef.Component.Kind)

	_, hasJobSingleAfterReuse := cache.Get(&regv1beta1.ComponentFilter{
		Name:       "Job",
		APIVersion: "batch/v1",
		ModelName:  "kubernetes",
		Limit:      1,
		Trim:       true,
	})
	assert.False(t, hasJobSingleAfterReuse, "expected single-kind lookup to reuse cached model batch")

	// Nil registry manager returns nil entries without panicking.
	nilGot := lookupAddedComponents(nil, added, cache)
	require.Len(t, nilGot, 3)
	assert.Nil(t, nilGot[0])
}

func TestProcessEvaluationResponseWithCache_DoesNotMutateCachedStyles(t *testing.T) {
	t.Parallel()

	rm, _ := newTestRegistryManager(t)
	seedTestComponent(t, rm)

	cache := &registry.RegistryEntityCache{}
	pos := func(x, y float64) *core.ComponentStyles {
		return &core.ComponentStyles{
			Position: &struct {
				X float64 `json:"x" yaml:"x"`
				Y float64 `json:"y" yaml:"y"`
			}{X: x, Y: y},
		}
	}

	idA, err := uuid.NewV4()
	require.NoError(t, err)
	idB, err := uuid.NewV4()
	require.NoError(t, err)
	idC, err := uuid.NewV4()
	require.NoError(t, err)
	idD, err := uuid.NewV4()
	require.NoError(t, err)

	compA := &component.ComponentDefinition{
		ID:             idA,
		Component:      component.Component{Kind: "Job", Version: "batch/v1"},
		DisplayName:    "job-a",
		ModelReference: model.ModelReference{Name: "kubernetes"},
		Styles:         pos(10, 20),
	}
	compB := &component.ComponentDefinition{
		ID:             idB,
		Component:      component.Component{Kind: "Job", Version: "batch/v1"},
		DisplayName:    "job-b",
		ModelReference: model.ModelReference{Name: "kubernetes"},
		Styles:         pos(50, 60),
	}
	pass0 := &pattern.EvaluationResponse{
		Design: pattern.PatternFile{
			Version:    "0.0.1",
			Components: []*component.ComponentDefinition{compA, compB},
		},
		Trace: pattern.Trace{
			ComponentsAdded: []component.ComponentDefinition{*compA, *compB},
		},
		Actions: []pattern.Action{
			{Op: "add_component", Value: map[string]interface{}{"item": map[string]interface{}{"id": idA.String()}}},
			{Op: "add_component", Value: map[string]interface{}{"item": map[string]interface{}{"id": idB.String()}}},
		},
	}

	unknown0 := processEvaluationResponseWithCache(rm, pass0, cache)
	require.Empty(t, unknown0)

	compC := &component.ComponentDefinition{
		ID:             idC,
		Component:      component.Component{Kind: "Job", Version: "batch/v1"},
		DisplayName:    "job-c",
		ModelReference: model.ModelReference{Name: "kubernetes"},
	}
	compD := &component.ComponentDefinition{
		ID:             idD,
		Component:      component.Component{Kind: "Job", Version: "batch/v1"},
		DisplayName:    "job-d",
		ModelReference: model.ModelReference{Name: "kubernetes"},
		Styles:         pos(90, 100),
	}
	pass1 := &pattern.EvaluationResponse{
		Design: pattern.PatternFile{
			Version:    "0.0.1",
			Components: []*component.ComponentDefinition{compC, compD},
		},
		Trace: pattern.Trace{
			ComponentsAdded: []component.ComponentDefinition{*compC, *compD},
		},
	}

	unknown1 := processEvaluationResponseWithCache(rm, pass1, cache)
	require.Empty(t, unknown1)

	byID := map[core.Uuid]*component.ComponentDefinition{}
	for _, c := range append(pass0.Design.Components, pass1.Design.Components...) {
		byID[c.ID] = c
	}

	require.NotNil(t, byID[idA].Styles)
	require.NotNil(t, byID[idA].Styles.Position)
	assert.Equal(t, float64(10), byID[idA].Styles.Position.X)
	assert.Equal(t, float64(20), byID[idA].Styles.Position.Y)

	require.NotNil(t, byID[idB].Styles)
	require.NotNil(t, byID[idB].Styles.Position)
	assert.Equal(t, float64(50), byID[idB].Styles.Position.X)
	assert.Equal(t, float64(60), byID[idB].Styles.Position.Y)

	require.NotNil(t, byID[idC].Styles)
	assert.Nil(t, byID[idC].Styles.Position)
	require.NotNil(t, byID[idC].Styles.BackgroundColor)
	assert.Equal(t, "#123456", *byID[idC].Styles.BackgroundColor)

	require.NotNil(t, byID[idD].Styles)
	require.NotNil(t, byID[idD].Styles.Position)
	assert.Equal(t, float64(90), byID[idD].Styles.Position.X)
	assert.Equal(t, float64(100), byID[idD].Styles.Position.Y)

	itemA := pass0.Actions[0].Value["item"].(map[string]interface{})
	posA := itemA["styles"].(map[string]interface{})["position"].(map[string]interface{})
	assert.Equal(t, float64(10), posA["x"])
	assert.Equal(t, float64(20), posA["y"])

	itemB := pass0.Actions[1].Value["item"].(map[string]interface{})
	posB := itemB["styles"].(map[string]interface{})["position"].(map[string]interface{})
	assert.Equal(t, float64(50), posB["x"])
	assert.Equal(t, float64(60), posB["y"])

	cached, ok := cache.Get(&regv1beta1.ComponentFilter{
		Name:       "Job",
		APIVersion: "batch/v1",
		ModelName:  "kubernetes",
		Limit:      1,
		Trim:       true,
	})
	require.True(t, ok)
	require.Len(t, cached.Entities, 1)
	cachedJob, ok := cached.Entities[0].(*v1beta3comp.ComponentDefinition)
	require.True(t, ok)
	require.NotNil(t, cachedJob.Styles)
	assert.Nil(t, cachedJob.Styles.Position)
}

func TestDehydratePatternV1beta1(t *testing.T) {
	t.Parallel()

	caps := []capability.Capability{{Kind: "action"}}

	comp := &component.ComponentDefinition{
		Component: component.Component{
			Kind:   "Job",
			Schema: `{"type":"object"}`,
		},
		Capabilities: &caps,
		Model: &model.ModelDefinition{
			Name:        "kubernetes",
			DisplayName: "Kubernetes",
			Version:     "1.0.0",
		},
	}

	design := &pattern.PatternFile{
		Components: []*component.ComponentDefinition{nil, comp},
	}

	dehydratePatternV1beta1(nil)
	dehydratePatternV1beta1(design)

	assert.Empty(t, comp.Component.Schema)
	assert.Nil(t, comp.Capabilities)
	assert.Nil(t, comp.Model)
	assert.Equal(t, "kubernetes", comp.ModelReference.Name)
	assert.Equal(t, "Kubernetes", comp.ModelReference.DisplayName)
	assert.Equal(t, "1.0.0", comp.ModelReference.Version)

	sparse := &component.ComponentDefinition{
		Component:      component.Component{Kind: "Job", Schema: `{}`},
		Model:          &model.ModelDefinition{DisplayName: "SparseOnly"},
		ModelReference: model.ModelReference{Name: "preserved-model", Version: "2.0.0"},
	}
	dehydratePatternV1beta1(&pattern.PatternFile{Components: []*component.ComponentDefinition{sparse}})
	assert.Nil(t, sparse.Model)
	assert.Equal(t, "preserved-model", sparse.ModelReference.Name)
	assert.Equal(t, "2.0.0", string(sparse.ModelReference.Version))
}

func TestLookupAddedComponents_BatchMissFallsBackToSingleQuery(t *testing.T) {
	t.Parallel()

	rm, _ := newTestRegistryManager(t)
	seedTestComponent(t, rm)      // Job (batch/v1, kubernetes)
	seedNamespaceComponent(t, rm) // Namespace (v1, kubernetes)

	cache := &registry.RegistryEntityCache{}
	initial := []component.ComponentDefinition{
		{Component: component.Component{Kind: "Job", Version: "batch/v1"}, ModelReference: model.ModelReference{Name: "kubernetes"}},
		{Component: component.Component{Kind: "Namespace", Version: "v1"}, ModelReference: model.ModelReference{Name: "kubernetes"}},
	}
	got := lookupAddedComponents(rm, initial, cache)
	require.Len(t, got, 2)
	require.NotNil(t, got[0])
	require.NotNil(t, got[1])

	// Register a new component after the model batch is already cached.
	seedKubernetesComponent(t, rm, "ConfigMap")

	// Reusing the stale model batch misses ConfigMap, so it must fall back to a per-component query.
	followUp := []component.ComponentDefinition{
		{Component: component.Component{Kind: "ConfigMap", Version: "v1"}, ModelReference: model.ModelReference{Name: "kubernetes"}},
	}
	followUpGot := lookupAddedComponents(rm, followUp, cache)
	require.Len(t, followUpGot, 1)
	resolved, ok := followUpGot[0].(*v1beta3comp.ComponentDefinition)
	require.True(t, ok)
	assert.Equal(t, "ConfigMap", resolved.Component.Kind)

	// Also verify addedComponentModelKey preserves ModelReference.Model.Version and normalizes "*".
	assert.Equal(t, componentModelKey{modelName: "kubernetes", modelVersion: "1.28.0"}, addedComponentModelKey(component.ComponentDefinition{
		ModelReference: model.ModelReference{Name: "kubernetes", Model: model.Model{Version: "1.28.0"}},
	}))
	assert.Equal(t, componentModelKey{modelName: "kubernetes", modelVersion: ""}, addedComponentModelKey(component.ComponentDefinition{
		ModelReference: model.ModelReference{Name: "kubernetes", Model: model.Model{Version: "*"}},
	}))
}
