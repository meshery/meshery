//go:build !windows

package main

import (
	"errors"
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/meshery/meshkit/logger"
)

// TestSIGTERMStartsGracefulShutdown sends the process the signal Kubernetes
// stops a Pod with. Untrapped, SIGTERM kills this test binary outright, so a
// regression fails the package rather than this test alone.
func TestSIGTERMStartsGracefulShutdown(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGINT} {
		t.Run(sig.String(), func(t *testing.T) {
			shutdown, stop := notifyShutdown()
			defer stop()

			if err := syscall.Kill(os.Getpid(), sig); err != nil {
				t.Fatalf("failed to signal the test process: %v", err)
			}
			select {
			case got := <-shutdown:
				if got != sig {
					t.Fatalf("received %v, want %v", got, sig)
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("%v did not start a graceful shutdown", sig)
			}
		})
	}
}

func TestListenErrorTriggersGracefulCleanup(t *testing.T) {
	log, err := logger.New("meshery-test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatalf("failed to create test logger: %v", err)
	}
	shutdown := make(chan os.Signal, 1)
	listenErrCh := make(chan error, 1)
	stopped := false
	wantErr := errors.New("listen tcp :9081: bind: address already in use")
	listenErrCh <- wantErr

	gotErr := waitForShutdownOrListenError(shutdown, listenErrCh, func() { stopped = true }, log)
	if !errors.Is(gotErr, wantErr) {
		t.Fatalf("got error %v, want %v", gotErr, wantErr)
	}
	if !stopped {
		t.Fatalf("expected stopShutdownNotify to be called on listener error")
	}
}

func TestShutdownSignalReturnsNilAndStopsNotify(t *testing.T) {
	log, err := logger.New("meshery-test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatalf("failed to create test logger: %v", err)
	}
	shutdown := make(chan os.Signal, 1)
	listenErrCh := make(chan error, 1)
	stopped := false
	shutdown <- syscall.SIGTERM

	gotErr := waitForShutdownOrListenError(shutdown, listenErrCh, func() { stopped = true }, log)
	if gotErr != nil {
		t.Fatalf("got error %v, want nil on shutdown signal", gotErr)
	}
	if !stopped {
		t.Fatalf("expected stopShutdownNotify to be called on shutdown signal")
	}
}
