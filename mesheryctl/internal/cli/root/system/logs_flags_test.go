package system

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/spf13/pflag"
	apiCorev1 "k8s.io/api/core/v1"
)

// resetLogsFlags puts every flag of logsCmd back to its default, now and after
// the test, so that neither values nor "changed" marks leak between tests.
func resetLogsFlags(t *testing.T) {
	t.Helper()
	reset := func() {
		logsCmd.Flags().VisitAll(func(f *pflag.Flag) {
			if err := f.Value.Set(f.DefValue); err != nil {
				t.Errorf("resetting --%s: %v", f.Name, err)
			}
			f.Changed = false
		})
	}
	reset()
	t.Cleanup(reset)
}

func int64Ptr(n int64) *int64 { return &n }

// TestSystemLogsFlags parses real command lines and checks the options they
// produce for Docker and Kubernetes.
func TestSystemLogsFlags(t *testing.T) {
	tests := []struct {
		name        string
		args        []string
		wantArgs    []string
		wantCompose utils.LogsOptions
		wantPod     apiCorev1.PodLogOptions
	}{
		{name: "no flags"},
		{name: "tail -1 is all lines", args: []string{"--tail", "-1"}},
		{
			name:        "tail 0",
			args:        []string{"--tail", "0"},
			wantCompose: utils.LogsOptions{Tail: int64Ptr(0)},
			wantPod:     apiCorev1.PodLogOptions{TailLines: int64Ptr(0)},
		},
		{
			name:        "tail 100",
			args:        []string{"--tail", "100"},
			wantCompose: utils.LogsOptions{Tail: int64Ptr(100)},
			wantPod:     apiCorev1.PodLogOptions{TailLines: int64Ptr(100)},
		},
		{
			name:        "since 10m",
			args:        []string{"--since", "10m"},
			wantCompose: utils.LogsOptions{Since: 10 * time.Minute},
			wantPod:     apiCorev1.PodLogOptions{SinceSeconds: int64Ptr(600)},
		},
		{
			name:        "since 1h",
			args:        []string{"--since", "1h"},
			wantCompose: utils.LogsOptions{Since: time.Hour},
			wantPod:     apiCorev1.PodLogOptions{SinceSeconds: int64Ptr(3600)},
		},
		{
			name:        "since 500ms rounds up to a second",
			args:        []string{"--since", "500ms"},
			wantCompose: utils.LogsOptions{Since: 500 * time.Millisecond},
			wantPod:     apiCorev1.PodLogOptions{SinceSeconds: int64Ptr(1)},
		},
		{
			name:        "since 1500ms rounds up to two seconds",
			args:        []string{"--since", "1500ms"},
			wantCompose: utils.LogsOptions{Since: 1500 * time.Millisecond},
			wantPod:     apiCorev1.PodLogOptions{SinceSeconds: int64Ptr(2)},
		},
		{
			name:        "the longest since does not round up past what a duration can hold",
			args:        []string{"--since", "2562047h47m16.000000001s"},
			wantCompose: utils.LogsOptions{Since: 2562047*time.Hour + 47*time.Minute + 16*time.Second + 1},
			wantPod:     apiCorev1.PodLogOptions{SinceSeconds: int64Ptr(9223372036)},
		},
		{
			name:        "tail and since",
			args:        []string{"--tail", "100", "--since", "10m"},
			wantCompose: utils.LogsOptions{Tail: int64Ptr(100), Since: 10 * time.Minute},
			wantPod:     apiCorev1.PodLogOptions{TailLines: int64Ptr(100), SinceSeconds: int64Ptr(600)},
		},
		{
			name:        "tail, since, follow and a component",
			args:        []string{"--tail", "20", "--since", "10m", "--follow", "meshery"},
			wantArgs:    []string{"meshery"},
			wantCompose: utils.LogsOptions{Follow: true, Tail: int64Ptr(20), Since: 10 * time.Minute},
			wantPod:     apiCorev1.PodLogOptions{Follow: true, TailLines: int64Ptr(20), SinceSeconds: int64Ptr(600)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetLogsFlags(t)
			if err := logsCmd.ParseFlags(tt.args); err != nil {
				t.Fatalf("ParseFlags(%q) error = %v", tt.args, err)
			}
			if err := validateLogsFlags(systemLogsFlags, logsCmd.Flags().Changed("since")); err != nil {
				t.Fatalf("validateLogsFlags() error = %v", err)
			}
			if got := logsCmd.Flags().Args(); strings.Join(got, " ") != strings.Join(tt.wantArgs, " ") {
				t.Errorf("components = %q, want %q", got, tt.wantArgs)
			}
			if got := composeLogsOptions(systemLogsFlags); !reflect.DeepEqual(got, tt.wantCompose) {
				t.Errorf("composeLogsOptions() = %+v, want %+v", got, tt.wantCompose)
			}
			wantPod := tt.wantPod
			wantPod.Container = "server"
			if got := podLogOptions("server", systemLogsFlags); !reflect.DeepEqual(got, &wantPod) {
				t.Errorf("podLogOptions() = %+v, want %+v", got, &wantPod)
			}
		})
	}
}

