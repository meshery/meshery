package security

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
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

func webWorkload(id, ns string) *component.ComponentDefinition {
	return makeComp(id, "Deployment", "web", map[string]interface{}{
		"metadata": map[string]interface{}{"name": "web", "namespace": ns},
		"spec": map[string]interface{}{
			"template": map[string]interface{}{
				"metadata": map[string]interface{}{"labels": map[string]interface{}{"app": "web", "tier": "frontend"}},
			},
		},
	}, false)
}

func webService(id, ns, svcType string) *component.ComponentDefinition {
	spec := map[string]interface{}{"selector": map[string]interface{}{"app": "web"}}
	if svcType != "" {
		spec["type"] = svcType
	}
	return makeComp(id, "Service", "web-svc", map[string]interface{}{
		"metadata": map[string]interface{}{"name": "web-svc", "namespace": ns},
		"spec":     spec,
	}, false)
}

func webIngress(id, ns, svcName string) *component.ComponentDefinition {
	return makeComp(id, "Ingress", "web-ing", map[string]interface{}{
		"metadata": map[string]interface{}{"name": "web-ing", "namespace": ns},
		"spec": map[string]interface{}{
			"rules": []interface{}{map[string]interface{}{
				"http": map[string]interface{}{
					"paths": []interface{}{map[string]interface{}{
						"backend": map[string]interface{}{"service": map[string]interface{}{"name": svcName}},
					}},
				},
			}},
		},
	}, false)
}

