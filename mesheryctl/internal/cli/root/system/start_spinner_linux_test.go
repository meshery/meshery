package system

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/briandowns/spinner"
	"github.com/docker/compose/v2/pkg/api"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	meshkitkube "github.com/meshery/meshkit/utils/kubernetes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

// syncBuffer is a bytes.Buffer that the spinner goroutine and the test can share.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// openPtyTerminal returns the terminal end of a new pseudo-terminal. The spinner
// only runs, and so only prints its final message, when it writes to a terminal.
func openPtyTerminal(t *testing.T) *os.File {
	t.Helper()
	ptmx, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Skipf("no pseudo-terminal available: %v", err)
	}
	t.Cleanup(func() { _ = ptmx.Close() })
	require.NoError(t, unix.IoctlSetPointerInt(int(ptmx.Fd()), unix.TIOCSPTLCK, 0))
	n, err := unix.IoctlGetInt(int(ptmx.Fd()), unix.TIOCGPTN)
	require.NoError(t, err)
	tty, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|unix.O_NOCTTY, 0)
	require.NoError(t, err)
	t.Cleanup(func() { _ = tty.Close() })
	return tty
}

type spinnerCapture struct {
	out      *syncBuffer
	spinners []*spinner.Spinner
}

// captureSystemSpinners replaces the spinner factory with one that writes to a
// pseudo-terminal and captures output in the returned buffer.
func captureSystemSpinners(t *testing.T) *spinnerCapture {
	t.Helper()
	tty := openPtyTerminal(t)
	capture := &spinnerCapture{out: &syncBuffer{}}
	original := newSystemSpinner
	newSystemSpinner = func(suffix, finalMsg string) *spinner.Spinner {
		s := original(suffix, finalMsg)
		s.WriterFile = tty
		s.Writer = capture.out
		capture.spinners = append(capture.spinners, s)
		return s
	}
	t.Cleanup(func() { newSystemSpinner = original })
	return capture
}

func assertAllSpinnersStopped(t *testing.T, capture *spinnerCapture) {
	t.Helper()
	for i, s := range capture.spinners {
		assert.False(t, s.Active(), "spinner %d is still active", i)
	}
}

type sleepRecorder struct {
	durations []time.Duration
}

func stubSleep(t *testing.T) *sleepRecorder {
	t.Helper()
	original := sleepFn
	rec := &sleepRecorder{}
	sleepFn = func(ctx context.Context, d time.Duration) error {
		rec.durations = append(rec.durations, d)
		return ctx.Err()
	}
	t.Cleanup(func() { sleepFn = original })
	return rec
}

type fakeComposeClient struct {
	upErr   error
	psFn    func(call int) ([]api.ContainerSummary, error)
	logsErr error
	// logsFn, when set, replaces logsErr as the result of Logs.
	logsFn    func() error
	upCalls   int
	psCalls   int
	logsCalls int
	// ctxs holds the context of each Up, Ps and Logs call, in call order.
	ctxs []context.Context
}

func (f *fakeComposeClient) Up(ctx context.Context, _ string) error {
	f.upCalls++
	f.ctxs = append(f.ctxs, ctx)
	return f.upErr
}

func (f *fakeComposeClient) Ps(ctx context.Context, _ string) ([]api.ContainerSummary, error) {
	call := f.psCalls
	f.psCalls++
	f.ctxs = append(f.ctxs, ctx)
	if f.psFn != nil {
		return f.psFn(call)
	}
	return nil, nil
}

func (f *fakeComposeClient) Logs(ctx context.Context, _ string, _ utils.LogsOptions, _ io.Writer, _ ...string) error {
	f.logsCalls++
	f.ctxs = append(f.ctxs, ctx)
	if f.logsFn != nil {
		return f.logsFn()
	}
	return f.logsErr
}

func TestStartDockerComposeSpinnerReportsSuccessOnlyOnSuccess(t *testing.T) {
	const successMsg = "Meshery containers started."

	t.Run("succeeds", func(t *testing.T) {
		capture := captureSystemSpinners(t)
		client := &fakeComposeClient{}

		err := startDockerCompose(context.Background(), client)
		require.NoError(t, err)
		assert.Equal(t, 1, client.upCalls)
		assert.Equal(t, 1, strings.Count(capture.out.String(), successMsg))
		assertAllSpinnersStopped(t, capture)
	})

	t.Run("fails", func(t *testing.T) {
		capture := captureSystemSpinners(t)
		upErr := errors.New("compose up failed")
		client := &fakeComposeClient{upErr: upErr}

		err := startDockerCompose(context.Background(), client)
		require.Error(t, err)
		assert.ErrorIs(t, err, upErr)
		assert.NotContains(t, capture.out.String(), successMsg)
		assertAllSpinnersStopped(t, capture)
	})
}

