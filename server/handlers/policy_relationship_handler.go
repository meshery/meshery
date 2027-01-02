package handlers

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/Masterminds/semver/v3"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/pattern/utils"
	gopolicies "github.com/meshery/meshery/server/policies"
	legacycoremodel "github.com/meshery/schemas/models/core"
	"github.com/meshery/schemas/models/v1beta1/capability"
	"github.com/meshery/schemas/models/v1beta1/component"
	"github.com/meshery/schemas/models/v1beta1/pattern"
	coremodelv1beta2 "github.com/meshery/schemas/models/v1beta2/core"
	"github.com/meshery/schemas/models/v1beta2/relationship"
	componentv1beta3 "github.com/meshery/schemas/models/v1beta3/component"

	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/events"

	"github.com/meshery/meshkit/models/meshmodel/registry"
	regv1alpha3 "github.com/meshery/meshkit/models/meshmodel/registry/v1alpha3"
	regv1beta1 "github.com/meshery/meshkit/models/meshmodel/registry/v1beta1"
	patternHelpers "github.com/meshery/meshkit/models/patterns"
	mutils "github.com/meshery/meshkit/utils"
	"github.com/spf13/viper"
)

const RELATIONSHIP_SUBTYPE_ALIAS = "alias"

// Aliasses Are not resolved
func parseRelationshipToAlias(relationshipDeclaration relationship.RelationshipDefinition) (coremodelv1beta2.NonResolvedAlias, bool) {

	alias := coremodelv1beta2.NonResolvedAlias{}

	if relationshipDeclaration.SubType != RELATIONSHIP_SUBTYPE_ALIAS {
		return alias, false
	}

	if relationshipDeclaration.Selectors == nil {
		return alias, false
	}
	selectors := *relationshipDeclaration.Selectors

	if len(selectors) == 0 {
		return alias, false
	}

	selector := selectors[0]
	fromSet := selector.Allow.From
	toSet := selector.Allow.To

	if len(fromSet) == 0 || len(toSet) == 0 {
		return alias, false
	}

	from := fromSet[0]
	to := toSet[0]
	if from.RelationshipDefinitionSelectorsPatch == nil || from.RelationshipDefinitionSelectorsPatch.MutatedRef == nil {
		return alias, false
	}
	mutatedRefs := *from.RelationshipDefinitionSelectorsPatch.MutatedRef

	if len(mutatedRefs) == 0 {
		return alias, false
	}

	if to.ID == nil || from.ID == nil {
		return alias, false
	}

	alias.ImmediateParentId = *to.ID
	alias.AliasComponentId = *from.ID
	alias.RelationshipId = relationshipDeclaration.ID
	alias.ImmediateRefFieldPath = mutatedRefs[0]

	return alias, true

}

func ParseComponentToAlias(component component.ComponentDefinition, relationships []*relationship.RelationshipDefinition) (coremodelv1beta2.NonResolvedAlias, bool) {

	for _, relationship := range relationships {
		alias, ok := parseRelationshipToAlias(*relationship)
		if !ok {
			continue
		}

		if alias.AliasComponentId == component.ID {
			return alias, true
		}
	}

	return coremodelv1beta2.NonResolvedAlias{}, false
}

// getComponentById retrieves a component from the design by its ID
func getComponentById(design pattern.PatternFile, id legacycoremodel.Uuid) *component.ComponentDefinition {
	for _, comp := range design.Components {
		if comp == nil {
			continue
		}
		if comp.ID == id {
			return comp
		}
	}
	return nil
}

func ResolveAlias(nonResolvedAlias coremodelv1beta2.NonResolvedAlias, currentNonResolved coremodelv1beta2.NonResolvedAlias, path []string, design pattern.PatternFile) coremodelv1beta2.ResolvedAlias {
	return resolveAlias(nonResolvedAlias, currentNonResolved, path, design, make(map[legacycoremodel.Uuid]struct{}))
}

func resolveAlias(nonResolvedAlias coremodelv1beta2.NonResolvedAlias, currentNonResolved coremodelv1beta2.NonResolvedAlias, path []string, design pattern.PatternFile, visited map[legacycoremodel.Uuid]struct{}) coremodelv1beta2.ResolvedAlias {
	visited[currentNonResolved.AliasComponentId] = struct{}{}

	parentComponent := getComponentById(design, currentNonResolved.ImmediateParentId)
	if parentComponent == nil {
		return coremodelv1beta2.ResolvedAliasFromNonResolved(nonResolvedAlias, currentNonResolved.ImmediateParentId, path)
	}

	parentAlias, ok := ParseComponentToAlias(*parentComponent, design.Relationships)

	if !ok {

		return coremodelv1beta2.ResolvedAliasFromNonResolved(nonResolvedAlias, currentNonResolved.ImmediateParentId, path)

	}

	if _, seen := visited[parentAlias.AliasComponentId]; seen {
		return coremodelv1beta2.ResolvedAliasFromNonResolved(nonResolvedAlias, currentNonResolved.ImmediateParentId, path)
	}

	// slicing from 1 to remove "configuration" prefix when building the resolved ref
	// so we dont get something like configuration,spec,configuration , containers , _
	// appending to aprentAlias.ImmediateReffiled , than path , because this a recursive function it will otherwise build the path in reverse
	return resolveAlias(nonResolvedAlias, parentAlias, append(parentAlias.ImmediateRefFieldPath, path[1:]...), design, visited)
}

func ResolveAliasesInDesign(design pattern.PatternFile) map[string]coremodelv1beta2.ResolvedAlias {

	resolvedAliases := make(map[string]coremodelv1beta2.ResolvedAlias)

	for _, relationship := range design.Relationships {
		nonResolvedalias, ok := parseRelationshipToAlias(*relationship)
		if ok {
			resolvedAlias := ResolveAlias(nonResolvedalias, nonResolvedalias, nonResolvedalias.ImmediateRefFieldPath, design)
			resolvedAliases[resolvedAlias.AliasComponentId.String()] = resolvedAlias
		}
	}

	return resolvedAliases

}

