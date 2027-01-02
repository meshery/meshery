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
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkitutils "github.com/meshery/meshkit/utils"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

// TestStatusCmdArgs validates that system status rejects unexpected positional arguments
// with a structured utils.ErrInvalidArgument and usage guidance.
func TestStatusCmdArgs(t *testing.T) {
	expectedUsage := "Usage: mesheryctl system status [flags]\nRun 'mesheryctl system status --help' to see detailed help message"
	expectedErr := utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", expectedUsage))

	tests := []struct {
		name      string
		args      []string
		wantError error
	}{
		{
			name:      "valid with no positional arguments",
			args:      []string{},
			wantError: nil,
		},
		{
			name:      "invalid with unexpected positional argument",
			args:      []string{"unexpected-arg"},
			wantError: expectedErr,
		},
		{
			name:      "invalid with multiple unexpected positional arguments",
			args:      []string{"arg1", "arg2"},
			wantError: expectedErr,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := statusCmd.Args(statusCmd, tt.args)
			if tt.wantError == nil {
				if err != nil {
					t.Fatalf("expected no error, got: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected error, got nil")
			}
			utils.AssertMeshkitErrorsEqual(t, tt.wantError, err)
		})
	}
}

// TestStatusCmdFlags verifies that the --verbose flag is registered correctly
// on statusCmd and is unaffected by argument validation.
func TestStatusCmdFlags(t *testing.T) {
	flag := statusCmd.Flags().Lookup("verbose")
	if flag == nil {
		t.Fatal("expected 'verbose' flag to be registered on statusCmd, got nil")
	}
	if flag.Value.Type() != "bool" {
		t.Errorf("expected 'verbose' flag to be boolean type, got %s", flag.Value.Type())
	}
}

