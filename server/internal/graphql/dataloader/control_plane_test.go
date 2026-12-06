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
	meshsyncmodel "github.com/meshery/meshsync/pkg/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

type mockProvider struct {
	dbHandler *database.Handler
}

func (m *mockProvider) GetGenericPersister() *database.Handler {
	return m.dbHandler
}

type queryCountingLogger struct {
	count *int64
}

func (l *queryCountingLogger) LogMode(level gormlogger.LogLevel) gormlogger.Interface {
	return l
}
func (l *queryCountingLogger) Info(ctx context.Context, s string, i ...interface{})  {}
func (l *queryCountingLogger) Warn(ctx context.Context, s string, i ...interface{})  {}
func (l *queryCountingLogger) Error(ctx context.Context, s string, i ...interface{}) {}
func (l *queryCountingLogger) Trace(ctx context.Context, begin time.Time, fc func() (sql string, rowsAffected int64), err error) {
	atomic.AddInt64(l.count, 1)
}

func setupTestDB(t *testing.T) (*database.Handler, *int64) {
	t.Helper()
	var queryCount int64
	gdb, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger: &queryCountingLogger{count: &queryCount},
	})
	require.NoError(t, err)

	sqlDB, err := gdb.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)

	err = gdb.AutoMigrate(
		&meshsyncmodel.KubernetesKeyValue{},
		&meshsyncmodel.KubernetesResource{},
		&meshsyncmodel.KubernetesResourceSpec{},
		&meshsyncmodel.KubernetesResourceStatus{},
		&meshsyncmodel.KubernetesResourceObjectMeta{},
	)
	require.NoError(t, err)

	return &database.Handler{DB: gdb}, &queryCount
}

func seedPod(t *testing.T, db *database.Handler, id, clusterID, name, namespace, containerImage string) {
	t.Helper()
	res := meshsyncmodel.KubernetesResource{
		ID:        id,
		ClusterID: clusterID,
		Kind:      "Pod",
	}
	require.NoError(t, db.Create(&res).Error)

	meta := meshsyncmodel.KubernetesResourceObjectMeta{
		ID:           id,
		Name:         name,
		Namespace:    namespace,
		GenerateName: name + "-123",
	}
	require.NoError(t, db.Create(&meta).Error)

	spec := meshsyncmodel.KubernetesResourceSpec{
		ID:        id,
		Attribute: `{"containers":[{"name":"istiod","image":"` + containerImage + `"}]}`,
	}
	require.NoError(t, db.Create(&spec).Error)
}

