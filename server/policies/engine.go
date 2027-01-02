package policies

import (
	"context"

	"github.com/meshery/schemas/models/v1beta1/pattern"
	"github.com/meshery/schemas/models/v1beta2/relationship"
)

// Logger is the minimal subset of meshkit/logger.Handler that the engine uses.
// Declared here so js/wasm builds don't transitively pull in gorm/logrus via
// the full Handler interface.
type Logger interface {
	Info(args ...any)
	Warnf(format string, args ...any)
}

// GoEngine is the native Go policy evaluation engine.
type GoEngine struct {
	policies []RelationshipPolicy
	log      Logger
}

// NewGoEngine creates a new Go policy engine with all built-in policies registered.
func NewGoEngine(log Logger) *GoEngine {
	return &GoEngine{
		log: log,
		policies: []RelationshipPolicy{
			&MatchLabelsPolicy{},
			&AliasPolicy{},
			&EdgeNonBindingPolicy{},
			&EdgeBindingPolicy{},
			&HierarchicalParentChildPolicy{},
			&HierarchicalWalletPolicy{},
		},
	}
}

// ConvertRelationships converts entity interfaces to typed relationship definitions.
func ConvertRelationships(registeredRelationships []interface{}) []*relationship.RelationshipDefinition {
	var rels []*relationship.RelationshipDefinition
	for _, r := range registeredRelationships {
		switch v := r.(type) {
		case *relationship.RelationshipDefinition:
			rels = append(rels, v)
		case relationship.RelationshipDefinition:
			rels = append(rels, &v)
		default:
			if bridged := bridgeRelationship(r); bridged != nil {
				rels = append(rels, bridged)
			}
		}
	}
	return rels
}

// EvaluateDesign evaluates a design file using the Go policy engine.
// It returns ctx.Err() if ctx is cancelled before or during evaluation.
func (e *GoEngine) EvaluateDesign(
	ctx context.Context,
	design pattern.PatternFile,
	registeredRelationships []*relationship.RelationshipDefinition,
	opts ...EvaluateOption,
) (pattern.EvaluationResponse, error) {
	if err := ctx.Err(); err != nil {
		return pattern.EvaluationResponse{}, err
	}

	var options evaluateOptions
	for _, opt := range opts {
		opt(&options)
	}

	var resp pattern.EvaluationResponse

	// Ensure ModelReference fields are populated for all components.
	// Some designs from cloud only have Model set, not ModelReference.
	for _, comp := range design.Components {
		if comp == nil {
			continue
		}
		if comp.ModelReference.Name == "" && comp.Model != nil {
			comp.ModelReference.Name = comp.Model.Name
		}
		if comp.ModelReference.Registrant.Kind == "" && comp.Model != nil {
			comp.ModelReference.Registrant.Kind = comp.Model.Registrant.Kind
		}
	}

	modelsInDesign := getModelsInDesign(&design)
	relsInScope := filterRelationshipsInScope(registeredRelationships, modelsInDesign, &design)

	e.log.Info("models in design: ", len(modelsInDesign), ", registered rels: ", len(registeredRelationships), ", rels in scope: ", len(relsInScope))

	resultDesign, allActions, err := e.evaluate(ctx, &design, relsInScope)
	if err != nil {
		return pattern.EvaluationResponse{}, err
	}

	resp.Design = *resultDesign

	for _, action := range allActions {
		resp.Actions = append(resp.Actions, action.toPatternAction())
	}

	resp.Trace = buildTrace(allActions, &design, resultDesign)
	if options.removalReasons {
		resp.Trace.PolicyActions = e.removalReasons(allActions, &design)
	}

	if err := ctx.Err(); err != nil {
		return pattern.EvaluationResponse{}, err
	}

	return resp, nil
}