func TestWaitForMesheryContainerSpinnerReportsSuccessOnlyOnSuccess(t *testing.T) {
	const successMsg = "Meshery containers are ready."

	t.Run("ready on first poll", func(t *testing.T) {
		sleeps := stubSleep(t)
		capture := captureSystemSpinners(t)
		client := &fakeComposeClient{
			psFn: func(int) ([]api.ContainerSummary, error) {
				return []api.ContainerSummary{{Service: "meshery", State: "running"}}, nil
			},
		}

		err := waitForMesheryContainer(context.Background(), client)
		require.NoError(t, err)
		assert.Equal(t, 1, client.psCalls)
		assert.Equal(t, []time.Duration{5 * time.Second}, sleeps.durations)
		assert.Equal(t, 1, strings.Count(capture.out.String(), successMsg))
		assertAllSpinnersStopped(t, capture)
	})

	t.Run("ps fails", func(t *testing.T) {
		sleeps := stubSleep(t)
		capture := captureSystemSpinners(t)
		psErr := errors.New("docker ps failed")
		client := &fakeComposeClient{
			psFn: func(int) ([]api.ContainerSummary, error) {
				return nil, psErr
			},
		}

		err := waitForMesheryContainer(context.Background(), client)
		require.Error(t, err)
		assert.ErrorIs(t, err, psErr)
		assert.Equal(t, 1, client.psCalls)
		assert.Equal(t, []time.Duration{5 * time.Second}, sleeps.durations)
		assert.NotContains(t, capture.out.String(), successMsg)
		assertAllSpinnersStopped(t, capture)
	})

	t.Run("times out", func(t *testing.T) {
		sleeps := stubSleep(t)
		capture := captureSystemSpinners(t)
		logBuf := utils.SetupMeshkitLoggerTesting(t, false)
		client := &fakeComposeClient{
			psFn: func(int) ([]api.ContainerSummary, error) {
				return []api.ContainerSummary{{Service: "meshery", State: "created"}}, nil
			},
		}

		err := waitForMesheryContainer(context.Background(), client)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "timeout: Meshery container did not start")
		assert.Equal(t, 61, client.psCalls)
		assert.Equal(t, 1, client.logsCalls)
		assert.Len(t, sleeps.durations, 60)
		for _, d := range sleeps.durations {
			assert.Equal(t, 5*time.Second, d)
		}
		assert.NotContains(t, capture.out.String(), successMsg)
		assert.Contains(t, logBuf.String(), "Timeout waiting for Meshery container to start")
		assert.Contains(t, logBuf.String(), "Container status:")
		assertAllSpinnersStopped(t, capture)
	})

	t.Run("multiple polling iterations", func(t *testing.T) {
		sleeps := stubSleep(t)
		capture := captureSystemSpinners(t)
		logBuf := utils.SetupMeshkitLoggerTesting(t, false)
		prematureSuccess := false
		client := &fakeComposeClient{
			psFn: func(call int) ([]api.ContainerSummary, error) {
				if call < 7 {
					return []api.ContainerSummary{{Service: "meshery", State: "created"}}, nil
				}
				if strings.Contains(capture.out.String(), successMsg) {
					prematureSuccess = true
				}
				return []api.ContainerSummary{{Service: "meshery", State: "running"}}, nil
			},
		}

		err := waitForMesheryContainer(context.Background(), client)
		require.NoError(t, err)
		assert.Equal(t, 8, client.psCalls)
		assert.Len(t, sleeps.durations, 8)
		assert.False(t, prematureSuccess, "success message printed before containers were ready")
		assert.Equal(t, 1, strings.Count(capture.out.String(), successMsg))
		assert.Len(t, capture.spinners, 2)
		assert.Contains(t, logBuf.String(), "Still waiting for Meshery to start... (30 seconds elapsed)")
		assertAllSpinnersStopped(t, capture)
	})
}

