package model

import (
	"context"

	"github.com/meshery/meshery/server/models"

	meshsyncmodel "github.com/meshery/meshsync/pkg/model"
)

// GetAddonsState fetches addons across the specified clusters and mesh types.
func GetAddonsState(ctx context.Context, selectors []MeshType, provider models.GenericPersisterGetter, cid []string) ([]*AddonList, error) {
	cid = dedupeNonEmptyStrings(cid)
	selectors = dedupeMeshTypes(selectors)
	if len(cid) == 0 {
		return make([]*AddonList, 0), nil
	}

	batchMap, err := BatchGetAddonsState(ctx, selectors, provider, cid)
	if err != nil {
		return nil, err
	}
	addonlist := make([]*AddonList, 0)
	for _, selector := range selectors {
		selectorName := selector.String()
		for _, c := range cid {
			for _, addon := range batchMap[c] {
				if addon.Owner == selectorName {
					addonlist = append(addonlist, addon)
				}
			}
		}
	}
	return addonlist, nil
}

// BatchGetAddonsState fetches addon data for multiple clusters and mesh selectors in a single
// batched SQL query with cluster_id and namespace pushdown, grouping results by clusterID.
func BatchGetAddonsState(ctx context.Context, selectors []MeshType, provider models.GenericPersisterGetter, clusterIDs []string) (map[string][]*AddonList, error) {
	clusterIDs = dedupeNonEmptyStrings(clusterIDs)
	selectors = dedupeMeshTypes(selectors)

	resultMap := make(map[string][]*AddonList, len(clusterIDs))
	for _, cid := range clusterIDs {
		resultMap[cid] = make([]*AddonList, 0)
	}

	if provider == nil || provider.GetGenericPersister() == nil || len(clusterIDs) == 0 || len(selectors) == 0 {
		return resultMap, nil
	}

	allNamespaces, nsToMeshTypes := collectMeshNamespaces(selectors)

	if len(allNamespaces) == 0 {
		return resultMap, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	var objects []meshsyncmodel.KubernetesResource
	result := provider.GetGenericPersister().WithContext(ctx).Model(&meshsyncmodel.KubernetesResource{}).
		Preload("KubernetesResourceMeta", "namespace IN ?", allNamespaces).
		Where("cluster_id IN (?)", clusterIDs).
		Where("EXISTS(SELECT 1 FROM kubernetes_resource_object_meta rom WHERE rom.id = kubernetes_resources.id AND rom.namespace IN ?)", allNamespaces).
		Find(&objects, "kind = ?", "Service")
	if result.Error != nil {
		return nil, ErrQuery(result.Error)
	}

	for _, obj := range objects {
		if !meshsyncmodel.IsObject(obj) || len(addonPortSelector[obj.KubernetesResourceMeta.Name]) == 0 {
			continue
		}
		if _, ok := resultMap[obj.ClusterID]; !ok {
			continue
		}
		for _, meshType := range nsToMeshTypes[obj.KubernetesResourceMeta.Namespace] {
			resultMap[obj.ClusterID] = append(resultMap[obj.ClusterID], &AddonList{
				Name:  obj.KubernetesResourceMeta.Name,
				Owner: meshType.String(),
			})
		}
	}

	return resultMap, nil
}
