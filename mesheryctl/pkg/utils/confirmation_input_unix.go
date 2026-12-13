//go:build unix

package utils

import (
	"os"

	"golang.org/x/sys/unix"
)

func (input confirmationInput) Read(p []byte) (int, error) {
	fd := int32(input.file.Fd())
	if fd < 0 {
		return 0, os.ErrClosed
	}
	fds := []unix.PollFd{{Fd: fd, Events: unix.POLLIN}}

	const pollTimeoutMS = 100
	for input.ctx.Err() == nil {
		ready, err := unix.Poll(fds, pollTimeoutMS)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return 0, err
		}
		if ready != 0 {
			if err := input.ctx.Err(); err != nil {
				return 0, err
			}
			return input.file.Read(p)
		}
	}
	return 0, input.ctx.Err()
}
