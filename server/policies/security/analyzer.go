// Package security runs deterministic, pre-deploy RBAC, network, and secret checks
// over a Meshery Design (v1beta3 PatternFile). It uses only stdlib and generated
// schema types so the same package builds for native Go and js/wasm.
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
	// RuleRBACWildcard flags Roles and ClusterRoles with exact "*" in verbs or apiGroups,
	// "*", "/*", or "*/" in resources, or (on ClusterRole) "*" or trailing "*" in nonResourceURLs.
	RuleRBACWildcard = "SEC-RBAC-001"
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
	// TargetID is the UUID of the component the finding is about. Consumers
	// deduplicating findings across evaluations must key on it instead of the
	// display label in Path, which can collide for same-named components.
	TargetID string `json:"-"`
}

// Report holds all findings produced for one Design.
type Report struct {
	DesignID   string    `json:"designId"`
	DesignName string    `json:"designName"`
	Findings   []Finding `json:"findings"`
}

// Analyze evaluates d for pre-deploy security risks (SEC-RBAC-001, SEC-NET-001,
// SEC-SECRET-001) in deterministic order. Annotation-only components and
// relationships are skipped, and so are components with status ignored, because
// deploy leaves them out, and resources that only share a kind name with one the
// rules read.
func Analyze(d design.PatternFile) Report {
	var comps []*component.ComponentDefinition
	byID := make(map[string]*component.ComponentDefinition, len(d.Components))
	for _, c := range d.Components {
		if c == nil || c.Metadata.IsAnnotation || (c.Status != nil && *c.Status == component.Ignored) || !isAnalyzedResource(c) {
			continue
		}
		comps = append(comps, c)
		byID[c.ID.String()] = c
	}

	adj := buildAdjacency(d.Relationships, byID)
	findings := []Finding{}
	for _, role := range comps {
		if role.Component.Kind != "Role" && role.Component.Kind != "ClusterRole" {
			continue
		}
		if reason := wildcardRuleReason(role); reason != "" {
			findings = append(findings, buildRBACFinding(role, reason, comps, adj))
		}
	}

	findings = append(findings, findNetworkFindings(comps)...)
	findings = append(findings, findSecretFindings(comps)...)

	sort.SliceStable(findings, func(i, j int) bool {
		if findings[i].Severity != findings[j].Severity {
			return findings[i].Severity == SeverityCritical
		}
		if findings[i].Scope != findings[j].Scope {
			return findings[i].Scope < findings[j].Scope
		}
		if findings[i].RuleID != findings[j].RuleID {
			return findings[i].RuleID < findings[j].RuleID
		}
		return strings.Join(findings[i].ComponentIDs, ",") < strings.Join(findings[j].ComponentIDs, ",")
	})
	return Report{DesignID: d.ID.String(), DesignName: d.Name, Findings: findings}
}

