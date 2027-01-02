package resolver

import (
	"context"
	"strings"

	"github.com/meshery/meshery/server/internal/graphql/dataloader"
	"github.com/meshery/meshery/server/internal/graphql/model"
	"github.com/meshery/meshery/server/models"
)

func (r *Resolver) getControlPlanes(ctx context.Context, provider models.GenericPersisterGetter, filter *model.ServiceMeshFilter) ([]*model.ControlPlane, error) {
	selectors := make([]model.MeshType, 0)
	if filter.Type == nil || *filter.Type == model.MeshTypeAllMesh {
		selectors = append(selectors, model.AllMeshType...)
	} else {
		selectors = append(selectors, *filter.Type)
	}
	var cids []string
	if len(filter.K8sClusterIDs) != 0 {
		cids = model.DedupClusterIDs(filter.K8sClusterIDs)
	}

	loader := dataloader.For(ctx)
	if loader != nil && loader.ControlPlaneLoader != nil && len(cids) > 0 {
		clusterResults, err := loader.ControlPlaneLoader.LoadMany(cids, selectors)
		if err != nil {
			r.Log.Error(err)
			return nil, err
		}

		controlplanelist := make([]*model.ControlPlane, 0)
		for _, selector := range selectors {
			selectorName := strings.ToLower(selector.String())
			members := make([]*model.ControlPlaneMember, 0)
			for _, cid := range cids {
				for _, cp := range clusterResults[cid] {
					if cp.Name == selectorName {
						members = append(members, cp.Members...)
					}
				}
			}
			controlplanelist = append(controlplanelist, &model.ControlPlane{
				Name:    selectorName,
				Members: members,
			})
		}
		return controlplanelist, nil
	}

	controlplanelist, err := model.GetControlPlaneState(ctx, selectors, provider, cids)
	if err != nil {
		r.Log.Error(err)
		return nil, err
	}

	return controlplanelist, nil
}