func TestAnalyze_NetworkExposureAndPolicyTypes(t *testing.T) {
	wID := "00000000-0000-4000-8000-000000000101"
	sID := "00000000-0000-4000-8000-000000000102"
	iID := "00000000-0000-4000-8000-000000000103"
	npID := "00000000-0000-4000-8000-000000000104"
	np2ID := "00000000-0000-4000-8000-000000000105"

	cases := []struct {
		name         string
		comps        []*component.ComponentDefinition
		wantPath     []string
		wantTargetID string
	}{
		{
			name:  "internal ClusterIP without Ingress is not exposed",
			comps: []*component.ComponentDefinition{webWorkload(wID, "prod"), webService(sID, "prod", "ClusterIP")},
		},
		{
			name:  "omitted Service type defaults to ClusterIP and is not exposed",
			comps: []*component.ComponentDefinition{webWorkload(wID, "prod"), webService(sID, "prod", "")},
		},
		{
			name:  "ExternalName Service with selector is ignored",
			comps: []*component.ComponentDefinition{webWorkload(wID, "prod"), webService(sID, "prod", "ExternalName"), webIngress(iID, "prod", "web-svc")},
		},
		{
			name:     "LoadBalancer without NetworkPolicy is flagged",
			comps:    []*component.ComponentDefinition{webWorkload(wID, "prod"), webService(sID, "prod", "LoadBalancer")},
			wantPath: []string{"Service/web-svc", "Deployment/web"},
		},
		{
			name:     "NodePort without NetworkPolicy is flagged",
			comps:    []*component.ComponentDefinition{webWorkload(wID, "prod"), webService(sID, "prod", "NodePort")},
			wantPath: []string{"Service/web-svc", "Deployment/web"},
		},
		{
			name:     "Ingress targeting ClusterIP without NetworkPolicy is flagged",
			comps:    []*component.ComponentDefinition{webWorkload(wID, "prod"), webService(sID, "prod", "ClusterIP"), webIngress(iID, "prod", "web-svc")},
			wantPath: []string{"Ingress/web-ing", "Service/web-svc", "Deployment/web"},
		},
		{
			name: "egress-only NetworkPolicy does not protect ingress",
			comps: []*component.ComponentDefinition{
				webWorkload(wID, "prod"), webService(sID, "prod", "LoadBalancer"),
				makeComp(npID, "NetworkPolicy", "egress-only", map[string]interface{}{
					"metadata": map[string]interface{}{"name": "egress-only", "namespace": "prod"},
					"spec": map[string]interface{}{
						"podSelector": map[string]interface{}{"matchLabels": map[string]interface{}{"app": "web"}},
						"policyTypes": []interface{}{"Egress"},
					},
				}, false),
			},
			wantPath: []string{"Service/web-svc", "Deployment/web"},
		},
		{
			name: "NetworkPolicy in another namespace does not protect workload",
			comps: []*component.ComponentDefinition{
				webWorkload(wID, "prod"), webService(sID, "prod", "LoadBalancer"),
				makeComp(npID, "NetworkPolicy", "deny-dev", map[string]interface{}{
					"metadata": map[string]interface{}{"name": "deny-dev", "namespace": "dev"},
					"spec":     map[string]interface{}{"podSelector": map[string]interface{}{}, "policyTypes": []interface{}{"Ingress"}},
				}, false),
			},
			wantPath: []string{"Service/web-svc", "Deployment/web"},
		},
		{
			name: "Ingress deny-all NetworkPolicy protects workload",
			comps: []*component.ComponentDefinition{
				webWorkload(wID, "prod"), webService(sID, "prod", "LoadBalancer"),
				makeComp(npID, "NetworkPolicy", "deny-all", map[string]interface{}{
					"metadata": map[string]interface{}{"name": "deny-all", "namespace": "prod"},
					"spec":     map[string]interface{}{"podSelector": map[string]interface{}{}, "policyTypes": []interface{}{"Ingress"}, "ingress": []interface{}{}},
				}, false),
			},
		},
		{
			name: "omitted policyTypes defaults to Ingress and protects workload",
			comps: []*component.ComponentDefinition{
				webWorkload(wID, "prod"), webService(sID, "prod", "LoadBalancer"),
				makeComp(npID, "NetworkPolicy", "default-ingress", map[string]interface{}{
					"metadata": map[string]interface{}{"name": "default-ingress", "namespace": "prod"},
					"spec": map[string]interface{}{
						"podSelector": map[string]interface{}{"matchLabels": map[string]interface{}{"app": "web"}},
						"egress":      []interface{}{map[string]interface{}{}},
					},
				}, false),
			},
		},
		{
			name: "allow-all ingress rule overrides deny-all policy on same workload",
			comps: []*component.ComponentDefinition{
				webWorkload(wID, "prod"), webService(sID, "prod", "LoadBalancer"),
				makeComp(npID, "NetworkPolicy", "deny-all", map[string]interface{}{
					"metadata": map[string]interface{}{"name": "deny-all", "namespace": "prod"},
					"spec":     map[string]interface{}{"podSelector": map[string]interface{}{}, "policyTypes": []interface{}{"Ingress"}},
				}, false),
				makeComp(np2ID, "NetworkPolicy", "allow-all", map[string]interface{}{
					"metadata": map[string]interface{}{"name": "allow-all", "namespace": "prod"},
					"spec": map[string]interface{}{
						"podSelector": map[string]interface{}{"matchLabels": map[string]interface{}{"app": "web"}},
						"policyTypes": []interface{}{"Ingress"},
						"ingress":     []interface{}{map[string]interface{}{}},
					},
				}, false),
			},
			wantPath: []string{"Service/web-svc", "Deployment/web"},
		},
		{
			name: "ports-only ingress rule does not restrict sources",
			comps: []*component.ComponentDefinition{
				webWorkload(wID, "prod"), webService(sID, "prod", "LoadBalancer"),
				makeComp(npID, "NetworkPolicy", "ports-only", map[string]interface{}{
					"metadata": map[string]interface{}{"name": "ports-only", "namespace": "prod"},
					"spec": map[string]interface{}{
						"podSelector": map[string]interface{}{"matchLabels": map[string]interface{}{"app": "web"}},
						"policyTypes": []interface{}{"Ingress"},
						"ingress":     []interface{}{map[string]interface{}{"ports": []interface{}{map[string]interface{}{"port": 8080}}}},
					},
				}, false),
			},
			wantPath: []string{"Service/web-svc", "Deployment/web"},
		},
		{
			name: "ports-only protocol wildcard overrides deny-all policy",
			comps: []*component.ComponentDefinition{
				webWorkload(wID, "prod"), webService(sID, "prod", "LoadBalancer"),
				makeComp(npID, "NetworkPolicy", "deny-all", map[string]interface{}{
					"metadata": map[string]interface{}{"name": "deny-all", "namespace": "prod"},
					"spec":     map[string]interface{}{"podSelector": map[string]interface{}{}, "policyTypes": []interface{}{"Ingress"}},
				}, false),
				makeComp(np2ID, "NetworkPolicy", "proto-wildcard", map[string]interface{}{
					"metadata": map[string]interface{}{"name": "proto-wildcard", "namespace": "prod"},
					"spec": map[string]interface{}{
						"podSelector": map[string]interface{}{"matchLabels": map[string]interface{}{"app": "web"}},
						"policyTypes": []interface{}{"Ingress"},
						"ingress": []interface{}{map[string]interface{}{
							"ports": []interface{}{
								map[string]interface{}{"protocol": "TCP"},
								map[string]interface{}{"protocol": "UDP"},
								map[string]interface{}{"protocol": "SCTP"},
							},
						}},
					},
				}, false),
			},
			wantPath: []string{"Service/web-svc", "Deployment/web"},
		},
		{
			name: "IPv4 allow-all ipBlock does not restrict ingress",
			comps: []*component.ComponentDefinition{
				webWorkload(wID, "prod"), webService(sID, "prod", "LoadBalancer"),
				makeComp(npID, "NetworkPolicy", "open-ipv4", map[string]interface{}{
					"metadata": map[string]interface{}{"name": "open-ipv4", "namespace": "prod"},
					"spec": map[string]interface{}{
						"podSelector": map[string]interface{}{"matchLabels": map[string]interface{}{"app": "web"}},
						"policyTypes": []interface{}{"Ingress"},
						"ingress": []interface{}{map[string]interface{}{
							"from": []interface{}{map[string]interface{}{
								"ipBlock": map[string]interface{}{"cidr": "0.0.0.0/0"},
							}},
						}},
					},
				}, false),
			},
			wantPath: []string{"Service/web-svc", "Deployment/web"},
		},
		{
			name: "IPv6 allow-all ipBlock does not restrict ingress",
			comps: []*component.ComponentDefinition{
				webWorkload(wID, "prod"), webService(sID, "prod", "LoadBalancer"),
				makeComp(npID, "NetworkPolicy", "open-ipv6", map[string]interface{}{
					"metadata": map[string]interface{}{"name": "open-ipv6", "namespace": "prod"},
					"spec": map[string]interface{}{
						"podSelector": map[string]interface{}{"matchLabels": map[string]interface{}{"app": "web"}},
						"policyTypes": []interface{}{"Ingress"},
						"ingress": []interface{}{map[string]interface{}{
							"from": []interface{}{map[string]interface{}{
								"ipBlock": map[string]interface{}{"cidr": "::/0"},
							}},
						}},
					},
				}, false),
			},
			wantPath: []string{"Service/web-svc", "Deployment/web"},
		},
		{
			name: "ipBlock allow-all peer alongside limited peer does not restrict ingress",
			comps: []*component.ComponentDefinition{
				webWorkload(wID, "prod"), webService(sID, "prod", "LoadBalancer"),
				makeComp(npID, "NetworkPolicy", "open-mixed", map[string]interface{}{
					"metadata": map[string]interface{}{"name": "open-mixed", "namespace": "prod"},
					"spec": map[string]interface{}{
						"podSelector": map[string]interface{}{"matchLabels": map[string]interface{}{"app": "web"}},
						"policyTypes": []interface{}{"Ingress"},
						"ingress": []interface{}{map[string]interface{}{
							"from": []interface{}{
								map[string]interface{}{"ipBlock": map[string]interface{}{"cidr": "203.0.113.0/24"}},
								map[string]interface{}{"ipBlock": map[string]interface{}{"cidr": "0.0.0.0/0"}},
							},
						}},
					},
				}, false),
			},
			wantPath: []string{"Service/web-svc", "Deployment/web"},
		},
		{
			name: "limited ipBlock range restricts ingress",
			comps: []*component.ComponentDefinition{
				webWorkload(wID, "prod"), webService(sID, "prod", "LoadBalancer"),
				makeComp(npID, "NetworkPolicy", "limited-range", map[string]interface{}{
					"metadata": map[string]interface{}{"name": "limited-range", "namespace": "prod"},
					"spec": map[string]interface{}{
						"podSelector": map[string]interface{}{"matchLabels": map[string]interface{}{"app": "web"}},
						"policyTypes": []interface{}{"Ingress"},
						"ingress": []interface{}{map[string]interface{}{
							"from": []interface{}{map[string]interface{}{
								"ipBlock": map[string]interface{}{"cidr": "203.0.113.0/24"},
							}},
						}},
					},
				}, false),
			},
		},
		{
			name: "ipBlock allow-all with except range restricts ingress",
			comps: []*component.ComponentDefinition{
				webWorkload(wID, "prod"), webService(sID, "prod", "LoadBalancer"),
				makeComp(npID, "NetworkPolicy", "except-range", map[string]interface{}{
					"metadata": map[string]interface{}{"name": "except-range", "namespace": "prod"},
					"spec": map[string]interface{}{
						"podSelector": map[string]interface{}{"matchLabels": map[string]interface{}{"app": "web"}},
						"policyTypes": []interface{}{"Ingress"},
						"ingress": []interface{}{map[string]interface{}{
							"from": []interface{}{map[string]interface{}{
								"ipBlock": map[string]interface{}{
									"cidr":   "0.0.0.0/0",
									"except": []interface{}{"203.0.113.0/24"},
								},
							}},
						}},
					},
				}, false),
			},
		},
		{
			name: "matchExpressions protects matching workload and flags non-matching workload",
			comps: []*component.ComponentDefinition{
				webWorkload(wID, "prod"), webService(sID, "prod", "LoadBalancer"),
				makeComp("00000000-0000-4000-8000-000000000106", "Deployment", "backend", map[string]interface{}{
					"metadata": map[string]interface{}{"name": "backend", "namespace": "prod"},
					"spec": map[string]interface{}{
						"template": map[string]interface{}{
							"metadata": map[string]interface{}{"labels": map[string]interface{}{"app": "backend", "tier": "backend"}},
						},
					},
				}, false),
				makeComp("00000000-0000-4000-8000-000000000107", "Service", "backend-svc", map[string]interface{}{
					"metadata": map[string]interface{}{"name": "backend-svc", "namespace": "prod"},
					"spec":     map[string]interface{}{"type": "LoadBalancer", "selector": map[string]interface{}{"app": "backend"}},
				}, false),
				makeComp(npID, "NetworkPolicy", "expr-allow", map[string]interface{}{
					"metadata": map[string]interface{}{"name": "expr-allow", "namespace": "prod"},
					"spec": map[string]interface{}{
						"podSelector": map[string]interface{}{
							"matchExpressions": []interface{}{
								map[string]interface{}{"key": "tier", "operator": "In", "values": []interface{}{"frontend", "edge"}},
							},
						},
						"ingress": []interface{}{map[string]interface{}{
							"from":  []interface{}{map[string]interface{}{"podSelector": map[string]interface{}{"matchLabels": map[string]interface{}{"role": "ingress"}}}},
							"ports": []interface{}{map[string]interface{}{"port": 443}},
						}},
					},
				}, false),
			},
			wantPath:     []string{"Service/backend-svc", "Deployment/backend"},
			wantTargetID: "00000000-0000-4000-8000-000000000106",
		},
		{
			name: "annotation-only Ingress is ignored",
			comps: []*component.ComponentDefinition{
				webWorkload(wID, "prod"), webService(sID, "prod", "ClusterIP"),
				makeComp(iID, "Ingress", "note", webIngress(iID, "prod", "web-svc").Configuration, true),
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Analyze(design.PatternFile{Name: tc.name, Components: tc.comps})
			if len(tc.wantPath) == 0 {
				if len(got.Findings) != 0 {
					t.Fatalf("got findings %+v, want none", got.Findings)
				}
				return
			}
			wantTargetID := tc.wantTargetID
			if wantTargetID == "" {
				wantTargetID = wID
			}
			if len(got.Findings) != 1 || got.Findings[0].RuleID != RuleNetUnrestrictedIngress || got.Findings[0].Severity != SeverityHigh || got.Findings[0].TargetID != wantTargetID || !reflect.DeepEqual(got.Findings[0].Path, tc.wantPath) {
				t.Fatalf("got %+v, want rule=%s severity=%s target=%s path=%v", got.Findings, RuleNetUnrestrictedIngress, SeverityHigh, wantTargetID, tc.wantPath)
			}
		})
	}
}

