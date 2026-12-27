package dataloader_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/meshery/meshery/server/internal/graphql/dataloader"
	"github.com/meshery/meshery/server/internal/graphql/model"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/encoding"
	meshsyncmodel "github.com/meshery/meshsync/pkg/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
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
	var sqlFetchedClusterIDs []string
	require.NoError(t, db.Callback().Query().After("gorm:query").Register("test:capture_batch_clusters", func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "kubernetes_resources" {
			if rows, ok := tx.Statement.Dest.(*[]meshsyncmodel.KubernetesResource); ok {
				for _, r := range *rows {
					sqlFetchedClusterIDs = append(sqlFetchedClusterIDs, r.ClusterID)
				}
			}
		}
	}))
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
	// 1 Pod query + 3 GORM Preload queries (KubernetesResourceMeta, Status, Spec) = 4 queries regardless of cluster count.
	assert.LessOrEqual(t, queriesWithLoader, int64(4), "DataPlaneLoader should issue O(1) batched SQL queries")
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
	assert.NotContains(t, sqlFetchedClusterIDs, "dp-other", "SQL cluster_id IN (?) pushdown must exclude unrequested clusters")
	assert.ElementsMatch(t, clusters, sqlFetchedClusterIDs)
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

	// Load filters the cached all-mesh result to the requested selectors while hitting the cache on the second call.
	require.Len(t, res1, 1)
	assert.Equal(t, "istio", res1[0].Name)
	require.Len(t, res1[0].Proxies, 1)
	assert.Equal(t, "gw-istio", res1[0].Proxies[0].ControlPlaneMemberName)

	require.Len(t, res2, 1)
	assert.Equal(t, "linkerd", res2[0].Name)
	require.Len(t, res2[0].Proxies, 1)
	assert.Equal(t, "web-linkerd", res2[0].Proxies[0].ControlPlaneMemberName)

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

func TestBatchGetDataPlaneState_DuplicateSelectors(t *testing.T) {
	db, _ := setupTestDB(t)
	t.Cleanup(func() { _ = db.DBClose() })

	seedDataPlanePod(t, db, "pod-dup", "cluster-dup", "gw-dup", "istio-system", "istio-proxy", "docker.io/istio/proxyv2:1.20.0")
	provider := &mockProvider{dbHandler: db}

	resultMap, err := model.BatchGetDataPlaneState(
		context.Background(),
		[]model.MeshType{model.MeshTypeIstio, model.MeshTypeIstio},
		provider,
		[]string{"cluster-dup"},
	)
	require.NoError(t, err)
	dps := resultMap["cluster-dup"]
	require.Len(t, dps, 1)
	assert.Equal(t, "istio", dps[0].Name)
	require.Len(t, dps[0].Proxies, 1)
	assert.Equal(t, "gw-dup", dps[0].Proxies[0].ControlPlaneMemberName)
}

func TestBatchGetDataPlaneState_IncludesIstioWorkloadNamespacesAndPreservesClusterScope(t *testing.T) {
	db, _ := setupTestDB(t)
	t.Cleanup(func() { _ = db.DBClose() })

	seedDataPlanePod(t, db, "pod-match", "cluster-ns", "gw-match", "istio-system", "istio-proxy", "docker.io/istio/proxyv2:1.20.0")
	seedDataPlanePod(t, db, "pod-workload", "cluster-ns", "app-bookinfo", "bookinfo", "istio-proxy", "docker.io/istio/proxyv2:1.20.0")
	seedDataPlanePod(t, db, "pod-other-cluster", "cluster-other", "app-other", "bookinfo", "istio-proxy", "docker.io/istio/proxyv2:1.20.0")

	var sqlFetchedIDs []string
	require.NoError(t, db.Callback().Query().After("gorm:query").Register("test:capture_ns_pushdown", func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "kubernetes_resources" {
			if rows, ok := tx.Statement.Dest.(*[]meshsyncmodel.KubernetesResource); ok {
				for _, r := range *rows {
					sqlFetchedIDs = append(sqlFetchedIDs, r.ID)
				}
			}
		}
	}))
	provider := &mockProvider{dbHandler: db}

	resultMap, err := model.BatchGetDataPlaneState(
		context.Background(),
		[]model.MeshType{model.MeshTypeIstio},
		provider,
		[]string{"cluster-ns"},
	)
	require.NoError(t, err)
	dps := resultMap["cluster-ns"]
	require.Len(t, dps, 1)
	assert.Equal(t, "istio", dps[0].Name)
	require.Len(t, dps[0].Proxies, 2)
	assert.ElementsMatch(t, []string{"gw-match", "app-bookinfo"}, []string{
		dps[0].Proxies[0].ControlPlaneMemberName,
		dps[0].Proxies[1].ControlPlaneMemberName,
	})
	assert.ElementsMatch(t, []string{"pod-match", "pod-workload"}, sqlFetchedIDs, "Istio workload proxies should be included while cluster_id pushdown excludes other clusters")
}

