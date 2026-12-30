package prune

import (
	"container/heap"
	"fmt"
	"sort"
	"strings"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshkit/orchestration"
)

const (
	// DesignIDLabel identifies the Meshery Design label stamped onto applied resources.
	DesignIDLabel = orchestration.ResourceSourceDesignIdLabelKey
	// PruneAnnotationKey opts an individual resource out of pruning when set to "false".
	PruneAnnotationKey = "design.meshery.io/prune"
	// ManagedByLabelKey is the standard Kubernetes label checked for Helm ownership.
	ManagedByLabelKey = "app.kubernetes.io/managed-by"
	// HelmReleaseNameAnnotation marks resources managed by a Helm release.
	HelmReleaseNameAnnotation = "meta.helm.sh/release-name"
)

// SkipReason names why a resource or context was excluded from pruning.
type SkipReason string

const (
	SkipUnverifiedOwnership SkipReason = "unverifiedOwnership"
	SkipUIDMismatch         SkipReason = "uidMismatch"
	SkipClusterScoped       SkipReason = "clusterScoped"
	SkipOwnerReferenced     SkipReason = "ownerReferenced"
	SkipHelmManaged         SkipReason = "helmManaged"
	SkipAdapterManaged      SkipReason = "adapterManaged"
	SkipPruneDisabled       SkipReason = "pruneDisabled"
	SkipApplyIncomplete     SkipReason = "applyIncomplete"
	SkipChangedAfterPlan    SkipReason = "changedAfterPlan"
)

// IdentityKey is the logical equality key for Kubernetes resource retention.
// APIVersion is intentionally excluded so updating a retained resource's API
// version does not classify the resource as removed.
type IdentityKey struct {
	APIGroup  string
	Kind      string
	Namespace string
	Name      string
}

// ResourceIdentity identifies a Kubernetes resource across planning, dry-run,
// and deletion re-validation.
type ResourceIdentity struct {
	APIGroup      string `json:"apiGroup"`
	APIVersion    string `json:"apiVersion"`
	Kind          string `json:"kind"`
	Namespace     string `json:"namespace"`
	Name          string `json:"name"`
	UID           string `json:"uid,omitempty"`
	ComponentID   string `json:"componentId,omitempty"`
	ClusterScoped bool   `json:"clusterScoped,omitempty"`
}

// Key returns the normalized logical equality key for r.
func (r ResourceIdentity) Key() IdentityKey {
	return IdentityKey{
		APIGroup:  r.APIGroup,
		Kind:      r.Kind,
		Namespace: ResolveNamespace(r.Namespace, isClusterScopedIdentity(r)),
		Name:      r.Name,
	}
}

// ResolveNamespace normalizes empty namespaces to "default" for namespaced
// resources and preserves "" for cluster-scoped resources.
func ResolveNamespace(namespace string, clusterScoped bool) string {
	if clusterScoped {
		return ""
	}
	if namespace == "" {
		return "default"
	}
	return namespace
}

// PriorRecord represents a resource previously applied by Meshery for a
// specific (designId, contextId).
type PriorRecord struct {
	Resource       ResourceIdentity
	AdapterManaged bool
	DependsOn      []string
}

// LiveObject is the transport-neutral view of a live Kubernetes object needed
// to evaluate pruning safety rules.
type LiveObject struct {
	Resource           ResourceIdentity
	Labels             map[string]string
	Annotations        map[string]string
	HasOwnerReferences bool
	ResourceVersion    string
}

// ContextOutcome summarizes apply completeness for one Kubernetes context.
type ContextOutcome struct {
	RequiredComponents int
	RecordedComponents int
	FailedComponents   int
	WithheldComponents int
	AmbiguousOutcomes  int
	TopLevelError      bool
}

// CanPrune reports whether every required apply operation in the context
// completed successfully with no missing, failed, withheld, or ambiguous result.
func (o ContextOutcome) CanPrune() (bool, string) {
	switch {
	case o.TopLevelError:
		return false, "provisioning reported a top-level error for this context"
	case o.RequiredComponents < 0 || o.RecordedComponents < 0 ||
		o.FailedComponents < 0 || o.WithheldComponents < 0 || o.AmbiguousOutcomes < 0:
		return false, "component outcome counts are invalid"
	case o.RecordedComponents != o.RequiredComponents:
		return false, fmt.Sprintf("recorded %d outcomes for %d required components", o.RecordedComponents, o.RequiredComponents)
	case o.FailedComponents > 0:
		return false, fmt.Sprintf("%d component apply outcomes failed", o.FailedComponents)
	case o.WithheldComponents > 0:
		return false, fmt.Sprintf("%d components were withheld", o.WithheldComponents)
	case o.AmbiguousOutcomes > 0:
		return false, fmt.Sprintf("%d component outcomes were ambiguous", o.AmbiguousOutcomes)
	default:
		return true, ""
	}
}

