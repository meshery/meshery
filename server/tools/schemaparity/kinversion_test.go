package main

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func kinVersion(t *testing.T, moduleDir string) string {
	t.Helper()
	cmd := exec.Command("go", "list", "-m", "-f", "{{if .Replace}}{{.Replace.Version}}{{else}}{{.Version}}{{end}}", "github.com/getkin/kin-openapi")
	cmd.Dir = moduleDir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go list -m github.com/getkin/kin-openapi in %s: %v\n%s", moduleDir, err, out)
	}
	v := strings.TrimSpace(string(out))
	if v == "" {
		t.Fatalf("%s resolves github.com/getkin/kin-openapi to a local replace with no version", moduleDir)
	}
	return v
}

// The tools are their own module, so their kin-openapi version can drift from
// the server's. The parity phase is only meaningful if both use the same one.
func TestKinOpenAPIVersionMatchesServer(t *testing.T) {
	tools := kinVersion(t, "..")
	server := kinVersion(t, filepath.Join("..", "..", ".."))
	if tools != server {
		t.Fatalf("server/tools module selects kin-openapi %s but the root module selects %s; bump them together", tools, server)
	}
}
