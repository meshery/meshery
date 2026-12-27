// Package security runs deterministic, pre-deploy RBAC checks over a Meshery
// Design (v1beta3 PatternFile). It uses only stdlib and generated schema types
// so the same package builds for native Go and js/wasm.
package security

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/meshery/schemas/models/v1beta2/component"
	"github.com/meshery/schemas/models/v1beta2/relationship"
	design "github.com/meshery/schemas/models/v1beta3/design"
)

// Severity ranks a finding from most to least urgent.
type Severity string

const (
	SeverityCritical Severity = "critical"
	SeverityHigh     Severity = "high"
	RuleRBACWildcard          = "SEC-RBAC-001"
)

// Finding describes one pre-deploy RBAC risk with its scope, witness path, and blast radius.
type Finding struct {
	RuleID       string   `json:"ruleId"`
	Severity     Severity `json:"severity"`
	Scope        string   `json:"scope"`
	Message      string   `json:"message"`
	ComponentIDs []string `json:"componentIds"`
	Path         []string `json:"path,omitempty"`
	BlastRadius  int      `json:"blastRadius"`
	Remediation  string   `json:"remediation"`
}

// Report holds all findings produced for one Design.
type Report struct {
	DesignID   string    `json:"designId"`
	DesignName string    `json:"designName"`
	Findings   []Finding `json:"findings"`
}

// Analyze evaluates d for wildcard RBAC permissions (SEC-RBAC-001) in deterministic order.
// Annotation-only components and relationships are ignored.
func Analyze(d design.PatternFile) Report {
	var comps []*component.ComponentDefinition
	byID := make(map[string]*component.ComponentDefinition, len(d.Components))
	for _, c := range d.Components {
		if c == nil || c.Metadata.IsAnnotation {
			continue
		}
		comps = append(comps, c)
		byID[c.ID.String()] = c
	}

	adj := buildAdjacency(d.Relationships, byID)
	var findings []Finding
	for _, role := range comps {
		if role.Component.Kind != "Role" && role.Component.Kind != "ClusterRole" {
			continue
		}
		if reason := wildcardRuleReason(role); reason != "" {
			findings = append(findings, buildRBACFinding(role, reason, comps, adj))
		}
	}

	sort.SliceStable(findings, func(i, j int) bool {
		if findings[i].Severity != findings[j].Severity {
			return findings[i].Severity == SeverityCritical
		}
		if findings[i].Scope != findings[j].Scope {
			return findings[i].Scope < findings[j].Scope
		}
		return strings.Join(findings[i].ComponentIDs, ",") < strings.Join(findings[j].ComponentIDs, ",")
	})
	return Report{DesignID: d.ID.String(), DesignName: d.Name, Findings: findings}
}

func buildRBACFinding(role *component.ComponentDefinition, reason string, comps []*component.ComponentDefinition, adj map[string][]string) Finding {
	roleID := role.ID.String()
	var matched []*component.ComponentDefinition
	for _, b := range comps {
		if canBind(b, role) && (bindingMatchesRole(b, role) || slices.Contains(adj[roleID], b.ID.String())) {
			matched = append(matched, b)
		}
	}
	sort.Slice(matched, func(i, j int) bool { return matched[i].ID.String() < matched[j].ID.String() })

	// Cluster-wide only when a ClusterRole is unbound or bound by a ClusterRoleBinding.
	// A RoleBinding referencing a ClusterRole restricts access to that RoleBinding's namespace.
	hasClusterBinding, namespaces := false, map[string]bool{}
	for _, b := range matched {
		if b.Component.Kind == "ClusterRoleBinding" {
			hasClusterBinding = true
		} else {
			namespaces[compNamespace(b)] = true
		}
	}
	sev, scope := SeverityHigh, "namespace:"+compNamespace(role)
	if role.Component.Kind == "ClusterRole" {
		if len(matched) == 0 || hasClusterBinding {
			sev, scope = SeverityCritical, "cluster"
		} else if len(namespaces) == 1 {
			scope = "namespace:" + sortedKeys(namespaces)[0]
		} else {
			scope = "namespaces:" + strings.Join(sortedKeys(namespaces), ",")
		}
	}

	path, compIDs, blast := []string{compLabel(role)}, []string{roleID}, 1
	for _, b := range matched {
		bid := b.ID.String()
		compIDs = appendUnique(compIDs, bid)
		if len(path) == 1 {
			path = append(path, compLabel(b))
		}
		for _, sa := range comps {
			if sa.Component.Kind != "ServiceAccount" || (!bindingMatchesSA(b, sa) && !slices.Contains(adj[bid], sa.ID.String())) {
				continue
			}
			compIDs = appendUnique(compIDs, sa.ID.String())
			blast++
			if len(path) == 2 {
				path = append(path, compLabel(sa))
			}
			for _, w := range comps {
				if !isWorkload(w) {
					continue
				}
				sameNS := compNamespace(w) == compNamespace(sa)
				if (sameNS && podServiceAccount(w) == compName(sa)) || slices.Contains(adj[sa.ID.String()], w.ID.String()) {
					compIDs = appendUnique(compIDs, w.ID.String())
					blast++
					if len(path) == 3 {
						path = append(path, compLabel(w))
					}
				}
			}
		}
	}

	sort.Strings(compIDs)
	return Finding{
		RuleID:       RuleRBACWildcard,
		Severity:     sev,
		Scope:        scope,
		Message:      fmt.Sprintf("%s grants %s (scope: %s)", compLabel(role), reason, scope),
		ComponentIDs: compIDs,
		Path:         path,
		BlastRadius:  blast,
		Remediation:  "Replace wildcard '*' verbs, resources, or apiGroups with the minimum explicit set required.",
	}
}

