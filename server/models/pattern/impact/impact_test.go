package impact

import "testing"

func sampleDesign() Design {
	return Design{
		Components: []Component{
			{ID: "svc", Kind: "Service", Name: "frontend"},
			{ID: "dep", Kind: "Deployment", Name: "frontend"},
			{ID: "sa", Kind: "ServiceAccount", Name: "frontend"},
			{ID: "ing", Kind: "Ingress", Name: "frontend"},
			{ID: "isolated", Kind: "ConfigMap", Name: "standalone"},
		},
		Relationships: []Relationship{
			{ID: "r1", Kind: "edge", FromID: "ing", ToID: "svc"},
			{ID: "r2", Kind: "edge", FromID: "svc", ToID: "dep"},
			{ID: "r3", Kind: "edge", FromID: "dep", ToID: "sa"},
		},
	}
}

func TestComponentWithNoRelationships(t *testing.T) {
	res := AnalyzeComponentImpact(sampleDesign(), "isolated", ChangeModify)
	if len(res.AffectedComponents) != 0 {
		t.Fatalf("expected 0 affected components, got %d", len(res.AffectedComponents))
	}
	if len(res.Relationships) != 0 {
		t.Fatalf("expected 0 relationships, got %d", len(res.Relationships))
	}
}

func TestComponentWithOneRelationship(t *testing.T) {
	design := Design{
		Components: []Component{
			{ID: "a", Kind: "Service", Name: "a"},
			{ID: "b", Kind: "Deployment", Name: "b"},
		},
		Relationships: []Relationship{
			{ID: "r1", Kind: "edge", FromID: "a", ToID: "b"},
		},
	}
	res := AnalyzeComponentImpact(design, "a", ChangeModify)
	if len(res.AffectedComponents) != 1 || res.AffectedComponents[0].Component.ID != "b" {
		t.Fatalf("expected [b], got %+v", res.AffectedComponents)
	}
}

func TestComponentWithMultipleRelationshipsAndChain(t *testing.T) {
	res := AnalyzeComponentImpact(sampleDesign(), "svc", ChangeModify)
	if len(res.AffectedComponents) != 3 {
		t.Fatalf("expected 3 affected components in chain, got %d", len(res.AffectedComponents))
	}
	if len(res.Relationships) != 3 {
		t.Fatalf("expected 3 relationships, got %d", len(res.Relationships))
	}
}

func TestComponentRemoval(t *testing.T) {
	res := AnalyzeComponentImpact(sampleDesign(), "svc", ChangeRemove)
	if res.Change != ChangeRemove || len(res.AffectedComponents) == 0 {
		t.Fatalf("expected removal impact, got %+v", res)
	}
}

func TestRelationshipRemoval(t *testing.T) {
	res := AnalyzeRelationshipImpact(sampleDesign(), "r2", ChangeRemove)
	if len(res.AffectedComponents) != 2 {
		t.Fatalf("expected 2 endpoint components, got %d", len(res.AffectedComponents))
	}
	if len(res.Relationships) != 1 || res.Relationships[0].ID != "r2" {
		t.Fatalf("expected relationship r2, got %+v", res.Relationships)
	}
}
