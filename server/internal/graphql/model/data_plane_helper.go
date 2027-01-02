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

func extractProxyContainers(obj meshsyncmodel.KubernetesResource) ([]*Container, []*Container, bool, error) {
	if obj.Spec == nil || obj.Status == nil || obj.KubernetesResourceMeta == nil {
		return nil, nil, false, nil
	}
	objspec := corev1.PodSpec{}
	objstatus := corev1.PodStatus{}

	// unmarshal resource_specs
	specErr := encoding.Unmarshal([]byte(obj.Spec.Attribute), &objspec)

	// unmarshal resource_statuses
	statusErr := encoding.Unmarshal([]byte(obj.Status.Attribute), &objstatus)
	hasIstioProxy := hasIstioProxyInSpec(objspec) || hasIstioProxyInStatus(objstatus)
	if specErr != nil {
		return nil, nil, hasIstioProxy, specErr
	}
	if statusErr != nil {
		return nil, nil, hasIstioProxy, statusErr
	}

	var proxies, istioInitProxies []*Container
	podName := obj.KubernetesResourceMeta.Name
	if len(objspec.Containers) == len(objstatus.ContainerStatuses) {
		proxies = appendProxyContainers(proxies, podName, objspec.Containers, objstatus.ContainerStatuses, false)
	}
	for _, container := range objspec.Containers {
		if !hasIstioProxyContainer([]corev1.Container{container}, objstatus.ContainerStatuses) {
			continue
		}
		for _, status := range objstatus.ContainerStatuses {
			if status.Name == container.Name && (len(objspec.Containers) != len(objstatus.ContainerStatuses) || (!strings.Contains(status.Name, "proxy") && !strings.Contains(status.Image, "proxy"))) {
				istioInitProxies = appendProxyContainers(istioInitProxies, podName, []corev1.Container{container}, []corev1.ContainerStatus{status}, true)
			}
		}
	}
	hasIstioInitProxy := false
	for _, container := range objspec.InitContainers {
		if container.RestartPolicy == nil || *container.RestartPolicy != corev1.ContainerRestartPolicyAlways {
			continue
		}
		isIstio := hasIstioProxyContainer([]corev1.Container{container}, objstatus.InitContainerStatuses)
		hasIstioInitProxy = hasIstioInitProxy || isIstio
		if container.Name == "linkerd-proxy" {
			proxies = appendProxyContainers(proxies, podName, []corev1.Container{container}, objstatus.InitContainerStatuses, false)
		} else if isIstio {
			istioInitProxies = appendProxyContainers(istioInitProxies, podName, []corev1.Container{container}, objstatus.InitContainerStatuses, true)
		}
	}
	hasIstioProxy = hasIstioProxyContainer(objspec.Containers, objstatus.ContainerStatuses) || hasIstioInitProxy
	return proxies, istioInitProxies, hasIstioProxy, nil
}

func isIstioProxyContainer(name, image string) bool {
	image = strings.SplitN(image, "@", 2)[0]
	if colon := strings.LastIndex(image, ":"); colon > strings.LastIndex(image, "/") {
		image = image[:colon]
	}
	return name == "istio-proxy" || image == "istio/proxyv2" || strings.HasSuffix(image, "/istio/proxyv2") || image == "istio-proxy" || strings.HasSuffix(image, "/istio-proxy")
}

func hasIstioProxyInSpec(spec corev1.PodSpec) bool {
	for _, container := range append(append([]corev1.Container(nil), spec.Containers...), spec.InitContainers...) {
		if isIstioProxyContainer(container.Name, container.Image) {
			return true
		}
	}
	return false
}

func hasIstioProxyInStatus(status corev1.PodStatus) bool {
	for _, container := range append(append([]corev1.ContainerStatus(nil), status.ContainerStatuses...), status.InitContainerStatuses...) {
		if isIstioProxyContainer(container.Name, container.Image) {
			return true
		}
	}
	return false
}

func hasIstioProxyContainer(containers []corev1.Container, statuses []corev1.ContainerStatus) bool {
	for _, container := range containers {
		for _, status := range statuses {
			if status.Name != container.Name {
				continue
			}
			if isIstioProxyContainer(container.Name, container.Image) || isIstioProxyContainer(status.Name, status.Image) {
				return true
			}
		}
	}
	return false
}

