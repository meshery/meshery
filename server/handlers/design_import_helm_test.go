package handlers

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"maps"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/meshery/schemas/models/v1beta2/component"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
	"helm.sh/helm/v3/pkg/chart/loader"
)

// packageHelmChart builds a chart archive from files keyed by their path in the chart.
func packageHelmChart(t *testing.T, files map[string]string) []byte {
	t.Helper()

	var archive bytes.Buffer
	gz := gzip.NewWriter(&archive)
	tw := tar.NewWriter(gz)
	for name, content := range files {
		require.NoError(t, tw.WriteHeader(&tar.Header{Name: "shop/" + name, Mode: 0o600, Size: int64(len(content))}))
		_, err := tw.Write([]byte(content))
		require.NoError(t, err)
	}
	require.NoError(t, tw.Close())
	require.NoError(t, gz.Close())

	return archive.Bytes()
}

func deploymentTemplate(name, image string) string {
	return fmt.Sprintf(`---
apiVersion: apps/v1
kind: Deployment
metadata: {name: %[1]s}
spec:
  selector: {matchLabels: {app: %[1]s}}
  template:
    metadata: {labels: {app: %[1]s}}
    spec:
      containers:
        - {name: app, image: "%[2]s"}
`, name, image)
}

// listTemplate wraps the items in a Kubernetes List.
func listTemplate(items ...string) string {
	list := "---\napiVersion: v1\nkind: List\nitems:\n"
	for _, item := range items {
		if strings.HasPrefix(item, "{{") {
			list += item + "\n"
			continue
		}
		item = strings.TrimSuffix(strings.TrimPrefix(item, "---\n"), "\n")
		list += "  - " + strings.ReplaceAll(item, "\n", "\n    ") + "\n"
	}
	return list
}

