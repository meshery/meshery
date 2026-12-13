package resolver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/meshery/meshery/server/internal/graphql/dataloader"
	"github.com/meshery/meshery/server/internal/graphql/model"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/encoding"
	meshsyncmodel "github.com/meshery/meshsync/pkg/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
)

func TestGetControlPlanes_AllMeshIncludesCiliumWithoutKubeSystemFalsePositives(t *testing.T) {
	db := setupResolverTestDB(t)
	t.Cleanup(func() {
		_ = db.DBClose()
	})

	seedPod := func(id, name, ns, containerName, image string) {
		specBytes, err := encoding.Marshal(corev1.PodSpec{
			Containers: []corev1.Container{{Name: containerName, Image: image}},
		})
		require.NoError(t, err)
		statusBytes, err := encoding.Marshal(corev1.PodStatus{
			Phase: corev1.PodRunning,
		})
		require.NoError(t, err)
		require.NoError(t, db.Create(&meshsyncmodel.KubernetesResource{
			ID:        id,
			Kind:      "Pod",
			ClusterID: "cluster-1",
			KubernetesResourceMeta: &meshsyncmodel.KubernetesResourceObjectMeta{
				ID:        id,
				Name:      name,
				Namespace: ns,
				UID:       "uid-" + id,
				ClusterID: "cluster-1",
			},
			Spec:   &meshsyncmodel.KubernetesResourceSpec{ID: id, Attribute: string(specBytes)},
			Status: &meshsyncmodel.KubernetesResourceStatus{ID: id, Attribute: string(statusBytes)},
		}).Error)
	}

	seedPod("cp-cilium-1", "cilium-agent-alpha", "kube-system", "cilium-agent", "quay.io/cilium/cilium:v1.15.0")
	seedPod("cp-istio-1", "istiod-1", "istio-system", "discovery", "docker.io/istio/pilot:1.20.0")
	seedPod("cp-coredns-1", "coredns-5d78c9869d-abcde", "kube-system", "coredns", "registry.k8s.io/coredns/coredns:v1.11.1")

	provider := &mockResolverProvider{dbHandler: db}
	mw := dataloader.Middleware(func(ctx context.Context) models.GenericPersisterGetter {
		return provider
	})
	var dlCtx context.Context
	mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dlCtx = r.Context()
	})).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/graphql", nil))

	r := &Resolver{}
	ciliumType := model.MeshTypeCiliumServiceMesh
	allMeshType := model.MeshTypeAllMesh

	for _, tc := range []struct {
		name string
		ctx  context.Context
	}{
		{name: "DataLoader path", ctx: dlCtx},
		{name: "non-DataLoader fallback path", ctx: context.Background()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// 1. CILIUM_SERVICE_MESH returns only the Cilium member (not coredns).
			ciliumRes, err := r.getControlPlanes(tc.ctx, provider, &model.ServiceMeshFilter{
				Type:          &ciliumType,
				K8sClusterIDs: []string{"cluster-1"},
			})
			require.NoError(t, err)
			require.Len(t, ciliumRes, 1)
			require.Len(t, ciliumRes[0].Members, 1)
			assert.Equal(t, "cilium-agent-alpha", ciliumRes[0].Members[0].Name)

			// 2. ALL_MESH returns both Cilium and Istio, and excludes coredns.
			allRes, err := r.getControlPlanes(tc.ctx, provider, &model.ServiceMeshFilter{
				Type:          &allMeshType,
				K8sClusterIDs: []string{"cluster-1"},
			})
			require.NoError(t, err)
			byName := make(map[string][]*model.ControlPlaneMember, len(allRes))
			for _, cp := range allRes {
				byName[cp.Name] = cp.Members
			}
			require.Len(t, byName["cilium_service_mesh"], 1)
			assert.Equal(t, "cilium-agent-alpha", byName["cilium_service_mesh"][0].Name)
			require.Len(t, byName["istio"], 1)
			assert.Equal(t, "istiod-1", byName["istio"][0].Name)
			for _, cp := range allRes {
				for _, member := range cp.Members {
					assert.NotEqual(t, "coredns-5d78c9869d-abcde", member.Name, "unrelated kube-system pod leaked into %s", cp.Name)
				}
			}

			// 3. filter.Type == nil behaves identically.
			nilTypeRes, err := r.getControlPlanes(tc.ctx, provider, &model.ServiceMeshFilter{
				Type:          nil,
				K8sClusterIDs: []string{"cluster-1"},
			})
			require.NoError(t, err)
			byNameNil := make(map[string][]*model.ControlPlaneMember, len(nilTypeRes))
			for _, cp := range nilTypeRes {
				byNameNil[cp.Name] = cp.Members
			}
			require.Len(t, byNameNil["cilium_service_mesh"], 1)
			assert.Equal(t, "cilium-agent-alpha", byNameNil["cilium_service_mesh"][0].Name)
			require.Len(t, byNameNil["istio"], 1)
			assert.Equal(t, "istiod-1", byNameNil["istio"][0].Name)
		})
	}
}

