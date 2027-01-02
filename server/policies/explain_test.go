package policies

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/meshery/schemas/models/v1beta1/component"
	modelv1beta1 "github.com/meshery/schemas/models/v1beta1/model"
	"github.com/meshery/schemas/models/v1beta1/pattern"
	"github.com/meshery/schemas/models/v1beta2/relationship"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// explainComp builds a Kubernetes component whose ID depends only on its kind
// and name.
func explainComp(kind, name string, spec map[string]interface{}) *component.ComponentDefinition {
	comp := newTestComponent(name, kind)
	comp.ID = staticUUID(kind + "/" + name)
	if spec != nil {
		comp.Configuration["spec"] = spec
	}
	return comp
}

func inNamespace(comp *component.ComponentDefinition, namespace string) *component.ComponentDefinition {
	setComponentNamespace(comp, namespace)
	return comp
}

func inModel(comp *component.ComponentDefinition, model string) *component.ComponentDefinition {
	comp.ModelReference.Name = model
	return comp
}

func claims(name string) map[string]interface{} {
	return map[string]interface{}{"claimName": name}
}

// claimDefinition links a Deployment to the PersistentVolumeClaim it names in
// configuration.spec.claimName.
func claimDefinition() *relationship.RelationshipDefinition {
	return pairDefinition("reference", "Deployment", "PersistentVolumeClaim")
}

// pairDefinition links a component of fromKind to the component of toKind that
// its configuration.spec.claimName names.
func pairDefinition(subType, fromKind, toKind string) *relationship.RelationshipDefinition {
	mutatedRef := relationship.MutatedRef{{"configuration", "spec", "claimName"}}
	mutatorRef := relationship.MutatorRef{{"configuration", "metadata", "name"}}
	model := modelv1beta1.ModelReference{Name: "kubernetes"}
	return &relationship.RelationshipDefinition{
		Kind:             relationship.Edge,
		RelationshipType: "non-binding",
		SubType:          subType,
		Model:            model,
		Selectors: &relationship.SelectorSet{{
			Allow: relationship.Selector{
				From: []relationship.SelectorItem{{
					Kind:  &fromKind,
					Model: &model,
					RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
						MutatedRef: &mutatedRef,
					},
				}},
				To: []relationship.SelectorItem{{
					Kind:  &toKind,
					Model: &model,
					RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
						MutatorRef: &mutatorRef,
					},
				}},
			},
		}},
	}
}

// explainBindingFixture returns a Role, RoleBinding and ServiceAccount that a
// binding definition links.
func explainBindingFixture() (role, binding, account *component.ComponentDefinition, relDef *relationship.RelationshipDefinition) {
	design, relDef := buildWildcardBindingFixture(1, map[string]int{})
	relDef.SubType = "permission"
	relDef.Model.Name = "kubernetes"
	role, binding, account = design.Components[0], design.Components[1], design.Components[2]
	role.DisplayName, binding.DisplayName, account.DisplayName = "reader", "read-pods", "bot"
	for _, comp := range design.Components {
		comp.ModelReference.Name = "kubernetes"
		comp.Configuration["metadata"] = map[string]interface{}{}
	}
	return role, binding, account, relDef
}

func evaluateForReasons(
	t *testing.T,
	design pattern.PatternFile,
	relDefs []*relationship.RelationshipDefinition,
	opts ...EvaluateOption,
) pattern.EvaluationResponse {
	t.Helper()
	resp, err := NewGoEngine(bindingPolicyTestLogger{}).EvaluateDesign(context.Background(), design, relDefs, opts...)
	require.NoError(t, err)
	return resp
}

// explainEvaluated evaluates the components, then explains the result.
func explainEvaluated(t *testing.T, comps []*component.ComponentDefinition, relDefs ...*relationship.RelationshipDefinition) []string {
	t.Helper()
	resp := evaluateForReasons(t, *makePatternFile(comps, nil), relDefs)
	lines, err := NewGoEngine(bindingPolicyTestLogger{}).ExplainUnmatched(context.Background(), &resp.Design, relDefs)
	require.NoError(t, err)
	return lines
}

