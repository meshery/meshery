package adapter

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"github.com/briandowns/spinner"
	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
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

// TestOperationSpinnerReportsSuccessOnlyOnSuccess runs each adapter operation
// command with a spinner on a real terminal, and checks that the success
// message is printed when the operation request succeeds and not when it fails.
func TestOperationSpinnerReportsSuccessOnlyOnSuccess(t *testing.T) {
	utils.SetupContextEnv(t)
	utils.StartMockery(t)
	defer utils.StopMockery(t)
	testContext := utils.NewTestHelper(t)

	_, filename, _, ok := runtime.Caller(0)
	require.True(t, ok)
	fixturesDir := filepath.Join(filepath.Dir(filename), "fixtures")
	utils.TokenFlag = filepath.Join(fixturesDir, "token.golden")

	tty := openPtyTerminal(t)
	var out *syncBuffer
	original := newOperationSpinner
	newOperationSpinner = func(suffix, finalMsg string) *spinner.Spinner {
		s := original(suffix, finalMsg)
		s.WriterFile = tty
		s.Writer = out
		return s
	}
	t.Cleanup(func() { newOperationSpinner = original })

	commands := []struct {
		name       string
		args       []string
		successMsg string
	}{
		{"deploy", []string{"deploy", "linkerd"}, "LINKERD infrastructure deployed"},
		{"remove", []string{"remove", "linkerd"}, "LINKERD infrastructure removed"},
		{"validate", []string{"validate", "istio", "--adapter", "meshery-istio", "--spec", "smi"}, "ISTIO validation successful"},
	}
	syncResponse := utils.NewGoldenFile(t, "sync.golden", fixturesDir).Load()
	operationResponse := utils.NewGoldenFile(t, "deploy.golden", fixturesDir).Load()

	for _, cmd := range commands {
		for _, status := range []int{200, 500} {
			t.Run(fmt.Sprintf("%s returns %d", cmd.name, status), func(t *testing.T) {
				httpmock.Reset()
				httpmock.RegisterResponder("GET", testContext.BaseURL+"/api/system/sync",
					httpmock.NewStringResponder(200, syncResponse))
				httpmock.RegisterResponder("POST", testContext.BaseURL+"/api/system/adapter/operation",
					httpmock.NewStringResponder(status, operationResponse))
				out = &syncBuffer{}
				_ = utils.SetupMeshkitLoggerTesting(t, false)

				AdapterCmd.SetArgs(cmd.args)
				err := AdapterCmd.Execute()

				if status == 200 {
					require.NoError(t, err)
					assert.Contains(t, out.String(), cmd.successMsg)
					return
				}
				require.Error(t, err)
				assert.NotContains(t, out.String(), cmd.successMsg)
			})
		}
	}
}
