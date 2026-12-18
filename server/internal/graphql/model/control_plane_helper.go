package model

import (
	"context"
	"strings"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/encoding"

	meshsyncmodel "github.com/meshery/meshsync/pkg/model"

	corev1 "k8s.io/api/core/v1"
)

// GetControlPlaneState fetches the control plane state across the specified clusters and mesh types.
func GetControlPlaneState(ctx context.Context, selectors []MeshType, provider models.GenericPersisterGetter, cid []string) ([]*ControlPlane, error) {
	if len(cid) > 0 {
		seen := make(map[string]struct{}, len(cid))
		uniq := make([]string, 0, len(cid))
		for _, c := range cid {
			if _, ok := seen[c]; !ok {
				seen[c] = struct{}{}
				uniq = append(uniq, c)
			}
		}
		cid = uniq

		batchMap, err := BatchGetControlPlaneState(ctx, selectors, provider, cid)
		if err != nil {
			return nil, err
		}
		controlplanelist := make([]*ControlPlane, 0)
		for _, selector := range selectors {
			selectorName := strings.ToLower(selector.String())
			var members []*ControlPlaneMember
			for _, c := range cid {
				for _, cp := range batchMap[c] {
					if cp.Name == selectorName {
						members = append(members, cp.Members...)
					}
				}
			}
			controlplanelist = append(controlplanelist, &ControlPlane{
				Name:    selectorName,
				Members: members,
			})
		}
		return controlplanelist, nil
	}

	object := []meshsyncmodel.KubernetesResource{}
	controlplanelist := make([]*ControlPlane, 0)
	cidMap := make(map[string]bool)

	for _, c := range cid {
		cidMap[c] = true
	}

	if provider == nil || provider.GetGenericPersister() == nil {
		return controlplanelist, nil
	}

	for _, selector := range selectors {
		result := provider.GetGenericPersister().Model(&meshsyncmodel.KubernetesResource{}).
			Preload("KubernetesResourceMeta", "namespace IN ?", controlPlaneNamespace[MeshType(selector)]).
			Preload("KubernetesResourceMeta.Labels", "kind = ?", meshsyncmodel.KindLabel).
			Preload("KubernetesResourceMeta.Annotations", "kind = ?", meshsyncmodel.KindAnnotation).
			Preload("Spec").
			Preload("Status").
			Find(&object, "kind = ?", "Pod")
		if result.Error != nil {
			return nil, ErrQuery(result.Error)
		}
		members := make([]*ControlPlaneMember, 0)
		for _, obj := range object {
			if !cidMap[obj.ClusterID] {
				continue
			}
			if meshsyncmodel.IsObject(obj) && obj.Spec != nil {
				objspec := corev1.PodSpec{}
				err := encoding.Unmarshal([]byte(obj.Spec.Attribute), &objspec)
				if err != nil {
					return nil, err
				}
				imageOrgs := make(map[string]bool)
				for _, c := range objspec.Containers {
					if org := imageOrg(c.Image); org != "" {
						imageOrgs[org] = true
					}
				}
				version := "unknown"
				if len(controlPlaneImageOrgs[MeshType(selector)]) != 0 && !haveCommonElements(controlPlaneImageOrgs[MeshType(selector)], imageOrgs) {
					continue
				}

				if len(objspec.Containers) > 0 {
					if imgParts := strings.Split(objspec.Containers[0].Image, ":"); len(imgParts) > 1 {
						version = imgParts[1]
					}
				}

				members = append(members, &ControlPlaneMember{
					Name:      obj.KubernetesResourceMeta.Name,
					Component: strings.Split(obj.KubernetesResourceMeta.GenerateName, "-")[0],
					Version:   strings.Split(version, "@")[0],
					Namespace: obj.KubernetesResourceMeta.Namespace,
				})
			}
		}
		controlplanelist = append(controlplanelist, &ControlPlane{
			Name:    strings.ToLower(selector.String()),
			Members: members,
		})
	}

	return controlplanelist, nil
}

// ControlPlaneClusterResult holds per-cluster control planes and any cluster-scoped Pod decode error.
type ControlPlaneClusterResult struct {
	Data []*ControlPlane
	Err  error
}

// BatchGetControlPlaneState fetches control plane data for multiple clusters and mesh selectors
// in a single batched SQL query with cluster_id and namespace pushdown, grouping results by clusterID.
func BatchGetControlPlaneState(ctx context.Context, selectors []MeshType, provider models.GenericPersisterGetter, clusterIDs []string) (map[string][]*ControlPlane, error) {
	detailed, err := BatchGetControlPlaneStateDetailed(ctx, selectors, provider, clusterIDs)
	if err != nil {
		return nil, err
	}
	resultMap := make(map[string][]*ControlPlane, len(detailed))
	for cid, clusterRes := range detailed {
		if clusterRes.Err != nil {
			return nil, clusterRes.Err
		}
		resultMap[cid] = clusterRes.Data
	}
	return resultMap, nil
}

