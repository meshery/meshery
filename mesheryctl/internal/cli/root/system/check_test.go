package system

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	dockerconfig "github.com/docker/cli/cli/config"
	dockerclient "github.com/docker/docker/client"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshkit/errors"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
)

func TestSystemCheckPreflightFlags(t *testing.T) {
	original := systemCheckFlags
	t.Cleanup(func() { systemCheckFlags = original })
	cmd := &cobra.Command{}
	mesheryctlflags.InitValidators(cmd)

	for _, pre := range []cmdSystemCheckFlags{{Pre: true}, {Preflight: true}} {
		for _, target := range []cmdSystemCheckFlags{
			{ComponentsFlag: true}, {OperatorsFlag: true}, {AdaptersFlag: true}, {Adapter: "meshery-istio"},
		} {
			systemCheckFlags = target
			systemCheckFlags.Pre, systemCheckFlags.Preflight = pre.Pre, pre.Preflight
			err := checkCmd.PreRunE(cmd, nil)
			if assert.Error(t, err, "flags: %+v", systemCheckFlags) {
				assert.Equal(t, utils.ErrInvalidArgumentCode, errors.GetCode(err))
			}
		}
	}
	for _, valid := range []cmdSystemCheckFlags{
		{}, {Pre: true}, {Preflight: true}, {Pre: true, Preflight: true},
		{ComponentsFlag: true, OperatorsFlag: true}, {AdaptersFlag: true}, {Adapter: "meshery-istio"},
	} {
		systemCheckFlags = valid
		assert.NoError(t, checkCmd.PreRunE(cmd, nil), "flags: %+v", valid)
	}
}

func TestSystemCheckFlagTagsMatchCobraFlags(t *testing.T) {
	flagStructType := reflect.TypeOf(cmdSystemCheckFlags{})
	for i := 0; i < flagStructType.NumField(); i++ {
		field := flagStructType.Field(i)
		jsonTag := strings.SplitN(field.Tag.Get("json"), ",", 2)[0]
		if jsonTag == "" || jsonTag == "-" {
			continue
		}
		assert.NotNil(t, checkCmd.Flags().Lookup(jsonTag), "expected Cobra flag --%s for struct field %s", jsonTag, field.Name)
	}
}

var update = flag.Bool("update", false, "update golden files")

// This is an Integration test
func TestPreflightCmdIntegration(t *testing.T) {
	// skipping this integration test with --short flag
	if testing.Short() {
		t.Skip("skipping integration test")
	}
	setupContextTestEnv(t)
	tests := []utils.CmdTestInput{
		{
			Name:             "Run preflight check",
			Args:             []string{"check", "--pre"},
			ExpectedResponse: "check.output.golden",
		},
		{
			Name:             "Run preflight check",
			Args:             []string{"check", "--preflight"},
			ExpectedResponse: "check.output.golden",
		},
	}

	for _, tt := range tests {
		t.Run(tt.Name, func(t *testing.T) {
			restoreCheckCmdSilenceUsage(t)
			// setting up log to grab logs
			buf := setupSystemOutCmdTest(t)
			defer func() {
				buf.Reset()
				// resetCmdFlags(SystemCmd, t)
			}()

			SystemCmd.SetArgs(tt.Args)
			err := SystemCmd.Execute()
			// The golden output reports "prerequisites not met", so the
			// command must fail with ErrPrerequisitesNotMet.
			assert.Error(t, err)
			assert.Equal(t, ErrPrerequisitesNotMetCode, errors.GetCode(err))

			output := buf.String()
			actualResponse := output

			// get current directory
			_, filename, _, ok := runtime.Caller(0)
			if !ok {
				t.Fatal("Not able to get current working directory")
			}

			currDir := filepath.Dir(filename)
			testdataDir := filepath.Join(currDir, "testdata")
			// testdataDir := filepath.Join(filepath.Dir(filename), tf.dir, tf.name)
			golden := utils.NewGoldenFile(t, tt.ExpectedResponse, filepath.Join(testdataDir, "check"))

			if *update {
				golden.Write(actualResponse)
			}
			expectedResponse := golden.Load()

			assert.Equal(t, expectedResponse, actualResponse)
		})
		t.Log("PreflightCmdIntegration Test Passed")
	}
}

// restoreCheckCmdSilenceUsage puts checkCmd.SilenceUsage back when the test
// ends. The preflight check sets it before returning ErrPrerequisitesNotMet,
// and cobra reads it only after RunE returns, so it can't be restored inside
// RunE; the test suite reuses checkCmd, so restore it here.
func restoreCheckCmdSilenceUsage(t *testing.T) {
	t.Helper()
	prev := checkCmd.SilenceUsage
	t.Cleanup(func() { checkCmd.SilenceUsage = prev })
}

