package security

import (
	"fmt"
	"slices"
	"sort"

	"github.com/meshery/schemas/models/v1beta2/component"
)

// RuleSecretShared flags Secrets referenced by two or more distinct logical apps
// in the same namespace (excluding pull secrets and replicas/versions of one app).
const RuleSecretShared = "SEC-SECRET-001"

func findSecretFindings(comps []*component.ComponentDefinition) []Finding {
	var findings []Finding
	for _, secret := range comps {
		if secret.Component.Kind != "Secret" {
			continue
		}
		if st := asString(secret.Configuration["type"]); st == "kubernetes.io/dockerconfigjson" || st == "kubernetes.io/dockercfg" {
			continue
		}
		ns := compNamespace(secret)
		name := compName(secret)

		var refs []*component.ComponentDefinition
		apps := map[string]bool{}
		for _, w := range comps {
			if !isWorkload(w) || compNamespace(w) != ns {
				continue
			}
			if slices.Contains(workloadSecretRefs(w), name) {
				refs = append(refs, w)
				apps[logicalAppKey(w)] = true
			}
		}
		if len(apps) < 2 {
			continue
		}

		sort.Slice(refs, func(i, j int) bool { return refs[i].ID.String() < refs[j].ID.String() })
		compIDs := make([]string, 0, len(refs)+1)
		compIDs = append(compIDs, secret.ID.String())
		for _, w := range refs {
			compIDs = append(compIDs, w.ID.String())
		}
		sort.Strings(compIDs)

		// Pick the first two workloads belonging to distinct logical apps for the witness path.
		path := []string{compLabel(secret)}
		var firstApp string
		for _, w := range refs {
			app := logicalAppKey(w)
			if len(path) == 1 {
				firstApp = app
				path = append(path, compLabel(w))
			} else if app != firstApp {
				path = append(path, compLabel(w))
				break
			}
		}

		scope := "namespace:" + ns
		findings = append(findings, Finding{
			RuleID:       RuleSecretShared,
			Severity:     SeverityHigh,
			Scope:        scope,
			Message:      fmt.Sprintf("%s is shared across %d apps (scope: %s)", compLabel(secret), len(apps), scope),
			ComponentIDs: compIDs,
			Path:         path,
			BlastRadius:  len(apps),
			Remediation:  "Give each application its own Secret or scoped secret path instead of sharing one Secret across unrelated workloads.",
		})
	}
	return findings
}

func workloadSecretRefs(w *component.ComponentDefinition) []string {
	spec := asMap(w.Configuration["spec"])
	if w.Component.Kind == "CronJob" {
		spec = asMap(asMap(asMap(asMap(spec["jobTemplate"])["spec"])["template"])["spec"])
	} else if w.Component.Kind != "Pod" {
		spec = asMap(asMap(spec["template"])["spec"])
	}

	seen := map[string]bool{}
	add := func(name string) {
		if name != "" {
			seen[name] = true
		}
	}

	for _, item := range asSlice(spec["volumes"]) {
		vol := asMap(item)
		add(asString(asMap(vol["secret"])["secretName"]))
		for _, src := range asSlice(asMap(vol["projected"])["sources"]) {
			add(asString(asMap(asMap(src)["secret"])["name"]))
		}
	}
	for _, field := range []string{"containers", "initContainers"} {
		for _, item := range asSlice(spec[field]) {
			c := asMap(item)
			for _, ef := range asSlice(c["envFrom"]) {
				add(asString(asMap(asMap(ef)["secretRef"])["name"]))
			}
			for _, ev := range asSlice(c["env"]) {
				add(asString(asMap(asMap(asMap(ev)["valueFrom"])["secretKeyRef"])["name"]))
			}
		}
	}
	return sortedKeys(seen)
}

func logicalAppKey(w *component.ComponentDefinition) string {
	metaLabels, _ := asStringMap(asMap(w.Configuration["metadata"])["labels"])
	for _, labels := range []map[string]string{workloadPodLabels(w), metaLabels} {
		for _, k := range []string{"app.kubernetes.io/name", "app"} {
			if v := labels[k]; v != "" {
				return "app:" + v
			}
		}
	}
	return "workload:" + w.ID.String()
}
