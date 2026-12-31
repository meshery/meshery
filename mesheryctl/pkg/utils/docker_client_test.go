// Copyright Meshery Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package utils

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	dockerconfig "github.com/docker/cli/cli/config"
)

func TestNewDockerAPIClient(t *testing.T) {
	if RerunWithoutDockerTLSEnv(t) {
		return
	}
	const contextHost = "unix:///tmp/desktop-linux.sock"

	tests := []struct {
		name          string
		currentCtx    string
		dockerHost    string
		dockerContext string
		want          string
		wantErr       bool
	}{
		{name: "uses the current context", currentCtx: "desktop-linux", want: contextHost},
		{name: "DOCKER_HOST wins over the context", currentCtx: "desktop-linux", dockerHost: "unix:///tmp/from-env.sock", want: "unix:///tmp/from-env.sock"},
		{name: "DOCKER_CONTEXT selects the context", dockerContext: "desktop-linux", want: contextHost},
		{name: "missing context returns an error", currentCtx: "missing", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			previousDir := dockerconfig.Dir()
			dockerconfig.SetDir(dir)
			t.Cleanup(func() { dockerconfig.SetDir(previousDir) })
			t.Setenv("DOCKER_HOST", tt.dockerHost)
			t.Setenv("DOCKER_CONTEXT", tt.dockerContext)

			writeDockerFile(t, filepath.Join(dir, "config.json"), `{"currentContext":"`+tt.currentCtx+`"}`)
			id := sha256.Sum256([]byte("desktop-linux"))
			writeDockerFile(t, filepath.Join(dir, "contexts", "meta", hex.EncodeToString(id[:]), "meta.json"),
				`{"Name":"desktop-linux","Metadata":{},"Endpoints":{"docker":{"Host":"`+contextHost+`","SkipTLSVerify":false}}}`)

			cli, err := NewDockerAPIClient()
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected an error")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := cli.DaemonHost(); got != tt.want {
				t.Errorf("host = %q, want %q", got, tt.want)
			}
		})
	}
}

// The docker CLI reads the TLS variables when the process starts, so the client is
// created in a child process that has them set from the beginning.
func TestNewDockerAPIClientUsesTLSFromEnv(t *testing.T) {
	if os.Getenv("TEST_DOCKER_TLS_CHILD") == "1" {
		cli, err := NewDockerAPIClient()
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = cli.Close() }()
		if _, err := cli.Ping(t.Context()); err != nil {
			t.Fatal(err)
		}

		// system status uses a separate Compose client after the health check.
		// It must be able to list containers on the same Docker endpoint.
		compose, err := NewComposeClient()
		if err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(t.TempDir(), "compose.yaml")
		writeDockerFile(t, file, "services:\n  meshery:\n    image: meshery/meshery:stable-latest\n")
		if _, err := compose.Ps(t.Context(), file); err != nil {
			t.Fatalf("Docker ping succeeded but Compose Ps failed: %v", err)
		}
		return
	}

	daemon := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Api-Version", "1.44")
		if strings.HasSuffix(r.URL.Path, "/containers/json") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, "[]")
		}
	}))
	t.Cleanup(daemon.Close)

	dir := t.TempDir()
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: daemon.Certificate().Raw})
	writeDockerFile(t, filepath.Join(dir, "ca.pem"), string(ca))

	child := exec.Command(os.Args[0], "-test.run=^TestNewDockerAPIClientUsesTLSFromEnv$")
	child.Env = append(os.Environ(),
		"TEST_DOCKER_TLS_CHILD=1",
		"DOCKER_CONTEXT=",
		"NO_PROXY=127.0.0.1,localhost",
		"DOCKER_CONFIG="+dir,
		"DOCKER_HOST="+strings.Replace(daemon.URL, "https://", "tcp://", 1),
		"DOCKER_TLS_VERIFY=1",
		"DOCKER_CERT_PATH="+dir,
	)
	if out, err := child.CombinedOutput(); err != nil {
		t.Fatalf("could not reach the TLS daemon: %v\n%s", err, out)
	}
}

func writeDockerFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// A broken config file is only a warning, same as in the docker CLI.
func TestNewDockerAPIClientWarnsAboutBrokenConfig(t *testing.T) {
	if RerunWithoutDockerTLSEnv(t) {
		return
	}
	dir := t.TempDir()
	previousDir := dockerconfig.Dir()
	dockerconfig.SetDir(dir)
	t.Cleanup(func() { dockerconfig.SetDir(previousDir) })
	t.Setenv("DOCKER_HOST", "unix:///tmp/from-env.sock")
	t.Setenv("DOCKER_CONTEXT", "")
	writeDockerFile(t, filepath.Join(dir, "config.json"), `{"currentContext":`)

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stderr := os.Stderr
	os.Stderr = w
	cli, err := NewDockerAPIClient()
	os.Stderr = stderr
	_ = w.Close()
	printed, readErr := io.ReadAll(r)
	_ = r.Close()
	if err != nil {
		t.Fatal(err)
	}
	if readErr != nil {
		t.Fatal(readErr)
	}

	if got := cli.DaemonHost(); got != "unix:///tmp/from-env.sock" {
		t.Errorf("host = %q", got)
	}
	if got := strings.Count(string(printed), "Error parsing config file"); got != 1 {
		t.Errorf("warning printed %d times, want 1: %s", got, printed)
	}
}