// startFakeDockerDaemon serves the Docker Engine API ping endpoint on a unix
// socket and returns a DOCKER_HOST value for it, so the Docker check passes
// without a real daemon.
func startFakeDockerDaemon(t *testing.T) string {
	t.Helper()
	// Keep the socket path short: unix socket paths are limited to ~104 bytes.
	dir, err := os.MkdirTemp("", "mctl-docker")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	listener, err := net.Listen("unix", filepath.Join(dir, "docker.sock"))
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/_ping") {
			w.Header().Set("Api-Version", "1.45")
			_, _ = w.Write([]byte("OK"))
			return
		}
		http.NotFound(w, r)
	})}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })

	return "unix://" + listener.Addr().String()
}

// closedDockerHost returns a Docker TCP endpoint that refuses connections on
// every platform, simulating a stopped daemon without relying on unix sockets.
func closedDockerHost(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	assert.NoError(t, err)
	addr := listener.Addr().String()
	assert.NoError(t, listener.Close())
	return "tcp://" + addr
}

func TestPreflightCheckFailsWhenPrerequisitesNotMet(t *testing.T) {
	setupContextTestEnv(t)
	restoreCheckCmdSilenceUsage(t)
	buf := setupSystemOutCmdTest(t)
	// Point the Docker client at a socket that does not exist so the Docker
	// check fails the same way on every machine, including CI runners that
	// have Docker.
	t.Setenv("DOCKER_HOST", "unix://"+filepath.Join(t.TempDir(), "no-docker.sock"))
	// The Kubernetes checks still run after Docker fails; keep them off any
	// real cluster, as in the passing-path test.
	t.Setenv("KUBECONFIG", filepath.Join(t.TempDir(), "missing-kubeconfig"))
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	t.Cleanup(func() {
		failure = 0
		systemCheckFlags = cmdSystemCheckFlags{}
	})

	SystemCmd.SetArgs([]string{"check", "--preflight"})
	err := SystemCmd.Execute()

	assert.Contains(t, buf.String(), "Meshery prerequisites not met")
	assert.Error(t, err)
	assert.Equal(t, ErrPrerequisitesNotMetCode, errors.GetCode(err))
}

// The test context's platform is docker, so only the Docker check counts:
// with Docker reachable, the preflight passes even though the Kubernetes
// checks fail. The CI integration jobs rely on this path exiting 0.
func TestPreflightCheckPassesWhenOnlyOtherPlatformChecksFail(t *testing.T) {
	if utils.RerunWithoutDockerTLSEnv(t) {
		return
	}
	if runtime.GOOS == "windows" {
		t.Skip("the fake Docker daemon listens on a unix socket")
	}
	setupContextTestEnv(t)
	restoreCheckCmdSilenceUsage(t)
	buf := setupSystemOutCmdTest(t)
	t.Setenv("DOCKER_HOST", startFakeDockerDaemon(t))
	// A kubeconfig that does not exist makes the Kubernetes checks fail on
	// every machine. MeshKit tries the in-cluster config first, so also unset
	// KUBERNETES_SERVICE_HOST in case the tests run inside a pod.
	t.Setenv("KUBECONFIG", filepath.Join(t.TempDir(), "missing-kubeconfig"))
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	t.Cleanup(func() {
		failure = 0
		systemCheckFlags = cmdSystemCheckFlags{}
	})

	SystemCmd.SetArgs([]string{"check", "--preflight"})
	err := SystemCmd.Execute()

	output := buf.String()
	assert.Contains(t, output, "✓ Docker is running")
	assert.Contains(t, output, "!! cannot initialize Kubernetes client")
	assert.Contains(t, output, "Meshery prerequisites met")
	assert.NoError(t, err)
}

