package system

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

func TestPrintLogStreamPreservesLinesAcrossReads(t *testing.T) {
	b := utils.SetupMeshkitLoggerTesting(t, false)
	reader := io.MultiReader(strings.NewReader("hello "), strings.NewReader("world\nlast"))
	if err := printLogStream(reader, "pod"); err != nil {
		t.Fatal(err)
	}
	if got, want := b.String(), "pod\t|\thello world\npod\t|\tlast\n"; got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestSystemLogsPrintsOnlyLinesFromThePod(t *testing.T) {
	setupK8sDashboardTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/apis/apps/v1/namespaces/meshery/deployments":
			_, _ = io.WriteString(w, `{"items":[{"metadata":{"name":"meshery"}}]}`)
		case "/api/v1/namespaces/meshery/pods":
			_, _ = io.WriteString(w, `{"items":[
				{"metadata":{"name":"meshery-0"},"spec":{"containers":[{"name":"server"}]}},
				{"metadata":{"name":"broker-0"},"spec":{"containers":[{"name":"nats"}]}}]}`)
		case "/api/v1/namespaces/meshery/pods/meshery-0/log":
			_, _ = io.WriteString(w, "first\n\nlast\n")
		case "/api/v1/namespaces/meshery/pods/broker-0/log":
			// This container has not logged anything.
		default:
			t.Errorf("unexpected request path %q", r.URL.Path)
			http.NotFound(w, r)
		}
	})
	origCtx := logsCmd.Context()
	origFollow := systemLogsFlags.Follow
	logsCmd.SetContext(context.Background())
	t.Cleanup(func() {
		logsCmd.SetContext(origCtx)
		systemLogsFlags.Follow = origFollow
	})

	for _, follow := range []bool{false, true} {
		systemLogsFlags.Follow = follow
		b := utils.SetupMeshkitLoggerTesting(t, false)
		err := logsCmd.RunE(logsCmd, nil)
		systemLogsFlags.Follow = false
		if err != nil {
			t.Fatal(err)
		}
		_, got, _ := strings.Cut(b.String(), "Starting Meshery logging...\n")
		want := "meshery-0/server\t|\tfirst\nmeshery-0/server\t|\t\nmeshery-0/server\t|\tlast\n"
		if got != want {
			t.Errorf("follow=%v: got %q want %q", follow, got, want)
		}
	}
}

func TestSnapshotLogStreamReadError(t *testing.T) {
	setupK8sDashboardTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/apis/apps/v1/namespaces/meshery/deployments":
			_, _ = io.WriteString(w, `{"items":[{"metadata":{"name":"meshery"}}]}`)
		case "/api/v1/namespaces/meshery/pods":
			_, _ = io.WriteString(w, `{"items":[{"metadata":{"name":"meshery-0"},"spec":{"containers":[{"name":"server"}]}}]}`)
		case "/api/v1/namespaces/meshery/pods/meshery-0/log":
			w.Header().Set("Content-Length", "100")
			_, _ = io.WriteString(w, "final fragment")
		default:
			t.Errorf("unexpected request %s", r.URL)
			http.NotFound(w, r)
		}
	})
	prevCtx, prevFollow := logsCmd.Context(), systemLogsFlags.Follow
	t.Cleanup(func() { logsCmd.SetContext(prevCtx); systemLogsFlags.Follow = prevFollow })
	logsCmd.SetContext(context.Background())
	systemLogsFlags.Follow = false
	b := utils.SetupMeshkitLoggerTesting(t, false)

	assertKubernetesLogReadError(t, logsCmd.RunE(logsCmd, nil))
	if !strings.Contains(b.String(), "meshery-0/server\t|\tfinal fragment\n") {
		t.Errorf("missing final server fragment in %q", b.String())
	}
}