func TestControlPlaneDataLoader_BatchingAndQueryReduction(t *testing.T) {
	dbHandler, queryCount := setupTestDB(t)

	// Seed 5 clusters with Istio pods
	clusterIDs := []string{"cluster-1", "cluster-2", "cluster-3", "cluster-4", "cluster-5"}
	for _, cid := range clusterIDs {
		seedPod(t, dbHandler, "pod-"+cid, cid, "istiod-"+cid, "istio-system", "docker.io/istio/pilot:1.20.0")
	}

	prov := &mockProvider{dbHandler: dbHandler}
	selectors := model.AllMeshType

	// 1. Without DataLoader (Legacy N queries pattern):
	// Loops over each cluster ID and runs separate queries for each.
	atomic.StoreInt64(queryCount, 0)
	for _, cid := range clusterIDs {
		_, err := model.GetControlPlaneState(context.Background(), selectors, prov, []string{cid})
		require.NoError(t, err)
	}
	queriesWithoutLoader := atomic.LoadInt64(queryCount)

	// 2. With DataLoader (Batched single query pattern):
	atomic.StoreInt64(queryCount, 0)
	ctx := context.Background()
	loaderMiddleware := dataloader.Middleware(func(ctx context.Context) models.GenericPersisterGetter {
		return prov
	})

	var loader *dataloader.Loaders
	// Simulate request lifecycle
	handler := loaderMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		loader = dataloader.For(r.Context())
	}))
	req := httptest.NewRequest("POST", "/graphql", nil)
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	require.NotNil(t, loader)
	require.NotNil(t, loader.ControlPlaneLoader)

	// Load all 5 clusters via DataLoader
	result, err := loader.ControlPlaneLoader.LoadMany(clusterIDs, selectors)
	require.NoError(t, err)
	assert.Len(t, result, 5)

	// Verify each cluster has its control plane
	for _, cid := range clusterIDs {
		cps := result[cid]
		require.NotEmpty(t, cps, "expected control planes for %s", cid)
		var istioCp *model.ControlPlane
		for _, cp := range cps {
			if cp.Name == "istio" {
				istioCp = cp
				break
			}
		}
		require.NotNil(t, istioCp, "expected istio control plane for %s", cid)
		require.NotEmpty(t, istioCp.Members)
		assert.Equal(t, "istiod-"+cid, istioCp.Members[0].Name)
	}

	queriesWithLoader := atomic.LoadInt64(queryCount)

	t.Logf("Query count without DataLoader (N=5): %d", queriesWithoutLoader)
	t.Logf("Query count with DataLoader (N=5): %d", queriesWithLoader)

	// DataLoader should execute O(1) batched SQL queries (1 Pod query + 2 Preloads: KubernetesResourceMeta, Spec)
	assert.Less(t, queriesWithLoader, queriesWithoutLoader, "DataLoader should reduce query count from O(N) to O(1)")
	assert.LessOrEqual(t, queriesWithLoader, int64(3), "ControlPlaneLoader should issue at most 3 SQL queries regardless of cluster/selector count")

	// 3. Cache Test: Loading the same clusters again in the same request should result in 0 new queries
	atomic.StoreInt64(queryCount, 0)
	cachedResult, err := loader.ControlPlaneLoader.LoadMany(clusterIDs, selectors)
	require.NoError(t, err)
	assert.Len(t, cachedResult, 5)

	queriesFromCache := atomic.LoadInt64(queryCount)
	assert.Equal(t, int64(0), queriesFromCache, "Subsequent lookups within the same request must be served from cache with 0 queries")
}

func TestControlPlaneDataLoader_SelectorIsolation(t *testing.T) {
	dbHandler, _ := setupTestDB(t)

	// Seed cluster-iso with both an Istio pod and a Linkerd pod
	seedPod(t, dbHandler, "pod-istio", "cluster-iso", "istiod-iso", "istio-system", "docker.io/istio/pilot:1.20.0")
	seedPod(t, dbHandler, "pod-linkerd", "cluster-iso", "linkerd-controller", "linkerd-system", "docker.io/linkerd/controller:2.14.0")

	prov := &mockProvider{dbHandler: dbHandler}
	middleware := dataloader.Middleware(func(ctx context.Context) models.GenericPersisterGetter {
		return prov
	})

	var loader *dataloader.Loaders
	handler := middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		loader = dataloader.For(r.Context())
	}))

	ctx := context.Background()
	req := httptest.NewRequest("POST", "/graphql", nil).WithContext(ctx)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	require.NotNil(t, loader)
	require.NotNil(t, loader.ControlPlaneLoader)

	// First load for Istio
	istioResults, err := loader.ControlPlaneLoader.Load("cluster-iso", []model.MeshType{model.MeshTypeIstio})
	require.NoError(t, err)
	require.NotEmpty(t, istioResults)

	var istioCp *model.ControlPlane
	for _, cp := range istioResults {
		if cp.Name == "istio" {
			istioCp = cp
			break
		}
	}
	require.NotNil(t, istioCp, "expected istio control plane")
	require.NotEmpty(t, istioCp.Members)
	assert.Equal(t, "istiod-iso", istioCp.Members[0].Name)

	// Second load for Linkerd within the same request lifecycle (reusing cache/batch loader)
	linkerdResults, err := loader.ControlPlaneLoader.Load("cluster-iso", []model.MeshType{model.MeshTypeLinkerd})
	require.NoError(t, err)
	require.NotEmpty(t, linkerdResults)

	var linkerdCp *model.ControlPlane
	for _, cp := range linkerdResults {
		if cp.Name == "linkerd" {
			linkerdCp = cp
			break
		}
	}
	require.NotNil(t, linkerdCp, "expected linkerd control plane")
	require.NotEmpty(t, linkerdCp.Members)
	assert.Equal(t, "linkerd-controller", linkerdCp.Members[0].Name)
}