// PlanInput holds all inputs needed to build a single context's prune plan.
type PlanInput struct {
	DesignID   string
	ContextID  string
	AllowEmpty bool
	DryRun     bool
	Desired    []ResourceIdentity
	Prior      []PriorRecord
	Live       []LiveObject
	Outcome    *ContextOutcome
}

// Candidate describes a verified, eligible resource scheduled for deletion.
type Candidate struct {
	Resource        ResourceIdentity
	ResourceVersion string
	DependsOn       []string
}

// SkippedResource describes a candidate excluded from pruning and why.
type SkippedResource struct {
	Resource ResourceIdentity
	Reason   SkipReason
	Message  string
}

// ContextPlan is the deterministic prune plan for one Kubernetes context.
type ContextPlan struct {
	ContextID    string
	Allowed      bool
	SkipReason   SkipReason
	Message      string
	Candidates   []Candidate
	Skipped      []SkippedResource
	StaleRecords []ResourceIdentity
}

// BuildPlan computes the prune plan for a single (designId, contextId) without
// performing any cluster or database writes. Dry-run previews bypass the apply
// outcome gate and use the same resource eligibility checks as live plans.
func BuildPlan(input PlanInput) (ContextPlan, error) {
	if err := validateDesignID(input.DesignID); err != nil {
		return ContextPlan{}, err
	}
	if strings.TrimSpace(input.ContextID) == "" {
		return ContextPlan{}, fmt.Errorf("contextId is required for pruning")
	}
	if len(input.Desired) == 0 && !input.AllowEmpty {
		return ContextPlan{}, fmt.Errorf("desired resource set is empty; set allowEmpty=true to prune all verified managed resources")
	}

	plan := ContextPlan{
		ContextID:    input.ContextID,
		Allowed:      true,
		Candidates:   []Candidate{},
		Skipped:      []SkippedResource{},
		StaleRecords: []ResourceIdentity{},
	}

	if !input.DryRun {
		if input.Outcome == nil {
			plan.Allowed = false
			plan.SkipReason = SkipApplyIncomplete
			plan.Message = "apply outcomes were not supplied for this context"
			return plan, nil
		}
		if ok, reason := input.Outcome.CanPrune(); !ok {
			plan.Allowed = false
			plan.SkipReason = SkipApplyIncomplete
			plan.Message = reason
			return plan, nil
		}
		if len(input.Desired) > 0 && input.Outcome.RequiredComponents == 0 {
			plan.Allowed = false
			plan.SkipReason = SkipApplyIncomplete
			plan.Message = "no component outcomes were required for a nonempty desired resource set"
			return plan, nil
		}
	}

	liveByKey := make(map[IdentityKey]LiveObject, len(input.Live))
	for _, l := range input.Live {
		key := l.Resource.Key()
		if _, exists := liveByKey[key]; exists {
			return ContextPlan{}, fmt.Errorf("duplicate live object for resource %+v", key)
		}
		liveByKey[key] = l
	}
	desiredKeys := make(map[IdentityKey]struct{}, len(input.Desired))
	for _, d := range input.Desired {
		desiredKeys[d.Key()] = struct{}{}
	}

	priorByKey := make(map[IdentityKey]PriorRecord, len(input.Prior))
	for _, p := range input.Prior {
		key := p.Resource.Key()
		if p.Resource.Namespace == "" && key.Namespace != "" && p.Resource.UID != "" {
			clusterKey := key
			clusterKey.Namespace = ""
			clusterObject, clusterFound := liveByKey[clusterKey]
			if _, namespaced := liveByKey[key]; !namespaced && clusterFound && clusterObject.Resource.UID == p.Resource.UID {
				key = clusterKey
			}
		}
		if _, exists := priorByKey[key]; exists {
			return ContextPlan{}, fmt.Errorf("duplicate prior record for resource %+v", key)
		}
		priorByKey[key] = p
	}

	liveKeys := sortedMapKeys(liveByKey)
	for _, key := range liveKeys {
		live := liveByKey[key]
		if _, retained := desiredKeys[key]; retained {
			continue
		}
		prior, hasPrior := priorByKey[key]
		if !hasPrior && live.Labels[DesignIDLabel] != input.DesignID {
			// Ignore unrelated cluster objects that are neither recorded as
			// previously applied nor labeled for this design.
			continue
		}

		identity := normalizedResource(live.Resource, key, prior, hasPrior)
		if skipReason, msg := checkEligibility(input.DesignID, live, identity.ClusterScoped, prior, hasPrior); skipReason != "" {
			plan.Skipped = append(plan.Skipped, SkippedResource{
				Resource: identity,
				Reason:   skipReason,
				Message:  msg,
			})
			continue
		}

		plan.Candidates = append(plan.Candidates, Candidate{
			Resource:        identity,
			ResourceVersion: live.ResourceVersion,
			DependsOn:       append([]string(nil), prior.DependsOn...),
		})
	}

	priorKeys := sortedMapKeys(priorByKey)
	for _, key := range priorKeys {
		if _, retained := desiredKeys[key]; retained {
			continue
		}
		if _, stillLive := liveByKey[key]; stillLive {
			continue
		}
		prior := priorByKey[key]
		res := prior.Resource
		res.Namespace = key.Namespace
		res.ClusterScoped = key.Namespace == ""
		plan.StaleRecords = append(plan.StaleRecords, res)
	}

	plan.Candidates = sortCandidatesForDeletion(plan.Candidates)
	return plan, nil
}

