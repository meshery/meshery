package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"testing"

	"github.com/google/uuid"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshsync/pkg/model"
	"github.com/stretchr/testify/require"
)

// addSummaryFixtureResources adds to the label fixture (two Pods in
// namespace "default") a cluster-scoped Node, which MeshSync stores with an
// empty namespace, and a Pod in namespace "other" that belongs to a pattern.
func addSummaryFixtureResources(t *testing.T, provider models.Provider, patternID uuid.UUID) {
	t.Helper()
	persister := provider.GetGenericPersister()
	for _, resource := range []model.KubernetesResource{
		{
			ID: "node-1", APIVersion: "v1", Kind: "Node", Model: "kubernetes", ClusterID: "c1",
			KubernetesResourceMeta: &model.KubernetesResourceObjectMeta{ID: "node-1", Name: "node-1", Namespace: "", ClusterID: "c1"},
		},
		{
			ID: "pod-patterned", APIVersion: "v1", Kind: "Pod", Model: "kubernetes", ClusterID: "c1", PatternResource: &patternID,
			KubernetesResourceMeta: &model.KubernetesResourceObjectMeta{ID: "pod-patterned", Name: "patterned", Namespace: "other", ClusterID: "c1"},
		},
	} {
		require.NoError(t, persister.Create(&resource).Error)
	}
}

func getSummary(t *testing.T, h *Handler, provider models.Provider, q url.Values) models.MeshSyncResourcesSummaryAPIResponse {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/system/meshsync/resources/summary?"+q.Encode(), nil)
	rec := httptest.NewRecorder()
	h.GetMeshSyncResourcesSummary(rec, req, nil, nil, provider)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var summary models.MeshSyncResourcesSummaryAPIResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &summary))
	sort.Strings(summary.Namespaces)
	return summary
}

// Cluster-scoped resources (Nodes, ClusterRoles, ...) have no namespace. They
// must not surface as a blank entry in the namespace list.
func TestGetMeshSyncResourcesSummaryOmitsEmptyNamespace(t *testing.T) {
	h, provider := newLabelFilterFixture(t)
	addSummaryFixtureResources(t, provider, uuid.New())

	summary := getSummary(t, h, provider, url.Values{"clusterId": {"c1"}})

	require.Equal(t, []string{"default", "other"}, summary.Namespaces)
}

// The kinds and labels are narrowed to the requested pattern, so the
// namespaces must be too rather than listing every namespace of the cluster.
func TestGetMeshSyncResourcesSummaryScopesNamespacesToPattern(t *testing.T) {
	h, provider := newLabelFilterFixture(t)
	patternID := uuid.New()
	addSummaryFixtureResources(t, provider, patternID)

	summary := getSummary(t, h, provider, url.Values{"clusterId": {"c1"}, "patternId": {patternID.String()}})

	require.Equal(t, []string{"other"}, summary.Namespaces)
	require.Len(t, summary.Kinds, 1)
	require.EqualValues(t, 1, summary.Kinds[0].Count)
}

// The namespace list is what a caller picks the namespace filter from, so the
// filter narrows the kinds but must leave the other namespaces listed.
func TestGetMeshSyncResourcesSummaryNamespaceFilterKeepsOtherNamespaces(t *testing.T) {
	h, provider := newLabelFilterFixture(t)
	addSummaryFixtureResources(t, provider, uuid.New())

	summary := getSummary(t, h, provider, url.Values{"clusterId": {"c1"}, "namespace": {"default"}})

	require.Equal(t, []string{"default", "other"}, summary.Namespaces)
	require.Len(t, summary.Kinds, 1)
	require.Equal(t, "Pod", summary.Kinds[0].Kind)
	require.EqualValues(t, 2, summary.Kinds[0].Count)
}
