// Copyright Meshery Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package design

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/ghodss/yaml"
	"github.com/meshery/meshkit/converter"
	"github.com/meshery/meshkit/orchestration"
	"github.com/meshery/meshsync/pkg/model"
	"github.com/meshery/schemas/models/v1beta2/component"
	"k8s.io/apimachinery/pkg/api/resource"
)

type driftStatus string

const (
	driftInSync  driftStatus = "inSync"
	driftDrifted driftStatus = "drifted"
	driftMissing driftStatus = "missing"
	driftUnknown driftStatus = "unknown"
)

// redactedValue is what MeshSync stores for Secret values when it redacts
// them, and what a report shows in place of any Secret value.
const redactedValue = "[REDACTED]"

// fieldDrift is one field whose live value is not the one in the design. A nil
// side means the field is absent there. For a field the design leaves empty,
// Design is the default Kubernetes fills in.
type fieldDrift struct {
	Path   string `json:"path"`
	Design any    `json:"design"`
	Live   any    `json:"live"`
}

type componentDrift struct {
	ID        string       `json:"id"`
	Kind      string       `json:"kind"`
	Name      string       `json:"name"`
	Namespace string       `json:"namespace,omitempty"`
	Status    driftStatus  `json:"status"`
	Reason    string       `json:"reason,omitempty"`
	Fields    []fieldDrift `json:"fields,omitempty"`
}

// ignoredMetadata holds the labels and annotations that Meshery and Kubernetes
// maintain themselves. A design imported from a cluster can carry them.
var ignoredMetadata = []string{
	orchestration.ResourceSourceDesignIdLabelKey,
	orchestration.ResourceSourceDesignVersionLabelKey,
	orchestration.ResourceSourceComponentIdLabelKey,
	"kubectl.kubernetes.io/last-applied-configuration",
	"deployment.kubernetes.io/revision",
}

// serverMetadata holds the metadata fields the API server sets. A design
// imported from a cluster can carry them.
var serverMetadata = []string{
	"uid", "resourceVersion", "generation", "creationTimestamp", "deletionTimestamp", "deletionGracePeriodSeconds",
	"managedFields", "selfLink", "clusterName",
}

// builtInGroups holds the API groups with a dot in their name that Kubernetes
// itself serves. A custom resource can use another group that ends in .k8s.io.
var builtInGroups = []string{
	"admissionregistration.k8s.io", "apiextensions.k8s.io", "apiregistration.k8s.io", "certificates.k8s.io",
	"coordination.k8s.io", "discovery.k8s.io", "events.k8s.io", "flowcontrol.apiserver.k8s.io", "internal.apiserver.k8s.io",
	"networking.k8s.io", "node.k8s.io", "rbac.authorization.k8s.io", "resource.k8s.io", "scheduling.k8s.io",
	"storage.k8s.io", "storagemigration.k8s.io",
}

