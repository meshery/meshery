package resolver

import (
	"context"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/internal/graphql/model"
	"github.com/meshery/meshery/server/models"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/models/meshmodel/entity"
	registry "github.com/meshery/meshkit/models/meshmodel/registry"
	"github.com/meshery/schemas/models/v1alpha3/relationship"
	"github.com/meshery/schemas/models/v1beta1/category"
	modelv1beta1 "github.com/meshery/schemas/models/v1beta1/model"
	modelv1beta2 "github.com/meshery/schemas/models/v1beta2/model"
	"github.com/meshery/schemas/models/v1beta3/component"
	connectionv1beta3 "github.com/meshery/schemas/models/v1beta3/connection"
)

func TestGetMeshModelSummary_ErrorsAndNilGuards(t *testing.T) {
	r := &Resolver{}
	prov := &stubTestProvider{}

	t.Run("missing registry manager in context returns ErrGettingRegistryManager", func(t *testing.T) {
		res, err := r.getMeshModelSummary(context.Background(), prov, model.MeshModelSummarySelector{Type: "components"})
		if err == nil || res != nil {
			t.Fatalf("expected error and nil result, got res=%v, err=%v", res, err)
		}
		if code := meshkiterrors.GetCode(err); code != ErrGettingRegistryManagerCode {
			t.Fatalf("expected code %s, got %s", ErrGettingRegistryManagerCode, code)
		}
	})

	t.Run("typed nil registry manager in context returns ErrGettingRegistryManager without panicking", func(t *testing.T) {
		var nilRM *registry.RegistryManager
		ctx := context.WithValue(context.Background(), models.RegistryManagerKey, nilRM)
		res, err := r.getMeshModelSummary(ctx, prov, model.MeshModelSummarySelector{Type: "components"})
		if err == nil || res != nil {
			t.Fatalf("expected error and nil result, got res=%v, err=%v", res, err)
		}
		if code := meshkiterrors.GetCode(err); code != ErrGettingRegistryManagerCode {
			t.Fatalf("expected code %s, got %s", ErrGettingRegistryManagerCode, code)
		}
	})

	t.Run("direct helpers guard nil registry manager", func(t *testing.T) {
		if comps, err := getMeshModelComponents(nil); err == nil || comps != nil || meshkiterrors.GetCode(err) != ErrGettingRegistryManagerCode {
			t.Fatalf("expected ErrGettingRegistryManager for getMeshModelComponents(nil), got comps=%v, err=%v", comps, err)
		}
		if rels, err := getMeshModelRelationships(nil); err == nil || rels != nil || meshkiterrors.GetCode(err) != ErrGettingRegistryManagerCode {
			t.Fatalf("expected ErrGettingRegistryManager for getMeshModelRelationships(nil), got rels=%v, err=%v", rels, err)
		}
	})

	for _, summaryType := range []string{"components", "relationships"} {
		t.Run("propagates registry query errors for "+summaryType, func(t *testing.T) {
			dbHandler := setupResolverTestDB(t)
			rm, err := registry.NewRegistryManager(dbHandler)
			if err != nil {
				t.Fatalf("NewRegistryManager failed: %v", err)
			}
			sqlDB, err := dbHandler.DB.DB()
			if err != nil {
				t.Fatalf("getting sql.DB failed: %v", err)
			}
			if err := sqlDB.Close(); err != nil {
				t.Fatalf("closing sql.DB failed: %v", err)
			}

			ctx := context.WithValue(context.Background(), models.RegistryManagerKey, rm)
			res, err := r.getMeshModelSummary(ctx, prov, model.MeshModelSummarySelector{Type: summaryType})
			if err == nil || res != nil {
				t.Fatalf("expected ErrGettingMeshModelSummary for %s when DB is closed, got res=%+v, err=%v", summaryType, res, err)
			}
			if code := meshkiterrors.GetCode(err); code != ErrGettingMeshModelSummaryCode {
				t.Fatalf("expected code %s, got %s", ErrGettingMeshModelSummaryCode, code)
			}
		})

		t.Run("returns empty slice without error on empty registry for "+summaryType, func(t *testing.T) {
			dbHandler := setupResolverTestDB(t)
			rm, err := registry.NewRegistryManager(dbHandler)
			if err != nil {
				t.Fatalf("NewRegistryManager failed: %v", err)
			}

			ctx := context.WithValue(context.Background(), models.RegistryManagerKey, rm)
			res, err := r.getMeshModelSummary(ctx, prov, model.MeshModelSummarySelector{Type: summaryType})
			if err != nil {
				t.Fatalf("expected nil error on empty registry, got %v", err)
			}
			if res == nil {
				t.Fatalf("expected non-nil summary")
			}
			if len(res.Components) != 0 || len(res.Relationships) != 0 {
				t.Fatalf("expected empty summary slices, got %+v", res)
			}
		})
	}
}

