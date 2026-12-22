//go:build unix

package utils

import (
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// TestResolveSVGDoesNotBlockOnFIFO verifies that a named pipe inside the SVG
// directory is rejected before it is opened, since opening it would block.
func TestResolveSVGDoesNotBlockOnFIFO(t *testing.T) {
	setupSVGTree(t)
	if err := syscall.Mkfifo(filepath.Join(UI, "istio", "color", "fifo-color.svg"), 0o644); err != nil {
		t.Skipf("mkfifo unavailable: %v", err)
	}
	done := make(chan string, 1)
	go func() { done <- resolveSVG(svgAPIPrefix + "/istio/color/fifo-color.svg") }()
	select {
	case got := <-done:
		if got != "" {
			t.Errorf("FIFO resolved to %q, want blank", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("resolveSVG blocked on a FIFO")
	}
}