func TestConvertFileToDesign_HelmDisabledResources(t *testing.T) {
	api := deploymentTemplate("api", "api:1")
	worker := deploymentTemplate("worker", "worker:1")
	workerIfEnabled := "{{- if .Values.worker.enabled }}\n" + worker + "{{- end }}\n"
	workerWithSettings := func(name, key string) string {
		return fmt.Sprintf(`{{ if .Values.%[1]s.enabled }}
---
apiVersion: v1
kind: ConfigMap
metadata: {name: settings}
data: {%[2]s: "on"}
---
apiVersion: apps/v1
kind: Deployment
metadata: {name: %[1]s}
spec:
  selector: {matchLabels: {app: %[1]s}}
  template:
    metadata: {labels: {app: %[1]s}}
    spec:
      containers:
      - name: app
        image: %[1]s:1
        env:
        - name: MODE
          valueFrom:
            configMapKeyRef: {name: settings, key: %[2]s}
{{ end }}
`, name, key)
	}

	cacheDependency := func(attributes string) map[string]string {
		return map[string]string{
			"Chart.yaml": "apiVersion: v2\nname: shop\nversion: 0.1.0\ndependencies:\n" +
				"  - name: cache\n    version: 0.1.0\n    " + attributes + "\n",
			"charts/cache/Chart.yaml":           "apiVersion: v2\nname: cache\nversion: 0.1.0\n",
			"charts/cache/templates/cache.yaml": deploymentTemplate("cache", "cache:1"),
		}
	}
	withCache := map[string]component.ComponentDefinitionStatus{"api": component.Enabled, "cache": component.Ignored}
	apiOnly := map[string]component.ComponentDefinitionStatus{"api": component.Enabled}
	both := map[string]component.ComponentDefinitionStatus{"api": component.Enabled, "worker": component.Ignored}
	const workerOff = "worker:\n  enabled: false\n"
	const unknown = "---\napiVersion: example.com/v1\nkind: ShopWorker\nmetadata: {name: other}\n"
	annotated := func(image string) string {
		return strings.Replace(deploymentTemplate("api", image), "metadata: {name: api}",
			"metadata: {name: api, annotations: {token: \"{{ randAlphaNum 20 }}\"}}", 1)
	}

	afterSwitch := func(before, after string) string {
		return "{{ if .Values.worker.enabled }}\n" + after + worker + "{{ else }}\n" + before + "{{ end }}\n"
	}
	defaultAPI := strings.Replace(api, "name: api", "name: api, namespace: default", 1)
	// The worker and a List with the given fields share one setting.
	optionalList := func(fields string) string {
		return api + "{{ if .Values.worker.enabled }}\n" + worker + "---\napiVersion: v1\nkind: List\n" + fields + "{{ end }}\n"
	}
	const configMap = "{apiVersion: v1, kind: ConfigMap, metadata: {name: one}}"

	tests := []struct {
		name, values, template string
		extra                  map[string]string
		want                   map[string]component.ComponentDefinitionStatus
		wantIncomplete         bool
	}{
		{
			name:     "two Deployments, one disabled in values.yaml",
			values:   "api:\n  enabled: true\n" + workerOff,
			template: "{{- if .Values.api.enabled }}\n" + api + "{{- end }}\n" + workerIfEnabled,
			want:     both,
		},
		{
			name:   "the API moves out of a List",
			values: workerOff, template: afterSwitch(listTemplate(api), api), want: both,
		},
		{
			name:   "the API moves into a List with the default namespace",
			values: workerOff, template: afterSwitch(api, listTemplate(defaultAPI)), want: both,
		},
		{
			name:   "moving the API out of a List also changes its image",
			values: workerOff, template: afterSwitch(listTemplate(api), deploymentTemplate("api", "api:2")), want: apiOnly,
		},
		{
			name:   "the API spells out the default namespace",
			values: workerOff, template: afterSwitch(api, defaultAPI), want: both,
		},
		{
			name:   "the API omits the default namespace",
			values: workerOff, template: afterSwitch(defaultAPI, api), want: both,
		},
		{
			name:   "the API moves into another namespace",
			values: workerOff, template: afterSwitch(api, strings.Replace(defaultAPI, "namespace: default", "namespace: shop", 1)), want: apiOnly,
		},
		{
			name:   "the API changes name and spells out the default namespace",
			values: workerOff, template: afterSwitch(api, strings.Replace(defaultAPI, "name: api", "name: other", 1)), want: apiOnly,
		},
		{
			name:   "the API image changes in the default namespace",
			values: workerOff, template: afterSwitch(api, strings.Replace(defaultAPI, "api:1", "api:2", 1)), want: apiOnly,
		},
		{
			name:   "the API gets a second image in the same namespace",
			values: workerOff, template: afterSwitch(api, api+strings.Replace(defaultAPI, "api:1", "api:2", 1)),
			want: apiOnly, wantIncomplete: true,
		},
		{
			name:   "another optional Deployment has no metadata",
			values: workerOff, template: afterSwitch(api, api+strings.Replace(api, "metadata: {name: api}\n", "", 1)),
			want: apiOnly, wantIncomplete: true,
		},
		{
			name:     "disabled flag",
			values:   "worker:\n  disabled: true\n",
			template: api + "{{- if not .Values.worker.disabled }}\n" + worker + "{{- end }}\n",
			want:     both,
		},
		{
			name:   "every resource disabled",
			values: workerOff, template: workerIfEnabled,
			want: map[string]component.ComponentDefinitionStatus{"worker": component.Ignored},
		},
		{
			name:   "disabled list entry",
			values: "services:\n  - name: api\n    enabled: true\n  - name: worker\n    enabled: false\n",
			template: "{{- range .Values.services }}\n{{- if .enabled }}\n" +
				deploymentTemplate("{{ .name }}", "{{ .name }}:1") + "{{- end }}\n{{- end }}\n",
			want: both,
		},
		{
			name:   "disabled subchart",
			values: "cache:\n  enabled: false\n", template: api,
			extra: cacheDependency("condition: cache.enabled"), want: withCache,
		},
		{
			name:   "dependency with a custom condition",
			values: "cache:\n  install: false\n", template: api,
			extra: cacheDependency("condition: cache.install"), want: withCache,
		},
		{
			name:   "dependency disabled by a tag",
			values: "tags: {team.worker: false}\n", template: api,
			extra: cacheDependency("tags: [team.worker]"), want: withCache,
		},
		{
			name:   "a condition takes precedence over tags",
			values: "tags: {worker: false}\ncache: {install: true}\n", template: api,
			extra: cacheDependency("tags: [worker]\n    condition: cache.install"),
			want:  map[string]component.ComponentDefinitionStatus{"api": component.Enabled, "cache": component.Enabled},
		},
		{
			name:     "only the second tag leaves the API unchanged",
			values:   "tags: {server: false, worker: false}\n",
			template: deploymentTemplate("api", "api:{{ .Values.tags.server }}"),
			extra:    cacheDependency("tags: [server, worker]"), want: withCache,
		},
		{
			name:   "the first boolean condition on an aliased dependency",
			values: "features: {fallback: true}\n", template: api,
			extra: map[string]string{
				"Chart.yaml": "apiVersion: v2\nname: shop\nversion: 0.1.0\ndependencies:\n" +
					"  - name: cache\n    alias: sessions\n    version: 0.1.0\n" +
					"    condition: missing,sessions.install,features.fallback\n",
				"charts/cache/values.yaml":          "install: false\n",
				"charts/cache/Chart.yaml":           "apiVersion: v2\nname: cache\nversion: 0.1.0\n",
				"charts/cache/templates/cache.yaml": worker,
			},
			want: both,
		},
		{
			name:   "a condition checked before another subchart's import-values",
			values: "cache: {install: false}\n", template: api,
			extra: map[string]string{
				"Chart.yaml": "apiVersion: v2\nname: shop\nversion: 0.1.0\ndependencies:\n" +
					"  - name: cache\n    version: 0.1.0\n    condition: features.override,cache.install\n" +
					"  - name: flags\n    version: 0.1.0\n    import-values: [{child: features, parent: features}]\n",
				"charts/cache/Chart.yaml":           "apiVersion: v2\nname: cache\nversion: 0.1.0\n",
				"charts/cache/templates/cache.yaml": deploymentTemplate("cache", "cache:1"),
				"charts/flags/Chart.yaml":           "apiVersion: v2\nname: flags\nversion: 0.1.0\n",
				"charts/flags/values.yaml":          "features: {override: true}\n",
			},
			want: withCache,
		},
		{
			name:     "setting declared only in an aliased subchart",
			template: api,
			extra: map[string]string{
				"Chart.yaml": "apiVersion: v2\nname: shop\nversion: 0.1.0\ndependencies:\n" +
					"  - name: cache\n    version: 0.1.0\n    alias: sessions\n",
				"charts/cache/Chart.yaml":            "apiVersion: v2\nname: cache\nversion: 0.1.0\n",
				"charts/cache/values.yaml":           workerOff,
				"charts/cache/templates/worker.yaml": workerIfEnabled,
			},
			want: both,
		},
		{
			name:   "generated values in an enabled resource",
			values: workerOff, template: deploymentTemplate("api", "api:{{ randAlphaNum 20 }}") + workerIfEnabled,
			want: both,
		},
		{
			name:   "generated annotation in an enabled resource",
			values: workerOff, template: annotated("api:1") + workerIfEnabled,
			want: both,
		},
		{
			name:   "a generated annotation changes between comparisons",
			values: workerOff, template: strings.Replace(annotated("api:1"), "randAlphaNum 20", "uuidv4", 1) + workerIfEnabled,
			want: apiOnly, wantIncomplete: true,
		},
		{
			name:   "a generated namespace changes the resource identity",
			values: workerOff, template: strings.Replace(api, "name: api", "name: api, namespace: shop-{{ uuidv4 }}", 1) + workerIfEnabled,
			want: apiOnly, wantIncomplete: true,
		},
		{
			name:   "a setting that changes a stable field next to a generated one",
			values: workerOff, template: annotated("api:{{ .Values.worker.enabled }}") + workerIfEnabled,
			want: apiOnly,
		},
		{
			name:   "a setting that changes the image tag before a random suffix",
			values: workerOff, template: deploymentTemplate("api", "api:{{ .Values.worker.enabled }}-{{ randAlphaNum 20 }}") + workerIfEnabled,
			want: apiOnly,
		},
		{
			name:   "a literal tag matches the generated comparison value",
			values: workerOff, template: deploymentTemplate("api", "api:{{ if .Values.worker.enabled }}xxxxxxxx{{ else }}{{ randAlphaNum 8 }}{{ end }}") + workerIfEnabled,
			want: apiOnly,
		},
		{
			name:   "generated annotation when spelling out the default namespace",
			values: workerOff, template: afterSwitch(annotated("api:1"), strings.Replace(annotated("api:1"), "name: api,", "name: api, namespace: default,", 1)), want: both,
		},
		{
			name:   "a literal tag becomes random while an annotation stays random",
			values: workerOff, template: annotated("api:{{ if .Values.worker.enabled }}{{ randAlphaNum 8 }}{{ else }}xxxxxxxx{{ end }}") + workerIfEnabled,
			want: apiOnly,
		},
		{
			name:   "a disabled Secret",
			values: workerOff, template: api + "{{- if .Values.worker.enabled }}\n" + worker + secretTemplate("worker-token") + "{{- end }}\n",
			want: both,
		},
		{
			name:   "a disabled Secret in a List",
			values: workerOff, template: listTemplate(api, "{{- if .Values.worker.enabled }}", worker, secretTemplate("worker-token"), "{{- end }}"),
			want: both,
		},
		{
			name:   "an enabled Secret",
			values: workerOff, template: secretTemplate("api-token") + api + "{{- if .Values.worker.enabled }}\n" + worker + "{{- end }}\n",
			want: map[string]component.ComponentDefinitionStatus{"api-token": component.Enabled, "api": component.Enabled, "worker": component.Ignored},
		},
		{
			name:   "a ConfigMap that embeds a YAML stream",
			values: workerOff, template: embeddedStreamConfigMap + "{{- if .Values.worker.enabled }}\n" + worker + "{{- end }}\n",
			want: map[string]component.ComponentDefinitionStatus{"config": component.Enabled, "worker": component.Ignored},
		},
		{
			name:     "disabled Secret in a nested List",
			values:   workerOff,
			template: api + "{{- if .Values.worker.enabled }}\n" + worker + listTemplate(listTemplate(secretTemplate("token"))) + "{{- end }}\n",
			want:     both,
		},
		{
			name:   "a List",
			values: workerOff, template: listTemplate(api, "{{- if .Values.worker.enabled }}", worker, "{{- end }}"),
			want: both,
		},
		{
			name:   "several Lists share a resource",
			values: workerOff,
			template: listTemplate(api, "{{- if .Values.worker.enabled }}", worker, "{{- end }}") +
				listTemplate(deploymentTemplate("db", "db:1"), "{{- if .Values.worker.enabled }}", worker, "{{- end }}"),
			want: map[string]component.ComponentDefinitionStatus{"api": component.Enabled, "db": component.Enabled, "worker": component.Ignored},
		},
		{
			name:   "a List item that uses another item's anchor",
			values: workerOff,
			template: listTemplate(strings.Replace(api, "{labels: {app: api}}", "{labels: &labels {app: api}}", 1),
				"{{- if .Values.worker.enabled }}", strings.Replace(worker, "{labels: {app: worker}}", "{labels: *labels}", 1), "{{- end }}"),
			want: both,
		},
		{
			name:   "a List with a setting that changes an enabled item",
			values: workerOff,
			template: listTemplate(deploymentTemplate("api", "api:{{ .Values.worker.enabled }}")) +
				listTemplate("{{- if .Values.worker.enabled }}", worker, "{{- end }}"),
			want: apiOnly,
		},
		{
			name:   "a List with items from an anchored sequence",
			values: workerOff,
			template: strings.Replace(listTemplate(api, "{{- if .Values.worker.enabled }}", worker, "{{- end }}"),
				"items:\n", "deployments: &deployments\n", 1) + "items: *deployments\n",
			want: both,
		},
		{
			name:   "an empty List by default",
			values: workerOff, template: listTemplate("{{- if .Values.worker.enabled }}", worker, "{{- end }}"),
			want: map[string]component.ComponentDefinitionStatus{"worker": component.Ignored},
		},
		{
			name:   "a setting that replaces an enabled resource",
			values: workerOff, template: "{{- if not .Values.worker.enabled }}\n" + api + "{{- end }}\n" + workerIfEnabled,
			want: apiOnly,
		},
		{
			name:   "a setting that also changes an enabled resource",
			values: workerOff, template: deploymentTemplate("api", "api:{{ .Values.worker.enabled }}") + workerIfEnabled,
			want: apiOnly,
		},
		{
			name:     "an unregistered default kind does not prevent import",
			values:   workerOff,
			template: api + unknown + workerIfEnabled,
			want:     both,
		},
		{
			name:           "one setting adds a Deployment and an unregistered kind",
			values:         workerOff,
			template:       api + "{{ if .Values.worker.enabled }}\n" + worker + unknown + "{{ end }}",
			want:           apiOnly,
			wantIncomplete: true,
		},
		{
			name:   "one setting adds a Deployment and a document with a duplicate key",
			values: workerOff,
			template: api + "{{ if .Values.worker.enabled }}\n" + worker +
				"---\napiVersion: apps/v1\nkind: Deployment\nmetadata: {name: other, name: another}\n{{ end }}",
			want:           apiOnly,
			wantIncomplete: true,
		},
		{
			name:     "one invalid setting does not hide another resource",
			values:   workerOff + "debug:\n  enabled: false\n",
			template: api + workerIfEnabled + "{{- if .Values.debug.enabled }}{{ fail \"missing token\" }}{{- end }}\n",
			want:     both, wantIncomplete: true,
		},
		{
			name:     "one rejected setting with all resources off by default",
			values:   workerOff + "debug:\n  enabled: false\n",
			template: workerIfEnabled + "{{- if .Values.debug.enabled }}{{ fail \"missing token\" }}{{- end }}\n",
			want:     map[string]component.ComponentDefinitionStatus{"worker": component.Ignored}, wantIncomplete: true,
		},
		{
			name:     "unused and null settings",
			values:   "tracing:\n  enabled: false\nworker:\n  enabled: null\n",
			template: api + workerIfEnabled,
			want:     apiOnly,
		},
		{
			name:     "independent setting nested in a disabled block",
			values:   workerOff + "  metrics:\n    enabled: false\n",
			template: api + workerIfEnabled + "{{- if .Values.worker.metrics.enabled }}\n" + deploymentTemplate("metrics", "metrics:1") + "{{- end }}\n",
			want:     map[string]component.ComponentDefinitionStatus{"api": component.Enabled, "worker": component.Ignored, "metrics": component.Ignored},
		},
		{
			name:     "both settings are required",
			values:   workerOff + "  metrics:\n    enabled: false\n",
			template: api + workerIfEnabled + "{{- if and .Values.worker.enabled .Values.worker.metrics.enabled }}\n" + deploymentTemplate("metrics", "metrics:1") + "{{- end }}\n",
			want:     both,
		},
		{
			name:     "two flags in the same block",
			values:   workerOff + "  disabled: true\n",
			template: api + workerIfEnabled,
			want:     both,
		},
		{
			name:     "an unreadable optional List item",
			values:   workerOff,
			template: api + "{{ if .Values.worker.enabled }}\n" + worker + listTemplate("apiVersion: v1\nkind: ConfigMap\nmetadata: {name: one, name: two}\n") + "{{ end }}\n",
			want:     apiOnly, wantIncomplete: true,
		},
		{name: "an optional List with items in a mapping", values: workerOff, template: optionalList("items: " + configMap + "\n"), want: apiOnly, wantIncomplete: true},
		{name: "an optional List with items that read null as text", values: workerOff, template: optionalList("items: \"null\"\n"), want: apiOnly, wantIncomplete: true},
		{name: "an optional List with items from an anchored mapping", values: workerOff, template: optionalList("shared: &one " + configMap + "\nitems: *one\n"), want: apiOnly, wantIncomplete: true},
		{name: "an optional List without items", values: workerOff, template: optionalList(""), want: both},
		{name: "an optional List with null items", values: workerOff, template: optionalList("items:\n"), want: both},
		{name: "an optional List with no items", values: workerOff, template: optionalList("items: []\n"), want: both},
		{
			name:   "a generated ConfigMap key shared with the worker",
			values: workerOff,
			template: `{{- define "shop.key" -}}{{ randAlphaNum 20 }}{{- end -}}
{{- $key := include "shop.key" . }}
apiVersion: v1
kind: ConfigMap
metadata: {name: keys}
data: {"{{ $key }}": "on"}
{{ if .Values.worker.enabled }}
---
apiVersion: apps/v1
kind: Deployment
metadata: {name: worker}
spec:
  template:
    spec:
      containers:
      - name: worker
        image: worker:1
        env:
        - name: MODE
          valueFrom:
            configMapKeyRef: {name: keys, key: "{{ $key }}"}
{{ end }}
`,
			want: map[string]component.ComponentDefinitionStatus{"keys": component.Enabled}, wantIncomplete: true,
		},
		{
			name:     "two settings enable the same resource",
			values:   workerOff + "queues:\n  enabled: false\n",
			template: api + "{{- if or .Values.worker.enabled .Values.queues.enabled }}\n" + worker + "{{- end }}\n",
			want:     both,
		},
		{
			name:   "conflicting ConfigMaps in the implicit and explicit default namespace",
			values: workerOff,
			template: "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: keys}\ndata: {one: value}\n" +
				"{{ if .Values.worker.enabled }}\n---\napiVersion: v1\nkind: ConfigMap\nmetadata: {name: keys, namespace: default}\ndata: {two: value}\n" +
				worker + "{{ end }}\n",
			want:           map[string]component.ComponentDefinitionStatus{"keys": component.Enabled},
			wantIncomplete: true,
		},
		{
			name:   "two workers use the same ConfigMap with different field order and quoting",
			values: workerOff + "queues:\n  enabled: false\n",
			template: api + workerWithSettings("queues", "one") + strings.Replace(workerWithSettings("worker", "one"),
				"metadata: {name: settings}\ndata: {one: \"on\"}", "data:\n  one: 'on'\nmetadata:\n  name: settings", 1),
			want: map[string]component.ComponentDefinitionStatus{
				"api": component.Enabled, "settings": component.Ignored, "worker": component.Ignored, "queues": component.Ignored,
			},
		},
		{
			name:           "two workers require conflicting ConfigMaps",
			values:         workerOff + "queues:\n  enabled: false\n",
			template:       api + workerWithSettings("queues", "one") + workerWithSettings("worker", "two"),
			want:           apiOnly,
			wantIncomplete: true,
		},
		{
			name:     "two templates give both workers the same ConfigMap",
			values:   workerOff + "queues:\n  enabled: false\n",
			template: api,
			extra: map[string]string{
				"templates/queues.yaml": workerWithSettings("queues", "one"),
				"templates/worker.yaml": workerWithSettings("worker", "one"),
			},
			want: map[string]component.ComponentDefinitionStatus{
				"api": component.Enabled, "settings": component.Ignored, "worker": component.Ignored, "queues": component.Ignored,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rm, _ := newTestRegistryDB(t)
			seedTestComponentOfKind(t, rm, "Deployment", "apps/v1")
			seedTestComponentOfKind(t, rm, "Secret", "v1")
			seedTestComponentOfKind(t, rm, "ConfigMap", "v1")

			files := map[string]string{
				"Chart.yaml":                 "apiVersion: v2\nname: shop\nversion: 0.1.0\n",
				"values.yaml":                tt.values,
				"templates/deployments.yaml": tt.template,
			}
			maps.Copy(files, tt.extra)
			design, _, err := ConvertFileToDesign(FileToImport{FileName: "shop.tgz", Data: packageHelmChart(t, files)}, rm, newTestLogger(t))
			require.NoError(t, err)

			got := map[string]component.ComponentDefinitionStatus{}
			for _, comp := range design.Components {
				require.NotNil(t, comp.Status)
				got[comp.DisplayName] = *comp.Status
				switch comp.DisplayName {
				case "config":
					assert.Contains(t, fmt.Sprint(comp.Configuration["data"]), "a: 1\n---\n")
					assert.Contains(t, fmt.Sprint(comp.Configuration["data"]), "b: 2")
				case "keys":
					assert.NotEmpty(t, comp.Configuration["data"])
				case "settings":
					assert.Equal(t, map[string]any{"one": "on"}, comp.Configuration["data"])
				case "api-token":
					assert.NotEmpty(t, comp.Configuration["stringData"])
				default:
					assert.NotEmpty(t, comp.Configuration["spec"])
				}
			}
			assert.Equal(t, tt.want, got)
			assert.Len(t, design.Components, len(tt.want))
			var incomplete any
			if design.Metadata != nil {
				incomplete, _ = design.Metadata.Get("helmDiscoveryIncomplete")
			}
			assert.Equal(t, tt.wantIncomplete, incomplete == true)
		})
	}
}

