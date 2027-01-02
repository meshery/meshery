package security

import (
	"fmt"
	"net/netip"
	"slices"
	"sort"

	"github.com/meshery/schemas/models/v1beta2/component"
)

// RuleNetUnrestrictedIngress flags workloads exposed via Ingress, LoadBalancer,
// or NodePort Service without an effective Ingress NetworkPolicy.
const RuleNetUnrestrictedIngress = "SEC-NET-001"

func findNetworkFindings(comps []*component.ComponentDefinition) []Finding {
	var findings []Finding
	for _, w := range comps {
		if !isWorkload(w) {
			continue
		}
		ns := compNamespace(w)
		wID := w.ID.String()
		labels := workloadPodLabels(w)

		var bestPath, bestIDs []string
		pick := func(path, ids []string) {
			if len(path) > len(bestPath) || (len(path) == len(bestPath) && slices.Compare(ids, bestIDs) < 0) {
				bestPath, bestIDs = path, ids
			}
		}

		for _, svc := range comps {
			if !serviceSelectsWorkload(svc, w, labels) {
				continue
			}
			svcID := svc.ID.String()
			svcType := asString(asMap(svc.Configuration["spec"])["type"])
			if svcType == "LoadBalancer" || svcType == "NodePort" {
				pick([]string{compLabel(svc), compLabel(w)}, []string{svcID, wID})
			}
			for _, ing := range comps {
				if ingressTargetsService(ing, svc) {
					pick([]string{compLabel(ing), compLabel(svc), compLabel(w)}, []string{ing.ID.String(), svcID, wID})
				}
			}
		}

		if len(bestPath) == 0 || workloadIngressRestricted(w, labels, comps) {
			continue
		}

		compIDs := slices.Clone(bestIDs)
		sort.Strings(compIDs)
		scope := "namespace:" + ns
		findings = append(findings, Finding{
			RuleID:       RuleNetUnrestrictedIngress,
			Severity:     SeverityHigh,
			Scope:        scope,
			Message:      fmt.Sprintf("%s is exposed without an effective Ingress NetworkPolicy (scope: %s)", compLabel(w), scope),
			ComponentIDs: compIDs,
			Path:         bestPath,
			BlastRadius:  1,
			Remediation:  "Add a NetworkPolicy in the same namespace selecting this workload with policyTypes containing Ingress and explicit ingress rules (avoid empty allow-all rules).",
			TargetID:     wID,
		})
	}
	return findings
}

func workloadPodLabels(w *component.ComponentDefinition) map[string]string {
	spec := asMap(w.Configuration["spec"])
	if w.Component.Kind == "Pod" {
		labels, _ := asStringMap(asMap(w.Configuration["metadata"])["labels"])
		return labels
	}
	var podTemplate map[string]interface{}
	if w.Component.Kind == "CronJob" {
		podTemplate = asMap(asMap(asMap(spec["jobTemplate"])["spec"])["template"])
	} else {
		podTemplate = asMap(spec["template"])
	}
	if labels, ok := asStringMap(asMap(podTemplate["metadata"])["labels"]); ok {
		return labels
	}
	// Fallback for edge-non-binding-network-duixv.json, which patches spec.selector.matchLabels
	// without populating spec.template.metadata.labels.
	if w.Component.Kind != "CronJob" {
		labels, _ := asStringMap(asMap(spec["selector"])["matchLabels"])
		return labels
	}
	return nil
}

func serviceSelectsWorkload(svc, w *component.ComponentDefinition, podLabels map[string]string) bool {
	if svc.Component.Kind != "Service" || compNamespace(svc) != compNamespace(w) {
		return false
	}
	spec := asMap(svc.Configuration["spec"])
	if asString(spec["type"]) == "ExternalName" {
		return false
	}
	sel, ok := asStringMap(spec["selector"])
	if !ok || len(sel) == 0 {
		return false
	}
	return labelsContainAll(podLabels, sel)
}

