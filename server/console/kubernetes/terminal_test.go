package kubernetes

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/meshery/meshery/server/console"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/remotecommand"
	k8sclient "k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

// Channels of the exec WebSocket protocol, and the signal that closes one.
const (
	stdinChannel  = 0
	stdoutChannel = 1
	statusChannel = 3
	closeSignal   = 255
)

// execution is one command a cluster was asked to run.
type execution struct {
	cmd    *exec.Cmd
	exited chan struct{}
}

// cluster stands in for the API server and the container runtime behind it. It
// runs the commands it is asked to exec on this machine and, like Kubernetes,
// leaves them running when the connection drops. Like containerd and Docker, it
// stops forwarding a terminal's output once its stdin is closed.
type cluster struct {
	// startDelay is how long an exec'd command takes to start.
	startDelay time.Duration
	requested  chan struct{}

	mu   sync.Mutex
	runs []execution
}

func newCluster(t *testing.T, startDelay time.Duration) (*cluster, *driver) {
	t.Helper()
	c := &cluster{startDelay: startDelay, requested: make(chan struct{}, 10)}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/exec") {
			c.exec(t, w, r)
			return
		}
		web := pod("web", "default", corev1.PodRunning, "app")
		web.TypeMeta = metav1.TypeMeta{APIVersion: "v1", Kind: "Pod"}
		web.Status.ContainerStatuses = []corev1.ContainerStatus{{
			Name: "app", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
		}}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(web)
	}))
	t.Cleanup(func() {
		server.Close()
		for _, run := range c.executions() {
			_ = syscall.Kill(-run.cmd.Process.Pid, syscall.SIGKILL)
			<-run.exited
		}
	})

	config := rest.Config{Host: server.URL}
	clientset, err := k8sclient.NewForConfig(&config)
	if err != nil {
		t.Fatal(err)
	}
	return c, &driver{clientset: clientset, restConfig: config}
}

func (c *cluster) executions() []execution {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]execution(nil), c.runs...)
}

func (c *cluster) exec(t *testing.T, w http.ResponseWriter, r *http.Request) {
	upgrader := websocket.Upgrader{Subprotocols: []string{remotecommand.StreamProtocolV5Name}}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		t.Errorf("upgrading exec: %v", err)
		return
	}
	defer func() { _ = conn.Close() }()
	c.requested <- struct{}{}

	argv := r.URL.Query()["command"]
	run := execution{cmd: exec.Command(argv[0], argv[1:]...), exited: make(chan struct{})}
	run.cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	stdin, err := run.cmd.StdinPipe()
	if err != nil {
		t.Error(err)
		return
	}
	var writing sync.Mutex
	send := func(channel byte, payload []byte) {
		writing.Lock()
		defer writing.Unlock()
		_ = conn.WriteMessage(websocket.BinaryMessage, append([]byte{channel}, payload...))
	}
	var detached atomic.Bool
	run.cmd.Stdout = writerFunc(func(p []byte) (int, error) {
		if !detached.Load() {
			send(stdoutChannel, p)
		}
		return len(p), nil
	})
	go func() {
		for {
			_, message, err := conn.ReadMessage()
			if err != nil {
				return
			}
			switch {
			case message[0] == stdinChannel:
				_, _ = stdin.Write(message[1:])
			case bytes.Equal(message, []byte{closeSignal, stdinChannel}):
				detached.Store(true)
			}
		}
	}()
	time.Sleep(c.startDelay)

	c.mu.Lock()
	err = run.cmd.Start()
	if err == nil {
		c.runs = append(c.runs, run)
	}
	c.mu.Unlock()
	if err != nil {
		t.Errorf("starting %q: %v", argv, err)
		return
	}

	status := metav1.Status{Status: metav1.StatusSuccess}
	if err := run.cmd.Wait(); err != nil {
		status = metav1.Status{Status: metav1.StatusFailure, Message: err.Error()}
	}
	close(run.exited)
	payload, _ := json.Marshal(status)
	send(statusChannel, payload)
	_ = conn.WriteControl(websocket.CloseMessage,
		websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second))
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// client is the browser's end of a terminal.
type client struct {
	io.Writer
	leave    context.CancelFunc
	output   chan string
	returned chan error
}

