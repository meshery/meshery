package prune

import (
	"reflect"
	"strings"
	"testing"
)

const (
	testDesignID  = "11111111-1111-4111-8111-111111111111"
	otherDesignID = "22222222-2222-4222-8222-222222222222"
	testContextID = "ctx-alpha"
)

func okOutcome(n int) *ContextOutcome {
	return &ContextOutcome{RequiredComponents: n, RecordedComponents: n}
}

func testCM(ns, name, uid string) ResourceIdentity {
	return ResourceIdentity{APIGroup: "", APIVersion: "v1", Kind: "ConfigMap", Namespace: ns, Name: name, UID: uid}
}

func liveObj(res ResourceIdentity, designID string) LiveObject {
	return LiveObject{Resource: res, Labels: map[string]string{DesignIDLabel: designID}}
}

func TestBuildPlanRejectsInvalidDesignAndContext(t *testing.T) {
	tests := []struct {
		name  string
		input PlanInput
	}{
		{
			name:  "empty designId",
			input: PlanInput{DesignID: "", ContextID: testContextID, AllowEmpty: true, DryRun: true},
		},
		{
			name:  "zero designId",
			input: PlanInput{DesignID: "00000000-0000-0000-0000-000000000000", ContextID: testContextID, AllowEmpty: true, DryRun: true},
		},
		{
			name:  "malformed designId",
			input: PlanInput{DesignID: "not-a-uuid", ContextID: testContextID, AllowEmpty: true, DryRun: true},
		},
		{
			name:  "padded designId",
			input: PlanInput{DesignID: " " + testDesignID, ContextID: testContextID, AllowEmpty: true, DryRun: true},
		},
		{
			name:  "uppercase designId",
			input: PlanInput{DesignID: "AAAAAAAA-AAAA-4AAA-8AAA-AAAAAAAAAAAA", ContextID: testContextID, AllowEmpty: true, DryRun: true},
		},
		{
			name:  "empty contextId",
			input: PlanInput{DesignID: testDesignID, ContextID: "   ", AllowEmpty: true, DryRun: true},
		},
		{
			name:  "empty desired without allowEmpty",
			input: PlanInput{DesignID: testDesignID, ContextID: testContextID, AllowEmpty: false, DryRun: true},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := BuildPlan(tt.input); err == nil {
				t.Fatalf("expected error for %s, got nil", tt.name)
			}
		})
	}
}

func TestBuildPlanDeletesRemovedResourcesAndPreservesRetained(t *testing.T) {
	retainedV1 := ResourceIdentity{APIGroup: "apps", APIVersion: "apps/v1beta1", Kind: "Deployment", Namespace: "app", Name: "web", UID: "uid-web", ComponentID: "c-web"}
	retainedV2 := ResourceIdentity{APIGroup: "apps", APIVersion: "apps/v1", Kind: "Deployment", Namespace: "app", Name: "web"}
	removedCM := ResourceIdentity{APIGroup: "", APIVersion: "v1", Kind: "ConfigMap", Namespace: "", Name: "old-cfg", UID: "uid-cm", ComponentID: "c-cm"}
	removedIngress := ResourceIdentity{APIGroup: "networking.k8s.io", APIVersion: "networking.k8s.io/v1", Kind: "Ingress", Namespace: "removed-ns", Name: "old-ing", UID: "uid-ing", ComponentID: "c-ing"}
	goneSecret := ResourceIdentity{APIGroup: "", APIVersion: "v1", Kind: "Secret", Namespace: "app", Name: "gone", UID: "uid-sec", ComponentID: "c-sec"}

	plan, err := BuildPlan(PlanInput{
		DesignID:  testDesignID,
		ContextID: testContextID,
		Desired:   []ResourceIdentity{retainedV2},
		Prior: []PriorRecord{
			{Resource: retainedV1},
			{Resource: removedCM},
			{Resource: removedIngress, DependsOn: []string{"c-cm"}},
			{Resource: goneSecret},
		},
		Live: []LiveObject{
			{Resource: retainedV1, Labels: map[string]string{DesignIDLabel: testDesignID}},
			{Resource: ResourceIdentity{APIGroup: "", APIVersion: "v1", Kind: "ConfigMap", Namespace: "default", Name: "old-cfg", UID: "uid-cm"}, Labels: map[string]string{DesignIDLabel: testDesignID}, ResourceVersion: "11"},
			{Resource: removedIngress, Labels: map[string]string{DesignIDLabel: testDesignID}, ResourceVersion: "12"},
			{Resource: ResourceIdentity{APIGroup: "", APIVersion: "v1", Kind: "ConfigMap", Namespace: "other", Name: "unrelated", UID: "uid-other"}},
		},
		Outcome: okOutcome(1),
	})
	if err != nil {
		t.Fatalf("BuildPlan error: %v", err)
	}
	if !plan.Allowed {
		t.Fatalf("expected plan.Allowed=true, got false (%s: %s)", plan.SkipReason, plan.Message)
	}
	if len(plan.Skipped) != 0 {
		t.Fatalf("expected no skipped resources, got %+v", plan.Skipped)
	}
	gotNames := []string{}
	for _, c := range plan.Candidates {
		gotNames = append(gotNames, c.Resource.Name)
	}
	wantNames := []string{"old-ing", "old-cfg"}
	if !reflect.DeepEqual(gotNames, wantNames) {
		t.Fatalf("candidates = %v, want %v", gotNames, wantNames)
	}
	if plan.Candidates[1].Resource.Namespace != "default" {
		t.Errorf("resolved namespace = %q, want default", plan.Candidates[1].Resource.Namespace)
	}
	if len(plan.StaleRecords) != 1 || plan.StaleRecords[0].Name != "gone" {
		t.Fatalf("stale records = %+v, want [gone]", plan.StaleRecords)
	}
}

