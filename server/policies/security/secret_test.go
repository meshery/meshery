package security

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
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

func secretComp(id, ns, name, secretType string) *component.ComponentDefinition {
	cfg := map[string]interface{}{"metadata": map[string]interface{}{"name": name, "namespace": ns}}
	if secretType != "" {
		cfg["type"] = secretType
	}
	return makeComp(id, "Secret", name, cfg, false)
}

func deployWithSecret(id, ns, name string, labels map[string]interface{}, podSpec map[string]interface{}) *component.ComponentDefinition {
	tmplMeta := map[string]interface{}{}
	if labels != nil {
		tmplMeta["labels"] = labels
	}
	return makeComp(id, "Deployment", name, map[string]interface{}{
		"metadata": map[string]interface{}{"name": name, "namespace": ns},
		"spec": map[string]interface{}{
			"template": map[string]interface{}{"metadata": tmplMeta, "spec": podSpec},
		},
	}, false)
}

func envFromSecret(secretName string) map[string]interface{} {
	return map[string]interface{}{
		"containers": []interface{}{map[string]interface{}{
			"name":    "app",
			"envFrom": []interface{}{map[string]interface{}{"secretRef": map[string]interface{}{"name": secretName}}},
		}},
	}
}

func TestAnalyze_SharedSecretRules(t *testing.T) {
	secID := "00000000-0000-4000-8000-000000000201"
	secHighID := "00000000-0000-4000-8000-000000000299"
	aID := "00000000-0000-4000-8000-000000000202"
	bID := "00000000-0000-4000-8000-000000000203"
	cID := "00000000-0000-4000-8000-000000000204"

	cases := []struct {
		name         string
		comps        []*component.ComponentDefinition
		wantBlast    int
		wantPath     []string
		wantIDs      []string
		wantTargetID string
	}{
		{
			name: "two versions of the same app sharing a Secret are not flagged",
			comps: []*component.ComponentDefinition{
				secretComp(secID, "prod", "db-creds", ""),
				deployWithSecret(aID, "prod", "api-v1", map[string]interface{}{"app": "api", "version": "v1"}, envFromSecret("db-creds")),
				deployWithSecret(bID, "prod", "api-v2", map[string]interface{}{"app": "api", "version": "v2"}, envFromSecret("db-creds")),
			},
		},
		{
			name: "app.kubernetes.io/name groups canary deployments",
			comps: []*component.ComponentDefinition{
				secretComp(secID, "prod", "db-creds", ""),
				deployWithSecret(aID, "prod", "api-stable", map[string]interface{}{"app.kubernetes.io/name": "api"}, envFromSecret("db-creds")),
				deployWithSecret(bID, "prod", "api-canary", map[string]interface{}{"app.kubernetes.io/name": "api"}, envFromSecret("db-creds")),
			},
		},
		{
			name: "same app-part-of with different apps is still flagged",
			comps: []*component.ComponentDefinition{
				secretComp(secID, "prod", "db-creds", ""),
				deployWithSecret(aID, "prod", "auth", map[string]interface{}{"app.kubernetes.io/name": "auth", "app.kubernetes.io/part-of": "shop"}, envFromSecret("db-creds")),
				deployWithSecret(bID, "prod", "billing", map[string]interface{}{"app.kubernetes.io/name": "billing", "app.kubernetes.io/part-of": "shop"}, envFromSecret("db-creds")),
			},
			wantBlast: 2,
			wantPath:  []string{"Secret/db-creds", "Deployment/auth", "Deployment/billing"},
			wantIDs:   []string{secID, aID, bID},
		},
		{
			name: "two versions of one app plus a second app counts blast radius as 2",
			comps: []*component.ComponentDefinition{
				secretComp(secID, "prod", "db-creds", ""),
				deployWithSecret(aID, "prod", "api-v1", map[string]interface{}{"app": "api"}, envFromSecret("db-creds")),
				deployWithSecret(bID, "prod", "api-v2", map[string]interface{}{"app": "api"}, envFromSecret("db-creds")),
				deployWithSecret(cID, "prod", "worker", map[string]interface{}{"app": "worker"}, envFromSecret("db-creds")),
			},
			wantBlast: 2,
			wantPath:  []string{"Secret/db-creds", "Deployment/api-v1", "Deployment/worker"},
			wantIDs:   []string{secID, aID, bID, cID},
		},
		{
			name: "shared selector labels do not override distinct metadata app labels",
			comps: []*component.ComponentDefinition{
				secretComp(secHighID, "prod", "db-creds", ""),
				makeComp(aID, "Deployment", "auth", map[string]interface{}{
					"metadata": map[string]interface{}{"name": "auth", "namespace": "prod", "labels": map[string]interface{}{"app": "auth"}},
					"spec": map[string]interface{}{
						"selector": map[string]interface{}{"matchLabels": map[string]interface{}{"app": "backend"}},
						"template": map[string]interface{}{"spec": envFromSecret("db-creds")},
					},
				}, false),
				makeComp(bID, "Deployment", "billing", map[string]interface{}{
					"metadata": map[string]interface{}{"name": "billing", "namespace": "prod", "labels": map[string]interface{}{"app": "billing"}},
					"spec": map[string]interface{}{
						"selector": map[string]interface{}{"matchLabels": map[string]interface{}{"app": "backend"}},
						"template": map[string]interface{}{"spec": envFromSecret("db-creds")},
					},
				}, false),
			},
			wantBlast:    2,
			wantPath:     []string{"Secret/db-creds", "Deployment/auth", "Deployment/billing"},
			wantIDs:      []string{aID, bID, secHighID},
			wantTargetID: secHighID,
		},
		{
			name: "volume and secretKeyRef references are detected",
			comps: []*component.ComponentDefinition{
				secretComp(secID, "prod", "api-key", ""),
				deployWithSecret(aID, "prod", "svc-a", map[string]interface{}{"app": "svc-a"}, map[string]interface{}{
					"volumes": []interface{}{map[string]interface{}{"name": "s", "secret": map[string]interface{}{"secretName": "api-key"}}},
				}),
				deployWithSecret(bID, "prod", "svc-b", map[string]interface{}{"app": "svc-b"}, map[string]interface{}{
					"initContainers": []interface{}{map[string]interface{}{
						"name": "init",
						"env":  []interface{}{map[string]interface{}{"name": "K", "valueFrom": map[string]interface{}{"secretKeyRef": map[string]interface{}{"name": "api-key"}}}},
					}},
				}),
			},
			wantBlast: 2,
			wantPath:  []string{"Secret/api-key", "Deployment/svc-a", "Deployment/svc-b"},
			wantIDs:   []string{secID, aID, bID},
		},
		{
			name: "projected volume secret reference is detected",
			comps: []*component.ComponentDefinition{
				secretComp(secID, "prod", "tls", ""),
				deployWithSecret(aID, "prod", "svc-a", nil, map[string]interface{}{
					"volumes": []interface{}{map[string]interface{}{
						"projected": map[string]interface{}{"sources": []interface{}{map[string]interface{}{"secret": map[string]interface{}{"name": "tls"}}}},
					}},
				}),
				deployWithSecret(bID, "prod", "svc-b", nil, envFromSecret("tls")),
			},
			wantBlast: 2,
			wantPath:  []string{"Secret/tls", "Deployment/svc-a", "Deployment/svc-b"},
			wantIDs:   []string{secID, aID, bID},
		},
		{
			name: "dockerconfigjson pull secrets are ignored",
			comps: []*component.ComponentDefinition{
				secretComp(secID, "prod", "regcred", "kubernetes.io/dockerconfigjson"),
				deployWithSecret(aID, "prod", "svc-a", map[string]interface{}{"app": "svc-a"}, envFromSecret("regcred")),
				deployWithSecret(bID, "prod", "svc-b", map[string]interface{}{"app": "svc-b"}, envFromSecret("regcred")),
			},
		},
		{
			name: "same-named Secret reference in another namespace is not counted",
			comps: []*component.ComponentDefinition{
				secretComp(secID, "prod", "db-creds", ""),
				deployWithSecret(aID, "prod", "svc-a", map[string]interface{}{"app": "svc-a"}, envFromSecret("db-creds")),
				deployWithSecret(bID, "dev", "svc-b", map[string]interface{}{"app": "svc-b"}, envFromSecret("db-creds")),
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Analyze(design.PatternFile{Name: tc.name, Components: tc.comps})
			if tc.wantBlast == 0 {
				if len(got.Findings) != 0 {
					t.Fatalf("got findings %+v, want none", got.Findings)
				}
				return
			}
			wantTargetID := tc.wantTargetID
			if wantTargetID == "" {
				wantTargetID = secID
			}
			if len(got.Findings) != 1 || got.Findings[0].RuleID != RuleSecretShared || got.Findings[0].Severity != SeverityHigh || got.Findings[0].BlastRadius != tc.wantBlast || got.Findings[0].TargetID != wantTargetID || !reflect.DeepEqual(got.Findings[0].Path, tc.wantPath) || !reflect.DeepEqual(got.Findings[0].ComponentIDs, tc.wantIDs) {
				t.Fatalf("got %+v, want rule=%s blast=%d target=%s path=%v ids=%v", got.Findings, RuleSecretShared, tc.wantBlast, wantTargetID, tc.wantPath, tc.wantIDs)
			}
		})
	}
}

