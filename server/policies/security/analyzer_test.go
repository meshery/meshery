package security

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/policies"
	compv1beta1 "github.com/meshery/schemas/models/v1beta1/component"
	modelv1beta1 "github.com/meshery/schemas/models/v1beta1/model"
	patternv1beta1 "github.com/meshery/schemas/models/v1beta1/pattern"
	"github.com/meshery/schemas/models/v1beta2/component"
	"github.com/meshery/schemas/models/v1beta2/relationship"
	design "github.com/meshery/schemas/models/v1beta3/design"
)

type noopLogger struct{}

func (noopLogger) Info(args ...any)            {}
func (noopLogger) Warnf(f string, args ...any) {}

func makeComp(id, kind, name string, cfg map[string]interface{}, isAnnotation bool) *component.ComponentDefinition {
	return &component.ComponentDefinition{
		ID:            uuid.FromStringOrNil(id),
		DisplayName:   name,
		Component:     component.Component{Kind: kind},
		Metadata:      component.ComponentDefinition_Metadata{IsAnnotation: isAnnotation},
		Configuration: cfg,
	}
}

func wildcardRules() []interface{} {
	return []interface{}{map[string]interface{}{"apiGroups": []interface{}{"*"}, "resources": []interface{}{"secrets"}, "verbs": []interface{}{"*"}}}
}

func TestAnalyze_RoleBindingToClusterRoleIsNamespaceScoped(t *testing.T) {
	cr := makeComp("00000000-0000-4000-8000-000000000001", "ClusterRole", "admin-role", map[string]interface{}{
		"metadata": map[string]interface{}{"name": "admin-role"}, "rules": wildcardRules(),
	}, false)
	rbProd := makeComp("00000000-0000-4000-8000-000000000002", "RoleBinding", "prod-bind", map[string]interface{}{
		"metadata": map[string]interface{}{"name": "prod-bind", "namespace": "prod"},
		"roleRef":  map[string]interface{}{"kind": "ClusterRole", "name": "admin-role"},
		"subjects": []interface{}{map[string]interface{}{"kind": "ServiceAccount", "name": "api-sa"}},
	}, false)
	sa := makeComp("00000000-0000-4000-8000-000000000003", "ServiceAccount", "api-sa", map[string]interface{}{
		"metadata": map[string]interface{}{"name": "api-sa", "namespace": "prod"},
	}, false)
	dep := makeComp("00000000-0000-4000-8000-000000000004", "Deployment", "api", map[string]interface{}{
		"metadata": map[string]interface{}{"name": "api", "namespace": "prod"},
		"spec":     map[string]interface{}{"template": map[string]interface{}{"spec": map[string]interface{}{"serviceAccountName": "api-sa"}}},
	}, false)

	got := Analyze(design.PatternFile{Name: "rb-to-cr", Components: []*component.ComponentDefinition{cr, rbProd, sa, dep}})
	wantPath := []string{"ClusterRole/admin-role", "RoleBinding/prod-bind", "ServiceAccount/api-sa", "Deployment/api"}
	if len(got.Findings) != 1 || got.Findings[0].Severity != SeverityHigh || got.Findings[0].Scope != "namespace:prod" || got.Findings[0].BlastRadius != 3 || got.Findings[0].TargetID != cr.ID.String() || !reflect.DeepEqual(got.Findings[0].Path, wantPath) {
		t.Fatalf("unexpected finding: %+v", got.Findings)
	}

	// Second binding to the same SA/Deployment must not double-count BlastRadius.
	rbProd2 := makeComp("00000000-0000-4000-8000-000000000006", "RoleBinding", "prod-bind-2", map[string]interface{}{
		"metadata": map[string]interface{}{"name": "prod-bind-2", "namespace": "prod"},
		"roleRef":  map[string]interface{}{"kind": "ClusterRole", "name": "admin-role"},
		"subjects": []interface{}{map[string]interface{}{"kind": "ServiceAccount", "name": "api-sa"}},
	}, false)
	dup := Analyze(design.PatternFile{Name: "dup-bind", Components: []*component.ComponentDefinition{cr, rbProd, rbProd2, sa, dep}})
	if dup.Findings[0].BlastRadius != 3 {
		t.Fatalf("dup BlastRadius = %d, want 3", dup.Findings[0].BlastRadius)
	}

	rbAlpha := makeComp("00000000-0000-4000-8000-000000000005", "RoleBinding", "alpha-bind", map[string]interface{}{
		"metadata": map[string]interface{}{"name": "alpha-bind", "namespace": "alpha"},
		"roleRef":  map[string]interface{}{"kind": "ClusterRole", "name": "admin-role"},
	}, false)
	multi := Analyze(design.PatternFile{Name: "multi-ns", Components: []*component.ComponentDefinition{cr, rbProd, rbAlpha}})
	if multi.Findings[0].Severity != SeverityHigh || multi.Findings[0].Scope != "namespaces:alpha,prod" {
		t.Fatalf("multi-ns RB to ClusterRole = (%s, %s), want (high, namespaces:alpha,prod)", multi.Findings[0].Severity, multi.Findings[0].Scope)
	}
}