func TestHelmDuplicateDefaults(t *testing.T) {
	rm, _ := newTestRegistryDB(t)
	seedTestComponentOfKind(t, rm, "Deployment", "apps/v1")
	// Only the first declaration changes. The second one still matches.
	api := deploymentTemplate("api", "api:{{ .Values.worker.enabled }}")
	worker := "{{ if .Values.worker.enabled }}\n" + deploymentTemplate("worker", "worker:1") + "{{ end }}\n"
	design, _, err := ConvertFileToDesign(FileToImport{FileName: "shop.tgz", Data: packageHelmChart(t, map[string]string{
		"Chart.yaml":         "apiVersion: v2\nname: shop\nversion: 0.1.0\n",
		"values.yaml":        "worker: {enabled: false}\n",
		"templates/api.yaml": api + deploymentTemplate("api", "api:2") + worker,
	})}, rm, newTestLogger(t))
	require.NoError(t, err)
	require.Len(t, design.Components, 2)
	for _, comp := range design.Components {
		assert.Equal(t, "api", comp.DisplayName)
	}
	require.NotNil(t, design.Metadata)
	incomplete, _ := design.Metadata.Get("helmDiscoveryIncomplete")
	assert.Equal(t, true, incomplete)
}

func TestHelmOptionalNamespaces(t *testing.T) {
	rm, _ := newTestRegistryDB(t)
	seedTestComponentOfKind(t, rm, "ConfigMap", "v1")
	config := func(namespace string) string {
		return "---\napiVersion: v1\nkind: ConfigMap\nmetadata: {name: worker" + namespace + "}\n"
	}
	file := FileToImport{FileName: "shop.tgz", Data: packageHelmChart(t, map[string]string{
		"Chart.yaml":            "apiVersion: v2\nname: shop\nversion: 0.1.0\n",
		"values.yaml":           "worker: {enabled: false}\n",
		"templates/config.yaml": config("") + "{{ if .Values.worker.enabled }}\n" + config(", namespace: default") + config(", namespace: shop") + "{{ end }}\n",
	})}
	design, _, err := ConvertFileToDesign(file, rm, newTestLogger(t))
	require.NoError(t, err)
	require.Len(t, design.Components, 2)
	require.NotNil(t, design.Components[0].Status)
	require.NotNil(t, design.Components[1].Status)
	assert.Equal(t, component.Enabled, *design.Components[0].Status)
	assert.Equal(t, component.Ignored, *design.Components[1].Status)
	metadata, ok := design.Components[1].Configuration["metadata"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "shop", metadata["namespace"])
}