// mergeTraceUnique appends trace entries from src into dst, skipping duplicates by ID.
func mergeTraceUnique(dst, src *pattern.Trace) {
	compSeen := make(map[legacycoremodel.Uuid]bool)
	for _, c := range dst.ComponentsAdded {
		compSeen[c.ID] = true
	}
	for _, c := range dst.ComponentsUpdated {
		compSeen[c.ID] = true
	}
	for _, c := range dst.ComponentsRemoved {
		compSeen[c.ID] = true
	}
	relSeen := make(map[legacycoremodel.Uuid]bool)
	for _, r := range dst.RelationshipsAdded {
		relSeen[r.ID] = true
	}
	for _, r := range dst.RelationshipsUpdated {
		relSeen[r.ID] = true
	}
	for _, r := range dst.RelationshipsRemoved {
		relSeen[r.ID] = true
	}

	for _, c := range src.ComponentsAdded {
		if !compSeen[c.ID] {
			compSeen[c.ID] = true
			dst.ComponentsAdded = append(dst.ComponentsAdded, c)
		}
	}
	for _, c := range src.ComponentsRemoved {
		if !compSeen[c.ID] {
			compSeen[c.ID] = true
			dst.ComponentsRemoved = append(dst.ComponentsRemoved, c)
		}
	}
	// A component mutated again by a later pass must report its newer snapshot,
	// otherwise the trace describes an older state than the design it ships
	// with. The cross-list compSeen guard still applies to the first sighting.
	for _, c := range src.ComponentsUpdated {
		replaced := false
		for i := range dst.ComponentsUpdated {
			if dst.ComponentsUpdated[i].ID == c.ID {
				dst.ComponentsUpdated[i] = c
				replaced = true
				break
			}
		}
		if !replaced && !compSeen[c.ID] {
			compSeen[c.ID] = true
			dst.ComponentsUpdated = append(dst.ComponentsUpdated, c)
		}
	}
	for _, r := range src.RelationshipsAdded {
		if !relSeen[r.ID] {
			relSeen[r.ID] = true
			dst.RelationshipsAdded = append(dst.RelationshipsAdded, r)
		}
	}
	for _, r := range src.RelationshipsRemoved {
		if !relSeen[r.ID] {
			relSeen[r.ID] = true
			dst.RelationshipsRemoved = append(dst.RelationshipsRemoved, r)
		}
	}
	for _, r := range src.RelationshipsUpdated {
		if !relSeen[r.ID] {
			relSeen[r.ID] = true
			dst.RelationshipsUpdated = append(dst.RelationshipsUpdated, r)
		}
	}
	// Policy actions have no ID. Two in one pass can read the same and still
	// be separate, so only those of earlier passes are skipped.
	earlierActions := dst.PolicyActions
	for _, action := range src.PolicyActions {
		if !slices.Contains(earlierActions, action) {
			dst.PolicyActions = append(dst.PolicyActions, action)
		}
	}
}

// deduplicateActions removes duplicate actions by (op, id, path) key.
//
// The path is part of the key because one component can legitimately be
// mutated at several paths in a single evaluation, and keying on (op, id)
// alone collapsed those into the first one. For a key that does repeat - the
// same component and path mutated again by a later pass - the later action
// wins and keeps the earlier one's position, so the reported value matches the
// design that ships with it rather than the first pass's intermediate value.
// Ops that carry no path, such as add and delete, serialize to an empty path
// and so keep their original (op, id) behaviour.
func deduplicateActions(actions []pattern.Action) []pattern.Action {
	type key struct {
		op   string
		id   string
		path string
	}
	seen := make(map[key]int)
	var result []pattern.Action
	for _, a := range actions {
		id := ""
		if a.Value != nil {
			if v, ok := a.Value["id"]; ok {
				if s, ok := v.(string); ok {
					id = s
				}
			}
			// For add_component/add_relationship, the id is inside "item"
			if id == "" {
				if item, ok := a.Value["item"].(map[string]interface{}); ok {
					if v, ok := item["id"]; ok {
						if s, ok := v.(string); ok {
							id = s
						}
					}
				}
			}
		}
		path := ""
		if a.Value != nil {
			if v, ok := a.Value["path"]; ok {
				// JSON rather than %v: fmt renders both ["spec", "a b"] and
				// ["spec a", "b"] as "[spec a b]", which would collapse two
				// distinct updates into one.
				if encoded, err := json.Marshal(v); err == nil {
					path = string(encoded)
				} else {
					path = fmt.Sprintf("%v", v)
				}
			}
		}
		k := key{op: a.Op, id: id, path: path}
		if idx, ok := seen[k]; ok {
			result[idx] = a
			continue
		}
		seen[k] = len(result)
		result = append(result, a)
	}
	return result
}

// doesntNeedReeval reports whether an evaluation produced no action whose effect
// a later pass could still depend on. Component mutations qualify: side effects
// for every relationship are generated against the pre-patch design and applied
// afterwards, so a relationship reading a field another relationship mutates
// sees the stale value until the next pass. update_component is listed for the
// same reason as update_component_configuration - the two differ only in
// whether the mutated path addresses the component envelope or its
// configuration, so leaving it out left envelope mutations unconverged where
// configuration mutations converge.
func doesntNeedReeval(response pattern.EvaluationResponse) bool {

	for _, action := range response.Actions {
		switch action.Op {
		case "delete_component", "add_component", "update_component", "update_component_configuration":
			return false
		}
	}

	return true
}

// designGraphJSON encodes the components and relationships of a design, the
// part of a pass's input that its actions change. A pass that leaves them
// unchanged hands the next pass the same input, so running it cannot progress -
// as with an update_component to a key the component envelope cannot hold.
func designGraphJSON(design pattern.PatternFile) ([]byte, error) {
	return json.Marshal(struct {
		Components    []*component.ComponentDefinition       `json:"components"`
		Relationships []*relationship.RelationshipDefinition `json:"relationships"`
	}{design.Components, design.Relationships})
}

// MAX_RE_EVALUATION_DEPTH is the maximum number of re-evaluation passes. The loop also
// stops early when the caller's evalIterations limit is reached, when the response
// contains no further re-evaluation-triggering actions, or when a pass leaves the
// design's components and relationships unchanged. Reaching this depth limit logs a
// warning and returns a partial result.
const MAX_RE_EVALUATION_DEPTH = 5

// defaultPolicyEvalTimeout bounds a single evaluation. Override via POLICY_EVAL_TIMEOUT.
const defaultPolicyEvalTimeout = 3 * time.Minute

var errEvalTimeout = errors.New("relationship policy evaluation timed out")

// relationshipChangeCounts classifies the relationship actions an evaluation
// produced. The ops are the gopolicies action constants carried in
// pattern.Action.Op:
//
//   - add_relationship    -> relationshipsAdded
//   - delete_relationship -> relationshipsRemoved
//   - update_relationship -> relationshipsUpdated
//
// Component ops (add_component, delete_component, update_component,
// update_component_configuration, remove_component_configuration) are not
// relationship changes and are not counted.
func relationshipChangeCounts(actions []pattern.Action) (added, removed, updated int) {
	for _, action := range actions {
		switch action.Op {
		case gopolicies.AddRelationshipOp:
			added++
		case gopolicies.DeleteRelationshipOp:
			removed++
		case gopolicies.UpdateRelationshipOp:
			updated++
		}
	}
	return added, removed, updated
}

// policyEvaluationStatusCompleted is the evaluationStatus of an evaluation
// that returned a response. Failed or timed-out evaluations do not emit the
// success event this status belongs to.
const policyEvaluationStatusCompleted = "completed"

