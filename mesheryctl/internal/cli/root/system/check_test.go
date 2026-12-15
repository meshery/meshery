package system

import (
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshkit/errors"
	"github.com/stretchr/testify/assert"
)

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