// A stopped container never starts again on its own, so the wait must end at the
// poll that sees it instead of running into the timeout.
func TestWaitForMesheryContainerFailsWhenTheContainerStops(t *testing.T) {
	for _, state := range []string{"exited", "dead"} {
		t.Run(state, func(t *testing.T) {
			sleeps := stubSleep(t)
			capture := captureSystemSpinners(t)
			client := &fakeComposeClient{
				psFn: func(call int) ([]api.ContainerSummary, error) {
					if call == 0 {
						return []api.ContainerSummary{{Service: "meshery", State: "created"}}, nil
					}
					return []api.ContainerSummary{
						{Service: "watchtower", State: "running"},
						{Service: "meshery", State: state, ExitCode: 3},
					}, nil
				},
			}

			err := waitForMesheryContainer(context.Background(), client)
			require.Error(t, err)
			assert.Equal(t, ErrMesheryContainerStoppedCode, meshkiterrors.GetCode(err))
			assert.Contains(t, err.Error(), "Exit code: 3")
			assert.Len(t, sleeps.durations, 2)
			assert.Equal(t, 1, client.logsCalls)
			assert.NotContains(t, capture.out.String(), "Meshery containers are ready.")
			assertAllSpinnersStopped(t, capture)
		})
	}

	t.Run("logs are unavailable", func(t *testing.T) {
		stubSleep(t)
		captureSystemSpinners(t)
		logBuf := utils.SetupMeshkitLoggerTesting(t, false)
		client := &fakeComposeClient{
			logsErr: errors.New("no logs"),
			psFn: func(int) ([]api.ContainerSummary, error) {
				return []api.ContainerSummary{{Service: "meshery", State: "exited", ExitCode: 1}}, nil
			},
		}

		err := waitForMesheryContainer(context.Background(), client)
		assert.Equal(t, ErrMesheryContainerStoppedCode, meshkiterrors.GetCode(err))
		assert.Contains(t, logBuf.String(), "no logs")
	})
}

// Only a stopped Meshery container ends the wait early: another service that
// stopped, or an old Meshery container next to the new one, does not.
func TestWaitForMesheryContainerKeepsWaitingForALiveContainer(t *testing.T) {
	tests := []struct {
		name    string
		waiting []api.ContainerSummary
	}{
		{"another service stopped", []api.ContainerSummary{{Service: "watchtower", State: "exited", ExitCode: 1}}},
		{"restarting", []api.ContainerSummary{{Service: "meshery", State: "restarting", ExitCode: 1}}},
		{"old container next to a new one", []api.ContainerSummary{
			{Service: "meshery", State: "exited", ExitCode: 1},
			{Service: "meshery", State: "created"},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stubSleep(t)
			captureSystemSpinners(t)
			client := &fakeComposeClient{
				psFn: func(call int) ([]api.ContainerSummary, error) {
					if call < 2 {
						return tt.waiting, nil
					}
					return []api.ContainerSummary{{Service: "meshery", State: "running"}}, nil
				},
			}

			require.NoError(t, waitForMesheryContainer(context.Background(), client))
			assert.Equal(t, 3, client.psCalls)
		})
	}
}

