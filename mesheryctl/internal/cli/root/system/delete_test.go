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

package system

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDeleteCmdArgs(t *testing.T) {
	tests := []struct {
		Name          string
		Args          []string
		ExpectError   bool
		ExpectedError error
	}{
		{
			Name:        "valid with no positional arguments",
			Args:        []string{},
			ExpectError: false,
		},
		{
			Name:          "invalid with unexpected positional argument",
			Args:          []string{"unexpected-arg"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", deleteUsageMsg)),
		},
		{
			Name:          "invalid with multiple unexpected positional arguments",
			Args:          []string{"arg1", "arg2"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", deleteUsageMsg)),
		},
	}

	for _, tt := range tests {
		t.Run(tt.Name, func(t *testing.T) {
			err := deleteCmd.Args(deleteCmd, tt.Args)
			if tt.ExpectError {
				assert.Error(t, err)
				utils.AssertMeshkitErrorsEqual(t, err, tt.ExpectedError)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

// fakeComposeDaemon is a Docker daemon with at most one container, the Meshery
// container of the compose project. It records the calls that change it.
type fakeComposeDaemon struct {
	mu       sync.Mutex
	exists   bool
	running  bool
	failStop bool
	calls    []string
}

func (d *fakeComposeDaemon) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()

	const id = "meshery-container-id"
	state := "exited"
	if d.running {
		state = "running"
	}
	labels := map[string]string{
		"com.docker.compose.project":          "meshery",
		"com.docker.compose.service":          "meshery",
		"com.docker.compose.oneoff":           "False",
		"com.docker.compose.container-number": "1",
		"com.docker.compose.config-hash":      "hash",
	}

	w.Header().Set("Api-Version", "1.47")
	w.Header().Set("Ostype", "linux")
	w.Header().Set("Content-Type", "application/json")
	switch {
	case strings.HasSuffix(r.URL.Path, "/containers/json"):
		containers := []map[string]any{}
		// Like Docker, list stopped containers only when asked for all of them.
		if d.exists && (d.running || r.URL.Query().Get("all") == "1") {
			containers = append(containers, map[string]any{
				"Id": id, "Names": []string{"/meshery-meshery-1"}, "State": state, "Labels": labels,
			})
		}
		_ = json.NewEncoder(w).Encode(containers)
	case strings.HasSuffix(r.URL.Path, "/containers/"+id+"/json"):
		_ = json.NewEncoder(w).Encode(map[string]any{
			"Id": id, "Name": "/meshery-meshery-1",
			"State":  map[string]any{"Status": state, "Running": d.running},
			"Config": map[string]any{"Labels": labels},
		})
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/containers/"+id+"/stop"):
		d.calls = append(d.calls, "stop")
		if d.failStop {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"message":"cannot stop container"}`))
			return
		}
		d.running = false
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/containers/"+id):
		d.calls = append(d.calls, "remove")
		d.exists = false
		w.WriteHeader(http.StatusNoContent)
	case strings.HasSuffix(r.URL.Path, "/networks"):
		_, _ = w.Write([]byte("[]"))
	default:
		_, _ = w.Write([]byte("{}"))
	}
}

// setupDockerDelete makes system delete run without a prompt on the Docker
// platform, against the given daemon.
func setupDockerDelete(t *testing.T, daemon http.Handler) {
	t.Helper()
	server := httptest.NewServer(daemon)
	t.Cleanup(server.Close)
	t.Setenv("DOCKER_HOST", strings.Replace(server.URL, "http://", "tcp://", 1))
	t.Setenv("DOCKER_CONFIG", t.TempDir())
	t.Setenv("DOCKER_CONTEXT", "")
	t.Setenv("DOCKER_TLS_VERIFY", "")

	oldCurrentContext, oldContexts := viper.Get("current-context"), viper.Get("contexts")
	oldFolder, oldComposeFile := utils.MesheryFolder, utils.DockerComposeFile
	oldSilent, oldTemp, oldLogger := utils.SilentFlag, tempContext, utils.Log
	t.Cleanup(func() {
		viper.Set("current-context", oldCurrentContext)
		viper.Set("contexts", oldContexts)
		utils.MesheryFolder, utils.DockerComposeFile = oldFolder, oldComposeFile
		utils.SilentFlag, tempContext, utils.Log = oldSilent, oldTemp, oldLogger
	})
	viper.Set("current-context", "test")
	viper.Set("contexts", map[string]any{"test": map[string]string{"platform": platformDocker}})
	utils.MesheryFolder = t.TempDir()
	utils.DockerComposeFile = filepath.Join(utils.MesheryFolder, "meshery.yaml")
	require.NoError(t, os.WriteFile(utils.DockerComposeFile, []byte(composeFor("stable-latest")), 0o600))
	utils.SilentFlag, tempContext = true, ""
	utils.SetupMeshkitLoggerTesting(t, false)
}

func TestDeleteRemovesContainers(t *testing.T) {
	tests := []struct {
		name      string
		daemon    *fakeComposeDaemon
		wantCalls []string
	}{
		{name: "running container", daemon: &fakeComposeDaemon{exists: true, running: true}, wantCalls: []string{"stop", "remove"}},
		{name: "stopped container", daemon: &fakeComposeDaemon{exists: true}, wantCalls: []string{"stop", "remove"}},
		{name: "no container", daemon: &fakeComposeDaemon{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setupDockerDelete(t, tt.daemon)

			require.NoError(t, deleteCmd.RunE(deleteCmd, nil))
			assert.False(t, tt.daemon.exists, "the Meshery container is still there")
			assert.Equal(t, tt.wantCalls, tt.daemon.calls)
		})
	}
}

func TestDeleteReportsStopFailure(t *testing.T) {
	daemon := &fakeComposeDaemon{exists: true, running: true, failStop: true}
	setupDockerDelete(t, daemon)

	err := deleteContainers()

	require.ErrorContains(t, err, "cannot stop container")
	assert.Equal(t, utils.ErrDockerComposeStopCode, meshkiterrors.GetCode(err))
	assert.Equal(t, []string{"stop"}, daemon.calls)
}
