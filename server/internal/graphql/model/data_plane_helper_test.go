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
	"gorm.io/gorm"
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
			name: "partial container statuses retain the reported proxy",
			containers: []corev1.Container{
				{Name: "app", Image: "nginx:1.25"},
				{Name: "istio-proxy", Image: "docker.io/istio/proxyv2:1.20.0"},
			},
			statuses: []corev1.ContainerStatus{
				{Name: "istio-proxy", Image: "docker.io/istio/proxyv2:1.20.0", Started: nil},
			},
			expectedProxies: 1,
			expectedName:    "istio-proxy",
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

func TestDataPlaneStateLinkerdProxyPlacement(t *testing.T) {
	app := corev1.Container{Name: "web", Image: "emojivoto/web"}
	setup := corev1.Container{Name: "linkerd-init", Image: "cr.l5d.io/linkerd/proxy-init"}
	proxy := corev1.Container{Name: "linkerd-proxy", Image: "cr.l5d.io/linkerd/proxy"}
	native := proxy
	always := corev1.ContainerRestartPolicyAlways
	native.RestartPolicy = &always
	other := corev1.Container{Name: "istio-proxy", Image: "docker.io/istio/proxyv2", RestartPolicy: &always}
	otherStatus := corev1.ContainerStatus{Name: other.Name, Image: other.Image, Ready: true}
	appStatus := corev1.ContainerStatus{Name: app.Name, Image: app.Image, Ready: true}
	setupStatus := corev1.ContainerStatus{Name: setup.Name, Image: setup.Image,
		State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{Reason: "Completed"}},
	}
	proxyStatus := corev1.ContainerStatus{Name: proxy.Name, Image: proxy.Image, Ready: true,
		Started: boolPtr(true), State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
	}

	for _, tc := range []struct {
		name   string
		spec   corev1.PodSpec
		status corev1.PodStatus
	}{
		{"classic", corev1.PodSpec{Containers: []corev1.Container{app, proxy}, InitContainers: []corev1.Container{setup}},
			corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{appStatus, proxyStatus}, InitContainerStatuses: []corev1.ContainerStatus{setupStatus}}},
		{"native", corev1.PodSpec{Containers: []corev1.Container{app}, InitContainers: []corev1.Container{setup, native}},
			corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{appStatus}, InitContainerStatuses: []corev1.ContainerStatus{setupStatus, proxyStatus}}},
		{"native before app status", corev1.PodSpec{Containers: []corev1.Container{app}, InitContainers: []corev1.Container{native, setup}},
			corev1.PodStatus{InitContainerStatuses: []corev1.ContainerStatus{proxyStatus}}},
		{"native with another restartable proxy", corev1.PodSpec{Containers: []corev1.Container{app}, InitContainers: []corev1.Container{other, native}},
			corev1.PodStatus{InitContainerStatuses: []corev1.ContainerStatus{proxyStatus, otherStatus}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := setupTestDB(t)
			t.Cleanup(func() { _ = db.DBClose() })
			seedDataPlanePod(t, db, "pod-1", "cluster-1", "web", "linkerd-system", tc.spec, tc.status)
			provider := &mockPersister{dbHandler: db}
			selectors := []model.MeshType{model.MeshTypeLinkerd}
			clusters := []string{"cluster-1"}
			ctx := context.Background()
			legacy, err := model.GetDataPlaneState(ctx, selectors, provider, clusters)
			require.NoError(t, err)
			batch, err := model.BatchGetDataPlaneState(ctx, selectors, provider, clusters)
			require.NoError(t, err)
			for path, planes := range map[string][]*model.DataPlane{"legacy": legacy, "batch": batch[clusters[0]]} {
				t.Run(path, func(t *testing.T) {
					require.Len(t, planes, 1)
					require.Len(t, planes[0].Proxies, 1)
					got := planes[0].Proxies[0]
					assert.Equal(t, proxy.Name, got.ContainerName)
					require.NotNil(t, got.Status)
					assert.True(t, got.Status.Ready)
					assert.Equal(t, proxyStatus.State, got.Status.State)
				})
			}
		})
	}
}

