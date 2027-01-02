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

// TestEMRJobRunEdgeWritesExecutionRoleRef checks that connecting a JobRun to a
// Role writes the Role's name into spec.executionRoleRef, and leaves the Role
// unchanged.
func TestEMRJobRunEdgeWritesExecutionRoleRef(t *testing.T) {
	const modelName = "aws-emrcontainers-controller"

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

	refPath := []string{"spec", "executionRoleRef", "from", "name"}
	loader := newComponentSchemaLoader(repoRoot(t))
	tested := 0
	for _, modelDir := range versionDirs {
		version := filepath.Base(filepath.Dir(modelDir))
		schema, ok, err := loader.schema(modelDir, "JobRun")
		if err != nil || !ok {
			t.Fatalf("%s: load JobRun schema: ok=%v err=%v", version, ok, err)
		}
		if !resolveSchemaPath(schema, refPath) {
			// Only v1.4.1 predates executionRoleRef, so it has no field to write.
			if version != "v1.4.1" {
				t.Errorf("%s: JobRun schema has no spec.executionRoleRef.from.name", version)
			}
			continue
		}
		tested++

		t.Run(version, func(t *testing.T) {
			rel, err := loadRelationshipDefinition(filepath.Join(modelDir, "relationships", "edge-binding-permission-goreh.json"))
			if err != nil {
				t.Fatal(err)
			}

			newComponent := func(name, kind, model string) *component.ComponentDefinition {
				return &component.ComponentDefinition{
					ID:             uuid.Must(uuid.NewV4()),
					DisplayName:    name,
					Component:      component.Component{Kind: kind},
					ModelReference: modelv1beta1.ModelReference{Name: model},
					Configuration:  map[string]any{},
				}
			}
			jobRun := newComponent("my-job", "JobRun", modelName)
			role := newComponent("my-role", "Role", "aws-iam-controller")

			if rel.Selectors == nil || len(*rel.Selectors) == 0 || len((*rel.Selectors)[0].Allow.From) == 0 || len((*rel.Selectors)[0].Allow.To) == 0 {
				t.Fatal("relationship has no usable selector")
			}
			allow := (*rel.Selectors)[0].Allow
			allow.From[0].ID = &jobRun.ID
			allow.To[0].ID = &role.ID
			approved := relationship.RelationshipDefinitionStatus(StatusApproved)
			rel.ID = uuid.Must(uuid.NewV4())
			rel.Status = &approved

			resp, err := NewGoEngine(log).EvaluateDesign(context.Background(), pattern.PatternFile{
				Components:    []*component.ComponentDefinition{jobRun, role},
				Relationships: []*relationship.RelationshipDefinition{rel},
			}, nil)
			if err != nil {
				t.Fatalf("EvaluateDesign failed: %v", err)
			}

			gotJobRun := componentByID(&resp.Design, jobRun.ID)
			gotRole := componentByID(&resp.Design, role.ID)
			if gotJobRun == nil || gotRole == nil {
				t.Fatal("a component is missing from the evaluated design")
			}
			if got := objectGetNested(gotJobRun.Configuration, refPath, nil); got != "my-role" {
				t.Errorf("JobRun spec.executionRoleRef.from.name = %v, want my-role", got)
			}
			// The controller rejects a JobRun that has both.
			if got := objectGetNested(gotJobRun.Configuration, []string{"spec", "executionRoleARN"}, nil); got != nil {
				t.Errorf("JobRun spec.executionRoleARN = %v, want it unset", got)
			}
			if gotRole.DisplayName != "my-role" || len(gotRole.Configuration) != 0 {
				t.Errorf("Role changed: displayName = %q, configuration = %v", gotRole.DisplayName, gotRole.Configuration)
			}

			// A Role deploys under its display name, so the reference must follow a rename.
			gotRole.DisplayName = "renamed-role"
			resp, err = NewGoEngine(log).EvaluateDesign(context.Background(), resp.Design, nil)
			if err != nil {
				t.Fatalf("EvaluateDesign after the rename failed: %v", err)
			}
			if gotJobRun = componentByID(&resp.Design, jobRun.ID); gotJobRun == nil {
				t.Fatal("the JobRun is missing from the design evaluated after the rename")
			}
			if got := objectGetNested(gotJobRun.Configuration, refPath, nil); got != "renamed-role" {
				t.Errorf("after the rename, JobRun spec.executionRoleRef.from.name = %v, want renamed-role", got)
			}
		})
	}
	if tested == 0 {
		t.Fatal("no version of the model defines executionRoleRef")
	}
}