func TestAnalyze_GuardsWildcardsAndSerialization(t *testing.T) {
	// Clean report must marshal findings as [] (not null).
	clean := Analyze(design.PatternFile{Name: "clean", Components: []*component.ComponentDefinition{
		makeComp("00000000-0000-4000-8000-000000000014", "Role", "reader", map[string]interface{}{
			"metadata": map[string]interface{}{"name": "reader", "namespace": "prod"},
			"rules":    []interface{}{map[string]interface{}{"apiGroups": []interface{}{""}, "resources": []interface{}{"configmaps"}, "verbs": []interface{}{"get"}}},
		}, false),
		makeComp("00000000-0000-4000-8000-000000000015", "ClusterRole", "note", map[string]interface{}{"rules": wildcardRules()}, true),
	}})
	raw, _ := json.Marshal(clean)
	if !strings.Contains(string(raw), `"findings":[]`) {
		t.Fatalf("expected empty JSON array, got %s", raw)
	}

	// Wildcard variants without verbs: ["*"].
	cases := []struct{ kind, field, val, want string }{
		{"Role", "resources", "*", "wildcard resources '*'"},
		{"Role", "apiGroups", "*", "wildcard apiGroups '*'"},
		{"Role", "resources", "pods/*", "wildcard resources '*'"},
		{"Role", "resources", "*/scale", "wildcard resources '*'"},
		{"ClusterRole", "nonResourceURLs", "*", "wildcard nonResourceURLs '*'"},
		{"ClusterRole", "nonResourceURLs", "/healthz*", "wildcard nonResourceURLs '*'"},
	}
	for _, tc := range cases {
		rule := map[string]interface{}{"apiGroups": []interface{}{""}, "resources": []interface{}{"pods"}, "verbs": []interface{}{"get"}, tc.field: []interface{}{tc.val}}
		got := Analyze(design.PatternFile{Components: []*component.ComponentDefinition{
			makeComp("00000000-0000-4000-8000-000000000030", tc.kind, "r", map[string]interface{}{"rules": []interface{}{rule}}, false),
		}})
		if len(got.Findings) != 1 || !strings.Contains(got.Findings[0].Message, tc.want) {
			t.Fatalf("%s %s=%s: got %+v, want %q", tc.kind, tc.field, tc.val, got.Findings, tc.want)
		}
	}

	// Built-in Group and User subjects resolving to ServiceAccounts.
	devSAID := "00000000-0000-4000-8000-000000000064"
	for _, sub := range []map[string]interface{}{
		{"kind": "Group", "name": "system:serviceaccounts:prod"},
		{"kind": "User", "name": "system:serviceaccount:prod:app-sa"},
	} {
		res := Analyze(design.PatternFile{Components: []*component.ComponentDefinition{
			makeComp("00000000-0000-4000-8000-000000000060", "Role", "w", map[string]interface{}{"metadata": map[string]interface{}{"name": "w", "namespace": "prod"}, "rules": wildcardRules()}, false),
			makeComp("00000000-0000-4000-8000-000000000061", "RoleBinding", "rb", map[string]interface{}{
				"metadata": map[string]interface{}{"name": "rb", "namespace": "prod"},
				"roleRef":  map[string]interface{}{"kind": "Role", "name": "w"},
				"subjects": []interface{}{sub},
			}, false),
			makeComp("00000000-0000-4000-8000-000000000062", "ServiceAccount", "app-sa", map[string]interface{}{"metadata": map[string]interface{}{"name": "app-sa", "namespace": "prod"}}, false),
			makeComp(devSAID, "ServiceAccount", "app-sa", map[string]interface{}{"metadata": map[string]interface{}{"name": "app-sa", "namespace": "dev"}}, false),
			makeComp("00000000-0000-4000-8000-000000000063", "Pod", "app", map[string]interface{}{"metadata": map[string]interface{}{"name": "app", "namespace": "prod"}, "spec": map[string]interface{}{"serviceAccountName": "app-sa"}}, false),
		}})
		want := []string{"Role/w", "RoleBinding/rb", "ServiceAccount/app-sa", "Pod/app"}
		if len(res.Findings) != 1 || res.Findings[0].BlastRadius != 3 || !reflect.DeepEqual(res.Findings[0].Path, want) {
			t.Fatalf("subject %v: got %+v, want blast=3 path=%v", sub, res.Findings, want)
		}
		for _, id := range res.Findings[0].ComponentIDs {
			if id == devSAID {
				t.Fatalf("subject %v matched dev ServiceAccount: %+v", sub, res.Findings[0].ComponentIDs)
			}
		}
	}

	// Bare system:serviceaccounts matches ServiceAccounts across namespaces while keeping the binding's scope.
	bare := Analyze(design.PatternFile{Components: []*component.ComponentDefinition{
		makeComp("00000000-0000-4000-8000-000000000060", "ClusterRole", "w", map[string]interface{}{"metadata": map[string]interface{}{"name": "w"}, "rules": wildcardRules()}, false),
		makeComp("00000000-0000-4000-8000-000000000061", "RoleBinding", "rb", map[string]interface{}{
			"metadata": map[string]interface{}{"name": "rb", "namespace": "prod"},
			"roleRef":  map[string]interface{}{"kind": "ClusterRole", "name": "w"},
			"subjects": []interface{}{map[string]interface{}{"kind": "Group", "name": "system:serviceaccounts"}},
		}, false),
		makeComp("00000000-0000-4000-8000-000000000062", "ServiceAccount", "app-sa", map[string]interface{}{"metadata": map[string]interface{}{"name": "app-sa", "namespace": "prod"}}, false),
		makeComp(devSAID, "ServiceAccount", "dev-sa", map[string]interface{}{"metadata": map[string]interface{}{"name": "dev-sa", "namespace": "dev"}}, false),
		makeComp("00000000-0000-4000-8000-000000000063", "Pod", "app", map[string]interface{}{"metadata": map[string]interface{}{"name": "app", "namespace": "prod"}, "spec": map[string]interface{}{"serviceAccountName": "app-sa"}}, false),
	}})
	if len(bare.Findings) != 1 || bare.Findings[0].Severity != SeverityHigh || bare.Findings[0].Scope != "namespace:prod" || bare.Findings[0].BlastRadius != 4 {
		t.Fatalf("bare system:serviceaccounts: got %+v, want high namespace:prod blast=4", bare.Findings)
	}

	// Unpatched graph edge must not bind a mismatched RoleBinding; witness path stays on one branch;
	// explicit empty subjects blocks spec.subjects fallback; cross-ns workload edge is ignored; omitted SA defaults to "default".
	approved, pending := relationship.Approved, relationship.Pending
	crID, rbID := uuid.FromStringOrNil("00000000-0000-4000-8000-000000000041"), uuid.FromStringOrNil("00000000-0000-4000-8000-000000000042")
	saAID, saBID := uuid.FromStringOrNil("00000000-0000-4000-8000-000000000043"), uuid.FromStringOrNil("00000000-0000-4000-8000-000000000044")
	devPodID := uuid.FromStringOrNil("00000000-0000-4000-8000-000000000045")
	crb := Analyze(design.PatternFile{
		Components: []*component.ComponentDefinition{
			makeComp(crID.String(), "ClusterRole", "unbound", map[string]interface{}{"metadata": map[string]interface{}{"name": "unbound"}, "rules": wildcardRules()}, false),
			makeComp(rbID.String(), "RoleBinding", "other-rb", map[string]interface{}{
				"metadata": map[string]interface{}{"name": "other-rb", "namespace": "prod"},
				"roleRef":  map[string]interface{}{"kind": "Role", "name": "different"},
			}, false),
			makeComp("00000000-0000-4000-8000-000000000049", "RoleBinding", "bad-group-rb", map[string]interface{}{
				"metadata": map[string]interface{}{"name": "bad-group-rb", "namespace": "prod"},
				"roleRef":  map[string]interface{}{"apiGroup": "apps", "kind": "ClusterRole", "name": "unbound"},
			}, false),
		},
		Relationships: []*relationship.RelationshipDefinition{{Status: &approved, Selectors: &relationship.SelectorSet{{Allow: relationship.Selector{
			From: []relationship.SelectorItem{{ID: &crID}}, To: []relationship.SelectorItem{{ID: &rbID}},
		}}}}},
	})
	if crb.Findings[0].Severity != SeverityCritical || crb.Findings[0].Scope != "cluster" {
		t.Fatalf("unpatched edge or incompatible apiGroup downgraded ClusterRole: %+v", crb.Findings[0])
	}

	branch := Analyze(design.PatternFile{
		Components: []*component.ComponentDefinition{
			makeComp(crID.String(), "Role", "w", map[string]interface{}{"metadata": map[string]interface{}{"name": "w", "namespace": "prod"}, "rules": wildcardRules()}, false),
			makeComp(rbID.String(), "RoleBinding", "rb", map[string]interface{}{
				"metadata": map[string]interface{}{"name": "rb", "namespace": "prod"},
				"roleRef":  map[string]interface{}{"kind": "Role", "name": "w"},
				"subjects": []interface{}{
					map[string]interface{}{"kind": "ServiceAccount", "name": "sa-a"},
					map[string]interface{}{"kind": "ServiceAccount", "name": "default"},
				},
			}, false),
			makeComp("00000000-0000-4000-8000-000000000046", "RoleBinding", "empty-rb", map[string]interface{}{
				"metadata": map[string]interface{}{"name": "empty-rb", "namespace": "prod"},
				"roleRef":  map[string]interface{}{"kind": "Role", "name": "w"},
				"subjects": []interface{}{},
				"spec":     map[string]interface{}{"subjects": []interface{}{map[string]interface{}{"name": "ghost"}}},
			}, false),
			makeComp(saAID.String(), "ServiceAccount", "sa-a", map[string]interface{}{"metadata": map[string]interface{}{"name": "sa-a", "namespace": "prod"}}, false),
			makeComp(saBID.String(), "ServiceAccount", "default", map[string]interface{}{"metadata": map[string]interface{}{"name": "default", "namespace": "prod"}}, false),
			makeComp("00000000-0000-4000-8000-000000000047", "ServiceAccount", "ghost", map[string]interface{}{"metadata": map[string]interface{}{"name": "ghost", "namespace": "prod"}}, false),
			makeComp("00000000-0000-4000-8000-000000000048", "Pod", "api", map[string]interface{}{"metadata": map[string]interface{}{"name": "api", "namespace": "prod"}, "spec": map[string]interface{}{}}, false),
			makeComp(devPodID.String(), "Pod", "dev-api", map[string]interface{}{"metadata": map[string]interface{}{"name": "dev-api", "namespace": "dev"}, "spec": map[string]interface{}{}}, false),
		},
		Relationships: []*relationship.RelationshipDefinition{{Status: &approved, Selectors: &relationship.SelectorSet{{Allow: relationship.Selector{
			From: []relationship.SelectorItem{{ID: &saAID}}, To: []relationship.SelectorItem{{ID: &devPodID}},
		}}}}},
	})
	wantPath := []string{"Role/w", "RoleBinding/rb", "ServiceAccount/default", "Pod/api"}
	if !reflect.DeepEqual(branch.Findings[0].Path, wantPath) || branch.Findings[0].BlastRadius != 4 {
		t.Fatalf("got path=%v blast=%d, want path=%v blast=4", branch.Findings[0].Path, branch.Findings[0].BlastRadius, wantPath)
	}

	// Regression: stable path tie-breaker, explicit serviceAccountName overriding approved edges, and pending edge ignored.
	podPID, podQID := uuid.FromStringOrNil("00000000-0000-4000-8000-000000000051"), uuid.FromStringOrNil("00000000-0000-4000-8000-000000000052")
	saExplicitID, podExplicitID, podPendingID := uuid.FromStringOrNil("00000000-0000-4000-8000-000000000053"), uuid.FromStringOrNil("00000000-0000-4000-8000-000000000054"), uuid.FromStringOrNil("00000000-0000-4000-8000-000000000055")
	roleTie := makeComp(crID.String(), "Role", "w", map[string]interface{}{"metadata": map[string]interface{}{"name": "w", "namespace": "prod"}, "rules": wildcardRules()}, false)
	rbTie := makeComp(rbID.String(), "RoleBinding", "rb", map[string]interface{}{
		"metadata": map[string]interface{}{"name": "rb", "namespace": "prod"},
		"roleRef":  map[string]interface{}{"kind": "Role", "name": "w"},
		"subjects": []interface{}{map[string]interface{}{"kind": "ServiceAccount", "name": "sa-a"}},
	}, false)
	saTie := makeComp(saExplicitID.String(), "ServiceAccount", "sa-a", map[string]interface{}{"metadata": map[string]interface{}{"name": "sa-a", "namespace": "prod"}}, false)
	podP := makeComp(podPID.String(), "Pod", "p", map[string]interface{}{"metadata": map[string]interface{}{"name": "p", "namespace": "prod"}, "spec": map[string]interface{}{"serviceAccountName": "sa-a"}}, false)
	podQ := makeComp(podQID.String(), "Pod", "q", map[string]interface{}{"metadata": map[string]interface{}{"name": "q", "namespace": "prod"}, "spec": map[string]interface{}{"serviceAccountName": "sa-a"}}, false)
	podOther := makeComp(podExplicitID.String(), "Pod", "other", map[string]interface{}{"metadata": map[string]interface{}{"name": "other", "namespace": "prod"}, "spec": map[string]interface{}{"serviceAccountName": "sa-b"}}, false)
	podPend := makeComp(podPendingID.String(), "Pod", "pend", map[string]interface{}{"metadata": map[string]interface{}{"name": "pend", "namespace": "prod"}, "spec": map[string]interface{}{}}, false)
	saUnboundID := uuid.FromStringOrNil("00000000-0000-4000-8000-000000000056")
	saUnbound := makeComp(saUnboundID.String(), "ServiceAccount", "sa-b", map[string]interface{}{"metadata": map[string]interface{}{"name": "sa-b", "namespace": "prod"}}, false)
	rels := []*relationship.RelationshipDefinition{
		{Status: &approved, Selectors: &relationship.SelectorSet{{Allow: relationship.Selector{From: []relationship.SelectorItem{{ID: &saExplicitID}}, To: []relationship.SelectorItem{{ID: &podExplicitID}}}}}},
		{Status: &approved, Selectors: &relationship.SelectorSet{{Allow: relationship.Selector{From: []relationship.SelectorItem{{ID: &rbID}}, To: []relationship.SelectorItem{{ID: &saUnboundID}}}}}},
		{Status: &pending, Selectors: &relationship.SelectorSet{{Allow: relationship.Selector{From: []relationship.SelectorItem{{ID: &saExplicitID}}, To: []relationship.SelectorItem{{ID: &podPendingID}}}}}},
	}
	r1 := Analyze(design.PatternFile{Components: []*component.ComponentDefinition{roleTie, rbTie, saTie, saUnbound, podP, podQ, podOther, podPend}, Relationships: rels})
	r2 := Analyze(design.PatternFile{Components: []*component.ComponentDefinition{roleTie, rbTie, saTie, saUnbound, podQ, podP, podOther, podPend}, Relationships: rels})
	if !reflect.DeepEqual(r1.Findings[0].Path, r2.Findings[0].Path) || r1.Findings[0].BlastRadius != 4 {
		t.Fatalf("tie/override/pending failed: r1=%+v r2=%+v", r1.Findings[0], r2.Findings[0])
	}
}

