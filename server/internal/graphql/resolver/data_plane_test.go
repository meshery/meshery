package resolver

import (
	"context"
	"testing"

	"github.com/meshery/meshery/server/internal/graphql/model"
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