// evaluate runs the full evaluation pipeline on a design.
func (e *GoEngine) evaluate(ctx context.Context, design *pattern.PatternFile, relsInScope []*relationship.RelationshipDefinition) (*pattern.PatternFile, []PolicyAction, error) {
	var allActions []PolicyAction

	// Phase 1: Validate existing relationships.
	for _, policy := range e.policies {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		validationActions := validateRelationshipsInDesign(design, policy)
		allActions = append(allActions, validationActions...)
	}

	designWithValidatedRels, errs := applyActionsToDesign(design, allActions)
	e.logPatchErrors(errs)

	// Phase 2: Identify new relationships.
	var identifyActions []PolicyAction
	for _, policy := range e.policies {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		actions := identifyRelationshipsInDesign(designWithValidatedRels, relsInScope, policy)
		identifyActions = append(identifyActions, actions...)
	}

	combinedActions := append(allActions, identifyActions...)
	designWithIdentified, errs := applyActionsToDesign(design, combinedActions)
	e.logPatchErrors(errs)

	// Phase 2.5: Identify inventory parents the design is missing,
	// such as the Namespace of a namespaced resource.
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	inventoryActions := identifyInventoryAdditions(designWithIdentified, relsInScope)
	if len(inventoryActions) > 0 {
		combinedActions = append(combinedActions, inventoryActions...)
		designWithIdentified, errs = applyActionsToDesign(design, combinedActions)
		e.logPatchErrors(errs)
	}

	// Phase 3: Generate and apply actions.
	var phaseActions []PolicyAction
	for _, policy := range e.policies {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		actions := generateActionsToApplyOnDesign(designWithIdentified, policy)
		phaseActions = append(phaseActions, actions...)
	}
	phaseActions, errs = dropUnholdableEnvelopeUpdates(designWithIdentified, phaseActions)
	e.logPatchErrors(errs)

	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}

	allActions = append(allActions, identifyActions...)
	allActions = append(allActions, inventoryActions...)
	allActions = append(allActions, phaseActions...)

	finalDesign, errs := applyActionsToDesign(designWithIdentified, phaseActions)
	e.logPatchErrors(errs)

	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}

	e.log.Info("evaluation complete: ", len(finalDesign.Relationships), " relationships, ", len(allActions), " actions")

	return finalDesign, allActions, nil
}

// logPatchErrors reports patches that could not be applied. A failed patch
// leaves the mutated field at its previous value, so the next evaluation
// re-emits the same action; without this the only symptom is an evaluation that
// never converges, with the underlying cause lost.
func (e *GoEngine) logPatchErrors(errs []error) {
	for _, err := range errs {
		e.log.Warnf("relationship mutation not applied: %v", err)
	}
}

// buildTrace constructs a Trace from the actions produced during evaluation.
func buildTrace(actions []PolicyAction, originalDesign, finalDesign *pattern.PatternFile) pattern.Trace {
	var trace pattern.Trace
	updatedCompIDs := make(map[string]bool)
	updatedRelIDs := make(map[string]bool)

	for _, action := range actions {
		switch action.Op {
		case AddComponentOp:
			if action.Component != nil {
				trace.ComponentsAdded = append(trace.ComponentsAdded, *action.Component)
			}

		case DeleteComponentOp:
			comp := componentDeclarationByID(originalDesign, action.ID)
			if comp != nil {
				trace.ComponentsRemoved = append(trace.ComponentsRemoved, *comp)
			}

		case UpdateComponentOp, UpdateComponentConfigurationOp, RemoveComponentConfigurationOp:
			if action.ID == "" || updatedCompIDs[action.ID] {
				continue
			}
			updatedCompIDs[action.ID] = true
			// Look up from finalDesign so a component also deleted in the same
			// evaluation resolves to nil and is excluded from ComponentsUpdated.
			comp := componentDeclarationByID(finalDesign, action.ID)
			if comp != nil {
				trace.ComponentsUpdated = append(trace.ComponentsUpdated, *comp)
			}

		case AddRelationshipOp:
			if action.Relationship != nil {
				trace.RelationshipsAdded = append(trace.RelationshipsAdded, *action.Relationship)
			}

		case DeleteRelationshipOp:
			if action.Relationship != nil {
				trace.RelationshipsRemoved = append(trace.RelationshipsRemoved, *action.Relationship)
			} else {
				rel := findRelationshipByID(originalDesign, action.ID)
				if rel != nil {
					trace.RelationshipsRemoved = append(trace.RelationshipsRemoved, *rel)
				}
			}

		case UpdateRelationshipOp:
			if action.ID == "" || updatedRelIDs[action.ID] {
				continue
			}
			rel := findRelationshipByID(finalDesign, action.ID)
			if rel == nil {
				continue
			}
			updatedRelIDs[action.ID] = true
			trace.RelationshipsUpdated = append(trace.RelationshipsUpdated, *rel)
		}
	}
	return trace
}