func TestGetDataPlaneState_AggregatesPodsPerMeshWithoutDuplicatesOrPhantoms(t *testing.T) {
	db := setupTestDB(t)
	t.Cleanup(func() {
		_ = db.DBClose()
	})

	istioSpec := corev1.PodSpec{
		Containers: []corev1.Container{
			{Name: "istio-proxy", Image: "docker.io/istio/proxyv2:1.20.0"},
		},
	}
	istioStatus := corev1.PodStatus{
		ContainerStatuses: []corev1.ContainerStatus{
			{Name: "istio-proxy", Image: "docker.io/istio/proxyv2:1.20.0", Started: boolPtr(true), Ready: true},
		},
	}

	seedDataPlanePod(t, db, "istio-pod-1", "cluster-1", "productpage-v1", "istio-system", istioSpec, istioStatus)
	seedDataPlanePod(t, db, "istio-pod-2", "cluster-1", "reviews-v1", "istio-system", istioSpec, istioStatus)
	seedDataPlanePod(t, db, "istio-pod-3", "cluster-1", "details-v1", "istio-system", istioSpec, istioStatus)
	// Pod in another cluster must be ignored by cluster ID filter.
	seedDataPlanePod(t, db, "istio-pod-other-cluster", "cluster-2", "ratings-v1", "istio-system", istioSpec, istioStatus)

	provider := &mockPersister{dbHandler: db}
	res, err := model.GetDataPlaneState(
		context.Background(),
		[]model.MeshType{model.MeshTypeIstio, model.MeshTypeLinkerd},
		provider,
		[]string{"cluster-1"},
	)

	require.NoError(t, err)
	require.Len(t, res, 1, "expected a single DataPlane entry for istio and no phantom entry for linkerd")
	assert.Equal(t, "istio", res[0].Name)
	require.Len(t, res[0].Proxies, 3)

	podNames := make([]string, 0, len(res[0].Proxies))
	for _, proxy := range res[0].Proxies {
		podNames = append(podNames, proxy.ControlPlaneMemberName)
	}
	assert.ElementsMatch(t, []string{"productpage-v1", "reviews-v1", "details-v1"}, podNames)
}

func TestGetDataPlaneState_DuplicateSelectors(t *testing.T) {
	db := setupTestDB(t)
	t.Cleanup(func() {
		_ = db.DBClose()
	})

	istioSpec := corev1.PodSpec{
		Containers: []corev1.Container{
			{Name: "istio-proxy", Image: "docker.io/istio/proxyv2:1.20.0"},
		},
	}
	istioStatus := corev1.PodStatus{
		ContainerStatuses: []corev1.ContainerStatus{
			{Name: "istio-proxy", Image: "docker.io/istio/proxyv2:1.20.0", Started: boolPtr(true), Ready: true},
		},
	}
	linkerdSpec := corev1.PodSpec{
		Containers: []corev1.Container{
			{Name: "linkerd-proxy", Image: "cr.l5d.io/linkerd/proxy:stable-2.14"},
		},
	}
	linkerdStatus := corev1.PodStatus{
		ContainerStatuses: []corev1.ContainerStatus{
			{Name: "linkerd-proxy", Image: "cr.l5d.io/linkerd/proxy:stable-2.14", Started: boolPtr(true), Ready: true},
		},
	}

	seedDataPlanePod(t, db, "istio-dup-1", "cluster-1", "istio-app-1", "istio-system", istioSpec, istioStatus)
	seedDataPlanePod(t, db, "linkerd-dup-1", "cluster-1", "linkerd-app-1", "linkerd-system", linkerdSpec, linkerdStatus)

	provider := &mockPersister{dbHandler: db}
	res, err := model.GetDataPlaneState(
		context.Background(),
		[]model.MeshType{model.MeshTypeIstio, model.MeshTypeLinkerd, model.MeshTypeIstio, model.MeshTypeLinkerd},
		provider,
		[]string{"cluster-1"},
	)

	require.NoError(t, err)
	require.Len(t, res, 2)
	assert.Equal(t, "istio", res[0].Name)
	require.Len(t, res[0].Proxies, 1)
	assert.Equal(t, "istio-app-1", res[0].Proxies[0].ControlPlaneMemberName)
	assert.Equal(t, "linkerd", res[1].Name)
	require.Len(t, res[1].Proxies, 1)
	assert.Equal(t, "linkerd-app-1", res[1].Proxies[0].ControlPlaneMemberName)
}

