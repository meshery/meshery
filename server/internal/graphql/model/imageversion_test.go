package model

import "testing"

func TestImageVersion(t *testing.T) {
	cases := map[string]string{
		"meshery/meshery-operator:0.8.2":                    "0.8.2",
		"localhost:5000/meshery-operator:0.8.2":             "0.8.2",
		"registry.local:443/library/meshery-operator:0.8.2": "0.8.2",
		"docker.io/meshery/meshery-operator:0.8.2":          "0.8.2",
		"meshery/meshery-operator":                          "unknown",
		"meshery/meshery-operator:":                         "unknown",
		"meshery/meshery-operator:0.8.2@sha256:9f2c1e5b8a7d4f6c0b3e2a1d9c8b7a6f5e4d3c2b1a0f9e8d7c6b5a4f3e2d1c0b": "0.8.2",
		"localhost:5000/meshery-operator": "unknown",
		"meshery/meshery-operator@sha256:9f2c1e5b8a7d4f6c0b3e2a1d9c8b7a6f5e4d3c2b1a0f9e8d7c6b5a4f3e2d1c0b":        "unknown",
		"localhost:5000/meshery-operator@sha256:9f2c1e5b8a7d4f6c0b3e2a1d9c8b7a6f5e4d3c2b1a0f9e8d7c6b5a4f3e2d1c0b": "unknown",
	}
	for image, want := range cases {
		if got := imageVersion(image); got != want {
			t.Errorf("imageVersion(%q) = %q, want %q", image, got, want)
		}
	}
}