func buildRBACFinding(role *component.ComponentDefinition, reason string, comps []*component.ComponentDefinition, adj map[string][]string) Finding {
	roleID := role.ID.String()
	// Match bindings strictly by effective roleRef, never by unpatched graph edges.
	var matched []*component.ComponentDefinition
	for _, b := range comps {
		if canBind(b, role) && bindingMatchesRole(b, role) {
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

	bestPath, bestIDs := []string{compLabel(role)}, []string{roleID}
	pick := func(path, ids []string) {
		if len(path) > len(bestPath) || (len(path) == len(bestPath) && slices.Compare(ids, bestIDs) < 0) {
			bestPath, bestIDs = path, ids
		}
	}
	compIDs, blast := []string{roleID}, 1
	addBlast := func(id string) {
		if !slices.Contains(compIDs, id) {
			compIDs = append(compIDs, id)
			blast++
		}
	}
	for _, b := range matched {
		bid := b.ID.String()
		if !slices.Contains(compIDs, bid) {
			compIDs = append(compIDs, bid)
		}
		pick([]string{compLabel(role), compLabel(b)}, []string{roleID, bid})
		for _, sa := range comps {
			if sa.Component.Kind != "ServiceAccount" {
				continue
			}
			saID := sa.ID.String()
			matchedSA, hasSubjects := bindingMatchesSA(b, sa)
			if hasSubjects {
				if !matchedSA {
					continue
				}
			} else if !matchedSA && !slices.Contains(adj[bid], saID) {
				continue
			}
			addBlast(saID)
			pick([]string{compLabel(role), compLabel(b), compLabel(sa)}, []string{roleID, bid, saID})
			for _, w := range comps {
				if !isWorkload(w) || compNamespace(w) != compNamespace(sa) {
					continue
				}
				saName, explicit := podServiceAccount(w)
				if explicit {
					if saName != compName(sa) {
						continue
					}
				} else if saName != compName(sa) && !slices.Contains(adj[saID], w.ID.String()) {
					continue
				}
				wID := w.ID.String()
				addBlast(wID)
				pick([]string{compLabel(role), compLabel(b), compLabel(sa), compLabel(w)}, []string{roleID, bid, saID, wID})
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
		Path:         bestPath,
		BlastRadius:  blast,
		Remediation:  "Replace wildcard '*' verbs, resources, apiGroups, or nonResourceURLs with the minimum explicit set required.",
		TargetID:     roleID,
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
	raw, ok := b.Configuration["roleRef"]
	if !ok {
		// Fallback for edge-binding-permission-homji.json (#27209), which writes roleRef under spec.
		raw = asMap(b.Configuration["spec"])["roleRef"]
	}
	ref := asMap(raw)
	group, hasGroup := ref["apiGroup"]
	groupOK := !hasGroup || asString(group) == "rbac.authorization.k8s.io"
	return groupOK && asString(ref["kind"]) == role.Component.Kind && asString(ref["name"]) == compName(role)
}

func bindingMatchesSA(b, sa *component.ComponentDefinition) (bool, bool) {
	raw, ok := b.Configuration["subjects"]
	fallback := !ok
	if fallback {
		raw, ok = asMap(b.Configuration["spec"])["subjects"]
	}
	if !ok {
		return false, false
	}
	for _, item := range asSlice(raw) {
		sub := asMap(item)
		kind, name := asString(sub["kind"]), asString(sub["name"])
		if kind == "Group" {
			if name == "system:serviceaccounts" {
				return true, true
			}
			if ns, ok := strings.CutPrefix(name, "system:serviceaccounts:"); ok && ns == compNamespace(sa) {
				return true, true
			}
			continue
		}
		if kind == "User" {
			if rest, ok := strings.CutPrefix(name, "system:serviceaccount:"); ok {
				if ns, saName, ok := strings.Cut(rest, ":"); ok && ns == compNamespace(sa) && saName == compName(sa) {
					return true, true
				}
			}
			continue
		}
		// edge-binding-permission-homji.json (#27209) omits subjects[].kind under spec.
		if kind != "ServiceAccount" && (!fallback || kind != "") {
			continue
		}
		ns := asString(sub["namespace"])
		if ns == "" {
			ns = compNamespace(b)
		}
		if name == compName(sa) && ns == compNamespace(sa) {
			return true, true
		}
	}
	return false, true
}

func wildcardRuleReason(role *component.ComponentDefinition) string {
	for _, item := range asSlice(role.Configuration["rules"]) {
		rule := asMap(item)
		fields := []struct {
			name        string
			allowSuffix bool
			allowPrefix bool
			allowStar   bool
		}{{"verbs", false, false, false}, {"resources", true, true, false}, {"apiGroups", false, false, false}}
		if role.Component.Kind == "ClusterRole" {
			fields = append(fields, struct {
				name        string
				allowSuffix bool
				allowPrefix bool
				allowStar   bool
			}{"nonResourceURLs", true, false, true})
		}
		for _, f := range fields {
			if hasWildcard(asStringSlice(rule[f.name]), f.allowSuffix, f.allowPrefix, f.allowStar) {
				return fmt.Sprintf("wildcard %s '*'", f.name)
			}
		}
	}
	return ""
}

func hasWildcard(values []string, allowSuffix, allowPrefix, allowStar bool) bool {
	for _, v := range values {
		if v == "*" || (allowSuffix && strings.HasSuffix(v, "/*")) || (allowPrefix && strings.HasPrefix(v, "*/")) || (allowStar && strings.HasSuffix(v, "*")) {
			return true
		}
	}
	return false
}

func buildAdjacency(rels []*relationship.RelationshipDefinition, byID map[string]*component.ComponentDefinition) map[string][]string {
	seen := map[string]map[string]bool{}
	for _, rel := range rels {
		if rel == nil || rel.Selectors == nil || rel.Status == nil || *rel.Status != relationship.Approved || (rel.RelationshipMetadata != nil && rel.RelationshipMetadata.IsAnnotation != nil && *rel.RelationshipMetadata.IsAnnotation) {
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

// analyzedKinds maps each kind the rules read to the API groups that define it
// with the layout they expect. Other projects reuse these names: a Calico or
// Antrea NetworkPolicy has no podSelector, so read as a Kubernetes one it would
// select every pod. The group "extensions" served the older versions of these
// kinds, and OpenKruise workloads use the same pod template.
var analyzedKinds = map[string][]string{
	"Role":               {"rbac.authorization.k8s.io"},
	"ClusterRole":        {"rbac.authorization.k8s.io"},
	"RoleBinding":        {"rbac.authorization.k8s.io"},
	"ClusterRoleBinding": {"rbac.authorization.k8s.io"},
	"ServiceAccount":     {""},
	"Secret":             {""},
	"Service":            {""},
	"Pod":                {""},
	"Deployment":         {"apps", "extensions"},
	"ReplicaSet":         {"apps", "extensions"},
	"DaemonSet":          {"apps", "extensions", "apps.kruise.io"},
	"StatefulSet":        {"apps", "apps.kruise.io"},
	"Job":                {"batch"},
	"CronJob":            {"batch"},
	"Ingress":            {"networking.k8s.io", "extensions"},
	"NetworkPolicy":      {"networking.k8s.io", "extensions"},
}

// isAnalyzedResource reports whether the rules know how to read c. A component
// without an apiVersion is taken to be the Kubernetes kind.
func isAnalyzedResource(c *component.ComponentDefinition) bool {
	groups, known := analyzedKinds[c.Component.Kind]
	if !known {
		return false
	}
	if c.Component.Version == "" {
		return true
	}
	group, _, hasGroup := strings.Cut(c.Component.Version, "/")
	if !hasGroup {
		group = ""
	}
	return slices.Contains(groups, group)
}

func isWorkload(c *component.ComponentDefinition) bool {
	return slices.Contains([]string{"Pod", "Deployment", "StatefulSet", "DaemonSet", "ReplicaSet", "Job", "CronJob"}, c.Component.Kind)
}

func podServiceAccount(w *component.ComponentDefinition) (string, bool) {
	spec := asMap(w.Configuration["spec"])
	if w.Component.Kind == "CronJob" {
		spec = asMap(asMap(asMap(asMap(spec["jobTemplate"])["spec"])["template"])["spec"])
	} else if w.Component.Kind != "Pod" {
		spec = asMap(asMap(spec["template"])["spec"])
	}
	if sa := asString(spec["serviceAccountName"]); sa != "" {
		return sa, true
	}
	if sa := asString(spec["serviceAccount"]); sa != "" {
		return sa, true
	}
	return "default", false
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