func TestControlPlane_DuplicateClusterIDs(t *testing.T) {
	dbHandler, _ := setupTestDB(t)

	// Seed 1 cluster with an Istio pod
	seedPod(t, dbHandler, "pod-dup", "cluster-dup", "istiod-dup", "istio-system", "docker.io/istio/pilot:1.20.0")

	prov := &mockProvider{dbHandler: dbHandler}
	selectors := []model.MeshType{model.MeshTypeIstio}

	// Query with duplicate cluster IDs in the filter slice
	res, err := model.GetControlPlaneState(context.Background(), selectors, prov, []string{"cluster-dup", "cluster-dup"})
	require.NoError(t, err)
	require.Len(t, res, 1)
	assert.Equal(t, "istio", res[0].Name)
	// Duplicate cluster IDs must not duplicate the control plane members
	assert.Len(t, res[0].Members, 1)
	assert.Equal(t, "istiod-dup", res[0].Members[0].Name)
}

func TestBatchGetControlPlaneState_NamespacePushdownAndDuplicateSelectors(t *testing.T) {
	dbHandler, _ := setupTestDB(t)

	seedPod(t, dbHandler, "pod-cp-match", "cluster-cp-ns", "istiod-match", "istio-system", "docker.io/istio/pilot:1.20.0")
	seedPod(t, dbHandler, "pod-cp-nonmatch", "cluster-cp-ns", "app-default", "default", "docker.io/istio/pilot:1.20.0")
	seedPod(t, dbHandler, "pod-cp-other-cluster", "cluster-cp-other", "istiod-other", "istio-system", "docker.io/istio/pilot:1.20.0")

	var sqlFetchedIDs []string
	require.NoError(t, dbHandler.Callback().Query().After("gorm:query").Register("test:cp_capture_pushdown", func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "kubernetes_resources" {
			if rows, ok := tx.Statement.Dest.(*[]meshsyncmodel.KubernetesResource); ok {
				for _, r := range *rows {
					sqlFetchedIDs = append(sqlFetchedIDs, r.ID)
				}
			}
		}
	}))

	prov := &mockProvider{dbHandler: dbHandler}
	resultMap, err := model.BatchGetControlPlaneState(
		context.Background(),
		[]model.MeshType{model.MeshTypeIstio, model.MeshTypeIstio},
		prov,
		[]string{"cluster-cp-ns", "cluster-cp-ns", ""},
	)
	require.NoError(t, err)
	assert.Equal(t, []string{"pod-cp-match"}, sqlFetchedIDs, "SQL cluster_id and EXISTS namespace pushdown must exclude non-matching clusters and namespaces")
	cps := resultMap["cluster-cp-ns"]
	require.Len(t, cps, 1, "duplicate selectors must be deduplicated")
	assert.Equal(t, "istio", cps[0].Name)
	require.Len(t, cps[0].Members, 1)
	assert.Equal(t, "istiod-match", cps[0].Members[0].Name)
}

func TestBatchGetControlPlaneState_MissingSpecSkippedSafely(t *testing.T) {
	dbHandler, _ := setupTestDB(t)

	seedPod(t, dbHandler, "pod-cp-nil-spec", "cluster-cp-nil", "istiod-nil", "istio-system", "docker.io/istio/pilot:1.20.0")
	require.NoError(t, dbHandler.Exec("DELETE FROM kubernetes_resource_specs WHERE id = ?", "pod-cp-nil-spec").Error)

	prov := &mockProvider{dbHandler: dbHandler}
	resultMap, err := model.BatchGetControlPlaneState(
		context.Background(),
		[]model.MeshType{model.MeshTypeIstio},
		prov,
		[]string{"cluster-cp-nil"},
	)
	require.NoError(t, err)
	require.Len(t, resultMap["cluster-cp-nil"], 1)
	assert.Empty(t, resultMap["cluster-cp-nil"][0].Members)
}