// buildPolicyEvaluationEventMetadata builds the metadata map emitted on
// the relationship-evaluation success event. It carries the design's
// identity and a summary of the evaluation - never the evaluated design,
// its trace or the raw evaluation response (#22764). Keys are camelCase
// and pinned by TestBuildPolicyEvaluationEventMetadata_*.
func buildPolicyEvaluationEventMetadata(resp pattern.EvaluationResponse, serverURL string, duration time.Duration) map[string]interface{} {
	design := resp.Design
	metadata := models.DesignEventIdentity(serverURL, design.ID, design.Name, string(design.Version))

	added, removed, updated := relationshipChangeCounts(resp.Actions)
	metadata[models.EventMetadataHistoryTitle] = fmt.Sprintf("%d changes made at version %s", len(resp.Actions), design.Version)
	metadata["relationshipsAdded"] = added
	metadata["relationshipsRemoved"] = removed
	metadata["relationshipsUpdated"] = updated
	metadata["evaluationStatus"] = policyEvaluationStatusCompleted
	metadata["evaluationDurationMs"] = duration.Milliseconds()
	if resp.Timestamp != nil {
		metadata["evaluatedAt"] = *resp.Timestamp
	}
	return metadata
}

// parsePolicyEvalTimeout reads a POLICY_EVAL_TIMEOUT value as a Go duration
// such as "90s" or "5m". An empty value means the default. A value that does
// not parse, or is not positive, returns the default and an error saying why
// it was ignored. That includes a bare number such as "300", which
// viper.GetDuration would read as 300ns (#24330).
func parsePolicyEvalTimeout(raw string) (time.Duration, error) {
	if raw == "" {
		return defaultPolicyEvalTimeout, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return defaultPolicyEvalTimeout, err
	}
	if d <= 0 {
		return defaultPolicyEvalTimeout, fmt.Errorf("duration must be positive, got %q", raw)
	}
	return d, nil
}

// policyEvalTimeout returns the timeout for one relationship evaluation. An
// invalid POLICY_EVAL_TIMEOUT falls back to the default and is logged once per
// Handler (h.policyEvalTimeoutWarnOnce), not once per evaluation.
func (h *Handler) policyEvalTimeout() time.Duration {
	raw := viper.GetString("POLICY_EVAL_TIMEOUT")
	d, err := parsePolicyEvalTimeout(raw)
	if err != nil && h.log != nil {
		h.policyEvalTimeoutWarnOnce.Do(func() {
			h.log.Warnf("ignoring POLICY_EVAL_TIMEOUT=%q (%v); using the default %s. Set a Go duration such as 5m.", raw, err, defaultPolicyEvalTimeout)
		})
	}
	return d
}

// EvaluateDesign evaluates the design based on the relationship policies.
// It returns ctx.Err() if ctx has already ended before evaluation starts or
// ends between passes. evalIterations is an upper bound on evaluation passes;
// the loop stops early if no re-evaluation-triggering actions remain.
func (h *Handler) EvaluateDesign(
	ctx context.Context,
	relationshipPolicyEvalPayload pattern.EvaluationRequest,
	evalIterations int,
) (pattern.EvaluationResponse, error) {
	if err := ctx.Err(); err != nil {
		return pattern.EvaluationResponse{}, err
	}

	// hydrate the design file components from the registry if needed.
	// meshkit's patternHelpers.HydratePattern is typed against
	// v1beta3/design.PatternFile but this evaluation-engine carve-out
	// still holds the design as v1beta1/pattern.PatternFile, so bridge
	// via a typed shallow copy only when a registry manager and components exist.
	if h.registryManager != nil && len(relationshipPolicyEvalPayload.Design.Components) > 0 {
		if bridged, bridgeErr := utils.PatternV1beta1ToV1beta3(&relationshipPolicyEvalPayload.Design); bridgeErr == nil && bridged != nil {
			nilComponentIndexes := make(map[int]bool)
			nonNilComponents := bridged.Components[:0]
			for i, comp := range bridged.Components {
				if comp == nil {
					nilComponentIndexes[i] = true
					continue
				}
				nonNilComponents = append(nonNilComponents, comp)
			}
			bridged.Components = nonNilComponents
			if hydrateErrs := patternHelpers.HydratePattern(bridged, h.registryManager); len(hydrateErrs) > 0 {
				if h.log != nil {
					h.log.Warnf("failed to hydrate pattern for evaluation: %v", hydrateErrs)
				}
			}
			if roundtripped, rtErr := utils.PatternV1beta3ToV1beta1(bridged); rtErr == nil && roundtripped != nil {
				expectedNonNil := len(relationshipPolicyEvalPayload.Design.Components) - len(nilComponentIndexes)
				if len(nilComponentIndexes) == 0 {
					relationshipPolicyEvalPayload.Design = *roundtripped
				} else if len(roundtripped.Components) != expectedNonNil {
					if h.log != nil {
						h.log.Warnf("hydration round-trip component count mismatch (got %d, want %d); evaluation will proceed against the pre-hydration design", len(roundtripped.Components), expectedNonNil)
					}
				} else {
					restoredComponents := make([]*component.ComponentDefinition, len(relationshipPolicyEvalPayload.Design.Components))
					validIndex := 0
					for i := range restoredComponents {
						if nilComponentIndexes[i] {
							continue
						}
						restoredComponents[i] = roundtripped.Components[validIndex]
						validIndex++
					}
					roundtripped.Components = restoredComponents
					relationshipPolicyEvalPayload.Design = *roundtripped
				}
			} else if rtErr != nil {
				if h.log != nil {
					h.log.Warnf("failed v1beta3→v1beta1 round-trip after Hydrate; evaluation will proceed against the pre-hydration design: %v", rtErr)
				}
			}
		} else if bridgeErr != nil {
			if h.log != nil {
				h.log.Warnf("failed to bridge pattern for evaluation: %v", bridgeErr)
			}
		}
	}

	if h.log != nil {
		defer mutils.TrackTime(h.log, time.Now(), "EvaluateDesign")
	}

	var lastEvaluationResponse pattern.EvaluationResponse
	lastEvaluationResponse.Design = relationshipPolicyEvalPayload.Design
	options := relationshipPolicyEvalPayload.Options
	returnDiffOnly := options != nil && options.ReturnDiffOnly != nil && *options.ReturnDiffOnly
	enableTrace := options != nil && options.EnableTrace != nil && *options.EnableTrace
	var evaluateOptions []gopolicies.EvaluateOption
	if enableTrace {
		evaluateOptions = append(evaluateOptions, gopolicies.WithRemovalReasons())
	}
	var inputRelationships []relationshipSnapshot
	if returnDiffOnly {
		var err error
		inputRelationships, err = snapshotActiveRelationships(lastEvaluationResponse.Design.Relationships)
		if err != nil {
			return pattern.EvaluationResponse{}, err
		}
	}

	hydratedAdditionIDs := make(map[legacycoremodel.Uuid]bool)
	registryCache := &registry.RegistryEntityCache{}
	// Pre-fetch and convert registered relationships once, outside the re-evaluation loop.
	var convertedRels []*relationship.RelationshipDefinition
	if h.registryManager != nil {
		registeredRels, _, _, relErr := h.registryManager.GetEntities(&regv1alpha3.RelationshipFilter{})
		if relErr != nil {
			return lastEvaluationResponse, fmt.Errorf("failed to get registered relationships: %w", relErr)
		}
		relInterfaces := make([]interface{}, len(registeredRels))
		for idx, r := range registeredRels {
			relInterfaces[idx] = r
		}
		convertedRels = gopolicies.ConvertRelationships(relInterfaces)
	}

	for i := range MAX_RE_EVALUATION_DEPTH {
		if err := ctx.Err(); err != nil {
			return pattern.EvaluationResponse{}, err
		}

		graphBefore, graphBeforeErr := designGraphJSON(lastEvaluationResponse.Design)

		evaluationResponse, err := h.GoEngine.EvaluateDesign(ctx, lastEvaluationResponse.Design, convertedRels, evaluateOptions...)
		if err != nil {
			if h.log != nil {
				h.log.Debug(err)
			}
			// log an event
			return pattern.EvaluationResponse{}, err
		}

		// Save trace and clear it before processEvaluationResponseWithCache to prevent
		// it from replacing components with pre-patch versions from trace.
		// ComponentsAdded is kept for hydration (styles/icons).
		savedTrace := evaluationResponse.Trace
		evaluationResponse.Trace = pattern.Trace{
			ComponentsAdded: savedTrace.ComponentsAdded,
		}
		_ = processEvaluationResponseWithCache(h.registryManager, &evaluationResponse, registryCache)
		if returnDiffOnly {
			for _, comp := range evaluationResponse.Trace.ComponentsAdded {
				hydratedAdditionIDs[comp.ID] = true
			}
		}
		evaluationResponse.Trace = savedTrace

		evaluatedAliases := ResolveAliasesInDesign(evaluationResponse.Design)
		if evaluationResponse.Design.Metadata == nil {
			evaluationResponse.Design.Metadata = &pattern.PatternFile_Metadata{}
		}
		evaluationResponse.Design.Metadata.ResolvedAliases = utils.ResolvedAliasesV1beta2ToV1beta1(&evaluatedAliases)

		lastEvaluationResponse.Design = evaluationResponse.Design
		lastEvaluationResponse.Actions = append(lastEvaluationResponse.Actions, evaluationResponse.Actions...)
		mergeTraceUnique(&lastEvaluationResponse.Trace, &evaluationResponse.Trace)

		graphAfter, graphAfterErr := designGraphJSON(evaluationResponse.Design)
		designUnchanged := graphBeforeErr == nil && graphAfterErr == nil && bytes.Equal(graphBefore, graphAfter)

		if evalIterations == i+1 || doesntNeedReeval(evaluationResponse) || designUnchanged {
			if h.log != nil {
				h.log.Info("Evaluation completed in iteration ", i+1)
			}
			break
		}
		if i == (MAX_RE_EVALUATION_DEPTH - 1) {
			if h.log != nil {
				h.log.Warnf("Evaluation depth limit of %d reached; returning partial result", MAX_RE_EVALUATION_DEPTH)
			}
			break
		}

	}

	// Explain missing relationships once, against the settled design. A pair
	// that fails in one pass can match in the next, after a patch. The design is
	// already evaluated, so a failure here only leaves out these reasons. The
	// check before returning still ends a canceled request.
	if enableTrace {
		unmatched, err := h.GoEngine.ExplainUnmatched(ctx, &lastEvaluationResponse.Design, convertedRels)
		if err != nil && h.log != nil {
			h.log.Warnf("failed to explain unmatched relationships: %v", err)
		}
		lastEvaluationResponse.Trace.PolicyActions = append(lastEvaluationResponse.Trace.PolicyActions, unmatched...)
	}

	currentTime := time.Now()
	lastEvaluationResponse.Timestamp = &currentTime

	// Deduplicate actions by (op, id, path) to avoid duplicates from re-evaluation iterations.
	lastEvaluationResponse.Actions = deduplicateActions(lastEvaluationResponse.Actions)

	if returnDiffOnly {
		if err := projectEvaluationDiff(&lastEvaluationResponse, inputRelationships, hydratedAdditionIDs); err != nil {
			return pattern.EvaluationResponse{}, err
		}
	}

	// Dehydrate the design file components directly on v1beta1 to remove
	// schema, capabilities, and embedded model without a v1beta1↔v1beta3 round-trip.
	dehydratePatternV1beta1(&lastEvaluationResponse.Design)

	if err := ctx.Err(); err != nil {
		return pattern.EvaluationResponse{}, err
	}

	return lastEvaluationResponse, nil
}