func TestSummarizeEntities_DefensiveGuardsAndAggregation(t *testing.T) {
	t.Run("summarizeComponents handles nil, wrong type, nil Model, and ModelReference fallback", func(t *testing.T) {
		var typedNilComp *component.ComponentDefinition
		entities := []entity.Entity{
			nil,
			typedNilComp,
			&relationship.RelationshipDefinition{Kind: "edge", SubType: "mount"},
			&component.ComponentDefinition{Model: nil},
			&component.ComponentDefinition{
				Model: nil,
				ModelReference: modelv1beta1.ModelReference{
					Name:    "istio",
					Version: "1.20.0",
				},
			},
			&component.ComponentDefinition{
				Model: nil,
				ModelReference: modelv1beta1.ModelReference{
					Name:    "istio",
					Version: "1.20.0",
				},
			},
			&component.ComponentDefinition{
				Model: nil,
				ModelReference: modelv1beta1.ModelReference{
					Name:    "istio",
					Version: "1.21.0",
				},
			},
			&component.ComponentDefinition{
				Model: nil,
				ModelReference: modelv1beta1.ModelReference{
					Name:    "linkerd",
					Version: "v1.0.0",
					Model:   modelv1beta1.Model{Version: "2.14.0"},
				},
			},
			&component.ComponentDefinition{
				Model: nil,
				ModelReference: modelv1beta1.ModelReference{
					Name:    "linkerd",
					Version: "v1.0.0",
					Model:   modelv1beta1.Model{Version: "2.14.0"},
				},
			},
			&component.ComponentDefinition{
				Model: nil,
				ModelReference: modelv1beta1.ModelReference{
					Name:    "linkerd",
					Version: "v1.0.0",
					Model:   modelv1beta1.Model{Version: "2.15.0"},
				},
			},
			&component.ComponentDefinition{
				Model: &modelv1beta2.ModelDefinition{
					Name:    "kubernetes",
					Version: "v1.29.0",
				},
			},
			&component.ComponentDefinition{
				Model: &modelv1beta2.ModelDefinition{
					Name:    "kubernetes",
					Version: "v1.29.0",
				},
			},
			&component.ComponentDefinition{
				Model: &modelv1beta2.ModelDefinition{
					Name:    "kubernetes",
					Version: "v1.30.0",
				},
			},
			&component.ComponentDefinition{
				Model: &modelv1beta2.ModelDefinition{
					Name:    "cilium",
					Version: "v1.0.0",
					Model:   modelv1beta2.Model{Version: "1.14.0"},
				},
			},
			&component.ComponentDefinition{
				Model: &modelv1beta2.ModelDefinition{
					Name:    "cilium",
					Version: "v1.0.0",
					Model:   modelv1beta2.Model{Version: "1.14.0"},
				},
			},
			&component.ComponentDefinition{
				Model: &modelv1beta2.ModelDefinition{
					Name:    "cilium",
					Version: "v1.0.0",
					Model:   modelv1beta2.Model{Version: "1.15.0"},
				},
			},
		}

		got := summarizeComponents(entities)
		counts := make(map[string]int, len(got))
		for _, item := range got {
			counts[item.Name] = item.Count
		}

		if len(counts) != 4 {
			t.Fatalf("expected 4 models, got %v", counts)
		}
		if counts["kubernetes"] != 2 {
			t.Fatalf("expected kubernetes version count 2, got %d", counts["kubernetes"])
		}
		if counts["cilium"] != 2 {
			t.Fatalf("expected cilium fallback version count 2, got %d", counts["cilium"])
		}
		if counts["istio"] != 2 {
			t.Fatalf("expected istio ModelReference version count 2, got %d", counts["istio"])
		}
		if counts["linkerd"] != 2 {
			t.Fatalf("expected linkerd ModelReference.Model.Version fallback count 2, got %d", counts["linkerd"])
		}
	})

	t.Run("summarizeRelationships handles nil, wrong type, and deduplicates subtypes", func(t *testing.T) {
		var typedNilRel *relationship.RelationshipDefinition
		entities := []entity.Entity{
			nil,
			typedNilRel,
			&component.ComponentDefinition{Model: &modelv1beta2.ModelDefinition{Name: "kubernetes"}},
			&relationship.RelationshipDefinition{Kind: "edge", SubType: "mount"},
			&relationship.RelationshipDefinition{Kind: "edge", SubType: "mount"},
			&relationship.RelationshipDefinition{Kind: "edge", SubType: "network"},
			&relationship.RelationshipDefinition{Kind: "hierarchical", SubType: "parent"},
		}

		got := summarizeRelationships(entities)
		counts := make(map[string]int, len(got))
		for _, item := range got {
			counts[item.Name] = item.Count
		}

		if len(counts) != 2 {
			t.Fatalf("expected 2 relationship kinds, got %v", counts)
		}
		if counts["edge"] != 2 {
			t.Fatalf("expected edge subtype count 2, got %d", counts["edge"])
		}
		if counts["hierarchical"] != 1 {
			t.Fatalf("expected hierarchical subtype count 1, got %d", counts["hierarchical"])
		}
	})
}

