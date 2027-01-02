package kubernetes

import (
	"context"
	"io"
	"regexp"
	"strconv"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/tools/remotecommand"
)

// Kubernetes leaves an exec'd process running when its connection drops, so a
// shell outlives its terminal unless Meshery ends it. The shell announces its
// process ID when it starts, and hangUp signals that process once the client is
// gone, as closing a terminal window does.

const (
	// announceShell prints the shell's process ID inside an application program
	// command (ESC _ ... ESC \), which terminals do not display. The ID stays
	// valid because the login shell replaces this one with exec.
	announceShell = `printf '\033_meshery-shell=%s\033\\' $$; `

	// announcementLimit is how much output is searched for the announcement. It
	// comes first, but input typed before the shell starts is echoed ahead of it.
	announcementLimit = 4 << 10

	// hangUpTimeout bounds the wait for a starting shell to announce itself, and
	// separately the request that signals it.
	hangUpTimeout = 10 * time.Second

	// hangUpScript signals the program in the terminal's foreground, then the
	// shell whose process ID is $1. The shell alone is not enough: a program
	// started from a nested shell would survive it. In /proc/<pid>/stat the
	// foreground process group is the sixth field after the parenthesised name.
	hangUpScript = `read -r stat < "/proc/$1/stat"
set -- "$1" ${stat##*) }
[ "${7:-0}" -gt 1 ] && kill -HUP "-$7"
kill -HUP "$1"`
)

var shellAnnouncement = regexp.MustCompile(`\x1b_meshery-shell=(\d+)\x1b\\`)

// shellOutput passes a shell's output to the client and picks out the process
// ID the shell announces.
type shellOutput struct {
	client io.Writer
	head   []byte
	// announced is closed once pid is settled. A pid of 0 means the output held
	// no announcement.
	announced chan struct{}
	pid       int
}

func newShellOutput(client io.Writer) *shellOutput {
	return &shellOutput{client: client, announced: make(chan struct{})}
}

func (s *shellOutput) Write(p []byte) (int, error) {
	n, err := s.client.Write(p)
	select {
	case <-s.announced:
		return n, err
	default:
	}

	s.head = append(s.head, p...)
	if match := shellAnnouncement.FindSubmatch(s.head); match != nil {
		s.pid, _ = strconv.Atoi(string(match[1]))
	}
	if s.pid != 0 || len(s.head) > announcementLimit {
		s.head = nil
		close(s.announced)
	}
	// Until then the output must keep coming, even if the client has gone.
	return len(p), nil
}

// outlive returns a context that ends when ctx does, except that it waits for a
// shell that is still starting to announce itself. Without its process ID, that
// shell could not be ended.
func (s *shellOutput) outlive(ctx context.Context) (context.Context, context.CancelFunc) {
	streamCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	go func() {
		select {
		case <-ctx.Done():
		case <-streamCtx.Done():
			return
		}
		select {
		case <-s.announced:
		case <-time.After(hangUpTimeout):
		case <-streamCtx.Done():
		}
		cancel()
	}()
	return streamCtx, cancel
}

// shellInput passes the client's input to a shell, but holds back the end of it
// until the stream is over. client-go closes the remote stdin at EOF, and
// containerd and Docker then stop forwarding a terminal's output, which would
// lose the announcement of a shell that is still starting.
type shellInput struct {
	streamCtx context.Context
	client    io.Reader
}

func (s shellInput) Read(p []byte) (int, error) {
	n, err := s.client.Read(p)
	if n > 0 || err == nil {
		return n, nil
	}
	<-s.streamCtx.Done()
	return 0, err
}

// hangUp ends a shell whose connection is gone, along with the program running
// in it. It is best effort: nobody is left to tell, and the usual failure is
// that the shell or its pod has already ended.
func (d *driver) hangUp(ctx context.Context, namespace, pod, container string, shell *shellOutput) {
	select {
	case <-shell.announced:
	default:
		return
	}
	if shell.pid == 0 {
		return
	}

	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), hangUpTimeout)
	defer cancel()
	executor, err := d.newExecutor(d.execURL(namespace, pod, &corev1.PodExecOptions{
		Container: container,
		Command:   []string{"/bin/sh", "-c", hangUpScript, "sh", strconv.Itoa(shell.pid)},
		Stderr:    true,
	}))
	if err != nil {
		return
	}
	_ = executor.StreamWithContext(ctx, remotecommand.StreamOptions{Stderr: io.Discard})
}