// RevalidateBeforeDelete checks a freshly fetched live object against the
// planned candidate and prior record immediately before issuing DELETE. It
// returns nil when deletion may proceed, or a SkipChangedAfterPlan entry when
// ownership, identity, or safety preconditions changed after planning.
func RevalidateBeforeDelete(designID string, candidate Candidate, fresh LiveObject, prior *PriorRecord) *SkippedResource {
	freshKey := fresh.Resource.Key()
	candKey := candidate.Resource.Key()
	hasPrior := prior != nil && prior.Resource.Key() == freshKey
	var priorVal PriorRecord
	if hasPrior {
		priorVal = *prior
	}
	res := normalizedResource(fresh.Resource, freshKey, priorVal, hasPrior)

	if err := validateDesignID(designID); err != nil {
		return &SkippedResource{Resource: res, Reason: SkipChangedAfterPlan, Message: err.Error()}
	}
	if freshKey != candKey {
		return &SkippedResource{
			Resource: res,
			Reason:   SkipChangedAfterPlan,
			Message:  "resource identity changed after planning",
		}
	}
	if candidate.Resource.UID != "" && fresh.Resource.UID != candidate.Resource.UID {
		return &SkippedResource{
			Resource: res,
			Reason:   SkipChangedAfterPlan,
			Message:  fmt.Sprintf("resource UID changed from %q to %q after planning", candidate.Resource.UID, fresh.Resource.UID),
		}
	}
	if reason, msg := checkEligibility(designID, fresh, res.ClusterScoped, priorVal, hasPrior); reason != "" {
		return &SkippedResource{
			Resource: res,
			Reason:   SkipChangedAfterPlan,
			Message:  fmt.Sprintf("no longer eligible after planning (%s): %s", reason, msg),
		}
	}
	return nil
}

func validateDesignID(designID string) error {
	parsed, err := uuid.FromString(designID)
	if err != nil || parsed == uuid.Nil || parsed.String() != designID {
		return fmt.Errorf("a valid non-zero designId is required for pruning")
	}
	return nil
}

func checkEligibility(designID string, live LiveObject, clusterScoped bool, prior PriorRecord, hasPrior bool) (SkipReason, string) {
	if clusterScoped {
		return SkipClusterScoped, "cluster-scoped resources are excluded from pruning"
	}
	if live.Annotations[PruneAnnotationKey] == "false" {
		return SkipPruneDisabled, fmt.Sprintf("resource has annotation %s: \"false\"", PruneAnnotationKey)
	}
	if live.HasOwnerReferences {
		return SkipOwnerReferenced, "resource has ownerReferences"
	}
	if isHelmManaged(live) {
		return SkipHelmManaged, "resource is managed by Helm"
	}
	if hasPrior && prior.AdapterManaged {
		return SkipAdapterManaged, "resource is managed by a Meshery adapter"
	}
	if !hasPrior {
		return SkipUnverifiedOwnership, "no prior deployment record verifies ownership of this resource"
	}
	if live.Labels[DesignIDLabel] != designID {
		return SkipUnverifiedOwnership, fmt.Sprintf("live label %s does not match design %s", DesignIDLabel, designID)
	}
	if prior.Resource.UID != "" && live.Resource.UID != prior.Resource.UID {
		return SkipUIDMismatch, fmt.Sprintf("live UID %q does not match recorded UID %q", live.Resource.UID, prior.Resource.UID)
	}
	return "", ""
}