func TestBuildPlanAllowEmptyStillEnforcesProtections(t *testing.T) {
	eligible := ResourceIdentity{APIGroup: "", APIVersion: "v1", Kind: "ConfigMap", Namespace: "app", Name: "cfg", UID: "uid-1"}
	protected := ResourceIdentity{APIGroup: "", APIVersion: "v1", Kind: "ConfigMap", Namespace: "app", Name: "keep", UID: "uid-2"}

	plan, err := BuildPlan(PlanInput{
		DesignID:   testDesignID,
		ContextID:  testContextID,
		AllowEmpty: true,
		Desired:    nil,
		Prior:      []PriorRecord{{Resource: eligible}, {Resource: protected}},
		Live: []LiveObject{
			{Resource: eligible, Labels: map[string]string{DesignIDLabel: testDesignID}},
			{Resource: protected, Labels: map[string]string{DesignIDLabel: testDesignID}, Annotations: map[string]string{PruneAnnotationKey: "false"}},
		},
		Outcome: okOutcome(0),
	})
	if err != nil {
		t.Fatalf("BuildPlan error: %v", err)
	}
	if len(plan.Candidates) != 1 || plan.Candidates[0].Resource.Name != "cfg" {
		t.Fatalf("candidates = %+v, want [cfg]", plan.Candidates)
	}
	if len(plan.Skipped) != 1 || plan.Skipped[0].Reason != SkipPruneDisabled {
		t.Fatalf("skipped = %+v, want [pruneDisabled]", plan.Skipped)
	}
}

