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
	"errors"
	"fmt"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkitutils "github.com/meshery/meshkit/utils"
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

type fakePsOutputClient struct {
	output string
	err    error
	ctx    context.Context
	file   string
	calls  int
}

func (f *fakePsOutputClient) GetPsOutput(ctx context.Context, composefile string) (string, error) {
	f.calls++
	f.ctx = ctx
	f.file = composefile
	return f.output, f.err
}

func stubPsOutputClient(t *testing.T, client psOutputClient, err error) {
	t.Helper()
	original := newPsOutputClient
	newPsOutputClient = func() (psOutputClient, error) { return client, err }
	t.Cleanup(func() { newPsOutputClient = original })
}

type statusCtxKey struct{}

// TestDockerPsOutputUsesCommandContext validates that the context of the command
// reaches the compose client, so that canceling the command stops the request.
func TestDockerPsOutputUsesCommandContext(t *testing.T) {
	ctx := context.WithValue(context.Background(), statusCtxKey{}, "command")
	client := &fakePsOutputClient{output: "meshery-meshery-1 running"}
	stubPsOutputClient(t, client, nil)

	got, err := dockerPsOutput(ctx)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	if got != client.output {
		t.Errorf("dockerPsOutput() = %q, want %q", got, client.output)
	}
	if client.calls != 1 {
		t.Fatalf("GetPsOutput called %d times, want 1", client.calls)
	}
	if client.ctx != ctx {
		t.Error("GetPsOutput did not get the context of the command")
	}
	if client.file != utils.DockerComposeFile {
		t.Errorf("GetPsOutput compose file = %q, want %q", client.file, utils.DockerComposeFile)
	}
}

func TestDockerPsOutputKeepsCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	client := &fakePsOutputClient{err: context.Canceled}
	stubPsOutputClient(t, client, nil)

	_, err := dockerPsOutput(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got: %v", err)
	}
	if client.ctx == nil || client.ctx.Err() == nil {
		t.Error("GetPsOutput did not get the canceled context")
	}
}

func TestDockerPsOutputWithoutContext(t *testing.T) {
	client := &fakePsOutputClient{}
	stubPsOutputClient(t, client, nil)

	// A command that was run without a context has a nil one.
	var ctx context.Context
	if _, err := dockerPsOutput(ctx); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	if client.ctx == nil {
		t.Error("GetPsOutput got a nil context")
	}
}

func TestDockerPsOutputErrors(t *testing.T) {
	createErr := errors.New("cannot reach docker")
	psErr := errors.New("ps failed")

	tests := []struct {
		name      string
		newClient error
		psErr     error
		want      error
	}{
		{name: "client cannot be created", newClient: createErr, want: createErr},
		{name: "listing the containers fails", psErr: psErr, want: psErr},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var client psOutputClient
			if tt.newClient == nil {
				client = &fakePsOutputClient{err: tt.psErr}
			}
			stubPsOutputClient(t, client, tt.newClient)

			_, err := dockerPsOutput(context.Background())
			if !errors.Is(err, tt.want) {
				t.Fatalf("expected error caused by %v, got: %v", tt.want, err)
			}
		})
	}
}
