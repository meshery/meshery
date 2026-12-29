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
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ghodss/yaml"
	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/pattern/core"
	"github.com/meshery/meshkit/broker"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/meshsync/pkg/model"
	"github.com/meshery/schemas/models/v1beta2/component"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

const (
	driftDesignID    = "a12b3c4d-5e6f-4890-abcd-ef1234567890"
	driftComponentID = "11111111-2222-4333-8444-555555555555"
	driftClusterID   = "99999999-8888-4777-8666-555555555555"
)

// liveResource builds the record MeshSync keeps for a Kubernetes object.
func liveResource(t *testing.T, manifest string) model.KubernetesResource {
	t.Helper()
	object := map[string]any{}
	require.NoError(t, yaml.Unmarshal([]byte(manifest), &object))
	return model.ParseList(unstructured.Unstructured{Object: object}, broker.Add, driftClusterID)
}

func driftDesignFile(kind, version, configuration string) string {
	return `
name: web
schemaVersion: designs.meshery.io/v1beta3
components:
- id: ` + driftComponentID + `
  displayName: web
  component: {kind: ` + kind + `, version: ` + version + `}
  metadata: {isAnnotation: false}
  configuration: ` + configuration
}

func TestCompareComponent(t *testing.T) {
	const deployment = `{spec: {replicas: 2, paused: false, strategy: {type: ""}, template: {spec: {containers: [{name: web, image: "nginx:1.25", args: [a], resources: {limits: {cpu: 1000m}}}]}}}}`
	tests := []struct {
		name, kind, version, configuration, live string
		want                                     driftStatus
		wantFields                               []fieldDrift
		wantReason                               string
	}{
		{
			name: "defaults, equal quantities and Meshery's labels are not drift",
			kind: "Deployment", version: "apps/v1", configuration: deployment,
			live: `{apiVersion: apps/v1, kind: Deployment, metadata: {name: web, namespace: default, labels: {design.meshery.io/id: x}}, spec: {replicas: 2, revisionHistoryLimit: 10, strategy: {type: RollingUpdate}, template: {spec: {dnsPolicy: ClusterFirst, containers: [{name: web, image: "nginx:1.25", args: [a], imagePullPolicy: IfNotPresent, resources: {limits: {cpu: "1"}}}]}}}}`,
			want: driftInSync,
		},
		{
			name: "scaled, new image, extra argument and extra container",
			kind: "Deployment", version: "apps/v1", configuration: deployment,
			live: `{apiVersion: apps/v1, kind: Deployment, metadata: {name: web}, spec: {replicas: 5, template: {spec: {containers: [{name: debug}, {name: web, image: "nginx:1.27", args: [a, b], resources: {limits: {cpu: "2"}}}]}}}}`,
			want: driftDrifted,
			wantFields: []fieldDrift{
				{"spec.replicas", 2.0, 5.0},
				{"spec.template.spec.containers[web].args[1]", nil, "b"},
				{"spec.template.spec.containers[web].image", "nginx:1.25", "nginx:1.27"},
				{"spec.template.spec.containers[web].resources.limits.cpu", "1000m", "2"},
				{"spec.template.spec.containers[debug]", nil, map[string]any{"name": "debug"}},
			},
		},
		{
			name: "volumes that admission adds to a Pod are not drift",
			kind: "Pod", version: "v1", configuration: `{spec: {volumes: [{name: tmp}]}}`,
			live: `{apiVersion: v1, kind: Pod, metadata: {name: web}, spec: {volumes: [{name: tmp}, {name: kube-api-access}]}}`,
			want: driftInSync,
		},
		{
			name: "ConfigMap entries are compared exactly",
			kind: "ConfigMap", version: "v1", configuration: `{data: {cpu: 1000m, empty: "", gone: x, app.conf: same}}`,
			live: `{apiVersion: v1, kind: ConfigMap, metadata: {name: web}, data: {cpu: "1", empty: set, app.conf: same, new: z}}`,
			want: driftDrifted,
			wantFields: []fieldDrift{
				{"data.cpu", "1000m", "1"}, {"data.empty", "", "set"}, {"data.gone", "x", nil}, {"data.new", nil, "z"},
			},
		},
		{
			name: "labels and escaped annotations",
			kind: "Namespace", version: "v1", configuration: `{metadata: {labels: {team: a, app.io/tier: web}, annotations: {note: 'say "hi"', deployment.kubernetes.io/revision: "1"}}}`,
			live: `{apiVersion: v1, kind: Namespace, metadata: {name: web, labels: {team: b}, annotations: {note: 'say "hi"'}}}`,
			want: driftDrifted,
			wantFields: []fieldDrift{
				{"metadata.labels[app.io/tier]", "web", nil}, {"metadata.labels.team", "a", "b"},
			},
		},
		{
			name: "Secret values are compared but never reported",
			kind: "Secret", version: "v1", configuration: `{type: Opaque, stringData: {same: hello, changed: one}, data: {gone: b25l}}`,
			live: `{apiVersion: v1, kind: Secret, type: Opaque, metadata: {name: web}, data: {same: aGVsbG8=, changed: dHdv, new: eA==}}`,
			want: driftDrifted,
			wantFields: []fieldDrift{
				{"data.changed", redactedValue, redactedValue}, {"data.gone", redactedValue, nil}, {"data.new", nil, redactedValue},
			},
		},
		{
			name: "null entries and wrapped base64 are stored in another form",
			kind: "ConfigMap", version: "v1", configuration: `{data: {none: null}, binaryData: {f: "eA==\n"}}`,
			live: `{apiVersion: v1, kind: ConfigMap, metadata: {name: web}, data: {none: ""}, binaryData: {f: eA==}}`,
			want: driftInSync,
		},
		{
			name: "null entries of a Secret are stored as empty",
			kind: "Secret", version: "v1", configuration: `{data: {none: null}, stringData: {text: null}}`,
			live: `{apiVersion: v1, kind: Secret, metadata: {name: web}, data: {none: "", text: ""}}`,
			want: driftInSync,
		},
		{
			name: "a key added to a Secret without data",
			kind: "Secret", version: "v1", configuration: `{type: Opaque}`,
			live:       `{apiVersion: v1, kind: Secret, type: Opaque, metadata: {name: web}, data: {new: eA==}}`,
			want:       driftDrifted,
			wantFields: []fieldDrift{{"data.new", nil, redactedValue}},
		},
		{
			name: "a service account token is filled in by a controller",
			kind: "Secret", version: "v1", configuration: `{type: kubernetes.io/service-account-token}`,
			live: `{apiVersion: v1, kind: Secret, type: kubernetes.io/service-account-token, metadata: {name: web}, data: {token: eA==}}`,
			want: driftInSync,
		},
		{
			name: "the empty status of a volume claim template is filled in",
			kind: "StatefulSet", version: "apps/v1", configuration: `{spec: {volumeClaimTemplates: [{metadata: {name: d}, status: {}}]}}`,
			live: `{apiVersion: apps/v1, kind: StatefulSet, metadata: {name: web}, spec: {volumeClaimTemplates: [{metadata: {name: d}, status: {phase: Pending}}]}}`,
			want: driftInSync,
		},
		{
			name: "YAML text that a deployment turns into an object",
			kind: "WasmPlugin", version: "extensions.istio.io/v1alpha1", configuration: `{spec: {pluginConfig: "a: 1\nb: x"}}`,
			live:       `{apiVersion: extensions.istio.io/v1alpha1, kind: WasmPlugin, metadata: {name: web}, spec: {pluginConfig: {a: 1, b: z}}}`,
			want:       driftDrifted,
			wantFields: []fieldDrift{{"spec.pluginConfig.b", "x", "z"}},
		},
		{
			name: "metadata that Meshery does not deploy is unknown",
			kind: "ConfigMap", version: "v1", configuration: `{metadata: {finalizers: [example.com/hold], generateName: web-, uid: x, creationTimestamp: null, ownerReferences: []}, data: {a: "1"}}`,
			live: `{apiVersion: v1, kind: ConfigMap, metadata: {name: web}, data: {a: "1"}}`,
			want: driftUnknown, wantReason: "metadata.finalizers (not deployed by Meshery), metadata.generateName (not deployed by Meshery)",
		},
		{
			name: "a spec MeshSync did not record is unknown",
			kind: "Deployment", version: "apps/v1", configuration: deployment,
			live: `{apiVersion: apps/v1, kind: Deployment, metadata: {name: web}}`,
			want: driftUnknown, wantReason: "spec (not recorded by MeshSync)",
		},
		{
			name: "a spec recorded as empty is drift",
			kind: "Widget", version: "example.com/v1", configuration: `{spec: {size: 1}}`,
			live:       `{apiVersion: example.com/v1, kind: Widget, metadata: {name: web}, spec: {}}`,
			want:       driftDrifted,
			wantFields: []fieldDrift{{"spec.size", float64(1), nil}},
		},
		{
			name: "init containers and variables that refer to others are ordered",
			kind: "Pod", version: "v1", configuration: `{spec: {initContainers: [{name: a}, {name: b}], containers: [{name: x, env: [{name: A, value: "1"}, {name: B, value: $(A)}]}, {name: z, env: [{name: A, value: "1"}, {name: B, value: "2"}]}]}}`,
			live: `{apiVersion: v1, kind: Pod, metadata: {name: web}, spec: {initContainers: [{name: injected}, {name: b}, {name: a}], containers: [{name: z, env: [{name: B, value: "2"}, {name: A, value: "1"}]}, {name: x, env: [{name: B, value: $(A)}, {name: A, value: "1"}]}]}}`,
			want: driftDrifted,
			wantFields: []fieldDrift{
				{"spec.containers[x].env (order)", []string{"A", "B"}, []string{"B", "A"}},
				{"spec.initContainers (order)", []string{"a", "b"}, []string{"b", "a"}},
			},
		},
		{
			name: "a redacted Secret is unknown",
			kind: "Secret", version: "v1", configuration: `{stringData: {key: hello}}`,
			live: `{apiVersion: v1, kind: Secret, metadata: {name: web}, data: {key: "[REDACTED]"}}`,
			want: driftUnknown, wantReason: "data (redacted by MeshSync)",
		},
		{
			name: "fields MeshSync does not record are unknown",
			kind: "ClusterRole", version: "rbac.authorization.k8s.io/v1", configuration: `{rules: [{verbs: [get]}]}`,
			live: `{apiVersion: rbac.authorization.k8s.io/v1, kind: ClusterRole, metadata: {name: web}, rules: [{verbs: [get]}]}`,
			want: driftUnknown, wantReason: "rules (not recorded by MeshSync)",
		},
		{
			name: "another API version is unknown",
			kind: "HorizontalPodAutoscaler", version: "autoscaling/v2", configuration: `{spec: {maxReplicas: 3}}`,
			live: `{apiVersion: autoscaling/v1, kind: HorizontalPodAutoscaler, metadata: {name: web}, spec: {maxReplicas: 3}}`,
			want: driftUnknown, wantReason: "recorded this resource as autoscaling/v1",
		},
		{
			name: "empty values Kubernetes omits or fills in are not drift",
			kind: "Deployment", version: "apps/v1",
			configuration: `{spec: {paused: false, strategy: {}, template: {metadata: {labels: {protocol: ""}}, spec: {nodeSelector: {gpu: ""}, dnsPolicy: "", securityContext: {}, automountServiceAccountToken: false, volumes: [{name: tmp, emptyDir: {}}], containers: [{name: web, image: nginx, imagePullPolicy: "", resources: {}, env: [{name: FOO, value: ""}], ports: [{containerPort: 80, protocol: ""}], securityContext: {privileged: false, runAsUser: 0}}]}}}}`,
			live:          `{apiVersion: apps/v1, kind: Deployment, metadata: {name: web}, spec: {strategy: {type: RollingUpdate, rollingUpdate: {maxSurge: 25%, maxUnavailable: 25%}}, template: {metadata: {labels: {protocol: ""}}, spec: {nodeSelector: {gpu: ""}, dnsPolicy: ClusterFirst, securityContext: {}, automountServiceAccountToken: false, volumes: [{name: tmp, emptyDir: {}}], containers: [{name: web, image: nginx, imagePullPolicy: Always, resources: {}, env: [{name: FOO}], ports: [{containerPort: 80, protocol: TCP}], securityContext: {privileged: false, runAsUser: 0}}]}}}}`,
			want:          driftInSync,
		},
		{
			name: "empty values that were changed or removed are drift",
			kind: "Deployment", version: "apps/v1",
			configuration: `{spec: {replicas: 0, paused: false, template: {metadata: {labels: {protocol: ""}}, spec: {nodeSelector: {gpu: "", zone: ""}, automountServiceAccountToken: false, volumes: [{name: tmp, emptyDir: {}}], containers: [{name: web, resources: {}, env: [{name: BAR, value: ""}, {name: FOO, value: ""}], securityContext: {allowPrivilegeEscalation: false}}]}}}}`,
			live:          `{apiVersion: apps/v1, kind: Deployment, metadata: {name: web}, spec: {replicas: 1, paused: true, template: {metadata: {labels: {protocol: tcp}}, spec: {nodeSelector: {zone: a}, volumes: [{name: tmp, persistentVolumeClaim: {claimName: c}}], containers: [{name: web, resources: {limits: {cpu: "1"}}, env: [{name: BAR, valueFrom: {fieldRef: {fieldPath: spec.nodeName}}}, {name: FOO, value: bar}], securityContext: {}}]}}}}`,
			want:          driftDrifted,
			wantFields: []fieldDrift{
				{"spec.paused", false, true},
				{"spec.replicas", 0.0, 1.0},
				{"spec.template.metadata.labels.protocol", "", "tcp"},
				{"spec.template.spec.automountServiceAccountToken", false, nil},
				{"spec.template.spec.containers[web].env[BAR].valueFrom", nil, map[string]any{"fieldRef": map[string]any{"fieldPath": "spec.nodeName"}}},
				{"spec.template.spec.containers[web].env[FOO].value", "", "bar"},
				{"spec.template.spec.containers[web].resources", map[string]any{}, map[string]any{"limits": map[string]any{"cpu": "1"}}},
				{"spec.template.spec.containers[web].securityContext.allowPrivilegeEscalation", false, nil},
				{"spec.template.spec.nodeSelector.gpu", "", nil},
				{"spec.template.spec.nodeSelector.zone", "", "a"},
				{"spec.template.spec.volumes[tmp].emptyDir", map[string]any{}, nil},
			},
		},
		{
			name: "empty values that no longer have the default of Kubernetes are drift",
			kind: "Deployment", version: "apps/v1",
			configuration: `{spec: {strategy: {type: ""}, template: {spec: {dnsPolicy: "", containers: [{name: web, image: "reg:5000/web:1", imagePullPolicy: "", livenessProbe: {timeoutSeconds: 0, httpGet: {path: "", scheme: ""}}}]}}}}`,
			live:          `{apiVersion: apps/v1, kind: Deployment, metadata: {name: web}, spec: {strategy: {type: Recreate}, template: {spec: {dnsPolicy: Default, containers: [{name: web, image: "reg:5000/web:1", imagePullPolicy: Always, livenessProbe: {timeoutSeconds: 5, httpGet: {path: /, scheme: HTTP}}}]}}}}`,
			want:          driftDrifted,
			wantFields: []fieldDrift{
				{"spec.strategy.type", "RollingUpdate", "Recreate"},
				{"spec.template.spec.containers[web].imagePullPolicy", "IfNotPresent", "Always"},
				{"spec.template.spec.containers[web].livenessProbe.timeoutSeconds", 1.0, 5.0},
				{"spec.template.spec.dnsPolicy", "ClusterFirst", "Default"},
			},
		},
		{
			name: "an empty update strategy has the defaults of its kind",
			kind: "DaemonSet", version: "apps/v1", configuration: `{spec: {updateStrategy: {}}}`,
			live: `{apiVersion: apps/v1, kind: DaemonSet, metadata: {name: web}, spec: {updateStrategy: {type: RollingUpdate, rollingUpdate: {maxSurge: 0, maxUnavailable: 3}}}}`,
			want: driftDrifted, wantFields: []fieldDrift{{"spec.updateStrategy.rollingUpdate.maxUnavailable", 1.0, 3.0}},
		},
		{
			name: "defaults that depend on another field, and values the cluster assigns",
			kind: "Service", version: "v1", configuration: `{spec: {type: "", clusterIP: "", ports: [{name: a, port: 80, targetPort: 0}, {name: b, port: 81, targetPort: 0, nodePort: 0}]}}`,
			live: `{apiVersion: v1, kind: Service, metadata: {name: web}, spec: {type: NodePort, clusterIP: 10.0.0.1, ports: [{name: a, port: 80, targetPort: 80}, {name: b, port: 81, targetPort: 9, nodePort: 30000}]}}`,
			want: driftDrifted, wantFields: []fieldDrift{{"spec.ports[b].targetPort", 81.0, 9.0}, {"spec.type", "ClusterIP", "NodePort"}},
		},
		{
			name: "the default policy types follow the egress rules",
			kind: "NetworkPolicy", version: "networking.k8s.io/v1", configuration: `{spec: {policyTypes: [], egress: [{}]}}`,
			live: `{apiVersion: networking.k8s.io/v1, kind: NetworkPolicy, metadata: {name: web}, spec: {policyTypes: [Ingress, Egress], egress: [{}]}}`,
			want: driftInSync,
		},
		{
			name: "the default metrics and scaling rules of an autoscaler",
			kind: "HorizontalPodAutoscaler", version: "autoscaling/v2", configuration: `{spec: {metrics: [], behavior: {scaleUp: {}, scaleDown: {}}}}`,
			live: `{apiVersion: autoscaling/v2, kind: HorizontalPodAutoscaler, metadata: {name: web}, spec: {metrics: [{type: Resource, resource: {name: cpu, target: {type: Utilization, averageUtilization: 80}}}], behavior: {scaleUp: {stabilizationWindowSeconds: 0, selectPolicy: Max, policies: [{type: Pods, value: 4, periodSeconds: 15}, {type: Percent, value: 100, periodSeconds: 15}]}, scaleDown: {selectPolicy: Disabled, policies: [{type: Percent, value: 100, periodSeconds: 15}]}}}}`,
			want: driftDrifted, wantFields: []fieldDrift{{"spec.behavior.scaleDown.selectPolicy", "Max", "Disabled"}},
		},
		{
			name: "the default type of a Secret",
			kind: "Secret", version: "v1", configuration: `{type: "", data: {a: eA==}}`,
			live: `{apiVersion: v1, kind: Secret, type: Opaque, metadata: {name: web}, data: {a: eA==}}`,
			want: driftInSync,
		},
		{
			name: "admission can change the pull policy of a Pod",
			kind: "Pod", version: "v1", configuration: `{spec: {containers: [{name: web, image: "nginx:1", imagePullPolicy: ""}]}}`,
			live: `{apiVersion: v1, kind: Pod, metadata: {name: web}, spec: {containers: [{name: web, image: "nginx:1", imagePullPolicy: Always}]}}`,
			want: driftInSync,
		},
		{
			name: "a custom resource field named like a quantity is compared as text",
			kind: "EnvironmentConfig", version: "apiextensions.crossplane.io/v1beta1", configuration: `{data: {limits: {label: 1000m}}}`,
			live: `{apiVersion: apiextensions.crossplane.io/v1beta1, kind: EnvironmentConfig, metadata: {name: web}, data: {limits: {label: "1"}}}`,
			want: driftDrifted, wantFields: []fieldDrift{{"data.limits.label", "1000m", "1"}},
		},
		{
			name: "an empty field MeshSync does not record is unknown",
			kind: "ServiceAccount", version: "v1", configuration: `{automountServiceAccountToken: false}`,
			live: `{apiVersion: v1, kind: ServiceAccount, metadata: {name: web}}`,
			want: driftUnknown, wantReason: "automountServiceAccountToken (not recorded by MeshSync)",
		},
		{
			name: "equal quantities below dotted resource names and other parents",
			kind: "Pod", version: "v1",
			configuration: `{spec: {overhead: {cpu: 1000m}, containers: [{name: web, resources: {limits: {nvidia.com/gpu: 1}}, env: [{name: CPU, valueFrom: {resourceFieldRef: {resource: limits.cpu, divisor: 1000m}}}]}]}}`,
			live:          `{apiVersion: v1, kind: Pod, metadata: {name: web}, spec: {overhead: {cpu: "1"}, containers: [{name: web, resources: {limits: {nvidia.com/gpu: "1"}}, env: [{name: CPU, valueFrom: {resourceFieldRef: {resource: limits.cpu, divisor: "1"}}}]}]}}`,
			want:          driftInSync,
		},
		{
			name: "equal quantities in a LimitRange",
			kind: "LimitRange", version: "v1", configuration: `{spec: {limits: [{type: Container, max: {cpu: 1000m}, default: {memory: 1024Mi}}]}}`,
			live: `{apiVersion: v1, kind: LimitRange, metadata: {name: web}, spec: {limits: [{type: Container, max: {cpu: "1"}, default: {memory: 1Gi}}]}}`,
			want: driftInSync,
		},
		{
			name: "equal quantities in a HorizontalPodAutoscaler",
			kind: "HorizontalPodAutoscaler", version: "autoscaling/v2", configuration: `{spec: {metrics: [{type: External, external: {target: {type: Value, value: 1000m}}}]}}`,
			live: `{apiVersion: autoscaling/v2, kind: HorizontalPodAutoscaler, metadata: {name: web}, spec: {metrics: [{type: External, external: {target: {type: Value, value: "1"}}}]}}`,
			want: driftInSync,
		},
		{
			name: "strings that look like quantities are compared as text",
			kind: "Pod", version: "v1", configuration: `{spec: {nodeSelector: {limits: 1000m}, containers: [{name: limits, env: [{name: requests, value: 1000m}]}]}}`,
			live: `{apiVersion: v1, kind: Pod, metadata: {name: web}, spec: {nodeSelector: {limits: "1"}, containers: [{name: limits, env: [{name: requests, value: "1"}]}]}}`,
			want: driftDrifted,
			wantFields: []fieldDrift{
				{"spec.containers[limits].env[requests].value", "1000m", "1"}, {"spec.nodeSelector.limits", "1000m", "1"},
			},
		},
		{
			name: "ConfigMap entries added to the map the design does not set",
			kind: "ConfigMap", version: "v1", configuration: `{data: {a: x}}`,
			live: `{apiVersion: v1, kind: ConfigMap, metadata: {name: web}, data: {a: x}, binaryData: {b: eA==}}`,
			want: driftDrifted, wantFields: []fieldDrift{{"binaryData.b", nil, "eA=="}},
		},
		{
			name: "entries added to a ConfigMap the design leaves empty",
			kind: "ConfigMap", version: "v1", configuration: `{}`,
			live: `{apiVersion: v1, kind: ConfigMap, metadata: {name: web}, data: {a: x}}`,
			want: driftDrifted, wantFields: []fieldDrift{{"data.a", nil, "x"}},
		},
		{
			name: "an empty custom resource spec that was filled in",
			kind: "AuthorizationPolicy", version: "security.istio.io/v1", configuration: `{spec: {}}`,
			live:       `{apiVersion: security.istio.io/v1, kind: AuthorizationPolicy, metadata: {name: web}, spec: {action: ALLOW, rules: [{}]}}`,
			want:       driftDrifted,
			wantFields: []fieldDrift{{"spec", map[string]any{}, map[string]any{"action": "ALLOW", "rules": []any{map[string]any{}}}}},
		},
		{
			name: "an empty custom resource field that was replaced",
			kind: "Issuer", version: "cert-manager.io/v1", configuration: `{spec: {selfSigned: {}}}`,
			live: `{apiVersion: cert-manager.io/v1, kind: Issuer, metadata: {name: web}, spec: {ca: {secretName: x}}}`,
			want: driftDrifted, wantFields: []fieldDrift{{"spec.selfSigned", map[string]any{}, nil}},
		},
		{
			name: "empty values in a removed parent and a built-in field name, in a custom group ending in k8s.io",
			kind: "Gateway", version: "gateway.networking.k8s.io/v1", configuration: `{spec: {protocol: "", infrastructure: {labels: {}}}}`,
			live: `{apiVersion: gateway.networking.k8s.io/v1, kind: Gateway, metadata: {name: web}, spec: {protocol: TCP}}`,
			want: driftDrifted,
			wantFields: []fieldDrift{
				{"spec.infrastructure", map[string]any{"labels": map[string]any{}}, nil}, {"spec.protocol", "", "TCP"},
			},
		},
		{
			name: "an untouched custom resource with empty values",
			kind: "Example", version: "example.com/v1", configuration: `{spec: {none: null, text: "", flag: false, count: 0, object: {}, list: [], items: [{}]}}`,
			live: `{apiVersion: example.com/v1, kind: Example, metadata: {name: web}, spec: {text: "", flag: false, count: 0, object: {}, list: [], items: [{}], defaulted: x}}`,
			want: driftInSync,
		},
		{
			name: "an untouched custom resource with top-level fields of other types than a ConfigMap has",
			kind: "EnvironmentConfig", version: "apiextensions.crossplane.io/v1beta1", configuration: `{data: {network: {cidr: x, zones: [a]}}, binaryData: [1, {a: b}], type: {name: t}, immutable: "123"}`,
			live: `{apiVersion: apiextensions.crossplane.io/v1beta1, kind: EnvironmentConfig, metadata: {name: web}, data: {network: {cidr: x, zones: [a]}, added: y}, binaryData: [1, {a: b}], type: {name: t}, immutable: "123"}`,
			want: driftInSync,
		},
		{
			name: "changed nested and plain top-level fields of a custom resource",
			kind: "EnvironmentConfig", version: "apiextensions.crossplane.io/v1beta1", configuration: `{data: {network: {cidr: x, zones: [a]}}, binaryData: [1], type: {name: t}}`,
			live: `{apiVersion: apiextensions.crossplane.io/v1beta1, kind: EnvironmentConfig, metadata: {name: web}, data: {network: {cidr: z, zones: [a]}}, binaryData: [2], type: plain}`,
			want: driftDrifted,
			wantFields: []fieldDrift{
				{"binaryData[0]", 1.0, 2.0}, {"data.network.cidr", "x", "z"}, {"type", map[string]any{"name": "t"}, "plain"},
			},
		},
		{
			name: "a ConfigMap of another API group has no ConfigMap rules",
			kind: "ConfigMap", version: "example.com/v1", configuration: `{data: 'say "hi"'}`,
			live: `{apiVersion: example.com/v1, kind: ConfigMap, metadata: {name: web}, data: 'say "hi"', binaryData: {added: x}}`,
			want: driftInSync,
		},
		{
			name: "finalizers that Kubernetes adds to a Namespace are not drift",
			kind: "Namespace", version: "v1", configuration: `{spec: {}}`,
			live: `{apiVersion: v1, kind: Namespace, metadata: {name: web}, spec: {finalizers: [kubernetes]}}`,
			want: driftInSync,
		},
		{
			name: "an environment variable with an empty value and a source",
			kind: "Pod", version: "v1", configuration: `{spec: {containers: [{name: web, env: [{name: FOO, value: "", valueFrom: {fieldRef: {fieldPath: spec.nodeName}}}]}]}}`,
			live: `{apiVersion: v1, kind: Pod, metadata: {name: web}, spec: {containers: [{name: web, env: [{name: FOO, valueFrom: {fieldRef: {fieldPath: spec.nodeName}}}]}]}}`,
			want: driftInSync,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			file, err := core.NewPatternFile([]byte(driftDesignFile(tt.kind, tt.version, tt.configuration)))
			require.NoError(t, err)
			live := liveResource(t, tt.live)

			status, reason, fields, err := compareComponent(file.Components[0], &live)
			require.NoError(t, err)
			assert.Equal(t, tt.want, status)
			assert.Equal(t, tt.wantFields, fields)
			assert.Contains(t, reason, tt.wantReason)
		})
	}
}

