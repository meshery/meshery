package main

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

var kinRequire = regexp.MustCompile(`(?m)^\s*(?:require\s+)?github\.com/getkin/kin-openapi\s+(v\S+)`)

func kinVersion(t *testing.T, goMod string) string {
	t.Helper()
	data, err := os.ReadFile(goMod)
	if err != nil {
		t.Fatalf("read %s: %v", goMod, err)
	}
	m := kinRequire.FindSubmatch(data)
	if m == nil {
		t.Fatalf("%s does not require github.com/getkin/kin-openapi", goMod)
	}
	return string(m[1])
}

// The tools are their own module, so their kin-openapi version can drift from
// the server's. The parity phase is only meaningful if both use the same one.
func TestKinOpenAPIVersionMatchesServer(t *testing.T) {
	tools := kinVersion(t, filepath.Join("..", "go.mod"))
	server := kinVersion(t, filepath.Join("..", "..", "..", "go.mod"))
	if tools != server {
		t.Fatalf("server/tools/go.mod has kin-openapi %s but the root go.mod has %s; bump them together", tools, server)
	}
}