func TestGetMeshModelSummary_ValidEntities(t *testing.T) {
	dbHandler := setupResolverTestDB(t)
	rm, err := registry.NewRegistryManager(dbHandler)
	if err != nil {
		t.Fatalf("NewRegistryManager failed: %v", err)
	}

	host := connectionv1beta3.Connection{
		Kind: "meshery",
		Name: "meshery",
	}

	compStatus := component.ComponentDefinitionStatus("enabled")
	relStatus := relationship.RelationshipDefinitionStatus("enabled")

	mV130 := &modelv1beta2.ModelDefinition{
		ID:            uuid.Must(uuid.NewV4()),
		SchemaVersion: "models.meshery.io/v1beta1",
		Version:       "v1.0.0",
		Name:          "kubernetes",
		DisplayName:   "Kubernetes",
		Status:        modelv1beta2.Enabled,
		Model: modelv1beta2.Model{
			Version: "v1.30.0",
		},
		Category: category.CategoryDefinition{
			Name: "Orchestration & Management",
		},
	}

	mV131 := &modelv1beta2.ModelDefinition{
		ID:            uuid.Must(uuid.NewV4()),
		SchemaVersion: "models.meshery.io/v1beta1",
		Version:       "v1.0.0",
		Name:          "kubernetes",
		DisplayName:   "Kubernetes",
		Status:        modelv1beta2.Enabled,
		Model: modelv1beta2.Model{
			Version: "v1.31.0",
		},
		Category: category.CategoryDefinition{
			Name: "Orchestration & Management",
		},
	}

	compV130Pod := &component.ComponentDefinition{
		ID:            uuid.Must(uuid.NewV4()),
		SchemaVersion: "components.meshery.io/v1beta1",
		Version:       "v1.0.0",
		DisplayName:   "Pod",
		Status:        &compStatus,
		Component: component.Component{
			Kind:    "Pod",
			Version: "v1",
			Schema:  `{"type":"object"}`,
		},
		Model: mV130,
	}

	compV130Svc := &component.ComponentDefinition{
		ID:            uuid.Must(uuid.NewV4()),
		SchemaVersion: "components.meshery.io/v1beta1",
		Version:       "v1.0.0",
		DisplayName:   "Service",
		Status:        &compStatus,
		Component: component.Component{
			Kind:    "Service",
			Version: "v1",
			Schema:  `{"type":"object"}`,
		},
		Model: mV130,
	}

	compV131Pod := &component.ComponentDefinition{
		ID:            uuid.Must(uuid.NewV4()),
		SchemaVersion: "components.meshery.io/v1beta1",
		Version:       "v1.0.0",
		DisplayName:   "Pod",
		Status:        &compStatus,
		Component: component.Component{
			Kind:    "Pod",
			Version: "v1",
			Schema:  `{"type":"object"}`,
		},
		Model: mV131,
	}

	rel := &relationship.RelationshipDefinition{
		ID:               uuid.Must(uuid.NewV4()),
		SchemaVersion:    "relationships.meshery.io/v1alpha3",
		Version:          "v1.0.0",
		Kind:             "edge",
		RelationshipType: "non-binding",
		SubType:          "mount",
		Status:           &relStatus,
		Model: modelv1beta1.ModelReference{
			Name:  mV130.Name,
			Model: modelv1beta1.Model{Version: mV130.Model.Version},
		},
	}

	for _, comp := range []*component.ComponentDefinition{compV130Pod, compV130Svc, compV131Pod} {
		if _, _, err := rm.RegisterEntity(host, comp); err != nil {
			t.Fatalf("RegisterEntity(component %s) failed: %v", comp.DisplayName, err)
		}
	}
	rel.ModelId = compV130Pod.ModelID
	if _, _, err := rm.RegisterEntity(host, rel); err != nil {
		t.Fatalf("RegisterEntity(relationship) failed: %v", err)
	}

	r := &Resolver{}
	prov := &stubTestProvider{}
	ctx := context.WithValue(context.Background(), models.RegistryManagerKey, rm)

	compSummary, err := r.getMeshModelSummary(ctx, prov, model.MeshModelSummarySelector{Type: "components"})
	if err != nil {
		t.Fatalf("getMeshModelSummary(components) failed: %v", err)
	}
	if len(compSummary.Components) != 1 || compSummary.Components[0].Name != "kubernetes" || compSummary.Components[0].Count != 2 {
		t.Fatalf("unexpected component summary: %+v", compSummary.Components)
	}

	relSummary, err := r.getMeshModelSummary(ctx, prov, model.MeshModelSummarySelector{Type: "relationships"})
	if err != nil {
		t.Fatalf("getMeshModelSummary(relationships) failed: %v", err)
	}
	if len(relSummary.Relationships) != 1 || relSummary.Relationships[0].Name != "edge" || relSummary.Relationships[0].Count != 1 {
		t.Fatalf("unexpected relationship summary: %+v", relSummary.Relationships)
	}
}
