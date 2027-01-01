package security

import (
	"testing"

	"github.com/meshery/schemas/models/v1beta2/component"
	design "github.com/meshery/schemas/models/v1beta3/design"
)

// withVersion sets the apiVersion, which is what tells two resources of the
// same kind apart.
func withVersion(c *component.ComponentDefinition, apiVersion string) *component.ComponentDefinition {
	c.Component.Version = apiVersion
	return c
}

func rulesFound(comps ...*component.ComponentDefinition) []string {
	var rules []string
	for _, f := range Analyze(design.PatternFile{Components: comps}).Findings {
		rules = append(rules, f.RuleID)
	}
	return rules
}

// Other projects reuse Kubernetes kind names with a different layout. Each case
// uses an apiVersion that a model shipped with Meshery defines.
func TestAnalyze_KindFromAnotherAPIGroupIsNotTheKubernetesOne(t *testing.T) {
	const (
		workloadID = "00000000-0000-4000-8000-000000000201"
		serviceID  = "00000000-0000-4000-8000-000000000202"
		policyID   = "00000000-0000-4000-8000-000000000203"
		otherID    = "00000000-0000-4000-8000-000000000204"
	)
	meta := func(name string) map[string]interface{} {
		return map[string]interface{}{"name": name, "namespace": "prod"}
	}
	web := func() *component.ComponentDefinition { return withVersion(webWorkload(workloadID, "prod"), "apps/v1") }
	loadBalancer := func() *component.ComponentDefinition {
		return withVersion(webService(serviceID, "prod", "LoadBalancer"), "v1")
	}
	denyAll := func() *component.ComponentDefinition {
		return withVersion(makeComp(policyID, "NetworkPolicy", "deny", map[string]interface{}{
			"metadata": meta("deny"),
			"spec":     map[string]interface{}{"podSelector": map[string]interface{}{}, "policyTypes": []interface{}{"Ingress"}},
		}, false), "networking.k8s.io/v1")
	}
	calicoPolicy := func(spec map[string]interface{}) *component.ComponentDefinition {
		return withVersion(makeComp(otherID, "NetworkPolicy", "calico", map[string]interface{}{
			"metadata": meta("calico"), "spec": spec,
		}, false), "crd.projectcalico.org/v1")
	}
	// sharedSecret is a Secret of the given apiVersion and two apps that mount a
	// Secret of that name.
	sharedSecret := func(apiVersion string) []*component.ComponentDefinition {
		app := func(id, name string) *component.ComponentDefinition {
			return withVersion(makeComp(id, "Pod", name, map[string]interface{}{
				"metadata": map[string]interface{}{"name": name, "namespace": "prod", "labels": map[string]interface{}{"app": name}},
				"spec": map[string]interface{}{"volumes": []interface{}{
					map[string]interface{}{"name": "creds", "secret": map[string]interface{}{"secretName": "creds"}},
				}},
			}, false), "v1")
		}
		secret := withVersion(makeComp(otherID, "Secret", "creds", map[string]interface{}{"metadata": meta("creds")}, false), apiVersion)
		return []*component.ComponentDefinition{secret, app(workloadID, "orders"), app(serviceID, "billing")}
	}

	cases := []struct {
		name  string
		comps []*component.ComponentDefinition
		want  string
	}{
		{
			name: "Calico egress policy does not hide an exposed workload",
			comps: []*component.ComponentDefinition{web(), loadBalancer(), calicoPolicy(map[string]interface{}{
				"selector": "app == 'db'", "types": []interface{}{"Egress"},
				"egress": []interface{}{map[string]interface{}{"action": "Deny"}},
			})},
			want: RuleNetUnrestrictedIngress,
		},
		{
			name: "Calico ingress policy does not cancel a Kubernetes deny-all policy",
			comps: []*component.ComponentDefinition{web(), loadBalancer(), denyAll(), calicoPolicy(map[string]interface{}{
				"selector": "app == 'db'", "types": []interface{}{"Ingress"},
				"ingress": []interface{}{map[string]interface{}{"action": "Allow", "source": map[string]interface{}{"selector": "app == 'web'"}}},
			})},
		},
		{
			name: "Antrea egress policy does not hide an exposed workload",
			comps: []*component.ComponentDefinition{web(), loadBalancer(), withVersion(makeComp(otherID, "NetworkPolicy", "antrea", map[string]interface{}{
				"metadata": meta("antrea"),
				"spec": map[string]interface{}{
					"appliedTo": []interface{}{map[string]interface{}{"podSelector": map[string]interface{}{"matchLabels": map[string]interface{}{"app": "db"}}}},
					"egress":    []interface{}{map[string]interface{}{"action": "Drop"}},
				},
			}, false), "crd.antrea.io/v1beta1")},
			want: RuleNetUnrestrictedIngress,
		},
		{
			name:  "policy without an apiVersion is taken to be the Kubernetes one",
			comps: []*component.ComponentDefinition{web(), loadBalancer(), withVersion(denyAll(), "")},
		},
		{
			name:  "policy whose apiVersion has no group is not the Kubernetes one",
			comps: []*component.ComponentDefinition{web(), loadBalancer(), withVersion(denyAll(), "v1beta1")},
			want:  RuleNetUnrestrictedIngress,
		},
		{
			name:  "Secret shared by two apps is reported",
			comps: sharedSecret("v1"),
			want:  RuleSecretShared,
		},
		{
			name:  "AWS Secrets Manager Secret is not a Kubernetes Secret",
			comps: sharedSecret("secretsmanager.services.k8s.aws/v1alpha1"),
		},
		{
			name: "KubeSphere Role is not a Kubernetes Role",
			comps: []*component.ComponentDefinition{withVersion(makeComp(otherID, "Role", "admin", map[string]interface{}{
				"metadata": meta("admin"), "rules": wildcardRules(),
			}, false), "iam.kubesphere.io/v1beta1")},
		},
		{
			name: "Kubernetes Role is still reported",
			comps: []*component.ComponentDefinition{withVersion(makeComp(otherID, "Role", "admin", map[string]interface{}{
				"metadata": meta("admin"), "rules": wildcardRules(),
			}, false), "rbac.authorization.k8s.io/v1")},
			want: RuleRBACWildcard,
		},
		{
			name: "workload of a pre-1.16 API group is still analyzed",
			comps: []*component.ComponentDefinition{
				withVersion(webWorkload(workloadID, "prod"), "extensions/v1beta1"), loadBalancer(),
			},
			want: RuleNetUnrestrictedIngress,
		},
		{
			name: "OpenKruise StatefulSet runs pods from the same template and is still analyzed",
			comps: []*component.ComponentDefinition{
				withVersion(makeComp(workloadID, "StatefulSet", "web", webWorkload(workloadID, "prod").Configuration, false), "apps.kruise.io/v1alpha1"),
				loadBalancer(),
			},
			want: RuleNetUnrestrictedIngress,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := rulesFound(tc.comps...)
			if tc.want == "" {
				if len(got) != 0 {
					t.Errorf("found %v, want nothing", got)
				}
				return
			}
			if len(got) != 1 || got[0] != tc.want {
				t.Errorf("found %v, want only %s", got, tc.want)
			}
		})
	}
}