// Deploy leaves out ignored components, such as a Helm chart's disabled
// NetworkPolicy, so they must neither protect a workload nor be reported.
func TestAnalyze_SkipsIgnoredComponents(t *testing.T) {
	exposed := []*component.ComponentDefinition{
		webWorkload("00000000-0000-4000-8000-000000000101", "prod"),
		webService("00000000-0000-4000-8000-000000000102", "prod", "LoadBalancer"),
	}
	policy := makeComp("00000000-0000-4000-8000-000000000103", "NetworkPolicy", "web-np", map[string]interface{}{
		"metadata": map[string]interface{}{"name": "web-np", "namespace": "prod"},
		"spec": map[string]interface{}{
			"podSelector": map[string]interface{}{"matchLabels": map[string]interface{}{"app": "web"}},
			"policyTypes": []interface{}{"Ingress"},
			"ingress": []interface{}{map[string]interface{}{
				"from": []interface{}{map[string]interface{}{"podSelector": map[string]interface{}{}}},
			}},
		},
	}, false)
	role := makeComp("00000000-0000-4000-8000-000000000104", "ClusterRole", "admin", map[string]interface{}{
		"rules": []interface{}{map[string]interface{}{
			"apiGroups": []interface{}{"*"}, "resources": []interface{}{"*"}, "verbs": []interface{}{"*"},
		}},
	}, false)

	for _, tc := range []struct {
		name      string
		component *component.ComponentDefinition
		status    component.ComponentDefinitionStatus
		wantRules []string
	}{
		{"enabled policy protects the workload", policy, component.Enabled, nil},
		{"ignored policy does not", policy, component.Ignored, []string{RuleNetUnrestrictedIngress}},
		{"enabled wildcard role is reported", role, component.Enabled, []string{RuleNetUnrestrictedIngress, RuleRBACWildcard}},
		{"ignored wildcard role is not", role, component.Ignored, []string{RuleNetUnrestrictedIngress}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.component.Status = &tc.status
			report := Analyze(design.PatternFile{Components: append(slices.Clone(exposed), tc.component)})
			var rules []string
			for _, f := range report.Findings {
				rules = append(rules, f.RuleID)
			}
			slices.Sort(rules)
			if !slices.Equal(rules, tc.wantRules) {
				t.Errorf("rules = %v, want %v", rules, tc.wantRules)
			}
		})
	}
}