func openTerminal(t *testing.T, d *driver, command ...string) *client {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	stdin, typed := io.Pipe()
	c := &client{Writer: typed, output: make(chan string, 100), returned: make(chan error, 1)}
	c.leave = func() {
		_ = typed.Close()
		cancel()
	}
	t.Cleanup(c.leave)
	go func() {
		c.returned <- d.OpenTerminal(ctx, console.TargetRef{Resource: "pod", Namespace: "default", Name: "web"},
			console.TerminalOptions{Command: command},
			console.TerminalIO{
				Stdin: stdin,
				Stdout: writerFunc(func(p []byte) (int, error) {
					c.output <- string(p)
					return len(p), nil
				}),
				Resize: make(chan console.TerminalSize),
			})
	}()
	return c
}

// run types a command and waits for the output it should print.
func (c *client) run(t *testing.T, command, want string) {
	t.Helper()
	if _, err := io.WriteString(c, command+"\n"); err != nil {
		t.Fatal(err)
	}
	var got strings.Builder
	for !strings.Contains(got.String(), want) {
		select {
		case chunk := <-c.output:
			got.WriteString(chunk)
		case <-time.After(5 * time.Second):
			t.Fatalf("output = %q, want it to contain %q", got.String(), want)
		}
	}
}

func waitFor[T any](t *testing.T, done <-chan T, what string) T {
	t.Helper()
	select {
	case value := <-done:
		return value
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
		panic("unreachable")
	}
}

func TestClosingTerminalEndsItsShell(t *testing.T) {
	cluster, d := newCluster(t, 0)
	terminal := openTerminal(t, d)
	terminal.run(t, "echo ready", "ready")

	terminal.leave()
	if err := waitFor(t, terminal.returned, "the terminal to close"); err != nil {
		t.Errorf("OpenTerminal = %v, want nil after the client left", err)
	}
	waitFor(t, cluster.executions()[0].exited, "the shell to end")
}

// A quick container switch closes the terminal while its shell is starting.
func TestClosingTerminalEndsShellThatIsStillStarting(t *testing.T) {
	cluster, d := newCluster(t, 300*time.Millisecond)
	terminal := openTerminal(t, d)
	waitFor(t, cluster.requested, "the exec request")

	terminal.leave()
	if err := waitFor(t, terminal.returned, "the terminal to close"); err != nil {
		t.Errorf("OpenTerminal = %v, want nil after the client left", err)
	}
	runs := cluster.executions()
	if len(runs) == 0 {
		t.Fatal("the terminal was closed without waiting for the shell it had started")
	}
	waitFor(t, runs[0].exited, "the shell to end")
}

// Once the shell has exited, its process ID may belong to another process.
func TestExitedShellIsNotSignalled(t *testing.T) {
	cluster, d := newCluster(t, 0)
	terminal := openTerminal(t, d)
	terminal.run(t, "echo bye; exit", "bye")

	if err := waitFor(t, terminal.returned, "the terminal to close"); err != nil {
		t.Errorf("OpenTerminal = %v, want nil for a shell that exited with 0", err)
	}
	terminal.leave()
	if runs := cluster.executions(); len(runs) != 1 {
		t.Errorf("the cluster ran %d commands, want only the shell", len(runs))
	}
}

func TestShellReportsItsProcessID(t *testing.T) {
	out, err := exec.Command(defaultShellCommand[0], defaultShellCommand[1:]...).Output()
	if err != nil {
		t.Fatal(err)
	}
	announcement := string(out)

	cases := map[string]struct {
		chunks []string
		want   bool
	}{
		"in one write":               {[]string{announcement + "$ "}, true},
		"split across writes":        {[]string{announcement[:3], announcement[3:], "$ "}, true},
		"after input echoed early":   {[]string{"12", announcement, "$ "}, true},
		"never announced":            {[]string{"$ ", strings.Repeat("output 12\n", 1000)}, false},
		"announced by a later shell": {[]string{strings.Repeat("output\n", 1000), announcement}, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			var client bytes.Buffer
			shell := newShellOutput(&client)
			for _, chunk := range tc.chunks {
				if n, err := shell.Write([]byte(chunk)); n != len(chunk) || err != nil {
					t.Fatalf("Write = %d, %v, want %d, nil", n, err, len(chunk))
				}
			}
			waitFor(t, shell.announced, "the shell's first output to be read")
			if got := shell.pid > 1; got != tc.want {
				t.Errorf("pid = %d, want one: %v", shell.pid, tc.want)
			}
			if got, want := client.String(), strings.Join(tc.chunks, ""); got != want {
				t.Errorf("client received %d bytes, want the shell's %d bytes unchanged", len(got), len(want))
			}
		})
	}
}
