package model_test

import (
	"context"
	"testing"

	"github.com/meshery/meshery/server/internal/graphql/model"
	corev1 "k8s.io/api/core/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestGetControlPlaneState_ImageOrgWithoutRegistryHost covers the Cilium image
// filter: an image reference without a registry host ("cilium/cilium:tag")
// must match the same organisation as one with a host.
func TestGetControlPlaneState_ImageOrgWithoutRegistryHost(t *testing.T) {
	tests := []struct {
		name  string
		image string
		kept  bool
	}{
		{name: "without registry host", image: "cilium/cilium:v1.15.6", kept: true},
		{name: "with registry host", image: "docker.io/cilium/cilium:v1.15.6", kept: true},
		{name: "with registry host and port", image: "localhost:5000/cilium/cilium:v1.15.6", kept: true},
		{name: "without tag", image: "cilium/cilium", kept: true},
		{name: "digest pinned", image: "cilium/cilium@sha256:9f2c1e5b8a7d4f6c0b3e2a1d9c8b7a6f5e4d3c2b1a0f9e8d7c6b5a4f3e2d1c0b", kept: true},
		{name: "unrelated image", image: "docker.io/library/nginx:1.25", kept: false},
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
				"cilium-abc",
				"kube-system",
				corev1.PodSpec{Containers: []corev1.Container{{Name: "cilium-agent", Image: tc.image}}},
				corev1.PodStatus{},
			)
			seedDataPlanePod(
				t,
				db,
				"pod-2",
				"cluster-1",
				"nginx-abc",
				"kube-system",
				corev1.PodSpec{Containers: []corev1.Container{{Name: "nginx", Image: "docker.io/library/nginx:1.25"}}},
				corev1.PodStatus{},
			)

			provider := &mockPersister{dbHandler: db}
			res, err := model.GetControlPlaneState(
				context.Background(),
				[]model.MeshType{model.MeshTypeCiliumServiceMesh},
				provider,
				[]string{"cluster-1"},
			)

			require.NoError(t, err)
			require.Len(t, res, 1)
			if tc.kept {
				assert.Equal(t, 1, len(res[0].Members))
				if len(res[0].Members) == 1 {
					assert.Equal(t, "cilium-abc", res[0].Members[0].Name)
				}
			} else {
				assert.Empty(t, res[0].Members)
			}
		})
	}
}
