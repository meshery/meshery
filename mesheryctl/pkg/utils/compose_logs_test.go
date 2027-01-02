package utils

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/docker/compose/v2/pkg/api"
)

// logsRecorder stubs the compose service and only records the options Logs receives.
type logsRecorder struct {
	api.Compose
	called  bool
	project string
	options api.LogOptions
}

func (r *logsRecorder) Logs(_ context.Context, projectName string, _ api.LogConsumer, options api.LogOptions) error {
	r.called = true
	r.project = projectName
	r.options = options
	return nil
}

func TestComposeClientLogsPassesFollow(t *testing.T) {
	composeFile := filepath.Join(t.TempDir(), "docker-compose.yaml")
	content := "services:\n  meshery:\n    image: meshery/meshery:stable\n"
	if err := os.WriteFile(composeFile, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, follow := range []bool{false, true} {
		recorder := &logsRecorder{}
		client := &ComposeClient{service: recorder}

		if err := client.Logs(context.Background(), composeFile, LogsOptions{Follow: follow}, io.Discard); err != nil {
			t.Fatalf("Logs(follow=%v) returned error: %v", follow, err)
		}
		if recorder.options.Follow != follow {
			t.Errorf("Logs(follow=%v) sent Follow=%v to compose", follow, recorder.options.Follow)
		}
		if recorder.project != "meshery" {
			t.Errorf("Logs used project %q, want %q", recorder.project, "meshery")
		}
	}
}

// writeTestComposeFile writes a compose file with the meshery and meshery-istio
// services.
func writeTestComposeFile(t *testing.T) string {
	t.Helper()
	composeFile := filepath.Join(t.TempDir(), "docker-compose.yaml")
	content := "services:\n  meshery:\n    image: meshery/meshery:stable\n  meshery-istio:\n    image: meshery/meshery-istio:stable\n"
	if err := os.WriteFile(composeFile, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return composeFile
}

// TestComposeClientLogsPassesServices verifies that only the requested
// services' logs are asked for, and that no services means all of them.
func TestComposeClientLogsPassesServices(t *testing.T) {
	composeFile := writeTestComposeFile(t)

	tests := []struct {
		name     string
		services []string
	}{
		{name: "no services means every service", services: nil},
		{name: "one service", services: []string{"meshery-istio"}},
		{name: "several services", services: []string{"meshery", "meshery-istio"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder := &logsRecorder{}
			client := &ComposeClient{service: recorder}

			if err := client.Logs(context.Background(), composeFile, LogsOptions{}, io.Discard, tt.services...); err != nil {
				t.Fatalf("Logs returned error: %v", err)
			}
			if !reflect.DeepEqual(recorder.options.Services, tt.services) {
				t.Errorf("Logs sent services %v to compose, want %v", recorder.options.Services, tt.services)
			}
		})
	}
}

// TestComposeClientLogsRejectsUnknownService verifies that a service that isn't
// in the deployment fails instead of printing every service's logs.
func TestComposeClientLogsRejectsUnknownService(t *testing.T) {
	composeFile := writeTestComposeFile(t)
	recorder := &logsRecorder{}
	client := &ComposeClient{service: recorder}

	err := client.Logs(context.Background(), composeFile, LogsOptions{}, io.Discard, "meshery-linkerd")
	if err == nil {
		t.Fatal("expected an unknown service to be rejected")
	}
	if !strings.Contains(err.Error(), "meshery-linkerd") {
		t.Errorf("expected the error to name the service, got %q", err.Error())
	}
	if recorder.called {
		t.Error("expected no logs to be requested for an unknown service")
	}
}

// TestComposeClientLogsPassesLimits verifies that Tail and Since reach compose,
// and that leaving them out sends the same options as before they existed.
func TestComposeClientLogsPassesLimits(t *testing.T) {
	composeFile := writeTestComposeFile(t)
	tail := func(n int64) *int64 { return &n }

	tests := []struct {
		name     string
		opts     LogsOptions
		services []string
		want     api.LogOptions
	}{
		{name: "no limits", opts: LogsOptions{}, want: api.LogOptions{}},
		{name: "tail 0 is sent, not dropped", opts: LogsOptions{Tail: tail(0)}, want: api.LogOptions{Tail: "0"}},
		{name: "tail", opts: LogsOptions{Tail: tail(100)}, want: api.LogOptions{Tail: "100"}},
		{name: "since", opts: LogsOptions{Since: 10 * time.Minute}, want: api.LogOptions{Since: "10m0s"}},
		{name: "since over an hour", opts: LogsOptions{Since: 90 * time.Minute}, want: api.LogOptions{Since: "1h30m0s"}},
		{name: "since below a second", opts: LogsOptions{Since: 500 * time.Millisecond}, want: api.LogOptions{Since: "500ms"}},
		{
			name:     "tail, since, follow and a service",
			opts:     LogsOptions{Follow: true, Tail: tail(20), Since: time.Hour},
			services: []string{"meshery"},
			want:     api.LogOptions{Follow: true, Tail: "20", Since: "1h0m0s", Services: []string{"meshery"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder := &logsRecorder{}
			client := &ComposeClient{service: recorder}
			if err := client.Logs(context.Background(), composeFile, tt.opts, io.Discard, tt.services...); err != nil {
				t.Fatalf("Logs returned error: %v", err)
			}
			if !reflect.DeepEqual(recorder.options, tt.want) {
				t.Errorf("Logs sent %+v to compose, want %+v", recorder.options, tt.want)
			}
		})
	}
}
