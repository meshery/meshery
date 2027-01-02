package registry

import (
	"os"
	"path/filepath"
	"testing"
)

func writeJSON(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
}

func TestCompareModelDirsDetectsDrift(t *testing.T) {
	expected := t.TempDir()
	actual := t.TempDir()

	// same semantic JSON, different formatting
	writeJSON(t, filepath.Join(expected, "alpha", "v1.0.0", "model.json"), "{\n  \"name\": \"alpha\",\n  \"version\": \"1.0.0\"\n}\n")
	writeJSON(t, filepath.Join(actual, "alpha", "v1.0.0", "model.json"), "{\"version\":\"1.0.0\",\"name\":\"alpha\"}\n")

	// changed
	writeJSON(t, filepath.Join(expected, "alpha", "v1.0.0", "components", "comp.json"), `{"kind":"Comp","spec":{"a":1}}`)
	writeJSON(t, filepath.Join(actual, "alpha", "v1.0.0", "components", "comp.json"), `{"kind":"Comp","spec":{"a":2}}`)

	// missing in actual
	writeJSON(t, filepath.Join(expected, "alpha", "v1.0.0", "components", "missing.json"), `{"kind":"Missing"}`)

	// extra in actual for a model that exists in expected
	writeJSON(t, filepath.Join(actual, "alpha", "v1.0.0", "components", "extra.json"), `{"kind":"Extra"}`)

	res, err := compareModelDirs(expected, actual, "")
	if err != nil {
		t.Fatalf("compareModelDirs: %v", err)
	}

	if len(res.Changed) != 1 || res.Changed[0] != "alpha/v1.0.0/components/comp.json" {
		t.Fatalf("changed = %#v", res.Changed)
	}
	if len(res.Missing) != 1 || res.Missing[0] != "alpha/v1.0.0/components/missing.json" {
		t.Fatalf("missing = %#v", res.Missing)
	}
	if len(res.Extra) != 1 || res.Extra[0] != "alpha/v1.0.0/components/extra.json" {
		t.Fatalf("extra = %#v", res.Extra)
	}
}

func TestCompareModelDirsModelFilter(t *testing.T) {
	expected := t.TempDir()
	actual := t.TempDir()
	writeJSON(t, filepath.Join(expected, "alpha", "v1.0.0", "model.json"), `{"name":"alpha"}`)
	writeJSON(t, filepath.Join(actual, "alpha", "v1.0.0", "model.json"), `{"name":"alpha"}`)
	writeJSON(t, filepath.Join(expected, "beta", "v1.0.0", "model.json"), `{"name":"beta"}`)
	// beta missing in actual, but filter is alpha so no drift
	res, err := compareModelDirs(expected, actual, "alpha")
	if err != nil {
		t.Fatalf("compareModelDirs: %v", err)
	}
	if res.hasDrift() {
		t.Fatalf("expected no drift for alpha filter, got %+v", res)
	}
}
