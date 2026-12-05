package dataloader_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/meshery/meshery/server/internal/graphql/dataloader"
	"github.com/meshery/meshery/server/internal/graphql/model"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/encoding"
	meshsyncmodel "github.com/meshery/meshsync/pkg/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
)

func seedDataPlanePod(t *testing.T, db *database.Handler, id, clusterID, name, namespace, containerName, image string) {
	t.Helper()
	res := meshsyncmodel.KubernetesResource{
		ID:        id,
		ClusterID: clusterID,
		Kind:      "Pod",
	}
	require.NoError(t, db.Create(&res).Error)

	meta := meshsyncmodel.KubernetesResourceObjectMeta{
		ID:        id,
		ClusterID: clusterID,
		Name:      name,
		Namespace: namespace,
		UID:       "uid-" + id,
	}
	require.NoError(t, db.Create(&meta).Error)

	specBytes, err := encoding.Marshal(corev1.PodSpec{
		Containers: []corev1.Container{
			{Name: containerName, Image: image},
		},
	})
	require.NoError(t, err)
	require.NoError(t, db.Create(&meshsyncmodel.KubernetesResourceSpec{
		ID:        id,
		Attribute: string(specBytes),
	}).Error)

	started := true
	statusBytes, err := encoding.Marshal(corev1.PodStatus{
		ContainerStatuses: []corev1.ContainerStatus{
			{
				Name:    containerName,
				Image:   image,
				Started: &started,
				Ready:   true,
			},
		},
	})
	require.NoError(t, err)
	require.NoError(t, db.Create(&meshsyncmodel.KubernetesResourceStatus{
		ID:        id,
		Attribute: string(statusBytes),
	}).Error)
}

func TestDataPlaneDataLoader_BatchingAndQueryReduction(t *testing.T) {
	db, queryCount := setupTestDB(t)
	t.Cleanup(func() { _ = db.DBClose() })

	clusters := []string{"dp-c1", "dp-c2", "dp-c3", "dp-c4", "dp-c5"}
	for _, cid := range clusters {
		seedDataPlanePod(t, db, "pod-"+cid, cid, "app-"+cid, "istio-system", "istio-proxy", "docker.io/istio/proxyv2:1.20.0")
	}
	// Seed an unrelated cluster to confirm cluster_id pushdown isolates it.
	seedDataPlanePod(t, db, "pod-other", "dp-other", "app-other", "istio-system", "istio-proxy", "docker.io/istio/proxyv2:1.20.0")

	provider := &mockProvider{dbHandler: db}

	// 1. Legacy N-query pattern (per cluster * per selector)
	atomic.StoreInt64(queryCount, 0)
	for _, cid := range clusters {
		_, err := model.GetDataPlaneState(context.Background(), model.AllMeshType, provider, []string{cid})
		require.NoError(t, err)
	}
	queriesWithoutLoader := atomic.LoadInt64(queryCount)

	// 2. Batched DataLoader pattern (single SQL query regardless of cluster/selector count)
	atomic.StoreInt64(queryCount, 0)
	mw := dataloader.Middleware(func(ctx context.Context) models.GenericPersisterGetter {
		return provider
	})
	var loader *dataloader.Loaders
	mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		loader = dataloader.For(r.Context())
	})).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/graphql", nil))
	require.NotNil(t, loader)
	require.NotNil(t, loader.DataPlaneLoader)

	results, err := loader.DataPlaneLoader.LoadMany(clusters, model.AllMeshType)
	require.NoError(t, err)
	queriesWithLoader := atomic.LoadInt64(queryCount)

	assert.Less(t, queriesWithLoader, queriesWithoutLoader, "DataPlaneLoader should reduce query count from O(N*M) to O(1)")
	assert.Len(t, results, len(clusters))
	for _, cid := range clusters {
		var istioProxies []*model.Container
		for _, dp := range results[cid] {
			if dp.Name == "istio" {
				istioProxies = append(istioProxies, dp.Proxies...)
			}
		}
		require.Len(t, istioProxies, 1)
		assert.Equal(t, "app-"+cid, istioProxies[0].ControlPlaneMemberName)
	}
	assert.NotContains(t, results, "dp-other")
}

func TestDataPlaneDataLoader_SelectorIsolation(t *testing.T) {
	db, queryCount := setupTestDB(t)
	t.Cleanup(func() { _ = db.DBClose() })

	seedDataPlanePod(t, db, "pod-istio", "cluster-iso", "gw-istio", "istio-system", "istio-proxy", "docker.io/istio/proxyv2:1.20.0")
	seedDataPlanePod(t, db, "pod-linkerd", "cluster-iso", "web-linkerd", "linkerd-system", "linkerd-proxy", "cr.l5d.io/linkerd/proxy:stable-2.14")

	provider := &mockProvider{dbHandler: db}
	mw := dataloader.Middleware(func(ctx context.Context) models.GenericPersisterGetter {
		return provider
	})
	var loader *dataloader.Loaders
	mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		loader = dataloader.For(r.Context())
	})).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/graphql", nil))

	atomic.StoreInt64(queryCount, 0)
	res1, err := loader.DataPlaneLoader.Load("cluster-iso", []model.MeshType{model.MeshTypeIstio})
	require.NoError(t, err)
	res2, err := loader.DataPlaneLoader.Load("cluster-iso", []model.MeshType{model.MeshTypeLinkerd})
	require.NoError(t, err)

	// Second Load hits request-scoped cache without issuing another DB query.
	assert.Equal(t, res1, res2)
	queriesAfterBoth := atomic.LoadInt64(queryCount)

	res3, err := loader.DataPlaneLoader.Load("cluster-iso", []model.MeshType{model.MeshTypeIstio})
	require.NoError(t, err)
	assert.Equal(t, res1, res3)
	assert.Equal(t, queriesAfterBoth, atomic.LoadInt64(queryCount), "cached cluster should not trigger extra DB queries")
}

func TestDataPlaneDataLoader_ContextCancellationAndEmptyInputs(t *testing.T) {
	db, _ := setupTestDB(t)
	t.Cleanup(func() { _ = db.DBClose() })

	provider := &mockProvider{dbHandler: db}
	ctx, cancel := context.WithCancel(context.Background())
	mw := dataloader.Middleware(func(ctx context.Context) models.GenericPersisterGetter {
		return provider
	})
	var loader *dataloader.Loaders
	req := httptest.NewRequest(http.MethodPost, "/graphql", nil).WithContext(ctx)
	mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		loader = dataloader.For(r.Context())
	})).ServeHTTP(httptest.NewRecorder(), req)

	res, err := loader.DataPlaneLoader.Load("", model.AllMeshType)
	require.NoError(t, err)
	assert.Nil(t, res)

	resMap, err := loader.DataPlaneLoader.LoadMany([]string{}, model.AllMeshType)
	require.NoError(t, err)
	assert.Empty(t, resMap)

	cancel()
	_, err = loader.DataPlaneLoader.Load("cluster-1", model.AllMeshType)
	assert.ErrorIs(t, err, context.Canceled)
}

func TestDataPlaneDataLoader_PanicRecovery(t *testing.T) {
	mw := dataloader.Middleware(func(ctx context.Context) models.GenericPersisterGetter {
		panic("boom")
	})
	var loader *dataloader.Loaders
	mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		loader = dataloader.For(r.Context())
	})).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/graphql", nil))

	_, err := loader.DataPlaneLoader.Load("cluster-panic", model.AllMeshType)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "panic")
}
