package impact

import "fmt"

// ChangeType represents the kind of modification proposed for a Design element.
type ChangeType string

const (
	ChangeModify ChangeType = "modify"
	ChangeRemove ChangeType = "remove"
)

// Component represents a minimal Design component for impact analysis.
type Component struct {
	ID   string
	Kind string
	Name string
}

// Relationship represents a directed or associative link between components.
type Relationship struct {
	ID     string
	Kind   string
	FromID string
	ToID   string
}

// Design holds the components and relationships being analyzed.
type Design struct {
	Components    []Component
	Relationships []Relationship
}

// AffectedComponent describes a component impacted by a proposed change.
type AffectedComponent struct {
	Component Component
	Reason    string
	Depth     int
}

// ImpactResult is the structured output of pre-change impact analysis.
type ImpactResult struct {
	TargetID           string
	Change             ChangeType
	AffectedComponents []AffectedComponent
	Relationships      []Relationship
}

// AnalyzeComponentImpact computes the downstream and connected impact of modifying or removing a component.
func AnalyzeComponentImpact(design Design, targetID string, change ChangeType) ImpactResult {
	result := ImpactResult{
		TargetID: targetID,
		Change:   change,
	}

	compByID := make(map[string]Component, len(design.Components))
	for _, c := range design.Components {
		compByID[c.ID] = c
	}

	adj := make(map[string][]Relationship)
	for _, rel := range design.Relationships {
		adj[rel.FromID] = append(adj[rel.FromID], rel)
		if rel.ToID != rel.FromID {
			adj[rel.ToID] = append(adj[rel.ToID], rel)
		}
	}

	visited := map[string]bool{targetID: true}
	seenRel := map[string]bool{}
	type queueItem struct {
		id    string
		depth int
	}
	queue := []queueItem{{id: targetID, depth: 0}}

	for len(queue) > 0 {
		curr := queue[0]
		queue = queue[1:]

		for _, rel := range adj[curr.id] {
			var neighborID string
			if rel.FromID == curr.id {
				neighborID = rel.ToID
			} else if rel.ToID == curr.id {
				neighborID = rel.FromID
			} else {
				continue
			}

			if !seenRel[rel.ID] {
				seenRel[rel.ID] = true
				result.Relationships = append(result.Relationships, rel)
			}

			if !visited[neighborID] {
				visited[neighborID] = true
				if comp, ok := compByID[neighborID]; ok {
					result.AffectedComponents = append(result.AffectedComponents, AffectedComponent{
						Component: comp,
						Reason:    fmt.Sprintf("connected via %s (%s)", rel.Kind, rel.ID),
						Depth:     curr.depth + 1,
					})
					queue = append(queue, queueItem{id: neighborID, depth: curr.depth + 1})
				}
			}
		}
	}

	return result
}

// AnalyzeRelationshipImpact computes the impact of modifying or removing a relationship.
func AnalyzeRelationshipImpact(design Design, relationshipID string, change ChangeType) ImpactResult {
	result := ImpactResult{
		TargetID: relationshipID,
		Change:   change,
	}

	compByID := make(map[string]Component, len(design.Components))
	for _, c := range design.Components {
		compByID[c.ID] = c
	}

	for _, rel := range design.Relationships {
		if rel.ID != relationshipID {
			continue
		}
		result.Relationships = append(result.Relationships, rel)
		for _, id := range []string{rel.FromID, rel.ToID} {
			if comp, ok := compByID[id]; ok {
				result.AffectedComponents = append(result.AffectedComponents, AffectedComponent{
					Component: comp,
					Reason:    fmt.Sprintf("endpoint of %s (%s)", rel.Kind, rel.ID),
					Depth:     1,
				})
			}
		}
		break
	}

	return result
}