func TestSplitHelmManifestListAliases(t *testing.T) {
	manifest := `apiVersion: v1
kind: List
metadata: {labels: &shared {team: shop}}
items:
  - {apiVersion: v1, kind: ConfigMap, metadata: {name: api, labels: &labels {app: api, tier: "1"}}}
  - apiVersion: v1
    kind: ConfigMap
    metadata: {name: worker, labels: *labels, annotations: {<<: [*labels, *shared], size: 1.0}}
  - {apiVersion: v1, kind: ConfigMap, metadata: &loop {name: loop, self: *loop}}
  - {apiVersion: v1, kind: ConfigMap, metadata: {name: twice, name: again}}
  - {apiVersion: v1, kind: List, metadata: {name: nested}, items: [{apiVersion: v1, kind: Secret, metadata: *labels}]}
`
	docs, order, err := splitHelmManifest(t.Context(), manifest, nil, &helmAliasBudget{nodes: 100, bytes: 1024})
	require.ErrorContains(t, err, "item")

	var names []string
	for _, id := range order {
		names = append(names, id.Kind+"/"+id.Metadata.Name)
	}
	// Skip a whole item that cannot be read on its own.
	assert.Equal(t, []string{"ConfigMap/api", "ConfigMap/worker", "List/nested"}, names)

	// Each item reads the same without the rest of the List.
	want := []map[string]any{
		{"name": "api", "labels": map[string]any{"app": "api", "tier": "1"}},
		{
			"name":        "worker",
			"labels":      map[string]any{"app": "api", "tier": "1"},
			"annotations": map[string]any{"app": "api", "tier": "1", "team": "shop", "size": 1.0},
		},
		{"name": "nested"},
	}
	for i, id := range order {
		var item struct {
			Metadata map[string]any `yaml:"metadata"`
		}
		require.NoError(t, yaml.Unmarshal([]byte(docs[id]), &item), docs[id])
		assert.Equal(t, want[i], item.Metadata)
	}
	assert.Contains(t, docs[order[2]], "kind: Secret")
	assert.NotContains(t, docs[order[2]], "*labels")
}

