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

// TestInstanceProfileEdgeWritesRoleRef checks that connecting an
// InstanceProfile to a Role writes the Role's name into spec.roleRef, and
// leaves the Role's own name unchanged.
func TestInstanceProfileEdgeWritesRoleRef(t *testing.T) {
	const modelName = "aws-iam-controller"

	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatalf("create logger: %v", err)
	}

	versionDirs, err := modelVersionDirs(repoRoot(t), modelName)
	if err != nil {
		t.Fatal(err)
	}
	if len(versionDirs) == 0 {
		t.Fatalf("%s ships no version directories", modelName)
	}

	for _, modelDir := range versionDirs {
		t.Run(filepath.Base(filepath.Dir(modelDir)), func(t *testing.T) {
			rel, err := loadRelationshipDefinition(filepath.Join(modelDir, "relationships", "edge-binding-reference-tvjwa.json"))
			if err != nil {
				t.Fatal(err)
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
			profile := newComponent("my-profile", "InstanceProfile")
			role := newComponent("my-role", "Role")

			if rel.Selectors == nil || len(*rel.Selectors) == 0 || len((*rel.Selectors)[0].Allow.From) == 0 || len((*rel.Selectors)[0].Allow.To) == 0 {
				t.Fatal("relationship has no usable selector")
			}
			allow := (*rel.Selectors)[0].Allow
			allow.From[0].ID = &profile.ID
			allow.To[0].ID = &role.ID
			approved := relationship.RelationshipDefinitionStatus(StatusApproved)
			rel.ID = uuid.Must(uuid.NewV4())
			rel.Status = &approved

			resp, err := NewGoEngine(log).EvaluateDesign(context.Background(), pattern.PatternFile{
				Components:    []*component.ComponentDefinition{profile, role},
				Relationships: []*relationship.RelationshipDefinition{rel},
			}, nil)
			if err != nil {
				t.Fatalf("EvaluateDesign failed: %v", err)
			}

			gotProfile := componentByID(&resp.Design, profile.ID)
			gotRole := componentByID(&resp.Design, role.ID)
			if gotProfile == nil || gotRole == nil {
				t.Fatal("a component is missing from the evaluated design")
			}
			path := []string{"spec", "roleRef", "from", "name"}
			if got := objectGetNested(gotProfile.Configuration, path, nil); got != "my-role" {
				t.Errorf("InstanceProfile spec.roleRef.from.name = %v, want my-role", got)
			}
			if gotRole.DisplayName != "my-role" {
				t.Errorf("Role displayName = %q, want it unchanged", gotRole.DisplayName)
			}
		})
	}
}
