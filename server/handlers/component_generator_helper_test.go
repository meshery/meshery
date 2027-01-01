package handlers

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/meshery/meshery/server/models"
	meshkiterrors "github.com/meshery/meshkit/errors"
	meshkitFileUtils "github.com/meshery/meshkit/files"
	"github.com/meshery/meshkit/models/meshmodel/entity"
)

func TestAddSuccessfulComponentEntryAPIVersion(t *testing.T) {
	var response models.RegistryAPIResponse
	addSuccessfulEntry([]byte(`{
		"displayName": "Infisical Secret",
		"model": {"name": "infisical-operator", "version": "v1.0.0"},
		"component": {"kind": "InfisicalSecret", "version": "secrets.infisical.com/v1alpha1"}
	}`), entity.ComponentDefinition, &response)
	addSuccessfulEntry([]byte(`{
		"displayName": "Legacy Secret",
		"model": {"name": "infisical-operator", "version": "v1.0.0"},
		"component": {"kind": "LegacySecret"}
	}`), entity.ComponentDefinition, &response)

	rows := response.EntityTypeSummary.SuccessfulComponents
	if len(rows) != 2 {
		t.Fatalf("successful components = %v, want two rows", rows)
	}
	if got := rows[0]["apiVersion"]; got != "secrets.infisical.com/v1alpha1" {
		t.Errorf("apiVersion = %v, want the resource API version", got)
	}
	if got := rows[0]["Version"]; got != "v1.0.0" {
		t.Errorf("Version = %v, want the definition version", got)
	}
	if got, exists := rows[1]["apiVersion"]; exists {
		t.Errorf("apiVersion = %v, want no field for an unversioned component", got)
	}
}

// TestCreateTemp pins the contract the model import handler relies on: the
// returned path holds exactly the given bytes, the file is already closed, and
// the caller owns only its removal. The handler used to receive an *os.File it
// closed a second time, logging "file already closed" at error severity on
// every model import.
func TestCreateTemp(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	data := []byte("model archive bytes")

	path, err := CreateTemp("kubecon-logo.tar", data)
	if err != nil {
		t.Fatalf("CreateTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.Remove(path) })

	base := filepath.Base(path)
	if !strings.HasPrefix(base, "kubecon-logo-") || !strings.HasSuffix(base, ".tar") {
		t.Errorf("temp file %q does not preserve the requested name prefix and .tar extension", path)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading temp file: %v", err)
	}
	if string(got) != string(data) {
		t.Errorf("temp file content = %q, want %q", got, data)
	}
	if err := os.Remove(path); err != nil {
		t.Errorf("caller must be able to remove the temp file: %v", err)
	}
}

func TestCreateTempFailureLeavesNoFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)

	// A path separator in the pattern is rejected by os.CreateTemp.
	for _, badName := range []string{"bad/name", "bad/name.json", "../evil.tar.gz"} {
		if _, err := CreateTemp(badName, []byte("x")); err == nil {
			t.Fatalf("CreateTemp(%q) with a path separator in the pattern must fail", badName)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("failed CreateTemp left %d file(s) behind", len(entries))
	}
}

func TestTruncateEventDescription(t *testing.T) {
	long := strings.Repeat("a", 50)
	accented := "Imported model " + strings.Repeat("é", 40)

	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "empty", in: "", want: ""},
		{name: "shorter than the limit", in: "model imported", want: "model imported"},
		{name: "exactly the limit is not shortened", in: strings.Repeat("a", 42), want: strings.Repeat("a", 42)},
		{name: "one over the limit", in: strings.Repeat("a", 43), want: strings.Repeat("a", 42) + "..."},
		{name: "long ASCII", in: long, want: long[:42] + "..."},
		{name: "multibyte characters count as one", in: strings.Repeat("é", 42), want: strings.Repeat("é", 42)},
		{name: "multibyte cut on a character boundary", in: accented, want: "Imported model " + strings.Repeat("é", 27) + "..."},
		{name: "malformed UTF-8 is replaced, not passed through", in: "bad \xff byte", want: "bad \uFFFD byte"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := truncateEventDescription(tt.in)
			if got != tt.want {
				t.Errorf("truncateEventDescription(%q) = %q, want %q", tt.in, got, tt.want)
			}
			if !utf8.ValidString(got) {
				t.Errorf("truncateEventDescription(%q) = %q is not valid UTF-8", tt.in, got)
			}
		})
	}
}

