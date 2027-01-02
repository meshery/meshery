package model

import (
	"context"
	"reflect"
	"strings"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/encoding"

	meshsyncmodel "github.com/meshery/meshsync/pkg/model"

	corev1 "k8s.io/api/core/v1"
)

func extractProxyContainers(obj meshsyncmodel.KubernetesResource) ([]*Container, error) {
	if obj.Spec == nil || obj.Status == nil || obj.KubernetesResourceMeta == nil {
		return nil, nil
	}

	objspec := corev1.PodSpec{}
	objstatus := corev1.PodStatus{}

	// unmarshal resource_specs
	if err := encoding.Unmarshal([]byte(obj.Spec.Attribute), &objspec); err != nil {
		return nil, err
	}

	// unmarshal resource_statuses
	if err := encoding.Unmarshal([]byte(obj.Status.Attribute), &objstatus); err != nil {
		return nil, err
	}

	var proxies []*Container
	podName := obj.KubernetesResourceMeta.Name
	if len(objspec.Containers) == len(objstatus.ContainerStatuses) {
		proxies = appendProxyContainers(proxies, podName, objspec.Containers, objstatus.ContainerStatuses)
	}

	// Native sidecars report status alongside one-shot init containers, even before app containers start.
	for _, container := range objspec.InitContainers {
		if container.Name == "linkerd-proxy" && container.RestartPolicy != nil && *container.RestartPolicy == corev1.ContainerRestartPolicyAlways {
			proxies = appendProxyContainers(proxies, podName, []corev1.Container{container}, objstatus.InitContainerStatuses)
			break
		}
	}
	return proxies, nil
}

func appendProxyContainers(proxies []*Container, podName string, containers []corev1.Container, statuses []corev1.ContainerStatus) []*Container {
	for i := range statuses {
		var container corev1.Container
		status := statuses[i]
		// filter based on Name/Image since the GORM query matches any container in the pod
		if !strings.Contains(status.Name, "proxy") && !strings.Contains(status.Image, "proxy") {
			continue
		}
		found := false
		for j := range containers {
			if containers[j].Name == status.Name {
				container = containers[j]
				found = true
				break
			}
		}
		if !found {
			continue
		}
		// Started is nil until the kubelet reports startup-probe status; treat unknown as not started.
		started := status.Started != nil && *status.Started
		proxyStatus := &ContainerStatus{
			ContainerStatusName: status.Name,
			State:               status.State,
			LastState:           status.LastTerminationState,
			Started:             started,
			Ready:               status.Ready,
			RestartCount:        status.RestartCount,
			ImageID:             status.ImageID,
			Image:               status.Image,
			ContainerID:         status.ContainerID,
		}
		proxyPorts := make([]*ContainerPort, 0, len(container.Ports))
		for _, port := range container.Ports {
			portName := port.Name
			proxyPorts = append(proxyPorts, &ContainerPort{
				Name:          &portName,
				ContainerPort: int(port.ContainerPort),
				Protocol:      reflect.ValueOf(port.Protocol).String(),
			})
		}
		proxies = append(proxies, &Container{
			ContainerName:          container.Name,
			Image:                  container.Image,
			Ports:                  proxyPorts,
			Status:                 proxyStatus,
			ControlPlaneMemberName: podName,
			Resources:              container.Resources,
		})
	}
	return proxies
}

// queryDataPlanePods fetches Pod rows for clusterIDs within allNamespaces that carry proxy
// attributes in both Spec and Status using SQL pushdown.
func queryDataPlanePods(ctx context.Context, persister *database.Handler, clusterIDs, allNamespaces []string) ([]meshsyncmodel.KubernetesResource, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var object []meshsyncmodel.KubernetesResource
	result := persister.WithContext(ctx).Model(&meshsyncmodel.KubernetesResource{}).
		Preload("KubernetesResourceMeta", "namespace IN ?", allNamespaces).
		Preload("Status").
		Preload("Spec").
		Where("cluster_id IN (?)", clusterIDs).
		Where("EXISTS(SELECT 1 FROM kubernetes_resource_object_meta rom WHERE rom.id = kubernetes_resources.id AND rom.namespace IN ?)", allNamespaces).
		Where("EXISTS(SELECT 1 FROM kubernetes_resource_specs rsp WHERE rsp.attribute LIKE ? AND rsp.id = kubernetes_resources.id)", `%proxy%`).
		Where("EXISTS(SELECT 1 FROM kubernetes_resource_statuses rst WHERE rst.attribute LIKE ? AND rst.id = kubernetes_resources.id)", `%proxy%`).
		Find(&object, "kind = ?", "Pod")
	if result.Error != nil {
		return nil, ErrQuery(result.Error)
	}
	return object, nil
}