// The lists below name fields by their own name, or as "parent.name" where the
// name alone is ambiguous. Those about empty values apply to built-in resources.
var (
	// emptyDefaults holds what Kubernetes stores for a field that is empty.
	// emptyDefault adds those that depend on other fields.
	emptyDefaults = map[string]any{
		"spec.type": "ClusterIP", "sessionAffinity": "None", "externalTrafficPolicy": "Cluster", "internalTrafficPolicy": "Cluster",
		"protocol": "TCP",
		"strategy": rollingUpdateStrategy(deploymentRollingUpdate), "strategy.type": "RollingUpdate",
		"strategy.rollingUpdate": deploymentRollingUpdate, "updateStrategy.type": "RollingUpdate",
		"podManagementPolicy": "OrderedReady", "volumeClaimTemplates.status": map[string]any{"phase": "Pending"},
		"concurrencyPolicy": "Allow", "completionMode": "NonIndexed", "onPodConditions.status": "True",
		"terminationMessagePath": "/dev/termination-log", "terminationMessagePolicy": "File",
		"spec.restartPolicy": "Always", "dnsPolicy": "ClusterFirst", "schedulerName": "default-scheduler",
		"httpGet.path": "/", "httpGet.scheme": "HTTP", "fieldRef.apiVersion": "v1",
		"timeoutSeconds": 1.0, "periodSeconds": 10.0, "successThreshold": 1.0, "failureThreshold": 3.0,
		"volumeMode": "Filesystem", "persistentVolumeReclaimPolicy": "Retain",
		"behavior": map[string]any{"scaleUp": defaultScaleUp, "scaleDown": defaultScaleDown},
		"scaleUp":  defaultScaleUp, "scaleDown": defaultScaleDown,
		"metrics": []any{map[string]any{"type": "Resource", "resource": map[string]any{
			"name": "cpu", "target": map[string]any{"type": "Utilization", "averageUtilization": 80.0},
		}}},
	}
	deploymentRollingUpdate = map[string]any{"maxSurge": "25%", "maxUnavailable": "25%"}
	defaultScaleUp          = map[string]any{
		"stabilizationWindowSeconds": 0.0, "selectPolicy": "Max",
		"policies": []any{scalingPolicy("Pods", 4), scalingPolicy("Percent", 100)},
	}
	defaultScaleDown = map[string]any{"selectPolicy": "Max", "policies": []any{scalingPolicy("Percent", 100)}}
	// assignedWhenEmpty holds the fields the cluster fills in with a value that
	// cannot be told from the design.
	assignedWhenEmpty = []string{"clusterIP", "clusterIPs", "ipFamilies", "ipFamilyPolicy", "nodePort", "healthCheckNodePort", "volumeName"}
	// admittedWhenEmpty holds the fields admission or scheduling fills in on a Pod.
	admittedWhenEmpty = []string{"serviceAccountName", "serviceAccount", "nodeName", "priorityClassName", "priority", "resources", "imagePullPolicy"}
	// storedWhenEmpty holds the fields Kubernetes stores even when they are
	// empty, and whose absence means something else.
	storedWhenEmpty = []string{
		"automountServiceAccountToken", "allowPrivilegeEscalation", "enableServiceLinks", "runAsNonRoot",
		"readOnlyRootFilesystem", "privileged", "hostUsers", "allocateLoadBalancerNodePorts",
		"runAsUser", "runAsGroup", "fsGroup", "tolerationSeconds", "ttlSecondsAfterFinished", "minAvailable", "maxUnavailable",
		"emptyDir", "podSelector", "namespaceSelector", "labelSelector",
	}
	// stringMaps holds the fields whose keys are free-form names. Kubernetes
	// stores their empty values.
	stringMaps = []string{"nodeSelector", "matchLabels", "selector", "labels", "annotations", "volumeAttributes"}
	// quantityMaps holds the fields that map a resource name to a quantity.
	quantityMaps = []string{
		"limits", "requests", "hard", "capacity", "overhead",
		"limits.max", "limits.min", "limits.default", "limits.defaultRequest", "limits.maxLimitRequestRatio",
	}
	// yamlFields holds the custom resource fields a design keeps as YAML text,
	// which a deployment turns into an object.
	yamlFields     = []string{"patch.value", "pluginConfig"}
	quantityFields = []string{
		"emptyDir.sizeLimit", "resourceFieldRef.divisor", "target.value", "target.averageValue", "scaleUp.tolerance", "scaleDown.tolerance",
	}
)

// fieldPath is the position of a field: the text shown in a report, and the
// names of the field and of the two that enclose it. List items have the names
// of their list.
type fieldPath struct {
	text                      string
	grandparent, parent, name string
}

func (p fieldPath) child(name string) fieldPath {
	return fieldPath{text: joinPath(p.text, name), grandparent: p.parent, parent: p.name, name: name}
}

func (p fieldPath) item(key any) fieldPath {
	p.text = fmt.Sprintf("%s[%v]", p.text, key)
	return p
}

func (p fieldPath) in(names []string) bool {
	return slices.Contains(names, p.name) || slices.Contains(names, p.parent+"."+p.name)
}

func (p fieldPath) parentIn(names []string) bool {
	return fieldPath{parent: p.grandparent, name: p.parent}.in(names)
}