func TestGetDataPlaneState_MultipleMeshesIsolated(t *testing.T) {
	db := setupTestDB(t)
	t.Cleanup(func() {
		_ = db.DBClose()
	})

	istioSpec := corev1.PodSpec{
		Containers: []corev1.Container{
			{Name: "istio-proxy", Image: "docker.io/istio/proxyv2:1.20.0"},
		},
	}
	istioStatus := corev1.PodStatus{
		ContainerStatuses: []corev1.ContainerStatus{
			{Name: "istio-proxy", Image: "docker.io/istio/proxyv2:1.20.0", Started: boolPtr(true), Ready: true},
		},
	}
	linkerdSpec := corev1.PodSpec{
		Containers: []corev1.Container{
			{Name: "linkerd-proxy", Image: "cr.l5d.io/linkerd/proxy:stable-2.14"},
		},
	}
	linkerdStatus := corev1.PodStatus{
		ContainerStatuses: []corev1.ContainerStatus{
			{Name: "linkerd-proxy", Image: "cr.l5d.io/linkerd/proxy:stable-2.14", Started: boolPtr(true), Ready: true},
		},
	}

	seedDataPlanePod(t, db, "istio-1", "cluster-1", "istio-app-1", "istio-system", istioSpec, istioStatus)
	seedDataPlanePod(t, db, "istio-2", "cluster-1", "istio-app-2", "istio-system", istioSpec, istioStatus)
	seedDataPlanePod(t, db, "linkerd-1", "cluster-1", "linkerd-app-1", "linkerd-system", linkerdSpec, linkerdStatus)
	seedDataPlanePod(t, db, "linkerd-2", "cluster-1", "linkerd-app-2", "linkerd-system", linkerdSpec, linkerdStatus)

	provider := &mockPersister{dbHandler: db}
	res, err := model.GetDataPlaneState(
		context.Background(),
		[]model.MeshType{model.MeshTypeIstio, model.MeshTypeLinkerd, model.MeshTypeConsul},
		provider,
		[]string{"cluster-1"},
	)

	require.NoError(t, err)
	require.Len(t, res, 2, "expected one entry each for istio and linkerd, and none for consul")

	assert.Equal(t, "istio", res[0].Name)
	require.Len(t, res[0].Proxies, 2)
	assert.ElementsMatch(t, []string{"istio-app-1", "istio-app-2"}, []string{
		res[0].Proxies[0].ControlPlaneMemberName,
		res[0].Proxies[1].ControlPlaneMemberName,
	})

	assert.Equal(t, "linkerd", res[1].Name)
	require.Len(t, res[1].Proxies, 2)
	assert.ElementsMatch(t, []string{"linkerd-app-1", "linkerd-app-2"}, []string{
		res[1].Proxies[0].ControlPlaneMemberName,
		res[1].Proxies[1].ControlPlaneMemberName,
	})
}

func TestDataPlaneState_IncludesIstioWorkloadProxiesWithoutCrossContamination(t *testing.T) {
	db := setupTestDB(t)
	t.Cleanup(func() {
		_ = db.DBClose()
	})

	istioSpec := corev1.PodSpec{
		Containers: []corev1.Container{
			{Name: "istio-proxy", Image: "docker.io/istio/proxyv2:1.20.0"},
		},
	}
	istioStatus := corev1.PodStatus{
		ContainerStatuses: []corev1.ContainerStatus{
			{Name: "istio-proxy", Image: "docker.io/istio/proxyv2:1.20.0", Started: boolPtr(true), Ready: true},
		},
	}
	linkerdSpec := corev1.PodSpec{
		Containers: []corev1.Container{
			{Name: "linkerd-proxy", Image: "cr.l5d.io/linkerd/proxy:stable-2.14"},
		},
	}
	linkerdStatus := corev1.PodStatus{
		ContainerStatuses: []corev1.ContainerStatus{
			{Name: "linkerd-proxy", Image: "cr.l5d.io/linkerd/proxy:stable-2.14", Started: boolPtr(true), Ready: true},
		},
	}

	seedDataPlanePod(t, db, "istio-pod-control-plane", "cluster-1", "istio-control-plane", "istio-system", istioSpec, istioStatus)
	seedDataPlanePod(t, db, "istio-pod-bookinfo", "cluster-1", "istio-bookinfo", "bookinfo", istioSpec, istioStatus)
	seedDataPlanePod(t, db, "linkerd-pod-bookinfo", "cluster-1", "linkerd-bookinfo", "bookinfo", linkerdSpec, linkerdStatus)
	seedDataPlanePod(t, db, "linkerd-pod-control-plane", "cluster-1", "linkerd-control-plane", "linkerd-system", linkerdSpec, linkerdStatus)
	// A matching proxy in another cluster must stay out of the requested cluster's result.
	seedDataPlanePod(t, db, "istio-pod-other-cluster", "cluster-2", "istio-other-cluster", "bookinfo", istioSpec, istioStatus)

	provider := &mockPersister{dbHandler: db}
	selectors := []model.MeshType{model.MeshTypeIstio, model.MeshTypeLinkerd, model.MeshTypeAllMesh}
	want := map[string][]string{
		"istio":    {"istio-control-plane", "istio-bookinfo"},
		"linkerd":  {"linkerd-control-plane"},
		"all_mesh": {"istio-control-plane", "istio-bookinfo", "linkerd-control-plane"},
	}
	assertPlanes := func(t *testing.T, planes []*model.DataPlane) {
		t.Helper()
		got := make(map[string][]string, len(planes))
		for _, plane := range planes {
			require.NotNil(t, plane)
			podNames := make([]string, 0, len(plane.Proxies))
			for _, proxy := range plane.Proxies {
				require.NotNil(t, proxy)
				podNames = append(podNames, proxy.ControlPlaneMemberName)
			}
			got[plane.Name] = podNames
		}
		require.Len(t, got, len(want))
		for mesh, wantPods := range want {
			assert.ElementsMatch(t, wantPods, got[mesh], "unexpected proxies for %s", mesh)
		}
	}

	direct, err := model.GetDataPlaneState(context.Background(), selectors, provider, []string{"cluster-1"})
	require.NoError(t, err)
	t.Run("direct", func(t *testing.T) {
		assertPlanes(t, direct)
	})

	batched, err := model.BatchGetDataPlaneStateDetailed(context.Background(), selectors, provider, []string{"cluster-1"})
	require.NoError(t, err)
	require.Contains(t, batched, "cluster-1")
	t.Run("batched", func(t *testing.T) {
		assertPlanes(t, batched["cluster-1"].Data)
	})
}