func TestExplainUnmatched(t *testing.T) {
	denied := claimDefinition()
	deploymentKind, claimKind := "Deployment", "PersistentVolumeClaim"
	(*denied.Selectors)[0].Deny = &relationship.Selector{
		From: []relationship.SelectorItem{{Kind: &deploymentKind}},
		To:   []relationship.SelectorItem{{Kind: &claimKind}},
	}
	drawnByUser := claimDefinition()
	for _, sel := range []*relationship.SelectorItem{&(*drawnByUser.Selectors)[0].Allow.From[0], &(*drawnByUser.Selectors)[0].Allow.To[0]} {
		sel.RelationshipDefinitionSelectorsPatch = nil
	}

	tests := []struct {
		name   string
		comps  []*component.ComponentDefinition
		relDef *relationship.RelationshipDefinition
		want   []string
	}{
		{
			name: "values differ",
			comps: []*component.ComponentDefinition{
				explainComp("Deployment", "web", claims("dta")),
				explainComp("PersistentVolumeClaim", "data", nil),
			},
			relDef: claimDefinition(),
			want: []string{"not matched edge/non-binding/reference from Deployment/web to PersistentVolumeClaim/data: " +
				"configuration.metadata.name on PersistentVolumeClaim/data does not match configuration.spec.claimName on Deployment/web"},
		},
		{
			name: "field not set",
			comps: []*component.ComponentDefinition{
				explainComp("Deployment", "web", nil),
				explainComp("PersistentVolumeClaim", "data", nil),
			},
			relDef: claimDefinition(),
			want: []string{"not matched edge/non-binding/reference from Deployment/web to PersistentVolumeClaim/data: " +
				"configuration.spec.claimName is not set on Deployment/web"},
		},
		{
			name: "different namespaces",
			comps: []*component.ComponentDefinition{
				inNamespace(explainComp("Deployment", "web", claims("data")), "prod"),
				inNamespace(explainComp("PersistentVolumeClaim", "data", nil), "dev"),
			},
			relDef: claimDefinition(),
			want: []string{"not matched edge/non-binding/reference from Deployment/web to PersistentVolumeClaim/data: " +
				"they are not in the same namespace"},
		},
		{
			name: "denied pair",
			comps: []*component.ComponentDefinition{
				explainComp("Deployment", "web", claims("data")),
				explainComp("PersistentVolumeClaim", "data", nil),
			},
			relDef: denied,
			want: []string{"not matched edge/non-binding/reference from Deployment/web to PersistentVolumeClaim/data: " +
				"the definition denies this pair"},
		},
		{
			name: "cluster-scoped form of the expected kind",
			comps: []*component.ComponentDefinition{
				explainComp("Certificate", "tls", claims("ca")),
				explainComp("ClusterIssuer", "ca", nil),
			},
			relDef: pairDefinition("reference", "Certificate", "Issuer"),
			want: []string{"not matched edge/non-binding/reference from Certificate/tls to ClusterIssuer/ca: " +
				`the selector expects kind "Issuer", got "ClusterIssuer"`},
		},
		{
			name: "expected kind from another model",
			comps: []*component.ComponentDefinition{
				explainComp("Deployment", "web", claims("data")),
				inModel(explainComp("PersistentVolumeClaim", "data", nil), "longhorn"),
			},
			relDef: claimDefinition(),
			want: []string{"not matched edge/non-binding/reference from Deployment/web to PersistentVolumeClaim/data: " +
				`the selector expects model "kubernetes", but PersistentVolumeClaim/data is from "longhorn"`},
		},
		{
			name: "matching pair",
			comps: []*component.ComponentDefinition{
				explainComp("Deployment", "web", claims("data")),
				explainComp("PersistentVolumeClaim", "data", nil),
			},
			relDef: claimDefinition(),
		},
		{
			name: "components that are already linked are not expected to link again",
			comps: []*component.ComponentDefinition{
				explainComp("Deployment", "web", claims("data")),
				explainComp("PersistentVolumeClaim", "data", nil),
				explainComp("PersistentVolumeClaim", "logs", nil),
			},
			relDef: claimDefinition(),
		},
		{
			name: "unrelated kinds",
			comps: []*component.ComponentDefinition{
				explainComp("Deployment", "web", claims("data")),
				explainComp("ConfigMap", "data", nil),
			},
			relDef: claimDefinition(),
		},
		{
			name: "definition that compares no fields",
			comps: []*component.ComponentDefinition{
				explainComp("Deployment", "web", claims("dta")),
				explainComp("PersistentVolumeClaim", "data", nil),
			},
			relDef: drawnByUser,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.ElementsMatch(t, tt.want, explainEvaluated(t, tt.comps, tt.relDef))
		})
	}
}

func TestExplainUnmatchedBinding(t *testing.T) {
	tests := []struct {
		name string
		edit func(role, binding, account *component.ComponentDefinition)
		want []string
	}{
		{
			name: "linked",
			edit: func(_, _, _ *component.ComponentDefinition) {},
		},
		{
			name: "only the side without a match is reported",
			edit: func(_, binding, _ *component.ComponentDefinition) {
				binding.Configuration["roleRef"] = map[string]interface{}{"name": "role-O"}
			},
			want: []string{"not matched edge/binding/permission from Role/reader to RoleBinding/read-pods: " +
				"configuration.name on Role/reader does not match configuration.roleRef.name on RoleBinding/read-pods"},
		},
		{
			name: "array paths",
			edit: func(_, _, account *component.ComponentDefinition) {
				account.Configuration["name"] = "sa-O"
			},
			want: []string{"not matched edge/binding/permission from RoleBinding/read-pods to ServiceAccount/bot: " +
				"configuration.subjects[*].name on RoleBinding/read-pods does not match configuration.name on ServiceAccount/bot"},
		},
		{
			name: "different namespaces",
			edit: func(role, binding, account *component.ComponentDefinition) {
				inNamespace(role, "dev")
				inNamespace(binding, "prod")
				inNamespace(account, "prod")
			},
			want: []string{"not matched edge/binding/permission from Role/reader to RoleBinding/read-pods: " +
				"they are not in the same namespace"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			role, binding, account, relDef := explainBindingFixture()
			tt.edit(role, binding, account)
			comps := []*component.ComponentDefinition{role, binding, account}
			assert.ElementsMatch(t, tt.want, explainEvaluated(t, comps, relDef))
		})
	}
}

