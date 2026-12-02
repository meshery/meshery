package relationships

import (
	"flag"
	"path/filepath"
	"runtime"
	"testing"

	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/schemas/models/v1alpha3/relationship"
)

var update = flag.Bool("update", false, "update golden files")

func TestRelationship(t *testing.T) {
	mesheryctlflags.InitValidators(RelationshipCmd)

	// get current directory
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)

	// test scenarios for fetching data
	tests := []utils.MesheryListCommandTest{
		{
			Name:             "Display error without any flags or args",
			Args:             []string{},
			URL:              "",
			Fixture:          "list.relationship.api.empty.response.golden",
			ExpectedResponse: "relationship.no.args.no.flag.output.golden",
			ExpectError:      true,
			IsOutputGolden:   true,
		},
		{
			Name:             "Display error given invalid command",
			Args:             []string{"invalidCommand"},
			URL:              "",
			Fixture:          "list.relationship.api.empty.response.golden",
			ExpectedResponse: "relationship.invalid.command.output.golden",
			ExpectError:      true,
			IsOutputGolden:   true,
		},
		{
			Name:             "Display count of registered relationships empty",
			Args:             []string{"--count"},
			URL:              "/api/registry/relationships",
			Fixture:          "list.relationship.api.empty.response.golden",
			ExpectedResponse: "list.count.relationship.empty.output.golden",
			ExpectError:      false,
			IsOutputGolden:   true,
		},
		{
			Name:             "Display count of registered relationships",
			Args:             []string{"--count"},
			URL:              "/api/registry/relationships",
			Fixture:          "list.relationship.api.response.golden",
			ExpectedResponse: "list.count.relationship.output.golden",
			ExpectError:      false,
			IsOutputGolden:   true,
		},
	}

	utils.InvokeMesheryctlTestListCommand(t, update, RelationshipCmd, tests, currDir, "relationship")
}

func TestGenerateRelationshipDataToDisplayNil(t *testing.T) {
	rows, total := generateRelationshipDataToDisplay(nil)
	if rows != nil {
		t.Errorf("expected nil rows, got %v", rows)
	}
	if total != 0 {
		t.Errorf("expected total 0, got %d", total)
	}
}

func TestGenerateRelationshipDataToDisplayNonNil(t *testing.T) {
	rows, total := generateRelationshipDataToDisplay(&MeshmodelRelationshipsAPIResponse{
		Count: 4,
		Relationships: []relationship.RelationshipDefinition{
			{
				Kind:             "edge",
				Version:          "v1.0.0",
				SubType:          "mount",
				RelationshipType: "parent",
			},
		},
	})
	if len(rows) != 1 {
		t.Fatalf("expected 1 row, got %d", len(rows))
	}
	if rows[0][0] != "00000000-0000-0000-0000-000000000000" ||
		rows[0][1] != "edge" ||
		rows[0][2] != "v1.0.0" ||
		rows[0][3] != "N/A" ||
		rows[0][4] != "mount" ||
		rows[0][5] != "parent" {
		t.Errorf("unexpected row values: %v", rows[0])
	}
	if total != 4 {
		t.Errorf("expected total 4, got %d", total)
	}
}