func assertKubernetesLogReadError(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, io.ErrUnexpectedEOF) ||
		!strings.Contains(err.Error(), "meshery-0/server: unexpected EOF") ||
		!strings.Contains(err.Error(), "Check connectivity to the Kubernetes API server") {
		t.Fatalf("expected a source-specific Kubernetes read error wrapping unexpected EOF, got %v", err)
	}
}

type logWriteObserver struct {
	io.Writer
	marker string
	seen   chan struct{}
}

func (w logWriteObserver) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	if bytes.Contains(p, []byte(w.marker)) {
		close(w.seen)
	}
	return n, err
}

type observedLogBody struct {
	io.ReadCloser
	closed chan struct{}
}

func (b observedLogBody) Close() error {
	err := b.ReadCloser.Close()
	close(b.closed)
	return err
}

func TestFollowedLogStreamExitStatus(t *testing.T) {
	for _, tc := range []struct {
		name                                                 string
		truncate, truncateSidecar, reject, cancel, interrupt bool
	}{
		{name: "truncated stream", truncate: true},
		{name: "two truncated streams", truncate: true, truncateSidecar: true},
		{name: "later open rejected", truncate: true, reject: true},
		{name: "open rejected without truncation", reject: true},
		{name: "clean EOF"},
		{name: "command cancelled during open", cancel: true},
		{name: "terminal interrupt", interrupt: true},
		{name: "terminal interrupt after truncation", truncate: true, interrupt: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if tc.interrupt {
				if runtime.GOOS == "windows" {
					t.Skip("os.Process.Signal does not support os.Interrupt on Windows")
				}
				_, stop := signal.NotifyContext(context.Background(), os.Interrupt)
				defer stop()
			}
			sidecarReady := make(chan struct{})
			serverStreamClosed := make(chan struct{})
			openedAfterRejection := make(chan struct{})
			rejectionReported := make(chan struct{})
			setupK8sDashboardTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				waitFor := func(ready <-chan struct{}) bool {
					select {
					case <-ready:
						return true
					case <-r.Context().Done():
						return false
					}
				}
				switch r.URL.Path {
				case "/apis/apps/v1/namespaces/meshery/deployments":
					_, _ = io.WriteString(w, `{"items":[{"metadata":{"name":"meshery"}}]}`)
				case "/api/v1/namespaces/meshery/pods":
					containers := `{"name":"server"},{"name":"sidecar"}`
					if tc.reject {
						containers += `,{"name":"rejected"},{"name":"unavailable"},{"name":"last"}`
					}
					_, _ = io.WriteString(w, `{"items":[{"metadata":{"name":"meshery-0"},"spec":{"containers":[`+containers+`]}}]}`)
				case "/api/v1/namespaces/meshery/pods/meshery-0/log":
					switch r.URL.Query().Get("container") {
					case "server":
						if tc.truncate {
							w.Header().Set("Content-Length", "100")
						}
						_, _ = io.WriteString(w, "started\n")
						switch {
						case tc.truncate:
							w.(http.Flusher).Flush()
							if waitFor(sidecarReady) {
								_, _ = io.WriteString(w, "final fragment")
							}
						case tc.cancel || tc.interrupt:
							w.(http.Flusher).Flush()
							<-r.Context().Done()
						}
					case "sidecar":
						if tc.truncateSidecar {
							w.Header().Set("Content-Length", "100")
						}
						if tc.cancel {
							cancel()
							return
						}
						_, _ = io.WriteString(w, "healthy\n")
						w.(http.Flusher).Flush()
						close(sidecarReady)
						if tc.truncate && !waitFor(serverStreamClosed) {
							return
						}
						if tc.reject && !waitFor(openedAfterRejection) {
							return
						}
						if tc.interrupt {
							process, err := os.FindProcess(os.Getpid())
							if err == nil {
								err = process.Signal(os.Interrupt)
							}
							if err != nil {
								t.Errorf("send terminal interrupt: %v", err)
								cancel()
							}
							<-r.Context().Done()
							return
						}
						_, _ = io.WriteString(w, "continued\n")
					case "rejected", "unavailable":
						if tc.truncate && !waitFor(serverStreamClosed) {
							return
						}
						w.WriteHeader(http.StatusBadRequest)
					case "last":
						if waitFor(rejectionReported) {
							close(openedAfterRejection)
						}
					default:
						t.Errorf("unexpected log request %s", r.URL)
						http.NotFound(w, r)
					}
				default:
					t.Errorf("unexpected request %s", r.URL)
					http.NotFound(w, r)
				}
			})
			if tc.truncate {
				transport := http.DefaultTransport
				http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
					resp, err := transport.RoundTrip(r)
					if err == nil && resp.StatusCode == http.StatusOK &&
						r.URL.Path == "/api/v1/namespaces/meshery/pods/meshery-0/log" &&
						r.URL.Query().Get("container") == "server" {
						resp.Body = observedLogBody{ReadCloser: resp.Body, closed: serverStreamClosed}
					}
					return resp, err
				})
				t.Cleanup(func() { http.DefaultTransport = transport })
			}
			prevCtx, prevFollow := logsCmd.Context(), systemLogsFlags.Follow
			t.Cleanup(func() { logsCmd.SetContext(prevCtx); systemLogsFlags.Follow = prevFollow })
			logsCmd.SetContext(ctx)
			systemLogsFlags.Follow = true
			b := utils.SetupMeshkitLoggerTesting(t, false)
			log := utils.Log
			var diagnostics bytes.Buffer
			log.UpdateErrorLogOutput(logWriteObserver{Writer: &diagnostics, marker: "meshery-0/unavailable:", seen: rejectionReported})
			t.Cleanup(func() { log.UpdateErrorLogOutput(os.Stderr) })
			err := logsCmd.RunE(logsCmd, nil)
			if tc.reject {
				if !strings.Contains(diagnostics.String(), "pods/log") {
					t.Errorf("missing log-open remediation in %q", diagnostics.String())
				}
				for _, source := range []string{"meshery-0/rejected:", "meshery-0/unavailable:"} {
					if strings.Count(diagnostics.String(), source) != 1 {
						t.Errorf("expected one diagnostic for %s in %q", source, diagnostics.String())
					}
				}
			}
			if strings.Contains(diagnostics.String(), "unexpected EOF") {
				t.Errorf("read error also logged before Cobra reports it: %s", diagnostics.String())
			}
			if ctx.Err() == context.DeadlineExceeded {
				t.Fatal("timed out waiting for followed logs to exit")
			}
			switch {
			case tc.truncate:
				assertKubernetesLogReadError(t, err)
				if !strings.Contains(b.String(), "meshery-0/server\t|\tfinal fragment\n") {
					t.Errorf("missing final server fragment in %q", b.String())
				}
				if tc.truncateSidecar && !strings.Contains(err.Error(), "meshery-0/sidecar: unexpected EOF") {
					t.Fatalf("missing sidecar read error: %v", err)
				}
			case tc.reject:
				if err == nil || meshkiterrors.GetCode(err) != ErrLogStreamOpenSummaryCode || err.Error() != "Failed to open one or more Kubernetes log streams" {
					t.Fatalf("expected a log-open summary, got %v", err)
				}
				cause := errors.Unwrap(err)
				if !apierrors.IsBadRequest(cause) || !strings.Contains(cause.Error(), "meshery-0/rejected:") {
					t.Fatalf("expected the first rejected request as the cause, got %v", cause)
				}
			default:
				if err != nil {
					t.Fatal(err)
				}
			}
			if !tc.cancel && !tc.interrupt {
				output := b.String()
				_, remainder, _ := strings.Cut(output, "meshery-0/sidecar\t|\thealthy\n")
				if !strings.Contains(remainder, "meshery-0/sidecar\t|\tcontinued\n") {
					t.Fatalf("sidecar did not print both log lines in order in %q", output)
				}
			}
		})
	}
}
