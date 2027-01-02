package model

import "testing"

func TestExtractImageVersion(t *testing.T) {
	tests := []struct {
		name  string
		image string
		want  string
	}{
		{name: "tag", image: "meshery/meshery-operator:0.8.2", want: "0.8.2"},
		{name: "registry port", image: "localhost:5000/meshery-operator:0.8.2", want: "0.8.2"},
		{name: "registry with TLS port and nested path", image: "registry.local:443/library/meshery-operator:0.8.2", want: "0.8.2"},
		{name: "digest only", image: "meshery/meshery-operator@sha256:9f2c1e5b8a7d4f6c0b3e2a1d9c8b7a6f5e4d3c2b1a0f9e8d7c6b5a4f3e2d1c0b", want: ""},
		{name: "tag and digest", image: "meshery/meshery-operator:0.8.2@sha256:9f2c1e5b8a7d4f6c0b3e2a1d9c8b7a6f5e4d3c2b1a0f9e8d7c6b5a4f3e2d1c0b", want: "0.8.2"},
		{name: "no tag", image: "meshery/meshery-operator", want: ""},
		{name: "registry port without tag", image: "localhost:5000/meshery-operator", want: ""},
		{name: "bare image with tag", image: "meshery-operator:0.8.2", want: "0.8.2"},
		{name: "trailing colon", image: "meshery/meshery-operator:", want: ""},
		{name: "empty", image: "", want: ""},
		{name: "surrounding whitespace", image: "  meshery/meshery-operator:0.8.2  ", want: "0.8.2"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := extractImageVersion(tt.image); got != tt.want {
				t.Errorf("extractImageVersion(%q) = %q, want %q", tt.image, got, tt.want)
			}
		})
	}
}