func TestGetDataPlaneState_MatchedPodsWithNoExtractedProxiesEmitSingleEmptyEntry(t *testing.T) {
	t.Run("multiple matched pods with mismatched container and status lengths", func(t *testing.T) {
		db := setupTestDB(t)
		t.Cleanup(func() {
			_ = db.DBClose()
		})

		spec := corev1.PodSpec{
			Containers: []corev1.Container{
				{Name: "app", Image: "nginx:1.25"},
				{Name: "istio-proxy", Image: "docker.io/istio/proxyv2:1.20.0"},
			},
		}
		status := corev1.PodStatus{
			ContainerStatuses: []corev1.ContainerStatus{
				{Name: "istio-proxy", Image: "docker.io/istio/proxyv2:1.20.0", Started: boolPtr(true)},
			},
		}

		seedDataPlanePod(t, db, "mismatch-1", "cluster-1", "app-1", "istio-system", spec, status)
		seedDataPlanePod(t, db, "mismatch-2", "cluster-1", "app-2", "istio-system", spec, status)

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
		assert.Len(t, res[0].Proxies, 2)
	})

	t.Run("matched pod whose container statuses do not match proxy filter", func(t *testing.T) {
		db := setupTestDB(t)
		t.Cleanup(func() {
			_ = db.DBClose()
		})

		// "proxy" appears in spec/status attributes (matching the SQL EXISTS filter),
		// while no container status Name or Image contains "proxy".
		spec := corev1.PodSpec{
			ServiceAccountName: "proxy-sa",
			Containers: []corev1.Container{
				{Name: "app", Image: "nginx:1.25"},
			},
		}
		status := corev1.PodStatus{
			Message: "proxy init complete",
			ContainerStatuses: []corev1.ContainerStatus{
				{Name: "app", Image: "nginx:1.25", Started: boolPtr(true), Ready: true},
			},
		}

		seedDataPlanePod(t, db, "non-proxy-1", "cluster-1", "app-1", "istio-system", spec, status)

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
		assert.Empty(t, res[0].Proxies)
	})
}

