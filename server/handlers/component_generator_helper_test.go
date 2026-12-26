package handlers

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

// TestCreateTemp pins the contract the model import handler relies on: the
// returned path holds exactly the given bytes, the file is already closed, the
// caller owns only its removal, and the original extension survives the random
// temp-file suffix. The handler used to receive an *os.File it closed a second
// time, logging "file already closed" at error severity on every model import,
// and os.CreateTemp without a wildcard appended random digits after the
// extension ("model.json123456"), which registration rejected.
func TestCreateTemp(t *testing.T) {
	tests := []struct {
		name       string
		filename   string
		wantPrefix string
		wantExt    string
	}{
		{name: "json extension preserved", filename: "sample-model.json", wantPrefix: "sample-model-", wantExt: ".json"},
		{name: "yaml extension preserved", filename: "component.yaml", wantPrefix: "component-", wantExt: ".yaml"},
		{name: "tar extension preserved", filename: "kubecon-logo.tar", wantPrefix: "kubecon-logo-", wantExt: ".tar"},
		{name: "compound tar.gz extension preserved", filename: "model.tar.gz", wantPrefix: "model-", wantExt: ".tar.gz"},
		{name: "compound tar.tgz extension preserved", filename: "model.tar.tgz", wantPrefix: "model-", wantExt: ".tar.tgz"},
		{name: "filename without extension", filename: "model", wantPrefix: "model-", wantExt: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("TMPDIR", dir)
			data := []byte("model archive bytes")

			path, err := CreateTemp(tt.filename, data)
			if err != nil {
				t.Fatalf("CreateTemp: %v", err)
			}
			t.Cleanup(func() { _ = os.Remove(path) })

			base := filepath.Base(path)
			if !strings.HasPrefix(base, tt.wantPrefix) {
				t.Errorf("temp file %q does not carry requested name prefix %q", base, tt.wantPrefix)
			}
			if tt.wantExt == "" {
				if filepath.Ext(base) != "" {
					t.Errorf("temp file %q unexpectedly has extension %q", base, filepath.Ext(base))
				}
			} else if !strings.HasSuffix(base, tt.wantExt) {
				t.Errorf("temp file %q does not end with requested extension %q", base, tt.wantExt)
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
		})
	}
}

func TestCreateTempSanitizesFileName(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)

	path, err := CreateTemp("../../sample-model.json", []byte("{}"))
	if err != nil {
		t.Fatalf("CreateTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.Remove(path) })

	if filepath.Dir(path) != dir {
		t.Errorf("temp file %q escaped temp directory %q", path, dir)
	}
	base := filepath.Base(path)
	if strings.Contains(base, "..") || strings.ContainsAny(base, `/\`) {
		t.Errorf("temp file base name %q contains path components", base)
	}
	if !strings.HasSuffix(base, ".json") {
		t.Errorf("temp file %q does not preserve .json extension", base)
	}
}

func TestCreateTempFailureLeavesNoFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMPDIR", filepath.Join(dir, "missing-temp-dir"))

	if _, err := CreateTemp("sample-model.json", []byte("x")); err == nil {
		t.Fatal("CreateTemp must fail when the temp directory does not exist")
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