func TestHelmAliasPath(t *testing.T) {
	labels := &yaml.Node{Kind: yaml.SequenceNode, Anchor: "labels"}
	ref := &yaml.Node{Kind: yaml.AliasNode, Alias: labels}
	item := &yaml.Node{Kind: yaml.SequenceNode, Content: []*yaml.Node{ref, ref}}

	// Two references to the same anchor are valid on separate paths.
	budget := &helmAliasBudget{nodes: 10, bytes: 100}
	got, err := budget.withoutAliases(t.Context(), item, false)
	require.NoError(t, err)
	require.NotNil(t, got)
	require.Len(t, got.Content, 2)
	for _, child := range got.Content {
		assert.Equal(t, yaml.SequenceNode, child.Kind)
		assert.Empty(t, child.Anchor)
	}
	assert.Equal(t, "labels", labels.Anchor)

	// Reject the whole item if the anchor refers back to itself.
	labels.Content = []*yaml.Node{ref}
	got, err = budget.withoutAliases(t.Context(), item, false)
	require.NoError(t, err)
	assert.Nil(t, got)
}

func TestHelmListAliasBudget(t *testing.T) {
	// The anchor takes one extra node per item. Each individual List fits.
	list := func(prefix string) string {
		var b strings.Builder
		b.WriteString("apiVersion: v1\nkind: List\nresource: &resource ConfigMap\nitems:\n")
		for i := range 8 {
			fmt.Fprintf(&b, "  - {apiVersion: v1, kind: *resource, metadata: {name: %s%d}}\n", prefix, i)
		}
		return b.String()
	}
	first, second := list("a"), list("b")
	budget := &helmAliasBudget{nodes: 8, bytes: 1024}
	docs, _, err := splitHelmManifest(t.Context(), first, nil, budget)
	require.NoError(t, err)
	require.Len(t, docs, 8)
	// A new render shares the same limit.
	_, _, err = splitHelmManifest(t.Context(), second, nil, budget)
	assert.ErrorIs(t, err, errHelmAliasLimit)

	for _, limit := range []helmAliasBudget{{nodes: 15, bytes: 1024}, {nodes: 16, bytes: 1}} {
		docs, order, err := splitHelmManifest(t.Context(), first+"---\n"+second, nil, &limit)
		require.ErrorIs(t, err, errHelmAliasLimit)
		assert.Empty(t, docs)
		assert.Empty(t, order)
	}

	// Ordinary items do not spend the alias budget.
	plain := strings.ReplaceAll(first, "*resource", "ConfigMap")
	docs, _, err = splitHelmManifest(t.Context(), plain, nil, &helmAliasBudget{})
	require.NoError(t, err)
	assert.Len(t, docs, 8)
}