func TestGetDataPlaneState_BatchedSingleQueryAndSQLPushdown(t *testing.T) {
	db := setupTestDB(t)
	t.Cleanup(func() {
		_ = db.DBClose()
	})

	istioSpec := corev1.PodSpec{
		Containers: []corev1.Container{
			{Name: "istio-proxy", Image: "docker.io/istio/proxyv2:1.20.0"},
		},
	}
	istioStatus := corev1.PodStatus{
		ContainerStatuses: []corev1.ContainerStatus{
			{Name: "istio-proxy", Image: "docker.io/istio/proxyv2:1.20.0", Started: boolPtr(true), Ready: true},
		},
	}
	linkerdSpec := corev1.PodSpec{
		Containers: []corev1.Container{
			{Name: "linkerd-proxy", Image: "cr.l5d.io/linkerd/proxy:stable-2.14"},
		},
	}
	linkerdStatus := corev1.PodStatus{
		ContainerStatuses: []corev1.ContainerStatus{
			{Name: "linkerd-proxy", Image: "cr.l5d.io/linkerd/proxy:stable-2.14", Started: boolPtr(true), Ready: true},
		},
	}

	seedDataPlanePod(t, db, "pod-istio-c1", "cluster-1", "app-istio", "istio-system", istioSpec, istioStatus)
	seedDataPlanePod(t, db, "pod-linkerd-c1", "cluster-1", "app-linkerd", "linkerd-system", linkerdSpec, linkerdStatus)
	seedDataPlanePod(t, db, "pod-default-c1", "cluster-1", "app-default", "default", istioSpec, istioStatus)
	seedDataPlanePod(t, db, "pod-linkerd-default-c1", "cluster-1", "app-linkerd-default", "default", linkerdSpec, linkerdStatus)
	seedDataPlanePod(t, db, "pod-istio-c2", "cluster-2", "app-other", "istio-system", istioSpec, istioStatus)

	var expectedIstioID, expectedLinkerdID, expectedDefaultID string
	require.NoError(t, db.Table("kubernetes_resource_object_meta").Select("id").Where("name = ?", "app-istio").Scan(&expectedIstioID).Error)
	require.NoError(t, db.Table("kubernetes_resource_object_meta").Select("id").Where("name = ?", "app-linkerd").Scan(&expectedLinkerdID).Error)
	require.NoError(t, db.Table("kubernetes_resource_object_meta").Select("id").Where("name = ?", "app-default").Scan(&expectedDefaultID).Error)
	require.NotEmpty(t, expectedIstioID)
	require.NotEmpty(t, expectedLinkerdID)
	require.NotEmpty(t, expectedDefaultID)

	var outerQueries int
	var sqlFetchedIDs []string
	require.NoError(t, db.Callback().Query().After("gorm:query").Register("test:dataplane_pushdown", func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "kubernetes_resources" {
			if rows, ok := tx.Statement.Dest.(*[]meshsyncmodel.KubernetesResource); ok {
				outerQueries++
				for _, r := range *rows {
					sqlFetchedIDs = append(sqlFetchedIDs, r.ID)
				}
			}
		}
	}))

	provider := &mockPersister{dbHandler: db}
	res, err := model.GetDataPlaneState(context.Background(), model.AllMeshType, provider, []string{"cluster-1"})
	require.NoError(t, err)
	assert.Equal(t, 1, outerQueries, "GetDataPlaneState must issue a single batched outer Pod query across all selectors")
	assert.ElementsMatch(t, []string{expectedIstioID, expectedLinkerdID, expectedDefaultID}, sqlFetchedIDs, "SQL cluster_id and proxy-attribute pushdown must include Istio workload namespaces and exclude other clusters")

	names := make([]string, 0, len(res))
	for _, dp := range res {
		names = append(names, dp.Name)
	}
	assert.ElementsMatch(t, []string{"all_mesh", "istio", "linkerd"}, names)
}

func TestIstioWorkloadProxySelection(t *testing.T) {
	db := setupTestDB(t)
	t.Cleanup(func() { _ = db.DBClose() })
	always := corev1.ContainerRestartPolicyAlways
	istio := corev1.Container{Name: "istio-proxy", Image: "docker.io/istio/proxyv2:1.20"}
	linkerd := corev1.Container{Name: "linkerd-proxy", Image: "cr.l5d.io/linkerd/proxy"}
	app := corev1.Container{Name: "app", Image: "nginx"}
	istioStatus := corev1.ContainerStatus{Name: istio.Name, Image: istio.Image}
	linkerdStatus := corev1.ContainerStatus{Name: linkerd.Name, Image: linkerd.Image}
	seedDataPlanePod(t, db, "partial", "cluster-1", "partial", "bookinfo", corev1.PodSpec{Containers: []corev1.Container{app, istio, linkerd}}, corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{istioStatus, linkerdStatus}})
	istio.RestartPolicy = &always
	seedDataPlanePod(t, db, "native", "cluster-1", "native", "bookinfo", corev1.PodSpec{Containers: []corev1.Container{app}, InitContainers: []corev1.Container{istio, linkerd}}, corev1.PodStatus{InitContainerStatuses: []corev1.ContainerStatus{istioStatus, linkerdStatus}})
	seedDataPlanePod(t, db, "other-cluster", "cluster-2", "other", "bookinfo", corev1.PodSpec{Containers: []corev1.Container{istio}}, corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{istioStatus}})
	// Identity in unrelated fields cannot classify a workload as an Istio proxy.
	seedDataPlanePod(t, db, "decoy", "cluster-1", "decoy", "bookinfo", corev1.PodSpec{Containers: []corev1.Container{{Name: "app", Image: "istio-proxy-app"}, linkerd}}, corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{Name: "different", Image: "istio-proxy-app"}, linkerdStatus}})
	provider := &mockPersister{dbHandler: db}
	selectors := []model.MeshType{model.MeshTypeIstio, model.MeshTypeAllMesh}
	direct, err := model.GetDataPlaneState(context.Background(), selectors, provider, []string{"cluster-1"})
	require.NoError(t, err)
	batch, err := model.BatchGetDataPlaneState(context.Background(), selectors, provider, []string{"cluster-1"})
	require.NoError(t, err)
	for name, planes := range map[string][]*model.DataPlane{"direct": direct, "batch": batch["cluster-1"]} {
		t.Run(name, func(t *testing.T) {
			require.Len(t, planes, 2)
			for _, plane := range planes {
				var pods []string
				for _, proxy := range plane.Proxies {
					assert.Equal(t, "istio-proxy", proxy.ContainerName)
					pods = append(pods, proxy.ControlPlaneMemberName)
				}
				assert.ElementsMatch(t, []string{"partial", "native"}, pods, plane.Name)
			}
		})
	}
}