type relationshipSnapshot struct {
	id   legacycoremodel.Uuid
	data []byte
}

func isActiveRelationship(rel *relationship.RelationshipDefinition) bool {
	return rel != nil && (rel.Status == nil || *rel.Status != relationship.Deleted)
}

// Snapshot the public JSON values before evaluation can mutate them. Changes to
// internal fields such as ModelId do not affect the response contract.
func snapshotActiveRelationships(relationships []*relationship.RelationshipDefinition) ([]relationshipSnapshot, error) {
	snapshots := make([]relationshipSnapshot, 0, len(relationships))
	for _, rel := range relationships {
		if !isActiveRelationship(rel) {
			continue
		}
		data, err := json.Marshal(rel)
		if err != nil {
			return nil, fmt.Errorf("snapshot relationship %s: %w", rel.ID, err)
		}
		snapshots = append(snapshots, relationshipSnapshot{id: rel.ID, data: data})
	}
	return snapshots, nil
}

// projectEvaluationDiff runs after the final Go engine pass, comparing the
// pre-evaluation active snapshot with the evaluated design to determine net changes.
func projectEvaluationDiff(response *pattern.EvaluationResponse, original []relationshipSnapshot, hydratedAdditionIDs map[legacycoremodel.Uuid]bool) error {
	before := make(map[legacycoremodel.Uuid][]byte, len(original))
	for _, rel := range original {
		if _, seen := before[rel.id]; !seen {
			before[rel.id] = rel.data
		}
	}
	visitedFinal := make(map[legacycoremodel.Uuid]bool, len(response.Design.Relationships))
	changed := []*relationship.RelationshipDefinition{}
	for _, rel := range response.Design.Relationships {
		if !isActiveRelationship(rel) || visitedFinal[rel.ID] {
			continue
		}
		visitedFinal[rel.ID] = true
		if previous, ok := before[rel.ID]; ok {
			current, err := json.Marshal(rel)
			if err != nil {
				return fmt.Errorf("compare relationship %s: %w", rel.ID, err)
			}
			if !bytes.Equal(previous, current) {
				changed = append(changed, rel)
			}
		} else {
			changed = append(changed, rel)
		}
	}
	for _, rel := range original {
		if visitedFinal[rel.id] {
			continue
		}
		visitedFinal[rel.id] = true
		var removed relationship.RelationshipDefinition
		if err := json.Unmarshal(rel.data, &removed); err != nil {
			return fmt.Errorf("restore removed relationship %s: %w", rel.id, err)
		}
		status := relationship.Deleted
		removed.Status = &status
		changed = append(changed, &removed)
	}

	response.Design.Relationships = changed

	components := []*component.ComponentDefinition{}
	for _, comp := range response.Design.Components {
		if comp != nil && hydratedAdditionIDs[comp.ID] {
			components = append(components, comp)
		}
	}
	response.Design.Components = components
	return nil
}

