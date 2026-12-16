package utils

import (
	"net/http/httptest"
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

func TestConvertMapInterfaceMapString(t *testing.T) {
	tests := []struct {
		name string
		in   interface{}
		want interface{}
	}{
		{
			name: "map with string and non-string keys",
			in:   map[interface{}]interface{}{"str": "val", 123: "num"},
			want: map[string]interface{}{"str": "val", "123": "num"},
		},
		{
			name: "nested slice containing interface map",
			in:   []interface{}{map[interface{}]interface{}{"k": "v"}, "plain"},
			want: []interface{}{map[string]interface{}{"k": "v"}, "plain"},
		},
		{
			name: "map[string]interface{} containing nested interface map",
			in:   map[string]interface{}{"inner": map[interface{}]interface{}{"a": 1}},
			want: map[string]interface{}{"inner": map[string]interface{}{"a": 1}},
		},
		{
			name: "primitive passthrough",
			in:   "plain",
			want: "plain",
		},
		{
			name: "nil passthrough",
			in:   nil,
			want: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ConvertMapInterfaceMapString(tc.in)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("ConvertMapInterfaceMapString() = %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestRecursiveCastMapStringInterfaceToMapStringInterface(t *testing.T) {
	tests := []struct {
		name string
		in   map[string]interface{}
		want map[string]interface{}
	}{
		{
			name: "converts nested map[interface{}]interface{}",
			in:   map[string]interface{}{"nested": map[interface{}]interface{}{"key": "val"}},
			want: map[string]interface{}{"nested": map[string]interface{}{"key": "val"}},
		},
		{
			name: "empty map",
			in:   map[string]interface{}{},
			want: map[string]interface{}{},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := RecursiveCastMapStringInterfaceToMapStringInterface(tc.in)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("RecursiveCastMapStringInterfaceToMapStringInterface() = %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestFlattenMap(t *testing.T) {
	tests := []struct {
		name   string
		prefix string
		src    map[string]interface{}
		want   map[string]interface{}
	}{
		{
			name:   "flat map without prefix",
			prefix: "",
			src:    map[string]interface{}{"a": 1, "b": "two"},
			want:   map[string]interface{}{"a": 1, "b": "two"},
		},
		{
			name:   "flat map with prefix",
			prefix: "root",
			src:    map[string]interface{}{"k": "v"},
			want:   map[string]interface{}{"root.k": "v"},
		},
		{
			name:   "nested map and dotted key",
			prefix: "",
			src: map[string]interface{}{
				"meta": map[string]interface{}{"name": "app"},
				"a.b":  map[string]interface{}{"c": true},
			},
			want: map[string]interface{}{
				"meta.name": "app",
				"[a.b].c":   true,
			},
		},
		{
			name:   "slices of primitives and maps",
			prefix: "",
			src: map[string]interface{}{
				"tags":  []interface{}{"x", "y"},
				"items": []interface{}{map[string]interface{}{"id": 10}},
			},
			want: map[string]interface{}{
				"tags.0":     "x",
				"tags.1":     "y",
				"items.0.id": 10,
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dest := map[string]interface{}{}
			FlattenMap(tc.prefix, tc.src, dest)
			if !reflect.DeepEqual(dest, tc.want) {
				t.Errorf("FlattenMap() = %#v, want %#v", dest, tc.want)
			}
		})
	}
}

func TestToMapStringInterface(t *testing.T) {
	type sample struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	}

	tests := []struct {
		name string
		in   interface{}
		want map[string]interface{}
	}{
		{
			name: "struct converts to map",
			in:   sample{Name: "meshery", Count: 3},
			want: map[string]interface{}{"name": "meshery", "count": float64(3)},
		},
		{
			name: "unmarshalable value returns empty map",
			in:   make(chan int),
			want: map[string]interface{}{},
		},
		{
			name: "non-object JSON returns empty map",
			in:   "plain-string",
			want: map[string]interface{}{},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ToMapStringInterface(tc.in)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("ToMapStringInterface() = %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestGetRelativePathForAPI(t *testing.T) {
	rel := filepath.Join("kubernetes", "color", "pod-color.svg")
	want := filepath.Join("ui/public/static/img/meshmodels", rel)
	if got := getRelativePathForAPI(rel); got != want {
		t.Errorf("getRelativePathForAPI(%q) = %q, want %q", rel, got, want)
	}
}

func TestSliceContains(t *testing.T) {
	tests := []struct {
		name     string
		elements []string
		target   string
		want     bool
	}{
		{
			name:     "case-insensitive substring match",
			elements: []string{"k8s", "mesh"},
			target:   "Meshery",
			want:     true,
		},
		{
			name:     "no match",
			elements: []string{"istio", "linkerd"},
			target:   "consul",
			want:     false,
		},
		{
			name:     "empty slice",
			elements: nil,
			target:   "meshery",
			want:     false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := SliceContains(tc.elements, tc.target); got != tc.want {
				t.Errorf("SliceContains(%v, %q) = %v, want %v", tc.elements, tc.target, got, tc.want)
			}
		})
	}
}

func TestSanitizeFileName(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "simple yaml file",
			in:   "deployment.yaml",
			want: "deployment-*.yaml",
		},
		{
			name: "multiple dots uses last extension",
			in:   "archive.tar.gz",
			want: "archive.tar-*.gz",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := SanitizeFileName(tc.in); got != tc.want {
				t.Errorf("SanitizeFileName(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestGetComponentFieldPathFromK8sFieldPath(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "metadata name", in: "metadata.name", want: "name"},
		{name: "metadata namespace", in: "metadata.namespace", want: "namespace"},
		{name: "metadata labels", in: "metadata.labels.app", want: "labels"},
		{name: "metadata annotations", in: "metadata.annotations.owner", want: "annotations"},
		{name: "unsupported metadata field", in: "metadata.uid", want: ""},
		{name: "spec path prefixed with settings", in: "spec.replicas", want: "settings.spec.replicas"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := GetComponentFieldPathFromK8sFieldPath(tc.in); got != tc.want {
				t.Errorf("GetComponentFieldPathFromK8sFieldPath(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestFormatK8sMessage(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "message without diff is unchanged",
			in:   "deployment.apps/nginx configured",
			want: "deployment.apps/nginx configured",
		},
		{
			name: "empty message",
			in:   "",
			want: "",
		},
		{
			name: "prunes diff block",
			in:   "error applying manifest:\nfoo: bar\n-old\n+new",
			want: "error applying manifest:\n",
		},
		{
			name: "prunes slash-prefixed diff block",
			in:   "patch failed:\n/spec/replicas\n+3",
			want: "patch failed:\n",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := FormatK8sMessage(tc.in); got != tc.want {
				t.Errorf("FormatK8sMessage(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestJSONMap_ValueAndScan(t *testing.T) {
	t.Run("Value marshals map to JSON bytes", func(t *testing.T) {
		val, err := JSONMap{"key": "value"}.Value()
		if err != nil {
			t.Fatalf("Value() unexpected error: %v", err)
		}
		got, ok := val.([]byte)
		if !ok {
			t.Fatalf("Value() type = %T, want []byte", val)
		}
		if string(got) != `{"key":"value"}` {
			t.Errorf("Value() = %s, want %s", string(got), `{"key":"value"}`)
		}
	})

	t.Run("Scan unmarshals valid JSON bytes", func(t *testing.T) {
		var m JSONMap
		if err := m.Scan([]byte(`{"k":"v","n":1}`)); err != nil {
			t.Fatalf("Scan() unexpected error: %v", err)
		}
		want := JSONMap{"k": "v", "n": float64(1)}
		if !reflect.DeepEqual(m, want) {
			t.Errorf("Scan() = %#v, want %#v", m, want)
		}
	})

	t.Run("Scan fails on non-byte input", func(t *testing.T) {
		var m JSONMap
		if err := m.Scan("not-bytes"); err == nil {
			t.Errorf("Scan() expected error for non-byte input, got nil")
		}
	})

	t.Run("Scan fails on invalid JSON", func(t *testing.T) {
		var m JSONMap
		if err := m.Scan([]byte("{invalid")); err == nil {
			t.Errorf("Scan() expected error for invalid JSON, got nil")
		}
	})
}

func TestFormatToTitleCase(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "multiple words", in: "hello world", want: "Hello World"},
		{name: "single word", in: "meshery", want: "Meshery"},
		{name: "empty string", in: "", want: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := FormatToTitleCase(tc.in); got != tc.want {
				t.Errorf("FormatToTitleCase(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestConvertToJSONCompatible(t *testing.T) {
	tests := []struct {
		name string
		in   interface{}
		want interface{}
	}{
		{
			name: "nested interface maps",
			in:   map[interface{}]interface{}{"a": map[interface{}]interface{}{"b": "c"}},
			want: map[string]interface{}{"a": map[string]interface{}{"b": "c"}},
		},
		{
			name: "slice with interface map",
			in:   []interface{}{map[interface{}]interface{}{"k": 1}, "plain"},
			want: []interface{}{map[string]interface{}{"k": 1}, "plain"},
		},
		{
			name: "scalar passthrough",
			in:   "text",
			want: "text",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ConvertToJSONCompatible(tc.in)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("ConvertToJSONCompatible() = %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestCopyDirectory(t *testing.T) {
	t.Run("copies nested directories and files", func(t *testing.T) {
		src := t.TempDir()
		dst := t.TempDir()

		subDir := filepath.Join(src, "sub")
		if err := os.MkdirAll(subDir, 0755); err != nil {
			t.Fatalf("MkdirAll() error: %v", err)
		}
		srcFile := filepath.Join(subDir, "sample.txt")
		if err := os.WriteFile(srcFile, []byte("meshery-data"), 0644); err != nil {
			t.Fatalf("WriteFile() error: %v", err)
		}

		if err := CopyDirectory(src, dst); err != nil {
			t.Fatalf("CopyDirectory() error: %v", err)
		}

		got, err := os.ReadFile(filepath.Join(dst, "sub", "sample.txt"))
		if err != nil {
			t.Fatalf("ReadFile() error: %v", err)
		}
		if string(got) != "meshery-data" {
			t.Errorf("copied content = %q, want %q", string(got), "meshery-data")
		}
	})

	t.Run("returns error for missing source directory", func(t *testing.T) {
		dst := t.TempDir()
		if err := CopyDirectory(filepath.Join(dst, "does-not-exist"), dst); err == nil {
			t.Errorf("CopyDirectory() expected error for missing source, got nil")
		}
	})
}

func TestWriteEscaped(t *testing.T) {
	tests := []struct {
		name            string
		data            []byte
		contentType     string
		wantContentType string
		wantBody        string
	}{
		{
			name:            "defaults content type and escapes HTML",
			data:            []byte(`<script>alert("xss")</script>`),
			contentType:     "",
			wantContentType: "text/plain; charset=utf-8",
			wantBody:        "&lt;script&gt;alert(&#34;xss&#34;)&lt;/script&gt;",
		},
		{
			name:            "preserves custom content type and escapes HTML",
			data:            []byte(`<b>hi</b>`),
			contentType:     "text/html",
			wantContentType: "text/html",
			wantBody:        "&lt;b&gt;hi&lt;/b&gt;",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			n, err := WriteEscaped(rec, tc.data, tc.contentType)
			if err != nil {
				t.Fatalf("WriteEscaped() error: %v", err)
			}
			if gotCT := rec.Header().Get("Content-Type"); gotCT != tc.wantContentType {
				t.Errorf("Content-Type = %q, want %q", gotCT, tc.wantContentType)
			}
			if gotBody := rec.Body.String(); gotBody != tc.wantBody {
				t.Errorf("body = %q, want %q", gotBody, tc.wantBody)
			}
			if n != len(tc.wantBody) {
				t.Errorf("written bytes = %d, want %d", n, len(tc.wantBody))
			}
		})
	}
}