func TestGetControlPlanes_EmptyClusterIDs_NoDBQueries(t *testing.T) {
	db, queryCount := setupCountingResolverTestDB(t)
	t.Cleanup(func() {
		_ = db.DBClose()
	})

	specBytes, err := encoding.Marshal(corev1.PodSpec{
		Containers: []corev1.Container{{Name: "discovery", Image: "docker.io/istio/pilot:1.20.0"}},
	})
	require.NoError(t, err)
	statusBytes, err := encoding.Marshal(corev1.PodStatus{Phase: corev1.PodRunning})
	require.NoError(t, err)
	require.NoError(t, db.Create(&meshsyncmodel.KubernetesResource{
		ID:        "cp-empty-istio-1",
		Kind:      "Pod",
		ClusterID: "cluster-1",
		KubernetesResourceMeta: &meshsyncmodel.KubernetesResourceObjectMeta{
			ID:        "cp-empty-istio-1",
			Name:      "istiod-1",
			Namespace: "istio-system",
			UID:       "uid-cp-empty-istio-1",
			ClusterID: "cluster-1",
		},
		Spec:   &meshsyncmodel.KubernetesResourceSpec{ID: "cp-empty-istio-1", Attribute: string(specBytes)},
		Status: &meshsyncmodel.KubernetesResourceStatus{ID: "cp-empty-istio-1", Attribute: string(statusBytes)},
	}).Error)

	provider := &mockResolverProvider{dbHandler: db}
	mw := dataloader.Middleware(func(ctx context.Context) models.GenericPersisterGetter {
		return provider
	})
	var dlCtx context.Context
	mw(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		dlCtx = req.Context()
	})).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/graphql", nil))

	r := &Resolver{}
	allMeshType := model.MeshTypeAllMesh

	for _, ctxCase := range []struct {
		name string
		ctx  context.Context
	}{
		{name: "DataLoader context", ctx: dlCtx},
		{name: "fallback context without DataLoader", ctx: context.Background()},
	} {
		t.Run(ctxCase.name, func(t *testing.T) {
			for _, cids := range [][]string{nil, {}, {""}, {" ", "\t"}} {
				atomic.StoreInt64(queryCount, 0)
				res, err := r.getControlPlanes(ctxCase.ctx, provider, &model.ServiceMeshFilter{
					Type:          &allMeshType,
					K8sClusterIDs: cids,
				})
				require.NoError(t, err)
				require.Len(t, res, len(model.AllMeshType))
				for i, selector := range model.AllMeshType {
					assert.Equal(t, strings.ToLower(selector.String()), res[i].Name)
					assert.NotNil(t, res[i].Members)
					assert.Empty(t, res[i].Members)
				}
				assert.Zero(t, atomic.LoadInt64(queryCount))
			}

			resMissing, err := r.getControlPlanes(ctxCase.ctx, provider, &model.ServiceMeshFilter{
				Type:          &allMeshType,
				K8sClusterIDs: []string{"missing-cluster"},
			})
			require.NoError(t, err)
			require.Len(t, resMissing, len(model.AllMeshType))
			for _, cp := range resMissing {
				assert.NotNil(t, cp.Members)
				assert.Empty(t, cp.Members)
			}
		})
	}
}