func TestSplitHelmManifestAliasedItems(t *testing.T) {
	const api = "{apiVersion: v1, kind: ConfigMap, metadata: {name: api}}"
	list := func(items string) string {
		return "apiVersion: v1\nkind: List\nshared: &items\n  - " + api +
			"\n  - {apiVersion: v1, kind: ConfigMap, metadata: &loop {name: loop, self: *loop}}\nitems: " + items + "\n"
	}
	inline, _, err := splitHelmManifest(t.Context(), list("["+api+"]"), nil, &helmAliasBudget{})
	require.NoError(t, err)
	require.Len(t, inline, 1)

	budget := &helmAliasBudget{nodes: 100, bytes: 1024}
	docs, order, err := splitHelmManifest(t.Context(), list("*items"), nil, budget)
	require.ErrorContains(t, err, "item 2")
	assert.Equal(t, inline, docs)
	require.Len(t, order, 1)
	assert.Equal(t, "api", order[0].Metadata.Name)
	assert.Less(t, budget.nodes, 100)

	const alias = "apiVersion: v1\nkind: List\napi: &api " + api + "\nshared: &items [*api]\nitems: *items\n"
	docs, _, err = splitHelmManifest(t.Context(), alias, nil, &helmAliasBudget{nodes: 20, bytes: 1024})
	require.NoError(t, err)
	assert.Equal(t, inline, docs)

	_, _, err = splitHelmManifest(t.Context(), list("*items"), nil, &helmAliasBudget{nodes: 20, bytes: 1024})
	assert.ErrorIs(t, err, errHelmAliasLimit)
}

