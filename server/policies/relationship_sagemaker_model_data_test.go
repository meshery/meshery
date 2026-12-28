package policies

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSageMakerTrainingJobSetsModelDataURL checks that connecting a SageMaker
// TrainingJob to a Model writes the training output path to a field that the
// Model schema defines. The ACK schema spells it modelDataURL. Schema property
// names are case-sensitive, so a value written to modelDataUrl never reaches
// the model.
func TestSageMakerTrainingJobSetsModelDataURL(t *testing.T) {
	root := repoRoot(t)
	const file = "edge-binding-reference-baadf.json"
	const wantRead = "configuration.spec.outputDataConfig.s3OutputPath"
	const wantWritten = "configuration.spec.primaryContainer.modelDataURL"

	versionDirs, err := modelVersionDirs(root, "aws-sagemaker-controller")
	if err != nil {
		t.Fatal(err)
	}

	loader := newComponentSchemaLoader(root)
	covered := 0
	for _, modelDir := range versionDirs {
		path := filepath.Join(modelDir, "relationships", file)
		if _, err := os.Stat(path); os.IsNotExist(err) {
			continue
		}
		covered++
		version := filepath.Base(filepath.Dir(modelDir))

		definition, err := loadRelationshipDefinition(path)
		if err != nil {
			t.Fatal(err)
		}

		var read, written []string
		for _, item := range selectorItems(definition) {
			kind := selectorItemKind(item)
			for _, mutation := range mutationPaths(item) {
				segments, checkable := schemaCheckedSegments(mutation)
				if !checkable {
					t.Fatalf("%s: %s path %q is not a configuration field", version, kind, strings.Join(mutation, "."))
				}
				schema, ok, err := loader.schema(modelDir, kind)
				if err != nil {
					t.Fatal(err)
				}
				if !ok {
					t.Fatalf("%s: %s ships no component schema", version, kind)
				}
				if !resolveSchemaPath(schema, segments) {
					t.Errorf("%s: the %s schema does not define %q", version, kind, strings.Join(mutation, "."))
				}
			}
			for _, mutator := range mutatorPaths(item) {
				read = append(read, kind+" "+strings.Join(mutator, "."))
			}
			for _, mutated := range mutatedPaths(item) {
				written = append(written, kind+" "+strings.Join(mutated, "."))
			}
		}

		if got, want := strings.Join(read, ", "), "TrainingJob "+wantRead; got != want {
			t.Errorf("%s: reads %q, want %q", version, got, want)
		}
		if got, want := strings.Join(written, ", "), "Model "+wantWritten; got != want {
			t.Errorf("%s: writes %q, want %q", version, got, want)
		}
	}

	if covered == 0 {
		t.Fatalf("%s is absent from every aws-sagemaker-controller version directory", file)
	}
}