func TestWaitForMesheryEndpointSpinnerReportsSuccessOnlyOnSuccess(t *testing.T) {
	const successMsg = "Meshery endpoint is accessible."

	running := func(int) ([]api.ContainerSummary, error) {
		return []api.ContainerSummary{{Service: "meshery", State: "running"}}, nil
	}
	// serveReadyAfter starts a server that is not ready for the given number of
	// requests, and returns its endpoint and a request counter.
	serveReadyAfter := func(t *testing.T, notReady int32) (string, *atomic.Int32) {
		t.Helper()
		var requests atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if requests.Add(1) <= notReady {
				w.WriteHeader(http.StatusServiceUnavailable)
			}
		}))
		t.Cleanup(server.Close)
		return server.URL, &requests
	}

	t.Run("accessible", func(t *testing.T) {
		sleeps := stubSleep(t)
		capture := captureSystemSpinners(t)
		logBuf := utils.SetupMeshkitLoggerTesting(t, false)
		endpoint, requests := serveReadyAfter(t, 0)

		err := waitForMesheryEndpoint(context.Background(), &fakeComposeClient{psFn: running}, endpoint)

		require.NoError(t, err)
		assert.Equal(t, int32(1), requests.Load())
		assert.Equal(t, []time.Duration{2 * time.Second}, sleeps.durations)
		assert.Equal(t, 1, strings.Count(capture.out.String(), successMsg))
		assert.Contains(t, logBuf.String(), "Meshery is now running!")
		assertAllSpinnersStopped(t, capture)
	})

	t.Run("accessible after retries", func(t *testing.T) {
		sleeps := stubSleep(t)
		capture := captureSystemSpinners(t)
		endpoint, requests := serveReadyAfter(t, 2)

		err := waitForMesheryEndpoint(context.Background(), &fakeComposeClient{psFn: running}, endpoint)

		require.NoError(t, err)
		assert.Equal(t, int32(3), requests.Load())
		assert.Equal(t, []time.Duration{2 * time.Second, 2 * time.Second, 2 * time.Second}, sleeps.durations)
		assert.Equal(t, 1, strings.Count(capture.out.String(), successMsg))
		assertAllSpinnersStopped(t, capture)
	})

	// The container may still be starting, so this stays a warning. A failed
	// container lookup does not mean that Meshery stopped either.
	for name, psFn := range map[string]func(int) ([]api.ContainerSummary, error){
		"unavailable":                      running,
		"unavailable and the lookup fails": func(int) ([]api.ContainerSummary, error) { return nil, errors.New("docker ps failed") },
	} {
		t.Run(name, func(t *testing.T) {
			sleeps := stubSleep(t)
			capture := captureSystemSpinners(t)
			logBuf := utils.SetupMeshkitLoggerTesting(t, false)

			err := waitForMesheryEndpoint(context.Background(), &fakeComposeClient{psFn: psFn}, unansweredEndpoint(t))

			require.NoError(t, err)
			assert.Len(t, sleeps.durations, 30)
			for _, d := range sleeps.durations {
				assert.Equal(t, 2*time.Second, d)
			}
			assert.NotContains(t, capture.out.String(), successMsg)
			assert.NotContains(t, logBuf.String(), "Meshery is now running!")
			assert.Contains(t, logBuf.String(), "Meshery endpoint is not yet accessible")
			assert.Contains(t, logBuf.String(), "You can check the status later with: mesheryctl system status")
			assertAllSpinnersStopped(t, capture)
		})
	}

	// The server can exit after its container was seen running. The port accepts
	// connections until then, which must not be reported as success.
	t.Run("container stops", func(t *testing.T) {
		sleeps := stubSleep(t)
		capture := captureSystemSpinners(t)
		logBuf := utils.SetupMeshkitLoggerTesting(t, false)
		client := &fakeComposeClient{
			psFn: func(call int) ([]api.ContainerSummary, error) {
				if call < 2 {
					return running(call)
				}
				return []api.ContainerSummary{{Service: "meshery", State: "exited", ExitCode: 1}}, nil
			},
		}

		err := waitForMesheryEndpoint(context.Background(), client, unansweredEndpoint(t))

		require.Error(t, err)
		assert.Equal(t, ErrMesheryContainerStoppedCode, meshkiterrors.GetCode(err))
		assert.Contains(t, err.Error(), "Exit code: 1")
		assert.Len(t, sleeps.durations, 3)
		assert.Equal(t, 1, client.logsCalls)
		assert.NotContains(t, capture.out.String(), successMsg)
		assert.NotContains(t, logBuf.String(), "Meshery is now running!")
		assertAllSpinnersStopped(t, capture)
	})
}

