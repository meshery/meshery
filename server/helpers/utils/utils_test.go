package utils

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestSplitAndTrim(t *testing.T) {
	tests := []struct {
		name string
		in   string
		sep  string
		want []string
	}{
		{
			name: "empty input returns nil",
			in:   "",
			sep:  ",",
			want: nil,
		},
		{
			name: "single value, no separator present",
			in:   "https://cloud.meshery.io",
			sep:  ",",
			want: []string{"https://cloud.meshery.io"},
		},
		{
			name: "two comma-separated values",
			in:   "https://cloud.meshery.io,https://cloud.acme.io",
			sep:  ",",
			want: []string{"https://cloud.meshery.io", "https://cloud.acme.io"},
		},
		{
			name: "trims whitespace around entries",
			in:   "  https://a.example  ,\thttps://b.example\n",
			sep:  ",",
			want: []string{"https://a.example", "https://b.example"},
		},
		{
			name: "drops empty entries from trailing or doubled separators",
			in:   "https://a.example,,https://b.example,",
			sep:  ",",
			want: []string{"https://a.example", "https://b.example"},
		},
		{
			name: "whitespace-only entries are dropped",
			in:   "https://a.example,   ,https://b.example",
			sep:  ",",
			want: []string{"https://a.example", "https://b.example"},
		},
		{
			name: "space-delimited ADAPTER_URLS form",
			in:   "meshery-istio:10000 meshery-linkerd:10001 meshery-consul:10002",
			sep:  ", \t\n\r",
			want: []string{"meshery-istio:10000", "meshery-linkerd:10001", "meshery-consul:10002"},
		},
		{
			name: "mixed comma and whitespace delimiters",
			in:   "a,b c\td\ne",
			sep:  ", \t\n\r",
			want: []string{"a", "b", "c", "d", "e"},
		},
		{
			name: "runs of mixed delimiters collapse",
			in:   "a , ,\tb",
			sep:  ", \t",
			want: []string{"a", "b"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := SplitAndTrim(tc.in, tc.sep)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("SplitAndTrim(%q, %q) = %#v, want %#v", tc.in, tc.sep, got, tc.want)
			}
		})
	}
}

func TestWriteSVGHelperRejectsPathTraversal(t *testing.T) {
	root := t.TempDir()
	workingDir := filepath.Join(root, "server", "cmd") // UI is relative to cmd/main.go
	if err := os.MkdirAll(workingDir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(workingDir)
	saved := UISVGPaths
	UISVGPaths = nil
	t.Cleanup(func() { UISVGPaths = saved })

	outside := filepath.Join(root, "outside")
	marker := filepath.Join(outside, "keep.txt")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(marker, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}

	// A model name or file name that climbs out of the asset directory.
	writeSVGHelper("<svg/>", "", "", "../../../../../outside", "component")
	writeSVGHelper("<svg/>", "", "", "model", "../../../../../../../outside/keep")
	DeleteSVGsFromFileSystem()

	if got, err := os.ReadFile(marker); err != nil || string(got) != "keep" {
		t.Fatalf("SVG cleanup removed a directory outside the asset directory: %q, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(outside, "keep-color.svg")); !os.IsNotExist(err) {
		t.Fatalf("SVG written outside the asset directory: %v", err)
	}

	writeSVGHelper("<svg/>", "", "", "model", "component")
	valid := filepath.Join(workingDir, "..", "..", "ui", "public", "static", "img", "meshmodels", "model", "color", "component-color.svg")
	if _, err := os.Stat(valid); err != nil {
		t.Fatalf("valid SVG not written inside the asset directory: %v", err)
	}
}