func TestControlPlaneDataLoader_ClusterScopedDecodeError(t *testing.T) {
	dbHandler, queryCount := setupTestDB(t)

	// Seed cluster-bad with a corrupt PodSpec JSON and cluster-good with a healthy Istio pod.
	require.NoError(t, dbHandler.Create(&meshsyncmodel.KubernetesResource{
		ID:        "pod-cp-bad",
		ClusterID: "cluster-cp-bad",
		Kind:      "Pod",
	}).Error)
	require.NoError(t, dbHandler.Create(&meshsyncmodel.KubernetesResourceObjectMeta{
		ID:        "pod-cp-bad",
		ClusterID: "cluster-cp-bad",
		Name:      "istiod-bad",
		Namespace: "istio-system",
		UID:       "uid-pod-cp-bad",
	}).Error)
	require.NoError(t, dbHandler.Create(&meshsyncmodel.KubernetesResourceSpec{
		ID:        "pod-cp-bad",
		Attribute: `{"containers":"invalid"}`,
	}).Error)

	seedPod(t, dbHandler, "pod-cp-good", "cluster-cp-good", "istiod-good", "istio-system", "docker.io/istio/pilot:1.20.0")

	prov := &mockProvider{dbHandler: dbHandler}
	middleware := dataloader.Middleware(func(ctx context.Context) models.GenericPersisterGetter {
		return prov
	})
	var loader *dataloader.Loaders
	middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		loader = dataloader.For(r.Context())
	})).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "/graphql", nil))

	// A batch containing both cluster-cp-bad and cluster-cp-good fails LoadMany for the caller requesting both,
	// while caching cluster-cp-good's healthy result so a cluster-cp-good-only caller succeeds without failing.
	atomic.StoreInt64(queryCount, 0)
	_, err := loader.ControlPlaneLoader.LoadMany([]string{"cluster-cp-bad", "cluster-cp-good"}, []model.MeshType{model.MeshTypeIstio})
	require.Error(t, err)
	queriesAfterBatch := atomic.LoadInt64(queryCount)

	goodRes, err := loader.ControlPlaneLoader.Load("cluster-cp-good", []model.MeshType{model.MeshTypeIstio})
	require.NoError(t, err)
	assert.Equal(t, queriesAfterBatch, atomic.LoadInt64(queryCount), "healthy cluster result must be served from cache without extra DB queries")
	var istioCp *model.ControlPlane
	for _, cp := range goodRes {
		if cp.Name == "istio" {
			istioCp = cp
			break
		}
	}
	require.NotNil(t, istioCp)
	require.Len(t, istioCp.Members, 1)
	assert.Equal(t, "istiod-good", istioCp.Members[0].Name)
}

func TestBatchGetControlPlaneState_FreshMemberInstancesPerMeshType(t *testing.T) {
	dbHandler, _ := setupTestDB(t)
	seedPod(t, dbHandler, "pod-fresh", "cluster-fresh", "istiod-fresh", "istio-system", "docker.io/istio/pilot:1.20.0")

	prov := &mockProvider{dbHandler: dbHandler}
	resultMap, err := model.BatchGetControlPlaneState(
		context.Background(),
		[]model.MeshType{model.MeshTypeAllMesh, model.MeshTypeIstio},
		prov,
		[]string{"cluster-fresh"},
	)
	require.NoError(t, err)
	cps := resultMap["cluster-fresh"]
	require.Len(t, cps, 2)

	var allMeshMember, istioMember *model.ControlPlaneMember
	for _, cp := range cps {
		require.Len(t, cp.Members, 1)
		switch cp.Name {
		case "all_mesh":
			allMeshMember = cp.Members[0]
		case "istio":
			istioMember = cp.Members[0]
		}
	}
	require.NotNil(t, allMeshMember)
	require.NotNil(t, istioMember)
	assert.NotSame(t, allMeshMember, istioMember, "each mesh type must receive a freshly allocated ControlPlaneMember instance")

	allMeshMember.Version = "mutated"
	assert.Equal(t, "1.20.0", istioMember.Version, "mutating one mesh type's member must not affect another mesh type")
}

