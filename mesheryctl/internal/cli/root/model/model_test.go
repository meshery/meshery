package model

import (
	"flag"
	"testing"

	"github.com/meshery/schemas/models/core"
	"github.com/meshery/schemas/models/v1beta1/model"
)

var update = flag.Bool("update", false, "Update the model")

func TestGenerateModelDataToDisplay_NilResponse(t *testing.T) {
	rows, total := generateModelDataToDisplay(nil)
	if len(rows) != 0 || total != 0 {
		t.Fatalf("expected 0 rows and 0 total on nil response, got %d rows and %d total", len(rows), total)
	}
}

func TestGenerateModelDataToDisplayUsesModelVersion(t *testing.T) {
	displayName := "Kubernetes"
	definitionVersion := "v1.0.0"
	modelVersion := "v1.38.0-beta.0"
	var models []model.ModelDefinition
	models = append(models, model.ModelDefinition{
		DisplayName: displayName,
		Version:     core.SemverString(definitionVersion),
		Model:       model.Model{Version: core.SemverString(modelVersion)},
	})
	total := 1
	rows, count := generateModelDataToDisplay(&model.MeshModelModelsPage{
		Models:     &models,
		TotalCount: &total,
	})
	if len(rows) != 1 || count != 1 {
		t.Fatalf("expected one row and count 1, got %d rows and %d count", len(rows), count)
	}
	if rows[0][3] != modelVersion {
		t.Fatalf("expected model version %q in the version column, got %q", modelVersion, rows[0][3])
	}
	labels := formatLabel(models)
	if labels[0] != displayName+", version: "+modelVersion {
		t.Fatalf("expected label to use model version, got %q", labels[0])
	}
}
