package designcompat

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshkit/files"
	"github.com/meshery/meshkit/models/oci"
	design "github.com/meshery/schemas/models/v1beta3/design"
)

var legacyRegistrant = uuid.FromStringOrNil("44444444-4444-4444-4444-444444444444")

func requireRegistrantKept(t *testing.T, d design.PatternFile) {
	t.Helper()
	if len(d.Components) != 1 {
		t.Fatalf("components = %d, want 1", len(d.Components))
	}
	m := d.Components[0].Model
	if m.RegistrantId != legacyRegistrant || m.Registrant.ID != legacyRegistrant {
		t.Fatalf("registrant id = %v / %v, want %v", m.RegistrantId, m.Registrant.ID, legacyRegistrant)
	}
	if m.Registrant.Owner == nil {
		t.Fatal("registrant owner dropped")
	}
}

func TestNormalizeLegacyImport_PlainFileKeepsRegistrant(t *testing.T) {
	for _, ext := range []string{".json", ".yaml", ".yml"} {
		got := NormalizeLegacyImport(files.SanitizedFile{FileExt: ext, RawData: []byte(legacyDesign)})
		var d design.PatternFile
		if err := DecodeDesign(got.RawData, &d); err != nil {
			t.Fatalf("%s: decode: %v", ext, err)
		}
		requireRegistrantKept(t, d)
		if got.FileExt != ext {
			t.Fatalf("ext = %q, want %q", got.FileExt, ext)
		}
	}
}

func TestNormalizeLegacyImport_UnrelatedFileIsUntouched(t *testing.T) {
	in := files.SanitizedFile{FileExt: ".txt", RawData: []byte(legacyDesign)}
	if got := NormalizeLegacyImport(in); string(got.RawData) != legacyDesign || got.FileExt != ".txt" {
		t.Fatalf("unrelated file changed: %+v", got)
	}
}

func buildOCIArtifact(t *testing.T, designText string) []byte {
	t.Helper()
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "design.yml"), []byte(designText), 0o600); err != nil {
		t.Fatal(err)
	}
	img, err := oci.BuildImage(src)
	if err != nil {
		t.Fatalf("build image: %v", err)
	}
	tarPath := filepath.Join(t.TempDir(), "design.tar")
	if err := oci.SaveOCIArtifact(img, tarPath, "design"); err != nil {
		t.Fatalf("save artifact: %v", err)
	}
	b, err := os.ReadFile(tarPath)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestNormalizeLegacyImport_OCIArtifactKeepsRegistrant(t *testing.T) {
	artifact := buildOCIArtifact(t, legacyDesign)
	got := NormalizeLegacyImport(files.SanitizedFile{FileExt: ".tar", RawData: artifact})
	if got.FileExt != ".yml" {
		t.Fatalf("ext = %q, want .yml", got.FileExt)
	}
	var d design.PatternFile
	if err := DecodeDesign(got.RawData, &d); err != nil {
		t.Fatalf("decode: %v", err)
	}
	requireRegistrantKept(t, d)
}

func TestNormalizeLegacyImport_CleanOCIArtifactIsUntouched(t *testing.T) {
	artifact := buildOCIArtifact(t, "name: x\ncomponents: []\n")
	got := NormalizeLegacyImport(files.SanitizedFile{FileExt: ".tar", RawData: artifact})
	if got.FileExt != ".tar" || string(got.RawData) != string(artifact) {
		t.Fatal("clean artifact was rewritten")
	}
}

func TestGetPatternFormat_KeepsRegistrantOfAnOldDesign(t *testing.T) {
	d, err := GetPatternFormat(legacyDesign)
	if err != nil {
		t.Fatal(err)
	}
	requireRegistrantKept(t, *d)
}

func TestNormalizeLegacyDesignFields_NormalizesNamedKeysOnly(t *testing.T) {
	body := `{"name":"keep","designFile":` + legacyDesign + `,"other":` + legacyDesign + `}`
	out, err := NormalizeLegacyDesignFields([]byte(body), "designFile", "patternFile")
	if err != nil {
		t.Fatal(err)
	}
	var env struct {
		DesignFile design.PatternFile `json:"designFile"`
		Other      design.PatternFile `json:"other"`
		Name       string             `json:"name"`
	}
	if err := json.Unmarshal(out, &env); err != nil {
		t.Fatal(err)
	}
	requireRegistrantKept(t, env.DesignFile)
	if env.Other.Components[0].Model.RegistrantId == legacyRegistrant {
		t.Fatal("unnamed key was normalized")
	}
	if env.Name != "keep" {
		t.Fatalf("name = %q", env.Name)
	}
}