// mockDriftServer answers the requests of the drift command. It lists one
// context for each of clusterIDs, and the manifests MeshSync recorded.
func mockDriftServer(t *testing.T, base, patternFile string, clusterIDs []string, manifests func(clusterID string, query url.Values) []string) {
	t.Helper()
	respond := func(path string, handler func(url.Values) any) {
		httpmock.RegisterResponder(http.MethodGet, base+path, func(req *http.Request) (*http.Response, error) {
			return httpmock.NewJsonResponse(http.StatusOK, handler(req.URL.Query()))
		})
	}
	saved := map[string]any{"id": driftDesignID, "name": "web", "patternFile": patternFile}
	respond("/api/pattern", func(url.Values) any {
		return map[string]any{"totalCount": 1, "patterns": []any{saved}}
	})
	respond("/api/pattern/"+driftDesignID, func(url.Values) any { return saved })
	respond("/api/system/kubernetes/contexts", func(url.Values) any {
		contexts := []any{}
		for _, id := range clusterIDs {
			contexts = append(contexts, map[string]any{"name": "kind-" + id[:1], "kubernetesServerId": id})
		}
		return map[string]any{"totalCount": len(contexts), "contexts": contexts}
	})
	respond("/api/system/meshsync/resources", func(query url.Values) any {
		var ids []string
		require.NoError(t, json.Unmarshal([]byte(query.Get("clusterIds")), &ids))
		require.Len(t, ids, 1)
		if label := query.Get("label"); label != "" {
			assert.Equal(t, "design.meshery.io/id="+driftDesignID, label)
		}
		response := models.MeshSyncResourcesAPIResponse{}
		for _, manifest := range manifests(ids[0], query) {
			response.Resources = append(response.Resources, liveResource(t, manifest))
		}
		response.TotalCount = int64(len(response.Resources))
		return response
	})
}