func TestBuildPlanSkipsAllProtectedAndUnverifiedResources(t *testing.T) {
	tests := []struct {
		name       string
		prior      *PriorRecord
		live       LiveObject
		wantReason SkipReason
	}{
		{
			name:  "cluster-scoped flag",
			prior: &PriorRecord{Resource: ResourceIdentity{APIGroup: "rbac.authorization.k8s.io", APIVersion: "v1", Kind: "ClusterRole", Name: "cr", UID: "u1"}},
			live: LiveObject{
				Resource: ResourceIdentity{APIGroup: "rbac.authorization.k8s.io", APIVersion: "v1", Kind: "ClusterRole", Name: "cr", UID: "u1", ClusterScoped: true},
				Labels:   map[string]string{DesignIDLabel: testDesignID},
			},
			wantReason: SkipClusterScoped,
		},
		{
			name:       "namespace kind",
			prior:      &PriorRecord{Resource: ResourceIdentity{APIGroup: "", APIVersion: "v1", Kind: "Namespace", Name: "ns-a", UID: "u2"}},
			live:       liveObj(ResourceIdentity{APIGroup: "", APIVersion: "v1", Kind: "Namespace", Name: "ns-a", UID: "u2"}, testDesignID),
			wantReason: SkipClusterScoped,
		},
		{
			name:       "crd kind",
			prior:      &PriorRecord{Resource: ResourceIdentity{APIGroup: "apiextensions.k8s.io", APIVersion: "v1", Kind: "CustomResourceDefinition", Name: "foos.example.io", UID: "u3"}},
			live:       liveObj(ResourceIdentity{APIGroup: "apiextensions.k8s.io", APIVersion: "v1", Kind: "CustomResourceDefinition", Name: "foos.example.io", UID: "u3"}, testDesignID),
			wantReason: SkipClusterScoped,
		},
		{
			name:       "prune annotation false",
			prior:      &PriorRecord{Resource: testCM("app", "annotated", "u4")},
			live:       LiveObject{Resource: testCM("app", "annotated", "u4"), Labels: map[string]string{DesignIDLabel: testDesignID}, Annotations: map[string]string{PruneAnnotationKey: "false"}},
			wantReason: SkipPruneDisabled,
		},
		{
			name:       "owner references",
			prior:      &PriorRecord{Resource: ResourceIdentity{APIGroup: "apps", APIVersion: "v1", Kind: "ReplicaSet", Namespace: "app", Name: "rs", UID: "u5"}},
			live:       LiveObject{Resource: ResourceIdentity{APIGroup: "apps", APIVersion: "v1", Kind: "ReplicaSet", Namespace: "app", Name: "rs", UID: "u5"}, Labels: map[string]string{DesignIDLabel: testDesignID}, HasOwnerReferences: true},
			wantReason: SkipOwnerReferenced,
		},
		{
			name:       "helm managed label",
			prior:      &PriorRecord{Resource: testCM("app", "helm-lbl", "u6")},
			live:       LiveObject{Resource: testCM("app", "helm-lbl", "u6"), Labels: map[string]string{DesignIDLabel: testDesignID, ManagedByLabelKey: "Helm"}},
			wantReason: SkipHelmManaged,
		},
		{
			name:       "helm release annotation",
			prior:      &PriorRecord{Resource: testCM("app", "helm-ann", "u7")},
			live:       LiveObject{Resource: testCM("app", "helm-ann", "u7"), Labels: map[string]string{DesignIDLabel: testDesignID}, Annotations: map[string]string{HelmReleaseNameAnnotation: "my-release"}},
			wantReason: SkipHelmManaged,
		},
		{
			name:       "adapter managed",
			prior:      &PriorRecord{Resource: testCM("app", "adapter", "u8"), AdapterManaged: true},
			live:       liveObj(testCM("app", "adapter", "u8"), testDesignID),
			wantReason: SkipAdapterManaged,
		},
		{
			name:       "label without prior record",
			prior:      nil,
			live:       liveObj(testCM("app", "unverified", "u9"), testDesignID),
			wantReason: SkipUnverifiedOwnership,
		},
		{
			name:       "live label changed to another design",
			prior:      &PriorRecord{Resource: testCM("app", "readopted", "u10")},
			live:       liveObj(testCM("app", "readopted", "u10"), otherDesignID),
			wantReason: SkipUnverifiedOwnership,
		},
		{
			name:       "uid mismatch",
			prior:      &PriorRecord{Resource: testCM("app", "recreated", "old-uid")},
			live:       liveObj(testCM("app", "recreated", "new-uid"), testDesignID),
			wantReason: SkipUIDMismatch,
		},
		{
			name:       "missing live uid when recorded",
			prior:      &PriorRecord{Resource: testCM("app", "no-live-uid", "old-uid")},
			live:       liveObj(testCM("app", "no-live-uid", ""), testDesignID),
			wantReason: SkipUIDMismatch,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var prior []PriorRecord
			if tt.prior != nil {
				prior = []PriorRecord{*tt.prior}
			}
			plan, err := BuildPlan(PlanInput{
				DesignID:   testDesignID,
				ContextID:  testContextID,
				AllowEmpty: true,
				DryRun:     true,
				Prior:      prior,
				Live:       []LiveObject{tt.live},
			})
			if err != nil {
				t.Fatalf("BuildPlan error: %v", err)
			}
			if len(plan.Candidates) != 0 {
				t.Fatalf("expected 0 candidates, got %+v", plan.Candidates)
			}
			if len(plan.Skipped) != 1 || plan.Skipped[0].Reason != tt.wantReason {
				t.Fatalf("skipped = %+v, want reason %q", plan.Skipped, tt.wantReason)
			}
			if len(plan.StaleRecords) != 0 {
				t.Fatalf("live resource marked stale: %+v", plan.StaleRecords)
			}
		})
	}
}