func dehydratePatternV1beta1(design *pattern.PatternFile) {
	if design == nil {
		return
	}
	for _, comp := range design.Components {
		if comp == nil {
			continue
		}
		comp.Component.Schema = ""
		comp.Capabilities = nil
		if comp.Model != nil {
			if ref := comp.Model.ToReference(); ref.Name != "" {
				comp.ModelReference = ref
			}
		}
		comp.Model = nil
	}
}

func processEvaluationResponse(reg *registry.RegistryManager, evalResponse *pattern.EvaluationResponse) []*component.ComponentDefinition {
	return processEvaluationResponseWithCache(reg, evalResponse, &registry.RegistryEntityCache{})
}

type componentModelKey struct {
	modelName    string
	modelVersion string
}

type componentKindVersionKey struct {
	kind       string
	apiVersion string
}

type batchedModelIndex struct {
	byKindAndVersion map[componentKindVersionKey]interface{}
	byKindOnly       map[string]interface{}
}

func addedComponentModelKey(cmp component.ComponentDefinition) componentModelKey {
	if cmp.Model != nil {
		ver := cmp.Model.Model.Version
		if ver == "*" {
			ver = ""
		}
		return componentModelKey{
			modelName:    cmp.Model.Name,
			modelVersion: ver,
		}
	}
	// Use ModelReference.Model.Version (the registrant model version queried by
	// ComponentFilter.Version) rather than ModelReference.Version (schema version).
	ver := cmp.ModelReference.Model.Version
	if ver == "*" {
		ver = ""
	}
	return componentModelKey{
		modelName:    cmp.ModelReference.Name,
		modelVersion: ver,
	}
}

// lookupAddedComponents resolves registry definitions for ComponentsAdded,
// batching into one GetEntitiesMemoized call per (modelName, modelVersion)
// whenever multiple distinct (kind, apiVersion) components share a model,
// and reusing a non-empty cached model batch for single-component lookups.
// Batch errors and misses fall back to a per-component query.
func lookupAddedComponents(
	reg *registry.RegistryManager,
	added []component.ComponentDefinition,
	registryCache *registry.RegistryEntityCache,
) []interface{} {
	results := make([]interface{}, len(added))
	if reg == nil || len(added) == 0 {
		return results
	}
	if registryCache == nil {
		registryCache = &registry.RegistryEntityCache{}
	}

	distinctByModel := make(map[componentModelKey]map[componentKindVersionKey]struct{})
	modelKeys := make([]componentModelKey, len(added))
	for i, cmp := range added {
		mk := addedComponentModelKey(cmp)
		modelKeys[i] = mk
		if mk.modelName == "" || mk.modelName == "all" {
			continue
		}
		kinds, ok := distinctByModel[mk]
		if !ok {
			kinds = make(map[componentKindVersionKey]struct{})
			distinctByModel[mk] = kinds
		}
		kinds[componentKindVersionKey{kind: cmp.Component.Kind, apiVersion: cmp.Component.Version}] = struct{}{}
	}

	batched := make(map[componentModelKey]*batchedModelIndex)
	for mk, kinds := range distinctByModel {
		batchFilter := &regv1beta1.ComponentFilter{
			ModelName: mk.modelName,
			Version:   mk.modelVersion,
			Trim:      true,
		}
		cached, ok := registryCache.Get(batchFilter)
		if !ok || len(cached.Entities) == 0 {
			if len(kinds) < 2 {
				continue
			}
			var err error
			cached.Entities, _, _, err = reg.GetEntitiesMemoized(batchFilter, registryCache)
			if err != nil {
				continue
			}
		}
		entities := cached.Entities
		idx := &batchedModelIndex{
			byKindAndVersion: make(map[componentKindVersionKey]interface{}, len(entities)),
			byKindOnly:       make(map[string]interface{}, len(entities)),
		}
		for _, entity := range entities {
			src, ok := entity.(*componentv1beta3.ComponentDefinition)
			if !ok || src == nil {
				continue
			}
			kv := componentKindVersionKey{kind: src.Component.Kind, apiVersion: src.Component.Version}
			if _, exists := idx.byKindAndVersion[kv]; !exists {
				idx.byKindAndVersion[kv] = entity
			}
			if _, exists := idx.byKindOnly[src.Component.Kind]; !exists {
				idx.byKindOnly[src.Component.Kind] = entity
			}
		}
		batched[mk] = idx
	}

	for i, cmp := range added {
		mk := modelKeys[i]
		if idx, ok := batched[mk]; ok {
			var matched interface{}
			if cmp.Component.Version != "" {
				matched = idx.byKindAndVersion[componentKindVersionKey{
					kind:       cmp.Component.Kind,
					apiVersion: cmp.Component.Version,
				}]
			} else {
				matched = idx.byKindOnly[cmp.Component.Kind]
			}
			if matched != nil {
				results[i] = matched
				continue
			}
		}

		compFilter := &regv1beta1.ComponentFilter{
			Name:       cmp.Component.Kind,
			APIVersion: cmp.Component.Version,
			ModelName:  mk.modelName,
			Version:    mk.modelVersion,
			Limit:      1,
			Trim:       true,
		}
		entities, _, _, _ := reg.GetEntitiesMemoized(compFilter, registryCache)
		if len(entities) > 0 {
			results[i] = entities[0]
		}
	}

	return results
}