func TestDesignDrift(t *testing.T) {
	const (
		stamped   = `metadata: {name: web, namespace: default, labels: {design.meshery.io/id: ` + driftDesignID + `}, annotations: {component.meshery.io/id: ` + driftComponentID + `}}`
		inSync    = `{apiVersion: v1, kind: ConfigMap, ` + stamped + `, data: {a: "1"}}`
		changed   = `{apiVersion: v1, kind: ConfigMap, ` + stamped + `, data: {a: "2"}}`
		unlabeled = `{apiVersion: v1, kind: ConfigMap, metadata: {name: web, namespace: default}, data: {a: "1"}}`
		// Another resource of the design, so that the cluster counts as deployed to.
		other           = `{apiVersion: v1, kind: Service, metadata: {name: other, namespace: default}}`
		otherGroup      = `{apiVersion: example.com/v1, kind: ConfigMap, metadata: {name: web, namespace: default}, data: {a: "2"}}`
		otherVersion    = `{apiVersion: v2, kind: ConfigMap, metadata: {name: web, namespace: default}, data: {a: "1"}}`
		wrongPlace      = `{apiVersion: v1, kind: ConfigMap, metadata: {name: web, namespace: staging, annotations: {component.meshery.io/id: ` + driftComponentID + `}}, data: {a: "1"}}`
		sameKind        = `{apiVersion: v1, kind: ConfigMap, metadata: {name: another, namespace: default}}`
		namespaceItself = `{apiVersion: v1, kind: Namespace, metadata: {name: default}}`
		otherDesign     = `{apiVersion: v1, kind: ConfigMap, metadata: {name: web, namespace: default, labels: {design.meshery.io/id: other}}, data: {a: "1"}}`
		withReference   = `
- displayName: ignored
  status: ignored
  component: {kind: Service, version: v1}
- displayName: note
  metadata: {isAnnotation: true}
  component: {kind: Note, version: v1}
  configuration: {value: "1"}
- id: ` + driftComponentID + `
  displayName: web
  component: {kind: ConfigMap, version: v1}
  metadata: {isAnnotation: false}
  configuration: {data: {a: "$(#ref.components.1.configuration.value)"}}`
	)
	tests := []struct {
		name        string
		args        []string
		components  string   // replaces the components of the design
		labeled     []string // returned for the design's label
		named       []string // returned for the name search
		sameKind    []string // resources of the kind in the cluster
		inNamespace []string // resources of any kind in the namespace
		wantStatus  driftStatus
		wantErrCode string
		wantErrText string
	}{
		{name: "in sync", labeled: []string{inSync}, wantStatus: driftInSync},
		{name: "changed", labeled: []string{changed}, wantStatus: driftDrifted, wantErrCode: ErrDesignDriftCode, wantErrText: "1 drifted, 0 missing, 0 unknown"},
		{name: "found by name without its labels", labeled: []string{other}, named: []string{otherGroup, unlabeled}, wantStatus: driftInSync},
		{name: "same name in other API groups and versions", labeled: []string{otherGroup, otherVersion, inSync}, wantStatus: driftInSync},
		{name: "only another version", labeled: []string{otherVersion}, wantStatus: driftUnknown, wantErrCode: ErrDesignDriftCode, wantErrText: "1 unknown"},
		{name: "references are resolved", components: withReference, labeled: []string{inSync}, wantStatus: driftInSync},
		{name: "unresolvable reference", components: strings.Replace(withReference, "components.1", "components.9", 1), wantErrCode: ErrParseDesignFileCode, wantErrText: "components.9"},
		{name: "deleted", labeled: []string{other}, sameKind: []string{sameKind}, wantStatus: driftMissing, wantErrCode: ErrDesignDriftCode, wantErrText: "0 drifted, 1 missing"},
		{name: "only in another namespace", labeled: []string{wrongPlace}, sameKind: []string{wrongPlace}, inNamespace: []string{other}, wantStatus: driftMissing, wantErrCode: ErrDesignDriftCode, wantErrText: "1 missing"},
		{name: "namespace never seen", labeled: []string{wrongPlace}, sameKind: []string{wrongPlace}, inNamespace: []string{namespaceItself}, wantStatus: driftUnknown, wantErrCode: ErrDesignDriftCode, wantErrText: "1 unknown"},
		{name: "replaced by another design", labeled: []string{other}, named: []string{otherDesign}, wantStatus: driftMissing, wantErrCode: ErrDesignDriftCode, wantErrText: "1 missing"},
		{name: "format in another case", args: []string{"drift", "web", "-o", "JSON"}, labeled: []string{inSync}, wantStatus: driftInSync},
		{name: "kind never seen", labeled: []string{other}, sameKind: []string{otherGroup}, wantStatus: driftUnknown, wantErrCode: ErrDesignDriftCode, wantErrText: "1 unknown"},
		{name: "not deployed", wantErrCode: ErrDesignNotDeployedCode, wantErrText: "any connected cluster: web"},
		{name: "no argument", args: []string{"drift"}, wantErrCode: utils.ErrInvalidArgumentCode, wantErrText: "exactly one design"},
		{name: "bad format", args: []string{"drift", "web", "-o", "xml"}, wantErrText: "xml"},
	}

	_ = utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	base := utils.NewTestHelper(t).BaseURL

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer utils.ResetCommandFlags(DesignCmd, t)
			utils.TokenFlag = utils.GetToken(t)
			httpmock.Reset()

			patternFile := driftDesignFile("ConfigMap", "v1", `{data: {a: "1"}}`)
			if tt.components != "" {
				patternFile = "name: web\nschemaVersion: designs.meshery.io/v1beta3\ncomponents:" + tt.components
			}
			mockDriftServer(t, base, patternFile, []string{driftClusterID, driftClusterID}, func(_ string, query url.Values) []string {
				switch {
				case query.Get("label") != "":
					return tt.labeled
				case query.Get("search") != "":
					return tt.named
				case query.Get("namespace") != "":
					return tt.inNamespace
				}
				return tt.sameKind
			})

			args := tt.args
			if args == nil {
				args = []string{"drift", "web", "-o", "json"}
			}
			buf := utils.SetupMeshkitLoggerTesting(t, false)
			DesignCmd.SetArgs(args)
			DesignCmd.SetOut(buf)
			err := DesignCmd.Execute()

			if tt.wantErrText != "" {
				require.ErrorContains(t, err, tt.wantErrText)
				if tt.wantErrCode != "" {
					assert.Equal(t, tt.wantErrCode, meshkiterrors.GetCode(err))
				}
			} else {
				require.NoError(t, err)
			}
			if tt.wantStatus == "" {
				return
			}
			var report designDrift
			require.NoError(t, json.NewDecoder(buf).Decode(&report))
			require.Len(t, report.Clusters, 1)
			require.Len(t, report.Clusters[0].Components, 1)
			assert.Equal(t, tt.wantStatus, report.Clusters[0].Components[0].Status)
			assert.NotEmpty(t, driftRows(report))
		})
	}
}