func ingressTargetsService(ing, svc *component.ComponentDefinition) bool {
	if ing.Component.Kind != "Ingress" || compNamespace(ing) != compNamespace(svc) {
		return false
	}
	spec := asMap(ing.Configuration["spec"])
	name := compName(svc)
	if asString(asMap(asMap(spec["defaultBackend"])["service"])["name"]) == name {
		return true
	}
	for _, rule := range asSlice(spec["rules"]) {
		for _, p := range asSlice(asMap(asMap(rule)["http"])["paths"]) {
			if asString(asMap(asMap(asMap(p)["backend"])["service"])["name"]) == name {
				return true
			}
		}
	}
	return false
}

// workloadIngressRestricted reports true when at least one same-namespace NetworkPolicy
// selects w, applies to Ingress, and none of the matching Ingress policies allow all traffic.
// Kubernetes ORs rules across matching policies, so one allow-all policy negates a deny-all one.
func workloadIngressRestricted(w *component.ComponentDefinition, podLabels map[string]string, comps []*component.ComponentDefinition) bool {
	ns := compNamespace(w)
	matched := false
	for _, np := range comps {
		if np.Component.Kind != "NetworkPolicy" || compNamespace(np) != ns {
			continue
		}
		spec := asMap(np.Configuration["spec"])
		if !policyAppliesToIngress(spec) || !selectorMatchesLabels(spec["podSelector"], podLabels) {
			continue
		}
		if !policyRestrictsIngress(spec) {
			return false
		}
		matched = true
	}
	return matched
}

func policyAppliesToIngress(spec map[string]interface{}) bool {
	types := asStringSlice(spec["policyTypes"])
	return len(types) == 0 || slices.Contains(types, "Ingress")
}

func policyRestrictsIngress(spec map[string]interface{}) bool {
	rules := asSlice(spec["ingress"])
	if len(rules) == 0 {
		return true
	}
	for _, item := range rules {
		from := asSlice(asMap(item)["from"])
		// In Kubernetes, an ingress rule with empty or omitted from allows every source
		// on the listed ports (or all ports when ports is empty). An ipBlock covering
		// 0.0.0.0/0 or ::/0 allows every address, so it is also an allow-all source.
		if len(from) == 0 {
			return false
		}
		for _, peer := range from {
			if peerAllowsAllSources(peer) {
				return false
			}
		}
	}
	return true
}

func peerAllowsAllSources(peer interface{}) bool {
	ipBlock := asMap(asMap(peer)["ipBlock"])
	if len(ipBlock) == 0 || len(asSlice(ipBlock["except"])) > 0 {
		return false
	}
	prefix, err := netip.ParsePrefix(asString(ipBlock["cidr"]))
	return err == nil && prefix.Bits() == 0
}

func selectorMatchesLabels(raw interface{}, labels map[string]string) bool {
	sel := asMap(raw)
	if len(sel) == 0 {
		return true
	}
	if rawML, has := sel["matchLabels"]; has {
		matchLabels, ok := asStringMap(rawML)
		if !ok || !labelsContainAll(labels, matchLabels) {
			return false
		}
	}
	for _, item := range asSlice(sel["matchExpressions"]) {
		expr := asMap(item)
		key, op := asString(expr["key"]), asString(expr["operator"])
		vals := asStringSlice(expr["values"])
		got, exists := labels[key]
		switch op {
		case "In":
			if !exists || !slices.Contains(vals, got) {
				return false
			}
		case "NotIn":
			if exists && slices.Contains(vals, got) {
				return false
			}
		case "Exists":
			if !exists {
				return false
			}
		case "DoesNotExist":
			if exists {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func labelsContainAll(labels, required map[string]string) bool {
	for k, v := range required {
		if got, ok := labels[k]; !ok || got != v {
			return false
		}
	}
	return true
}

func asStringMap(v interface{}) (map[string]string, bool) {
	if m, ok := v.(map[string]string); ok {
		return m, true
	}
	raw, ok := v.(map[string]interface{})
	if !ok {
		return nil, false
	}
	out := make(map[string]string, len(raw))
	for k, val := range raw {
		s, ok := val.(string)
		if !ok {
			return nil, false
		}
		out[k] = s
	}
	return out, true
}
