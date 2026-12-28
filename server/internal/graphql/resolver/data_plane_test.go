package resolver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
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

func TestGetDataPlanes_NilContainerStarted(t *testing.T) {
	db := setupResolverTestDB(t)
	t.Cleanup(func() {
		_ = db.DBClose()
	})

	specBytes, err := encoding.Marshal(corev1.PodSpec{
		Containers: []corev1.Container{
			{Name: "istio-proxy", Image: "docker.io/istio/proxyv2:1.20.0"},
		},
	})
	require.NoError(t, err)

	statusBytes, err := encoding.Marshal(corev1.PodStatus{
		ContainerStatuses: []corev1.ContainerStatus{
			{
				Name:    "istio-proxy",
				Image:   "docker.io/istio/proxyv2:1.20.0",
				Started: nil,
				State: corev1.ContainerState{
					Waiting: &corev1.ContainerStateWaiting{Reason: "ContainerCreating"},
				},
			},
		},
	})
	require.NoError(t, err)

	pod := meshsyncmodel.KubernetesResource{
		ID:        "pod-resolver-1",
		Kind:      "Pod",
		ClusterID: "cluster-1",
		KubernetesResourceMeta: &meshsyncmodel.KubernetesResourceObjectMeta{
			ID:        "pod-resolver-1",
			Name:      "ingressgateway-abc",
			Namespace: "istio-system",
			UID:       "uid-resolver-1",
			ClusterID: "cluster-1",
		},
		Spec: &meshsyncmodel.KubernetesResourceSpec{
			ID:        "pod-resolver-1",
			Attribute: string(specBytes),
		},
		Status: &meshsyncmodel.KubernetesResourceStatus{
			ID:        "pod-resolver-1",
			Attribute: string(statusBytes),
		},
	}
	require.NoError(t, db.Create(&pod).Error)

	r := &Resolver{}
	meshType := model.MeshTypeIstio
	filter := &model.ServiceMeshFilter{
		Type:          &meshType,
		K8sClusterIDs: []string{"cluster-1"},
	}

	res, err := r.getDataPlanes(context.Background(), &mockResolverProvider{dbHandler: db}, filter)
	require.NoError(t, err)
	require.Len(t, res, 1)
	require.Len(t, res[0].Proxies, 1)
	require.NotNil(t, res[0].Proxies[0].Status)
	assert.False(t, res[0].Proxies[0].Status.Started)
}

func TestGetDataPlanes_WithDataLoader_MultiClusterAndSelectorIsolation(t *testing.T) {
	db := setupResolverTestDB(t)
	t.Cleanup(func() {
		_ = db.DBClose()
	})

	seedPod := func(id, clusterID, name, ns, proxyName, image string) {
		specBytes, err := encoding.Marshal(corev1.PodSpec{
			Containers: []corev1.Container{{Name: proxyName, Image: image}},
		})
		require.NoError(t, err)
		started := true
		statusBytes, err := encoding.Marshal(corev1.PodStatus{
			ContainerStatuses: []corev1.ContainerStatus{{
				Name:    proxyName,
				Image:   image,
				Started: &started,
				Ready:   true,
			}},
		})
		require.NoError(t, err)
		require.NoError(t, db.Create(&meshsyncmodel.KubernetesResource{
			ID:        id,
			Kind:      "Pod",
			ClusterID: clusterID,
			KubernetesResourceMeta: &meshsyncmodel.KubernetesResourceObjectMeta{
				ID:        id,
				Name:      name,
				Namespace: ns,
				UID:       "uid-" + id,
				ClusterID: clusterID,
			},
			Spec:   &meshsyncmodel.KubernetesResourceSpec{ID: id, Attribute: string(specBytes)},
			Status: &meshsyncmodel.KubernetesResourceStatus{ID: id, Attribute: string(statusBytes)},
		}).Error)
	}

	seedPod("dp-res-1", "c-1", "gw-1", "istio-system", "istio-proxy", "docker.io/istio/proxyv2:1.20.0")
	seedPod("dp-res-2", "c-2", "gw-2", "istio-system", "istio-proxy", "docker.io/istio/proxyv2:1.20.0")
	seedPod("dp-res-3", "c-1", "web-1", "linkerd-system", "linkerd-proxy", "cr.l5d.io/linkerd/proxy:stable-2.14")

	provider := &mockResolverProvider{dbHandler: db}
	mw := dataloader.Middleware(func(ctx context.Context) models.GenericPersisterGetter {
		return provider
	})
	var reqCtx context.Context
	mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqCtx = r.Context()
	})).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/graphql", nil))

	r := &Resolver{}
	istio := model.MeshTypeIstio
	resIstio, err := r.getDataPlanes(reqCtx, provider, &model.ServiceMeshFilter{
		Type:          &istio,
		K8sClusterIDs: []string{"c-1", "c-2", "c-1"},
	})
	require.NoError(t, err)
	require.Len(t, resIstio, 1)
	assert.Equal(t, "istio", resIstio[0].Name)
	require.Len(t, resIstio[0].Proxies, 2)
	istioMembers := []string{resIstio[0].Proxies[0].ControlPlaneMemberName, resIstio[0].Proxies[1].ControlPlaneMemberName}
	assert.ElementsMatch(t, []string{"gw-1", "gw-2"}, istioMembers)

	linkerd := model.MeshTypeLinkerd
	resLinkerd, err := r.getDataPlanes(reqCtx, provider, &model.ServiceMeshFilter{
		Type:          &linkerd,
		K8sClusterIDs: []string{"c-1", "c-2"},
	})
	require.NoError(t, err)
	require.Len(t, resLinkerd, 1)
	assert.Equal(t, "linkerd", resLinkerd[0].Name)
	require.Len(t, resLinkerd[0].Proxies, 1)
	assert.Equal(t, "web-1", resLinkerd[0].Proxies[0].ControlPlaneMemberName)
}