func canBind(b, role *component.ComponentDefinition) bool {
	if b.Component.Kind != "RoleBinding" && b.Component.Kind != "ClusterRoleBinding" {
		return false
	}
	if role.Component.Kind == "ClusterRole" {
		return true
	}
	return b.Component.Kind == "RoleBinding" && compNamespace(b) == compNamespace(role)
}

func bindingMatchesRole(b, role *component.ComponentDefinition) bool {
	ref := asMap(b.Configuration["roleRef"])
	if len(ref) == 0 {
		// Fallback for edge-binding-permission-homji.json (#27209), which writes roleRef under spec.
		ref = asMap(asMap(b.Configuration["spec"])["roleRef"])
	}
	return asString(ref["kind"]) == role.Component.Kind && asString(ref["name"]) == compName(role)
}

func bindingMatchesSA(b, sa *component.ComponentDefinition) bool {
	subjects, fallback := asSlice(b.Configuration["subjects"]), false
	if len(subjects) == 0 {
		subjects, fallback = asSlice(asMap(b.Configuration["spec"])["subjects"]), true
	}
	for _, item := range subjects {
		sub := asMap(item)
		kind := asString(sub["kind"])
		// edge-binding-permission-homji.json (#27209) omits subjects[].kind under spec.
		if kind != "ServiceAccount" && (!fallback || kind != "") {
			continue
		}
		ns := asString(sub["namespace"])
		if ns == "" {
			ns = compNamespace(b)
		}
		if asString(sub["name"]) == compName(sa) && ns == compNamespace(sa) {
			return true
		}
	}
	return false
}

func wildcardRuleReason(role *component.ComponentDefinition) string {
	for _, item := range asSlice(role.Configuration["rules"]) {
		rule := asMap(item)
		for _, field := range []string{"verbs", "resources", "apiGroups"} {
			if slices.Contains(asStringSlice(rule[field]), "*") {
				return fmt.Sprintf("wildcard %s '*'", field)
			}
		}
	}
	return ""
}

func buildAdjacency(rels []*relationship.RelationshipDefinition, byID map[string]*component.ComponentDefinition) map[string][]string {
	seen := map[string]map[string]bool{}
	for _, rel := range rels {
		if rel == nil || rel.Selectors == nil || (rel.RelationshipMetadata != nil && rel.RelationshipMetadata.IsAnnotation != nil && *rel.RelationshipMetadata.IsAnnotation) {
			continue
		}
		for _, sel := range *rel.Selectors {
			for _, f := range sel.Allow.From {
				for _, t := range sel.Allow.To {
					if f.ID == nil || t.ID == nil {
						continue
					}
					a, b := f.ID.String(), t.ID.String()
					if a == b || byID[a] == nil || byID[b] == nil {
						continue
					}
					if seen[a] == nil {
						seen[a] = map[string]bool{}
					}
					if seen[b] == nil {
						seen[b] = map[string]bool{}
					}
					seen[a][b], seen[b][a] = true, true
				}
			}
		}
	}
	adj := make(map[string][]string, len(seen))
	for k, nbrs := range seen {
		adj[k] = sortedKeys(nbrs)
	}
	return adj
}

func isWorkload(c *component.ComponentDefinition) bool {
	return slices.Contains([]string{"Pod", "Deployment", "StatefulSet", "DaemonSet", "ReplicaSet", "Job", "CronJob"}, c.Component.Kind)
}

func podServiceAccount(w *component.ComponentDefinition) string {
	spec := asMap(w.Configuration["spec"])
	if w.Component.Kind == "CronJob" {
		spec = asMap(asMap(asMap(asMap(spec["jobTemplate"])["spec"])["template"])["spec"])
	} else if w.Component.Kind != "Pod" {
		spec = asMap(asMap(spec["template"])["spec"])
	}
	if sa := asString(spec["serviceAccountName"]); sa != "" {
		return sa
	}
	return asString(spec["serviceAccount"])
}

func compName(c *component.ComponentDefinition) string {
	if n := asString(asMap(c.Configuration["metadata"])["name"]); n != "" {
		return n
	}
	return c.DisplayName
}

func compNamespace(c *component.ComponentDefinition) string {
	if ns := asString(asMap(c.Configuration["metadata"])["namespace"]); ns != "" {
		return ns
	}
	return "default"
}

func compLabel(c *component.ComponentDefinition) string { return c.Component.Kind + "/" + compName(c) }
func sortedKeys(m map[string]bool) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
func appendUnique(s []string, v string) []string {
	if slices.Contains(s, v) {
		return s
	}
	return append(s, v)
}
func asMap(v interface{}) map[string]interface{} { m, _ := v.(map[string]interface{}); return m }
func asSlice(v interface{}) []interface{}        { s, _ := v.([]interface{}); return s }
func asString(v interface{}) string              { s, _ := v.(string); return s }
func asStringSlice(v interface{}) []string {
	if s, ok := v.([]string); ok {
		return s
	}
	var out []string
	for _, item := range asSlice(v) {
		if str, ok := item.(string); ok {
			out = append(out, str)
		}
	}
	return out
}
