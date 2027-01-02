package resolver

import (
	"context"
	"errors"

	"github.com/meshery/meshery/server/internal/graphql/model"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/models/meshmodel/entity"
	registry "github.com/meshery/meshkit/models/meshmodel/registry"
	regv1alpha3 "github.com/meshery/meshkit/models/meshmodel/registry/v1alpha3"
	regv1beta1 "github.com/meshery/meshkit/models/meshmodel/registry/v1beta1"
	"github.com/meshery/schemas/models/v1alpha3/relationship"
	"github.com/meshery/schemas/models/v1beta3/component"
)

func (r *Resolver) getMeshModelSummary(ctx context.Context, _ models.Provider, selector model.MeshModelSummarySelector) (*model.MeshModelSummary, error) {
	regManager, ok := ctx.Value(models.RegistryManagerKey).(*registry.RegistryManager)
	if !ok || regManager == nil {
		err := errors.New("unable to get registry manager from context")
		return nil, ErrGettingRegistryManager(err)
	}

	summary := &model.MeshModelSummary{}
	switch selector.Type {
	case "components":
		components, err := getMeshModelComponents(regManager)
		if err != nil {
			return nil, err
		}
		summary.Components = components
		summary.Relationships = []*model.MeshModelRelationship{}
	case "relationships":
		relationships, err := getMeshModelRelationships(regManager)
		if err != nil {
			return nil, err
		}
		summary.Relationships = relationships
		summary.Components = []*model.MeshModelComponent{}
	}
	return summary, nil
}

type MeshModelComponentResponse struct {
	Name     string   `json:"name"`
	Versions []string `json:"versions"`
}

type MeshModelRelationshipResponse struct {
	Name    string   `json:"name"`
	Subtype []string `json:"subType"`
}

func getMeshModelRelationships(regManager *registry.RegistryManager) ([]*model.MeshModelRelationship, error) {
	if regManager == nil {
		return nil, ErrGettingRegistryManager(errors.New("unable to get registry manager from context"))
	}
	res, _, _, err := regManager.GetEntities(&regv1alpha3.RelationshipFilter{})
	if err != nil {
		return nil, ErrGettingMeshModelSummary(err)
	}
	return summarizeRelationships(res), nil
}

func getMeshModelComponents(regManager *registry.RegistryManager) ([]*model.MeshModelComponent, error) {
	if regManager == nil {
		return nil, ErrGettingRegistryManager(errors.New("unable to get registry manager from context"))
	}
	res, _, _, err := regManager.GetEntities(&regv1beta1.ComponentFilter{})
	if err != nil {
		return nil, ErrGettingMeshModelSummary(err)
	}
	return summarizeComponents(res), nil
}

func summarizeRelationships(res []entity.Entity) []*model.MeshModelRelationship {
	counts := groupUniqueCounts(res, func(item entity.Entity) (string, string, bool) {
		def, ok := item.(*relationship.RelationshipDefinition)
		if !ok || def == nil {
			return "", "", false
		}
		return string(def.Kind), def.SubType, true
	})
	relationships := make([]*model.MeshModelRelationship, 0, len(counts))
	for name, count := range counts {
		relationships = append(relationships, &model.MeshModelRelationship{
			Name:  name,
			Count: count,
		})
	}
	return relationships
}

func summarizeComponents(res []entity.Entity) []*model.MeshModelComponent {
	counts := groupUniqueCounts(res, func(item entity.Entity) (string, string, bool) {
		def, ok := item.(*component.ComponentDefinition)
		if !ok {
			return "", "", false
		}
		return componentModelIdentity(def)
	})
	components := make([]*model.MeshModelComponent, 0, len(counts))
	for name, count := range counts {
		components = append(components, &model.MeshModelComponent{
			Name:  name,
			Count: count,
		})
	}
	return components
}

func componentModelIdentity(def *component.ComponentDefinition) (name, version string, ok bool) {
	if def == nil {
		return "", "", false
	}
	if def.Model != nil && def.Model.Name != "" {
		return def.Model.Name, firstNonEmpty(def.Model.Model.Version, def.Model.Version), true
	}
	if def.ModelReference.Name != "" {
		return def.ModelReference.Name, firstNonEmpty(def.ModelReference.Model.Version, def.ModelReference.Version), true
	}
	return "", "", false
}

func firstNonEmpty(primary, fallback string) string {
	if primary != "" {
		return primary
	}
	return fallback
}

// groupUniqueCounts groups entities by key and counts distinct extracted values per key.
func groupUniqueCounts(entities []entity.Entity, extract func(entity.Entity) (key, value string, ok bool)) map[string]int {
	grouped := make(map[string]map[string]struct{})
	for _, item := range entities {
		key, val, ok := extract(item)
		if !ok {
			continue
		}
		values, exists := grouped[key]
		if !exists {
			values = make(map[string]struct{})
			grouped[key] = values
		}
		values[val] = struct{}{}
	}
	counts := make(map[string]int, len(grouped))
	for key, values := range grouped {
		counts[key] = len(values)
	}
	return counts
}