func TestDesignDriftAcrossClusters(t *testing.T) {
	const (
		otherCluster = "77777777-8888-4777-8666-555555555555"
		emptyCluster = "55555555-8888-4777-8666-555555555555"
		changed      = `{apiVersion: v1, kind: ConfigMap, metadata: {name: web, namespace: default}, data: {a: "2"}}`
		service      = `{apiVersion: v1, kind: Service, metadata: {name: svc, namespace: default}}`
		sameKind     = `{apiVersion: v1, kind: ConfigMap, metadata: {name: another, namespace: default}}`
		components   = `
- displayName: web
  component: {kind: ConfigMap, version: v1}
  metadata: {isAnnotation: false}
  configuration: {data: {a: "1"}}
- displayName: gone
  component: {kind: ConfigMap, version: v1}
  metadata: {isAnnotation: false}
  configuration: {data: {a: "1"}}`
	)
	_ = utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	base := utils.NewTestHelper(t).BaseURL

	// The root command turns the usage text off too.
	silenceUsage := driftCmd.SilenceUsage
	driftCmd.SilenceUsage = true
	defer func() { driftCmd.SilenceUsage = silenceUsage }()

	// The first cluster has a changed and a missing component. In the second one
	// MeshSync has no ConfigMap at all, and the third has nothing of the design.
	want := [][]string{
		{"kind-9", "ConfigMap/web (default)", "drifted", "data.a", "1", "2"},
		{"kind-9", "ConfigMap/gone (default)", "missing", "", "", ""},
		{"kind-7", "ConfigMap/web (default)", "unknown", "MeshSync has no v1 ConfigMap in this cluster: it was deleted, or MeshSync does not watch this kind", "", ""},
		{"kind-7", "ConfigMap/gone (default)", "unknown", "MeshSync has no v1 ConfigMap in this cluster: it was deleted, or MeshSync does not watch this kind", "", ""},
	}
	for _, format := range []string{"json", "yaml", "Table"} {
		t.Run(format, func(t *testing.T) {
			defer utils.ResetCommandFlags(DesignCmd, t)
			utils.TokenFlag = utils.GetToken(t)
			httpmock.Reset()

			kindQueries := map[string]int{}
			mockDriftServer(t, base, "name: web\nschemaVersion: designs.meshery.io/v1beta3\ncomponents:"+components,
				[]string{driftClusterID, otherCluster, emptyCluster}, func(clusterID string, query url.Values) []string {
					switch {
					case clusterID == emptyCluster:
						assert.NotEmpty(t, query.Get("label"), "a cluster without the design is skipped")
						return nil
					case query.Get("label") != "" && clusterID == driftClusterID:
						return []string{changed}
					case query.Get("label") != "":
						return []string{service}
					case query.Get("search") != "":
						return nil
					}
					kindQueries[clusterID]++
					assert.Empty(t, query.Get("spec"), "only the existence of the kind matters")
					if clusterID == driftClusterID {
						return []string{changed, sameKind}
					}
					return nil
				})

			buf := utils.SetupMeshkitLoggerTesting(t, false)
			DesignCmd.SetArgs([]string{"drift", "web", "-o", format})
			DesignCmd.SetOut(buf)
			err := DesignCmd.Execute()

			require.ErrorContains(t, err, "1 drifted, 1 missing, 2 unknown")
			assert.Equal(t, map[string]int{driftClusterID: 1, otherCluster: 1}, kindQueries, "each kind is listed once for each cluster")
			if format == "Table" {
				var printed [][]string
				for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
					cells := regexp.MustCompile(` {2,}`).Split(strings.TrimSpace(line), -1)
					if strings.HasPrefix(line, " ") { // the rest of a wrapped cell
						last := printed[len(printed)-1]
						last[len(last)-1] += " " + cells[0]
						continue
					}
					printed = append(printed, cells)
				}
				rows := [][]string{{"CLUSTER", "COMPONENT", "STATUS", "FIELD", "DESIGN", "LIVE"}}
				for _, row := range want {
					rows = append(rows, slices.DeleteFunc(slices.Clone(row), func(cell string) bool { return cell == "" }))
				}
				assert.Equal(t, rows, printed)
				return
			}
			var report designDrift
			require.NoError(t, yaml.Unmarshal(buf.Bytes(), &report))
			assert.Equal(t, driftDrifted, report.Status, "drifted outranks unknown")
			assert.Equal(t, want, driftRows(report))
		})
	}
}