func TestStartKubernetesDeploymentSpinnerReportsSuccessOnlyOnSuccess(t *testing.T) {
	const successMsg = "Meshery deployed on Kubernetes."

	type helmCall struct {
		version     string
		dryRun      bool
		action      meshkitkube.HelmChartAction
		callbackURL string
		providerURL string
	}

	stubKubernetes := func(t *testing.T, helmErr error, ready bool, readyErr error) (*sleepRecorder, *[]helmCall, *int) {
		t.Helper()
		sleeps := stubSleep(t)
		originalKube := newKubeClient
		newKubeClient = func([]byte) (*meshkitkube.Client, error) { return nil, nil }
		t.Cleanup(func() { newKubeClient = originalKube })

		var helmCalls []helmCall
		originalHelm := applyHelmChartsFn
		applyHelmChartsFn = func(_ *meshkitkube.Client, _ *config.Context, version string, dryRun bool, action meshkitkube.HelmChartAction, callbackURL, providerURL string) error {
			helmCalls = append(helmCalls, helmCall{version, dryRun, action, callbackURL, providerURL})
			return helmErr
		}
		t.Cleanup(func() { applyHelmChartsFn = originalHelm })

		readinessCalls := 0
		originalReadiness := mesheryReadinessHealthCheckFn
		mesheryReadinessHealthCheckFn = func() (bool, error) {
			readinessCalls++
			return ready, readyErr
		}
		t.Cleanup(func() { mesheryReadinessHealthCheckFn = originalReadiness })

		originalFolder := utils.MesheryFolder
		utils.MesheryFolder = t.TempDir()
		t.Cleanup(func() { utils.MesheryFolder = originalFolder })

		return sleeps, &helmCalls, &readinessCalls
	}

	ctx := &config.Context{Platform: "kubernetes", Channel: "stable", Version: "latest"}

	t.Run("succeeds", func(t *testing.T) {
		capture := captureSystemSpinners(t)
		sleeps, helmCalls, readinessCalls := stubKubernetes(t, nil, true, nil)
		logBuf := utils.SetupMeshkitLoggerTesting(t, false)

		err := startKubernetesDeployment(ctx, "v0.8.0", "https://callback.example.com", "https://provider.example.com")
		require.NoError(t, err)
		assert.Equal(t, 1, strings.Count(capture.out.String(), successMsg))
		assert.Equal(t, []time.Duration{20 * time.Second}, sleeps.durations)
		assert.Equal(t, 1, *readinessCalls)
		require.Len(t, *helmCalls, 1)
		assert.Equal(t, helmCall{"v0.8.0", false, meshkitkube.INSTALL, "https://callback.example.com", "https://provider.example.com"}, (*helmCalls)[0])
		assert.Contains(t, logBuf.String(), "Meshery is starting...")
		assertAllSpinnersStopped(t, capture)
	})

	t.Run("helm apply fails", func(t *testing.T) {
		capture := captureSystemSpinners(t)
		helmErr := errors.New("helm install failed")
		sleeps, _, readinessCalls := stubKubernetes(t, helmErr, true, nil)

		err := startKubernetesDeployment(ctx, "v0.8.0", "https://callback.example.com", "https://provider.example.com")
		require.Error(t, err)
		assert.ErrorIs(t, err, helmErr)
		assert.Equal(t, 0, *readinessCalls)
		assert.Empty(t, sleeps.durations)
		assert.NotContains(t, capture.out.String(), successMsg)
		assertAllSpinnersStopped(t, capture)
	})

	t.Run("readiness check fails", func(t *testing.T) {
		capture := captureSystemSpinners(t)
		readyErr := errors.New("pod status failed")
		sleeps, _, readinessCalls := stubKubernetes(t, nil, false, readyErr)

		err := startKubernetesDeployment(ctx, "v0.8.0", "https://callback.example.com", "https://provider.example.com")
		require.Error(t, err)
		assert.ErrorIs(t, err, readyErr)
		assert.Equal(t, 1, *readinessCalls)
		assert.Equal(t, []time.Duration{20 * time.Second}, sleeps.durations)
		assert.NotContains(t, capture.out.String(), successMsg)
		assertAllSpinnersStopped(t, capture)
	})

	t.Run("readiness times out", func(t *testing.T) {
		capture := captureSystemSpinners(t)
		sleeps, _, readinessCalls := stubKubernetes(t, nil, false, nil)
		logBuf := utils.SetupMeshkitLoggerTesting(t, false)

		err := startKubernetesDeployment(ctx, "v0.8.0", "https://callback.example.com", "https://provider.example.com")
		require.NoError(t, err)
		assert.Equal(t, 1, *readinessCalls)
		assert.Equal(t, []time.Duration{20 * time.Second}, sleeps.durations)
		assert.NotContains(t, capture.out.String(), successMsg)
		assert.Contains(t, logBuf.String(), "Timeout. Meshery pod(s) is not running, yet.")
		assertAllSpinnersStopped(t, capture)
	})

	t.Run("kube client creation fails", func(t *testing.T) {
		capture := captureSystemSpinners(t)
		clientErr := errors.New("no kubeconfig")
		originalKube := newKubeClient
		newKubeClient = func([]byte) (*meshkitkube.Client, error) { return nil, clientErr }
		t.Cleanup(func() { newKubeClient = originalKube })

		err := startKubernetesDeployment(ctx, "v0.8.0", "https://callback.example.com", "https://provider.example.com")
		require.Error(t, err)
		assert.ErrorIs(t, err, clientErr)
		assert.Empty(t, capture.spinners)
		assert.NotContains(t, capture.out.String(), successMsg)
	})
}

type ctxKey struct{}

// assertAllCallsUseContext checks that every compose call got the given context.
func assertAllCallsUseContext(t *testing.T, client *fakeComposeClient, want context.Context) {
	t.Helper()
	require.NotEmpty(t, client.ctxs)
	for i, got := range client.ctxs {
		assert.Equal(t, want, got, "compose call %d did not get the caller's context", i)
	}
}