// GetDataPlaneState fetches data-plane proxy containers for the given mesh
// selectors (deduplicated, preserving order) and cluster IDs. It emits at
// most one entry per selector, and only when at least one pod matched the
// mesh namespace and cluster filter; such an entry may have no proxies when
// matched pods yield no extracted proxy containers.
func GetDataPlaneState(ctx context.Context, selectors []MeshType, provider models.GenericPersisterGetter, cid []string) ([]*DataPlane, error) {
	cid = dedupeNonEmptyStrings(cid)
	selectors = dedupeMeshTypes(selectors)
	dataPlaneList := make([]*DataPlane, 0)
	if provider == nil || provider.GetGenericPersister() == nil || len(cid) == 0 || len(selectors) == 0 {
		return dataPlaneList, nil
	}

	allNamespaces, nsToMeshTypes := collectMeshNamespaces(selectors)
	if len(allNamespaces) == 0 {
		return dataPlaneList, nil
	}

	object, err := queryDataPlanePods(ctx, provider.GetGenericPersister(), cid, allNamespaces)
	if err != nil {
		return nil, err
	}

	matchedSelectors := make(map[MeshType]bool, len(selectors))
	proxiesBySelector := make(map[MeshType][]*Container, len(selectors))
	cidMap := make(map[string]bool, len(cid))
	for _, c := range cid {
		cidMap[c] = true
	}

	for _, obj := range object {
		if !cidMap[obj.ClusterID] || !meshsyncmodel.IsObject(obj) {
			continue
		}
		affectedSelectors := nsToMeshTypes[obj.KubernetesResourceMeta.Namespace]
		if len(affectedSelectors) == 0 {
			continue
		}
		for _, meshType := range affectedSelectors {
			matchedSelectors[meshType] = true
		}
		podProxies, err := extractProxyContainers(obj)
		if err != nil {
			return nil, err
		}
		for _, meshType := range affectedSelectors {
			proxiesBySelector[meshType] = append(proxiesBySelector[meshType], podProxies...)
		}
	}

	// Emit one DataPlane entry per selector whenever at least one pod matched
	// the mesh namespace and cluster filter, even if no proxy containers were
	// extracted (e.g. mismatched container/status slices), matching the
	// existing contract pinned by TestGetDataPlaneState_ContainerStartedStates.
	for _, selector := range selectors {
		if !matchedSelectors[selector] {
			continue
		}
		proxies := proxiesBySelector[selector]
		if proxies == nil {
			proxies = make([]*Container, 0)
		}
		dataPlaneList = append(dataPlaneList, &DataPlane{
			Name:    strings.ToLower(selector.String()),
			Proxies: proxies,
		})
	}

	return dataPlaneList, nil
}

// DataPlaneClusterResult holds per-cluster data planes along with any selector-scoped Pod decode errors.
type DataPlaneClusterResult struct {
	Data           []*DataPlane
	SelectorErrors map[MeshType]error
}

// BatchGetDataPlaneState fetches data-plane proxy containers for multiple clusters
// and mesh selectors in a single batched SQL query with cluster_id and namespace pushdown,
// grouping results by clusterID.
func BatchGetDataPlaneState(ctx context.Context, selectors []MeshType, provider models.GenericPersisterGetter, clusterIDs []string) (map[string][]*DataPlane, error) {
	detailed, err := BatchGetDataPlaneStateDetailed(ctx, selectors, provider, clusterIDs)
	if err != nil {
		return nil, err
	}
	resultMap := make(map[string][]*DataPlane, len(detailed))
	for cid, clusterRes := range detailed {
		for _, sel := range selectors {
			if selErr, ok := clusterRes.SelectorErrors[sel]; ok {
				return nil, selErr
			}
		}
		resultMap[cid] = clusterRes.Data
	}
	return resultMap, nil
}

// BatchGetDataPlaneStateDetailed fetches data-plane proxy containers for multiple clusters and mesh
// selectors in a single batched SQL query, scoping Pod decode errors to the affected cluster and selectors.
func BatchGetDataPlaneStateDetailed(ctx context.Context, selectors []MeshType, provider models.GenericPersisterGetter, clusterIDs []string) (map[string]*DataPlaneClusterResult, error) {
	clusterIDs = dedupeNonEmptyStrings(clusterIDs)
	selectors = dedupeMeshTypes(selectors)

	resultMap := make(map[string]*DataPlaneClusterResult, len(clusterIDs))
	for _, cid := range clusterIDs {
		resultMap[cid] = &DataPlaneClusterResult{
			Data:           make([]*DataPlane, 0, len(selectors)),
			SelectorErrors: make(map[MeshType]error),
		}
	}

	if provider == nil || provider.GetGenericPersister() == nil || len(clusterIDs) == 0 || len(selectors) == 0 {
		return resultMap, nil
	}

	allNamespaces, nsToMeshTypes := collectMeshNamespaces(selectors)

	proxiesByCluster := make(map[string]map[MeshType][]*Container, len(clusterIDs))
	for _, cid := range clusterIDs {
		proxiesByCluster[cid] = make(map[MeshType][]*Container, len(selectors))
	}

	if len(allNamespaces) > 0 {
		object, err := queryDataPlanePods(ctx, provider.GetGenericPersister(), clusterIDs, allNamespaces)
		if err != nil {
			return nil, err
		}

		for _, obj := range object {
			if !meshsyncmodel.IsObject(obj) {
				continue
			}
			clusterRes, ok := resultMap[obj.ClusterID]
			if !ok {
				continue
			}
			affectedSelectors := nsToMeshTypes[obj.KubernetesResourceMeta.Namespace]
			podProxies, err := extractProxyContainers(obj)
			if err != nil {
				for _, meshType := range affectedSelectors {
					if _, exists := clusterRes.SelectorErrors[meshType]; !exists {
						clusterRes.SelectorErrors[meshType] = err
					}
				}
				continue
			}
			if len(podProxies) == 0 {
				continue
			}
			clusterBuckets := proxiesByCluster[obj.ClusterID]
			for _, meshType := range affectedSelectors {
				clusterBuckets[meshType] = append(clusterBuckets[meshType], podProxies...)
			}
		}
	}

	for _, cid := range clusterIDs {
		for _, selector := range selectors {
			proxies := proxiesByCluster[cid][selector]
			if proxies == nil {
				proxies = make([]*Container, 0)
			}
			resultMap[cid].Data = append(resultMap[cid].Data, &DataPlane{
				Name:    strings.ToLower(selector.String()),
				Proxies: proxies,
			})
		}
	}

	return resultMap, nil
}