func TestAppendStringField(t *testing.T) {
	t.Run("appends to existing []string", func(t *testing.T) {
		m := map[string]interface{}{"name": []string{"a.yaml"}}
		appendStringField(m, "name", "b.yaml")
		if got, ok := m["name"].([]string); !ok || len(got) != 2 || got[0] != "a.yaml" || got[1] != "b.yaml" {
			t.Fatalf("unexpected name slice: %#v", m["name"])
		}
	})

	t.Run("promotes existing string to []string", func(t *testing.T) {
		m := map[string]interface{}{"name": "a.yaml"}
		appendStringField(m, "name", "b.yaml")
		if got, ok := m["name"].([]string); !ok || len(got) != 2 || got[0] != "a.yaml" || got[1] != "b.yaml" {
			t.Fatalf("unexpected name slice: %#v", m["name"])
		}
	})

	t.Run("handles nil or unexpected type without panicking", func(t *testing.T) {
		m := map[string]interface{}{"name": nil, "entityType": 123}
		appendStringField(m, "name", "b.yaml")
		appendStringField(m, "entityType", "Component")
		appendStringField(m, "missing", "c.yaml")

		if got, ok := m["name"].([]string); !ok || len(got) != 1 || got[0] != "b.yaml" {
			t.Fatalf("unexpected name slice: %#v", m["name"])
		}
		if got, ok := m["entityType"].([]string); !ok || len(got) != 1 || got[0] != "Component" {
			t.Fatalf("unexpected entityType slice: %#v", m["entityType"])
		}
		if got, ok := m["missing"].([]string); !ok || len(got) != 1 || got[0] != "c.yaml" {
			t.Fatalf("unexpected missing slice: %#v", m["missing"])
		}
	})
}

func TestBuildTempFilePattern(t *testing.T) {
	tests := []struct {
		name     string
		filename string
		want     string
	}{
		{name: "json file", filename: "sample-model.json", want: "sample-model-*.json"},
		{name: "issue repro json file", filename: "cluster_temp_import.json", want: "cluster_temp_import-*.json"},
		{name: "yaml file", filename: "model.yaml", want: "model-*.yaml"},
		{name: "yml file", filename: "model.yml", want: "model-*.yml"},
		{name: "tar file", filename: "model.tar", want: "model-*.tar"},
		{name: "gz file", filename: "model.gz", want: "model-*.gz"},
		{name: "tgz file", filename: "model.tgz", want: "model-*.tgz"},
		{name: "compound tar.gz", filename: "model.tar.gz", want: "model-*.tar.gz"},
		{name: "compound tar.tgz", filename: "model.tar.tgz", want: "model-*.tar.tgz"},
		{name: "uppercase compound tar.gz", filename: "MODEL.TAR.GZ", want: "MODEL-*.TAR.GZ"},
		{name: "multiple dots json", filename: "my.v1.model.json", want: "my.v1.model-*.json"},
		{name: "multiple dots tar.gz", filename: "my.v1.model.tar.gz", want: "my.v1.model-*.tar.gz"},
		{name: "no extension", filename: "model", want: "model-*"},
		{name: "extension only json", filename: ".json", want: "*.json"},
		{name: "extension only tar.gz", filename: ".tar.gz", want: "*.tar.gz"},
		{name: "empty filename", filename: "", want: "*"},
		{name: "dot filename", filename: ".", want: "*"},
		{name: "dotdot filename", filename: "..", want: "*"},
		{name: "wildcard only", filename: "*", want: "*"},
		{name: "dot wildcard", filename: ".*", want: "*"},
		{name: "wildcard inside stem", filename: "foo*.json", want: "foo-*.json"},
		{name: "wildcard inside compound name", filename: "*.tar.gz", want: "*.tar.gz"},
		{name: "path separator preserved for rejection", filename: "bad/name.json", want: "bad/name-*.json"},
		{name: "traversal path preserved for rejection", filename: "../evil.tar.gz", want: "../evil-*.tar.gz"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := buildTempFilePattern(tc.filename); got != tc.want {
				t.Errorf("buildTempFilePattern(%q) = %q, want %q", tc.filename, got, tc.want)
			}
		})
	}
}