func TestDockerComposeHelpersUseCallerContext(t *testing.T) {
	ctx := context.WithValue(context.Background(), ctxKey{}, "caller")
	running := func(int) ([]api.ContainerSummary, error) {
		return []api.ContainerSummary{{Service: "meshery", State: "running"}}, nil
	}
	exited := func(int) ([]api.ContainerSummary, error) {
		return []api.ContainerSummary{{Service: "meshery", State: "exited", ExitCode: 1}}, nil
	}
	created := func(int) ([]api.ContainerSummary, error) {
		return []api.ContainerSummary{{Service: "meshery", State: "created"}}, nil
	}

	t.Run("startDockerCompose", func(t *testing.T) {
		captureSystemSpinners(t)
		client := &fakeComposeClient{}
		require.NoError(t, startDockerCompose(ctx, client))
		assertAllCallsUseContext(t, client, ctx)
	})

	t.Run("waitForMesheryContainer", func(t *testing.T) {
		stubSleep(t)
		captureSystemSpinners(t)
		client := &fakeComposeClient{psFn: running}
		require.NoError(t, waitForMesheryContainer(ctx, client))
		assertAllCallsUseContext(t, client, ctx)
	})

	t.Run("waitForMesheryContainer when the container stops", func(t *testing.T) {
		stubSleep(t)
		captureSystemSpinners(t)
		utils.SetupMeshkitLoggerTesting(t, false)
		client := &fakeComposeClient{psFn: exited}
		require.Error(t, waitForMesheryContainer(ctx, client))
		assert.Equal(t, 1, client.logsCalls)
		assertAllCallsUseContext(t, client, ctx)
	})

	t.Run("waitForMesheryContainer on timeout", func(t *testing.T) {
		stubSleep(t)
		captureSystemSpinners(t)
		utils.SetupMeshkitLoggerTesting(t, false)
		client := &fakeComposeClient{psFn: created}
		require.Error(t, waitForMesheryContainer(ctx, client))
		assert.Equal(t, 1, client.logsCalls)
		assertAllCallsUseContext(t, client, ctx)
	})

	t.Run("waitForMesheryEndpoint", func(t *testing.T) {
		stubSleep(t)
		captureSystemSpinners(t)
		utils.SetupMeshkitLoggerTesting(t, false)
		client := &fakeComposeClient{psFn: running}
		require.NoError(t, waitForMesheryEndpoint(ctx, client, unansweredEndpoint(t)))
		assertAllCallsUseContext(t, client, ctx)
	})

	t.Run("waitForMesheryEndpoint when the container stops", func(t *testing.T) {
		stubSleep(t)
		captureSystemSpinners(t)
		utils.SetupMeshkitLoggerTesting(t, false)
		client := &fakeComposeClient{psFn: exited}
		require.Error(t, waitForMesheryEndpoint(ctx, client, unansweredEndpoint(t)))
		assert.Equal(t, 1, client.logsCalls)
		assertAllCallsUseContext(t, client, ctx)
	})
}