func TestBatchGetDataPlaneState_MismatchedSpecAndStatusSkipped(t *testing.T) {
	db, _ := setupTestDB(t)
	t.Cleanup(func() { _ = db.DBClose() })

	id := "pod-mismatch"
	require.NoError(t, db.Create(&meshsyncmodel.KubernetesResource{
		ID:        id,
		ClusterID: "cluster-mismatch",
		Kind:      "Pod",
	}).Error)
	require.NoError(t, db.Create(&meshsyncmodel.KubernetesResourceObjectMeta{
		ID:        id,
		ClusterID: "cluster-mismatch",
		Name:      "gw-mismatch",
		Namespace: "istio-system",
		UID:       "uid-mismatch",
	}).Error)

	specBytes, err := encoding.Marshal(corev1.PodSpec{
		Containers: []corev1.Container{
			{Name: "sidecar-proxy", Image: "docker.io/istio/proxyv2:1.20.0"},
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
				Name:    "different-proxy",
				Image:   "docker.io/istio/proxyv2:1.20.0",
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

	provider := &mockProvider{dbHandler: db}
	resultMap, err := model.BatchGetDataPlaneState(
		context.Background(),
		[]model.MeshType{model.MeshTypeIstio},
		provider,
		[]string{"cluster-mismatch"},
	)
	require.NoError(t, err)
	dps := resultMap["cluster-mismatch"]
	require.Len(t, dps, 1)
	assert.Empty(t, dps[0].Proxies, "mismatched spec/status names must not append a nameless proxy entry")
}

func TestDataPlaneDataLoader_ConcurrentBatchAndCache(t *testing.T) {
	db, queryCount := setupTestDB(t)
	t.Cleanup(func() { _ = db.DBClose() })

	seedDataPlanePod(t, db, "pod-conc-c1-istio", "conc-c1", "gw-c1-istio", "istio-system", "istio-proxy", "docker.io/istio/proxyv2:1.20.0")
	seedDataPlanePod(t, db, "pod-conc-c1-linkerd", "conc-c1", "web-c1-linkerd", "linkerd-system", "linkerd-proxy", "cr.l5d.io/linkerd/proxy:stable-2.14")
	seedDataPlanePod(t, db, "pod-conc-c2-istio", "conc-c2", "gw-c2-istio", "istio-system", "istio-proxy", "docker.io/istio/proxyv2:1.20.0")

	provider := &mockProvider{dbHandler: db}
	mw := dataloader.Middleware(func(ctx context.Context) models.GenericPersisterGetter {
		return provider
	})
	var loader *dataloader.Loaders
	mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		loader = dataloader.For(r.Context())
	})).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/graphql", nil))

	atomic.StoreInt64(queryCount, 0)

	const workersPerKind = 5
	var ready sync.WaitGroup
	var wg sync.WaitGroup
	start := make(chan struct{})
	errs := make(chan error, workersPerKind*4)

	for i := 0; i < workersPerKind; i++ {
		ready.Add(4)
		wg.Add(4)

		go func() {
			defer wg.Done()
			ready.Done()
			<-start
			dps, err := loader.DataPlaneLoader.Load("conc-c1", []model.MeshType{model.MeshTypeIstio})
			if err != nil {
				errs <- err
				return
			}
			if assert.Len(t, dps, 1) {
				assert.Equal(t, "istio", dps[0].Name)
				if assert.Len(t, dps[0].Proxies, 1) {
					assert.Equal(t, "gw-c1-istio", dps[0].Proxies[0].ControlPlaneMemberName)
				}
			}
		}()

		go func() {
			defer wg.Done()
			ready.Done()
			<-start
			dps, err := loader.DataPlaneLoader.Load("conc-c1", []model.MeshType{model.MeshTypeLinkerd})
			if err != nil {
				errs <- err
				return
			}
			if assert.Len(t, dps, 1) {
				assert.Equal(t, "linkerd", dps[0].Name)
				if assert.Len(t, dps[0].Proxies, 1) {
					assert.Equal(t, "web-c1-linkerd", dps[0].Proxies[0].ControlPlaneMemberName)
				}
			}
		}()

		go func() {
			defer wg.Done()
			ready.Done()
			<-start
			dps, err := loader.DataPlaneLoader.Load("conc-c2", []model.MeshType{model.MeshTypeIstio})
			if err != nil {
				errs <- err
				return
			}
			if assert.Len(t, dps, 1) {
				assert.Equal(t, "istio", dps[0].Name)
				if assert.Len(t, dps[0].Proxies, 1) {
					assert.Equal(t, "gw-c2-istio", dps[0].Proxies[0].ControlPlaneMemberName)
				}
			}
		}()

		go func() {
			defer wg.Done()
			ready.Done()
			<-start
			resMap, err := loader.DataPlaneLoader.LoadMany([]string{"conc-c1", "conc-c2"}, []model.MeshType{model.MeshTypeIstio, model.MeshTypeLinkerd})
			if err != nil {
				errs <- err
				return
			}
			assert.Len(t, resMap, 2)
			if assert.Len(t, resMap["conc-c1"], 2) && assert.Len(t, resMap["conc-c2"], 2) {
				assert.Equal(t, "istio", resMap["conc-c1"][0].Name)
				assert.Equal(t, "linkerd", resMap["conc-c1"][1].Name)
				assert.Len(t, resMap["conc-c1"][0].Proxies, 1)
				assert.Len(t, resMap["conc-c1"][1].Proxies, 1)
				assert.Len(t, resMap["conc-c2"][0].Proxies, 1)
				assert.Empty(t, resMap["conc-c2"][1].Proxies)
			}
		}()
	}

	ready.Wait()
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}

	queriesAfterBatch := atomic.LoadInt64(queryCount)
	assert.Positive(t, queriesAfterBatch)

	var cacheWg sync.WaitGroup
	for i := 0; i < 8; i++ {
		cacheWg.Add(1)
		go func(idx int) {
			defer cacheWg.Done()
			if idx%2 == 0 {
				dps, err := loader.DataPlaneLoader.Load("conc-c1", []model.MeshType{model.MeshTypeLinkerd})
				assert.NoError(t, err)
				if assert.Len(t, dps, 1) {
					assert.Equal(t, "linkerd", dps[0].Name)
				}
			} else {
				resMap, err := loader.DataPlaneLoader.LoadMany([]string{"conc-c1", "conc-c2"}, nil)
				assert.NoError(t, err)
				assert.Len(t, resMap, 2)
			}
		}(i)
	}
	cacheWg.Wait()
	assert.Equal(t, queriesAfterBatch, atomic.LoadInt64(queryCount), "concurrent cached lookups must not issue additional SQL queries")
}

