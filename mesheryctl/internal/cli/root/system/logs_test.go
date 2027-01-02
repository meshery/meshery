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
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/logger"
	"github.com/sirupsen/logrus"
	apiCorev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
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
// The onClose functions run whenever a response body is closed.
func newLogsTestClient(t *testing.T, handler http.HandlerFunc, onClose ...func()) kubernetes.Interface {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client, err := kubernetes.NewForConfig(&rest.Config{
		Host: server.URL,
		WrapTransport: func(rt http.RoundTripper) http.RoundTripper {
			return &closeHookTransport{RoundTripper: rt, onClose: onClose}
		},
	})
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

// logBuffer is a buffer that the logger's two outputs can write to at the same time.
type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// captureLogs sends everything that the command logs, errors included, to the returned buffer.
func captureLogs(t *testing.T) *logBuffer {
	t.Helper()
	buf := &logBuffer{}
	log, err := logger.New("mesheryctl", logger.Options{Format: logger.TerminalLogFormat, LogLevel: int(logrus.InfoLevel), Output: buf})
	if err != nil {
		t.Fatal(err)
	}
	old := utils.Log
	utils.Log = log
	t.Cleanup(func() { utils.Log = old })
	return buf
}

// The --tail and --since limits reach the server for every container.
func TestPrintPodLogsLimits(t *testing.T) {
	var got []string
	client := newLogsTestClient(t, func(_ http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		got = append(got, fmt.Sprintf("%s tail=%s since=%s", q.Get("container"), q.Get("tailLines"), q.Get("sinceSeconds")))
	})
	captureLogs(t)
	pod := apiCorev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "server"},
		Spec:       apiCorev1.PodSpec{Containers: []apiCorev1.Container{{Name: "first"}, {Name: "second"}}},
	}
	flags := cmdSystemLogsFlags{Tail: 5, Since: 10 * time.Minute}
	if err := printPodLogs(context.Background(), client, []apiCorev1.Pod{pod}, flags); err != nil {
		t.Fatalf("printPodLogs() error = %v", err)
	}
	want := []string{"first tail=5 since=600", "second tail=5 since=600"}
	if strings.Join(got, ", ") != strings.Join(want, ", ") {
		t.Errorf("requests = %q, want %q", got, want)
	}
}