func TestResolveDisplayEndpoint(t *testing.T) {
	const configured = "http://localhost:9081"

	tests := []struct {
		name     string
		endpoint *meshkitutils.Endpoint
		want     string
	}{
		{
			name:     "nil endpoint falls back to configured",
			endpoint: nil,
			want:     configured,
		},
		{
			name:     "nil external endpoint falls back to configured",
			endpoint: &meshkitutils.Endpoint{Internal: &meshkitutils.HostPort{Address: "10.0.0.1", Port: 9081}},
			want:     configured,
		},
		{
			name:     "empty external address falls back to configured",
			endpoint: &meshkitutils.Endpoint{External: &meshkitutils.HostPort{Address: "", Port: 9081}},
			want:     configured,
		},
		{
			name:     "localhost external address falls back to configured",
			endpoint: &meshkitutils.Endpoint{External: &meshkitutils.HostPort{Address: "localhost", Port: 9081}},
			want:     configured,
		},
		{
			name:     "ipv4 loopback external address falls back to configured",
			endpoint: &meshkitutils.Endpoint{External: &meshkitutils.HostPort{Address: "127.0.0.1", Port: 30081}},
			want:     configured,
		},
		{
			name:     "ipv6 loopback external address falls back to configured",
			endpoint: &meshkitutils.Endpoint{External: &meshkitutils.HostPort{Address: "::1", Port: 30081}},
			want:     configured,
		},
		{
			// The fallback covers the whole 127.0.0.0/8 loopback range, not only 127.0.0.1.
			name:     "another 127.0.0.0/8 loopback external address falls back to configured",
			endpoint: &meshkitutils.Endpoint{External: &meshkitutils.HostPort{Address: "127.0.0.2", Port: 30081}},
			want:     configured,
		},
		{
			// isLoopbackHost compares localhost case-insensitively.
			name:     "uppercase localhost external address falls back to configured",
			endpoint: &meshkitutils.Endpoint{External: &meshkitutils.HostPort{Address: "LOCALHOST", Port: 30081}},
			want:     configured,
		},
		{
			name:     "zero external port falls back to configured",
			endpoint: &meshkitutils.Endpoint{External: &meshkitutils.HostPort{Address: "203.0.113.10", Port: 0}},
			want:     configured,
		},
		{
			name:     "negative external port falls back to configured",
			endpoint: &meshkitutils.Endpoint{External: &meshkitutils.HostPort{Address: "203.0.113.10", Port: -1}},
			want:     configured,
		},
		{
			name:     "IPv4 external endpoint formatted cleanly",
			endpoint: &meshkitutils.Endpoint{External: &meshkitutils.HostPort{Address: "203.0.113.10", Port: 9081}},
			want:     "http://203.0.113.10:9081",
		},
		{
			name:     "unbracketed IPv6 external endpoint is bracketed",
			endpoint: &meshkitutils.Endpoint{External: &meshkitutils.HostPort{Address: "2001:db8::1", Port: 9081}},
			want:     "http://[2001:db8::1]:9081",
		},
		{
			name:     "already bracketed IPv6 external endpoint is not double-bracketed",
			endpoint: &meshkitutils.Endpoint{External: &meshkitutils.HostPort{Address: "[::1]", Port: 30081}},
			want:     "http://[::1]:30081",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := resolveDisplayEndpoint(configured, tt.endpoint); got != tt.want {
				t.Errorf("resolveDisplayEndpoint() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestStatusDockerUsesCommandContext(t *testing.T) {
	const containerListBody = `[{"Id":"0123456789abcdef0123456789abcdef","Names":["/meshery-meshery-1"],"Image":"meshery/meshery:stable-latest","Command":"meshery-server","Created":1700000000,"State":"running","Labels":{"com.docker.compose.project":"meshery","com.docker.compose.service":"meshery"}}]`
	const containerInspectBody = `{"Id":"0123456789abcdef0123456789abcdef","Name":"/meshery-meshery-1","State":{"Status":"running"}}`

	tests := []struct {
		name              string
		extensionFallback bool
		cancelInFlight    bool
	}{
		{
			name: "compose ps succeeds",
		},
		{
			name:           "compose ps cancels with command context",
			cancelInFlight: true,
		},
		{
			name:              "extension fallback ContainerList cancels with command context",
			extensionFallback: true,
			cancelInFlight:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			isolateComposeGlobals(t)
			composeFile := utils.DockerComposeFile
			cfgFile, defaultConfigPath := utils.CfgFile, utils.DefaultConfigPath
			prevContext, meshconfig := tempContext, utils.ViperMeshconfig
			prevVerbose, prevCmdCtx := systemStatusFlags.Verbose, statusCmd.Context()
			t.Cleanup(func() {
				utils.DockerComposeFile = composeFile
				utils.CfgFile, utils.DefaultConfigPath = cfgFile, defaultConfigPath
				tempContext, utils.ViperMeshconfig = prevContext, meshconfig
				systemStatusFlags.Verbose = prevVerbose
				statusCmd.SetContext(prevCmdCtx)
				viper.Reset()
			})

			configPath := utils.CopyMeshconfigFixture(t, filepath.Join("testdata", "update", "docker.yaml"))
			utils.SetupCustomContextEnv(t, configPath)
			logBuf := utils.SetupMeshkitLoggerTesting(t, false)
			utils.DockerComposeFile = filepath.Join(t.TempDir(), "meshery.yaml")
			require.NoError(t, os.WriteFile(utils.DockerComposeFile, []byte(composeFor("stable-latest")), 0o600))
			tempContext = "latest"
			systemStatusFlags.Verbose = false

			var (
				listCalls   atomic.Int32
				seenOnce    sync.Once
				cancelOnce  sync.Once
				releaseOnce sync.Once
			)
			requestSeen := make(chan struct{})
			serverCanceled := make(chan struct{})
			release := make(chan struct{})

			daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Api-Version", "1.47")
				w.Header().Set("Ostype", "linux")
				w.Header().Set("Content-Type", "application/json")
				if !strings.HasSuffix(r.URL.Path, "/containers/json") {
					if strings.Contains(r.URL.Path, "/containers/") && strings.HasSuffix(r.URL.Path, "/json") {
						_, _ = w.Write([]byte(containerInspectBody))
						return
					}
					_, _ = w.Write([]byte(`{}`))
					return
				}

				if tt.extensionFallback {
					var filters map[string]map[string]bool
					if err := json.Unmarshal([]byte(r.URL.Query().Get("filters")), &filters); err != nil ||
						!filters["name"]["meshery"] ||
						!filters["label"]["com.docker.compose.project"] {
						_, _ = w.Write([]byte(`[]`))
						return
					}
				}

				call := listCalls.Add(1)
				if tt.cancelInFlight && call == 2 {
					seenOnce.Do(func() { close(requestSeen) })
					select {
					case <-r.Context().Done():
						cancelOnce.Do(func() { close(serverCanceled) })
						return
					case <-release:
						_, _ = w.Write([]byte(containerListBody))
						return
					}
				}

				_, _ = w.Write([]byte(containerListBody))
			}))
			t.Cleanup(daemon.Close)
			t.Cleanup(func() {
				releaseOnce.Do(func() { close(release) })
			})
			t.Setenv("DOCKER_HOST", strings.Replace(daemon.URL, "http://", "tcp://", 1))
			t.Setenv("DOCKER_CONFIG", t.TempDir())
			t.Setenv("DOCKER_CONTEXT", "")

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			statusCmd.SetContext(ctx)

			if !tt.cancelInFlight {
				err := statusCmd.RunE(statusCmd, nil)
				require.NoError(t, err)
				require.Equal(t, int32(2), listCalls.Load())
				require.Contains(t, logBuf.String(), "meshery-meshery-1")
				require.Contains(t, logBuf.String(), "Meshery endpoint is http://localhost:9081")
				return
			}

			errCh := make(chan error, 1)
			go func() {
				errCh <- statusCmd.RunE(statusCmd, nil)
			}()

			select {
			case <-requestSeen:
			case err := <-errCh:
				t.Fatalf("statusCmd.RunE returned before second container list request: %v", err)
			case <-time.After(5 * time.Second):
				t.Fatal("timed out waiting for second container list request")
			}

			cancel()

			var err error
			select {
			case err = <-errCh:
			case <-time.After(5 * time.Second):
				releaseOnce.Do(func() { close(release) })
				runErr := <-errCh
				t.Fatalf("statusCmd.RunE did not stop when command context was canceled (err after release: %v)", runErr)
			}

			select {
			case <-serverCanceled:
			case <-time.After(5 * time.Second):
				t.Fatal("expected Docker API request context to be canceled")
			}

			require.True(t, errors.Is(err, context.Canceled), "expected context.Canceled, got: %v", err)
			require.Contains(t, err.Error(), "failed to get Meshery status")
		})
	}
}