func TestGetDataPlanes_ConcurrentWithDataLoader(t *testing.T) {
	db := setupResolverTestDB(t)
	t.Cleanup(func() {
		_ = db.DBClose()
	})

	seedPod := func(id, clusterID, name, ns, proxyName, image string) {
		specBytes, err := encoding.Marshal(corev1.PodSpec{
			Containers: []corev1.Container{{Name: proxyName, Image: image}},
		})
		require.NoError(t, err)
		started := true
		statusBytes, err := encoding.Marshal(corev1.PodStatus{
			ContainerStatuses: []corev1.ContainerStatus{{
				Name:    proxyName,
				Image:   image,
				Started: &started,
				Ready:   true,
			}},
		})
		require.NoError(t, err)
		require.NoError(t, db.Create(&meshsyncmodel.KubernetesResource{
			ID:        id,
			Kind:      "Pod",
			ClusterID: clusterID,
			KubernetesResourceMeta: &meshsyncmodel.KubernetesResourceObjectMeta{
				ID:        id,
				Name:      name,
				Namespace: ns,
				UID:       "uid-" + id,
				ClusterID: clusterID,
			},
			Spec:   &meshsyncmodel.KubernetesResourceSpec{ID: id, Attribute: string(specBytes)},
			Status: &meshsyncmodel.KubernetesResourceStatus{ID: id, Attribute: string(statusBytes)},
		}).Error)
	}

	seedPod("dp-conc-1", "rc-1", "gw-1", "istio-system", "istio-proxy", "docker.io/istio/proxyv2:1.20.0")
	seedPod("dp-conc-2", "rc-2", "gw-2", "istio-system", "istio-proxy", "docker.io/istio/proxyv2:1.20.0")
	seedPod("dp-conc-3", "rc-1", "web-1", "linkerd-system", "linkerd-proxy", "cr.l5d.io/linkerd/proxy:stable-2.14")

	provider := &mockResolverProvider{dbHandler: db}
	mw := dataloader.Middleware(func(ctx context.Context) models.GenericPersisterGetter {
		return provider
	})
	var reqCtx context.Context
	mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqCtx = r.Context()
	})).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/graphql", nil))

	r := &Resolver{}
	istio := model.MeshTypeIstio
	linkerd := model.MeshTypeLinkerd

	const workers = 6
	var ready sync.WaitGroup
	var wg sync.WaitGroup
	start := make(chan struct{})

	for i := 0; i < workers; i++ {
		ready.Add(2)
		wg.Add(2)

		go func() {
			defer wg.Done()
			ready.Done()
			<-start
			res, err := r.getDataPlanes(reqCtx, provider, &model.ServiceMeshFilter{
				Type:          &istio,
				K8sClusterIDs: []string{"rc-1", "rc-2"},
			})
			assert.NoError(t, err)
			if assert.Len(t, res, 1) {
				assert.Equal(t, "istio", res[0].Name)
				if assert.Len(t, res[0].Proxies, 2) {
					assert.ElementsMatch(t, []string{"gw-1", "gw-2"}, []string{
						res[0].Proxies[0].ControlPlaneMemberName,
						res[0].Proxies[1].ControlPlaneMemberName,
					})
				}
			}
		}()

		go func() {
			defer wg.Done()
			ready.Done()
			<-start
			res, err := r.getDataPlanes(reqCtx, provider, &model.ServiceMeshFilter{
				Type:          &linkerd,
				K8sClusterIDs: []string{"rc-1", "rc-2"},
			})
			assert.NoError(t, err)
			if assert.Len(t, res, 1) {
				assert.Equal(t, "linkerd", res[0].Name)
				if assert.Len(t, res[0].Proxies, 1) {
					assert.Equal(t, "web-1", res[0].Proxies[0].ControlPlaneMemberName)
				}
			}
		}()
	}

	ready.Wait()
	close(start)
	wg.Wait()
}

