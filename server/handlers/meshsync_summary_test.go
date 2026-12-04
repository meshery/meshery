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

package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	googleuuid "github.com/google/uuid"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshsync/pkg/model"
	"github.com/stretchr/testify/require"
)

// newSummaryFixture stores one namespaced Pod outside a pattern, one namespaced
// Pod inside a pattern, and one cluster-scoped Node, which MeshSync stores with
// an empty namespace.
func newSummaryFixture(t *testing.T) (*Handler, *models.DefaultLocalProvider, googleuuid.UUID) {
	t.Helper()
	h, provider, db := newMeshSyncTestFixture(t)
	patternID := googleuuid.Must(googleuuid.NewRandom())

	resources := []model.KubernetesResource{
		{
			ID: "pod-default", APIVersion: "v1", Kind: "Pod", Model: "kubernetes", ClusterID: "c1",
			KubernetesResourceMeta: &model.KubernetesResourceObjectMeta{
				ID: "pod-default", Name: "default-pod", Namespace: "default", ClusterID: "c1",
			},
		},
		{
			ID: "pod-other", APIVersion: "v1", Kind: "Pod", Model: "kubernetes", ClusterID: "c1",
			PatternResource: &patternID,
			KubernetesResourceMeta: &model.KubernetesResourceObjectMeta{
				ID: "pod-other", Name: "other-pod", Namespace: "other", ClusterID: "c1",
			},
		},
		{
			ID: "node-1", APIVersion: "v1", Kind: "Node", Model: "kubernetes", ClusterID: "c1",
			KubernetesResourceMeta: &model.KubernetesResourceObjectMeta{
				ID: "node-1", Name: "node-1", ClusterID: "c1",
			},
		},
	}
	for i := range resources {
		require.NoError(t, db.Create(&resources[i]).Error)
	}
	return h, provider, patternID
}

// getSummary calls the summary endpoint and decodes a successful response.
func getSummary(t *testing.T, h *Handler, provider models.Provider, query url.Values) models.MeshSyncResourcesSummaryAPIResponse {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/system/meshsync/resources/summary?"+query.Encode(), nil)
	rec := httptest.NewRecorder()
	h.GetMeshSyncResourcesSummary(rec, req, nil, nil, provider)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var summary models.MeshSyncResourcesSummaryAPIResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &summary))
	return summary
}

// Cluster-scoped resources have no namespace; the filter must not offer "".
func TestGetMeshSyncResourcesSummaryOmitsEmptyNamespace(t *testing.T) {
	h, provider, _ := newSummaryFixture(t)

	summary := getSummary(t, h, provider, url.Values{"clusterId": {"c1"}})

	require.NotContains(t, summary.Namespaces, "", "cluster-scoped resources must not contribute a blank namespace")
	require.ElementsMatch(t, []string{"default", "other"}, summary.Namespaces)
}

// A patternId scopes namespaces the same way it scopes kinds and labels, so the
// namespace filter reflects the selected pattern.
func TestGetMeshSyncResourcesSummaryScopesNamespacesToPattern(t *testing.T) {
	h, provider, patternID := newSummaryFixture(t)

	summary := getSummary(t, h, provider, url.Values{
		"clusterId": {"c1"},
		"patternId": {patternID.String()},
	})

	require.Equal(t, []string{"other"}, summary.Namespaces)
	require.Len(t, summary.Kinds, 1)
	require.Equal(t, "Pod", summary.Kinds[0].Kind)
	require.EqualValues(t, 1, summary.Kinds[0].Count)
}

// A namespace filter narrows the resource census but deliberately not the
// namespaces list, which must keep offering every namespace so the user can
// switch the filter.
func TestGetMeshSyncResourcesSummaryNamespaceFilterDoesNotNarrowNamespaces(t *testing.T) {
	h, provider, _ := newSummaryFixture(t)

	summary := getSummary(t, h, provider, url.Values{
		"clusterId": {"c1"},
		"namespace": {"default"},
	})

	require.ElementsMatch(t, []string{"default", "other"}, summary.Namespaces)
	require.Len(t, summary.Kinds, 1)
	require.Equal(t, "Pod", summary.Kinds[0].Kind)
	require.EqualValues(t, 1, summary.Kinds[0].Count)
}
