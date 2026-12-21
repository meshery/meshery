package model_test

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/meshery/meshery/server/internal/graphql/model"
	"github.com/meshery/meshkit/database"
	meshsyncmodel "github.com/meshery/meshsync/pkg/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// mockPersister is a lightweight stub implementing models.GenericPersisterGetter.
type mockPersister struct {
	dbHandler *database.Handler
}

func (m *mockPersister) GetGenericPersister() *database.Handler {
	return m.dbHandler
}

func setupTestDB(t *testing.T) *database.Handler {
	t.Helper()
	gdb, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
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

	return &database.Handler{DB: gdb}
}

func TestHelpers_NilProviderSafety(t *testing.T) {
	ctx := context.Background()

	// 1. GetControlPlaneState with nil provider
	cpState, err := model.GetControlPlaneState(ctx, model.AllMeshType, nil, []string{"c1"})
	assert.NoError(t, err)
	assert.Len(t, cpState, len(model.AllMeshType))
	for _, cp := range cpState {
		assert.Empty(t, cp.Members)
	}

	// GetControlPlaneState with nil provider and empty cids
	cpStateEmptyCids, err := model.GetControlPlaneState(ctx, model.AllMeshType, nil, []string{})
	assert.NoError(t, err)
	assert.Empty(t, cpStateEmptyCids)

	// 2. BatchGetControlPlaneState with nil provider
	batchCp, err := model.BatchGetControlPlaneState(ctx, model.AllMeshType, nil, []string{"c1"})
	assert.NoError(t, err)
	assert.NotNil(t, batchCp)
	assert.Empty(t, batchCp["c1"])

	// 3. GetAddonsState with nil provider
	addons, err := model.GetAddonsState(ctx, model.AllMeshType, nil, []string{"c1"})
	assert.NoError(t, err)
	assert.Empty(t, addons)

	// BatchGetAddonsState with nil provider
	batchAddons, err := model.BatchGetAddonsState(ctx, model.AllMeshType, nil, []string{"c1"})
	assert.NoError(t, err)
	assert.NotNil(t, batchAddons)
	assert.Empty(t, batchAddons["c1"])

	// 4. GetDataPlaneState with nil provider
	dpState, err := model.GetDataPlaneState(ctx, model.AllMeshType, nil, []string{"c1"})
	assert.NoError(t, err)
	assert.Empty(t, dpState)

	// 5. SelectivelyFetchNamespaces with nil provider
	namespaces, err := model.SelectivelyFetchNamespaces([]string{"c1"}, nil)
	assert.NoError(t, err)
	assert.Empty(t, namespaces)
}

func TestHelpers_LightweightStubExecution(t *testing.T) {
	db := setupTestDB(t)
	persister := &mockPersister{dbHandler: db}
	ctx := context.Background()

	// 1. GetControlPlaneState with lightweight stub
	cpState, err := model.GetControlPlaneState(ctx, model.AllMeshType, persister, []string{"cluster-1"})
	assert.NoError(t, err)
	assert.Len(t, cpState, len(model.AllMeshType))
	for _, cp := range cpState {
		assert.Empty(t, cp.Members)
	}

	// 2. BatchGetControlPlaneState with lightweight stub
	batchMap, err := model.BatchGetControlPlaneState(ctx, model.AllMeshType, persister, []string{"cluster-1"})
	assert.NoError(t, err)
	assert.NotNil(t, batchMap)
	assert.Len(t, batchMap["cluster-1"], len(model.AllMeshType))
	for _, cp := range batchMap["cluster-1"] {
		assert.Empty(t, cp.Members)
	}

	// 3. GetAddonsState with lightweight stub
	addons, err := model.GetAddonsState(ctx, model.AllMeshType, persister, []string{"cluster-1"})
	assert.NoError(t, err)
	assert.Empty(t, addons)

	// BatchGetAddonsState with lightweight stub
	batchAddonsMap, err := model.BatchGetAddonsState(ctx, model.AllMeshType, persister, []string{"cluster-1"})
	assert.NoError(t, err)
	assert.NotNil(t, batchAddonsMap)
	assert.Empty(t, batchAddonsMap["cluster-1"])

	// 4. GetDataPlaneState with lightweight stub
	dp, err := model.GetDataPlaneState(ctx, model.AllMeshType, persister, []string{"cluster-1"})
	assert.NoError(t, err)
	assert.Empty(t, dp)

	// 5. SelectivelyFetchNamespaces with lightweight stub
	ns, err := model.SelectivelyFetchNamespaces([]string{"cluster-1"}, persister)
	assert.NoError(t, err)
	assert.Empty(t, ns)
}

