package resolver

import (
	"context"
	"strings"

	"github.com/meshery/meshery/server/internal/graphql/dataloader"
	"github.com/meshery/meshery/server/internal/graphql/model"
	"github.com/meshery/meshery/server/models"
)

func (r *Resolver) getDataPlanes(ctx context.Context, provider models.GenericPersisterGetter, filter *model.ServiceMeshFilter) ([]*model.DataPlane, error) {
	if filter == nil {
		return nil, ErrInvalidRequest
	}
	selectors := make([]model.MeshType, 0)
	if filter.Type == nil || *filter.Type == model.MeshTypeAllMesh {
		selectors = append(selectors, model.AllMeshType...)
	} else {
		selectors = append(selectors, *filter.Type)
	}
	var cids []string
	if len(filter.K8sClusterIDs) != 0 {
		seenCids := make(map[string]struct{}, len(filter.K8sClusterIDs))
		cids = make([]string, 0, len(filter.K8sClusterIDs))
		for _, c := range filter.K8sClusterIDs {
			if _, ok := seenCids[c]; !ok {
				seenCids[c] = struct{}{}
				cids = append(cids, c)
			}
		}
	}

	loader := dataloader.For(ctx)
	if loader != nil && loader.DataPlaneLoader != nil && len(cids) > 0 {
		clusterResults, err := loader.DataPlaneLoader.LoadMany(cids, selectors)
		if err != nil {
			if r.Log != nil {
				r.Log.Error(err)
			}
			return nil, err
		}

		dataPlaneList := make([]*model.DataPlane, 0, len(selectors))
		for _, selector := range selectors {
			selectorName := strings.ToLower(selector.String())
			proxies := make([]*model.Container, 0)
			for _, cid := range cids {
				for _, dp := range clusterResults[cid] {
					if dp.Name == selectorName {
						proxies = append(proxies, dp.Proxies...)
					}
				}
			}
			dataPlaneList = append(dataPlaneList, &model.DataPlane{
				Name:    selectorName,
				Proxies: proxies,
			})
		}
		return dataPlaneList, nil
	}

	dataPlaneList, err := model.GetDataPlaneState(ctx, selectors, provider, cids)
	if err != nil {
		if r.Log != nil {
			r.Log.Error(err)
		}
		return nil, err
	}

	return dataPlaneList, nil
}
