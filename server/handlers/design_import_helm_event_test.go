package handlers

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/encoding"
	"github.com/meshery/meshkit/models/events"
	design "github.com/meshery/schemas/models/v1beta3/design"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	utilnet "k8s.io/apimachinery/pkg/util/net"
)

func TestImportHelmChartEvent(t *testing.T) {
	const imported = "Imported design 'shop' of type 'helm-chart'"
	const missing = imported + ". Some of the chart's disabled resources may be missing from it."
	api := deploymentTemplate("api", "api:1")
	worker := "{{- if .Values.worker.enabled }}\n" + deploymentTemplate("worker", "worker:1") + "{{- end }}\n"
	unknownKind := "{{- if .Values.worker.enabled }}\n---\napiVersion: example.com/v1\nkind: ShopWorker\nmetadata: {name: worker}\n{{- end }}\n"
	rejected := "{{- if .Values.debugging.enabled }}{{ required \"set logPath\" .Values.logPath }}{{- end }}\n"

	for _, tc := range []struct {
		name       string
		templates  string
		severity   events.EventSeverity
		message    string
		reason     string
		components int
	}{
		{"all disabled resources imported", api + worker, events.Success, imported, "", 2},
		{"disabled kind not registered", api + unknownKind, events.Warning, missing, "ShopWorker", 1},
		{"Helm rejects one setting", api + worker + rejected, events.Warning, missing, "set logPath", 2},
		{"every default disabled and one setting rejected", worker + rejected, events.Warning, missing, "set logPath", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newImportFixture(t)

			var body design.MesheryPatternImportRequestBody
			name := "shop"
			require.NoError(t, body.FromMesheryPatternImportFilePayload(design.MesheryPatternImportFilePayload{
				Name: &name, FileName: "shop.tgz", File: packageHelmChart(t, map[string]string{
					"Chart.yaml":          "apiVersion: v2\nname: shop\nversion: 0.1.0\n",
					"values.yaml":         "worker:\n  enabled: false\ndebugging:\n  enabled: false\n",
					"templates/shop.yaml": tc.templates,
				}),
			}))
			saved, header := postImportWithHeader(t, f, body)
			var file design.PatternFile
			require.NoError(t, encoding.Unmarshal([]byte(saved.PatternFile), &file))
			assert.Len(t, file.Components, tc.components)

			var event events.Event
			require.NoError(t, f.db.First(&event).Error)
			assert.Equal(t, tc.severity, event.Severity)
			assert.Equal(t, tc.message, event.Description)
			if tc.reason == "" {
				assert.NotContains(t, event.Metadata, "helmDiscoveryError")
				assert.Empty(t, header.Values("Warning"))
			} else {
				assert.Contains(t, event.Metadata["helmDiscoveryError"], tc.reason)
				warnings, errs := utilnet.ParseWarningHeaders(header.Values("Warning"))
				require.Empty(t, errs)
				require.Len(t, warnings, 1)
				assert.True(t, strings.HasPrefix(warnings[0].Text, helmIncompleteMessage), warnings[0].Text)
				assert.Contains(t, warnings[0].Text, tc.reason)
			}
		})
	}
}

func TestReimportIncompleteHelmDesignEvent(t *testing.T) {
	// Only a chart import searches for disabled resources, so importing the
	// saved design again does not warn.
	f := newImportFixture(t)
	var chartBody design.MesheryPatternImportRequestBody
	require.NoError(t, chartBody.FromMesheryPatternImportFilePayload(design.MesheryPatternImportFilePayload{
		FileName: "shop.tgz", File: packageHelmChart(t, map[string]string{
			"Chart.yaml":          "apiVersion: v2\nname: shop\nversion: 0.1.0\n",
			"values.yaml":         "debugging:\n  enabled: false\n",
			"templates/shop.yaml": deploymentTemplate("api", "api:1") + "{{- if .Values.debugging.enabled }}{{ required \"set logPath\" .Values.logPath }}{{- end }}\n",
		}),
	}))
	first := postImport(t, f, chartBody)
	var firstEvent events.Event
	require.NoError(t, f.db.First(&firstEvent).Error)
	require.Equal(t, events.Warning, firstEvent.Severity)
	assert.Contains(t, firstEvent.Metadata["helmDiscoveryError"], "set logPath")

	var fileBody design.MesheryPatternImportRequestBody
	require.NoError(t, fileBody.FromMesheryPatternImportFilePayload(design.MesheryPatternImportFilePayload{
		FileName: "shop.yml", File: []byte(first.PatternFile),
	}))
	postImport(t, f, fileBody)

	var stored []events.Event
	require.NoError(t, f.db.Find(&stored).Error)
	require.Len(t, stored, 2)
	var secondEvent events.Event
	require.NoError(t, f.db.First(&secondEvent, "id <> ?", firstEvent.ID).Error)
	assert.Equal(t, events.Success, secondEvent.Severity)
	assert.NotContains(t, secondEvent.Metadata, "helmDiscoveryError")
}