func TestUnregisteredHelmDefault(t *testing.T) {
	// A default render that the importer rejects still fails the import.
	rm, _ := newTestRegistryDB(t)
	seedTestComponentOfKind(t, rm, "Deployment", "apps/v1")
	file := FileToImport{FileName: "shop.tgz", Data: packageHelmChart(t, map[string]string{
		"Chart.yaml":  "apiVersion: v2\nname: shop\nversion: 0.1.0\n",
		"values.yaml": "worker:\n  enabled: false\n",
		"templates/shop.yaml": "apiVersion: example.com/v1\nkind: ShopWorker\nmetadata: {name: api}\n" +
			"{{- if .Values.worker.enabled }}\n" + deploymentTemplate("worker", "worker:1") + "{{- end }}\n",
	})}
	_, _, err := ConvertFileToDesign(file, rm, newTestLogger(t))
	assert.ErrorContains(t, err, "ShopWorker")
}

func TestCanceledLegacyHelmRead(t *testing.T) {
	file := FileToImport{FileName: "shop.tgz", Data: packageHelmChart(t, map[string]string{
		"Chart.yaml":          "apiVersion: v2\nname: shop\nversion: 0.1.0\n",
		"templates/shop.yaml": "{{ fail \"rendered a canceled read\" }}",
	})}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, _, _, err := convertFileToDesign(ctx, file, nil, nil, helmDefaultsOnly)
	require.ErrorIs(t, err, context.Canceled)
}

func TestLegacyHelmChartWithoutDefaultResources(t *testing.T) {
	rm, _ := newTestRegistryDB(t)
	for name, template := range map[string]string{
		"worker disabled": "{{ if .Values.worker.enabled }}\n" + deploymentTemplate("worker", "worker:1") + "{{ end }}\n",
		"empty list":      "apiVersion: v1\nkind: List\nitems: []\n",
	} {
		t.Run(name, func(t *testing.T) {
			file := FileToImport{FileName: "shop.tgz", Data: packageHelmChart(t, map[string]string{
				"Chart.yaml":          "apiVersion: v2\nname: shop\nversion: 0.1.0\n",
				"values.yaml":         "worker:\n  enabled: false\n",
				"templates/shop.yaml": template,
			})}
			design, _, _, err := convertFileToDesign(t.Context(), file, rm, nil, helmDefaultsOnly)
			require.NoError(t, err)
			assert.NotEmpty(t, design.SchemaVersion)
			assert.Equal(t, "shop", design.Name)
			assert.Empty(t, design.Components)
		})
	}
}

func TestIncompleteHelmDiscovery(t *testing.T) {
	rm, _ := newTestRegistryDB(t)
	seedTestComponentOfKind(t, rm, "Deployment", "apps/v1")
	// The registry has the default Deployment but not the optional kind.
	file := FileToImport{FileName: "shop.tgz", Data: packageHelmChart(t, map[string]string{
		"Chart.yaml":  "apiVersion: v2\nname: shop\nversion: 0.1.0\n",
		"values.yaml": "worker:\n  enabled: false\n",
		"templates/shop.yaml": deploymentTemplate("api", "api:1") + `{{ if .Values.worker.enabled }}
---
apiVersion: example.com/v1
kind: ShopWorker
metadata: {name: worker}
{{ end }}`,
	})}
	design, _, err := ConvertFileToDesign(file, rm, newTestLogger(t))
	require.NoError(t, err)
	require.Len(t, design.Components, 1)
	assert.Equal(t, "api", design.Components[0].DisplayName)
	require.NotNil(t, design.Metadata)
	incomplete, ok := design.Metadata.Get("helmDiscoveryIncomplete")
	assert.True(t, ok)
	assert.Equal(t, true, incomplete)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, mode := range []helmConversionMode{helmDefaultsOnly, helmDiscoverDisabled} {
		design, _, _, err = convertFileToDesign(ctx, file, rm, nil, mode)
		require.ErrorIs(t, err, context.Canceled)
		assert.Empty(t, design.Components)
	}
}

func TestHelmIncompleteComparison(t *testing.T) {
	settings := func(yield func(map[string]any) bool) { yield(map[string]any{"enabled": true}) }
	api := func(tag string) string { return deploymentTemplate("api", "api:"+tag) }
	for _, tc := range []struct {
		name, manifest string
		err, want      error
	}{
		{"worker missing", api("y"), nil, errHelmRenderVaries},
		{"empty render", "", nil, errHelmRenderVaries},
		{"empty List", "apiVersion: v1\nkind: List\nitems: []\n", nil, errHelmRenderVaries},
		{"render failed", "", fmt.Errorf("cannot render the worker"), errHelmSettingRejected},
	} {
		t.Run(tc.name, func(t *testing.T) {
			render := func(override map[string]any, replacement string) (string, error) {
				if override == nil {
					return api(replacement), nil
				}
				if replacement == "y" {
					return tc.manifest, tc.err
				}
				return api(replacement) + deploymentTemplate("worker", "worker:1"), nil
			}
			disabled, err := searchHelmResources(t.Context(), api("random"), nil, settings, render)
			assert.ErrorIs(t, err, tc.want)
			if tc.err != nil {
				assert.ErrorIs(t, err, tc.err)
			}
			assert.Empty(t, disabled)
		})
	}
}