func TestDriftRowsShowReasonBesideFields(t *testing.T) {
	rows := driftRows(designDrift{Clusters: []clusterDrift{{Name: "kind", Components: []componentDrift{{
		Kind: "ClusterRole", Name: "web", Status: driftDrifted, Reason: "not checked: rules",
		Fields: []fieldDrift{{"metadata.labels.team", "a", "b"}},
	}}}}})
	assert.Equal(t, [][]string{
		{"kind", "ClusterRole/web", "drifted", "not checked: rules", "", ""},
		{"kind", "ClusterRole/web", "drifted", "metadata.labels.team", "a", "b"},
	}, rows)
}

func TestDriftValueKeepsQuotes(t *testing.T) {
	assert.Equal(t, `say \"hi\"`, driftValue(`say "hi"`))
}

func TestDesignDriftNamespaceOfClusterScopedComponent(t *testing.T) {
	comp := &component.ComponentDefinition{DisplayName: "web"}
	comp.Component.Kind, comp.Component.Version = "ClusterRole", "rbac.authorization.k8s.io/v1"
	role := func(name, labels string) model.KubernetesResource {
		return liveResource(t, `{apiVersion: rbac.authorization.k8s.io/v1, kind: ClusterRole, metadata: {name: `+name+`, labels: {`+labels+`}}}`)
	}
	for name, inventory := range map[string]*clusterInventory{
		"belongs to another design": {deployed: []model.KubernetesResource{role("web", "design.meshery.io/id: other")}},
		"deleted":                   {kinds: map[string][]model.KubernetesResource{"ClusterRole": {role("another", "")}}},
	} {
		t.Run(name, func(t *testing.T) {
			_ = utils.InitTestEnvironment(t)
			defer utils.StopMockery(t)
			utils.TokenFlag = utils.GetToken(t)
			mockDriftServer(t, utils.NewTestHelper(t).BaseURL, "", nil, func(string, url.Values) []string { return nil })

			inventory.clusterID, inventory.designID = driftClusterID, driftDesignID
			result, err := inventory.checkComponent(comp)
			require.NoError(t, err)
			assert.Equal(t, driftMissing, result.Status)
			assert.Empty(t, result.Namespace)
		})
	}
}

