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

// TestMemoryDBNetworkEdgesWriteResourceRefs pins meshery/meshery#27341: drawing
// an edge from a MemoryDB SubnetGroup or Cluster to an EC2 Subnet or
// SecurityGroup must write the EC2 component's name into the MemoryDB
// component's `*Refs` list, and must leave the EC2 component's name unchanged.
func TestMemoryDBNetworkEdgesWriteResourceRefs(t *testing.T) {
	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatalf("create logger: %v", err)
	}

	tests := []struct {
		file, fromKind, toKind, refsField string
	}{
		{"edge-binding-network-ukvva.json", "SubnetGroup", "Subnet", "subnetRefs"},
		{"edge-binding-firewall-vrfxq.json", "Cluster", "SecurityGroup", "securityGroupRefs"},
		{"edge-binding-network-xocfs.json", "Cluster", "SecurityGroup", "securityGroupRefs"},
	}

	versionDirs, err := modelVersionDirs(repoRoot(t), "aws-memorydb-controller")
	if err != nil {
		t.Fatal(err)
	}
	if len(versionDirs) == 0 {
		t.Fatal("aws-memorydb-controller ships no version directories")
	}

	for _, modelDir := range versionDirs {
		for _, test := range tests {
			version := filepath.Base(filepath.Dir(modelDir))
			t.Run(version+"/"+test.file, func(t *testing.T) {
				rel, err := loadRelationshipDefinition(filepath.Join(modelDir, "relationships", test.file))
				if err != nil {
					t.Fatal(err)
				}

				newComponent := func(name, kind, modelName string) *component.ComponentDefinition {
					return &component.ComponentDefinition{
						ID:             uuid.Must(uuid.NewV4()),
						DisplayName:    name,
						Component:      component.Component{Kind: kind},
						ModelReference: modelv1beta1.ModelReference{Name: modelName},
						Configuration:  map[string]any{},
					}
				}
				from := newComponent("memorydb-resource", test.fromKind, "aws-memorydb-controller")
				to := newComponent("ec2-resource", test.toKind, "aws-ec2-controller")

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
				path := []string{"spec", test.refsField, "0", "from", "name"}
				if got := objectGetNested(gotFrom.Configuration, path, nil); got != "ec2-resource" {
					t.Errorf("%s %v = %v, want %q (configuration: %v)", test.fromKind, path, got, "ec2-resource", gotFrom.Configuration)
				}
				if gotTo.DisplayName != "ec2-resource" {
					t.Errorf("%s displayName = %q, want it unchanged", test.toKind, gotTo.DisplayName)
				}
			})
		}
	}
}