func TestAnalyze_GoEngineRelationshipOnlyChain(t *testing.T) {
	loadRel := func(name string) *relationship.RelationshipDefinition {
		matches, err := filepath.Glob("../../../models/kubernetes/*/*/relationships/" + name)
		if err != nil || len(matches) == 0 {
			t.Fatalf("glob %s: %v (matches=%d)", name, err, len(matches))
		}
		sort.Strings(matches)
		b, err := os.ReadFile(matches[len(matches)-1])
		if err != nil {
			t.Fatalf("read %s: %v", matches[len(matches)-1], err)
		}
		var rel relationship.RelationshipDefinition
		if err := json.Unmarshal(b, &rel); err != nil {
			t.Fatalf("unmarshal %s: %v", name, err)
		}
		return &rel
	}
	permName, refName := "edge-binding-permission-homji.json", "edge-non-binding-reference-uhtaf.json"
	regRels := []*relationship.RelationshipDefinition{loadRel(permName), loadRel(refName)}
	modelVer := regRels[0].Model.Model.Version

	comp := func(id, kind, name string, cfg map[string]interface{}) *compv1beta1.ComponentDefinition {
		return &compv1beta1.ComponentDefinition{
			ID: uuid.FromStringOrNil(id), DisplayName: name, Component: compv1beta1.Component{Kind: kind, Version: "v1"},
			ModelReference: modelv1beta1.ModelReference{Name: "kubernetes", Model: modelv1beta1.Model{Version: modelVer}, Registrant: modelv1beta1.RegistrantReference{Kind: "github"}},
			Configuration:  cfg,
		}
	}
	roleID, rbID := uuid.FromStringOrNil("00000000-0000-4000-8000-000000000021"), uuid.FromStringOrNil("00000000-0000-4000-8000-000000000022")
	saID, podID := uuid.FromStringOrNil("00000000-0000-4000-8000-000000000023"), uuid.FromStringOrNil("00000000-0000-4000-8000-000000000024")
	roleKind, saKind, podKind, approved := "Role", "ServiceAccount", "Pod", relationship.Approved

	permRel := loadRel(permName)
	permRel.ID, permRel.Status = uuid.FromStringOrNil("11111111-1111-4111-8111-111111111111"), &approved
	f0, t0 := &(*permRel.Selectors)[0].Allow.From[0], &(*permRel.Selectors)[0].Allow.To[0]
	f0.ID, f0.Kind, (*f0.Match.To)[0].ID, (*f0.Match.To)[0].Kind = &roleID, &roleKind, &rbID, "RoleBinding"
	t0.ID, t0.Kind, (*t0.Match.From)[0].ID, (*t0.Match.From)[0].Kind = &saID, &saKind, &rbID, "RoleBinding"

	saPodRel := loadRel(refName)
	saPodRel.ID, saPodRel.Status = uuid.FromStringOrNil("22222222-2222-4222-8222-222222222222"), &approved
	(*saPodRel.Selectors)[0].Allow.From[0].ID, (*saPodRel.Selectors)[0].Allow.From[0].Kind = &saID, &saKind
	(*saPodRel.Selectors)[0].Allow.To[0].ID, (*saPodRel.Selectors)[0].Allow.To[0].Kind = &podID, &podKind

	in := patternv1beta1.PatternFile{
		Name: "rel-only",
		Components: []*compv1beta1.ComponentDefinition{
			comp(roleID.String(), "Role", "wildcard-role", map[string]interface{}{"metadata": map[string]interface{}{"name": "wildcard-role", "namespace": "prod"}, "rules": wildcardRules()}),
			comp(rbID.String(), "RoleBinding", "wildcard-rb", map[string]interface{}{"metadata": map[string]interface{}{"name": "wildcard-rb", "namespace": "prod"}, "spec": map[string]interface{}{}}),
			comp(saID.String(), "ServiceAccount", "app-sa", map[string]interface{}{"metadata": map[string]interface{}{"name": "app-sa", "namespace": "prod"}}),
			comp(podID.String(), "Pod", "app-pod", map[string]interface{}{"metadata": map[string]interface{}{"name": "app-pod", "namespace": "prod"}, "spec": map[string]interface{}{}}),
		},
		Relationships: []*relationship.RelationshipDefinition{permRel, saPodRel},
	}

	resp, err := policies.NewGoEngine(noopLogger{}).EvaluateDesign(context.Background(), in, regRels)
	if err != nil {
		t.Fatalf("EvaluateDesign: %v", err)
	}
	var out design.PatternFile
	for _, c := range resp.Design.Components {
		out.Components = append(out.Components, makeComp(c.ID.String(), c.Component.Kind, c.DisplayName, c.Configuration, false))
	}
	got := Analyze(out)
	wantPath := []string{"Role/wildcard-role", "RoleBinding/wildcard-rb", "ServiceAccount/app-sa", "Pod/app-pod"}
	if len(got.Findings) != 1 || !reflect.DeepEqual(got.Findings[0].Path, wantPath) {
		t.Fatalf("got findings %+v, want path %v", got.Findings, wantPath)
	}
}
