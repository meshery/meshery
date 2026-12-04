package utils

import (
	"context"
	"errors"
	"runtime"
	"time"

	"golang.org/x/sys/windows"
)

var cancelConfirmationIO = windows.NewLazySystemDLL("kernel32.dll").NewProc("CancelSynchronousIo")

func (input confirmationInput) Read(p []byte) (int, error) {
	if err := input.ctx.Err(); err != nil {
		return 0, err
	}
	// The runtime cancels overlapped reads on pollable files when the deadline passes.
	if err := input.file.SetReadDeadline(time.Time{}); err == nil {
		defer input.file.SetReadDeadline(time.Time{})
		return input.readWithCancel(p, func(<-chan struct{}) {
			_ = input.file.SetReadDeadline(time.Now())
		})
	}

	// Console and synchronous pipe reads need cancellation on the issuing thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	thread, err := windows.OpenThread(windows.THREAD_TERMINATE, false, windows.GetCurrentThreadId())
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(thread)
	if err := cancelConfirmationIO.Find(); err != nil {
		return 0, err
	}
	return input.readWithCancel(p, func(done <-chan struct{}) {
		cancelConfirmationRead(thread, done)
	})
}

func (input confirmationInput) readWithCancel(p []byte, cancelRead func(<-chan struct{})) (int, error) {
	done := make(chan struct{})
	canceled := make(chan struct{})
	stop := context.AfterFunc(input.ctx, func() {
		defer close(canceled)
		cancelRead(done)
	})
	n, err := input.file.Read(p)
	close(done)
	if !stop() {
		<-canceled
	}
	if ctxErr := input.ctx.Err(); ctxErr != nil {
		return 0, ctxErr
	}
	return n, err
}

func cancelConfirmationRead(thread windows.Handle, done <-chan struct{}) {
	// Cancellation can arrive before Read reaches the kernel.
	retry := time.NewTicker(10 * time.Millisecond)
	defer retry.Stop()
	for {
		select {
		case <-done:
			return
		default:
		}
		result, _, err := cancelConfirmationIO.Call(uintptr(thread))
		if result != 0 || !errors.Is(err, windows.ERROR_NOT_FOUND) {
			return
		}
		select {
		case <-done:
			return
		case <-retry.C:
		}
	}
}