func TestAnalyze_GoEngineSecretExposureChain(t *testing.T) {
	matches, err := filepath.Glob("../../../models/kubernetes/*/*/relationships/reference-secret-to-deployment.json")
	if err != nil || len(matches) == 0 {
		t.Fatalf("glob reference-secret-to-deployment.json: %v (matches=%d)", err, len(matches))
	}
	sort.Strings(matches)
	b, err := os.ReadFile(matches[len(matches)-1])
	if err != nil {
		t.Fatalf("read %s: %v", matches[len(matches)-1], err)
	}
	load := func() *relationship.RelationshipDefinition {
		var rel relationship.RelationshipDefinition
		if err := json.Unmarshal(b, &rel); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		return &rel
	}
	regRel := load()
	modelVer := regRel.Model.Model.Version

	comp := func(id, kind, ver, name string, cfg map[string]interface{}) *compv1beta1.ComponentDefinition {
		return &compv1beta1.ComponentDefinition{
			ID: uuid.FromStringOrNil(id), DisplayName: name, Component: compv1beta1.Component{Kind: kind, Version: ver},
			ModelReference: modelv1beta1.ModelReference{Name: "kubernetes", Model: modelv1beta1.Model{Version: modelVer}, Registrant: modelv1beta1.RegistrantReference{Kind: "github"}},
			Configuration:  cfg,
		}
	}
	secID := uuid.FromStringOrNil("00000000-0000-4000-8000-000000000221")
	depAID := uuid.FromStringOrNil("00000000-0000-4000-8000-000000000222")
	depBID := uuid.FromStringOrNil("00000000-0000-4000-8000-000000000223")
	secKind, depKind, approved := "Secret", "Deployment", relationship.Approved

	mkRel := func(relID string, toID uuid.UUID) *relationship.RelationshipDefinition {
		r := load()
		r.ID, r.Status = uuid.FromStringOrNil(relID), &approved
		(*r.Selectors)[0].Allow.From[0].ID, (*r.Selectors)[0].Allow.From[0].Kind = &secID, &secKind
		(*r.Selectors)[0].Allow.To[0].ID, (*r.Selectors)[0].Allow.To[0].Kind = &toID, &depKind
		return r
	}

	in := patternv1beta1.PatternFile{
		Name: "secret-rel-only",
		Components: []*compv1beta1.ComponentDefinition{
			comp(secID.String(), "Secret", "v1", "shared-db", map[string]interface{}{"metadata": map[string]interface{}{"name": "shared-db", "namespace": "prod"}}),
			comp(depAID.String(), "Deployment", "apps/v1", "auth", map[string]interface{}{"metadata": map[string]interface{}{"name": "auth", "namespace": "prod"}, "spec": map[string]interface{}{}}),
			comp(depBID.String(), "Deployment", "apps/v1", "billing", map[string]interface{}{"metadata": map[string]interface{}{"name": "billing", "namespace": "prod"}, "spec": map[string]interface{}{}}),
		},
		Relationships: []*relationship.RelationshipDefinition{
			mkRel("55555555-5555-4555-8555-555555555551", depAID),
			mkRel("55555555-5555-4555-8555-555555555552", depBID),
		},
	}

	var before design.PatternFile
	for _, c := range in.Components {
		before.Components = append(before.Components, makeComp(c.ID.String(), c.Component.Kind, c.DisplayName, c.Configuration, false))
	}
	if f := Analyze(before).Findings; len(f) != 0 {
		t.Fatalf("expected zero findings before GoEngine evaluation, got %+v", f)
	}

	resp, err := policies.NewGoEngine(noopLogger{}).EvaluateDesign(context.Background(), in, []*relationship.RelationshipDefinition{regRel})
	if err != nil {
		t.Fatalf("EvaluateDesign: %v", err)
	}
	var out design.PatternFile
	for _, c := range resp.Design.Components {
		out.Components = append(out.Components, makeComp(c.ID.String(), c.Component.Kind, c.DisplayName, c.Configuration, false))
	}
	got := Analyze(out)
	wantPath := []string{"Secret/shared-db", "Deployment/auth", "Deployment/billing"}
	wantIDs := []string{secID.String(), depAID.String(), depBID.String()}
	if len(got.Findings) != 1 || got.Findings[0].RuleID != RuleSecretShared || got.Findings[0].BlastRadius != 2 || !reflect.DeepEqual(got.Findings[0].Path, wantPath) || !reflect.DeepEqual(got.Findings[0].ComponentIDs, wantIDs) {
		t.Fatalf("got findings %+v, want rule=%s blast=2 path=%v ids=%v", got.Findings, RuleSecretShared, wantPath, wantIDs)
	}
}