// Invalid values must fail in flag parsing or in PreRunE before the health
// checks, which would report a missing Docker or cluster instead.
func TestSystemLogsRejectsInvalidFlags(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{name: "tail below -1", args: []string{"--tail", "-5"}, want: "Invalid value for --tail '-5': must be 0 or more, or -1 for all lines"},
		{name: "tail not a number", args: []string{"--tail", "abc"}, want: `invalid argument "abc" for "--tail" flag`},
		{name: "since 0s", args: []string{"--since", "0s"}, want: "Invalid value for --since '0s': must be a duration greater than 0"},
		{name: "since negative", args: []string{"--since", "-5m"}, want: "Invalid value for --since '-5m0s': must be a duration greater than 0"},
		{name: "since not a duration", args: []string{"--since", "abc"}, want: `invalid argument "abc" for "--since" flag`},
		{name: "valid tail does not hide an invalid since", args: []string{"--tail", "10", "--since", "0s"}, want: "Invalid value for --since '0s'"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetLogsFlags(t)
			origCtx := logsCmd.Context()
			t.Cleanup(func() { logsCmd.SetContext(origCtx) })
			logsCmd.SetContext(context.Background())
			mesheryctlflags.InitValidators(logsCmd)

			err := logsCmd.ParseFlags(tt.args)
			if err == nil {
				err = logsCmd.PreRunE(logsCmd, nil)
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

// TestSystemLogsSendsLimitsToKubernetes runs the command against a fake API
// server and checks the query of every container's log request.
func TestSystemLogsSendsLimitsToKubernetes(t *testing.T) {
	queries := make(chan url.Values, 2)
	setupK8sDashboardTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/apis/apps/v1/namespaces/meshery/deployments":
			_, _ = io.WriteString(w, `{"items":[{"metadata":{"name":"meshery"}}]}`)
		case "/api/v1/namespaces/meshery/pods":
			_, _ = io.WriteString(w, `{"items":[{"metadata":{"name":"meshery-0"},"spec":{"containers":[{"name":"server"},{"name":"sidecar"}]}}]}`)
		case "/api/v1/namespaces/meshery/pods/meshery-0/log":
			queries <- r.URL.Query()
		default:
			t.Errorf("unexpected request path %q", r.URL.Path)
			http.NotFound(w, r)
		}
	})
	origCtx := logsCmd.Context()
	t.Cleanup(func() { logsCmd.SetContext(origCtx) })
	logsCmd.SetContext(context.Background())

	tests := []struct {
		name string
		args []string
		want url.Values
	}{
		{name: "no flags", want: url.Values{}},
		{name: "tail and since", args: []string{"--tail", "100", "--since", "10m"}, want: url.Values{"tailLines": {"100"}, "sinceSeconds": {"600"}}},
		{name: "tail and follow", args: []string{"--tail", "0", "--follow"}, want: url.Values{"tailLines": {"0"}, "follow": {"true"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetLogsFlags(t)
			if err := logsCmd.ParseFlags(tt.args); err != nil {
				t.Fatal(err)
			}
			if err := logsCmd.RunE(logsCmd, nil); err != nil {
				t.Fatal(err)
			}
			containers := map[string]bool{}
			for range 2 {
				select {
				case got := <-queries:
					containers[got.Get("container")] = true
					got.Del("container")
					if !reflect.DeepEqual(got, tt.want) {
						t.Errorf("log request query = %v, want %v", got, tt.want)
					}
				default:
					t.Fatal("expected one log request per container")
				}
			}
			if !containers["server"] || !containers["sidecar"] {
				t.Errorf("logs requested for %v, want server and sidecar", containers)
			}
		})
	}
}
