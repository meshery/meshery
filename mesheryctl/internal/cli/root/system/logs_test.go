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
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	apiCorev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

func TestIsPodRequired(t *testing.T) {
	type args struct {
		requiredPods []string
		pod          string
	}
	tests := []struct {
		name string
		args args
		want bool
	}{
		{
			name: "Pod '" + "test'" + " is required",
			args: args{
				requiredPods: []string{"test", "test1", "test2"},
				pod:          "test",
			},
			want: true,
		},
		{
			name: "Pod '" + "test'" + " is not required",
			args: args{
				requiredPods: []string{"test1", "test2"},
				pod:          "test",
			},
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsPodRequired(tt.args.requiredPods, tt.args.pod); got != tt.want {
				t.Fatalf("IsPodRequired() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestFormatLogSource(t *testing.T) {
	got := formatLogSource("meshery-server-abc", "meshery")
	want := "meshery-server-abc/meshery"
	if got != want {
		t.Fatalf("formatLogSource() = %q, want %q", got, want)
	}
}

// newLogsTestClient returns a clientset whose requests are served by handler.
func newLogsTestClient(t *testing.T, handler http.HandlerFunc) kubernetes.Interface {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client, err := kubernetes.NewForConfig(&rest.Config{Host: server.URL})
	if err != nil {
		t.Fatalf("failed to create clientset: %v", err)
	}
	return client
}

func TestStreamPodLogs(t *testing.T) {
	const wantPath = "/api/v1/namespaces/meshery/pods/meshery-abc/log"

	tests := []struct {
		name     string
		status   int
		body     string
		wantErr  bool
		wantBody string
	}{
		{name: "returns the pod log stream", status: http.StatusOK, body: "line1\nline2\n", wantBody: "line1\nline2\n"},
		{name: "returns the error of a failed request", status: http.StatusInternalServerError, body: "boom", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := newLogsTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != wantPath {
					t.Errorf("request path = %q, want %q", r.URL.Path, wantPath)
				}
				if got := r.URL.Query().Get("container"); got != "server" {
					t.Errorf("container = %q, want %q", got, "server")
				}
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.body)
			})

			logs, err := streamPodLogs(context.Background(), client, "meshery", "meshery-abc", &apiCorev1.PodLogOptions{Container: "server"})
			if tt.wantErr {
				if err == nil {
					_ = logs.Close()
					t.Fatal("streamPodLogs() error = nil, want an error")
				}
				return
			}
			if err != nil {
				t.Fatalf("streamPodLogs() error = %v", err)
			}
			defer func() { _ = logs.Close() }()
			got, err := io.ReadAll(logs)
			if err != nil {
				t.Fatalf("reading stream: %v", err)
			}
			if string(got) != tt.wantBody {
				t.Fatalf("stream = %q, want %q", got, tt.wantBody)
			}
		})
	}
}

func TestStreamPodLogsCancelledContext(t *testing.T) {
	var requested atomic.Bool
	client := newLogsTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		requested.Store(true)
	})

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	logs, err := streamPodLogs(ctx, client, "meshery", "meshery-abc", &apiCorev1.PodLogOptions{})
	if err == nil {
		_ = logs.Close()
		t.Fatal("streamPodLogs() error = nil, want context.Canceled")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("streamPodLogs() error = %v, want context.Canceled", err)
	}
	if requested.Load() {
		t.Fatal("request reached the server despite a cancelled context")
	}
}

// TestStreamPodLogsCancelPropagates follows a stream that never ends on its
// own, and checks that cancelling the caller's context reaches the API server
// request and ends printLogStream with context.Canceled.
func TestStreamPodLogsCancelPropagates(t *testing.T) {
	buf := utils.SetupMeshkitLoggerTesting(t, false)

	serverSawCancel := make(chan struct{})
	release := make(chan struct{})
	client := newLogsTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("follow"); got != "true" {
			t.Errorf("follow = %q, want %q", got, "true")
		}
		_, _ = io.WriteString(w, "first line\n")
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
			close(serverSawCancel)
		case <-release:
		}
	})
	// Free the handler even if cancellation never reaches it, so the server's
	// Close, which waits for in-flight requests, cannot hang the test. Cleanups
	// run last-in first-out, so this runs before the server shuts down.
	t.Cleanup(func() { close(release) })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	logs, err := streamPodLogs(ctx, client, "meshery", "meshery-abc", &apiCorev1.PodLogOptions{Follow: true})
	if err != nil {
		t.Fatalf("streamPodLogs() error = %v", err)
	}
	defer func() { _ = logs.Close() }()

	// Cancel only once the first line has been read, so the cancel lands
	// while printLogStream is blocked reading a live stream.
	firstLine := make(chan struct{})
	streamErr := make(chan error, 1)
	go func() {
		streamErr <- printLogStream(&notifyingReader{r: logs, onData: func() { close(firstLine) }}, "meshery-abc")
	}()

	select {
	case <-firstLine:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the first log line")
	}
	cancel()
	select {
	case <-serverSawCancel:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the server to see the cancellation")
	}
	select {
	case err = <-streamErr:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for printLogStream to return")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("printLogStream() error = %v, want context.Canceled", err)
	}
	if got := buf.String(); !strings.Contains(got, "meshery-abc\t|\tfirst line") {
		t.Fatalf("expected the streamed line in the output, got %q", got)
	}
}

// notifyingReader calls onData once, after the first read that returns data.
type notifyingReader struct {
	r      io.Reader
	onData func()
	called bool
}

func (n *notifyingReader) Read(p []byte) (int, error) {
	num, err := n.r.Read(p)
	if num > 0 && !n.called {
		n.called = true
		n.onData()
	}
	return num, err
}