func TestImportHelmChartEventTruncatesDiscoveryError(t *testing.T) {
	f := newImportFixture(t)
	var body design.MesheryPatternImportRequestBody
	require.NoError(t, body.FromMesheryPatternImportFilePayload(design.MesheryPatternImportFilePayload{
		FileName: "shop.tgz", File: packageHelmChart(t, map[string]string{
			"Chart.yaml":  "apiVersion: v2\nname: shop\nversion: 0.1.0\n",
			"values.yaml": "debugging:\n  enabled: false\n",
			"templates/shop.yaml": deploymentTemplate("api", "api:1") +
				`{{- if .Values.debugging.enabled }}{{ required "set logPath ` + strings.Repeat("界", 8192) + `" .Values.logPath }}{{- end }}`,
		}),
	}))
	postImport(t, f, body)

	var event events.Event
	require.NoError(t, f.db.First(&event).Error)
	require.Equal(t, events.Warning, event.Severity)
	reason, ok := event.Metadata["helmDiscoveryError"].(string)
	require.True(t, ok)
	assert.Contains(t, reason, errHelmSettingRejected.Error())
	assert.Contains(t, reason, "set logPath")
	assert.True(t, strings.HasSuffix(reason, "... (truncated)"))
	assert.True(t, utf8.ValidString(reason))
	assert.LessOrEqual(t, len(reason), 2*1024)
}

func TestImportHelmChartFailureTruncatesDiscoveryError(t *testing.T) {
	f := newImportFixture(t)
	var body design.MesheryPatternImportRequestBody
	require.NoError(t, body.FromMesheryPatternImportFilePayload(design.MesheryPatternImportFilePayload{
		FileName: "shop.tgz", File: packageHelmChart(t, map[string]string{
			"Chart.yaml":  "apiVersion: v2\nname: shop\nversion: 0.1.0\n",
			"values.yaml": "debugging:\n  enabled: false\n",
			"templates/shop.yaml": `{{- if .Values.debugging.enabled }}{{ required "set logPath ` +
				strings.Repeat("界", 8192) + `" .Values.logPath }}{{- end }}`,
		}),
	}))
	payload, err := json.Marshal(body)
	require.NoError(t, err)
	rec := httptest.NewRecorder()
	f.h.DesignFileImportHandler(rec, httptest.NewRequest(http.MethodPost, "/api/pattern/import", bytes.NewReader(payload)),
		nil, &models.User{ID: uuid.Must(uuid.NewV4())}, &identityImportProvider{f.provider})
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())

	var response struct {
		Code            string   `json:"code"`
		LongDescription []string `json:"longDescription"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &response))
	assert.Equal(t, ErrConvertToDesignCode, response.Code)
	require.Len(t, response.LongDescription, 1)
	reason := response.LongDescription[0]
	assert.Contains(t, reason, "set logPath")
	assert.True(t, strings.HasSuffix(reason, "... (truncated)"))
	assert.True(t, utf8.ValidString(reason))
	assert.LessOrEqual(t, len(reason), 2*1024)

	var event events.Event
	require.NoError(t, f.db.First(&event).Error)
	assert.Equal(t, events.Error, event.Severity)
	stored, err := json.Marshal(event.Metadata["error"])
	require.NoError(t, err)
	assert.Contains(t, string(stored), "set logPath")
	assert.Contains(t, string(stored), "... (truncated)")
}

func TestHelmDiscoveryEventReason(t *testing.T) {
	const suffix = "... (truncated)"
	const limit = 2 * 1024
	short := "set logPath"
	atLimit := strings.Repeat("x", limit)
	prefix := strings.Repeat("x", limit-len(suffix)-1)
	for _, tc := range []struct{ name, reason, want string }{
		{"short reason", short, short},
		{"at the limit", atLimit, atLimit},
		{"multibyte character crosses the limit", prefix + "界" + strings.Repeat("x", limit), prefix + suffix},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, helmDiscoveryEventReason(errors.New(tc.reason)))
		})
	}
}

// newImportFixture is a POST fixture whose registry knows only Deployments.
func newImportFixture(t *testing.T) patternPOSTFixture {
	t.Helper()
	f := newPatternPOSTFixture(t)
	rm, _ := newTestRegistryDB(t)
	seedTestComponentOfKind(t, rm, "Deployment", "apps/v1")
	f.h.registryManager = rm
	return f
}

func postImport(t *testing.T, f patternPOSTFixture, body design.MesheryPatternImportRequestBody) models.MesheryPattern {
	t.Helper()
	saved, _ := postImportWithHeader(t, f, body)
	return saved
}

func postImportWithHeader(t *testing.T, f patternPOSTFixture, body design.MesheryPatternImportRequestBody) (models.MesheryPattern, http.Header) {
	t.Helper()
	payload, err := json.Marshal(body)
	require.NoError(t, err)
	rec := httptest.NewRecorder()
	f.h.DesignFileImportHandler(rec, httptest.NewRequest(http.MethodPost, "/api/pattern/import", bytes.NewReader(payload)),
		nil, &models.User{ID: uuid.Must(uuid.NewV4())}, &identityImportProvider{f.provider})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var saved []models.MesheryPattern
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &saved))
	require.Len(t, saved, 1)
	return saved[0], rec.Result().Header
}

func TestSetWarningHeaderKeepsTextOnOneLine(t *testing.T) {
	header := http.Header{}
	setWarningHeader(header, "missing \"api\":\n\tline two\x00\xff")
	warnings, errs := utilnet.ParseWarningHeaders(header.Values("Warning"))
	require.Empty(t, errs)
	require.Len(t, warnings, 1)
	assert.Equal(t, `missing "api": line two`, warnings[0].Text)
}

func TestSetWarningHeaderIsShort(t *testing.T) {
	header := http.Header{}
	setWarningHeader(header, strings.Repeat(`"é`, 2000))
	assert.Less(t, len(header.Get("Warning")), 1024+16)
	warnings, errs := utilnet.ParseWarningHeaders(header.Values("Warning"))
	require.Empty(t, errs)
	require.Len(t, warnings, 1)
	assert.True(t, strings.HasSuffix(warnings[0].Text, "... (truncated)"), warnings[0].Text)
}
