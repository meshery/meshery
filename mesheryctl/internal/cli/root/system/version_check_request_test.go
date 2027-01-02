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
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshkit/errors"
)

func stubReleases(t *testing.T) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `<a href="/meshery/meshery/releases/tag/v9.9.9">x</a>`)
	}))
	t.Cleanup(srv.Close)
	setReleaseLookup(t, srv.URL, 5*time.Second)
}

func TestVersionCheckRequestCanceledWithCommandContext(t *testing.T) {
	tests := []struct {
		name    string
		cmd     *cobra.Command
		wantErr string
	}{
		{name: "system check", cmd: checkCmd, wantErr: context.Canceled.Error()},
		{name: "system doctor", cmd: doctorCmd, wantErr: "issue(s)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			requestCanceled := make(chan bool, 1)
			mux := http.NewServeMux()
			mux.HandleFunc("/api/system/version", func(_ http.ResponseWriter, r *http.Request) {
				cancel()
				select {
				case <-r.Context().Done():
					requestCanceled <- true
				case <-time.After(3 * time.Second):
					requestCanceled <- false
				}
			})
			srv := httptest.NewServer(mux)
			t.Cleanup(srv.Close)
			stubReleases(t)

			dir := t.TempDir()
			t.Setenv("DOCKER_CONTEXT", "")
			t.Setenv("DOCKER_HOST", "tcp://127.0.0.1:1")
			configPath := filepath.Join(dir, "config.yaml")
			cfg := "contexts:\n  local:\n    endpoint: " + srv.URL + "\n    platform: docker\ncurrent-context: local\n"
			require.NoError(t, os.WriteFile(configPath, []byte(cfg), 0o600))

			oldDefault, oldCfg, oldPlatform, oldTemp := utils.DefaultConfigPath, utils.CfgFile, utils.PlatformFlag, tempContext
			oldFlags, oldFormat, oldFailure, oldCtx := systemCheckFlags, doctorOutputFormat, failure, tt.cmd.Context()
			t.Cleanup(func() {
				utils.DefaultConfigPath, utils.CfgFile, utils.PlatformFlag, tempContext = oldDefault, oldCfg, oldPlatform, oldTemp
				systemCheckFlags, doctorOutputFormat, failure = oldFlags, oldFormat, oldFailure
				tt.cmd.SetContext(oldCtx)
				viper.Reset()
			})
			utils.PlatformFlag, tempContext = "", ""
			systemCheckFlags, doctorOutputFormat = cmdSystemCheckFlags{}, "text"
			utils.SetupCustomContextEnv(t, configPath)
			logs := utils.SetupMeshkitLoggerTesting(t, false)
			tt.cmd.SetContext(ctx)

			err := tt.cmd.RunE(tt.cmd, nil)

			assert.ErrorContains(t, err, tt.wantErr)
			assert.NotContains(t, logs.String(), "try starting Meshery")
			select {
			case canceled := <-requestCanceled:
				assert.True(t, canceled, "the version request outlived the command context")
			case <-time.After(5 * time.Second):
				t.Fatal("the version request never reached the server")
			}
		})
	}
}

func TestVersionCheckRejectsOversizedResponse(t *testing.T) {
	utils.SetupMeshkitLoggerTesting(t, false)
	stubReleases(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"build":"v9.9.9"}`+strings.Repeat(" ", 1<<20))
	}))
	t.Cleanup(srv.Close)
	hc := &HealthChecker{
		Options: &HealthCheckOptions{},
		mctlCfg: &config.MesheryCtlConfig{
			Contexts:       map[string]config.Context{"test": {Endpoint: srv.URL}},
			CurrentContext: "test",
		},
	}

	err := hc.runMesheryVersionHealthChecks()

	assert.Equal(t, utils.ErrInvalidAPIResponseCode, errors.GetCode(err))
	assert.ErrorContains(t, err, "exceeds the maximum allowed size")
}

func TestVersionCheckAcceptsResponseAtSizeLimit(t *testing.T) {
	logs := utils.SetupMeshkitLoggerTesting(t, false)
	stubReleases(t)
	version := `{"build":"v9.9.9"}`
	body := strings.Repeat(" ", maxVersionResponseBytes-len(version)) + version
	require.Len(t, body, maxVersionResponseBytes)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, body)
	}))
	t.Cleanup(srv.Close)
	oldFailure := failure
	t.Cleanup(func() { failure = oldFailure })
	hc := &HealthChecker{
		Options: &HealthCheckOptions{PrintLogs: true},
		mctlCfg: &config.MesheryCtlConfig{
			Contexts:       map[string]config.Context{"test": {Endpoint: srv.URL}},
			CurrentContext: "test",
		},
	}

	err := hc.runMesheryVersionHealthChecks()

	assert.NoError(t, err)
	assert.Contains(t, logs.String(), "Meshery Server is up-to-date (stable-v9.9.9)")
}
