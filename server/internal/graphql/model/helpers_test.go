package model_test

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/meshery/meshery/server/internal/graphql/model"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/encoding"
	meshsyncmodel "github.com/meshery/meshsync/pkg/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
	corev1 "k8s.io/api/core/v1"
)

// mockPersister is a lightweight stub implementing models.GenericPersisterGetter.
type mockPersister struct {
	dbHandler *database.Handler
}

func (m *mockPersister) GetGenericPersister() *database.Handler {
	return m.dbHandler
}

type modelQueryCountingLogger struct {
	count *int64
}

func (l *modelQueryCountingLogger) LogMode(level gormlogger.LogLevel) gormlogger.Interface { return l }
func (l *modelQueryCountingLogger) Info(context.Context, string, ...interface{})           {}
func (l *modelQueryCountingLogger) Warn(context.Context, string, ...interface{})           {}
func (l *modelQueryCountingLogger) Error(context.Context, string, ...interface{})          {}
func (l *modelQueryCountingLogger) Trace(_ context.Context, _ time.Time, _ func() (string, int64), _ error) {
	atomic.AddInt64(l.count, 1)
}

func openTestDB(t *testing.T, log gormlogger.Interface) *database.Handler {
	t.Helper()
	cfg := &gorm.Config{}
	if log != nil {
		cfg.Logger = log
	}
	gdb, err := gorm.Open(sqlite.Open(":memory:"), cfg)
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

func setupTestDB(t *testing.T) *database.Handler {
	t.Helper()
	return openTestDB(t, nil)
}

func setupCountingTestDB(t *testing.T) (*database.Handler, *int64) {
	t.Helper()
	var queryCount int64
	return openTestDB(t, &modelQueryCountingLogger{count: &queryCount}), &queryCount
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

func TestGetAddonsState_EmptyClusterIDs_NoDBQueries(t *testing.T) {
	db, queryCount := setupCountingTestDB(t)
	persister := &mockPersister{dbHandler: db}
	ctx := context.Background()

	require.NoError(t, db.Create(&meshsyncmodel.KubernetesResource{
		ID:        "svc-grafana-1",
		ClusterID: "cluster-1",
		Kind:      "Service",
		KubernetesResourceMeta: &meshsyncmodel.KubernetesResourceObjectMeta{
			ID:        "svc-grafana-1",
			Name:      "grafana",
			Namespace: "istio-system",
			ClusterID: "cluster-1",
		},
		Spec:   &meshsyncmodel.KubernetesResourceSpec{ID: "svc-grafana-1", Attribute: `{}`},
		Status: &meshsyncmodel.KubernetesResourceStatus{ID: "svc-grafana-1", Attribute: `{}`},
	}).Error)

	for _, tc := range []struct {
		name string
		cids []string
	}{
		{name: "nil cluster IDs", cids: nil},
		{name: "empty slice", cids: []string{}},
		{name: "blank cluster IDs only", cids: []string{""}},
		{name: "whitespace-only cluster IDs", cids: []string{" ", "\t\n "}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			atomic.StoreInt64(queryCount, 0)
			addons, err := model.GetAddonsState(ctx, model.AllMeshType, persister, tc.cids)
			require.NoError(t, err)
			assert.NotNil(t, addons)
			assert.Empty(t, addons)
			assert.Zero(t, atomic.LoadInt64(queryCount), "expected zero DB queries for %s", tc.name)
		})
	}

	// Sanity check: non-empty cluster ID queries the DB and finds the seeded addon.
	atomic.StoreInt64(queryCount, 0)
	addons, err := model.GetAddonsState(ctx, []model.MeshType{model.MeshTypeIstio}, persister, []string{"cluster-1"})
	require.NoError(t, err)
	require.Len(t, addons, 1)
	assert.Equal(t, "grafana", addons[0].Name)
	assert.Positive(t, atomic.LoadInt64(queryCount))
}

func TestGetControlPlaneState_EmptyClusterIDs_NoDBQueries(t *testing.T) {
	db, queryCount := setupCountingTestDB(t)
	persister := &mockPersister{dbHandler: db}
	ctx := context.Background()

	specBytes, err := encoding.Marshal(corev1.PodSpec{
		Containers: []corev1.Container{{Name: "discovery", Image: "docker.io/istio/pilot:1.20.0"}},
	})
	require.NoError(t, err)
	statusBytes, err := encoding.Marshal(corev1.PodStatus{Phase: corev1.PodRunning})
	require.NoError(t, err)

	require.NoError(t, db.Create(&meshsyncmodel.KubernetesResource{
		ID:        "pod-istiod-1",
		ClusterID: "cluster-1",
		Kind:      "Pod",
		KubernetesResourceMeta: &meshsyncmodel.KubernetesResourceObjectMeta{
			ID:        "pod-istiod-1",
			Name:      "istiod-1",
			Namespace: "istio-system",
			ClusterID: "cluster-1",
		},
		Spec:   &meshsyncmodel.KubernetesResourceSpec{ID: "pod-istiod-1", Attribute: string(specBytes)},
		Status: &meshsyncmodel.KubernetesResourceStatus{ID: "pod-istiod-1", Attribute: string(statusBytes)},
	}).Error)

	for _, tc := range []struct {
		name string
		cids []string
	}{
		{name: "nil cluster IDs", cids: nil},
		{name: "empty slice", cids: []string{}},
		{name: "blank cluster IDs only", cids: []string{""}},
		{name: "whitespace-only cluster IDs", cids: []string{" ", "\t\n "}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			atomic.StoreInt64(queryCount, 0)
			cpState, err := model.GetControlPlaneState(ctx, model.AllMeshType, persister, tc.cids)
			require.NoError(t, err)
			require.Len(t, cpState, len(model.AllMeshType))
			for i, selector := range model.AllMeshType {
				assert.Equal(t, strings.ToLower(selector.String()), cpState[i].Name)
				assert.NotNil(t, cpState[i].Members)
				assert.Empty(t, cpState[i].Members)
			}
			assert.Zero(t, atomic.LoadInt64(queryCount), "expected zero DB queries for %s", tc.name)
		})
	}

	// Sanity check: non-empty cluster ID queries the DB and returns the seeded member.
	atomic.StoreInt64(queryCount, 0)
	cpState, err := model.GetControlPlaneState(ctx, []model.MeshType{model.MeshTypeIstio}, persister, []string{"cluster-1"})
	require.NoError(t, err)
	require.Len(t, cpState, 1)
	require.Len(t, cpState[0].Members, 1)
	assert.Equal(t, "istiod-1", cpState[0].Members[0].Name)
	assert.Positive(t, atomic.LoadInt64(queryCount))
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
