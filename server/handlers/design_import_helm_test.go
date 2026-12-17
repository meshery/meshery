package handlers

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"maps"
	"testing"

	"github.com/meshery/schemas/models/v1beta2/component"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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

func TestConvertFileToDesign_HelmDisabledResources(t *testing.T) {
	api := deploymentTemplate("api", "api:1")
	worker := deploymentTemplate("worker", "worker:1")
	workerIfEnabled := "{{- if .Values.worker.enabled }}\n" + worker + "{{- end }}\n"

	apiOnly := map[string]component.ComponentDefinitionStatus{"api": component.Enabled}
	both := map[string]component.ComponentDefinitionStatus{"api": component.Enabled, "worker": component.Ignored}
	const workerOff = "worker:\n  enabled: false\n"

	tests := []struct {
		name, values, template string
		extra                  map[string]string
		want                   map[string]component.ComponentDefinitionStatus
	}{
		{
			name:     "two Deployments, one disabled in values.yaml",
			values:   "api:\n  enabled: true\n" + workerOff,
			template: "{{- if .Values.api.enabled }}\n" + api + "{{- end }}\n" + workerIfEnabled,
			want:     both,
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
			extra: map[string]string{
				"Chart.yaml": "apiVersion: v2\nname: shop\nversion: 0.1.0\ndependencies:\n" +
					"  - name: cache\n    version: 0.1.0\n    condition: cache.enabled\n",
				"charts/cache/Chart.yaml":           "apiVersion: v2\nname: cache\nversion: 0.1.0\n",
				"charts/cache/templates/cache.yaml": deploymentTemplate("cache", "cache:1"),
			},
			want: map[string]component.ComponentDefinitionStatus{"api": component.Enabled, "cache": component.Ignored},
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
			name:     "one invalid setting does not hide another resource",
			values:   workerOff + "debug:\n  enabled: false\n",
			template: api + workerIfEnabled + "{{- if .Values.debug.enabled }}{{ fail \"missing token\" }}{{- end }}\n",
			want:     both,
		},
		{
			name:     "unused and null settings",
			values:   "tracing:\n  enabled: false\nworker:\n  enabled: null\n",
			template: api + workerIfEnabled,
			want:     apiOnly,
		},
		{
			name:     "setting nested in a disabled block",
			values:   workerOff + "  metrics:\n    enabled: false\n",
			template: api + workerIfEnabled + "{{- if .Values.worker.metrics.enabled }}\n" + deploymentTemplate("metrics", "metrics:1") + "{{- end }}\n",
			want:     both,
		},
		{
			name:     "two settings enable the same resource",
			values:   workerOff + "queues:\n  enabled: false\n",
			template: api + "{{- if or .Values.worker.enabled .Values.queues.enabled }}\n" + worker + "{{- end }}\n",
			want:     both,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rm, _ := newTestRegistryDB(t)
			seedTestComponentOfKind(t, rm, "Deployment", "apps/v1")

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
				assert.NotEmpty(t, comp.Configuration["spec"])
			}
			assert.Equal(t, tt.want, got)
			assert.Len(t, design.Components, len(tt.want))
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
	disabled, err := disabledHelmResources(ch, "", 0)
	assert.ErrorContains(t, err, "stopped rendering the chart")
	assert.Empty(t, disabled)

	// With no disabled settings, there is no second render.
	ch.Values["enabled"] = true
	ch.Raw = nil
	_, err = disabledHelmResources(ch, "", 0)
	require.NoError(t, err)
}
