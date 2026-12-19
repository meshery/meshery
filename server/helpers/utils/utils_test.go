package utils

import (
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
			name:     "compound tar.gz extension stays intact",
			fileName: "my-chart.tar.gz",
			want:     "my-chart-*.tar.gz",
		},
		{
			name:     "compound tar.tgz extension stays intact",
			fileName: "my-chart.tar.tgz",
			want:     "my-chart-*.tar.tgz",
		},
		{
			name:     "compound extension preserves case",
			fileName: "MY-CHART.TAR.GZ",
			want:     "MY-CHART-*.TAR.GZ",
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