func TestDockerComposeWaitsStopWhenContextIsCanceled(t *testing.T) {
	running := func(int) ([]api.ContainerSummary, error) {
		return []api.ContainerSummary{{Service: "meshery", State: "created"}}, nil
	}

	t.Run("waitForMesheryContainer", func(t *testing.T) {
		sleeps := stubSleep(t)
		capture := captureSystemSpinners(t)
		ctx, cancel := context.WithCancel(context.Background())
		client := &fakeComposeClient{
			psFn: func(call int) ([]api.ContainerSummary, error) {
				cancel()
				return running(call)
			},
		}

		err := waitForMesheryContainer(ctx, client)

		require.ErrorIs(t, err, context.Canceled)
		assert.Equal(t, 1, client.psCalls)
		assert.Zero(t, client.logsCalls)
		assert.Equal(t, []time.Duration{5 * time.Second}, sleeps.durations)
		assertAllSpinnersStopped(t, capture)
	})

	t.Run("waitForMesheryContainer with a context that is already canceled", func(t *testing.T) {
		sleeps := stubSleep(t)
		capture := captureSystemSpinners(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		client := &fakeComposeClient{psFn: running}

		err := waitForMesheryContainer(ctx, client)

		require.ErrorIs(t, err, context.Canceled)
		assert.Zero(t, client.psCalls)
		assert.Empty(t, sleeps.durations)
		assertAllSpinnersStopped(t, capture)
	})

	t.Run("waitForMesheryContainer canceled while sleeping", func(t *testing.T) {
		capture := captureSystemSpinners(t)
		ctx, cancel := context.WithCancel(context.Background())
		timer := time.AfterFunc(20*time.Millisecond, cancel)
		t.Cleanup(func() { timer.Stop() })
		client := &fakeComposeClient{psFn: running}

		start := time.Now()
		err := waitForMesheryContainer(ctx, client)

		require.ErrorIs(t, err, context.Canceled)
		assert.Less(t, time.Since(start), time.Second)
		assert.Zero(t, client.psCalls)
		assertAllSpinnersStopped(t, capture)
	})

	t.Run("waitForMesheryContainer canceled during timeout ps", func(t *testing.T) {
		stubSleep(t)
		capture := captureSystemSpinners(t)
		utils.SetupMeshkitLoggerTesting(t, false)
		ctx, cancel := context.WithCancel(context.Background())
		client := &fakeComposeClient{
			psFn: func(call int) ([]api.ContainerSummary, error) {
				if call == 60 {
					cancel()
					return nil, errors.New("ps interrupted")
				}
				return running(call)
			},
		}

		err := waitForMesheryContainer(ctx, client)

		require.ErrorIs(t, err, context.Canceled)
		assert.Equal(t, 61, client.psCalls)
		assert.Zero(t, client.logsCalls)
		assertAllSpinnersStopped(t, capture)
	})

	t.Run("waitForMesheryContainer canceled during timeout logs", func(t *testing.T) {
		stubSleep(t)
		capture := captureSystemSpinners(t)
		utils.SetupMeshkitLoggerTesting(t, false)
		ctx, cancel := context.WithCancel(context.Background())
		client := &cancelingLogsComposeClient{
			fakeComposeClient: fakeComposeClient{psFn: running},
			cancel:            cancel,
		}

		err := waitForMesheryContainer(ctx, client)

		require.ErrorIs(t, err, context.Canceled)
		assert.Equal(t, 61, client.psCalls)
		assert.Equal(t, 1, client.logsCalls)
		assertAllSpinnersStopped(t, capture)
	})

	t.Run("waitForMesheryEndpoint", func(t *testing.T) {
		sleeps := stubSleep(t)
		capture := captureSystemSpinners(t)
		ctx, cancel := context.WithCancel(context.Background())
		client := &fakeComposeClient{
			psFn: func(call int) ([]api.ContainerSummary, error) {
				cancel()
				return running(call)
			},
		}

		err := waitForMesheryEndpoint(ctx, client, unansweredEndpoint(t))

		require.ErrorIs(t, err, context.Canceled)
		assert.Equal(t, 1, client.psCalls)
		assert.Equal(t, []time.Duration{2 * time.Second}, sleeps.durations)
		assertAllSpinnersStopped(t, capture)
	})

	t.Run("waitForMesheryEndpoint with a context that is already canceled", func(t *testing.T) {
		sleeps := stubSleep(t)
		capture := captureSystemSpinners(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		client := &fakeComposeClient{psFn: running}

		err := waitForMesheryEndpoint(ctx, client, unansweredEndpoint(t))

		require.ErrorIs(t, err, context.Canceled)
		assert.Zero(t, client.psCalls)
		assert.Empty(t, sleeps.durations)
		assertAllSpinnersStopped(t, capture)
	})

	t.Run("waitForMesheryEndpoint canceled while sleeping", func(t *testing.T) {
		capture := captureSystemSpinners(t)
		ctx, cancel := context.WithCancel(context.Background())
		timer := time.AfterFunc(20*time.Millisecond, cancel)
		t.Cleanup(func() { timer.Stop() })
		client := &fakeComposeClient{psFn: running}

		start := time.Now()
		err := waitForMesheryEndpoint(ctx, client, unansweredEndpoint(t))

		require.ErrorIs(t, err, context.Canceled)
		assert.Less(t, time.Since(start), time.Second)
		assert.Zero(t, client.psCalls)
		assertAllSpinnersStopped(t, capture)
	})

	t.Run("waitForMesheryEndpoint canceled while readiness probe stalls", func(t *testing.T) {
		sleeps := stubSleep(t)
		capture := captureSystemSpinners(t)
		ctx, cancel := context.WithCancel(context.Background())
		entered := make(chan struct{})
		done := make(chan struct{})
		var once sync.Once
		server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			once.Do(func() { close(entered) })
			select {
			case <-r.Context().Done():
			case <-done:
			}
		}))
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case <-entered:
				cancel()
			case <-done:
			}
		}()
		t.Cleanup(func() {
			close(done)
			wg.Wait()
			server.Close()
		})
		client := &fakeComposeClient{psFn: running}

		start := time.Now()
		err := waitForMesheryEndpoint(ctx, client, server.URL)

		require.ErrorIs(t, err, context.Canceled)
		assert.Less(t, time.Since(start), time.Second)
		assert.Zero(t, client.psCalls)
		assert.Equal(t, []time.Duration{2 * time.Second}, sleeps.durations)
		assertAllSpinnersStopped(t, capture)
	})

	t.Run("waitForMesheryEndpoint canceled as readiness probe succeeds", func(t *testing.T) {
		stubSleep(t)
		capture := captureSystemSpinners(t)
		logBuf := utils.SetupMeshkitLoggerTesting(t, false)
		ctx, cancel := context.WithCancel(context.Background())
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			cancel()
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(server.Close)
		client := &fakeComposeClient{psFn: running}

		err := waitForMesheryEndpoint(ctx, client, server.URL)

		require.ErrorIs(t, err, context.Canceled)
		assert.Zero(t, client.psCalls)
		assert.NotContains(t, capture.out.String(), "Meshery endpoint is accessible.")
		assert.NotContains(t, logBuf.String(), "Meshery is now running!")
		assertAllSpinnersStopped(t, capture)
	})

	t.Run("waitForMesheryEndpoint canceled during ps error", func(t *testing.T) {
		for _, tc := range []struct {
			name       string
			cancelCall int
		}{
			{name: "first poll", cancelCall: 0},
			{name: "final poll", cancelCall: 29},
		} {
			t.Run(tc.name, func(t *testing.T) {
				sleeps := stubSleep(t)
				capture := captureSystemSpinners(t)
				logBuf := utils.SetupMeshkitLoggerTesting(t, false)
				ctx, cancel := context.WithCancel(context.Background())
				client := &fakeComposeClient{
					psFn: func(call int) ([]api.ContainerSummary, error) {
						if call == tc.cancelCall {
							cancel()
							return nil, errors.New("ps interrupted")
						}
						return running(call)
					},
				}

				err := waitForMesheryEndpoint(ctx, client, unansweredEndpoint(t))

				require.ErrorIs(t, err, context.Canceled)
				assert.Equal(t, tc.cancelCall+1, client.psCalls)
				assert.Len(t, sleeps.durations, tc.cancelCall+1)
				assert.NotContains(t, logBuf.String(), "Meshery endpoint is not yet accessible")
				assertAllSpinnersStopped(t, capture)
			})
		}
	})
}