func TestPrintPodLogs(t *testing.T) {
	logsPod := func(name string, containers ...string) apiCorev1.Pod {
		pod := apiCorev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: name}}
		for _, c := range containers {
			pod.Spec.Containers = append(pod.Spec.Containers, apiCorev1.Container{Name: c})
		}
		return pod
	}
	// The API server refuses the logs of every container whose name starts with "waiting".
	client := newLogsTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		container := r.URL.Query().Get("container")
		if strings.HasPrefix(container, "waiting") {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"BadRequest","code":400,"message":"container \"`+container+`\" is waiting to start"}`)
			return
		}
		_, _ = io.WriteString(w, "hello from "+container+"\n")
	})

	tests := []struct {
		name    string
		pods    []apiCorev1.Pod
		want    []string
		wantErr string
	}{
		{
			name:    "a waiting pod does not hide the pods after it",
			pods:    []apiCorev1.Pod{logsPod("broker", "nats"), logsPod("adapter", "waiting-adapter"), logsPod("server", "meshery")},
			want:    []string{"broker/nats\t|\thello from nats", "server/meshery\t|\thello from meshery", `adapter/waiting-adapter: container "waiting-adapter" is waiting to start`},
			wantErr: "adapter/waiting-adapter",
		},
		{
			name:    "a waiting container does not hide the others in its pod",
			pods:    []apiCorev1.Pod{logsPod("server", "waiting-sidecar", "meshery")},
			want:    []string{"server/meshery\t|\thello from meshery", `server/waiting-sidecar: container "waiting-sidecar" is waiting to start`},
			wantErr: "server/waiting-sidecar",
		},
		{
			name:    "every container that cannot be read is named",
			pods:    []apiCorev1.Pod{logsPod("server", "waiting-a", "waiting-b")},
			want:    []string{`server/waiting-a: container "waiting-a" is waiting to start`, `server/waiting-b: container "waiting-b" is waiting to start`},
			wantErr: "server/waiting-a",
		},
		{name: "all logs can be read", pods: []apiCorev1.Pod{logsPod("server", "meshery")}, want: []string{"server/meshery\t|\thello from meshery"}},
		{name: "no pods"},
	}
	for _, tt := range tests {
		for _, follow := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, follow=%t", tt.name, follow), func(t *testing.T) {
				buf := captureLogs(t)
				err := printPodLogs(context.Background(), client, tt.pods, cmdSystemLogsFlags{Follow: follow, Tail: allLogLines})
				if (err != nil) != (tt.wantErr != "") {
					t.Fatalf("printPodLogs() error = %v, want an error about %q", err, tt.wantErr)
				}
				if err != nil && (meshkiterrors.GetCode(err) != ErrLogStreamOpenSummaryCode || !strings.Contains(errors.Unwrap(err).Error(), tt.wantErr)) {
					t.Errorf("error = %v with code %q, want code %q about %q", err, meshkiterrors.GetCode(err), ErrLogStreamOpenSummaryCode, tt.wantErr)
				}
				for _, want := range tt.want {
					if !strings.Contains(buf.String(), want) {
						t.Errorf("output = %q, want it to contain %q", buf.String(), want)
					}
				}
			})
		}
	}
}

// A read error ends the command, but the containers that failed to open before it are still reported.
func TestPrintPodLogsReadError(t *testing.T) {
	buf := captureLogs(t)
	client := newLogsTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("container") == "refused" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		// Promise more than is sent, so that reading the body fails.
		w.Header().Set("Content-Length", "100")
		_, _ = io.WriteString(w, "hello\n")
	})

	pod := apiCorev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "server"},
		Spec:       apiCorev1.PodSpec{Containers: []apiCorev1.Container{{Name: "refused"}, {Name: "broken"}}},
	}
	if err := printPodLogs(context.Background(), client, []apiCorev1.Pod{pod}, cmdSystemLogsFlags{Tail: allLogLines}); err == nil {
		t.Fatal("printPodLogs() error = nil, want a read error")
	} else if code := meshkiterrors.GetCode(err); code != ErrLogStreamReadCode {
		t.Errorf("error code = %q, want %q", code, ErrLogStreamReadCode)
	}
	if !strings.Contains(buf.String(), "server/refused: ") {
		t.Errorf("output = %q, want it to report the refused container", buf.String())
	}
}

// Cancelling the command while the pods are being opened ends it, even when some
// logs were already printed; the remaining pods are not reported as failed, and
// streams that are already followed are closed first.
func TestPrintPodLogsCancelledContext(t *testing.T) {
	for _, follow := range []bool{false, true} {
		t.Run(fmt.Sprintf("follow=%t", follow), func(t *testing.T) {
			buf := captureLogs(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			// Closing the first stream is slow, so returning without waiting for it shows.
			var firstClosed atomic.Bool
			onClose := func() {
				time.Sleep(100 * time.Millisecond)
				firstClosed.Store(true)
			}
			client := newLogsTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("container") == "second" {
					cancel()
					<-r.Context().Done()
					return
				}
				_, _ = io.WriteString(w, "hello\n")
				if follow {
					w.(http.Flusher).Flush()
					<-r.Context().Done()
				}
			}, onClose)

			pod := apiCorev1.Pod{
				ObjectMeta: metav1.ObjectMeta{Name: "server"},
				Spec:       apiCorev1.PodSpec{Containers: []apiCorev1.Container{{Name: "first"}, {Name: "second"}}},
			}
			if err := printPodLogs(ctx, client, []apiCorev1.Pod{pod}, cmdSystemLogsFlags{Follow: follow, Tail: allLogLines}); err != nil {
				t.Fatalf("printPodLogs() error = %v, want nil for a cancelled command", err)
			}
			if !firstClosed.Load() {
				t.Error("printPodLogs() returned before the first container's stream was closed")
			}
			if strings.Contains(buf.String(), "server/second") {
				t.Errorf("a cancelled command reported a container: %q", buf.String())
			}
		})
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

// closeHookTransport runs onClose whenever a response body is closed.
type closeHookTransport struct {
	http.RoundTripper
	onClose []func()
}

func (c *closeHookTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := c.RoundTripper.RoundTrip(req)
	if err == nil {
		resp.Body = &closeHookBody{ReadCloser: resp.Body, onClose: c.onClose}
	}
	return resp, err
}

type closeHookBody struct {
	io.ReadCloser
	onClose []func()
}

func (b *closeHookBody) Close() error {
	for _, f := range b.onClose {
		f()
	}
	return b.ReadCloser.Close()
}
