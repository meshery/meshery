package model_test

import (
	"context"
	"testing"

	"github.com/meshery/meshery/server/internal/graphql/model"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/encoding"
	meshsyncmodel "github.com/meshery/meshsync/pkg/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
)

func boolPtr(v bool) *bool {
	return &v
}

func seedDataPlanePod(t *testing.T, db *database.Handler, id, clusterID, podName, namespace string, spec corev1.PodSpec, status corev1.PodStatus) {
	t.Helper()

	specBytes, err := encoding.Marshal(spec)
	require.NoError(t, err)

	statusBytes, err := encoding.Marshal(status)
	require.NoError(t, err)

	pod := meshsyncmodel.KubernetesResource{
		ID:        id,
		Kind:      "Pod",
		ClusterID: clusterID,
		KubernetesResourceMeta: &meshsyncmodel.KubernetesResourceObjectMeta{
			ID:        id,
			Name:      podName,
			Namespace: namespace,
			UID:       "uid-" + id,
			ClusterID: clusterID,
		},
		Spec: &meshsyncmodel.KubernetesResourceSpec{
			ID:        id,
			Attribute: string(specBytes),
		},
		Status: &meshsyncmodel.KubernetesResourceStatus{
			ID:        id,
			Attribute: string(statusBytes),
		},
	}

	require.NoError(t, db.Create(&pod).Error)
}

func TestGetDataPlaneState_ContainerStartedStates(t *testing.T) {
	tests := []struct {
		name            string
		containers      []corev1.Container
		statuses        []corev1.ContainerStatus
		expectedProxies int
		expectedName    string
		expectedStarted bool
		expectedReady   bool
	}{
		{
			name: "nil Started pointer in waiting container safely defaults to false",
			containers: []corev1.Container{
				{Name: "istio-proxy", Image: "docker.io/istio/proxyv2:1.20.0"},
			},
			statuses: []corev1.ContainerStatus{
				{
					Name:    "istio-proxy",
					Image:   "docker.io/istio/proxyv2:1.20.0",
					Started: nil,
					Ready:   false,
					State: corev1.ContainerState{
						Waiting: &corev1.ContainerStateWaiting{Reason: "ContainerCreating"},
					},
				},
			},
			expectedProxies: 1,
			expectedName:    "istio-proxy",
			expectedStarted: false,
			expectedReady:   false,
		},
		{
			name: "explicit false Started pointer maps to false",
			containers: []corev1.Container{
				{Name: "istio-proxy", Image: "docker.io/istio/proxyv2:1.20.0"},
			},
			statuses: []corev1.ContainerStatus{
				{
					Name:    "istio-proxy",
					Image:   "docker.io/istio/proxyv2:1.20.0",
					Started: boolPtr(false),
					Ready:   false,
				},
			},
			expectedProxies: 1,
			expectedName:    "istio-proxy",
			expectedStarted: false,
			expectedReady:   false,
		},
		{
			name: "explicit true Started pointer maps to true",
			containers: []corev1.Container{
				{Name: "istio-proxy", Image: "docker.io/istio/proxyv2:1.20.0"},
			},
			statuses: []corev1.ContainerStatus{
				{
					Name:    "istio-proxy",
					Image:   "docker.io/istio/proxyv2:1.20.0",
					Started: boolPtr(true),
					Ready:   true,
				},
			},
			expectedProxies: 1,
			expectedName:    "istio-proxy",
			expectedStarted: true,
			expectedReady:   true,
		},
		{
			name: "proxy matched by image with nil Started safely defaults to false and ignores non-proxy container",
			containers: []corev1.Container{
				{Name: "app", Image: "nginx:1.25"},
				{Name: "sidecar", Image: "docker.io/istio/proxyv2:1.20.0"},
			},
			statuses: []corev1.ContainerStatus{
				{Name: "app", Image: "nginx:1.25", Started: boolPtr(true), Ready: true},
				{Name: "sidecar", Image: "docker.io/istio/proxyv2:1.20.0", Started: nil, Ready: false},
			},
			expectedProxies: 1,
			expectedName:    "sidecar",
			expectedStarted: false,
			expectedReady:   false,
		},
		{
			name: "mismatched container and status slice lengths are skipped safely",
			containers: []corev1.Container{
				{Name: "app", Image: "nginx:1.25"},
				{Name: "istio-proxy", Image: "docker.io/istio/proxyv2:1.20.0"},
			},
			statuses: []corev1.ContainerStatus{
				{Name: "istio-proxy", Image: "docker.io/istio/proxyv2:1.20.0", Started: nil},
			},
			expectedProxies: 0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			db := setupTestDB(t)
			t.Cleanup(func() {
				_ = db.DBClose()
			})

			seedDataPlanePod(
				t,
				db,
				"pod-1",
				"cluster-1",
				"productpage-v1-abc",
				"istio-system",
				corev1.PodSpec{Containers: tc.containers},
				corev1.PodStatus{ContainerStatuses: tc.statuses},
			)

			provider := &mockPersister{dbHandler: db}
			res, err := model.GetDataPlaneState(
				context.Background(),
				[]model.MeshType{model.MeshTypeIstio},
				provider,
				[]string{"cluster-1"},
			)

			require.NoError(t, err)
			require.Len(t, res, 1)
			assert.Equal(t, "istio", res[0].Name)
			require.Len(t, res[0].Proxies, tc.expectedProxies)

			if tc.expectedProxies > 0 {
				proxy := res[0].Proxies[0]
				assert.Equal(t, tc.expectedName, proxy.ContainerName)
				require.NotNil(t, proxy.Status)
				assert.Equal(t, tc.expectedStarted, proxy.Status.Started)
				assert.Equal(t, tc.expectedReady, proxy.Status.Ready)
			}
		})
	}
}