func TestExplainUnmatchedBindingFallsBackToModelName(t *testing.T) {
	setup := func(t *testing.T, bindingModel string) []string {
		t.Helper()
		role, binding, account, relDef := explainBindingFixture()
		selectorModel := modelv1beta1.ModelReference{Name: "kubernetes"}
		allow := &(*relDef.Selectors)[0].Allow
		allow.From[0].Model = &selectorModel
		allow.To[0].Model = &selectorModel
		binding.ModelReference = modelv1beta1.ModelReference{Name: ""}
		binding.Model = &modelv1beta1.ModelDefinition{Name: bindingModel}
		require.Empty(t, binding.ModelReference.Name)
		require.Equal(t, bindingModel, binding.Model.Name)
		design := makePatternFile([]*component.ComponentDefinition{role, binding, account}, nil)
		lines, err := NewGoEngine(bindingPolicyTestLogger{}).ExplainUnmatched(context.Background(), design, []*relationship.RelationshipDefinition{relDef})
		require.NoError(t, err)
		return lines
	}

	t.Run("feasible binding uses model name fallback", func(t *testing.T) {
		assert.Empty(t, setup(t, "kubernetes"))
	})

	t.Run("diagnostic reports model name fallback", func(t *testing.T) {
		assert.Equal(t, []string{
			"not matched edge/binding/permission from Role/reader to ServiceAccount/bot: " +
				`RoleBinding/read-pods is from model "openshift", which neither selector expects`,
		}, setup(t, "openshift"))
	})
}