// driftComparer collects the differences between one component and its live
// resource. Only fields the design declares are compared, because Kubernetes
// fills in defaults for the rest.
type driftComparer struct {
	kind   string
	fields []fieldDrift
	// builtIn is set for a resource of a built-in API group. The empty values of
	// a custom resource are stored as written.
	builtIn bool
	// admitted is set for a Pod, whose lists and empty fields admission fills in.
	admitted bool
}

func (c *driftComparer) add(path string, design, live any) {
	c.fields = append(c.fields, fieldDrift{Path: path, Design: design, Live: live})
}

// compareComponent compares the manifest Meshery deploys for comp with the
// resource MeshSync recorded.
func compareComponent(comp *component.ComponentDefinition, live *model.KubernetesResource) (driftStatus, string, []fieldDrift, error) {
	// A JSON round trip gives both sides the same types for numbers and lists.
	raw, err := json.Marshal(converter.CreateK8sResourceStructure(comp))
	if err != nil {
		return "", "", nil, err
	}
	var desired map[string]any
	if err := json.Unmarshal(raw, &desired); err != nil {
		return "", "", nil, err
	}
	if live.APIVersion != comp.Component.Version {
		return driftUnknown, fmt.Sprintf("MeshSync recorded this resource as %s, the design uses %s", live.APIVersion, comp.Component.Version), nil, nil
	}

	group := apiGroup(live.APIVersion)
	builtIn := !strings.Contains(group, ".") || slices.Contains(builtInGroups, group)
	c := &driftComparer{kind: live.Kind, builtIn: builtIn, admitted: builtIn && live.Kind == "Pod"}
	c.compareMetadata(desired, live.KubernetesResourceMeta)

	unchecked := undeployedMetadata(comp)
	secret := live.APIVersion == "v1" && live.Kind == "Secret"
	configMap := live.APIVersion == "v1" && live.Kind == "ConfigMap"
	mergeStringData(desired, secret)
	if configMap {
		setEntries(desired, "data")
		setEntries(desired, "binaryData")
	}
	// A controller fills in the data of a service account token.
	if secret && (desired["data"] != nil || live.Type != "kubernetes.io/service-account-token") {
		setEntries(desired, "data")
	}
	for _, key := range sortedKeys(desired) {
		want := desired[key]
		switch key {
		case "apiVersion", "kind", "metadata", "status":
		case "spec":
			// Kubernetes adds finalizers to the spec of a Namespace.
			if builtIn && live.Kind == "Namespace" && isEmptyValue(want) {
				continue
			}
			// MeshSync records an empty spec as {}, and nothing when it saw none.
			var got any
			if live.Spec != nil {
				got = parseJSON(live.Spec.Attribute)
			}
			if want != nil && got == nil && (!builtIn || !isEmptyValue(want)) {
				unchecked = append(unchecked, "spec (not recorded by MeshSync)")
				continue
			}
			c.compareField(fieldPath{text: key, name: key}, want, got)
		case "data", "binaryData":
			text := live.Data
			if key == "binaryData" {
				text = live.BinaryData
			}
			got, _ := parseJSON(text).(map[string]any)
			switch {
			case configMap:
				c.compareData(key, want, got)
			case !secret:
				c.compareField(fieldPath{text: key, name: key}, want, recordedValue(want, text))
			case c.compareSecret(key, want, got):
				unchecked = append(unchecked, key+" (redacted by MeshSync)")
			}
		case "type":
			if secret && want == "" && live.Type != "" {
				want = "Opaque"
			}
			c.compareField(fieldPath{text: key, name: key}, want, recordedValue(want, live.Type))
		case "immutable":
			c.compareField(fieldPath{text: key, name: key}, want, recordedValue(want, live.Immutable))
		default:
			if want != nil {
				unchecked = append(unchecked, key+" (not recorded by MeshSync)")
			}
		}
	}

	reason := ""
	if len(unchecked) > 0 {
		reason = "not checked: " + strings.Join(unchecked, ", ")
	}
	switch {
	case len(c.fields) > 0:
		return driftDrifted, reason, c.fields, nil
	case reason != "":
		return driftUnknown, reason, nil, nil
	}
	return driftInSync, "", nil, nil
}