func TestIstioProxyIdentityAndControlPlane(t *testing.T) {
	db := setupTestDB(t)
	t.Cleanup(func() { _ = db.DBClose() })
	for _, tc := range []struct{ id, namespace, name, image string }{
		{"control", "istio-system", "envoy-proxy", "example/envoy-proxy"},
		{"image", "bookinfo", "sidecar", "docker.io/istio/proxyv2:1.20"},
		{"decoy", "bookinfo", "app", "example/istio-proxy-app"},
	} {
		seedDataPlanePod(t, db, tc.id, "cluster-1", tc.id, tc.namespace, corev1.PodSpec{Containers: []corev1.Container{{Name: tc.name, Image: tc.image}}}, corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{Name: tc.name, Image: tc.image}}})
	}
	provider := &mockPersister{dbHandler: db}
	selectors := []model.MeshType{model.MeshTypeIstio, model.MeshTypeAllMesh}
	direct, err := model.GetDataPlaneState(context.Background(), selectors, provider, []string{"cluster-1"})
	require.NoError(t, err)
	batch, err := model.BatchGetDataPlaneState(context.Background(), selectors, provider, []string{"cluster-1"})
	require.NoError(t, err)
	for path, planes := range map[string][]*model.DataPlane{"direct": direct, "batch": batch["cluster-1"]} {
		t.Run(path, func(t *testing.T) {
			require.Len(t, planes, 2)
			for _, plane := range planes {
				var pods []string
				for _, proxy := range plane.Proxies {
					pods = append(pods, proxy.ControlPlaneMemberName)
				}
				assert.ElementsMatch(t, []string{"control", "image"}, pods, plane.Name)
			}
		})
	}
}

func TestIstioWorkloadImageTransition(t *testing.T) {
	db := setupTestDB(t)
	t.Cleanup(func() { _ = db.DBClose() })
	for _, tc := range []struct{ id, specImage, statusImage string }{
		{"new", "docker.io/istio/proxyv2:1.20", "nginx"},
		{"old", "nginx", "docker.io/istio/proxyv2:1.20"},
	} {
		seedDataPlanePod(t, db, tc.id, "cluster-1", tc.id, "bookinfo", corev1.PodSpec{Containers: []corev1.Container{{Name: "sidecar", Image: tc.specImage}}}, corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{Name: "sidecar", Image: tc.statusImage}}})
	}
	provider := &mockPersister{dbHandler: db}
	selectors := []model.MeshType{model.MeshTypeIstio, model.MeshTypeAllMesh}
	direct, err := model.GetDataPlaneState(context.Background(), selectors, provider, []string{"cluster-1"})
	require.NoError(t, err)
	batch, err := model.BatchGetDataPlaneState(context.Background(), selectors, provider, []string{"cluster-1"})
	require.NoError(t, err)
	for path, planes := range map[string][]*model.DataPlane{"direct": direct, "batch": batch["cluster-1"]} {
		t.Run(path, func(t *testing.T) {
			require.Len(t, planes, 2)
			for _, plane := range planes {
				var pods []string
				for _, proxy := range plane.Proxies {
					pods = append(pods, proxy.ControlPlaneMemberName)
				}
				assert.ElementsMatch(t, []string{"new", "old"}, pods)
			}
		})
	}
}