func appendProxyContainers(proxies []*Container, podName string, containers []corev1.Container, statuses []corev1.ContainerStatus, istio bool) []*Container {
	for i := range statuses {
		var container corev1.Container
		status := statuses[i]
		// filter based on Name/Image since the GORM query matches any container in the pod

		found := false
		for j := range containers {
			if containers[j].Name == status.Name {
				container = containers[j]
				found = true
				break
			}
		}
		if !found || (!strings.Contains(status.Name, "proxy") && !strings.Contains(status.Image, "proxy") && (!istio || !isIstioProxyContainer(container.Name, container.Image))) {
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

// queryDataPlanePods fetches Pod rows for clusterIDs within allNamespaces, plus Istio-identified
// workload Pods from any namespace when requested, using SQL pushdown for cluster and proxy attributes.
func queryDataPlanePods(ctx context.Context, persister *database.Handler, clusterIDs, allNamespaces []string, includeIstioWorkloads bool) ([]meshsyncmodel.KubernetesResource, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var object []meshsyncmodel.KubernetesResource
	query := persister.WithContext(ctx).Model(&meshsyncmodel.KubernetesResource{})
	if includeIstioWorkloads {
		query = query.Preload("KubernetesResourceMeta").
			Where(`EXISTS(SELECT 1 FROM kubernetes_resource_object_meta rom WHERE rom.id = kubernetes_resources.id)
				AND ((EXISTS(SELECT 1 FROM kubernetes_resource_object_meta rom WHERE rom.id = kubernetes_resources.id AND rom.namespace IN ?)
					AND EXISTS(SELECT 1 FROM kubernetes_resource_specs rsp WHERE rsp.id = kubernetes_resources.id AND rsp.attribute LIKE ?)
					AND EXISTS(SELECT 1 FROM kubernetes_resource_statuses rst WHERE rst.id = kubernetes_resources.id AND rst.attribute LIKE ?))
				OR EXISTS(SELECT 1 FROM kubernetes_resource_specs rsp WHERE rsp.id = kubernetes_resources.id AND (rsp.attribute LIKE ? OR rsp.attribute LIKE ?))
				OR EXISTS(SELECT 1 FROM kubernetes_resource_statuses rst WHERE rst.id = kubernetes_resources.id AND (rst.attribute LIKE ? OR rst.attribute LIKE ?)))`,
				allNamespaces, `%proxy%`, `%proxy%`, `%istio-proxy%`, `%istio/proxyv2%`, `%istio-proxy%`, `%istio/proxyv2%`)
	} else {
		query = query.Preload("KubernetesResourceMeta", "namespace IN ?", allNamespaces).
			Where("EXISTS(SELECT 1 FROM kubernetes_resource_object_meta rom WHERE rom.id = kubernetes_resources.id AND rom.namespace IN ?)", allNamespaces).
			Where("EXISTS(SELECT 1 FROM kubernetes_resource_specs rsp WHERE rsp.attribute LIKE ? AND rsp.id = kubernetes_resources.id)", `%proxy%`).
			Where("EXISTS(SELECT 1 FROM kubernetes_resource_statuses rst WHERE rst.attribute LIKE ? AND rst.id = kubernetes_resources.id)", `%proxy%`)
	}
	result := query.Preload("Status").Preload("Spec").
		Where("cluster_id IN (?)", clusterIDs).
		Find(&object, "kind = ?", "Pod")
	if result.Error != nil {
		return nil, ErrQuery(result.Error)
	}
	return object, nil
}

func includesIstioWorkloads(selectors []MeshType) bool {
	for _, selector := range selectors {
		if selector == MeshTypeIstio || selector == MeshTypeAllMesh {
			return true
		}
	}
	return false
}

func meshSelectorsForPod(obj meshsyncmodel.KubernetesResource, nsToMeshTypes map[string][]MeshType, selectors []MeshType, hasIstioProxy bool) []MeshType {
	var affectedSelectors []MeshType
	legacyCandidate := obj.Spec != nil && obj.Status != nil && strings.Contains(strings.ToLower(obj.Spec.Attribute), "proxy") && strings.Contains(strings.ToLower(obj.Status.Attribute), "proxy")
	for _, selector := range nsToMeshTypes[obj.KubernetesResourceMeta.Namespace] {
		if legacyCandidate || selector == MeshTypeIstio || selector == MeshTypeAllMesh {
			affectedSelectors = append(affectedSelectors, selector)
		}
	}
	if !hasIstioProxy {
		return affectedSelectors
	}

	for _, selector := range selectors {
		if selector != MeshTypeIstio && selector != MeshTypeAllMesh {
			continue
		}
		matched := false
		for _, affectedSelector := range affectedSelectors {
			if affectedSelector == selector {
				matched = true
				break
			}
		}
		if !matched {
			affectedSelectors = append(affectedSelectors, selector)
		}
	}
	return affectedSelectors
}

func containsMeshType(selectors []MeshType, selector MeshType) bool {
	for _, candidate := range selectors {
		if candidate == selector {
			return true
		}
	}
	return false
}

func proxiesForSelector(selector MeshType, proxies, istioInitProxies []*Container, namespaceMatched bool) []*Container {
	if namespaceMatched || (selector != MeshTypeIstio && selector != MeshTypeAllMesh) {
		if selector == MeshTypeAllMesh || selector == MeshTypeIstio {
			return append(append([]*Container(nil), proxies...), istioInitProxies...)
		}
		return proxies
	}

	istioProxies := make([]*Container, 0, len(proxies))
	for _, proxy := range proxies {
		if proxy != nil && (isIstioProxyContainer(proxy.ContainerName, proxy.Image) || (proxy.Status != nil && isIstioProxyContainer(proxy.Status.ContainerStatusName, proxy.Status.Image))) {
			istioProxies = append(istioProxies, proxy)
		}
	}
	return append(istioProxies, istioInitProxies...)
}

// GetDataPlaneState fetches data-plane proxy containers for the given mesh
// selectors (deduplicated, preserving order) and cluster IDs. It emits at
// most one entry per selector, and only when at least one pod matched the
// mesh's control-plane namespace or, for Istio and AllMesh, contained an Istio
// proxy in the requested cluster. Such an entry may have no proxies when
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

	includeIstioWorkloads := includesIstioWorkloads(selectors)
	object, err := queryDataPlanePods(ctx, provider.GetGenericPersister(), cid, allNamespaces, includeIstioWorkloads)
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
		podProxies, istioInitProxies, hasIstioProxy, err := extractProxyContainers(obj)
		affectedSelectors := meshSelectorsForPod(obj, nsToMeshTypes, selectors, hasIstioProxy && includeIstioWorkloads)
		if err != nil {
			if len(affectedSelectors) > 0 {
				return nil, err
			}
			continue
		}
		if len(affectedSelectors) == 0 {
			continue
		}
		for _, meshType := range affectedSelectors {
			matchedSelectors[meshType] = true
		}
		for _, meshType := range affectedSelectors {
			proxiesBySelector[meshType] = append(proxiesBySelector[meshType], proxiesForSelector(meshType, podProxies, istioInitProxies, containsMeshType(nsToMeshTypes[obj.KubernetesResourceMeta.Namespace], meshType))...)
		}
	}

	// Emit one DataPlane entry per selector whenever at least one pod matched
	// the mesh namespace or Istio proxy identity and cluster filter, even if no
	// proxy containers were extracted.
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
// and mesh selectors in a single batched SQL query with cluster_id and proxy-attribute
// pushdown, grouping results by clusterID. Istio and AllMesh selectors include Istio proxies
// from any namespace.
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
	includeIstioWorkloads := includesIstioWorkloads(selectors)

	proxiesByCluster := make(map[string]map[MeshType][]*Container, len(clusterIDs))
	for _, cid := range clusterIDs {
		proxiesByCluster[cid] = make(map[MeshType][]*Container, len(selectors))
	}

	if len(allNamespaces) > 0 {
		object, err := queryDataPlanePods(ctx, provider.GetGenericPersister(), clusterIDs, allNamespaces, includeIstioWorkloads)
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
			podProxies, istioInitProxies, hasIstioProxy, err := extractProxyContainers(obj)
			if err != nil {
				affectedSelectors := meshSelectorsForPod(obj, nsToMeshTypes, selectors, hasIstioProxy && includeIstioWorkloads)
				for _, meshType := range affectedSelectors {
					if _, exists := clusterRes.SelectorErrors[meshType]; !exists {
						clusterRes.SelectorErrors[meshType] = err
					}
				}
				continue
			}
			affectedSelectors := meshSelectorsForPod(obj, nsToMeshTypes, selectors, hasIstioProxy && includeIstioWorkloads)
			if len(affectedSelectors) == 0 {
				continue
			}
			if len(podProxies) == 0 && len(istioInitProxies) == 0 {
				continue
			}
			clusterBuckets := proxiesByCluster[obj.ClusterID]
			for _, meshType := range affectedSelectors {
				clusterBuckets[meshType] = append(clusterBuckets[meshType], proxiesForSelector(meshType, podProxies, istioInitProxies, containsMeshType(nsToMeshTypes[obj.KubernetesResourceMeta.Namespace], meshType))...)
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