func TestDataPlaneDataLoader_ConcurrentContextCancellationMidBatch(t *testing.T) {
	db, _ := setupTestDB(t)
	t.Cleanup(func() { _ = db.DBClose() })

	seedDataPlanePod(t, db, "pod-midcancel", "cluster-midcancel", "gw-midcancel", "istio-system", "istio-proxy", "docker.io/istio/proxyv2:1.20.0")
	provider := &mockProvider{dbHandler: db}

	enteredDispatch := make(chan struct{})
	releaseDispatch := make(chan struct{})
	var once sync.Once

	ctx, cancel := context.WithCancel(context.Background())
	mw := dataloader.Middleware(func(c context.Context) models.GenericPersisterGetter {
		once.Do(func() {
			close(enteredDispatch)
		})
		<-releaseDispatch
		return provider
	})
	var loader *dataloader.Loaders
	req := httptest.NewRequest(http.MethodPost, "/graphql", nil).WithContext(ctx)
	mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		loader = dataloader.For(r.Context())
	})).ServeHTTP(httptest.NewRecorder(), req)

	const callers = 4
	errCh := make(chan error, callers)
	var wg sync.WaitGroup
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			if idx%2 == 0 {
				_, err := loader.DataPlaneLoader.Load("cluster-midcancel", []model.MeshType{model.MeshTypeIstio})
				errCh <- err
			} else {
				_, err := loader.DataPlaneLoader.LoadMany([]string{"cluster-midcancel"}, []model.MeshType{model.MeshTypeLinkerd})
				errCh <- err
			}
		}(i)
	}

	<-enteredDispatch
	cancel()
	close(releaseDispatch)

	wg.Wait()
	close(errCh)
	for err := range errCh {
		assert.ErrorIs(t, err, context.Canceled)
	}

	time.Sleep(10 * time.Millisecond)
}