// BatchGetControlPlaneStateDetailed fetches control plane data for multiple clusters and mesh selectors
// in a single batched SQL query, scoping Pod spec decode errors to the cluster that produced them.
func BatchGetControlPlaneStateDetailed(ctx context.Context, selectors []MeshType, provider models.GenericPersisterGetter, clusterIDs []string) (map[string]*ControlPlaneClusterResult, error) {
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

	resultMap := make(map[string]*ControlPlaneClusterResult, len(clusterIDs))
	for _, cid := range clusterIDs {
		resultMap[cid] = &ControlPlaneClusterResult{
			Data: make([]*ControlPlane, 0, len(selectors)),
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

	membersByCluster := make(map[string]map[MeshType][]*ControlPlaneMember, len(clusterIDs))
	for _, cid := range clusterIDs {
		membersByCluster[cid] = make(map[MeshType][]*ControlPlaneMember, len(selectors))
	}

	if len(allNamespaces) > 0 {
		if ctx == nil {
			ctx = context.Background()
		}
		var object []meshsyncmodel.KubernetesResource
		result := provider.GetGenericPersister().WithContext(ctx).Model(&meshsyncmodel.KubernetesResource{}).
			Preload("KubernetesResourceMeta", "namespace IN ?", allNamespaces).
			Preload("Spec").
			Where("cluster_id IN (?)", clusterIDs).
			Where("EXISTS(SELECT 1 FROM kubernetes_resource_object_meta rom WHERE rom.id = kubernetes_resources.id AND rom.namespace IN ?)", allNamespaces).
			Find(&object, "kind = ?", "Pod")
		if result.Error != nil {
			return nil, ErrQuery(result.Error)
		}

		for _, obj := range object {
			if !meshsyncmodel.IsObject(obj) || obj.Spec == nil {
				continue
			}
			clusterBuckets, ok := membersByCluster[obj.ClusterID]
			if !ok {
				continue
			}
			objspec := corev1.PodSpec{}
			if err := encoding.Unmarshal([]byte(obj.Spec.Attribute), &objspec); err != nil {
				if clusterRes := resultMap[obj.ClusterID]; clusterRes != nil && clusterRes.Err == nil {
					clusterRes.Err = err
				}
				continue
			}
			imageOrgs := make(map[string]bool)
			for _, c := range objspec.Containers {
				if org := imageOrg(c.Image); org != "" {
					imageOrgs[org] = true
				}
			}
			version := "unknown"
			if len(objspec.Containers) > 0 {
				if imgParts := strings.Split(objspec.Containers[0].Image, ":"); len(imgParts) > 1 {
					version = imgParts[1]
				}
			}
			component := strings.Split(obj.KubernetesResourceMeta.GenerateName, "-")[0]
			trimmedVersion := strings.Split(version, "@")[0]
			for _, meshType := range nsToMeshTypes[obj.KubernetesResourceMeta.Namespace] {
				if len(controlPlaneImageOrgs[meshType]) != 0 && !haveCommonElements(controlPlaneImageOrgs[meshType], imageOrgs) {
					continue
				}
				clusterBuckets[meshType] = append(clusterBuckets[meshType], &ControlPlaneMember{
					Name:      obj.KubernetesResourceMeta.Name,
					Component: component,
					Version:   trimmedVersion,
					Namespace: obj.KubernetesResourceMeta.Namespace,
				})
			}
		}
	}

	for _, cid := range clusterIDs {
		for _, selector := range selectors {
			members := membersByCluster[cid][selector]
			if members == nil {
				members = make([]*ControlPlaneMember, 0)
			}
			resultMap[cid].Data = append(resultMap[cid].Data, &ControlPlane{
				Name:    strings.ToLower(selector.String()),
				Members: members,
			})
		}
	}

	return resultMap, nil
}

// imageOrg returns the organisation segment of a container image reference.
// Registry hosts are optional, so the org is the segment before the image
// name, not simply the second path segment: "cilium/cilium:v1.15.6" and
// "docker.io/cilium/cilium:v1.15.6" both yield "cilium". Images without an
// organisation segment yield an empty string.
func imageOrg(image string) string {
	name := image
	if i := strings.Index(name, "@"); i >= 0 {
		name = name[:i]
	}
	if i := strings.LastIndex(name, ":"); i > strings.LastIndex(name, "/") {
		name = name[:i]
	}
	parts := strings.Split(name, "/")
	if len(parts) < 2 {
		return ""
	}
	return parts[len(parts)-2]
}

// haveCommonElements returns true if any element of slice a exists in map b.
func haveCommonElements(a []string, b map[string]bool) bool {
	for _, ae := range a {
		if b[ae] {
			return true
		}
	}
	return false
}
