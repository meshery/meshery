//go:build unix

package utils

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeKubectl behaves like kubectl version against an unreachable cluster. It
// accepts only the exact invocations below, so any other arguments fail the test:
// "version --client" prints the client version and exits 0, and "version" prints it,
// then fails to reach the cluster and exits 1.
const fakeKubectl = `#!/bin/sh
if [ "$#" -eq 2 ] && [ "$1" = "version" ] && [ "$2" = "--client" ]; then
	echo "Client Version: %s"
	echo "Kustomize Version: v5.8.3"
	exit 0
fi
if [ "$#" -eq 1 ] && [ "$1" = "version" ]; then
	echo "Client Version: %s"
	echo "Kustomize Version: v5.8.3"
	echo "The connection to the server 127.0.0.1:1 was refused - did you specify the right host or port?" >&2
	exit 1
fi
echo "unexpected kubectl arguments: $*" >&2
exit 2
`

func installFakeKubectl(t *testing.T, clientVersion string) {
	t.Helper()
	dir := t.TempDir()
	script := strings.ReplaceAll(fakeKubectl, "%s", clientVersion)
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

func TestCheckKubectlVersionNamesTheFailedCommand(t *testing.T) {
	t.Setenv("PATH", t.TempDir())

	err := CheckKubectlVersion()
	if err == nil || !strings.Contains(err.Error(), "kubectl version --client") {
		t.Fatalf("CheckKubectlVersion() = %v, want an error naming kubectl version --client", err)
	}
}
