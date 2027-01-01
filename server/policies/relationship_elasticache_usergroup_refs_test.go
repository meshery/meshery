package policies

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/schemas/models/v1beta1/component"
	modelv1beta1 "github.com/meshery/schemas/models/v1beta1/model"
	"github.com/meshery/schemas/models/v1beta1/pattern"
	"github.com/meshery/schemas/models/v1beta2/relationship"
)

func TestElastiCacheUserGroupEdgeWritesUserGroupRef(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}

	const modelName = "aws-elasticache-controller"
	root := repoRoot(t)
	patternGlob := filepath.Join(root, "models", modelName, "*", "v1.0.0", "relationships", "edge-binding-network-ackcl.json")
	files, err := filepath.Glob(patternGlob)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatalf("no relationship files matched %s", patternGlob)
	}

	newComponent := func(name, kind string) *component.ComponentDefinition {
		return &component.ComponentDefinition{
			ID:             uuid.Must(uuid.NewV4()),
			DisplayName:    name,
			Component:      component.Component{Kind: kind},
			ModelReference: modelv1beta1.ModelReference{Name: modelName},
			Configuration:  map[string]any{},
		}
	}

	for _, f := range files {
		relPath, _ := filepath.Rel(root, f)
		t.Run(relPath, func(t *testing.T) {
			raw, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			rel := &relationship.RelationshipDefinition{}
			if err := json.Unmarshal(raw, rel); err != nil {
				t.Fatalf("unmarshal %s: %v", f, err)
			}

			userGroup := newComponent("my-user-group", "UserGroup")
			repGroup := newComponent("my-rep-group", "ReplicationGroup")

			if rel.Selectors == nil || len(*rel.Selectors) == 0 || len((*rel.Selectors)[0].Allow.From) == 0 || len((*rel.Selectors)[0].Allow.To) == 0 {
				t.Fatal("relationship has no usable selector")
			}
			allow := (*rel.Selectors)[0].Allow
			allow.From[0].ID = &userGroup.ID
			allow.To[0].ID = &repGroup.ID
			approved := relationship.RelationshipDefinitionStatus(StatusApproved)
			rel.ID = uuid.Must(uuid.NewV4())
			rel.Status = &approved

			resp, err := NewGoEngine(log).EvaluateDesign(context.Background(), pattern.PatternFile{
				Components:    []*component.ComponentDefinition{userGroup, repGroup},
				Relationships: []*relationship.RelationshipDefinition{rel},
			}, nil)
			if err != nil {
				t.Fatalf("EvaluateDesign failed: %v", err)
			}

			gotUserGroup := componentByID(&resp.Design, userGroup.ID)
			gotRepGroup := componentByID(&resp.Design, repGroup.ID)
			if gotUserGroup == nil || gotRepGroup == nil {
				t.Fatal("a component is missing from the evaluated design")
			}
			path := []string{"spec", "userGroupRefs", "0", "from", "name"}
			if got := objectGetNested(gotRepGroup.Configuration, path, nil); got != "my-user-group" {
				t.Errorf("ReplicationGroup spec.userGroupRefs[0].from.name = %v, want my-user-group", got)
			}
			if gotUserGroup.DisplayName != "my-user-group" {
				t.Errorf("UserGroup displayName = %q, want it unchanged", gotUserGroup.DisplayName)
			}
		})
	}
}