func processEvaluationResponseWithCache(
	reg *registry.RegistryManager,
	evalResponse *pattern.EvaluationResponse,
	registryCache *registry.RegistryEntityCache,
) []*component.ComponentDefinition {

	compsUpdated := []component.ComponentDefinition{}
	compsAdded := []component.ComponentDefinition{}

	// Bump the version of design
	oldVersion, versionParseErr := semver.NewVersion(evalResponse.Design.Version)
	if versionParseErr != nil {
		oldVersion = semver.MustParse("0.0.0")
	}

	newVersion := oldVersion.IncPatch()
	evalResponse.Design.Version = newVersion.String()

	// components which were added by the evaluator based on the relationship definition, but doesn't exist in the registry.
	unknownComponents := []*component.ComponentDefinition{}

	// Hydrate (replace the partial definition with a complete declaration) the newly added components with the actual
	// component definition from the registry. and add a complete component declaration to the design.
	matchedEntities := lookupAddedComponents(reg, evalResponse.Trace.ComponentsAdded, registryCache)
	for i, cmp := range evalResponse.Trace.ComponentsAdded {
		_c := cmp

		_component, ok := registryComponentDefinitionToV1beta1(matchedEntities[i])
		if !ok {
			unknownComponents = append(unknownComponents, &_c)
			continue
		}

		originalStyles := _c.Styles
		_component.ID = _c.ID
		if _c.DisplayName != "" {
			_component.DisplayName = _c.DisplayName
		} else {
			_component.DisplayName = fmt.Sprintf("%s-%s", strings.ToLower(_component.DisplayName), utils.GetRandomAlphabetsOfDigit(3))
		}

		defaultCapabilities := []capability.Capability{} // only assign empty capabilities for component declarations
		// Preserve authoritative classification from the component registry definition.
		// Propagate annotation status only when explicitly marked on the synthesized component.
		if _c.Metadata.IsAnnotation {
			_component.Metadata.IsAnnotation = true
		}
		_component.Configuration = _c.Configuration
		_component.Capabilities = &defaultCapabilities
		if originalStyles != nil && originalStyles.Position != nil {
			// Shallow-copy Styles so assigning Position does not mutate the
			// cached registry entity aliased by registryComponentDefinitionToV1beta1.
			var stylesCopy legacycoremodel.ComponentStyles
			if _component.Styles != nil {
				stylesCopy = *_component.Styles
			}
			stylesCopy.Position = originalStyles.Position
			_component.Styles = &stylesCopy
		}
		compsAdded = append(compsAdded, *_component)
	}

	evalResponse.Trace.ComponentsAdded = compsAdded

	for _, component := range evalResponse.Trace.ComponentsUpdated {
		_c := component
		compsUpdated = append(compsUpdated, _c)
	}

	evalResponse.Trace.ComponentsUpdated = compsUpdated

	cmps := append(compsAdded, compsUpdated...)
	hydrateAddComponentActions(evalResponse.Actions, compsAdded)

	designComponents := evalResponse.Design.Components
	evalResponse.Design.Components = []*component.ComponentDefinition{}

	for _, cmp := range designComponents {
		if cmp == nil {
			evalResponse.Design.Components = append(evalResponse.Design.Components, nil)
			continue
		}
		_c := cmp

		for _, c := range cmps {
			if c.ID == _c.ID {
				_c = &c
				break
			}
		}

		evalResponse.Design.Components = append(evalResponse.Design.Components, _c)

	}

	return unknownComponents
}

func hydrateAddComponentActions(actions []pattern.Action, compsAdded []component.ComponentDefinition) {
	if len(actions) == 0 || len(compsAdded) == 0 {
		return
	}

	componentsByID := map[string]component.ComponentDefinition{}
	for _, comp := range compsAdded {
		componentsByID[comp.ID.String()] = comp
	}
	actionItemsByID := map[string]map[string]interface{}{}

	for idx := range actions {
		if actions[idx].Op != "add_component" {
			continue
		}
		id := actionItemID(actions[idx])
		if id == "" {
			continue
		}
		comp, ok := componentsByID[id]
		if !ok {
			continue
		}
		item, ok := actionItemsByID[id]
		if !ok {
			item, ok = componentDefinitionToMap(&comp)
			if !ok {
				continue
			}
			actionItemsByID[id] = item
		}
		if actions[idx].Value == nil {
			actions[idx].Value = map[string]interface{}{}
		}
		actions[idx].Value["item"] = item
	}
}

func actionItemID(action pattern.Action) string {
	if action.Value == nil {
		return ""
	}
	item, ok := action.Value["item"].(map[string]interface{})
	if !ok {
		return ""
	}
	id, ok := item["id"].(string)
	if !ok {
		return ""
	}
	return id
}

func componentDefinitionToMap(comp *component.ComponentDefinition) (map[string]interface{}, bool) {
	raw, err := json.Marshal(comp)
	if err != nil {
		return nil, false
	}
	var item map[string]interface{}
	if err := json.Unmarshal(raw, &item); err != nil {
		return nil, false
	}
	return item, true
}

// registryComponentDefinitionToV1beta1 bridges the v1beta3 ComponentDefinition
// the meshkit registry returns into the v1beta1 ComponentDefinition that
// pattern.PatternFile.Components is typed against. This handler — and every
// caller of processEvaluationResponse — operates on v1beta1; v1beta3 is only
// the registry's storage representation.
//
// Mechanism: a shallow field copy that keeps pointer- and reference-typed
// inner fields (Model, Styles, Capabilities, Configuration,
// Metadata.AdditionalProperties, ModelID) aliased across both versions, so
// later in-place mutations meshkit helpers (e.g.
// orchestration.EnrichComponentWithMesheryMetadata) might make through one
// of those pointers remain visible from the v1beta1 view. This parallels
// the existing models/pattern/utils.ComponentV1beta3ToV1beta2 bridge — same
// pattern, different target version.
//
// Why not json.Marshal/json.Unmarshal: a JSON round-trip silently drops
// fields whose tags differ across versions (already true today —
// v1beta1 uses `json:"created_at,omitempty"` while v1beta3 uses
// `json:"createdAt"`) and deep-clones the inner pointer targets, which
// breaks the alias contract the existing bridge documents. Future tag
// drift would compound the data loss with no compile-time signal.
func registryComponentDefinitionToV1beta1(entity interface{}) (*component.ComponentDefinition, bool) {
	if entity == nil {
		return nil, false
	}
	src, ok := entity.(*componentv1beta3.ComponentDefinition)
	if !ok || src == nil {
		return nil, false
	}
	if src.Component.Kind == "" {
		return nil, false
	}
	dst := &component.ComponentDefinition{
		ID:             src.ID,
		SchemaVersion:  src.SchemaVersion,
		Version:        src.Version,
		DisplayName:    src.DisplayName,
		Description:    src.Description,
		Format:         component.ComponentDefinitionFormat(src.Format),
		Model:          utils.ModelV1beta2ToV1beta1(src.Model),
		ModelReference: src.ModelReference,
		Styles:         src.Styles,
		Capabilities:   src.Capabilities,
		Metadata: component.ComponentDefinition_Metadata{
			Genealogy:             src.Metadata.Genealogy,
			IsAnnotation:          src.Metadata.IsAnnotation,
			IsNamespaced:          src.Metadata.IsNamespaced,
			Published:             src.Metadata.Published,
			InstanceDetails:       src.Metadata.InstanceDetails,
			ConfigurationUISchema: src.Metadata.ConfigurationUISchema,
			AdditionalProperties:  src.Metadata.AdditionalProperties,
		},
		Configuration: src.Configuration,
		Component: component.Component{
			Kind:    src.Component.Kind,
			Version: src.Component.Version,
			Schema:  src.Component.Schema,
		},
		CreatedAt: src.CreatedAt,
		UpdatedAt: src.UpdatedAt,
		ModelId:   src.ModelID,
	}
	if src.Status != nil {
		st := component.ComponentDefinitionStatus(*src.Status)
		dst.Status = &st
	}
	return dst, true
}

func evalContextError(ctx context.Context) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return errEvalTimeout
	}
	return ctx.Err()
}

