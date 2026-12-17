package model

import (
	"context"
	"reflect"
	"strings"

	"github.com/meshery/meshery/server/models"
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

// GetDataPlaneState fetches data-plane proxy containers for the given mesh
// selectors (deduplicated, preserving order) and cluster IDs. It emits at
// most one entry per selector, and only when at least one pod matched the
// mesh namespace and cluster filter; such an entry may have no proxies when
// matched pods yield no extracted proxy containers.
func GetDataPlaneState(ctx context.Context, selectors []MeshType, provider models.GenericPersisterGetter, cid []string) ([]*DataPlane, error) {
	if len(selectors) > 0 {
		seenSel := make(map[MeshType]struct{}, len(selectors))
		uniqSel := make([]MeshType, 0, len(selectors))
		for _, s := range selectors {
			if _, ok := seenSel[s]; !ok {
				seenSel[s] = struct{}{}
				uniqSel = append(uniqSel, s)
			}
		}
		selectors = uniqSel
	}

	dataPlaneList := make([]*DataPlane, 0)
	cidMap := make(map[string]bool)

	for _, c := range cid {
		cidMap[c] = true
	}

	if provider == nil || provider.GetGenericPersister() == nil {
		return dataPlaneList, nil
	}

	for _, selector := range selectors {
		object := []meshsyncmodel.KubernetesResource{}
		result := provider.GetGenericPersister().Model(&meshsyncmodel.KubernetesResource{}).
			Preload("KubernetesResourceMeta", "namespace IN ?", controlPlaneNamespace[MeshType(selector)]).
			Preload("Status").
			Preload("Spec"). // get only resources specs that has proxy string inside its attributes
			Where("EXISTS(SELECT 1 FROM kubernetes_resource_specs rsp WHERE rsp.attribute LIKE ? AND rsp.id = kubernetes_resources.id)", `%proxy%`).
			// get only resources statuses that has proxy string inside its attributes
			Where("EXISTS(SELECT 1 FROM kubernetes_resource_statuses rst WHERE rst.attribute LIKE ? AND rst.id = kubernetes_resources.id)", `%proxy%`).
			Find(&object, "kind = ?", "Pod")

		if result.Error != nil {
			return nil, ErrQuery(result.Error)
		}
		proxies := make([]*Container, 0)
		hasMatchingPod := false
		for _, obj := range object {
			if !cidMap[obj.ClusterID] {
				continue
			}
			if meshsyncmodel.IsObject(obj) {
				hasMatchingPod = true
				podProxies, err := extractProxyContainers(obj)
				if err != nil {
					return nil, err
				}
				proxies = append(proxies, podProxies...)
			}
		}
		// Emit one DataPlane entry per selector whenever at least one pod matched
		// the mesh namespace and cluster filter, even if no proxy containers were
		// extracted (e.g. mismatched container/status slices), matching the
		// existing contract pinned by TestGetDataPlaneState_ContainerStartedStates.
		if hasMatchingPod {
			dataPlaneList = append(dataPlaneList, &DataPlane{
				Name:    strings.ToLower(selector.String()),
				Proxies: proxies,
			})
		}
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
	if len(clusterIDs) > 0 {
		seen := make(map[string]struct{}, len(clusterIDs))
		uniq := make([]string, 0, len(clusterIDs))
		for _, c := range clusterIDs {
			if c == "" {
				continue
			}
			if _, ok := seen[c]; !ok {
				seen[c] = struct{}{}
				uniq = append(uniq, c)
			}
		}
		clusterIDs = uniq
	}
	if len(selectors) > 0 {
		seenSel := make(map[MeshType]struct{}, len(selectors))
		uniqSel := make([]MeshType, 0, len(selectors))
		for _, s := range selectors {
			if _, ok := seenSel[s]; !ok {
				seenSel[s] = struct{}{}
				uniqSel = append(uniqSel, s)
			}
		}
		selectors = uniqSel
	}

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

	nsSeen := make(map[string]struct{})
	allNamespaces := make([]string, 0)
	nsToMeshTypes := make(map[string][]MeshType)
	for _, selector := range selectors {
		for _, ns := range controlPlaneNamespace[selector] {
			nsToMeshTypes[ns] = append(nsToMeshTypes[ns], selector)
			if _, ok := nsSeen[ns]; !ok {
				nsSeen[ns] = struct{}{}
				allNamespaces = append(allNamespaces, ns)
			}
		}
	}

	proxiesByCluster := make(map[string]map[MeshType][]*Container, len(clusterIDs))
	for _, cid := range clusterIDs {
		proxiesByCluster[cid] = make(map[MeshType][]*Container, len(selectors))
	}

	if len(allNamespaces) > 0 {
		if ctx == nil {
			ctx = context.Background()
		}
		var object []meshsyncmodel.KubernetesResource
		result := provider.GetGenericPersister().WithContext(ctx).Model(&meshsyncmodel.KubernetesResource{}).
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