func TestGetDataPlanes_AllMeshExpandsIndividualTypes(t *testing.T) {
	db := setupResolverTestDB(t)
	t.Cleanup(func() {
		_ = db.DBClose()
	})

	seedPod := func(id, clusterID, name, ns, proxyName, image string) {
		specBytes, err := encoding.Marshal(corev1.PodSpec{
			Containers: []corev1.Container{{Name: proxyName, Image: image}},
		})
		require.NoError(t, err)
		started := true
		statusBytes, err := encoding.Marshal(corev1.PodStatus{
			ContainerStatuses: []corev1.ContainerStatus{{
				Name:    proxyName,
				Image:   image,
				Started: &started,
				Ready:   true,
			}},
		})
		require.NoError(t, err)
		require.NoError(t, db.Create(&meshsyncmodel.KubernetesResource{
			ID:        id,
			Kind:      "Pod",
			ClusterID: clusterID,
			KubernetesResourceMeta: &meshsyncmodel.KubernetesResourceObjectMeta{
				ID:        id,
				Name:      name,
				Namespace: ns,
				UID:       "uid-" + id,
				ClusterID: clusterID,
			},
			Spec:   &meshsyncmodel.KubernetesResourceSpec{ID: id, Attribute: string(specBytes)},
			Status: &meshsyncmodel.KubernetesResourceStatus{ID: id, Attribute: string(statusBytes)},
		}).Error)
	}

	seedPod("dp-all-1", "all-c-1", "gw-1", "istio-system", "istio-proxy", "docker.io/istio/proxyv2:1.20.0")
	seedPod("dp-all-2", "all-c-1", "web-1", "linkerd-system", "linkerd-proxy", "cr.l5d.io/linkerd/proxy:stable-2.14")

	provider := &mockResolverProvider{dbHandler: db}
	mw := dataloader.Middleware(func(ctx context.Context) models.GenericPersisterGetter {
		return provider
	})
	var reqCtx context.Context
	mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqCtx = r.Context()
	})).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/graphql", nil))

	r := &Resolver{}
	allMesh := model.MeshTypeAllMesh
	res, err := r.getDataPlanes(reqCtx, provider, &model.ServiceMeshFilter{
		Type:          &allMesh,
		K8sClusterIDs: []string{"all-c-1"},
	})
	require.NoError(t, err)
	require.Len(t, res, len(model.AllMeshType))

	expectedNames := make([]string, 0, len(model.AllMeshType))
	for _, mt := range model.AllMeshType {
		expectedNames = append(expectedNames, strings.ToLower(mt.String()))
	}

	byName := make(map[string]*model.DataPlane, len(res))
	actualNames := make([]string, 0, len(res))
	for _, dp := range res {
		actualNames = append(actualNames, dp.Name)
		byName[dp.Name] = dp
	}
	assert.ElementsMatch(t, expectedNames, actualNames)

	require.Contains(t, byName, "istio")
	require.Len(t, byName["istio"].Proxies, 1)
	assert.Equal(t, "gw-1", byName["istio"].Proxies[0].ControlPlaneMemberName)

	require.Contains(t, byName, "linkerd")
	require.Len(t, byName["linkerd"].Proxies, 1)
	assert.Equal(t, "web-1", byName["linkerd"].Proxies[0].ControlPlaneMemberName)
}