func TestHelmRejectedSettingsPreserveCauses(t *testing.T) {
	firstErr := fmt.Errorf("missing log path")
	secondErr := fmt.Errorf("missing credentials")
	api := deploymentTemplate("api", "api:1")
	worker := deploymentTemplate("worker", "worker:1")
	settings := func(yield func(map[string]any) bool) {
		for _, name := range []string{"logging", "audit", "auth", "worker"} {
			if !yield(map[string]any{"setting": name}) {
				return
			}
		}
	}
	render := func(override map[string]any, _ string) (string, error) {
		switch override["setting"] {
		case "logging":
			return "", firstErr
		case "audit":
			return "", fmt.Errorf("missing log path")
		case "auth":
			return "", secondErr
		case "worker":
			return api + worker, nil
		default:
			return api, nil
		}
	}
	disabled, err := searchHelmResources(t.Context(), api, nil, settings, render)
	require.ErrorIs(t, err, errHelmSettingRejected)
	assert.ErrorIs(t, err, firstErr)
	assert.ErrorIs(t, err, secondErr)
	assert.Equal(t, 1, strings.Count(err.Error(), "missing log path"), "the same cause is reported once")
	assert.Contains(t, disabled, "name: worker")
	assert.NotContains(t, disabled, "name: api")
}

func TestHelmDefaultChangesDuringSearch(t *testing.T) {
	settings := func(yield func(map[string]any) bool) { yield(map[string]any{"enabled": true}) }
	api := func(stamp string) string {
		return fmt.Sprintf("apiVersion: v1\nkind: ConfigMap\nmetadata: {name: api, annotations: {stamp: %q}}\n", stamp)
	}
	for name, initial := range map[string]string{"same at first": "1", "different at first": "0"} {
		t.Run(name, func(t *testing.T) {
			// The timestamp advances while rendering the only candidate.
			stamp := "1"
			render := func(override map[string]any, replacement string) (string, error) {
				if override != nil {
					if replacement == "" {
						stamp = "2"
					}
					return api(stamp) + deploymentTemplate("worker", "worker:1"), nil
				}
				return api(stamp), nil
			}
			disabled, err := searchHelmResources(t.Context(), api(initial), nil, settings, render)
			require.ErrorIs(t, err, errHelmRenderVaries)
			assert.Empty(t, disabled)
		})
	}
}

func TestDisabledHelmResourcesSearchBudget(t *testing.T) {
	archive := packageHelmChart(t, map[string]string{
		"Chart.yaml":  "apiVersion: v2\nname: shop\nversion: 0.1.0\n",
		"values.yaml": "enabled: false\n",
	})
	ch, err := loader.LoadArchive(bytes.NewReader(archive))
	require.NoError(t, err)
	disabled, err := disabledHelmResources(t.Context(), ch, "", nil, 0)
	assert.ErrorContains(t, err, "stopped rendering the chart")
	assert.Empty(t, disabled)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = disabledHelmResources(ctx, ch, "", nil, disabledHelmSearchLimit)
	assert.ErrorIs(t, err, context.Canceled)

	// With no disabled settings, there is no second render.
	ch.Values["enabled"] = true
	ch.Raw = nil
	_, err = disabledHelmResources(t.Context(), ch, "", nil, 0)
	require.NoError(t, err)
}

func secretTemplate(name string) string {
	return fmt.Sprintf("---\napiVersion: v1\nkind: Secret\nmetadata: {name: %s}\nstringData: {password: \"{{ randAlphaNum 16 }}\"}\n", name)
}

// The value holds a YAML stream with its own document separator.
const embeddedStreamConfigMap = `---
apiVersion: v1
kind: ConfigMap
metadata: {name: config}
data:
  stream.yaml: |
    a: 1
    ---
    -----BEGIN CERTIFICATE-----
    b: 2
`

func TestSlowHelmRender(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		slots := make(chan struct{}, 1)
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		start := time.Now()
		_, err := runHelmRender(ctx, slots, func() (string, error) {
			time.Sleep(time.Minute)
			return "late", nil
		})
		assert.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Equal(t, time.Second, time.Since(start))

		// The template still has the only slot. A second caller can time out
		// waiting for it without starting another render.
		waiting, stop := context.WithTimeout(t.Context(), time.Second)
		defer stop()
		_, err = runHelmRender(waiting, slots, func() (string, error) {
			t.Error("started another render while the slot was busy")
			return "", nil
		})
		assert.ErrorIs(t, err, context.DeadlineExceeded)
		time.Sleep(time.Minute)
		synctest.Wait()
		assert.Empty(t, slots)
	})
}

func TestHelmNamespaceSpellingScope(t *testing.T) {
	settings := func(yield func(map[string]any) bool) { yield(map[string]any{"enabled": true}) }
	api := func(namespace string) string {
		return "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: api" + namespace + ", labels: &labels {app: api}}\ndata: *labels\n"
	}
	worker := deploymentTemplate("worker", "worker:1")
	render := func(override map[string]any, _ string) (string, error) {
		if override != nil {
			return api(", namespace: default") + worker, nil
		}
		return api(""), nil
	}
	var id helmResourceID
	id.APIVersion, id.Kind, id.Metadata.Name, id.Metadata.Namespace = "v1", "ConfigMap", "api", "default"
	disabled, err := searchHelmResources(t.Context(), api(""), map[helmResourceID]bool{id: true}, settings, render)
	require.NoError(t, err)
	assert.Equal(t, strings.TrimSpace(strings.TrimPrefix(worker, "---\n")), disabled)

	// A cluster-scoped or unregistered resource is not placed in "default".
	disabled, err = searchHelmResources(t.Context(), api(""), nil, settings, render)
	require.NoError(t, err)
	assert.Empty(t, disabled)
}