func TestGetState_DuplicateSelectors(t *testing.T) {
	db := setupTestDB(t)
	persister := &mockPersister{dbHandler: db}
	ctx := context.Background()

	require.NoError(t, db.Create(&meshsyncmodel.KubernetesResource{
		ID:        "svc-grafana",
		ClusterID: "cluster-1",
		Kind:      "Service",
	}).Error)
	require.NoError(t, db.Create(&meshsyncmodel.KubernetesResourceObjectMeta{
		ID:        "svc-grafana",
		Name:      "grafana",
		Namespace: "istio-system",
	}).Error)

	selectors := []model.MeshType{model.MeshTypeIstio, model.MeshTypeIstio}
	controlPlanes, err := model.GetControlPlaneState(ctx, selectors, persister, []string{"cluster-1"})
	require.NoError(t, err)
	require.Len(t, controlPlanes, 1)
	assert.Equal(t, "istio", controlPlanes[0].Name)

	addons, err := model.GetAddonsState(ctx, selectors, persister, []string{"cluster-1"})
	require.NoError(t, err)
	require.Len(t, addons, 1)
	assert.Equal(t, "grafana", addons[0].Name)
	assert.Equal(t, "ISTIO", addons[0].Owner)
}

func TestSelectivelyFetchNamespaces_SkipsMissingAndEmptyObjectMeta(t *testing.T) {
	db := setupTestDB(t)
	persister := &mockPersister{dbHandler: db}

	// Valid namespace in cluster-1
	require.NoError(t, db.Create(&meshsyncmodel.KubernetesResource{
		ID:        "ns-1",
		Kind:      "Namespace",
		ClusterID: "cluster-1",
	}).Error)
	require.NoError(t, db.Create(&meshsyncmodel.KubernetesResourceObjectMeta{
		ID:   "ns-1",
		Name: "default",
	}).Error)

	// Second valid namespace in cluster-1
	require.NoError(t, db.Create(&meshsyncmodel.KubernetesResource{
		ID:        "ns-2",
		Kind:      "Namespace",
		ClusterID: "cluster-1",
	}).Error)
	require.NoError(t, db.Create(&meshsyncmodel.KubernetesResourceObjectMeta{
		ID:   "ns-2",
		Name: "kube-system",
	}).Error)

	// Same namespace name in cluster-2 to verify deduplication
	require.NoError(t, db.Create(&meshsyncmodel.KubernetesResource{
		ID:        "ns-3",
		Kind:      "Namespace",
		ClusterID: "cluster-2",
	}).Error)
	require.NoError(t, db.Create(&meshsyncmodel.KubernetesResourceObjectMeta{
		ID:   "ns-3",
		Name: "default",
	}).Error)

	// Orphaned Namespace resource with no matching kubernetes_resource_object_meta row
	require.NoError(t, db.Create(&meshsyncmodel.KubernetesResource{
		ID:        "ns-orphan",
		Kind:      "Namespace",
		ClusterID: "cluster-1",
	}).Error)

	// Namespace resource with empty name in object metadata
	require.NoError(t, db.Create(&meshsyncmodel.KubernetesResource{
		ID:        "ns-empty",
		Kind:      "Namespace",
		ClusterID: "cluster-1",
	}).Error)
	require.NoError(t, db.Create(&meshsyncmodel.KubernetesResourceObjectMeta{
		ID:   "ns-empty",
		Name: "",
	}).Error)

	// Non-namespace resource in cluster-1 should be excluded
	require.NoError(t, db.Create(&meshsyncmodel.KubernetesResource{
		ID:        "pod-1",
		Kind:      "Pod",
		ClusterID: "cluster-1",
	}).Error)
	require.NoError(t, db.Create(&meshsyncmodel.KubernetesResourceObjectMeta{
		ID:   "pod-1",
		Name: "nginx-pod",
	}).Error)

	// Namespace in an unrelated cluster should be excluded
	require.NoError(t, db.Create(&meshsyncmodel.KubernetesResource{
		ID:        "ns-other",
		Kind:      "Namespace",
		ClusterID: "cluster-3",
	}).Error)
	require.NoError(t, db.Create(&meshsyncmodel.KubernetesResourceObjectMeta{
		ID:   "ns-other",
		Name: "other-cluster-ns",
	}).Error)

	namespaces, err := model.SelectivelyFetchNamespaces([]string{"cluster-1", "cluster-2"}, persister)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"default", "kube-system"}, namespaces)
}

