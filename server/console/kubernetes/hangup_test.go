package kubernetes

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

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

func TestShellReportsItsProcessID(t *testing.T) {
	const announcement = "\x1b_meshery-shell=4321\x1b\\"

	cases := map[string]struct {
		chunks []string
		want   int
	}{
		"in one write":               {[]string{announcement + "$ "}, 4321},
		"split across writes":        {[]string{announcement[:3], announcement[3:], "$ "}, 4321},
		"after input echoed early":   {[]string{"12", announcement, "$ "}, 4321},
		"never announced":            {[]string{"$ ", strings.Repeat("output 12\n", 1000)}, 0},
		"announced by a later shell": {[]string{strings.Repeat("output\n", 1000), announcement}, 0},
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
			if shell.pid != tc.want {
				t.Errorf("pid = %d, want %d", shell.pid, tc.want)
			}
			if got, want := client.String(), strings.Join(tc.chunks, ""); got != want {
				t.Errorf("client received %d bytes, want the shell's %d bytes unchanged", len(got), len(want))
			}
		})
	}
}