// When Docker answers with an error or never answers, system check must show the
// real reason, count the failure and carry on with the other checks.
func TestSystemCheckShowsDockerPingError(t *testing.T) {
	if utils.RerunWithoutDockerTLSEnv(t) {
		return
	}

	tlsServer := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(tlsServer.Close)
	// Accepts connections but never replies.
	silent, err := net.Listen("tcp", "127.0.0.1:0")
	assert.NoError(t, err)
	t.Cleanup(func() { _ = silent.Close() })

	tests := []struct {
		name string
		addr string
		want string
	}{
		{name: "Docker answers with an error", addr: tlsServer.Listener.Addr().String(), want: "Client sent an HTTP request to an HTTPS server"},
		{name: "Docker never answers", addr: silent.Addr().String(), want: "context deadline exceeded"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setupContextTestEnv(t)
			buf := setupSystemOutCmdTest(t)
			previousTimeout := dockerPingTimeout
			dockerPingTimeout = 500 * time.Millisecond
			previousFailure := failure
			failure = 0
			t.Cleanup(func() { dockerPingTimeout, failure = previousTimeout, previousFailure })
			t.Setenv("DOCKER_CONTEXT", "")
			t.Setenv("DOCKER_HOST", "tcp://"+tt.addr)

			hc, err := NewHealthChecker(&HealthCheckOptions{PrintLogs: true})
			assert.NoError(t, err)

			assert.NoError(t, hc.runDockerHealthChecks())
			assert.Contains(t, buf.String(), tt.want)
			assert.NotContains(t, buf.String(), "Docker is not running")
			assert.Equal(t, 1, failure)
		})
	}
}

// Broken Docker settings must show the real error. Offering to start Docker
// only makes sense when the settings are fine and Docker is stopped.
func TestPreRunDockerCheckFailure(t *testing.T) {
	if utils.RerunWithoutDockerTLSEnv(t) {
		return
	}

	tests := []struct {
		name          string
		dockerContext string
		stopped       bool
		tlsMismatch   bool
		wantPrompt    bool
		wantCode      string
		wantErr       string
	}{
		{name: "missing context returns the real error", dockerContext: "missing", wantCode: ErrDockerContextCode, wantErr: `context "missing": context not found`},
		{name: "Docker that answers with an error returns the real error", tlsMismatch: true, wantCode: ErrDockerContextCode, wantErr: "Client sent an HTTP request to an HTTPS server"},
		{name: "stopped Docker still offers to start it", stopped: true, wantPrompt: true, wantCode: ErrDockerStartCode, wantErr: "failed to start Docker"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setupContextTestEnv(t)
			buf := setupSystemOutCmdTest(t)

			previousDir := dockerconfig.Dir()
			dockerconfig.SetDir(t.TempDir())
			t.Cleanup(func() { dockerconfig.SetDir(previousDir) })
			t.Setenv("DOCKER_CONTEXT", tt.dockerContext)
			t.Setenv("DOCKER_HOST", "")
			if tt.stopped {
				t.Setenv("DOCKER_HOST", closedDockerHost(t))
			}
			if tt.tlsMismatch {
				server := httptest.NewTLSServer(http.NotFoundHandler())
				t.Cleanup(server.Close)
				t.Setenv("DOCKER_HOST", "tcp://"+server.Listener.Addr().String())
			}

			prompted, err := runPreRunDockerCheck(t)

			assert.Equal(t, tt.wantCode, errors.GetCode(err))
			assert.ErrorContains(t, err, tt.wantErr)
			assert.NotContains(t, fmt.Sprint(err), "Meshery is not running locally")
			assert.Equal(t, tt.wantPrompt, prompted)
			assert.Equal(t, tt.wantPrompt, strings.Contains(buf.String(), "Docker is not running"))
		})
	}
}

func TestPreRunDockerCheckCallsStartDockerDaemon(t *testing.T) {
	if utils.RerunWithoutDockerTLSEnv(t) {
		return
	}
	setupContextTestEnv(t)
	setupSystemOutCmdTest(t)

	previousDir := dockerconfig.Dir()
	dockerconfig.SetDir(t.TempDir())
	t.Cleanup(func() { dockerconfig.SetDir(previousDir) })
	t.Setenv("DOCKER_CONTEXT", "")
	t.Setenv("DOCKER_HOST", closedDockerHost(t))
	previousFailure := failure
	failure = 0
	t.Cleanup(func() { failure = previousFailure })

	previousStarter := startDockerDaemonForHealthCheck
	called := 0
	var gotSubcommand string
	startDockerDaemonForHealthCheck = func(subcommand string) error {
		called++
		gotSubcommand = subcommand
		return nil
	}
	t.Cleanup(func() { startDockerDaemonForHealthCheck = previousStarter })

	hc, err := NewHealthChecker(&HealthCheckOptions{IsPreRunE: true, Subcommand: "start"})
	assert.NoError(t, err)
	if err == nil {
		err = hc.runDockerHealthChecks()
	}
	assert.NoError(t, err)
	assert.Equal(t, 1, called)
	assert.Equal(t, "start", gotSubcommand)
	assert.Zero(t, failure)
}