func TestMalformedWorkloadAttributesDoNotRouteIncidentalIstioText(t *testing.T) {
	db := setupTestDB(t)
	t.Cleanup(func() { _ = db.DBClose() })
	seedDataPlanePod(t, db, "malformed", "cluster-1", "malformed", "bookinfo", corev1.PodSpec{Containers: []corev1.Container{{Name: "linkerd-proxy", Image: "linkerd/proxy"}}}, corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{Name: "linkerd-proxy", Image: "linkerd/proxy"}}})
	require.NoError(t, db.Model(&meshsyncmodel.KubernetesResourceSpec{}).Where("id = ?", "malformed").Update("attribute", `{"annotations":"istio-proxy",}`).Error)
	provider := &mockPersister{dbHandler: db}
	selectors := []model.MeshType{model.MeshTypeIstio}

	direct, err := model.GetDataPlaneState(context.Background(), selectors, provider, []string{"cluster-1"})
	require.NoError(t, err)
	assert.Empty(t, direct)

	batch, err := model.BatchGetDataPlaneStateDetailed(context.Background(), selectors, provider, []string{"cluster-1"})
	require.NoError(t, err)
	require.Contains(t, batch, "cluster-1")
	assert.Empty(t, batch["cluster-1"].SelectorErrors)
	assert.Empty(t, batch["cluster-1"].Data[0].Proxies)
}

func TestGetDataPlaneState_ProxyEligibilityMatchesSQLiteLikeCaseInsensitive(t *testing.T) {
	db := setupTestDB(t)
	t.Cleanup(func() { _ = db.DBClose() })
	seedDataPlanePod(t, db, "case-insensitive-proxy", "cluster-1", "sidecar", "linkerd-system",
		corev1.PodSpec{Containers: []corev1.Container{{Name: "sidecar", Image: "example/envoy:PROXY"}}},
		corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{Name: "sidecar", Image: "example/envoy:proxy"}}})
	provider := &mockPersister{dbHandler: db}
	selectors := []model.MeshType{model.MeshTypeLinkerd}

	direct, err := model.GetDataPlaneState(context.Background(), selectors, provider, []string{"cluster-1"})
	require.NoError(t, err)
	require.Len(t, direct, 1)
	require.Len(t, direct[0].Proxies, 1)
	assert.Equal(t, "sidecar", direct[0].Proxies[0].ContainerName)

	batch, err := model.BatchGetDataPlaneState(context.Background(), selectors, provider, []string{"cluster-1"})
	require.NoError(t, err)
	require.Contains(t, batch, "cluster-1")
	require.Len(t, batch["cluster-1"], 1)
	require.Len(t, batch["cluster-1"][0].Proxies, 1)
	assert.Equal(t, "sidecar", batch["cluster-1"][0].Proxies[0].ContainerName)
}

func TestLinkerdPartialStatusPreservesExistingBehavior(t *testing.T) {
	db := setupTestDB(t)
	t.Cleanup(func() { _ = db.DBClose() })
	spec := corev1.PodSpec{Containers: []corev1.Container{{Name: "app", Image: "nginx"}, {Name: "linkerd-proxy", Image: "linkerd/proxy"}}}
	status := corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{Name: "linkerd-proxy", Image: "linkerd/proxy"}}}
	seedDataPlanePod(t, db, "partial-linkerd", "cluster-1", "partial", "linkerd-system", spec, status)
	provider := &mockPersister{dbHandler: db}
	selectors := []model.MeshType{model.MeshTypeLinkerd}
	direct, err := model.GetDataPlaneState(context.Background(), selectors, provider, []string{"cluster-1"})
	require.NoError(t, err)
	batch, err := model.BatchGetDataPlaneState(context.Background(), selectors, provider, []string{"cluster-1"})
	require.NoError(t, err)
	require.Len(t, direct, 1)
	require.Len(t, batch["cluster-1"], 1)
	assert.Empty(t, direct[0].Proxies)
	assert.Empty(t, batch["cluster-1"][0].Proxies)
}

