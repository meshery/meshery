package policies

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/schemas/models/v1beta1/component"
	modelv1beta1 "github.com/meshery/schemas/models/v1beta1/model"
	"github.com/meshery/schemas/models/v1beta2/relationship"
)

// Connecting a HealthCheck to a RecordSet must copy the HealthCheck's name into
// the RecordSet's spec.healthCheckRef.from.name, in every shipped version of the
// aws-route53-controller model.
func TestRoute53HealthCheckNameReachesRecordSet(t *testing.T) {
	versionDirs, err := modelVersionDirs(repoRoot(t), "aws-route53-controller")
	if err != nil {
		t.Fatal(err)
	}
	if len(versionDirs) == 0 {
		t.Fatal("aws-route53-controller ships no version directories")
	}

	recordSetID := uuid.Must(uuid.FromString("00000000-0000-0000-0000-0000000000b1"))
	healthCheckID := uuid.Must(uuid.FromString("00000000-0000-0000-0000-0000000000b2"))
	model := modelv1beta1.ModelReference{Name: "aws-route53-controller"}

	for _, modelDir := range versionDirs {
		version := filepath.Base(filepath.Dir(modelDir))
		t.Run(version, func(t *testing.T) {
			definition, err := loadRelationshipDefinition(
				filepath.Join(modelDir, "relationships", "edge-binding-reference-tlsup.json"))
			if err != nil {
				t.Fatal(err)
			}

			// Bind the shipped selector to the two components, as drawing the
			// edge between them does.
			selector := &(*definition.Selectors)[0]
			selector.Allow.From[0].ID = &recordSetID
			selector.Allow.To[0].ID = &healthCheckID
			definition.ID = uuid.Must(uuid.FromString("00000000-0000-0000-0000-0000000000b3"))
			status := relationship.RelationshipDefinitionStatus(StatusApproved)
			definition.Status = &status

			recordSet := &component.ComponentDefinition{
				Component:      component.Component{Kind: "RecordSet"},
				ModelReference: model,
				DisplayName:    "record-set",
				Configuration:  map[string]interface{}{},
			}
			recordSet.ID = recordSetID

			healthCheck := &component.ComponentDefinition{
				Component:      component.Component{Kind: "HealthCheck"},
				ModelReference: model,
				DisplayName:    "api-health-check",
				Configuration:  map[string]interface{}{},
			}
			healthCheck.ID = healthCheckID

			design := makePatternFile(
				[]*component.ComponentDefinition{recordSet, healthCheck},
				[]*relationship.RelationshipDefinition{definition},
			)

			log, err := logger.New("route53", logger.Options{Format: logger.SyslogLogFormat})
			if err != nil {
				t.Fatal(err)
			}
			result, err := NewGoEngine(log).EvaluateDesign(context.Background(), *design, nil)
			if err != nil {
				t.Fatalf("evaluation failed: %v", err)
			}

			got := objectGetNested(
				componentByID(&result.Design, recordSetID).Configuration,
				[]string{"spec", "healthCheckRef", "from", "name"}, nil)
			if got != "api-health-check" {
				t.Errorf("RecordSet spec.healthCheckRef.from.name = %#v, want %q", got, "api-health-check")
			}
			if name := componentByID(&result.Design, healthCheckID).DisplayName; name != "api-health-check" {
				t.Errorf("HealthCheck displayName was changed to %q", name)
			}
		})
	}
}