func TestCreateTemp_PreservesExtensionAndContent(t *testing.T) {
	tests := []struct {
		name       string
		filename   string
		wantPrefix string
		wantSuffix string
		data       []byte
	}{
		{
			name:       "json model file",
			filename:   "sample-model.json",
			wantPrefix: "sample-model-",
			wantSuffix: ".json",
			data:       []byte(`{"schemaVersion":"models.meshery.io/v1beta1"}`),
		},
		{
			name:       "issue repro filename",
			filename:   "cluster_temp_import.json",
			wantPrefix: "cluster_temp_import-",
			wantSuffix: ".json",
			data:       []byte(`{"name":"cluster"}`),
		},
		{
			name:       "yaml model file",
			filename:   "sample-model.yaml",
			wantPrefix: "sample-model-",
			wantSuffix: ".yaml",
			data:       []byte("name: sample\n"),
		},
		{
			name:       "yml model file",
			filename:   "sample-model.yml",
			wantPrefix: "sample-model-",
			wantSuffix: ".yml",
			data:       []byte("name: sample\n"),
		},
		{
			name:       "tar archive",
			filename:   "sample-model.tar",
			wantPrefix: "sample-model-",
			wantSuffix: ".tar",
			data:       []byte("tar-bytes"),
		},
		{
			name:       "gz archive",
			filename:   "sample-model.gz",
			wantPrefix: "sample-model-",
			wantSuffix: ".gz",
			data:       []byte("gz-bytes"),
		},
		{
			name:       "tgz archive",
			filename:   "sample-model.tgz",
			wantPrefix: "sample-model-",
			wantSuffix: ".tgz",
			data:       []byte("tgz-bytes"),
		},
		{
			name:       "tar.gz compound archive",
			filename:   "sample-model.tar.gz",
			wantPrefix: "sample-model-",
			wantSuffix: ".tar.gz",
			data:       []byte("targz-bytes"),
		},
		{
			name:       "tar.tgz compound archive",
			filename:   "sample-model.tar.tgz",
			wantPrefix: "sample-model-",
			wantSuffix: ".tar.tgz",
			data:       []byte("tartgz-bytes"),
		},
		{
			name:       "uppercase tar.gz compound archive",
			filename:   "SAMPLE.TAR.GZ",
			wantPrefix: "SAMPLE-",
			wantSuffix: ".TAR.GZ",
			data:       []byte("targz-bytes"),
		},
		{
			name:       "extension only",
			filename:   ".json",
			wantPrefix: "",
			wantSuffix: ".json",
			data:       []byte(`{}`),
		},
		{
			name:       "no extension",
			filename:   "sample-model",
			wantPrefix: "sample-model-",
			wantSuffix: "",
			data:       []byte("plain"),
		},
		{
			name:       "wildcard in filename",
			filename:   "sample*.json",
			wantPrefix: "sample-",
			wantSuffix: ".json",
			data:       []byte(`{}`),
		},
	}

	wantDir := filepath.Clean(os.TempDir())
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path, err := CreateTemp(tc.filename, tc.data)
			if err != nil {
				t.Fatalf("CreateTemp(%q) unexpected error: %v", tc.filename, err)
			}
			t.Cleanup(func() {
				_ = os.Remove(path)
			})

			if gotDir := filepath.Clean(filepath.Dir(path)); gotDir != wantDir {
				t.Errorf("temp file dir = %q, want %q", gotDir, wantDir)
			}

			base := filepath.Base(path)
			if tc.wantPrefix != "" && !strings.HasPrefix(base, tc.wantPrefix) {
				t.Errorf("temp filename %q does not have prefix %q", base, tc.wantPrefix)
			}
			if tc.wantSuffix != "" && !strings.HasSuffix(base, tc.wantSuffix) {
				t.Errorf("temp filename %q does not have suffix %q", base, tc.wantSuffix)
			}
			if strings.Contains(base, "*") {
				t.Errorf("temp filename %q should not contain '*'", base)
			}

			gotData, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("reading temp file %q: %v", path, err)
			}
			if !bytes.Equal(gotData, tc.data) {
				t.Errorf("temp file content = %q, want %q", gotData, tc.data)
			}
		})
	}
}

func TestCreateTemp_MeshkitErrInvalidModelRecognizesExtension(t *testing.T) {
	tests := []struct {
		filename string
		wantCode string
	}{
		{filename: "cluster_temp_import.json", wantCode: meshkitFileUtils.ErrInvalidJsonCode},
		{filename: "sample-model.yaml", wantCode: meshkitFileUtils.ErrInvalidYamlCode},
		{filename: "sample-model.yml", wantCode: meshkitFileUtils.ErrInvalidYamlCode},
		{filename: "sample-model.tar", wantCode: meshkitFileUtils.ErrInvalidModelArchiveCode},
		{filename: "sample-model.tgz", wantCode: meshkitFileUtils.ErrInvalidModelArchiveCode},
	}

	for _, tc := range tests {
		t.Run(tc.filename, func(t *testing.T) {
			path, err := CreateTemp(tc.filename, []byte(`{}`))
			if err != nil {
				t.Fatalf("CreateTemp(%q) unexpected error: %v", tc.filename, err)
			}
			t.Cleanup(func() {
				_ = os.Remove(path)
			})

			modelErr := meshkitFileUtils.ErrInvalidModel("import", filepath.Base(path), errors.New("missing schemaVersion"))
			if gotCode := meshkiterrors.GetCode(modelErr); gotCode != tc.wantCode {
				t.Errorf("ErrInvalidModel code for %q = %q, want %q (err=%v)", filepath.Base(path), gotCode, tc.wantCode, modelErr)
			}
		})
	}
}