func TestBatchAndGetDataPlaneState_MissingSpecOrStatusSkippedSafely(t *testing.T) {
	db, _ := setupTestDB(t)
	t.Cleanup(func() { _ = db.DBClose() })

	seedDataPlanePod(t, db, "pod-deleted-status", "cluster-nil-assoc", "gw-deleted-status", "istio-system", "istio-proxy", "docker.io/istio/proxyv2:1.20.0")
	seedDataPlanePod(t, db, "pod-deleted-spec", "cluster-nil-assoc", "gw-deleted-spec", "istio-system", "istio-proxy", "docker.io/istio/proxyv2:1.20.0")
	seedDataPlanePod(t, db, "pod-deleted-status-legacy", "cluster-nil-legacy", "gw-deleted-status-legacy", "istio-system", "istio-proxy", "docker.io/istio/proxyv2:1.20.0")
	seedDataPlanePod(t, db, "pod-deleted-spec-legacy", "cluster-nil-legacy", "gw-deleted-spec-legacy", "istio-system", "istio-proxy", "docker.io/istio/proxyv2:1.20.0")

	var batchParentIDs []string
	var legacyParentIDs []string
	require.NoError(t, db.Callback().Query().Before("gorm:preload").Register("test:delete_assoc_before_preload", func(tx *gorm.DB) {
		if tx.Statement == nil || tx.Statement.Table != "kubernetes_resources" {
			return
		}
		rows, ok := tx.Statement.Dest.(*[]meshsyncmodel.KubernetesResource)
		if !ok {
			return
		}
		for _, r := range *rows {
			switch r.ID {
			case "pod-deleted-status":
				batchParentIDs = append(batchParentIDs, r.ID)
				require.NoError(t, db.Exec("DELETE FROM kubernetes_resource_statuses WHERE id = ?", r.ID).Error)
			case "pod-deleted-spec":
				batchParentIDs = append(batchParentIDs, r.ID)
				require.NoError(t, db.Exec("DELETE FROM kubernetes_resource_specs WHERE id = ?", r.ID).Error)
			case "pod-deleted-status-legacy":
				legacyParentIDs = append(legacyParentIDs, r.ID)
				require.NoError(t, db.Exec("DELETE FROM kubernetes_resource_statuses WHERE id = ?", r.ID).Error)
			case "pod-deleted-spec-legacy":
				legacyParentIDs = append(legacyParentIDs, r.ID)
				require.NoError(t, db.Exec("DELETE FROM kubernetes_resource_specs WHERE id = ?", r.ID).Error)
			}
		}
	}))

	provider := &mockProvider{dbHandler: db}
	resultMap, err := model.BatchGetDataPlaneState(
		context.Background(),
		[]model.MeshType{model.MeshTypeIstio},
		provider,
		[]string{"cluster-nil-assoc"},
	)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"pod-deleted-status", "pod-deleted-spec"}, batchParentIDs)
	require.Len(t, resultMap["cluster-nil-assoc"], 1)
	assert.Empty(t, resultMap["cluster-nil-assoc"][0].Proxies)

	legacyRes, err := model.GetDataPlaneState(
		context.Background(),
		[]model.MeshType{model.MeshTypeIstio},
		provider,
		[]string{"cluster-nil-legacy"},
	)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"pod-deleted-status-legacy", "pod-deleted-spec-legacy"}, legacyParentIDs)
	for _, dp := range legacyRes {
		assert.Empty(t, dp.Proxies)
	}
}