// A binding reports the components that come close to a side that nothing in the
// design fits.
func TestExplainUnmatchedBindingNearMisses(t *testing.T) {
	tests := []struct {
		name string
		edit func(role, account *component.ComponentDefinition)
		want string
	}{
		{
			name: "expected kind from another model",
			edit: func(_, account *component.ComponentDefinition) { inModel(account, "openshift") },
			want: "not matched edge/binding/permission from RoleBinding/read-pods to ServiceAccount/bot: " +
				`the selector expects model "kubernetes", but ServiceAccount/bot is from "openshift"`,
		},
		{
			name: "cluster-scoped form of the expected kind",
			edit: func(role, _ *component.ComponentDefinition) { role.Component.Kind = "ClusterRole" },
			want: "not matched edge/binding/permission from ClusterRole/reader to RoleBinding/read-pods: " +
				`the selector expects kind "Role", got "ClusterRole"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			role, binding, account, relDef := explainBindingFixture()
			allow := &(*relDef.Selectors)[0].Allow
			model := modelv1beta1.ModelReference{Name: "kubernetes"}
			allow.From[0].Model, allow.To[0].Model = &model, &model
			tt.edit(role, account)
			comps := []*component.ComponentDefinition{role, binding, account}
			assert.Equal(t, []string{tt.want}, explainEvaluated(t, comps, relDef))
		})
	}
}

// Components that share a kind and name must not hide each other's reason.
func TestExplainUnmatchedTellsComponentsWithTheSameNameApart(t *testing.T) {
	first := explainComp("PersistentVolumeClaim", "data", nil)
	second := explainComp("PersistentVolumeClaim", "data", nil)
	second.ID = staticUUID("another claim named data")
	comps := []*component.ComponentDefinition{explainComp("Deployment", "web", nil), first, second}

	var want []string
	for _, claim := range []*component.ComponentDefinition{first, second} {
		want = append(want, "not matched edge/non-binding/reference from Deployment/web to PersistentVolumeClaim/data ("+
			claim.ID.String()+"): configuration.spec.claimName is not set on Deployment/web")
	}
	assert.ElementsMatch(t, want, explainEvaluated(t, comps, claimDefinition()))
}

// An alias stands for a field of another component. It is never the reason a
// relationship is missing, so it must not appear in the output.
func TestExplainUnmatchedSkipsAliases(t *testing.T) {
	parent := explainComp("Deployment", "web", claims("data"))
	alias := explainComp("Deployment", "web-alias", nil)
	claim := explainComp("PersistentVolumeClaim", "data", nil)
	design := makePatternFile(
		[]*component.ComponentDefinition{parent, alias, claim},
		[]*relationship.RelationshipDefinition{aliasOf(alias, parent, "configuration", "spec", "claimName")},
	)

	lines, err := NewGoEngine(bindingPolicyTestLogger{}).ExplainUnmatched(
		context.Background(), design, []*relationship.RelationshipDefinition{pairDefinition("reference", "Deployment", "Secret")})
	require.NoError(t, err)
	assert.Empty(t, lines)

	claim.Configuration["metadata"] = map[string]interface{}{"name": "logs"}
	lines, err = NewGoEngine(bindingPolicyTestLogger{}).ExplainUnmatched(
		context.Background(), design, []*relationship.RelationshipDefinition{claimDefinition()})
	require.NoError(t, err)
	require.Len(t, lines, 1, "the parent is reported, its alias is not")
	assert.NotContains(t, lines[0], "web-alias")
}

// aliasOf returns an approved alias relationship from alias to a field of
// parent.
func aliasOf(alias, parent *component.ComponentDefinition, path ...string) *relationship.RelationshipDefinition {
	mutatorRef := relationship.MutatorRef{path}
	rel := &relationship.RelationshipDefinition{
		Kind:             relationship.Hierarchical,
		RelationshipType: "parent",
		SubType:          "alias",
		Model:            modelv1beta1.ModelReference{Name: "kubernetes"},
		Selectors: &relationship.SelectorSet{{
			Allow: relationship.Selector{
				From: []relationship.SelectorItem{{
					ID: &alias.ID,
					RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
						MutatorRef: &mutatorRef,
					},
				}},
				To: []relationship.SelectorItem{{ID: &parent.ID}},
			},
		}},
	}
	rel.ID = staticUUID("alias " + alias.ID.String())
	setRelStatus(rel, StatusApproved)
	return rel
}

func TestExplainUnmatchedIsReadOnlyAndRepeatable(t *testing.T) {
	role, binding, account, bindingDef := explainBindingFixture()
	binding.Configuration["roleRef"] = map[string]interface{}{"name": "role-O"}
	comps := []*component.ComponentDefinition{
		role, binding, account,
		explainComp("Deployment", "web", claims("dta")),
		explainComp("Deployment", "api", nil),
		explainComp("PersistentVolumeClaim", "data", nil),
	}
	// The registry holds one definition per model version, in no fixed order.
	relDefs := []*relationship.RelationshipDefinition{bindingDef, claimDefinition(), claimDefinition()}
	design := evaluateForReasons(t, *makePatternFile(comps, nil), relDefs).Design
	before, err := json.Marshal(design)
	require.NoError(t, err)

	engine := NewGoEngine(bindingPolicyTestLogger{})
	want, err := engine.ExplainUnmatched(context.Background(), &design, relDefs)
	require.NoError(t, err)
	require.Len(t, want, 3, "one line per pair, however many versions define it")

	slices.Reverse(relDefs)
	slices.Reverse(design.Components)
	got, err := engine.ExplainUnmatched(context.Background(), &design, relDefs)
	require.NoError(t, err)
	assert.Equal(t, want, got)

	slices.Reverse(design.Components)
	after, err := json.Marshal(design)
	require.NoError(t, err)
	assert.JSONEq(t, string(before), string(after), "explaining must not change the design")
}

func TestExplainUnmatchedStopsWhenContextEnded(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	design := makePatternFile([]*component.ComponentDefinition{explainComp("Deployment", "web", nil)}, nil)
	_, err := NewGoEngine(bindingPolicyTestLogger{}).ExplainUnmatched(ctx, design, []*relationship.RelationshipDefinition{claimDefinition()})
	assert.True(t, errors.Is(err, context.Canceled), "got %v", err)
}

func TestRemovalReasons(t *testing.T) {
	linkedClaim := func(t *testing.T) (pattern.PatternFile, []*relationship.RelationshipDefinition) {
		relDefs := []*relationship.RelationshipDefinition{claimDefinition()}
		design := evaluateForReasons(t, *makePatternFile([]*component.ComponentDefinition{
			explainComp("Deployment", "web", claims("data")),
			explainComp("PersistentVolumeClaim", "data", nil),
		}, nil), relDefs).Design
		require.Len(t, design.Relationships, 1)
		return design, relDefs
	}
	claimID := staticUUID("PersistentVolumeClaim/data").String()

	tests := []struct {
		name  string
		setup func(t *testing.T) (pattern.PatternFile, []*relationship.RelationshipDefinition)
		want  string
	}{
		{
			name: "component no longer in the design",
			setup: func(t *testing.T) (pattern.PatternFile, []*relationship.RelationshipDefinition) {
				design, relDefs := linkedClaim(t)
				design.Components = design.Components[:1]
				return design, relDefs
			},
			want: "removed edge/non-binding/reference from Deployment/web to PersistentVolumeClaim " + claimID +
				": PersistentVolumeClaim " + claimID + " is not in the design",
		},
		{
			name: "both components no longer in the design",
			setup: func(t *testing.T) (pattern.PatternFile, []*relationship.RelationshipDefinition) {
				design, relDefs := linkedClaim(t)
				design.Components = []*component.ComponentDefinition{explainComp("ConfigMap", "other", nil)}
				return design, relDefs
			},
			want: "removed edge/non-binding/reference from Deployment " + staticUUID("Deployment/web").String() +
				" to PersistentVolumeClaim " + claimID + ": Deployment " + staticUUID("Deployment/web").String() +
				" and PersistentVolumeClaim " + claimID + " are not in the design",
		},
		{
			name: "marked deleted by the user",
			setup: func(t *testing.T) (pattern.PatternFile, []*relationship.RelationshipDefinition) {
				design, relDefs := linkedClaim(t)
				setRelStatus(design.Relationships[0], StatusDeleted)
				return design, relDefs
			},
			want: "removed edge/non-binding/reference from Deployment/web to PersistentVolumeClaim/data: " +
				"it was marked deleted in the design",
		},
		{
			name: "binding moved to another namespace",
			setup: func(t *testing.T) (pattern.PatternFile, []*relationship.RelationshipDefinition) {
				role, binding, account, relDef := explainBindingFixture()
				relDefs := []*relationship.RelationshipDefinition{relDef}
				design := evaluateForReasons(t, *makePatternFile([]*component.ComponentDefinition{role, binding, account}, nil), relDefs).Design
				require.Len(t, design.Relationships, 1)
				for _, comp := range design.Components {
					namespace := "prod"
					if comp.Component.Kind == "Role" {
						namespace = "dev"
					}
					inNamespace(comp, namespace)
				}
				return design, relDefs
			},
			want: "removed edge/binding/permission from Role/reader to ServiceAccount/bot: " +
				"it links components in different namespaces",
		},
		{
			name: "alias of a field that is no longer set",
			setup: func(t *testing.T) (pattern.PatternFile, []*relationship.RelationshipDefinition) {
				parent := explainComp("Deployment", "web", nil)
				alias := explainComp("Volume", "web-claim", nil)
				rel := aliasOf(alias, parent, "configuration", "spec", "volumes", "0")
				return *makePatternFile([]*component.ComponentDefinition{parent, alias}, []*relationship.RelationshipDefinition{rel}), nil
			},
			want: "removed hierarchical/parent/alias from Volume/web-claim to Deployment/web: " +
				"configuration.spec.volumes[0] is not set on Deployment/web",
		},
		{
			name: "alias that names no target",
			setup: func(t *testing.T) (pattern.PatternFile, []*relationship.RelationshipDefinition) {
				parent := explainComp("Deployment", "web", claims("data"))
				alias := explainComp("Volume", "web-claim", nil)
				rel := aliasOf(alias, parent, "configuration", "spec", "claimName")
				(*rel.Selectors)[0].Allow.To = nil
				return *makePatternFile([]*component.ComponentDefinition{parent, alias}, []*relationship.RelationshipDefinition{rel}), nil
			},
			want: "removed hierarchical/parent/alias with missing endpoints: it does not name both of the components it links",
		},
		{
			name: "alias whose target is not in the design",
			setup: func(t *testing.T) (pattern.PatternFile, []*relationship.RelationshipDefinition) {
				parent := explainComp("Deployment", "web", claims("data"))
				alias := explainComp("Volume", "web-claim", nil)
				rel := aliasOf(alias, parent, "configuration", "spec", "claimName")
				return *makePatternFile([]*component.ComponentDefinition{alias}, []*relationship.RelationshipDefinition{rel}), nil
			},
			want: "removed hierarchical/parent/alias from Volume/web-claim to component " + staticUUID("Deployment/web").String() +
				": component " + staticUUID("Deployment/web").String() + " is not in the design",
		},
		{
			name: "alias with an unknown status",
			setup: func(t *testing.T) (pattern.PatternFile, []*relationship.RelationshipDefinition) {
				parent := explainComp("Deployment", "web", claims("data"))
				alias := explainComp("Volume", "web-claim", nil)
				rel := aliasOf(alias, parent, "configuration", "spec", "claimName")
				setRelStatus(rel, "ignored")
				return *makePatternFile([]*component.ComponentDefinition{parent, alias}, []*relationship.RelationshipDefinition{rel}), nil
			},
			want: "removed hierarchical/parent/alias from Volume/web-claim to Deployment/web: " +
				`its status is "ignored", not "approved"`,
		},
		{
			name: "label removed from a tag set member",
			setup: func(t *testing.T) (pattern.PatternFile, []*relationship.RelationshipDefinition) {
				relDef := loadTagSetsDefinition(t)
				design := evaluateTagSets(t, tagSetDesign(map[string]map[string]interface{}{
					"api": appLabel("shop"), "web": appLabel("shop"), "db": appLabel("shop"),
				}), relDef).Design
				require.Len(t, design.Relationships, 1)
				componentDeclarationByID(&design, staticUUID("db").String()).Configuration = map[string]interface{}{}
				return design, []*relationship.RelationshipDefinition{relDef}
			},
			want: `removed hierarchical/sibling/matchlabels for the label "app" on 3 components: ` +
				`the components sharing the label "app" have changed`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			design, relDefs := tt.setup(t)
			resp := evaluateForReasons(t, design, relDefs, WithRemovalReasons())
			assert.Equal(t, []string{tt.want}, resp.Trace.PolicyActions)
		})
	}
}

// identifierSpy rejects every relationship and counts how often it is asked for
// its name, which only happens when a reason is written.
type identifierSpy struct {
	RelationshipPolicy
	calls int
}

func (p *identifierSpy) Identifier() string {
	p.calls++
	return "spy"
}

func (p *identifierSpy) IsInvalid(*relationship.RelationshipDefinition, *pattern.PatternFile) bool {
	return true
}

func TestEvaluationWithoutReasonsDoesNotGenerateThem(t *testing.T) {
	relDefs := []*relationship.RelationshipDefinition{claimDefinition()}
	design := evaluateForReasons(t, *makePatternFile([]*component.ComponentDefinition{
		explainComp("Deployment", "web", claims("data")),
		explainComp("PersistentVolumeClaim", "data", nil),
	}, nil), relDefs).Design
	require.Len(t, design.Relationships, 1)

	spy := &identifierSpy{RelationshipPolicy: &EdgeNonBindingPolicy{}}
	engine := NewGoEngine(bindingPolicyTestLogger{})
	engine.policies = []RelationshipPolicy{spy}

	_, err := engine.EvaluateDesign(context.Background(), design, nil, WithRemovalReasons())
	require.NoError(t, err)
	require.Equal(t, 1, spy.calls, "the spy must see a reason being written")

	spy.calls = 0
	_, err = engine.EvaluateDesign(context.Background(), design, nil)
	require.NoError(t, err)
	assert.Zero(t, spy.calls)
}

// A stored relationship can be malformed. Evaluating it must not panic, with or
// without the reasons.
func TestEvaluateRelationshipWithoutSelectors(t *testing.T) {
	for _, relType := range [][3]string{
		{"hierarchical", "parent", "alias"},
		{"hierarchical", "parent", "inventory"},
		{"hierarchical", "parent", "wallet"},
		{"hierarchical", "sibling", "matchlabels"},
		{"edge", "binding", "permission"},
		{"edge", "non-binding", "reference"},
	} {
		for name, selectors := range map[string]*relationship.SelectorSet{
			"nil":          nil,
			"empty":        {},
			"no endpoints": {{}},
		} {
			t.Run(strings.Join(relType[:], "/")+" "+name, func(t *testing.T) {
				newDesign := func() pattern.PatternFile {
					rel := &relationship.RelationshipDefinition{
						Kind:             relationship.RelationshipDefinitionKind(relType[0]),
						RelationshipType: relType[1],
						SubType:          relType[2],
						Selectors:        selectors,
					}
					rel.ID = staticUUID("malformed")
					setRelStatus(rel, StatusApproved)
					return *makePatternFile([]*component.ComponentDefinition{explainComp("Deployment", "web", nil)},
						[]*relationship.RelationshipDefinition{rel})
				}
				plain := evaluateForReasons(t, newDesign(), nil)
				assert.Empty(t, plain.Trace.PolicyActions)

				explained := evaluateForReasons(t, newDesign(), nil, WithRemovalReasons())
				assert.Len(t, explained.Trace.PolicyActions, 1-len(explained.Design.Relationships),
					"one reason if the relationship was removed")
				_, err := NewGoEngine(bindingPolicyTestLogger{}).ExplainUnmatched(context.Background(), &explained.Design, nil)
				require.NoError(t, err)
			})
		}
	}
}

// removedClaimDesign returns a design whose relationship points to a claim that
// is no longer in it.
func removedClaimDesign(t *testing.T) (pattern.PatternFile, []*relationship.RelationshipDefinition) {
	t.Helper()
	relDefs := []*relationship.RelationshipDefinition{claimDefinition()}
	design := evaluateForReasons(t, *makePatternFile([]*component.ComponentDefinition{
		explainComp("Deployment", "web", claims("data")),
		explainComp("PersistentVolumeClaim", "data", nil),
	}, nil), relDefs).Design
	design.Components = design.Components[:1]
	return design, relDefs
}

// The response in testdata was recorded before the engine reported reasons. A
// default evaluation must still return it, and the option must only add the
// reasons.
func TestRemovalReasonsAreOptIn(t *testing.T) {
	want, err := os.ReadFile("testdata/evaluation_without_reasons.json")
	require.NoError(t, err)

	for _, opts := range [][]EvaluateOption{nil, {WithRemovalReasons()}} {
		design, relDefs := removedClaimDesign(t)
		resp := evaluateForReasons(t, design, relDefs, opts...)
		assert.Len(t, resp.Trace.PolicyActions, len(opts))
		resp.Trace.PolicyActions = nil
		got, err := json.Marshal(resp)
		require.NoError(t, err)
		assert.JSONEq(t, string(want), string(got))
	}
}

// Designs can hold credentials, so a reason must not repeat a configuration
// value.
func TestReasonsLeaveOutConfigurationValues(t *testing.T) {
	const secret = "hunter2"
	role, binding, account, bindingDef := explainBindingFixture()
	binding.Configuration["roleRef"] = map[string]interface{}{"name": secret}
	binding.Configuration["subjects"] = []interface{}{map[string]interface{}{"name": secret}}
	comps := []*component.ComponentDefinition{
		role, binding, account,
		explainComp("Deployment", "web", claims(secret)),
		explainComp("PersistentVolumeClaim", "data", nil),
	}
	lines := explainEvaluated(t, comps, bindingDef, claimDefinition())
	require.Len(t, lines, 3)

	tagSets := loadTagSetsDefinition(t)
	design := evaluateTagSets(t, tagSetDesign(map[string]map[string]interface{}{
		"api": appLabel(secret), "web": appLabel(secret), "db": appLabel(secret),
	}), tagSets).Design
	componentDeclarationByID(&design, staticUUID("db").String()).Configuration = map[string]interface{}{}
	resp := evaluateForReasons(t, design, []*relationship.RelationshipDefinition{tagSets}, WithRemovalReasons())
	require.NotEmpty(t, resp.Trace.PolicyActions)

	for _, line := range append(lines, resp.Trace.PolicyActions...) {
		assert.False(t, strings.Contains(line, secret), "leaks a configuration value: %s", line)
	}
}

func TestExplainUnmatchedCertManagerReasons(t *testing.T) {
	cmModel := modelv1beta1.ModelReference{Name: "cert-manager"}
	k8sModel := modelv1beta1.ModelReference{Name: "kubernetes"}

	issuerIngressDef := func() *relationship.RelationshipDefinition {
		fromKind, toKind := "Issuer", "Ingress"
		mutatorRef := relationship.MutatorRef{{"displayName"}}
		mutatedRef := relationship.MutatedRef{{"configuration", "metadata", "annotations", "cert-manager.io/issuer"}}
		return &relationship.RelationshipDefinition{
			Kind:             relationship.Edge,
			RelationshipType: "non-binding",
			SubType:          "reference",
			Model:            cmModel,
			Selectors: &relationship.SelectorSet{{
				Allow: relationship.Selector{
					From: []relationship.SelectorItem{{
						Kind:  &fromKind,
						Model: &cmModel,
						RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
							MutatorRef: &mutatorRef,
						},
					}},
					To: []relationship.SelectorItem{{
						Kind:  &toKind,
						Model: &k8sModel,
						RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
							MutatedRef: &mutatedRef,
						},
					}},
				},
			}},
		}
	}

	certIngressDef := func() *relationship.RelationshipDefinition {
		fromKind, toKind := "Certificate", "Ingress"
		mutatorRef := relationship.MutatorRef{{"configuration", "spec", "secretName"}}
		mutatedRef := relationship.MutatedRef{{"configuration", "spec", "tls", "0", "secretName"}}
		return &relationship.RelationshipDefinition{
			Kind:             relationship.Edge,
			RelationshipType: "non-binding",
			SubType:          "reference",
			Model:            cmModel,
			Selectors: &relationship.SelectorSet{{
				Allow: relationship.Selector{
					From: []relationship.SelectorItem{{
						Kind:  &fromKind,
						Model: &cmModel,
						RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
							MutatorRef: &mutatorRef,
						},
					}},
					To: []relationship.SelectorItem{{
						Kind:  &toKind,
						Model: &k8sModel,
						RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
							MutatedRef: &mutatedRef,
						},
					}},
				},
			}},
		}
	}

	issuerCertDef := func(fromKind, toKind string, kindFirst bool) *relationship.RelationshipDefinition {
		mutatorRef := relationship.MutatorRef{{"displayName"}, {"component", "kind"}}
		mutatedRef := relationship.MutatedRef{
			{"configuration", "spec", "issuerRef", "name"},
			{"configuration", "spec", "issuerRef", "kind"},
		}
		if kindFirst {
			mutatorRef = relationship.MutatorRef{{"component", "kind"}, {"displayName"}}
			mutatedRef = relationship.MutatedRef{
				{"configuration", "spec", "issuerRef", "kind"},
				{"configuration", "spec", "issuerRef", "name"},
			}
		}
		fromPatch := &relationship.RelationshipDefinitionSelectorsPatch{MutatorRef: &mutatorRef}
		toPatch := &relationship.RelationshipDefinitionSelectorsPatch{MutatedRef: &mutatedRef}
		if fromKind == "Certificate" {
			fromPatch, toPatch = toPatch, fromPatch
		}
		return &relationship.RelationshipDefinition{
			Kind:             relationship.Edge,
			RelationshipType: "non-binding",
			SubType:          "reference",
			Model:            cmModel,
			Selectors: &relationship.SelectorSet{{
				Allow: relationship.Selector{
					From: []relationship.SelectorItem{{
						Kind:                                 &fromKind,
						Model:                                &cmModel,
						RelationshipDefinitionSelectorsPatch: fromPatch,
					}},
					To: []relationship.SelectorItem{{
						Kind:                                 &toKind,
						Model:                                &cmModel,
						RelationshipDefinitionSelectorsPatch: toPatch,
					}},
				},
			}},
		}
	}

	tests := []struct {
		name   string
		comps  []*component.ComponentDefinition
		relDef *relationship.RelationshipDefinition
		want   []string
	}{
		{
			name: "issuer to ingress in different namespaces",
			comps: []*component.ComponentDefinition{
				inModel(inNamespace(explainComp("Issuer", "ca", nil), "team-a"), "cert-manager"),
				inNamespace(explainComp("Ingress", "web", nil), "team-b"),
			},
			relDef: issuerIngressDef(),
			want: []string{
				"not matched edge/non-binding/reference from Issuer/ca to Ingress/web: they are not in the same namespace",
			},
		},
		{
			name: "certificate to ingress in different namespaces",
			comps: []*component.ComponentDefinition{
				inModel(inNamespace(explainComp("Certificate", "tls", map[string]interface{}{"secretName": "tls-secret"}), "team-a"), "cert-manager"),
				inNamespace(explainComp("Ingress", "web", map[string]interface{}{"tls": []interface{}{map[string]interface{}{"secretName": "tls-secret"}}}), "team-b"),
			},
			relDef: certIngressDef(),
			want: []string{
				"not matched edge/non-binding/reference from Certificate/tls to Ingress/web: they are not in the same namespace",
			},
		},
		{
			name: "issuer to certificate in different namespaces",
			comps: []*component.ComponentDefinition{
				inModel(inNamespace(explainComp("Issuer", "ca", nil), "team-a"), "cert-manager"),
				inModel(inNamespace(explainComp("Certificate", "tls", map[string]interface{}{
					"issuerRef": map[string]interface{}{"name": "ca", "kind": "Issuer"},
				}), "team-b"), "cert-manager"),
			},
			relDef: issuerCertDef("Issuer", "Certificate", false),
			want: []string{
				"not matched edge/non-binding/reference from Issuer/ca to Certificate/tls: they are not in the same namespace",
			},
		},
		{
			name: "malformed namespace",
			comps: func() []*component.ComponentDefinition {
				issuer := inModel(explainComp("Issuer", "ca", nil), "cert-manager")
				issuer.Configuration["metadata"] = map[string]interface{}{"namespace": 123}
				ingress := explainComp("Ingress", "web", nil)
				return []*component.ComponentDefinition{issuer, ingress}
			}(),
			relDef: issuerIngressDef(),
			want: []string{
				"not matched edge/non-binding/reference from Issuer/ca to Ingress/web: configuration.metadata.namespace on Issuer/ca must be a string",
			},
		},
		{
			name: "clusterissuer to certificate wrong issuerRef group",
			comps: []*component.ComponentDefinition{
				inModel(explainComp("ClusterIssuer", "ca", nil), "cert-manager"),
				inModel(explainComp("Certificate", "tls", map[string]interface{}{
					"issuerRef": map[string]interface{}{"name": "ca", "kind": "ClusterIssuer", "group": "custom.example.com"},
				}), "cert-manager"),
			},
			relDef: issuerCertDef("ClusterIssuer", "Certificate", false),
			want: []string{
				`not matched edge/non-binding/reference from ClusterIssuer/ca to Certificate/tls: configuration.spec.issuerRef.group on Certificate/tls must be "cert-manager.io"`,
			},
		},
		{
			name: "certificate to clusterissuer non-string issuerRef group",
			comps: []*component.ComponentDefinition{
				inModel(explainComp("Certificate", "tls", map[string]interface{}{
					"issuerRef": map[string]interface{}{"name": "ca", "kind": "ClusterIssuer", "group": 42},
				}), "cert-manager"),
				inModel(explainComp("ClusterIssuer", "ca", nil), "cert-manager"),
			},
			relDef: issuerCertDef("Certificate", "ClusterIssuer", false),
			want: []string{
				"not matched edge/non-binding/reference from Certificate/tls to ClusterIssuer/ca: configuration.spec.issuerRef.group on Certificate/tls must be a string",
			},
		},
		{
			name: "clusterissuer to certificate omitted issuerRef kind",
			comps: []*component.ComponentDefinition{
				inModel(explainComp("ClusterIssuer", "ca", nil), "cert-manager"),
				inModel(explainComp("Certificate", "tls", map[string]interface{}{
					"issuerRef": map[string]interface{}{"name": "ca"},
				}), "cert-manager"),
			},
			relDef: issuerCertDef("ClusterIssuer", "Certificate", false),
			want: []string{
				`not matched edge/non-binding/reference from ClusterIssuer/ca to Certificate/tls: configuration.spec.issuerRef.kind on Certificate/tls must be "ClusterIssuer"`,
			},
		},
		{
			name: "certificate to issuer non-string issuerRef kind",
			comps: []*component.ComponentDefinition{
				inModel(explainComp("Certificate", "tls", map[string]interface{}{
					"issuerRef": map[string]interface{}{"name": "ca", "kind": 99},
				}), "cert-manager"),
				inModel(explainComp("Issuer", "ca", nil), "cert-manager"),
			},
			relDef: issuerCertDef("Certificate", "Issuer", false),
			want: []string{
				"not matched edge/non-binding/reference from Certificate/tls to Issuer/ca: configuration.spec.issuerRef.kind on Certificate/tls must be a string",
			},
		},
		{
			name: "kind-first selector normalizes omitted issuerRef kind and reports failing name",
			comps: []*component.ComponentDefinition{
				inModel(explainComp("Issuer", "ca", nil), "cert-manager"),
				inModel(explainComp("Certificate", "tls", map[string]interface{}{
					"issuerRef": map[string]interface{}{"name": "other"},
				}), "cert-manager"),
			},
			relDef: issuerCertDef("Issuer", "Certificate", true),
			want: []string{
				"not matched edge/non-binding/reference from Issuer/ca to Certificate/tls: displayName on Issuer/ca does not match configuration.spec.issuerRef.name on Certificate/tls",
			},
		},
		{
			name: "kind-first selector normalizes empty issuerRef kind and reports unset name",
			comps: []*component.ComponentDefinition{
				inModel(explainComp("Issuer", "ca", nil), "cert-manager"),
				inModel(explainComp("Certificate", "tls", map[string]interface{}{
					"issuerRef": map[string]interface{}{"kind": ""},
				}), "cert-manager"),
			},
			relDef: issuerCertDef("Issuer", "Certificate", true),
			want: []string{
				"not matched edge/non-binding/reference from Issuer/ca to Certificate/tls: configuration.spec.issuerRef.name is not set on Certificate/tls",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, explainEvaluated(t, tt.comps, tt.relDef))
		})
	}
}
