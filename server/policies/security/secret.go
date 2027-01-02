package security

import (
	"fmt"
	"sort"

	"github.com/meshery/schemas/models/v1beta2/component"
)

// RuleSecretShared flags Secrets referenced by two or more distinct logical apps
// in the same namespace (excluding pull secrets and replicas/versions of one app).
const RuleSecretShared = "SEC-SECRET-001"

func findSecretFindings(comps []*component.ComponentDefinition) []Finding {
	type secretKey struct{ ns, name string }
	type workloadRef struct {
		comp   *component.ComponentDefinition
		id     string
		appKey string
	}
	bySecret := map[secretKey][]workloadRef{}
	for _, w := range comps {
		if !isWorkload(w) {
			continue
		}
		refs := workloadSecretRefs(w)
		if len(refs) == 0 {
			continue
		}
		wr := workloadRef{comp: w, id: w.ID.String(), appKey: logicalAppKey(w)}
		ns := compNamespace(w)
		for _, refName := range refs {
			k := secretKey{ns: ns, name: refName}
			bySecret[k] = append(bySecret[k], wr)
		}
	}

	var findings []Finding
	for _, secret := range comps {
		if secret.Component.Kind != "Secret" {
			continue
		}
		if st := asString(secret.Configuration["type"]); st == "kubernetes.io/dockerconfigjson" || st == "kubernetes.io/dockercfg" {
			continue
		}
		ns := compNamespace(secret)
		refs := bySecret[secretKey{ns: ns, name: compName(secret)}]
		if len(refs) < 2 {
			continue
		}
		apps := map[string]bool{}
		for _, wr := range refs {
			apps[wr.appKey] = true
		}
		if len(apps) < 2 {
			continue
		}

		sort.Slice(refs, func(i, j int) bool { return refs[i].id < refs[j].id })
		compIDs := make([]string, 0, len(refs)+1)
		compIDs = append(compIDs, secret.ID.String())
		for _, wr := range refs {
			compIDs = append(compIDs, wr.id)
		}
		sort.Strings(compIDs)

		// Pick the first two workloads belonging to distinct logical apps for the witness path.
		path := []string{compLabel(secret)}
		var firstApp string
		for _, wr := range refs {
			if len(path) == 1 {
				firstApp = wr.appKey
				path = append(path, compLabel(wr.comp))
			} else if wr.appKey != firstApp {
				path = append(path, compLabel(wr.comp))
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
			TargetID:     secret.ID.String(),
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

func actualPodLabels(w *component.ComponentDefinition) map[string]string {
	if w.Component.Kind == "Pod" {
		labels, _ := asStringMap(asMap(w.Configuration["metadata"])["labels"])
		return labels
	}
	spec := asMap(w.Configuration["spec"])
	var tmpl map[string]interface{}
	if w.Component.Kind == "CronJob" {
		tmpl = asMap(asMap(asMap(spec["jobTemplate"])["spec"])["template"])
	} else {
		tmpl = asMap(spec["template"])
	}
	labels, _ := asStringMap(asMap(tmpl["metadata"])["labels"])
	return labels
}

func logicalAppKey(w *component.ComponentDefinition) string {
	metaLabels, _ := asStringMap(asMap(w.Configuration["metadata"])["labels"])
	for _, labels := range []map[string]string{actualPodLabels(w), metaLabels} {
		for _, k := range []string{"app.kubernetes.io/name", "app"} {
			if v := labels[k]; v != "" {
				return "app:" + v
			}
		}
	}
	return "workload:" + w.ID.String()
}