// runRelationshipEvaluation runs eval behind a panic-recovery boundary,
// fans the result out to both the per-request channels and the coalescing
// tracker so the leader and coalesced followers unblock on every termination
// path (success, error, panic, timeout, cancellation), and returns the
// published result. It is the only publisher of the result. respCh and errCh
// must be buffered; exactly one of them receives a value.
//
// A panic inside EvaluateDesign (engine bug, malformed design, nil deref
// deep in the registry) used to crash the whole Meshery process: an
// unrecovered panic in a non-handler goroutine is fatal in Go, and
// gorilla/mux's per-request recovery does not extend to goroutines a
// handler spawns. In CI this manifested as the e2e suite cascading from
// one failed /relationships/evaluate call to ECONNREFUSED on every
// subsequent request. Centralising the recovery here keeps the server
// alive and lets the requesting client see a 500.
//
// Defined at package scope (rather than inlined as an anonymous goroutine)
// so the panic path is unit-testable without standing up the full HTTP
// handler dependency tree.
func runRelationshipEvaluation(
	ctx context.Context,
	log logger.Handler,
	tracker *evaluationTracker,
	designKey string,
	timeout time.Duration,
	eval func() (pattern.EvaluationResponse, error),
	respCh chan<- pattern.EvaluationResponse,
	errCh chan<- error,
) evalResult {
	if ctx.Err() != nil {
		result := evalResult{err: evalContextError(ctx), timeout: timeout}
		tracker.publish(designKey, result)
		errCh <- result.err
		return result
	}

	resultCh := make(chan evalResult, 1)
	go func() {
		defer func() {
			r := recover()
			if r == nil {
				return
			}
			// Stack stays server-side: ErrPolicyEval flows the inner error
			// string into the JSON longDescription returned to API clients,
			// so the full stack is logged here and only the panic value
			// propagates to errCh / coalesced followers / the response body.
			panicErr := fmt.Errorf("panic during relationship evaluation: %v", r)
			if log != nil {
				log.Error(fmt.Errorf("%s\n%s", panicErr.Error(), debug.Stack()))
			}
			resultCh <- evalResult{err: panicErr}
		}()
		resp, err := eval()
		resultCh <- evalResult{resp: resp, err: err}
	}()

	var result evalResult
	select {
	case <-ctx.Done():
	case result = <-resultCh:
	}
	// Both cases can be ready at once, so a result seen after ctx ended is discarded.
	if ctx.Err() != nil {
		result = evalResult{err: evalContextError(ctx)}
	}
	result.timeout = timeout

	tracker.publish(designKey, result)
	if result.err != nil {
		errCh <- result.err
		return result
	}
	respCh <- result.resp
	return result
}

func (h *Handler) EvaluateRelationshipPolicy(
	rw http.ResponseWriter,
	r *http.Request,
	_ *models.Preference,
	user *models.User,
	provider models.Provider,
) {
	if user == nil {
		writeJSONError(rw, "user unauthorized", http.StatusUnauthorized)
		return
	}
	if !h.requireProvider(rw, provider) {
		return
	}

	// evalCtx rejects a request that used up the timeout before it could join or
	// start an evaluation; the shared evaluation runs on its own timeout.
	evalTimeout := h.policyEvalTimeout()
	evalCtx, cancel := context.WithTimeout(r.Context(), evalTimeout)
	defer cancel()

	token, _ := evalCtx.Value(models.TokenCtxKey).(string)

	defer func() {
		_ = r.Body.Close()
	}()

	const maxPolicyPayloadSize = 4 << 20 // 4MB
	body, err := io.ReadAll(http.MaxBytesReader(rw, r.Body, maxPolicyPayloadSize))
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			if h.log != nil {
				h.log.Error(ErrRequestBody(err))
			}
			writeMeshkitError(rw, ErrRequestBody(err), http.StatusRequestEntityTooLarge)
			return
		}
		if h.log != nil {
			h.log.Error(ErrRequestBody(err))
		}
		writeMeshkitError(rw, ErrRequestBody(err), http.StatusBadRequest)
		return
	}

	if len(body) == 0 {
		err := fmt.Errorf("request body is empty")
		if h.log != nil {
			h.log.Error(ErrRequestBody(err))
		}
		writeMeshkitError(rw, ErrRequestBody(err), http.StatusBadRequest)
		return
	}

	relationshipPolicyEvalPayload := pattern.EvaluationRequest{}
	err = json.Unmarshal(body, &relationshipPolicyEvalPayload)
	if err != nil {
		if h.log != nil {
			h.log.Error(ErrDecoding(err, "design file"))
		}
		writeMeshkitError(rw, ErrDecoding(err, "design file"), http.StatusBadRequest)
		return
	}

	userUUID := user.ID
	var systemID legacycoremodel.Uuid
	if h.SystemID != nil {
		systemID = *h.SystemID
	}

	eventBuilder := events.NewEvent().FromSystem(systemID).FromOwner(userUUID).WithCategory("relationship").WithAction("evaluation")

	// decode the pattern file
	patternUUID := relationshipPolicyEvalPayload.Design.ID
	eventBuilder.ActedUpon(patternUUID)

	if evalCtx.Err() != nil {
		h.writeEvalCtxError(rw, evalCtx, evalTimeout)
		return
	}

	// Coalesce concurrent evaluations of the same design and payload (rage-click guard).
	bodyHash := sha256.Sum256(body)
	designKey := patternUUID.String() + ":" + hex.EncodeToString(bodyHash[:])
	leader, waitCh := h.evalTracker.acquire(designKey)

	if !leader {
		if h.log != nil {
			h.log.Debug("coalescing relationship evaluation request for design ", designKey)
		}
		select {
		case result := <-waitCh:
			h.writeEvaluationResult(rw, result)
			return
		case <-r.Context().Done():
			h.writeEvalCtxError(rw, r.Context(), evalTimeout)
			return
		}
	}

	evalStart := time.Now()
	serverURL := models.ServerURLFromRequest(r)
	evalRespChan := make(chan pattern.EvaluationResponse, 1)
	evalErrChan := make(chan error, 1)

	// The timeout bounds waiting and publishing. EvaluateDesign checks workCtx
	// between passes, so a timed-out evaluation stops after its current pass, which
	// cannot be interrupted. A slot is held until the evaluation returns, so
	// timed-out work still counts against maxConcurrentRelationshipEvaluations.
	workCtx, cancelWork := context.WithTimeout(context.WithoutCancel(r.Context()), evalTimeout)
	go func() {
		defer cancelWork()
		published := runRelationshipEvaluation(
			workCtx,
			h.log,
			h.evalTracker,
			designKey,
			evalTimeout,
			func() (pattern.EvaluationResponse, error) {
				if err := h.evalTracker.acquireSlot(workCtx); err != nil {
					return pattern.EvaluationResponse{}, err
				}
				defer h.evalTracker.releaseSlot()
				return h.EvaluateDesign(workCtx, relationshipPolicyEvalPayload, MAX_RE_EVALUATION_DEPTH)
			},
			evalRespChan,
			evalErrChan,
		)
		if published.err != nil || isNilProvider(provider) {
			return
		}

		// Record the event here so it exists even if the leader's client disconnected.
		evaluationResponse := published.resp
		evalDuration := time.Since(evalStart)
		go func() {
			defer func() {
				if r := recover(); r != nil {
					if h.log != nil {
						h.log.Error(fmt.Errorf("recovered from panic in PersistEvent: %v", r))
					}
				}
			}()
			// the event carries the design's identity and an evaluation summary, never the design itself
			description := fmt.Sprintf("Relationship evaluation complete: %d changes in '%s' at version '%s'", len(evaluationResponse.Actions), evaluationResponse.Design.Name, evaluationResponse.Design.Version)
			event := eventBuilder.WithDescription(description).
				WithMetadata(buildPolicyEvaluationEventMetadata(evaluationResponse, serverURL, evalDuration)).
				WithSeverity(events.Informational).Build()
			if event != nil {
				_, _ = provider.PersistEvent(*event, token)
			}
		}()
	}()

	select {

	case err := <-evalErrChan:
		h.writeEvaluationResult(rw, evalResult{err: err, timeout: evalTimeout})
		return

	case evaluationResponse := <-evalRespChan:
		h.writeEvaluationResult(rw, evalResult{resp: evaluationResponse})
	case <-r.Context().Done():
		h.writeEvalCtxError(rw, r.Context(), evalTimeout)
		return
	}
}

