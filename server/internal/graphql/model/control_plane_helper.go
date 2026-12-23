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
	cid = dedupeNonEmptyStrings(cid)
	selectors = dedupeMeshTypes(selectors)
	if len(cid) == 0 {
		return make([]*ControlPlane, 0), nil
	}

	batchMap, err := BatchGetControlPlaneState(ctx, selectors, provider, cid)
	if err != nil {
		return nil, err
	}
	controlplanelist := make([]*ControlPlane, 0, len(selectors))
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
	clusterIDs = dedupeNonEmptyStrings(clusterIDs)
	selectors = dedupeMeshTypes(selectors)

	resultMap := make(map[string]*ControlPlaneClusterResult, len(clusterIDs))
	for _, cid := range clusterIDs {
		resultMap[cid] = &ControlPlaneClusterResult{
			Data: make([]*ControlPlane, 0, len(selectors)),
		}
	}

	if provider == nil || provider.GetGenericPersister() == nil || len(clusterIDs) == 0 || len(selectors) == 0 {
		return resultMap, nil
	}

	allNamespaces, nsToMeshTypes := collectMeshNamespaces(selectors)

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
				if tag := imageVersion(objspec.Containers[0].Image); tag != "" {
					version = tag
				}
			}
			component := strings.Split(obj.KubernetesResourceMeta.GenerateName, "-")[0]
			for _, meshType := range nsToMeshTypes[obj.KubernetesResourceMeta.Namespace] {
				if len(controlPlaneImageOrgs[meshType]) != 0 && !haveCommonElements(controlPlaneImageOrgs[meshType], imageOrgs) {
					continue
				}
				clusterBuckets[meshType] = append(clusterBuckets[meshType], &ControlPlaneMember{
					Name:      obj.KubernetesResourceMeta.Name,
					Component: component,
					Version:   version,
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

// imageVersion returns the tag of an image reference, or "" when the image
// carries no tag (for example, a digest-pinned image). A registry port is part
// of the path, not the tag, so only a colon after the last "/" counts.
func imageVersion(image string) string {
	if i := strings.Index(image, "@"); i >= 0 {
		image = image[:i]
	}
	colon := strings.LastIndex(image, ":")
	if colon <= strings.LastIndex(image, "/") {
		return ""
	}
	return image[colon+1:]
}

// imageOrg returns the first repository component after an optional registry.
// A nested repository still belongs to its top-level organisation.
func imageOrg(image string) string {
	first, rest, ok := strings.Cut(image, "/")
	if !ok {
		return ""
	}
	if first == "localhost" || strings.ContainsAny(first, ".:") {
		org, _, hasImage := strings.Cut(rest, "/")
		if !hasImage {
			return ""
		}
		return org
	}
	return first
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