type cancelingLogsComposeClient struct {
	fakeComposeClient
	cancel context.CancelFunc
}

func (c *cancelingLogsComposeClient) Logs(ctx context.Context, composefile string, opts utils.LogsOptions, out io.Writer, services ...string) error {
	c.cancel()
	return c.fakeComposeClient.Logs(ctx, composefile, opts, out, services...)
}

func TestStoppedContainerLogsAndContext(t *testing.T) {
	exited := func(int) ([]api.ContainerSummary, error) {
		return []api.ContainerSummary{{Service: "meshery", State: "exited", ExitCode: 1}}, nil
	}
	waits := map[string]func(ctx context.Context, client *fakeComposeClient, endpoint string) error{
		"waitForMesheryContainer": func(ctx context.Context, client *fakeComposeClient, _ string) error {
			return waitForMesheryContainer(ctx, client)
		},
		"waitForMesheryEndpoint": func(ctx context.Context, client *fakeComposeClient, endpoint string) error {
			return waitForMesheryEndpoint(ctx, client, endpoint)
		},
	}

	for name, wait := range waits {
		t.Run(name+" returns the context error when it is canceled while the logs are read", func(t *testing.T) {
			stubSleep(t)
			capture := captureSystemSpinners(t)
			utils.SetupMeshkitLoggerTesting(t, false)
			ctx, cancel := context.WithCancel(context.Background())
			client := &fakeComposeClient{
				psFn: exited,
				logsFn: func() error {
					cancel()
					return context.Canceled
				},
			}

			err := wait(ctx, client, unansweredEndpoint(t))

			require.ErrorIs(t, err, context.Canceled)
			assert.NotEqual(t, ErrMesheryContainerStoppedCode, meshkiterrors.GetCode(err))
			assert.Equal(t, 1, client.logsCalls)
			assertAllSpinnersStopped(t, capture)
		})

		t.Run(name+" keeps the stopped container error when the logs fail", func(t *testing.T) {
			stubSleep(t)
			capture := captureSystemSpinners(t)
			logBuf := utils.SetupMeshkitLoggerTesting(t, false)
			client := &fakeComposeClient{psFn: exited, logsErr: errors.New("no logs")}

			err := wait(context.Background(), client, unansweredEndpoint(t))

			require.Error(t, err)
			assert.Equal(t, ErrMesheryContainerStoppedCode, meshkiterrors.GetCode(err))
			assert.Contains(t, err.Error(), "Exit code: 1")
			assert.Contains(t, logBuf.String(), "failed to get logs")
			assertAllSpinnersStopped(t, capture)
		})
	}
}