func TestControlPlaneDataLoader_InFlightCoalescing(t *testing.T) {
	dbHandler, _ := setupTestDB(t)
	seedPod(t, dbHandler, "pod-cp-inflight", "cluster-cp-inflight", "istiod-inflight", "istio-system", "docker.io/istio/pilot:1.20.0")
	prov := &mockProvider{dbHandler: dbHandler}

	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	var dispatchCalls int64

	middleware := dataloader.Middleware(func(ctx context.Context) models.GenericPersisterGetter {
		if atomic.AddInt64(&dispatchCalls, 1) == 1 {
			close(entered)
			<-release
		}
		return prov
	})

	var loader *dataloader.Loaders
	middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		loader = dataloader.For(r.Context())
	})).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "/graphql", nil))

	var wg sync.WaitGroup
	results := make(chan []*model.ControlPlane, 2)
	errs := make(chan error, 2)

	wg.Add(1)
	go func() {
		defer wg.Done()
		res, err := loader.ControlPlaneLoader.Load("cluster-cp-inflight", []model.MeshType{model.MeshTypeIstio})
		errs <- err
		results <- res
	}()

	<-entered
	wg.Add(1)
	go func() {
		defer wg.Done()
		res, err := loader.ControlPlaneLoader.Load("cluster-cp-inflight", []model.MeshType{model.MeshTypeIstio})
		errs <- err
		results <- res
	}()

	require.True(t, dataloader.WaitForControlPlaneInFlight(loader.ControlPlaneLoader, "cluster-cp-inflight", 2), "second caller must register in inFlight before releasing provider")
	close(release)
	wg.Wait()
	close(errs)
	close(results)

	for err := range errs {
		require.NoError(t, err)
	}
	assert.Equal(t, int64(1), atomic.LoadInt64(&dispatchCalls), "concurrent Load during in-flight dispatch must coalesce onto the single active batch")
	for res := range results {
		var istioCp *model.ControlPlane
		for _, cp := range res {
			if cp.Name == "istio" {
				istioCp = cp
				break
			}
		}
		require.NotNil(t, istioCp)
		require.Len(t, istioCp.Members, 1)
		assert.Equal(t, "istiod-inflight", istioCp.Members[0].Name)
	}
}

func TestControlPlaneDataLoader_ConcurrentBatchAndCache(t *testing.T) {
	dbHandler, queryCount := setupTestDB(t)
	seedPod(t, dbHandler, "pod-conc-c1-istio", "conc-c1", "istiod-c1", "istio-system", "docker.io/istio/pilot:1.20.0")
	seedPod(t, dbHandler, "pod-conc-c2-linkerd", "conc-c2", "linkerd-c2", "linkerd-system", "docker.io/linkerd/controller:2.14.0")

	prov := &mockProvider{dbHandler: dbHandler}
	middleware := dataloader.Middleware(func(ctx context.Context) models.GenericPersisterGetter {
		return prov
	})
	var loader *dataloader.Loaders
	middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		loader = dataloader.For(r.Context())
	})).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "/graphql", nil))

	bothQueued := make(chan struct{})
	dataloader.SetControlPlaneBeforeDispatch(loader.ControlPlaneLoader, func() {
		<-bothQueued
	})

	atomic.StoreInt64(queryCount, 0)
	const workers = 6
	var ready, wg sync.WaitGroup
	start := make(chan struct{})
	errs := make(chan error, workers*2)

	for i := 0; i < workers; i++ {
		ready.Add(2)
		wg.Add(2)

		go func() {
			defer wg.Done()
			ready.Done()
			<-start
			res, err := loader.ControlPlaneLoader.LoadMany([]string{"conc-c1", "conc-c2"}, []model.MeshType{model.MeshTypeIstio})
			if err != nil {
				errs <- err
				return
			}
			assert.Len(t, res, 2)
		}()

		go func() {
			defer wg.Done()
			ready.Done()
			<-start
			res, err := loader.ControlPlaneLoader.Load("conc-c2", []model.MeshType{model.MeshTypeLinkerd})
			if err != nil {
				errs <- err
				return
			}
			assert.NotEmpty(t, res)
		}()
	}

	ready.Wait()
	close(start)
	require.True(t, dataloader.WaitForControlPlaneQueued(loader.ControlPlaneLoader, "conc-c1", "conc-c2"), "both keys must be queued before dispatch runs")
	close(bothQueued)
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}

	queriesAfterBurst := atomic.LoadInt64(queryCount)
	assert.LessOrEqual(t, queriesAfterBurst, int64(3), "concurrent Load/LoadMany burst must coalesce into O(1) SQL queries")

	atomic.StoreInt64(queryCount, 0)
	_, err := loader.ControlPlaneLoader.LoadMany([]string{"conc-c1", "conc-c2"}, model.AllMeshType)
	require.NoError(t, err)
	assert.Equal(t, int64(0), atomic.LoadInt64(queryCount), "cached reads after concurrent burst must issue 0 DB queries")
}

