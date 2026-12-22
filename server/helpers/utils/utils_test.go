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

func TestSanitizeFileName(t *testing.T) {
	tests := []struct {
		name     string
		fileName string
		want     string
	}{
		{
			name:     "standard filename with extension",
			fileName: "meshery-test-ca.crt",
			want:     "meshery-test-ca-*.crt",
		},
		{
			name:     "multiple dots preserves prefix before last dot",
			fileName: "my.ca.bundle.pem",
			want:     "my.ca.bundle-*.pem",
		},
		{
			name:     "leading dot",
			fileName: ".pem",
			want:     "-*.pem",
		},
		{
			name:     "trailing dot",
			fileName: "cert.",
			want:     "cert-*.",
		},
		{
			name:     "filename without extension does not panic",
			fileName: "cacert",
			want:     "cacert-*",
		},
		{
			name:     "empty filename does not panic",
			fileName: "",
			want:     "-*",
		},
		{
			name:     "multi-byte UTF-8 before dot does not panic",
			fileName: "café.crt",
			want:     "café-*.crt",
		},
		{
			name:     "multi-byte UTF-8 in extension does not panic",
			fileName: "cert.пем",
			want:     "cert-*.пем",
		},
		{
			name:     "path traversal strips directory components",
			fileName: "../../evil.crt",
			want:     "evil-*.crt",
		},
		{
			name:     "subdirectory path strips directory components",
			fileName: "a/b.crt",
			want:     "b-*.crt",
		},
		{
			name:     "dot-only basename normalizes to wildcard",
			fileName: ".",
			want:     "-*",
		},
		{
			name:     "parent-dir basename normalizes to wildcard",
			fileName: "..",
			want:     "-*",
		},
		{
			name:     "root separator normalizes to wildcard",
			fileName: "/",
			want:     "-*",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := SanitizeFileName(tc.fileName)
			if got != tc.want {
				t.Errorf("SanitizeFileName(%q) = %q, want %q", tc.fileName, got, tc.want)
			}
		})
	}
}

func BenchmarkSanitizeFileName(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = SanitizeFileName("meshery-test-ca-certificate.pem")
	}
}

func TestIsSafePathComponent(t *testing.T) {
	tests := []struct {
		in   string
		want bool
	}{
		{"istio-base", true},
		{"confidential containers", true},
		{"container network interface (cni)", true},
		{"v1.35.0-alpha.1", true},
		{"0.7.2", true},
		{"", false},
		{".", false},
		{"..", false},
		{"../../evil", false},
		{"a/b", false},
		{`a\b`, false},
		{"/etc/passwd", false},
	}
	for _, tt := range tests {
		if got := IsSafePathComponent(tt.in); got != tt.want {
			t.Errorf("IsSafePathComponent(%q) = %v, want %v", tt.in, got, tt.want)
		}
	}
}

func TestCreateVersionedDirectoryForModelAndComp(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	modelDir, compDir, err := CreateVersionedDirectoryForModelAndComp("v1.0.0", "istio-base")
	if err != nil {
		t.Fatalf("legitimate model: %v", err)
	}
	wantModelDir := filepath.Join(home, ".meshery", "models", "istio-base", "v1.0.0", "1.0.0")
	if modelDir != wantModelDir {
		t.Errorf("modelDir = %q, want %q", modelDir, wantModelDir)
	}
	if compDir != filepath.Join(wantModelDir, "components") {
		t.Errorf("compDir = %q, want components under %q", compDir, wantModelDir)
	}
	if info, err := os.Stat(compDir); err != nil || !info.IsDir() {
		t.Errorf("components directory not created: %v", err)
	}

	for _, tt := range []struct{ version, model string }{
		{"v1", "../../evil"},
		{"v1", "a/b"},
		{"v1", ".."},
		{"v1", ""},
		{"../../evil", "istio-base"},
		{"..", "istio-base"},
		{"", "istio-base"},
	} {
		if _, _, err := CreateVersionedDirectoryForModelAndComp(tt.version, tt.model); err == nil {
			t.Errorf("CreateVersionedDirectoryForModelAndComp(%q, %q) = nil error, want rejection", tt.version, tt.model)
		}
	}
	if _, err := os.Stat(filepath.Join(home, "evil")); !os.IsNotExist(err) {
		t.Errorf("traversal created a directory outside the registry location")
	}
}

// A hostile model name or component kind must not write SVG files anywhere:
// writeSVGHelper returns empty paths without touching the filesystem.
func TestWriteSVGHelperRejectsTraversal(t *testing.T) {
	for _, tt := range []struct{ dirname, filename string }{
		{"../../evil", "kind"},
		{"model", "../../evil"},
		{"a/b", "kind"},
		{"model", "a/b"},
		{"", "kind"},
		{"model", ""},
		{"..", ".."},
	} {
		color, white, complete := writeSVGHelper("<svg/>", "<svg/>", "<svg/>", tt.dirname, tt.filename)
		if color != "" || white != "" || complete != "" {
			t.Errorf("writeSVGHelper(%q, %q) = (%q, %q, %q), want empty paths", tt.dirname, tt.filename, color, white, complete)
		}
	}
}