// runPreRunDockerCheck runs the Docker check that comes before a command and reports
// whether it offered to start Docker.
func runPreRunDockerCheck(t *testing.T) (bool, error) {
	t.Helper()
	// Answer no, so the test never starts Docker.
	previousSilent := utils.SilentFlag
	utils.SilentFlag = false
	t.Cleanup(func() { utils.SilentFlag = previousSilent })
	stdinR, stdinW, err := os.Pipe()
	assert.NoError(t, err)
	_, _ = stdinW.WriteString("n\n")
	_ = stdinW.Close()
	stdoutR, stdoutW, err := os.Pipe()
	assert.NoError(t, err)
	stdin, stdout := os.Stdin, os.Stdout
	os.Stdin, os.Stdout = stdinR, stdoutW
	t.Cleanup(func() {
		os.Stdin, os.Stdout = stdin, stdout
		_ = stdinR.Close()
		_ = stdoutR.Close()
	})

	hc, err := NewHealthChecker(&HealthCheckOptions{IsPreRunE: true, Subcommand: "status"})
	assert.NoError(t, err)
	err = hc.runDockerHealthChecks()

	os.Stdout = stdout
	_ = stdoutW.Close()
	printed, readErr := io.ReadAll(stdoutR)
	assert.NoError(t, readErr)
	return strings.Contains(string(printed), "Start Docker now"), err
}

// useTLSDocker makes a TLS server the active docker context, with the given files
// as its TLS settings.
func useTLSDocker(t *testing.T, server *httptest.Server, files map[string][]byte) {
	t.Helper()
	dir := t.TempDir()
	previousDir := dockerconfig.Dir()
	dockerconfig.SetDir(dir)
	t.Cleanup(func() { dockerconfig.SetDir(previousDir) })
	t.Setenv("DOCKER_HOST", "")

	sum := sha256.Sum256([]byte("tls"))
	id := hex.EncodeToString(sum[:])
	write := func(path string, data []byte) {
		assert.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		assert.NoError(t, os.WriteFile(path, data, 0o600))
	}
	write(filepath.Join(dir, "config.json"), []byte(`{"currentContext":"tls"}`))
	write(filepath.Join(dir, "contexts", "meta", id, "meta.json"),
		[]byte(`{"Name":"tls","Metadata":{},"Endpoints":{"docker":{"Host":"tcp://`+server.Listener.Addr().String()+`"}}}`))
	for name, data := range files {
		write(filepath.Join(dir, "contexts", "tls", id, "docker", name), data)
	}
}

// requireClientCert makes a server that needs a client certificate the active docker
// context, without giving it one.
func requireClientCert(t *testing.T, version uint16) {
	t.Helper()
	server := httptest.NewUnstartedServer(http.NotFoundHandler())
	server.TLS = &tls.Config{ClientAuth: tls.RequireAnyClientCert, MinVersion: version, MaxVersion: version}
	server.StartTLS()
	t.Cleanup(server.Close)
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	useTLSDocker(t, server, map[string][]byte{"ca.pem": ca})
}

// startResettingServer resets every connection after reading the request.
func startResettingServer(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	assert.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_, _ = conn.Read(make([]byte, 4096))
			_ = conn.(*net.TCPConn).SetLinger(0)
			_ = conn.Close()
		}
	}()
	return listener.Addr().String()
}