func TestResourceKeyInfersOnlyCanonicalBuiltInScope(t *testing.T) {
	for _, tt := range []struct {
		group, kind   string
		wantNamespace string
	}{
		{"", "Namespace", ""},
		{"", "namespace", "default"},
		{"example.io", "Namespace", "default"},
		{"apiextensions.k8s.io", "CustomResourceDefinition", ""},
		{"apiextensions.k8s.io", "customresourcedefinition", "default"},
		{"APIEXTENSIONS.K8S.IO", "CustomResourceDefinition", "default"},
	} {
		t.Run(tt.group+"/"+tt.kind, func(t *testing.T) {
			resource := ResourceIdentity{APIGroup: tt.group, Kind: tt.kind, Name: "sample"}
			if got := resource.Key().Namespace; got != tt.wantNamespace {
				t.Fatalf("key namespace = %q, want %q", got, tt.wantNamespace)
			}
		})
	}
}

func TestBuildPlanRetainsAndReportsClusterScopedIdentities(t *testing.T) {
	role := ResourceIdentity{APIGroup: "rbac.authorization.k8s.io", APIVersion: "v1", Kind: "ClusterRole", Name: "retained", ClusterScoped: true}
	retained := role
	retained.APIVersion = "v1beta1"
	gone := role
	gone.Name = "gone"
	plan, err := BuildPlan(PlanInput{
		DesignID:  testDesignID,
		ContextID: testContextID,
		DryRun:    true,
		Desired:   []ResourceIdentity{retained},
		Prior:     []PriorRecord{{Resource: role}, {Resource: gone}},
		Live:      []LiveObject{liveObj(role, testDesignID)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Candidates) != 0 || len(plan.Skipped) != 0 {
		t.Fatalf("retained role appeared in prune results: %+v", plan)
	}
	if len(plan.StaleRecords) != 1 || plan.StaleRecords[0] != gone {
		t.Fatalf("stale records = %+v, want only %+v", plan.StaleRecords, gone)
	}
}

func TestBuildPlanDoesNotRetainAnUnrelatedClusterObject(t *testing.T) {
	prior := ResourceIdentity{APIGroup: "example.io", Kind: "Widget", Name: "sample", UID: "old"}
	cluster := prior
	cluster.ClusterScoped = true
	cluster.UID = "new"
	for _, uid := range []string{prior.UID, ""} {
		t.Run("recorded UID="+uid, func(t *testing.T) {
			recorded := prior
			recorded.UID = uid
			input := PlanInput{
				DesignID:   testDesignID,
				ContextID:  testContextID,
				AllowEmpty: true,
				DryRun:     true,
				Prior:      []PriorRecord{{Resource: recorded}},
				Live:       []LiveObject{liveObj(cluster, testDesignID)},
			}
			plan, err := BuildPlan(input)
			if err != nil {
				t.Fatal(err)
			}
			recorded.Namespace = "default"
			if len(plan.StaleRecords) != 1 || plan.StaleRecords[0] != recorded {
				t.Fatalf("stale records = %+v, want %+v", plan.StaleRecords, recorded)
			}
			input.Desired = []ResourceIdentity{prior}
			plan, err = BuildPlan(input)
			if err != nil {
				t.Fatal(err)
			}
			if len(plan.StaleRecords) != 0 || len(plan.Candidates) != 0 ||
				len(plan.Skipped) != 1 || plan.Skipped[0].Reason != SkipClusterScoped {
				t.Fatalf("plan = %+v, want default-namespaced record retained and cluster object excluded", plan)
			}
		})
	}
}

func TestBuildPlanSeparatesHistoricalScopeFromLiveNamespaces(t *testing.T) {
	gone := ResourceIdentity{APIGroup: "example.io", Kind: "Widget", Name: "sample", UID: "old", ClusterScoped: true}
	a := ResourceIdentity{APIGroup: "example.io", Kind: "Widget", Name: "sample", Namespace: "a", UID: "new-a"}
	b := a
	b.Namespace = "b"
	b.UID = "new-b"
	plan, err := BuildPlan(PlanInput{
		DesignID:  testDesignID,
		ContextID: testContextID,
		DryRun:    true,
		Desired:   []ResourceIdentity{a},
		Prior:     []PriorRecord{{Resource: gone}, {Resource: b}},
		Live:      []LiveObject{liveObj(a, testDesignID), liveObj(b, testDesignID)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Candidates) != 1 || plan.Candidates[0].Resource != b || len(plan.Skipped) != 0 {
		t.Fatalf("plan = %+v, want only the removed Widget in namespace b as a candidate", plan)
	}
	if len(plan.StaleRecords) != 1 || plan.StaleRecords[0] != gone {
		t.Fatalf("stale records = %+v, want only %+v", plan.StaleRecords, gone)
	}
}

func TestBuildPlanRejectsDuplicateLogicalKeys(t *testing.T) {
	res := testCM("default", "cfg", "uid")
	alias := res
	alias.Namespace = ""
	alias.APIVersion = "v1beta1"
	base := PlanInput{DesignID: testDesignID, ContextID: testContextID, AllowEmpty: true, DryRun: true}

	t.Run("prior records", func(t *testing.T) {
		in := base
		in.Prior = []PriorRecord{{Resource: res, AdapterManaged: true}, {Resource: alias}}
		in.Live = []LiveObject{liveObj(res, testDesignID)}
		if _, err := BuildPlan(in); err == nil {
			t.Fatal("expected error for duplicate prior records")
		}
	})
	t.Run("live observations", func(t *testing.T) {
		in := base
		in.Prior = []PriorRecord{{Resource: res}}
		in.Live = []LiveObject{liveObj(alias, testDesignID), liveObj(res, testDesignID)}
		if _, err := BuildPlan(in); err == nil {
			t.Fatal("expected error for duplicate live observations")
		}
	})
}

func TestHelmOwnershipUsesCanonicalLabelOrReleaseAnnotation(t *testing.T) {
	res := testCM("app", "cfg", "uid")
	prior := PriorRecord{Resource: res}
	for _, tt := range []struct {
		label   string
		release string
		managed bool
	}{
		{label: "Helm", managed: true},
		{label: "helm"},
		{label: "HELM"},
		{label: " Helm "},
		{label: "helm", release: "my-release", managed: true},
	} {
		t.Run(tt.label+"/"+tt.release, func(t *testing.T) {
			live := liveObj(res, testDesignID)
			live.Labels[ManagedByLabelKey] = tt.label
			live.Annotations = map[string]string{HelmReleaseNameAnnotation: tt.release}
			plan, err := BuildPlan(PlanInput{
				DesignID: testDesignID, ContextID: testContextID, AllowEmpty: true, DryRun: true,
				Prior: []PriorRecord{prior}, Live: []LiveObject{live},
			})
			if err != nil {
				t.Fatal(err)
			}
			skip := RevalidateBeforeDelete(testDesignID, Candidate{Resource: res}, live, &prior)
			if tt.managed {
				if len(plan.Candidates) != 0 || len(plan.Skipped) != 1 || plan.Skipped[0].Reason != SkipHelmManaged ||
					skip == nil || skip.Reason != SkipChangedAfterPlan {
					t.Fatalf("Helm ownership did not block pruning: plan=%+v revalidation=%+v", plan, skip)
				}
			} else if len(plan.Candidates) != 1 || len(plan.Skipped) != 0 || skip != nil {
				t.Fatalf("noncanonical Helm label blocked pruning: plan=%+v revalidation=%+v", plan, skip)
			}
		})
	}
}

func TestPruneOptOutRequiresExactFalse(t *testing.T) {
	res := testCM("app", "cfg", "uid")
	prior := PriorRecord{Resource: res}
	for _, value := range []string{"false", "FALSE", " false "} {
		t.Run(value, func(t *testing.T) {
			live := liveObj(res, testDesignID)
			live.Annotations = map[string]string{PruneAnnotationKey: value}
			plan, err := BuildPlan(PlanInput{
				DesignID:   testDesignID,
				ContextID:  testContextID,
				AllowEmpty: true,
				DryRun:     true,
				Prior:      []PriorRecord{prior},
				Live:       []LiveObject{live},
			})
			if err != nil {
				t.Fatal(err)
			}
			skip := RevalidateBeforeDelete(testDesignID, Candidate{Resource: res}, live, &prior)
			if value == "false" {
				if len(plan.Candidates) != 0 || len(plan.Skipped) != 1 || plan.Skipped[0].Reason != SkipPruneDisabled ||
					skip == nil || skip.Reason != SkipChangedAfterPlan {
					t.Fatalf("exact opt-out did not block pruning: plan=%+v revalidation=%+v", plan, skip)
				}
			} else if len(plan.Candidates) != 1 || len(plan.Skipped) != 0 || skip != nil {
				t.Fatalf("alternate spelling blocked pruning: plan=%+v revalidation=%+v", plan, skip)
			}
		})
	}
}

func TestBuildPlanGatesLivePruningOnContextOutcomes(t *testing.T) {
	cfg := ResourceIdentity{APIGroup: "", APIVersion: "v1", Kind: "ConfigMap", Namespace: "app", Name: "old", UID: "u1"}
	base := PlanInput{
		DesignID:   testDesignID,
		ContextID:  testContextID,
		AllowEmpty: true,
		Desired:    []ResourceIdentity{testCM("app", "new", "")},
		Prior:      []PriorRecord{{Resource: cfg}},
		Live:       []LiveObject{{Resource: cfg, Labels: map[string]string{DesignIDLabel: testDesignID}}},
	}

	tests := []struct {
		name    string
		outcome *ContextOutcome
		dryRun  bool
		wantOK  bool
	}{
		{"nil outcome blocks live prune", nil, false, false},
		{"zero outcomes for nonempty desired set", okOutcome(0), false, false},
		{"dry run previews with zero outcomes", okOutcome(0), true, true},
		{"negative required count", &ContextOutcome{RequiredComponents: -1}, false, false},
		{"negative recorded count", &ContextOutcome{RecordedComponents: -1}, false, false},
		{"negative failed count", &ContextOutcome{RequiredComponents: 1, RecordedComponents: 1, FailedComponents: -1}, false, false},
		{"negative withheld count", &ContextOutcome{RequiredComponents: 1, RecordedComponents: 1, WithheldComponents: -1}, false, false},
		{"negative ambiguous count", &ContextOutcome{RequiredComponents: 1, RecordedComponents: 1, AmbiguousOutcomes: -1}, false, false},
		{"top-level error blocks live prune", &ContextOutcome{RequiredComponents: 1, RecordedComponents: 1, TopLevelError: true}, false, false},
		{"missing outcome blocks live prune", &ContextOutcome{RequiredComponents: 2, RecordedComponents: 1}, false, false},
		{"extra ambiguous count blocks live prune", &ContextOutcome{RequiredComponents: 1, RecordedComponents: 2}, false, false},
		{"failed component blocks live prune", &ContextOutcome{RequiredComponents: 1, RecordedComponents: 1, FailedComponents: 1}, false, false},
		{"withheld component blocks live prune", &ContextOutcome{RequiredComponents: 1, RecordedComponents: 1, WithheldComponents: 1}, false, false},
		{"ambiguous outcome blocks live prune", &ContextOutcome{RequiredComponents: 1, RecordedComponents: 1, AmbiguousOutcomes: 1}, false, false},
		{"dry run previews despite incomplete outcome", &ContextOutcome{RequiredComponents: 2, RecordedComponents: 1, FailedComponents: 1}, true, true},
		{"complete success allows live prune", okOutcome(2), false, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := base
			in.Outcome = tt.outcome
			in.DryRun = tt.dryRun
			plan, err := BuildPlan(in)
			if err != nil {
				t.Fatalf("BuildPlan error: %v", err)
			}
			if plan.Allowed != tt.wantOK {
				t.Fatalf("Allowed = %v, want %v (reason=%q msg=%q)", plan.Allowed, tt.wantOK, plan.SkipReason, plan.Message)
			}
			if !tt.wantOK && (plan.SkipReason != SkipApplyIncomplete || len(plan.Candidates) != 0) {
				t.Fatalf("blocked plan = %+v, want applyIncomplete with 0 candidates", plan)
			}
			if tt.wantOK && len(plan.Candidates) != 1 {
				t.Fatalf("allowed plan candidates = %+v, want 1", plan.Candidates)
			}
		})
	}
}

func TestBuildPlanOrdersByRecordedComponentIDs(t *testing.T) {
	a := testCM("app", "a", "uid-a")
	z := testCM("app", "z", "uid-z")
	z.ComponentID = "recorded-z"
	b := testCM("app", "b", "uid-b")
	liveZ := z
	liveZ.ComponentID = "live-z"
	plan, err := BuildPlan(PlanInput{
		DesignID:   testDesignID,
		ContextID:  testContextID,
		AllowEmpty: true,
		DryRun:     true,
		Prior:      []PriorRecord{{Resource: a, DependsOn: []string{"recorded-z"}}, {Resource: z}, {Resource: b}},
		Live:       []LiveObject{liveObj(a, testDesignID), liveObj(liveZ, testDesignID), liveObj(b, testDesignID)},
	})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, candidate := range plan.Candidates {
		names = append(names, candidate.Resource.Name)
	}
	if !reflect.DeepEqual(names, []string{"b", "a", "z"}) {
		t.Fatalf("deletion order = %v, want [b a z]", names)
	}
}

func TestBuildPlanOrdersReverseDependenciesAndHandlesCycles(t *testing.T) {
	cm := ResourceIdentity{APIGroup: "", APIVersion: "v1", Kind: "ConfigMap", Namespace: "app", Name: "cfg", UID: "u-cm", ComponentID: "cm"}
	svc := ResourceIdentity{APIGroup: "", APIVersion: "v1", Kind: "Service", Namespace: "app", Name: "svc", UID: "u-svc", ComponentID: "svc"}
	ing := ResourceIdentity{APIGroup: "networking.k8s.io", APIVersion: "v1", Kind: "Ingress", Namespace: "app", Name: "ing", UID: "u-ing", ComponentID: "ing"}

	plan, err := BuildPlan(PlanInput{
		DesignID:   testDesignID,
		ContextID:  testContextID,
		AllowEmpty: true,
		DryRun:     true,
		Prior: []PriorRecord{
			{Resource: cm},
			{Resource: svc, DependsOn: []string{"cm"}},
			{Resource: ing, DependsOn: []string{"svc"}},
		},
		Live: []LiveObject{
			{Resource: cm, Labels: map[string]string{DesignIDLabel: testDesignID}},
			{Resource: ing, Labels: map[string]string{DesignIDLabel: testDesignID}},
			{Resource: svc, Labels: map[string]string{DesignIDLabel: testDesignID}},
		},
	})
	if err != nil {
		t.Fatalf("BuildPlan error: %v", err)
	}
	got := []string{plan.Candidates[0].Resource.Name, plan.Candidates[1].Resource.Name, plan.Candidates[2].Resource.Name}
	want := []string{"ing", "svc", "cfg"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("deletion order = %v, want %v", got, want)
	}

	cyclic, err := BuildPlan(PlanInput{
		DesignID:   testDesignID,
		ContextID:  testContextID,
		AllowEmpty: true,
		DryRun:     true,
		Prior: []PriorRecord{
			{Resource: cm, DependsOn: []string{"svc"}},
			{Resource: svc, DependsOn: []string{"cm"}},
		},
		Live: []LiveObject{
			{Resource: cm, Labels: map[string]string{DesignIDLabel: testDesignID}},
			{Resource: svc, Labels: map[string]string{DesignIDLabel: testDesignID}},
		},
	})
	if err != nil {
		t.Fatalf("BuildPlan cyclic error: %v", err)
	}
	if len(cyclic.Candidates) != 2 {
		t.Fatalf("cyclic candidates = %d, want 2", len(cyclic.Candidates))
	}
	if cyclic.Candidates[0].Resource.Name != "svc" || cyclic.Candidates[1].Resource.Name != "cfg" {
		t.Fatalf("cyclic fallback order = [%s, %s], want [svc, cfg]", cyclic.Candidates[0].Resource.Name, cyclic.Candidates[1].Resource.Name)
	}
}

func TestRevalidateBeforeDeleteDetectsDrift(t *testing.T) {
	orig := ResourceIdentity{APIGroup: "", APIVersion: "v1", Kind: "ConfigMap", Namespace: "app", Name: "cfg", UID: "uid-1", ComponentID: "c1"}
	cand := Candidate{Resource: orig, ResourceVersion: "10"}
	prior := &PriorRecord{Resource: orig}

	freshOK := LiveObject{Resource: orig, Labels: map[string]string{DesignIDLabel: testDesignID}, ResourceVersion: "10"}
	if skip := RevalidateBeforeDelete(testDesignID, cand, freshOK, prior); skip != nil {
		t.Fatalf("expected nil skip for unchanged object, got %+v", skip)
	}

	for _, designID := range []string{"", "malformed", " " + testDesignID} {
		fresh := freshOK
		if designID == "" {
			fresh.Labels = nil
		} else {
			fresh = liveObj(orig, designID)
		}
		if skip := RevalidateBeforeDelete(designID, cand, fresh, prior); skip == nil || skip.Reason != SkipChangedAfterPlan {
			t.Errorf("designId %q: got %+v, want SkipChangedAfterPlan", designID, skip)
		}
	}

	freshClusterScoped := freshOK
	freshClusterScoped.Resource.ClusterScoped = true
	freshClusterScoped.Resource.Namespace = ""
	if skip := RevalidateBeforeDelete(testDesignID, cand, freshClusterScoped, prior); skip == nil ||
		skip.Reason != SkipChangedAfterPlan || !skip.Resource.ClusterScoped || skip.Resource.Namespace != "" ||
		!strings.Contains(skip.Message, "identity changed") {
		t.Errorf("got %+v, want an identity change when the resource becomes cluster scoped", skip)
	}

	historical := *prior
	historical.Resource = freshClusterScoped.Resource
	if skip := RevalidateBeforeDelete(testDesignID, cand, freshOK, &historical); skip == nil ||
		skip.Reason != SkipChangedAfterPlan || skip.Resource.Namespace != orig.Namespace || skip.Resource.ClusterScoped {
		t.Errorf("got %+v, want a skip that preserves the fresh namespaced identity", skip)
	}

	tests := []struct {
		name  string
		fresh LiveObject
		prior *PriorRecord
	}{
		{
			name:  "identity changed",
			fresh: LiveObject{Resource: ResourceIdentity{APIGroup: "", APIVersion: "v1", Kind: "ConfigMap", Namespace: "app", Name: "cfg-renamed", UID: "uid-1"}, Labels: map[string]string{DesignIDLabel: testDesignID}},
			prior: prior,
		},
		{
			name:  "uid replaced",
			fresh: LiveObject{Resource: ResourceIdentity{APIGroup: "", APIVersion: "v1", Kind: "ConfigMap", Namespace: "app", Name: "cfg", UID: "uid-2"}, Labels: map[string]string{DesignIDLabel: testDesignID}},
			prior: prior,
		},
		{
			name:  "ownerReferences attached",
			fresh: LiveObject{Resource: orig, Labels: map[string]string{DesignIDLabel: testDesignID}, HasOwnerReferences: true},
			prior: prior,
		},
		{
			name:  "prune disabled annotation added",
			fresh: LiveObject{Resource: orig, Labels: map[string]string{DesignIDLabel: testDesignID}, Annotations: map[string]string{PruneAnnotationKey: "false"}},
			prior: prior,
		},
		{
			name:  "label reassigned to another design",
			fresh: LiveObject{Resource: orig, Labels: map[string]string{DesignIDLabel: otherDesignID}},
			prior: prior,
		},
		{
			name:  "prior record removed",
			fresh: freshOK,
			prior: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			skip := RevalidateBeforeDelete(testDesignID, cand, tt.fresh, tt.prior)
			if skip == nil || skip.Reason != SkipChangedAfterPlan {
				t.Fatalf("got %+v, want SkipChangedAfterPlan", skip)
			}
		})
	}
}