func TestSelectivelyFetchNamespaces_EmptyClusterIDs(t *testing.T) {
	db := setupTestDB(t)
	persister := &mockPersister{dbHandler: db}

	for _, cids := range [][]string{nil, {}} {
		namespaces, err := model.SelectivelyFetchNamespaces(cids, persister)
		require.NoError(t, err)
		assert.NotNil(t, namespaces)
		assert.Empty(t, namespaces)
	}
}

func TestSelectivelyFetchNamespaces_NilPersisterHandler(t *testing.T) {
	persister := &mockPersister{dbHandler: nil}

	namespaces, err := model.SelectivelyFetchNamespaces([]string{"cluster-1"}, persister)
	require.NoError(t, err)
	assert.NotNil(t, namespaces)
	assert.Empty(t, namespaces)
}

func TestSelectivelyFetchNamespaces_NilInnerDB(t *testing.T) {
	persister := &mockPersister{dbHandler: &database.Handler{DB: nil}}

	namespaces, err := model.SelectivelyFetchNamespaces([]string{"cluster-1"}, persister)
	require.NoError(t, err)
	assert.NotNil(t, namespaces)
	assert.Empty(t, namespaces)
}

func TestHelpers_EmptyClusterIDsShortCircuitZeroQueries(t *testing.T) {
	db := setupTestDB(t)
	t.Cleanup(func() {
		_ = db.DBClose()
	})
	persister := &mockPersister{dbHandler: db}
	ctx := context.Background()

	// Seed rows to prove empty cluster IDs short-circuit rather than scanning and discarding.
	require.NoError(t, db.Create(&meshsyncmodel.KubernetesResource{
		ID:        "pod-seed",
		Kind:      "Pod",
		ClusterID: "cluster-1",
	}).Error)
	require.NoError(t, db.Create(&meshsyncmodel.KubernetesResourceObjectMeta{
		ID:        "pod-seed",
		Name:      "istiod",
		Namespace: "istio-system",
		ClusterID: "cluster-1",
	}).Error)

	var queryCount int64
	require.NoError(t, db.Callback().Query().Before("gorm:query").Register("test:count_empty_cid_queries", func(tx *gorm.DB) {
		atomic.AddInt64(&queryCount, 1)
	}))
	require.NoError(t, db.Callback().Row().Before("gorm:row").Register("test:count_empty_cid_rows", func(tx *gorm.DB) {
		atomic.AddInt64(&queryCount, 1)
	}))

	for _, emptyCIDs := range [][]string{nil, {}, {""}, {" ", "\t\n "}} {
		atomic.StoreInt64(&queryCount, 0)

		cpState, err := model.GetControlPlaneState(ctx, model.AllMeshType, persister, emptyCIDs)
		require.NoError(t, err)
		assert.NotNil(t, cpState)
		assert.Empty(t, cpState)

		addons, err := model.GetAddonsState(ctx, model.AllMeshType, persister, emptyCIDs)
		require.NoError(t, err)
		assert.NotNil(t, addons)
		assert.Empty(t, addons)

		dpState, err := model.GetDataPlaneState(ctx, model.AllMeshType, persister, emptyCIDs)
		require.NoError(t, err)
		assert.NotNil(t, dpState)
		assert.Empty(t, dpState)

		namespaces, err := model.SelectivelyFetchNamespaces(emptyCIDs, persister)
		require.NoError(t, err)
		assert.NotNil(t, namespaces)
		assert.Empty(t, namespaces)

		assert.Equal(t, int64(0), atomic.LoadInt64(&queryCount), "empty cluster IDs %v must execute 0 SQL queries", emptyCIDs)
	}
}

func TestDedupClusterIDs(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   []string
		want []string
	}{
		{name: "nil input", in: nil, want: []string{}},
		{name: "empty input", in: []string{}, want: []string{}},
		{name: "blank and whitespace-only", in: []string{"", " ", "\t\n "}, want: []string{}},
		{name: "preserves order and deduplicates", in: []string{"c2", "c1", "c2", "c3", "c1"}, want: []string{"c2", "c1", "c3"}},
		{name: "trims surrounding whitespace and merges duplicates", in: []string{" c1 ", "", "  ", "c1", "\tc2\n", "c2"}, want: []string{"c1", "c2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := model.DedupClusterIDs(tc.in)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestGetControlPlaneState_UnmatchedClusterInitializesEmptyMembers(t *testing.T) {
	db := setupTestDB(t)
	persister := &mockPersister{dbHandler: db}

	cpState, err := model.GetControlPlaneState(context.Background(), model.AllMeshType, persister, []string{"missing-cluster"})
	require.NoError(t, err)
	require.Len(t, cpState, len(model.AllMeshType))
	for _, cp := range cpState {
		assert.NotNil(t, cp.Members)
		assert.Empty(t, cp.Members)
	}
}