func isClusterScopedIdentity(r ResourceIdentity) bool {
	if r.ClusterScoped {
		return true
	}
	if r.APIGroup == "" && r.Kind == "Namespace" {
		return true
	}
	if r.APIGroup == "apiextensions.k8s.io" && r.Kind == "CustomResourceDefinition" {
		return true
	}
	return false
}

func isHelmManaged(live LiveObject) bool {
	if live.Labels[ManagedByLabelKey] == "Helm" {
		return true
	}
	return strings.TrimSpace(live.Annotations[HelmReleaseNameAnnotation]) != ""
}

func normalizedResource(r ResourceIdentity, key IdentityKey, prior PriorRecord, hasPrior bool) ResourceIdentity {
	r.Namespace = key.Namespace
	r.ClusterScoped = key.Namespace == ""
	if hasPrior {
		r.ComponentID = prior.Resource.ComponentID
	}
	return r
}

func sortedMapKeys[V any](m map[IdentityKey]V) []IdentityKey {
	keys := make([]IdentityKey, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		return compareIdentityKeyAsc(keys[i], keys[j]) < 0
	})
	return keys
}

func compareIdentityKeyAsc(a, b IdentityKey) int {
	if a.Namespace != b.Namespace {
		return strings.Compare(a.Namespace, b.Namespace)
	}
	if a.Kind != b.Kind {
		return strings.Compare(a.Kind, b.Kind)
	}
	if a.Name != b.Name {
		return strings.Compare(a.Name, b.Name)
	}
	return strings.Compare(a.APIGroup, b.APIGroup)
}

type deletionRanks []int

func (r deletionRanks) Len() int           { return len(r) }
func (r deletionRanks) Less(i, j int) bool { return r[i] < r[j] }
func (r deletionRanks) Swap(i, j int)      { r[i], r[j] = r[j], r[i] }
func (r *deletionRanks) Push(rank any)     { *r = append(*r, rank.(int)) }
func (r *deletionRanks) Pop() any {
	last := len(*r) - 1
	rank := (*r)[last]
	*r = (*r)[:last]
	return rank
}

// sortCandidatesForDeletion orders dependents before the resources they depend
// on using recorded DependsOn component IDs, with a deterministic reverse
// identity tie-breaker. Cycles fall back cleanly to the tie-breaker so no
// candidate is dropped.
func sortCandidatesForDeletion(candidates []Candidate) []Candidate {
	if len(candidates) <= 1 {
		return candidates
	}

	byComp := make(map[string][]int, len(candidates))
	for i, c := range candidates {
		if c.Resource.ComponentID != "" {
			byComp[c.Resource.ComponentID] = append(byComp[c.Resource.ComponentID], i)
		}
	}

	// Edge u -> v means candidate u must be deleted before candidate v
	// (because u depends on v).
	inDegree := make([]int, len(candidates))
	adj := make([][]int, len(candidates))
	for u, c := range candidates {
		for _, depCompID := range c.DependsOn {
			for _, v := range byComp[depCompID] {
				if u == v {
					continue
				}
				adj[u] = append(adj[u], v)
				inDegree[v]++
			}
		}
	}

	priority := make([]int, len(candidates))
	for i := range priority {
		priority[i] = i
	}
	sort.SliceStable(priority, func(i, j int) bool {
		return compareIdentityKeyAsc(candidates[priority[i]].Resource.Key(), candidates[priority[j]].Resource.Key()) > 0
	})
	rankByIndex := make([]int, len(candidates))
	ready := make(deletionRanks, 0, len(candidates))
	for rank, index := range priority {
		rankByIndex[index] = rank
		if inDegree[index] == 0 {
			ready = append(ready, rank)
		}
	}
	heap.Init(&ready)

	placed := make([]bool, len(candidates))
	ordered := make([]Candidate, 0, len(candidates))
	fallbackRank := 0
	for len(ordered) < len(candidates) {
		var best int
		if ready.Len() > 0 {
			best = priority[heap.Pop(&ready).(int)]
		} else {
			for placed[priority[fallbackRank]] {
				fallbackRank++
			}
			best = priority[fallbackRank]
		}
		placed[best] = true
		ordered = append(ordered, candidates[best])
		for _, next := range adj[best] {
			inDegree[next]--
			if inDegree[next] == 0 && !placed[next] {
				heap.Push(&ready, rankByIndex[next])
			}
		}
	}
	return ordered
}
