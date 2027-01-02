package policies

import (
	"context"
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
	const modelName = "aws-elasticache-controller"

	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatal(err)
	}

	versionDirs, err := modelVersionDirs(repoRoot(t), modelName)
	if err != nil {
		t.Fatal(err)
	}
	if len(versionDirs) == 0 {
		t.Fatalf("%s ships no version directories", modelName)
	}

	newComponent := func(name, kind string, cfg map[string]any) *component.ComponentDefinition {
		return &component.ComponentDefinition{
			ID:             uuid.Must(uuid.NewV4()),
			DisplayName:    name,
			Component:      component.Component{Kind: kind},
			ModelReference: modelv1beta1.ModelReference{Name: modelName},
			Configuration:  cfg,
		}
	}

	for _, modelDir := range versionDirs {
		version := filepath.Base(filepath.Dir(modelDir))
		t.Run(version, func(t *testing.T) {
			rel, err := loadRelationshipDefinition(filepath.Join(modelDir, "relationships", "edge-binding-network-ackcl.json"))
			if err != nil {
				t.Fatal(err)
			}

			userGroup := newComponent("my-user-group", "UserGroup", map[string]any{
				"spec": map[string]any{
					"userGroupID": "my-user-group-id",
				},
			})
			repGroup := newComponent("my-rep-group", "ReplicationGroup", map[string]any{})

			if rel.Selectors == nil || len(*rel.Selectors) == 0 || len((*rel.Selectors)[0].Allow.From) == 0 || len((*rel.Selectors)[0].Allow.To) == 0 {
				t.Fatal("relationship has no usable selector")
			}
			allow := (*rel.Selectors)[0].Allow
			fromKind, toKind := "", ""
			if allow.From[0].Kind != nil {
				fromKind = *allow.From[0].Kind
			}
			if allow.To[0].Kind != nil {
				toKind = *allow.To[0].Kind
			}
			if fromKind != "UserGroup" {
				t.Fatalf("allow.from[0].kind = %q, want UserGroup", fromKind)
			}
			if toKind != "ReplicationGroup" {
				t.Fatalf("allow.to[0].kind = %q, want ReplicationGroup", toKind)
			}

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
			if version == "v1.5.2" || version == "v1.6.0" {
				if got := objectGetNested(gotRepGroup.Configuration, []string{"spec", "userGroupIDs", "0"}, nil); got != "my-user-group-id" {
					t.Errorf("ReplicationGroup spec.userGroupIDs[0] = %v, want my-user-group-id", got)
				}
				if got := objectGetNested(gotRepGroup.Configuration, []string{"spec", "userGroupRefs"}, nil); got != nil {
					t.Errorf("ReplicationGroup spec.userGroupRefs = %v, want nil for %s", got, version)
				}
			} else {
				if got := objectGetNested(gotRepGroup.Configuration, []string{"spec", "userGroupRefs", "0", "from", "name"}, nil); got != "my-user-group" {
					t.Errorf("ReplicationGroup spec.userGroupRefs[0].from.name = %v, want my-user-group", got)
				}
				if got := objectGetNested(gotRepGroup.Configuration, []string{"spec", "userGroupIDs"}, nil); got != nil {
					t.Errorf("ReplicationGroup spec.userGroupIDs = %v, want nil for %s", got, version)
				}
			}
			if gotUserGroup.DisplayName != "my-user-group" {
				t.Errorf("UserGroup displayName = %q, want it unchanged", gotUserGroup.DisplayName)
			}
		})
	}
}
