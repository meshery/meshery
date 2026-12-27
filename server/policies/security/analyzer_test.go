package security

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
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
	if len(got.Findings) != 1 {
		t.Fatalf("got %d findings, want 1: %+v", len(got.Findings), got.Findings)
	}
	f := got.Findings[0]
	wantPath := []string{"ClusterRole/admin-role", "RoleBinding/prod-bind", "ServiceAccount/api-sa", "Deployment/api"}
	if f.Severity != SeverityHigh || f.Scope != "namespace:prod" || f.BlastRadius != 3 || !reflect.DeepEqual(f.Path, wantPath) {
		t.Fatalf("unexpected finding: %+v", f)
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

func TestAnalyze_ClusterRoleBindingAndCrossNSGuards(t *testing.T) {
	roleID, otherRBID := uuid.FromStringOrNil("00000000-0000-4000-8000-000000000012"), uuid.FromStringOrNil("00000000-0000-4000-8000-000000000013")
	d := design.PatternFile{
		Name: "mixed-scope",
		Components: []*component.ComponentDefinition{
			makeComp("00000000-0000-4000-8000-000000000010", "ClusterRole", "super", map[string]interface{}{
				"metadata": map[string]interface{}{"name": "super"}, "rules": wildcardRules(),
			}, false),
			makeComp("00000000-0000-4000-8000-000000000011", "ClusterRoleBinding", "super-bind", map[string]interface{}{
				"metadata": map[string]interface{}{"name": "super-bind"},
				"roleRef":  map[string]interface{}{"kind": "ClusterRole", "name": "super"},
			}, false),
			makeComp(roleID.String(), "Role", "ns-wild", map[string]interface{}{
				"metadata": map[string]interface{}{"name": "ns-wild", "namespace": "prod"}, "rules": wildcardRules(),
			}, false),
			// Wrong namespace: must NOT attach via roleRef or relationship edge.
			makeComp(otherRBID.String(), "RoleBinding", "other-bind", map[string]interface{}{
				"metadata": map[string]interface{}{"name": "other-bind", "namespace": "other"},
				"roleRef":  map[string]interface{}{"kind": "Role", "name": "ns-wild"},
			}, false),
			makeComp("00000000-0000-4000-8000-000000000014", "Role", "reader", map[string]interface{}{
				"metadata": map[string]interface{}{"name": "reader", "namespace": "prod"},
				"rules":    []interface{}{map[string]interface{}{"apiGroups": []interface{}{""}, "resources": []interface{}{"configmaps"}, "verbs": []interface{}{"get"}}},
			}, false),
			makeComp("00000000-0000-4000-8000-000000000015", "ClusterRole", "note", map[string]interface{}{"rules": wildcardRules()}, true),
		},
		Relationships: []*relationship.RelationshipDefinition{{
			Selectors: &relationship.SelectorSet{{Allow: relationship.Selector{
				From: []relationship.SelectorItem{{ID: &roleID}},
				To:   []relationship.SelectorItem{{ID: &otherRBID}},
			}}},
		}},
	}

	got := Analyze(d)
	if len(got.Findings) != 2 {
		t.Fatalf("got %d findings, want 2: %+v", len(got.Findings), got.Findings)
	}
	if got.Findings[0].Severity != SeverityCritical || got.Findings[0].Scope != "cluster" {
		t.Errorf("finding[0] = (%s, %s), want (critical, cluster)", got.Findings[0].Severity, got.Findings[0].Scope)
	}
	if got.Findings[1].Scope != "namespace:prod" || got.Findings[1].BlastRadius != 1 || len(got.Findings[1].Path) != 1 {
		t.Errorf("cross-ns RoleBinding leaked into Role finding: %+v", got.Findings[1])
	}
}

func TestAnalyze_GoEngineRelationshipOnlyChain(t *testing.T) {
	loadRel := func(path string) *relationship.RelationshipDefinition {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		var rel relationship.RelationshipDefinition
		if err := json.Unmarshal(b, &rel); err != nil {
			t.Fatalf("unmarshal %s: %v", path, err)
		}
		return &rel
	}
	base := "../../../models/kubernetes/v1.37.1/v1.0.0/relationships/"
	permPath, refPath := base+"edge-binding-permission-homji.json", base+"edge-non-binding-reference-uhtaf.json"
	regRels := []*relationship.RelationshipDefinition{loadRel(permPath), loadRel(refPath)}

	comp := func(id, kind, name string, cfg map[string]interface{}) *compv1beta1.ComponentDefinition {
		return &compv1beta1.ComponentDefinition{
			ID: uuid.FromStringOrNil(id), DisplayName: name, Component: compv1beta1.Component{Kind: kind, Version: "v1"},
			ModelReference: modelv1beta1.ModelReference{Name: "kubernetes", Model: modelv1beta1.Model{Version: "v1.37.1"}, Registrant: modelv1beta1.RegistrantReference{Kind: "github"}},
			Configuration:  cfg,
		}
	}
	roleID, rbID := uuid.FromStringOrNil("00000000-0000-4000-8000-000000000021"), uuid.FromStringOrNil("00000000-0000-4000-8000-000000000022")
	saID, podID := uuid.FromStringOrNil("00000000-0000-4000-8000-000000000023"), uuid.FromStringOrNil("00000000-0000-4000-8000-000000000024")
	roleKind, saKind, podKind, approved := "Role", "ServiceAccount", "Pod", relationship.Approved

	permRel := loadRel(permPath)
	permRel.ID, permRel.Status = uuid.FromStringOrNil("11111111-1111-4111-8111-111111111111"), &approved
	f0, t0 := &(*permRel.Selectors)[0].Allow.From[0], &(*permRel.Selectors)[0].Allow.To[0]
	f0.ID, f0.Kind, (*f0.Match.To)[0].ID, (*f0.Match.To)[0].Kind = &roleID, &roleKind, &rbID, "RoleBinding"
	t0.ID, t0.Kind, (*t0.Match.From)[0].ID, (*t0.Match.From)[0].Kind = &saID, &saKind, &rbID, "RoleBinding"

	saPodRel := loadRel(refPath)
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