// undeployedMetadata names the metadata fields the design sets that Meshery
// leaves out when it deploys a component, so that nothing can be compared.
func undeployedMetadata(comp *component.ComponentDefinition) []string {
	var fields []string
	metadata, _ := comp.Configuration["metadata"].(map[string]any)
	for _, key := range sortedKeys(metadata) {
		if slices.Contains([]string{"name", "namespace", "labels", "annotations"}, key) ||
			slices.Contains(serverMetadata, key) || isEmptyValue(metadata[key]) {
			continue
		}
		fields = append(fields, "metadata."+key+" (not deployed by Meshery)")
	}
	return fields
}

func (c *driftComparer) compareMetadata(desired map[string]any, live *model.KubernetesResourceObjectMeta) {
	metadata, _ := desired["metadata"].(map[string]any)
	for _, group := range []struct {
		key  string
		live []*model.KubernetesKeyValue
	}{{"labels", live.Labels}, {"annotations", live.Annotations}} {
		want, _ := metadata[group.key].(map[string]any)
		for _, key := range sortedKeys(want) {
			if slices.Contains(ignoredMetadata, key) || want[key] == nil {
				continue
			}
			path := joinPath("metadata."+group.key, key)
			i := slices.IndexFunc(group.live, func(kv *model.KubernetesKeyValue) bool { return kv.Key == key })
			if i < 0 {
				c.add(path, want[key], nil)
				continue
			}
			// MeshSync stores these values as escaped JSON text.
			got := group.live[i].Value
			if want[key] != got && want[key] != parseJSON(`"`+got+`"`) {
				c.add(path, want[key], got)
			}
		}
	}
}

// setEntries makes an absent map of entries empty, and a null entry an empty
// string, as Kubernetes stores it.
func setEntries(desired map[string]any, key string) {
	entries, _ := desired[key].(map[string]any)
	stored := make(map[string]any, len(entries))
	for name, value := range entries {
		if value == nil {
			value = ""
		}
		stored[name] = value
	}
	desired[key] = stored
}

// compareSecret compares Secret values without reporting them. It returns true
// when MeshSync redacted a value, so that only its key could be checked.
func (c *driftComparer) compareSecret(path string, want any, live map[string]any) (redacted bool) {
	values, _ := want.(map[string]any)
	for _, key := range sortedKeys(values) {
		got, ok := live[key]
		switch {
		case !ok:
			c.add(joinPath(path, key), redactedValue, nil)
		case got == redactedValue:
			redacted = true
		case decodeBase64(values[key]) != decodeBase64(got):
			c.add(joinPath(path, key), redactedValue, redactedValue)
		}
	}
	for _, key := range sortedKeys(live) {
		if _, ok := values[key]; !ok {
			c.add(joinPath(path, key), nil, redactedValue)
		}
	}
	return redacted
}

// compareData compares ConfigMap entries. Kubernetes neither defaults nor adds
// any, so an empty value counts and an entry only the live side has is a change.
func (c *driftComparer) compareData(path string, want any, live map[string]any) {
	values, _ := want.(map[string]any)
	for _, key := range sortedKeys(values) {
		got, ok := live[key]
		same := reflect.DeepEqual(values[key], got)
		if path == "binaryData" {
			same = decodeBase64(values[key]) == decodeBase64(got)
		}
		if !ok || !same {
			c.add(joinPath(path, key), values[key], live[key])
		}
	}
	for _, key := range sortedKeys(live) {
		if _, ok := values[key]; !ok {
			c.add(joinPath(path, key), nil, live[key])
		}
	}
}