// Permission and certificate errors must be shown instead of offering to start Docker.
func TestDockerCheckAccess(t *testing.T) {
	if utils.RerunWithoutDockerTLSEnv(t) {
		return
	}

	tests := []struct {
		name       string
		setup      func(t *testing.T)
		wantPrompt bool
		wantErr    string
	}{
		{name: "reachable", setup: func(t *testing.T) {
			t.Setenv("DOCKER_HOST", startFakeDockerDaemon(t))
		}},
		{name: "stopped", wantPrompt: true, setup: func(t *testing.T) {
			t.Setenv("DOCKER_HOST", closedDockerHost(t))
		}},
		{name: "connection reset", wantPrompt: true, setup: func(t *testing.T) {
			t.Setenv("DOCKER_HOST", "tcp://"+startResettingServer(t))
		}},
		{name: "no permission on the socket", wantErr: "permission denied", setup: func(t *testing.T) {
			if runtime.GOOS == "windows" || os.Geteuid() == 0 {
				t.Skip("needs a user that socket permissions apply to")
			}
			host := startFakeDockerDaemon(t)
			assert.NoError(t, os.Chmod(strings.TrimPrefix(host, "unix://"), 0))
			t.Setenv("DOCKER_HOST", host)
		}},
		{name: "missing client certificate, TLS 1.2", wantErr: "remote error: tls", setup: func(t *testing.T) {
			requireClientCert(t, tls.VersionTLS12)
		}},
		{name: "missing client certificate, TLS 1.3", wantErr: "remote error: tls", setup: func(t *testing.T) {
			requireClientCert(t, tls.VersionTLS13)
		}},
		{name: "untrusted Docker certificate", wantErr: "failed to verify certificate", setup: func(t *testing.T) {
			server := httptest.NewTLSServer(http.NotFoundHandler())
			t.Cleanup(server.Close)
			// Any file turns TLS on. Without a ca.pem the server isn't trusted.
			useTLSDocker(t, server, map[string][]byte{"cert.pem": nil})
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setupContextTestEnv(t)
			t.Setenv("DOCKER_CONTEXT", "")
			tt.setup(t)
			buf := setupSystemOutCmdTest(t)
			previousFailure := failure
			t.Cleanup(func() { failure = previousFailure })

			prompted, err := runPreRunDockerCheck(t)
			assert.Equal(t, tt.wantPrompt, prompted)
			switch {
			case tt.wantPrompt:
				assert.Equal(t, ErrDockerStartCode, errors.GetCode(err))
			case tt.wantErr != "":
				assert.Equal(t, ErrDockerContextCode, errors.GetCode(err))
				assert.ErrorContains(t, err, tt.wantErr)
			default:
				assert.NoError(t, err)
			}

			// The same through `system check`.
			buf.Reset()
			failure = 0
			hc, err := NewHealthChecker(&HealthCheckOptions{PrintLogs: true})
			assert.NoError(t, err)
			assert.NoError(t, hc.runDockerHealthChecks())
			assert.Equal(t, tt.wantPrompt, strings.Contains(buf.String(), "Docker is not running"))
			assert.Contains(t, buf.String(), tt.wantErr)
			reachable := !tt.wantPrompt && tt.wantErr == ""
			assert.Equal(t, reachable, strings.Contains(buf.String(), "Docker is running"))
			assert.Equal(t, reachable, failure == 0)
		})
	}
}

func TestIsDockerAccessError(t *testing.T) {
	remoteErr := &net.OpError{Op: "remote error", Err: fmt.Errorf("tls: bad certificate")}

	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "permission", err: &net.OpError{Op: "dial", Err: os.NewSyscallError("connect", syscall.EACCES)}, want: true},
		{name: "certificate verification", err: &tls.CertificateVerificationError{Err: x509.UnknownAuthorityError{}}, want: true},
		{name: "remote error", err: remoteErr, want: true},
		{name: "remote error inside another OpError", err: &net.OpError{Op: "read", Err: remoteErr}, want: true},
		{name: "certificate rejected by an HTTPS proxy", err: pingThroughRejectingProxy(t), want: true},
		{name: "connection refused", err: &net.OpError{Op: "dial", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, isDockerAccessError(fmt.Errorf("error during connect: %w", tt.err)))
		})
	}
}

// pingThroughRejectingProxy returns the error from pinging Docker through an HTTPS
// proxy that needs a client certificate.
func pingThroughRejectingProxy(t *testing.T) error {
	t.Helper()
	proxy := httptest.NewUnstartedServer(http.NotFoundHandler())
	// With TLS 1.2 the rejection is always part of the handshake.
	proxy.TLS = &tls.Config{ClientAuth: tls.RequireAnyClientCert, MaxVersion: tls.VersionTLS12}
	proxy.StartTLS()
	t.Cleanup(proxy.Close)

	proxyURL, err := url.Parse(proxy.URL)
	assert.NoError(t, err)
	roots := x509.NewCertPool()
	roots.AddCert(proxy.Certificate())
	cli, err := dockerclient.NewClientWithOpts(
		dockerclient.WithHost("tcp://docker.invalid:2376"),
		dockerclient.WithHTTPClient(&http.Client{Transport: &http.Transport{
			Proxy:           http.ProxyURL(proxyURL),
			TLSClientConfig: &tls.Config{RootCAs: roots},
		}}),
	)
	assert.NoError(t, err)
	t.Cleanup(func() { _ = cli.Close() })

	_, err = cli.Ping(context.Background())
	assert.ErrorContains(t, err, "proxyconnect")
	return err
}