func TestDataPlaneDataLoader_SelectorScopedDecodeError(t *testing.T) {
	db, _ := setupTestDB(t)
	t.Cleanup(func() { _ = db.DBClose() })

	seedDataPlanePod(t, db, "pod-istio-ok", "cluster-err", "gw-ok", "istio-system", "istio-proxy", "docker.io/istio/proxyv2:1.20.0")

	// Seed a Linkerd pod whose spec JSON fails corev1.PodSpec unmarshaling while matching LIKE '%proxy%'.
	require.NoError(t, db.Create(&meshsyncmodel.KubernetesResource{
		ID:        "pod-linkerd-bad",
		ClusterID: "cluster-err",
		Kind:      "Pod",
	}).Error)
	require.NoError(t, db.Create(&meshsyncmodel.KubernetesResourceObjectMeta{
		ID:        "pod-linkerd-bad",
		ClusterID: "cluster-err",
		Name:      "web-bad",
		Namespace: "linkerd-system",
		UID:       "uid-pod-linkerd-bad",
	}).Error)
	require.NoError(t, db.Create(&meshsyncmodel.KubernetesResourceSpec{
		ID:        "pod-linkerd-bad",
		Attribute: `{"containers":"proxy"}`,
	}).Error)
	require.NoError(t, db.Create(&meshsyncmodel.KubernetesResourceStatus{
		ID:        "pod-linkerd-bad",
		Attribute: `{"containerStatuses":[{"name":"linkerd-proxy"}]}`,
	}).Error)

	provider := &mockProvider{dbHandler: db}
	mw := dataloader.Middleware(func(ctx context.Context) models.GenericPersisterGetter {
		return provider
	})
	var loader *dataloader.Loaders
	mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		loader = dataloader.For(r.Context())
	})).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/graphql", nil))

	// Istio caller succeeds despite the corrupt Linkerd pod on the same cluster.
	istioRes, err := loader.DataPlaneLoader.Load("cluster-err", []model.MeshType{model.MeshTypeIstio})
	require.NoError(t, err)
	require.Len(t, istioRes, 1)
	assert.Equal(t, "istio", istioRes[0].Name)
	require.Len(t, istioRes[0].Proxies, 1)
	assert.Equal(t, "gw-ok", istioRes[0].Proxies[0].ControlPlaneMemberName)

	// Linkerd caller still receives the decode error for the affected selector.
	_, err = loader.DataPlaneLoader.Load("cluster-err", []model.MeshType{model.MeshTypeLinkerd})
	require.Error(t, err)
}

func TestDataPlaneDataLoader_InFlightCoalescing(t *testing.T) {
	db, _ := setupTestDB(t)
	t.Cleanup(func() { _ = db.DBClose() })

	seedDataPlanePod(t, db, "pod-inflight", "cluster-inflight", "gw-inflight", "istio-system", "istio-proxy", "docker.io/istio/proxyv2:1.20.0")
	provider := &mockProvider{dbHandler: db}

	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	var dispatchCalls int64

	mw := dataloader.Middleware(func(ctx context.Context) models.GenericPersisterGetter {
		if atomic.AddInt64(&dispatchCalls, 1) == 1 {
			close(entered)
			<-release
		}
		return provider
	})
	var loader *dataloader.Loaders
	mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		loader = dataloader.For(r.Context())
	})).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/graphql", nil))

	var wg sync.WaitGroup
	results := make(chan []*model.DataPlane, 2)
	errs := make(chan error, 2)

	wg.Add(1)
	go func() {
		defer wg.Done()
		res, err := loader.DataPlaneLoader.Load("cluster-inflight", []model.MeshType{model.MeshTypeIstio})
		errs <- err
		results <- res
	}()

	<-entered
	wg.Add(1)
	go func() {
		defer wg.Done()
		res, err := loader.DataPlaneLoader.Load("cluster-inflight", []model.MeshType{model.MeshTypeIstio})
		errs <- err
		results <- res
	}()

	// Give the second goroutine time to attach to inFlight before releasing the first query.
	time.Sleep(15 * time.Millisecond)
	close(release)
	wg.Wait()
	close(errs)
	close(results)

	for err := range errs {
		require.NoError(t, err)
	}
	assert.Equal(t, int64(1), atomic.LoadInt64(&dispatchCalls), "in-flight cluster must coalesce duplicate callers into one DB dispatch")
	for res := range results {
		require.Len(t, res, 1)
		assert.Equal(t, "gw-inflight", res[0].Proxies[0].ControlPlaneMemberName)
	}
}