func TestLinkerdDoesNotIncludeIstioExtractionChanges(t *testing.T) {
	db := setupTestDB(t)
	t.Cleanup(func() { _ = db.DBClose() })
	seedDataPlanePod(t, db, "partial-istio", "cluster-1", "partial", "linkerd-system", corev1.PodSpec{Containers: []corev1.Container{{Name: "app", Image: "nginx"}, {Name: "istio-proxy", Image: "istio/proxyv2"}}}, corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{Name: "istio-proxy", Image: "istio/proxyv2"}}})
	seedDataPlanePod(t, db, "image", "cluster-1", "image", "linkerd-system", corev1.PodSpec{Containers: []corev1.Container{{Name: "app", Image: "example/proxy-app"}, {Name: "linkerd-proxy", Image: "linkerd/proxy"}}}, corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{Name: "app", Image: "nginx"}, {Name: "linkerd-proxy", Image: "linkerd/proxy"}}})
	provider := &mockPersister{dbHandler: db}
	selectors := []model.MeshType{model.MeshTypeLinkerd, model.MeshTypeIstio, model.MeshTypeAllMesh}
	direct, err := model.GetDataPlaneState(context.Background(), selectors, provider, []string{"cluster-1"})
	require.NoError(t, err)
	batch, err := model.BatchGetDataPlaneState(context.Background(), selectors, provider, []string{"cluster-1"})
	require.NoError(t, err)
	for path, planes := range map[string][]*model.DataPlane{"direct": direct, "batch": batch["cluster-1"]} {
		t.Run(path, func(t *testing.T) {
			for _, plane := range planes {
				if plane.Name == "linkerd" {
					require.Len(t, plane.Proxies, 1)
					assert.Equal(t, "linkerd-proxy", plane.Proxies[0].ContainerName)
				}
			}
		})
	}
}

func TestIstioCandidateDoesNotExpandLinkerd(t *testing.T) {
	db := setupTestDB(t)
	t.Cleanup(func() { _ = db.DBClose() })
	seedDataPlanePod(t, db, "transition", "cluster-1", "transition", "linkerd-system", corev1.PodSpec{Containers: []corev1.Container{{Name: "app", Image: "nginx"}}}, corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{Name: "app", Image: "istio/proxyv2"}}})
	provider := &mockPersister{dbHandler: db}
	selectors := []model.MeshType{model.MeshTypeLinkerd, model.MeshTypeIstio}
	direct, err := model.GetDataPlaneState(context.Background(), selectors, provider, []string{"cluster-1"})
	require.NoError(t, err)
	batch, err := model.BatchGetDataPlaneState(context.Background(), selectors, provider, []string{"cluster-1"})
	require.NoError(t, err)
	for path, planes := range map[string][]*model.DataPlane{"direct": direct, "batch": batch["cluster-1"]} {
		t.Run(path, func(t *testing.T) {
			for _, plane := range planes {
				if plane.Name == "linkerd" {
					assert.Empty(t, plane.Proxies)
				}
				if plane.Name == "istio" {
					require.Len(t, plane.Proxies, 1)
					assert.Equal(t, "transition", plane.Proxies[0].ControlPlaneMemberName)
				}
			}
		})
	}
}

func TestRestartableLinkerdNamedIstioImageTransition(t *testing.T) {
	db := setupTestDB(t)
	t.Cleanup(func() { _ = db.DBClose() })
	always := corev1.ContainerRestartPolicyAlways
	for _, tc := range []struct{ id, specImage, statusImage string }{
		{"new", "istio/proxyv2:1.20", "linkerd/proxy"},
		{"old", "linkerd/proxy", "istio/proxyv2:1.20"},
	} {
		seedDataPlanePod(t, db, tc.id, "cluster-1", tc.id, "linkerd-system", corev1.PodSpec{InitContainers: []corev1.Container{{Name: "linkerd-proxy", Image: tc.specImage, RestartPolicy: &always}}}, corev1.PodStatus{InitContainerStatuses: []corev1.ContainerStatus{{Name: "linkerd-proxy", Image: tc.statusImage}}})
	}
	provider := &mockPersister{dbHandler: db}
	selectors := []model.MeshType{model.MeshTypeLinkerd, model.MeshTypeIstio, model.MeshTypeAllMesh}
	direct, err := model.GetDataPlaneState(context.Background(), selectors, provider, []string{"cluster-1"})
	require.NoError(t, err)
	batch, err := model.BatchGetDataPlaneState(context.Background(), selectors, provider, []string{"cluster-1"})
	require.NoError(t, err)
	for path, planes := range map[string][]*model.DataPlane{"direct": direct, "batch": batch["cluster-1"]} {
		t.Run(path, func(t *testing.T) {
			require.Len(t, planes, 3)
			for _, plane := range planes {
				var pods []string
				for _, proxy := range plane.Proxies {
					pods = append(pods, proxy.ControlPlaneMemberName)
				}
				assert.ElementsMatch(t, []string{"new", "old"}, pods, plane.Name)
			}
		})
	}
}