func TestAnalyze_ExplicitTemplateLabelsOverrideSelectorFallback(t *testing.T) {
	w := makeComp("00000000-0000-4000-8000-000000000111", "Deployment", "web", map[string]interface{}{
		"metadata": map[string]interface{}{"name": "web", "namespace": "prod"},
		"spec": map[string]interface{}{
			"selector": map[string]interface{}{"matchLabels": map[string]interface{}{"app": "wrong"}},
			"template": map[string]interface{}{
				"metadata": map[string]interface{}{"labels": map[string]interface{}{"app": "real"}},
			},
		},
	}, false)
	svcWrong := makeComp("00000000-0000-4000-8000-000000000112", "Service", "wrong-svc", map[string]interface{}{
		"metadata": map[string]interface{}{"name": "wrong-svc", "namespace": "prod"},
		"spec":     map[string]interface{}{"type": "LoadBalancer", "selector": map[string]interface{}{"app": "wrong"}},
	}, false)
	got := Analyze(design.PatternFile{Components: []*component.ComponentDefinition{w, svcWrong}})
	if len(got.Findings) != 0 {
		t.Fatalf("selector fallback overrode explicit template labels: %+v", got.Findings)
	}
}

func TestAnalyze_GoEngineNetworkExposureChain(t *testing.T) {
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
	ingSvcName, svcDepName := "edge-non-binding-network-jccsr.json", "edge-non-binding-network-duixv.json"
	regRels := []*relationship.RelationshipDefinition{loadRel(ingSvcName), loadRel(svcDepName)}
	modelVer := regRels[0].Model.Model.Version

	comp := func(id, kind, ver, name string, cfg map[string]interface{}) *compv1beta1.ComponentDefinition {
		return &compv1beta1.ComponentDefinition{
			ID: uuid.FromStringOrNil(id), DisplayName: name, Component: compv1beta1.Component{Kind: kind, Version: ver},
			ModelReference: modelv1beta1.ModelReference{Name: "kubernetes", Model: modelv1beta1.Model{Version: modelVer}, Registrant: modelv1beta1.RegistrantReference{Kind: "github"}},
			Configuration:  cfg,
		}
	}
	ingID := uuid.FromStringOrNil("00000000-0000-4000-8000-000000000121")
	svcID := uuid.FromStringOrNil("00000000-0000-4000-8000-000000000122")
	depID := uuid.FromStringOrNil("00000000-0000-4000-8000-000000000123")
	ingKind, svcKind, depKind, approved := "Ingress", "Service", "Deployment", relationship.Approved

	ingSvcRel := loadRel(ingSvcName)
	ingSvcRel.ID, ingSvcRel.Status = uuid.FromStringOrNil("33333333-3333-4333-8333-333333333333"), &approved
	(*ingSvcRel.Selectors)[0].Allow.From[0].ID, (*ingSvcRel.Selectors)[0].Allow.From[0].Kind = &ingID, &ingKind
	(*ingSvcRel.Selectors)[0].Allow.To[0].ID, (*ingSvcRel.Selectors)[0].Allow.To[0].Kind = &svcID, &svcKind

	svcDepRel := loadRel(svcDepName)
	svcDepRel.ID, svcDepRel.Status = uuid.FromStringOrNil("44444444-4444-4444-8444-444444444444"), &approved
	(*svcDepRel.Selectors)[0].Allow.From[0].ID, (*svcDepRel.Selectors)[0].Allow.From[0].Kind = &svcID, &svcKind
	(*svcDepRel.Selectors)[0].Allow.To[0].ID, (*svcDepRel.Selectors)[0].Allow.To[0].Kind = &depID, &depKind

	in := patternv1beta1.PatternFile{
		Name: "net-rel-only",
		Components: []*compv1beta1.ComponentDefinition{
			comp(ingID.String(), "Ingress", "networking.k8s.io/v1", "web-ing", map[string]interface{}{"metadata": map[string]interface{}{"name": "web-ing", "namespace": "prod"}, "spec": map[string]interface{}{}}),
			comp(svcID.String(), "Service", "v1", "web-svc", map[string]interface{}{
				"metadata": map[string]interface{}{"name": "web-svc", "namespace": "prod"},
				"spec": map[string]interface{}{
					"type":     "ClusterIP",
					"selector": map[string]interface{}{"app": "web"},
					"ports":    []interface{}{map[string]interface{}{"port": 80, "targetPort": 8080, "protocol": "TCP"}},
				},
			}),
			comp(depID.String(), "Deployment", "apps/v1", "web", map[string]interface{}{
				"metadata": map[string]interface{}{"name": "web", "namespace": "prod"},
				"spec": map[string]interface{}{
					"selector": map[string]interface{}{"matchLabels": map[string]interface{}{"app": "web"}},
					"template": map[string]interface{}{
						"metadata": map[string]interface{}{"labels": map[string]interface{}{"app": "web"}},
						"spec": map[string]interface{}{
							"containers": []interface{}{map[string]interface{}{
								"name":  "web",
								"ports": []interface{}{map[string]interface{}{"containerPort": 8080, "protocol": "TCP"}},
							}},
						},
					},
				},
			}),
		},
		Relationships: []*relationship.RelationshipDefinition{ingSvcRel, svcDepRel},
	}

	var before design.PatternFile
	for _, c := range in.Components {
		before.Components = append(before.Components, makeComp(c.ID.String(), c.Component.Kind, c.DisplayName, c.Configuration, false))
	}
	if f := Analyze(before).Findings; len(f) != 0 {
		t.Fatalf("expected zero findings before GoEngine evaluation, got %+v", f)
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
	wantPath := []string{"Ingress/web-ing", "Service/web-svc", "Deployment/web"}
	if len(got.Findings) != 1 || got.Findings[0].RuleID != RuleNetUnrestrictedIngress || !reflect.DeepEqual(got.Findings[0].Path, wantPath) {
		t.Fatalf("got findings %+v, want rule=%s path=%v", got.Findings, RuleNetUnrestrictedIngress, wantPath)
	}
}