// Meshery updates a context whenever it is used, which must not move it to
// another page while the pages are read.
func TestFetchKubernetesContextsAcrossPages(t *testing.T) {
	_ = utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	utils.TokenFlag = utils.GetToken(t)

	type context struct {
		Name    string `json:"name"`
		updated int
	}
	total := driftContextPageSize + 1
	var contexts []context // in the order they were created
	for i := range total {
		contexts = append(contexts, context{Name: strconv.Itoa(i), updated: i})
	}
	httpmock.RegisterResponder(http.MethodGet, utils.NewTestHelper(t).BaseURL+"/api/system/kubernetes/contexts", func(req *http.Request) (*http.Response, error) {
		sorted := slices.Clone(contexts)
		if req.URL.Query().Get("order") != "created_at asc" {
			slices.SortFunc(sorted, func(a, b context) int { return b.updated - a.updated })
		}
		page, err := strconv.Atoi(req.URL.Query().Get("page"))
		require.NoError(t, err)
		start := min(page*driftContextPageSize, total)
		// The oldest and the newest context are used after each request.
		contexts[0].updated, contexts[total-1].updated = total+page, total+page
		return httpmock.NewJsonResponse(http.StatusOK, map[string]any{
			"totalCount": total, "contexts": sorted[start:min(start+driftContextPageSize, total)],
		})
	})

	fetched, err := fetchKubernetesContexts()
	require.NoError(t, err)
	names := map[string]bool{}
	for _, c := range fetched {
		names[c.Name] = true
	}
	assert.Len(t, names, total)
}