func TestControlPlaneDataLoader_ConcurrentClusterScopedDecodeErrorAndRetry(t *testing.T) {
	dbHandler, _ := setupTestDB(t)

	require.NoError(t, dbHandler.Create(&meshsyncmodel.KubernetesResource{
		ID:        "pod-conc-bad",
		ClusterID: "cluster-conc-bad",
		Kind:      "Pod",
	}).Error)
	require.NoError(t, dbHandler.Create(&meshsyncmodel.KubernetesResourceObjectMeta{
		ID:        "pod-conc-bad",
		ClusterID: "cluster-conc-bad",
		Name:      "istiod-conc-bad",
		Namespace: "istio-system",
		UID:       "uid-pod-conc-bad",
	}).Error)
	require.NoError(t, dbHandler.Create(&meshsyncmodel.KubernetesResourceSpec{
		ID:        "pod-conc-bad",
		Attribute: `{"containers":"invalid"}`,
	}).Error)

	seedPod(t, dbHandler, "pod-conc-good", "cluster-conc-good", "istiod-conc-good", "istio-system", "docker.io/istio/pilot:1.20.0")

	prov := &mockProvider{dbHandler: dbHandler}
	middleware := dataloader.Middleware(func(ctx context.Context) models.GenericPersisterGetter {
		return prov
	})
	var loader *dataloader.Loaders
	middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		loader = dataloader.For(r.Context())
	})).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "/graphql", nil))

	bothQueued := make(chan struct{})
	dataloader.SetControlPlaneBeforeDispatch(loader.ControlPlaneLoader, func() {
		<-bothQueued
	})

	var wg sync.WaitGroup
	var badErr, goodErr error
	var goodRes []*model.ControlPlane

	wg.Add(2)
	go func() {
		defer wg.Done()
		_, badErr = loader.ControlPlaneLoader.Load("cluster-conc-bad", []model.MeshType{model.MeshTypeIstio})
	}()
	go func() {
		defer wg.Done()
		goodRes, goodErr = loader.ControlPlaneLoader.Load("cluster-conc-good", []model.MeshType{model.MeshTypeIstio})
	}()
	require.True(t, dataloader.WaitForControlPlaneQueued(loader.ControlPlaneLoader, "cluster-conc-bad", "cluster-conc-good"), "both clusters must be queued in the same dispatch")
	close(bothQueued)
	dataloader.SetControlPlaneBeforeDispatch(loader.ControlPlaneLoader, nil)
	wg.Wait()

	require.Error(t, badErr)
	require.NoError(t, goodErr, "healthy cluster in same batch must succeed despite sibling cluster decode error")
	var istioCp *model.ControlPlane
	for _, cp := range goodRes {
		if cp.Name == "istio" {
			istioCp = cp
			break
		}
	}
	require.NotNil(t, istioCp)
	require.Len(t, istioCp.Members, 1)
	assert.Equal(t, "istiod-conc-good", istioCp.Members[0].Name)

	// Fix the corrupt PodSpec in DB and verify decode error was not cached on cluster-conc-bad.
	require.NoError(t, dbHandler.Model(&meshsyncmodel.KubernetesResourceSpec{}).
		Where("id = ?", "pod-conc-bad").
		Update("attribute", `{"containers":[{"name":"istiod","image":"docker.io/istio/pilot:1.20.0"}]}`).Error)

	recoveredRes, err := loader.ControlPlaneLoader.Load("cluster-conc-bad", []model.MeshType{model.MeshTypeIstio})
	require.NoError(t, err, "cluster-scoped decode error must not be cached once fixed")
	var recoveredIstio *model.ControlPlane
	for _, cp := range recoveredRes {
		if cp.Name == "istio" {
			recoveredIstio = cp
			break
		}
	}
	require.NotNil(t, recoveredIstio)
	require.Len(t, recoveredIstio.Members, 1)
	assert.Equal(t, "istiod-conc-bad", recoveredIstio.Members[0].Name)
}
