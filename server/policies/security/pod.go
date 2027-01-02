package security

import (
	"fmt"
	"strings"

	"github.com/meshery/schemas/models/v1beta2/component"
)

// RulePodPrivileged flags workloads running with privileged containers or
// hostNetwork, hostPID, or hostIPC enabled. It intentionally excludes
// securityContext.capabilities.add (such as SYS_ADMIN or ALL), so a clean
// report does not rule out capability escalation.
const RulePodPrivileged = "SEC-POD-001"

func findPodPrivilegeFindings(comps []*component.ComponentDefinition) []Finding {
	var findings []Finding
	for _, w := range comps {
		if !isWorkload(w) {
			continue
		}
		reasons := podPrivilegeReasons(w)
		if len(reasons) == 0 {
			continue
		}
		wID := w.ID.String()
		scope := "namespace:" + compNamespace(w)
		findings = append(findings, Finding{
			RuleID:       RulePodPrivileged,
			Severity:     SeverityHigh,
			Scope:        scope,
			Message:      fmt.Sprintf("%s enables %s (scope: %s)", compLabel(w), strings.Join(reasons, ", "), scope),
			ComponentIDs: []string{wID},
			Path:         []string{compLabel(w)},
			BlastRadius:  1,
			Remediation:  "Remove privileged mode and hostNetwork, hostPID, or hostIPC unless strictly required for node-level system workloads.",
			TargetID:     wID,
		})
	}
	return findings
}

func podPrivilegeReasons(w *component.ComponentDefinition) []string {
	spec := asMap(w.Configuration["spec"])
	if w.Component.Kind == "CronJob" {
		spec = asMap(asMap(asMap(asMap(spec["jobTemplate"])["spec"])["template"])["spec"])
	} else if w.Component.Kind != "Pod" {
		spec = asMap(asMap(spec["template"])["spec"])
	}

	var reasons []string
	for _, field := range []string{"hostNetwork", "hostPID", "hostIPC"} {
		if b, _ := spec[field].(bool); b {
			reasons = append(reasons, field)
		}
	}
	for _, field := range []string{"containers", "initContainers", "ephemeralContainers"} {
		for i, item := range asSlice(spec[field]) {
			c := asMap(item)
			if b, _ := asMap(c["securityContext"])["privileged"].(bool); b {
				name := asString(c["name"])
				if name == "" {
					name = fmt.Sprintf("%s[%d]", field, i)
				}
				reasons = append(reasons, "privileged container "+name)
			}
		}
	}
	return reasons
}