func (h *Handler) writeEvaluationResult(rw http.ResponseWriter, result evalResult) {
	if errors.Is(result.err, errEvalTimeout) {
		if h.log != nil {
			h.log.Warnf("relationship policy evaluation exceeded %s", result.timeout)
		}
		writeMeshkitError(rw, ErrPolicyEvalTimeout(result.timeout), http.StatusGatewayTimeout)
		return
	}
	if result.err != nil {
		if h.log != nil {
			h.log.Debug(result.err)
		}
		writeMeshkitError(rw, ErrPolicyEval(result.err), http.StatusInternalServerError)
		return
	}
	ec := json.NewEncoder(rw)
	design := any(result.resp.Design)
	if bridged, bridgeErr := utils.PatternV1beta1ToV1beta3(&result.resp.Design); bridgeErr == nil && bridged != nil {
		design = bridged
	} else if bridgeErr != nil {
		if h.log != nil {
			h.log.Warnf("failed to bridge evaluation response design for canonical wire encoding: %v", bridgeErr)
		}
	}
	response := struct {
		Design         any              `json:"design"`
		EvaluationHash *string          `json:"evaluationHash,omitempty"`
		SchemaVersion  any              `json:"schemaVersion"`
		Timestamp      *time.Time       `json:"timestamp,omitempty"`
		Trace          pattern.Trace    `json:"trace"`
		Actions        []pattern.Action `json:"actions"`
	}{
		Design:         design,
		EvaluationHash: result.resp.EvaluationHash,
		SchemaVersion:  result.resp.SchemaVersion,
		Timestamp:      result.resp.Timestamp,
		Trace:          result.resp.Trace,
		Actions:        result.resp.Actions,
	}
	if err := ec.Encode(response); err != nil {
		// Response body has already started streaming via json.Encoder —
		// a partial JSON envelope is on the wire and a fresh error
		// response would corrupt it, so log only.
		if h.log != nil {
			h.log.Error(models.ErrEncoding(err, "policy evaluation response"))
		}
	}
}

// writeEvalCtxError reports why ctx ended. timeout is the value that
// bounded the evaluation, so the log line and the 504 name the same timeout.
func (h *Handler) writeEvalCtxError(rw http.ResponseWriter, ctx context.Context, timeout time.Duration) {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		if h.log != nil {
			h.log.Warnf("relationship policy evaluation exceeded %s", timeout)
		}
		writeMeshkitError(rw, ErrPolicyEvalTimeout(timeout), http.StatusGatewayTimeout)
		return
	}
	if ctx.Err() != nil {
		if h.log != nil {
			h.log.Debug(ctx.Err())
		}
		writeMeshkitError(rw, ErrPolicyEval(ctx.Err()), http.StatusInternalServerError)
	}
	if h.log != nil {
		h.log.Info("Evaluation terminated: request context closed")
	}
}

func (h *Handler) GetAllMeshmodelPoliciesByName(rw http.ResponseWriter, r *http.Request) {
	rw.Header().Add("Content-Type", "application/json")
	enc := json.NewEncoder(rw)
	page, offset, limit, search, order, sort, _ := getPaginationParams(r)
	typ := mux.Vars(r)["model"]
	name := mux.Vars(r)["name"]
	var greedy bool
	if search == queryParamTrue {
		greedy = true
	}

	entities, totalCount, _, err := h.registryManager.GetEntities(&regv1beta1.PolicyFilter{
		Kind:      name,
		ModelName: typ,
		Greedy:    greedy,
		Limit:     limit,
		Offset:    offset,
		OrderOn:   order,
		Sort:      sort,
	})
	if err != nil {
		wrappedErr := ErrGetMeshModels(err)
		h.log.Error(wrappedErr)
		writeMeshkitError(rw, wrappedErr, http.StatusInternalServerError)
		return
	}

	var pgSize int64
	if limit == 0 {
		pgSize = 0
	} else {
		pgSize = int64(limit)
	}

	response := models.MeshmodelPoliciesAPIResponse{
		Page:       page,
		PageSize:   int(pgSize),
		TotalCount: totalCount,
		Policies:   entities,
	}

	if err := enc.Encode(response); err != nil {
		if isClientDisconnect(err) {
			h.log.Debug(ErrEncodeResponse(err))
		} else {
			h.log.Error(ErrEncodeResponse(err))
		}
	}
}

func (h *Handler) GetAllMeshmodelPolicies(rw http.ResponseWriter, r *http.Request) {
	rw.Header().Add("Content-Type", "application/json")
	enc := json.NewEncoder(rw)
	page, offset, limit, search, order, sort, _ := getPaginationParams(r)
	typ := mux.Vars(r)["model"]

	var greedy bool
	if search == queryParamTrue {
		greedy = true
	}

	entities, totalCount, _, err := h.registryManager.GetEntities(&regv1beta1.PolicyFilter{
		ModelName: typ,
		Greedy:    greedy,
		Limit:     limit,
		Offset:    offset,
		OrderOn:   order,
		Sort:      sort,
	})
	if err != nil {
		wrappedErr := ErrGetMeshModels(err)
		h.log.Error(wrappedErr)
		writeMeshkitError(rw, wrappedErr, http.StatusInternalServerError)
		return
	}

	var pgSize int64

	if limit == 0 {
		pgSize = 0
	} else {
		pgSize = int64(limit)
	}

	response := models.MeshmodelPoliciesAPIResponse{
		Page:       page,
		PageSize:   int(pgSize),
		TotalCount: totalCount,
		Policies:   entities,
	}

	if err := enc.Encode(response); err != nil {
		if isClientDisconnect(err) {
			h.log.Debug(ErrEncodeResponse(err))
		} else {
			h.log.Error(ErrEncodeResponse(err))
		}
	}
}
