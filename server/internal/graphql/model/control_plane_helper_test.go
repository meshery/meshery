package model_test

import (
	"context"
	"testing"

	"github.com/meshery/meshery/server/internal/graphql/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
)

// TestGetControlPlaneState_ImageOrgWithoutRegistryHost covers the Cilium image
// filter: an image reference without a registry host ("cilium/cilium:tag")
// must match the same organisation as one with a host.
func TestGetControlPlaneState_ImageOrgWithoutRegistryHost(t *testing.T) {
	tests := []struct {
		name        string
		image       string
		kept        bool
		wantVersion string
	}{
		{name: "without registry host", image: "cilium/cilium:v1.15.6", kept: true, wantVersion: "v1.15.6"},
		{name: "with registry host", image: "docker.io/cilium/cilium:v1.15.6", kept: true, wantVersion: "v1.15.6"},
		{name: "with registry host and port", image: "localhost:5000/cilium/cilium:v1.15.6", kept: true, wantVersion: "v1.15.6"},
		{name: "with registry host, port and no tag", image: "localhost:5000/cilium/cilium", kept: true, wantVersion: "unknown"},
		{name: "localhost registry", image: "localhost/cilium/cilium:v1", kept: true, wantVersion: "v1"},
		{name: "nested repository", image: "docker.io/cilium/sub/image:v1", kept: true, wantVersion: "v1"},
		{name: "nested repository without registry", image: "cilium/sub/image:v1", kept: true, wantVersion: "v1"},
		{name: "org only in nested path", image: "example.com/someone/cilium/cilium:v1", kept: false},
		{name: "no org", image: "cilium:v1", kept: false},
		{name: "registry with no org", image: "docker.io/cilium:v1", kept: false},
		{name: "without tag", image: "cilium/cilium", kept: true, wantVersion: "unknown"},
		{name: "trailing colon without tag", image: "cilium/cilium:", kept: true, wantVersion: "unknown"},
		{name: "tag and digest", image: "cilium/cilium:v1.15.6@sha256:9f2c1e5b8a7d4f6c0b3e2a1d9c8b7a6f5e4d3c2b1a0f9e8d7c6b5a4f3e2d1c0b", kept: true, wantVersion: "v1.15.6"},
		{name: "registry port, tag and digest", image: "localhost:5000/cilium/cilium:v1.15.6@sha256:9f2c1e5b8a7d4f6c0b3e2a1d9c8b7a6f5e4d3c2b1a0f9e8d7c6b5a4f3e2d1c0b", kept: true, wantVersion: "v1.15.6"},
		{name: "digest pinned", image: "cilium/cilium@sha256:9f2c1e5b8a7d4f6c0b3e2a1d9c8b7a6f5e4d3c2b1a0f9e8d7c6b5a4f3e2d1c0b", kept: true, wantVersion: "unknown"},
		{name: "registry port and digest pinned", image: "localhost:5000/cilium/cilium@sha256:9f2c1e5b8a7d4f6c0b3e2a1d9c8b7a6f5e4d3c2b1a0f9e8d7c6b5a4f3e2d1c0b", kept: true, wantVersion: "unknown"},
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
			selectors := []model.MeshType{model.MeshTypeCiliumServiceMesh}
			clusters := []string{"cluster-1"}
			res, err := model.GetControlPlaneState(context.Background(), selectors, provider, clusters)
			require.NoError(t, err)
			require.Len(t, res, 1)
			if tc.kept {
				require.Len(t, res[0].Members, 1)
				assert.Equal(t, "cilium-abc", res[0].Members[0].Name)
				assert.Equal(t, tc.wantVersion, res[0].Members[0].Version)
			} else {
				assert.Empty(t, res[0].Members)
			}

			batch, err := model.BatchGetControlPlaneStateDetailed(context.Background(), selectors, provider, clusters)
			require.NoError(t, err)
			cluster := batch["cluster-1"]
			require.NotNil(t, cluster)
			require.NoError(t, cluster.Err)
			require.Len(t, cluster.Data, 1)
			assert.ElementsMatch(t, res[0].Members, cluster.Data[0].Members)
		})
	}
}
