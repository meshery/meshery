package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshsync/pkg/model"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestMeshSyncSummaryLabelSelection(t *testing.T) {
	h, provider := newLabelFilterFixture(t)
	db := provider.GetGenericPersister()
	pool, err := db.DB.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = pool.Close() })
	patternID := uuid.New()
	addSummaryFixtureResources(t, provider, patternID)
	var metadata model.KubernetesResourceObjectMeta
	require.NoError(t, db.Where("name = ?", "web-backend").First(&metadata).Error)
	require.NoError(t, db.Exec("INSERT INTO kubernetes_key_values (id, kind, key, value) VALUES (?, ?, ?, ?)",
		metadata.ID, model.KindLabel, "example.com/empty", "").Error)

	labelQueries := 0
	require.NoError(t, db.Callback().Row().After("gorm:row").Register("count_summary_label_queries", func(tx *gorm.DB) {
		if strings.Contains(strings.ToLower(tx.Statement.SQL.String()), "join kubernetes_key_values") {
			labelQueries++
		}
	}))
	read := func(t *testing.T, scope url.Values, includeLabels string) (models.MeshSyncResourcesSummaryAPIResponse, int) {
		t.Helper()
		query, err := url.ParseQuery(scope.Encode())
		require.NoError(t, err)
		if includeLabels != "" {
			query.Set("includeLabels", includeLabels)
		}
		before := labelQueries
		request := httptest.NewRequest(http.MethodGet, "/api/system/meshsync/resources/summary?"+query.Encode(), nil)
		recorder := httptest.NewRecorder()
		h.GetMeshSyncResourcesSummary(recorder, request, nil, nil, provider)
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		var result models.MeshSyncResourcesSummaryAPIResponse
		require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &result))
		if includeLabels == "false" {
			require.NotNil(t, result.Labels, "the response must retain the labels array")
		}
		return result, labelQueries - before
	}

	scope := url.Values{"clusterId": {"c1"}, "namespace": {"default"}}
	defaultSummary, defaultQueries := read(t, scope, "")
	t.Run("default and explicit true keep labels", func(t *testing.T) {
		require.Equal(t, 1, defaultQueries, "the SQL probe must see the default label query")
		require.Contains(t, defaultSummary.Labels, model.KubernetesKeyValue{Key: "example.com/empty"})
		explicit, queries := read(t, scope, "true")
		require.Equal(t, 1, queries)
		require.Equal(t, defaultSummary, explicit)
	})
	t.Run("explicit false skips the query and preserves the other summaries", func(t *testing.T) {
		withoutLabels, queries := read(t, scope, "false")
		if queries != 0 || len(withoutLabels.Labels) != 0 {
			t.Errorf("labels opted out: executed %d label SQL queries and returned %d pairs; wanted neither", queries, len(withoutLabels.Labels))
		}
		require.Equal(t, defaultSummary.Kinds, withoutLabels.Kinds)
		require.Equal(t, defaultSummary.Namespaces, withoutLabels.Namespaces)
	})
	t.Run("invalid boolean does not query labels", func(t *testing.T) {
		before := labelQueries
		request := httptest.NewRequest(http.MethodGet, "/api/system/meshsync/resources/summary?clusterId=c1&includeLabels=no", nil)
		recorder := httptest.NewRecorder()
		h.GetMeshSyncResourcesSummary(recorder, request, nil, nil, provider)
		require.Equal(t, http.StatusBadRequest, recorder.Code)
		require.Equal(t, before, labelQueries)
	})
	t.Run("explicit false keeps pattern scope", func(t *testing.T) {
		patternScope := url.Values{"clusterId": {"c1"}, "patternId": {patternID.String()}}
		patternSummary, queries := read(t, patternScope, "false")
		require.Len(t, patternSummary.Kinds, 1)
		require.EqualValues(t, 1, patternSummary.Kinds[0].Count)
		require.Equal(t, []string{"other"}, patternSummary.Namespaces)
		require.Zero(t, queries, "pattern scope should not require a label query")
	})
}