func (c *driftComparer) compareField(path fieldPath, want, live any) {
	if want == nil || (c.builtIn && isEmptyValue(want) && c.isEmptyInSync(path, want, live)) {
		return
	}
	switch want := want.(type) {
	case map[string]any:
		got, ok := live.(map[string]any)
		// Without a live map, only the values that matter are reported.
		if (ok && (len(want) > 0 || len(got) == 0)) || (live == nil && c.builtIn && !path.in(storedWhenEmpty)) {
			// Kubernetes omits an empty value, which hides that valueFrom replaced it.
			if c.builtIn && want["value"] == "" && want["valueFrom"] == nil && got["valueFrom"] != nil {
				c.add(path.child("valueFrom").text, nil, got["valueFrom"])
			}
			for _, key := range sortedKeys(want) {
				value := want[key]
				if c.builtIn && value != nil && isEmptyValue(value) && got[key] != nil {
					if expected := c.emptyDefault(path.child(key), want); expected != nil {
						value = expected
					}
				}
				c.compareField(path.child(key), value, got[key])
			}
			return
		}
	case []any:
		if got, ok := live.([]any); ok {
			c.compareList(path, want, got)
			return
		}
	case string:
		if parsed := map[string]any{}; !c.builtIn && path.in(yamlFields) && yaml.Unmarshal([]byte(want), &parsed) == nil {
			c.compareField(path, parsed, live)
			return
		}
		if want == live || c.sameQuantity(path, want, live) {
			return
		}
	default:
		if reflect.DeepEqual(want, live) || c.sameQuantity(path, want, live) {
			return
		}
	}
	c.add(path.text, want, live)
}

// isEmptyInSync reports whether Kubernetes itself turns the empty design value
// into the live one, by omitting it or by filling in a value of its own.
func (c *driftComparer) isEmptyInSync(path fieldPath, want, live any) bool {
	switch {
	case want == "" && path.parentIn(stringMaps):
		return false
	case live == nil:
		return !path.in(storedWhenEmpty)
	}
	return path.in(assignedWhenEmpty) || (c.admitted && path.in(admittedWhenEmpty))
}

// emptyDefault returns what Kubernetes stores for an empty field of parent, or
// nil when it has no default that can be told from the design.
func (c *driftComparer) emptyDefault(path fieldPath, parent map[string]any) any {
	if path.parentIn(stringMaps) {
		return nil
	}
	switch path.name {
	case "imagePullPolicy":
		// Admission can change the policy of a Pod.
		if c.admitted {
			return nil
		}
		image, _ := parent["image"].(string)
		image, _, digested := strings.Cut(image, "@")
		_, tag, tagged := strings.Cut(image[strings.LastIndex(image, "/")+1:], ":")
		if tag == "latest" || (!tagged && !digested) {
			return "Always"
		}
		return "IfNotPresent"
	case "targetPort":
		return parent["port"]
	case "policyTypes":
		if isEmptyValue(parent["egress"]) {
			return []any{"Ingress"}
		}
		return []any{"Ingress", "Egress"}
	case "podReplacementPolicy":
		if parent["podFailurePolicy"] != nil {
			return "Failed"
		}
		return "TerminatingOrFailed"
	}
	update := map[string]any{"partition": 0.0}
	if c.kind == "DaemonSet" {
		update = map[string]any{"maxSurge": 0.0, "maxUnavailable": 1.0}
	}
	switch path.parent + "." + path.name {
	case "spec.updateStrategy":
		return rollingUpdateStrategy(update)
	case "updateStrategy.rollingUpdate":
		return update
	}
	if value, ok := emptyDefaults[path.parent+"."+path.name]; ok {
		return value
	}
	return emptyDefaults[path.name]
}

func rollingUpdateStrategy(update map[string]any) map[string]any {
	return map[string]any{"type": "RollingUpdate", "rollingUpdate": update}
}

func scalingPolicy(policy string, value float64) map[string]any {
	return map[string]any{"type": policy, "value": value, "periodSeconds": 15.0}
}

// compareList pairs items by name when every item has a unique one, as
// containers and environment variables do, and by position otherwise.
func (c *driftComparer) compareList(path fieldPath, want, live []any) {
	wantByName, liveByName := itemsByName(want), itemsByName(live)
	if wantByName != nil && liveByName != nil {
		for _, name := range sortedKeys(wantByName) {
			itemPath := path.item(name)
			if got, ok := liveByName[name]; ok {
				c.compareField(itemPath, wantByName[name], got)
			} else {
				c.add(itemPath.text, wantByName[name], nil)
			}
		}
		for _, name := range sortedKeys(liveByName) {
			if _, ok := wantByName[name]; !ok && !c.admitted {
				c.add(path.item(name).text, nil, liveByName[name])
			}
		}
		if orderMatters(path, want, live) {
			wantOrder, liveOrder := sharedNames(want, liveByName), sharedNames(live, wantByName)
			if !slices.Equal(wantOrder, liveOrder) {
				c.add(path.text+" (order)", wantOrder, liveOrder)
			}
		}
		return
	}
	for i := range max(len(want), len(live)) {
		itemPath := path.item(i)
		switch {
		case i >= len(live):
			c.add(itemPath.text, want[i], nil)
		case i < len(want):
			c.compareField(itemPath, want[i], live[i])
		case !c.admitted:
			c.add(itemPath.text, nil, live[i])
		}
	}
}

