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

// TestPrometheusServiceEdgesWriteWorkspaceRef checks that connecting a
// Prometheus Service component to a Workspace writes the Workspace's name into
// spec.workspaceRef, and leaves the Workspace's own name unchanged.
func TestPrometheusServiceEdgesWriteWorkspaceRef(t *testing.T) {
	const modelName = "aws-prometheusservice-controller"

	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatalf("create logger: %v", err)
	}

	tests := []struct{ file, fromKind string }{
		{"edge-binding-reference-pfrjo.json", "AlertManagerDefinition"},
		{"edge-binding-reference-dvvpv.json", "LoggingConfiguration"},
		{"edge-non-binding-reference-dpsas.json", "RuleGroupsNamespace"},
	}

	versionDirs, err := modelVersionDirs(repoRoot(t), modelName)
	if err != nil {
		t.Fatal(err)
	}
	if len(versionDirs) == 0 {
		t.Fatalf("%s ships no version directories", modelName)
	}

	for _, modelDir := range versionDirs {
		for _, test := range tests {
			version := filepath.Base(filepath.Dir(modelDir))
			t.Run(version+"/"+test.fromKind, func(t *testing.T) {
				rel, err := loadRelationshipDefinition(filepath.Join(modelDir, "relationships", test.file))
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
				from := newComponent("my-component", test.fromKind)
				to := newComponent("my-workspace", "Workspace")

				if rel.Selectors == nil || len(*rel.Selectors) == 0 || len((*rel.Selectors)[0].Allow.From) == 0 || len((*rel.Selectors)[0].Allow.To) == 0 {
					t.Fatalf("%s %s: relationship has no usable selector", version, test.file)
				}
				allow := (*rel.Selectors)[0].Allow
				allow.From[0].ID = &from.ID
				allow.To[0].ID = &to.ID
				approved := relationship.RelationshipDefinitionStatus(StatusApproved)
				rel.ID = uuid.Must(uuid.NewV4())
				rel.Status = &approved

				resp, err := NewGoEngine(log).EvaluateDesign(context.Background(), pattern.PatternFile{
					Components:    []*component.ComponentDefinition{from, to},
					Relationships: []*relationship.RelationshipDefinition{rel},
				}, nil)
				if err != nil {
					t.Fatalf("EvaluateDesign failed: %v", err)
				}

				gotFrom := componentByID(&resp.Design, from.ID)
				gotTo := componentByID(&resp.Design, to.ID)
				if gotFrom == nil || gotTo == nil {
					t.Fatal("a component is missing from the evaluated design")
				}
				path := []string{"spec", "workspaceRef", "from", "name"}
				if got := objectGetNested(gotFrom.Configuration, path, nil); got != "my-workspace" {
					t.Errorf("%s spec.workspaceRef.from.name = %v, want my-workspace", test.fromKind, got)
				}
				if gotTo.DisplayName != "my-workspace" {
					t.Errorf("Workspace displayName = %q, want it unchanged", gotTo.DisplayName)
				}
			})
		}
	}
}
