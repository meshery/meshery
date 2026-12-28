//go:build unix

package utils

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeKubectl behaves like kubectl version: it prints the client version, and
// unless --client is given it then tries the cluster, which is unreachable here,
// and exits 1.
const fakeKubectl = `#!/bin/sh
echo "Client Version: %s"
echo "Kustomize Version: v5.8.3"
for arg in "$@"; do
	[ "$arg" = "--client" ] && exit 0
done
echo "The connection to the server 127.0.0.1:1 was refused - did you specify the right host or port?" >&2
exit 1
`

func installFakeKubectl(t *testing.T, clientVersion string) {
	t.Helper()
	dir := t.TempDir()
	script := strings.Replace(fakeKubectl, "%s", clientVersion, 1)
	if err := os.WriteFile(filepath.Join(dir, "kubectl"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
}

func TestCheckKubectlVersionWithoutReachableCluster(t *testing.T) {
	installFakeKubectl(t, "v1.38.0")

	if err := CheckKubectlVersion(); err != nil {
		t.Fatalf("CheckKubectlVersion() = %v, want nil: it checks the local kubectl, which does not need a cluster", err)
	}
}

func TestCheckKubectlVersionRejectsOldClient(t *testing.T) {
	installFakeKubectl(t, "v1.0.0")

	err := CheckKubectlVersion()
	if err == nil || !strings.Contains(err.Error(), "kubectl is on version [1.0.0]") {
		t.Fatalf("CheckKubectlVersion() = %v, want the old client version reported", err)
	}
}