// orderMatters reports whether the order of named items changes behavior. Init
// containers run in order, and $(NAME) refers to an earlier variable.
func orderMatters(path fieldPath, lists ...[]any) bool {
	if path.name != "env" {
		return path.name == "initContainers"
	}
	for _, list := range lists {
		for _, item := range list {
			value, _ := item.(map[string]any)["value"].(string)
			if strings.Contains(value, "$(") {
				return true
			}
		}
	}
	return false
}

// sharedNames returns, in order, the names of the items that are also in other.
// All items have a name.
func sharedNames(items []any, other map[string]any) []string {
	names := []string{}
	for _, item := range items {
		name, _ := item.(map[string]any)["name"].(string)
		if _, ok := other[name]; ok {
			names = append(names, name)
		}
	}
	return names
}

func itemsByName(items []any) map[string]any {
	byName := make(map[string]any, len(items))
	for _, item := range items {
		fields, _ := item.(map[string]any)
		name, _ := fields["name"].(string)
		if _, seen := byName[name]; name == "" || seen {
			return nil
		}
		byName[name] = item
	}
	return byName
}

// sameQuantity treats equal resource amounts such as 1000m and 1 as the same.
// It applies only to fields of built-in resources that hold quantities, so that
// ordinary strings are never read as amounts.
func (c *driftComparer) sameQuantity(path fieldPath, want, live any) bool {
	if !c.builtIn || (!path.parentIn(quantityMaps) && !path.in(quantityFields)) {
		return false
	}
	a, errA := resource.ParseQuantity(fmt.Sprint(want))
	b, errB := resource.ParseQuantity(fmt.Sprint(live))
	return errA == nil && errB == nil && a.Cmp(b) == 0
}

// mergeStringData folds stringData into data, as the API server does on write.
func mergeStringData(desired map[string]any, secret bool) {
	if !secret || desired["stringData"] == nil {
		return
	}
	setEntries(desired, "stringData")
	text := desired["stringData"].(map[string]any)
	data, _ := desired["data"].(map[string]any)
	if data == nil {
		data = map[string]any{}
	}
	for key, value := range text {
		data[key] = base64.StdEncoding.EncodeToString([]byte(fmt.Sprint(value)))
	}
	desired["data"] = data
	delete(desired, "stringData")
}

func decodeBase64(value any) string {
	text := fmt.Sprint(value)
	if decoded, err := base64.StdEncoding.DecodeString(text); err == nil {
		return string(decoded)
	}
	return text
}

// isEmptyValue reports the values Kubernetes omits from most fields.
func isEmptyValue(value any) bool {
	switch v := value.(type) {
	case nil:
		return true
	case map[string]any:
		return len(v) == 0
	case []any:
		return len(v) == 0
	}
	return value == "" || value == false || value == float64(0)
}

func parseJSON(text string) any {
	var value any
	if json.Unmarshal([]byte(text), &value) != nil {
		return nil
	}
	return value
}

// recordedValue reads a top-level field as MeshSync records it: a string
// without its quotes, and any other value as JSON.
func recordedValue(want any, text string) any {
	if _, ok := want.(string); ok {
		if value := parseJSON(`"` + text + `"`); value != nil {
			return value
		}
		return text
	}
	if value := parseJSON(text); value != nil || text == "" || text == "null" {
		return value
	}
	return text
}

func joinPath(path, key string) string {
	if strings.ContainsAny(key, "./") {
		return fmt.Sprintf("%s[%s]", path, key)
	}
	return path + "." + key
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}
