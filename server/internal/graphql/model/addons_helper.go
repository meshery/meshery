package model

import (
	"context"

	"github.com/meshery/meshery/server/models"

	meshsyncmodel "github.com/meshery/meshsync/pkg/model"
)

// GetAddonsState fetches addons across the specified clusters and mesh types.
func GetAddonsState(ctx context.Context, selectors []MeshType, provider models.GenericPersisterGetter, cid []string) ([]*AddonList, error) {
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

	addonlist := make([]*AddonList, 0)
	objects := make([]meshsyncmodel.KubernetesResource, 0)
	cidMap := make(map[string]bool)

	for _, c := range cid {
		cidMap[c] = true
	}

	if provider == nil || provider.GetGenericPersister() == nil {
		return addonlist, nil
	}

	for _, selector := range selectors {
		result := provider.GetGenericPersister().
			WithContext(ctx).
			Where("cluster_id IN ?", cid).
			Preload("KubernetesResourceMeta", "namespace IN ?", controlPlaneNamespace[selector]).
			Preload("KubernetesResourceMeta.Labels", "kind = ?", meshsyncmodel.KindLabel).
			Preload("KubernetesResourceMeta.Annotations", "kind = ?", meshsyncmodel.KindAnnotation).
			Preload("Spec").
			Preload("Status").
			Find(&objects, "kind = ?", "Service")

		if result.Error != nil {
			return nil, ErrQuery(result.Error)
		}

		for _, obj := range objects {
			if !cidMap[obj.ClusterID] {
				continue
			}
			if meshsyncmodel.IsObject(obj) && len(addonPortSelector[obj.KubernetesResourceMeta.Name]) > 0 {
				addonlist = append(addonlist, &AddonList{
					Name:  obj.KubernetesResourceMeta.Name,
					Owner: selector.String(),
				})
			}
		}
	}

	return addonlist, nil
}

// BatchGetAddonsState fetches addon data for multiple clusters and mesh selectors in a single
// batched SQL query with cluster_id and namespace pushdown, grouping results by clusterID.
func BatchGetAddonsState(ctx context.Context, selectors []MeshType, provider models.GenericPersisterGetter, clusterIDs []string) (map[string][]*AddonList, error) {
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

	resultMap := make(map[string][]*AddonList, len(clusterIDs))
	for _, cid := range clusterIDs {
		resultMap[cid] = make([]*AddonList, 0)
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