// With a remote Meshery endpoint, `system check` fails when Docker refuses access.
// If Docker answers with an error or times out, the check carries on.
func TestSystemCheckRemoteEndpoint(t *testing.T) {
	if utils.RerunWithoutDockerTLSEnv(t) {
		return
	}

	tests := []struct {
		name     string
		setup    func(t *testing.T)
		want     string
		wantFail bool
	}{
		{name: "no permission on the socket", want: "permission denied", wantFail: true, setup: func(t *testing.T) {
			if runtime.GOOS == "windows" || os.Geteuid() == 0 {
				t.Skip("needs a user that socket permissions apply to")
			}
			host := startFakeDockerDaemon(t)
			assert.NoError(t, os.Chmod(strings.TrimPrefix(host, "unix://"), 0))
			t.Setenv("DOCKER_HOST", host)
		}},
		{name: "missing client certificate", want: "remote error: tls", wantFail: true, setup: func(t *testing.T) {
			requireClientCert(t, tls.VersionTLS12)
		}},
		{name: "Docker answers with an error", want: "Client sent an HTTP request to an HTTPS server", setup: func(t *testing.T) {
			server := httptest.NewTLSServer(http.NotFoundHandler())
			t.Cleanup(server.Close)
			t.Setenv("DOCKER_HOST", "tcp://"+server.Listener.Addr().String())
		}},
		{name: "Docker never answers", want: "context deadline exceeded", setup: func(t *testing.T) {
			silent, err := net.Listen("tcp", "127.0.0.1:0")
			assert.NoError(t, err)
			t.Cleanup(func() { _ = silent.Close() })
			t.Setenv("DOCKER_HOST", "tcp://"+silent.Addr().String())
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setupContextTestEnv(t)
			t.Setenv("DOCKER_CONTEXT", "")
			tt.setup(t)
			buf := setupSystemOutCmdTest(t)
			previousTimeout, previousFailure := dockerPingTimeout, failure
			dockerPingTimeout = 500 * time.Millisecond
			t.Cleanup(func() { dockerPingTimeout, failure = previousTimeout, previousFailure })

			hc, err := NewHealthChecker(&HealthCheckOptions{PrintLogs: true, RunDockerChecks: true})
			assert.NoError(t, err)
			hc.context.Endpoint = "http://203.0.113.5:9081"

			err = hc.Run()
			if tt.wantFail {
				assert.Equal(t, ErrDockerContextCode, errors.GetCode(err))
				assert.ErrorContains(t, err, tt.want)
			} else {
				assert.NoError(t, err)
				assert.Contains(t, buf.String(), tt.want)
			}
		})
	}
}

// A missing Docker context must not stop `system check` early, even when
// Meshery runs on a remote endpoint.
func TestPreflightCheckContinuesAfterMissingDockerContext(t *testing.T) {
	setupContextTestEnv(t)
	restoreCheckCmdSilenceUsage(t)
	buf := setupSystemOutCmdTest(t)

	previousDir := dockerconfig.Dir()
	dockerconfig.SetDir(t.TempDir())
	t.Cleanup(func() { dockerconfig.SetDir(previousDir) })
	t.Setenv("DOCKER_HOST", "")
	t.Setenv("DOCKER_CONTEXT", "missing")
	t.Setenv("KUBECONFIG", filepath.Join(t.TempDir(), "missing-kubeconfig"))
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	t.Cleanup(func() { failure = 0 })

	hc, err := NewHealthChecker(&HealthCheckOptions{PrintLogs: true, Subcommand: "check"})
	assert.NoError(t, err)
	hc.context.Endpoint = "http://203.0.113.5:9081"

	assert.NoError(t, hc.RunPreflightHealthChecks())

	output := buf.String()
	assert.Contains(t, output, `context "missing": context not found`)
	assert.Contains(t, output, "!! cannot initialize Kubernetes client")
}

func TestCheckCmdArgs(t *testing.T) {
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
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", checkUsageMsg)),
		},
		{
			Name:          "invalid with multiple unexpected positional arguments",
			Args:          []string{"arg1", "arg2"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", checkUsageMsg)),
		},
	}

	for _, tt := range tests {
		t.Run(tt.Name, func(t *testing.T) {
			err := checkCmd.Args(checkCmd, tt.Args)
			if tt.ExpectError {
				assert.Error(t, err)
				assert.Equal(t, utils.ErrInvalidArgumentCode, errors.GetCode(err))
				utils.AssertMeshkitErrorsEqual(t, err, tt.ExpectedError)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}
