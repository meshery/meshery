// Copyright Meshery Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package utils

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func writeDockerDesktopExecutable(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("failed to create Docker Desktop fixture directory: %v", err)
	}
	if err := os.WriteFile(path, []byte{}, 0o600); err != nil {
		t.Fatalf("failed to create Docker Desktop fixture executable: %v", err)
	}
	return path
}

func setupWindowsDockerDesktopFixture(t *testing.T) string {
	t.Helper()
	programFiles := t.TempDir()
	t.Setenv("ProgramFiles", programFiles)
	t.Setenv("LocalAppData", "")
	return writeDockerDesktopExecutable(t, filepath.Join(programFiles, "Docker", "Docker", "Docker Desktop.exe"))
}

func setupWindowsLocalAppDataDockerDesktopFixture(t *testing.T) string {
	t.Helper()
	localAppData := t.TempDir()
	t.Setenv("LocalAppData", localAppData)
	return writeDockerDesktopExecutable(t, filepath.Join(localAppData, "Programs", "DockerDesktop", "Docker Desktop.exe"))
}

type fakeDockerDaemonClock struct {
	now   time.Time
	waits []time.Duration
}

func newFakeDockerDaemonClock() *fakeDockerDaemonClock {
	return &fakeDockerDaemonClock{now: time.Unix(0, 0)}
}

func (c *fakeDockerDaemonClock) dependencies(run dockerDaemonRunner) dockerDaemonDependencies {
	return dockerDaemonDependencies{
		run:   run,
		sleep: c.sleep,
		now:   c.nowFunc,
	}
}

func (c *fakeDockerDaemonClock) nowFunc() time.Time {
	return c.now
}

func (c *fakeDockerDaemonClock) sleep(d time.Duration) {
	c.waits = append(c.waits, d)
	c.now = c.now.Add(d)
}

func TestStartDockerDaemonDispatchesByOS(t *testing.T) {
	tests := []struct {
		name         string
		goos         string
		setup        func(t *testing.T) [][]string
		wantCommands [][]string
		wantErr      string
	}{
		{
			name: "linux starts the docker service with sudo",
			goos: "linux",
			wantCommands: [][]string{
				{"sudo", "service", "docker", "start"},
				{"docker", "ps"},
			},
		},
		{
			name: "darwin opens Docker Desktop and verifies the daemon",
			goos: "darwin",
			wantCommands: [][]string{
				{"open", "-a", "Docker"},
				{"docker", "ps"},
			},
		},
		{
			name: "windows launches Docker Desktop from ProgramFiles instead of searching PATH",
			goos: "windows",
			setup: func(t *testing.T) [][]string {
				dockerDesktopPath := setupWindowsDockerDesktopFixture(t)
				return [][]string{
					{"cmd", "/C", "start", "", dockerDesktopPath},
					{"docker", "ps"},
				}
			},
		},
		{
			name:    "unsupported OS returns an explicit error without running commands",
			goos:    "freebsd",
			wantErr: "starting Docker automatically is not supported on freebsd",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wantCommands := tt.wantCommands
			if tt.setup != nil {
				wantCommands = tt.setup(t)
			}

			var commands [][]string
			var hasDeadlines []bool
			run := func(ctx context.Context, name string, args ...string) error {
				commands = append(commands, append([]string{name}, args...))
				_, hasDeadline := ctx.Deadline()
				hasDeadlines = append(hasDeadlines, hasDeadline)
				return nil
			}
			clock := newFakeDockerDaemonClock()

			err := startDockerDaemonWith(tt.goos, "start", clock.dependencies(run))
			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("startDockerDaemonWith(%q) returned nil error, want %q", tt.goos, tt.wantErr)
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("startDockerDaemonWith(%q) error = %q, want it to contain %q", tt.goos, err, tt.wantErr)
				}
				if len(commands) != 0 {
					t.Fatalf("startDockerDaemonWith(%q) ran commands %v, want none", tt.goos, commands)
				}
				return
			}
			if err != nil {
				t.Fatalf("startDockerDaemonWith(%q) returned unexpected error: %v", tt.goos, err)
			}
			if len(clock.waits) != 0 {
				t.Fatalf("startDockerDaemonWith(%q) waited %v even though docker ps succeeded immediately", tt.goos, clock.waits)
			}
			if !reflect.DeepEqual(commands, wantCommands) {
				t.Fatalf("startDockerDaemonWith(%q) commands = %v, want %v", tt.goos, commands, wantCommands)
			}
			for i, command := range commands {
				wantDeadline := command[0] == "docker"
				if hasDeadlines[i] != wantDeadline {
					t.Fatalf("startDockerDaemonWith(%q) command %v had context deadline = %v, want %v", tt.goos, command, hasDeadlines[i], wantDeadline)
				}
			}
			if tt.goos != "darwin" {
				for _, command := range commands {
					if len(command) > 0 && command[0] == "open" {
						t.Fatalf("startDockerDaemonWith(%q) invoked the macOS-only open command: %v", tt.goos, command)
					}
				}
			}
		})
	}
}

func TestStartDockerDaemonWindowsFindsLocalAppDataInstall(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T) string
	}{
		{
			name: "ProgramFiles install",
			setup: func(t *testing.T) string {
				return setupWindowsDockerDesktopFixture(t)
			},
		},
		{
			name: "LocalAppData fallback when ProgramFiles executable is absent",
			setup: func(t *testing.T) string {
				t.Setenv("ProgramFiles", t.TempDir())
				return setupWindowsLocalAppDataDockerDesktopFixture(t)
			},
		},
		{
			name: "LocalAppData fallback when ProgramFiles is unset",
			setup: func(t *testing.T) string {
				t.Setenv("ProgramFiles", "")
				return setupWindowsLocalAppDataDockerDesktopFixture(t)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := tt.setup(t)

			var commands [][]string
			run := func(_ context.Context, name string, args ...string) error {
				commands = append(commands, append([]string{name}, args...))
				return nil
			}
			clock := newFakeDockerDaemonClock()

			err := startDockerDaemonWith("windows", "start", clock.dependencies(run))
			if err != nil {
				t.Fatalf("startDockerDaemonWith(windows) returned unexpected error: %v", err)
			}
			if len(clock.waits) != 0 {
				t.Fatalf("startDockerDaemonWith(windows) waited %v even though docker ps succeeded immediately", clock.waits)
			}
			want := [][]string{
				{"cmd", "/C", "start", "", path},
				{"docker", "ps"},
			}
			if !reflect.DeepEqual(commands, want) {
				t.Fatalf("startDockerDaemonWith(windows) commands = %v, want %v", commands, want)
			}
		})
	}
}

func TestStartDockerDaemonWindowsMissingExecutable(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T)
	}{
		{
			name: "ProgramFiles and LocalAppData are unset",
			setup: func(t *testing.T) {
				t.Setenv("ProgramFiles", "")
				t.Setenv("LocalAppData", "")
			},
		},
		{
			name: "Docker Desktop executable does not exist in ProgramFiles or LocalAppData",
			setup: func(t *testing.T) {
				t.Setenv("ProgramFiles", t.TempDir())
				t.Setenv("LocalAppData", t.TempDir())
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.setup(t)

			var commands [][]string
			run := func(_ context.Context, name string, args ...string) error {
				commands = append(commands, append([]string{name}, args...))
				return nil
			}
			clock := newFakeDockerDaemonClock()

			err := startDockerDaemonWith("windows", "start", clock.dependencies(run))
			if err == nil {
				t.Fatal("startDockerDaemonWith(windows) returned nil error, want missing executable error")
			}
			if !strings.Contains(err.Error(), "Docker Desktop") || !strings.Contains(err.Error(), "mesheryctl system start") {
				t.Fatalf("startDockerDaemonWith(windows) error = %q, want Windows manual-start remediation", err)
			}
			if len(commands) != 0 {
				t.Fatalf("startDockerDaemonWith(windows) ran commands %v, want none when executable is missing", commands)
			}
			if len(clock.waits) != 0 {
				t.Fatalf("startDockerDaemonWith(windows) waited %v even though Docker Desktop executable was missing", clock.waits)
			}
		})
	}
}

func TestFindWindowsDockerDesktopHandlesStatErrors(t *testing.T) {
	programFiles := t.TempDir()
	localAppData := t.TempDir()
	systemPath := filepath.Join(programFiles, "Docker", "Docker", "Docker Desktop.exe")
	localPath := filepath.Join(localAppData, "Programs", "DockerDesktop", "Docker Desktop.exe")

	t.Run("reports distinct error when no install can be checked", func(t *testing.T) {
		stat := func(path string) (os.FileInfo, error) {
			if path == systemPath {
				return nil, &os.PathError{Op: "stat", Path: path, Err: os.ErrPermission}
			}
			return nil, &os.PathError{Op: "stat", Path: path, Err: os.ErrNotExist}
		}

		_, err := findWindowsDockerDesktop(programFiles, localAppData, stat)
		if err == nil {
			t.Fatal("findWindowsDockerDesktop returned nil error, want stat failure")
		}
		if !strings.Contains(err.Error(), "unable to check Docker Desktop executable") {
			t.Fatalf("findWindowsDockerDesktop error = %q, want a distinct inability-to-check message", err)
		}
		if strings.Contains(err.Error(), "executable not found") {
			t.Fatalf("findWindowsDockerDesktop error = %q, must not be reported as missing", err)
		}
	})

	t.Run("uses LocalAppData when ProgramFiles cannot be checked", func(t *testing.T) {
		localPath := writeDockerDesktopExecutable(t, localPath)
		stat := func(path string) (os.FileInfo, error) {
			if path == systemPath {
				return nil, &os.PathError{Op: "stat", Path: path, Err: os.ErrPermission}
			}
			return os.Stat(path)
		}

		got, err := findWindowsDockerDesktop(programFiles, localAppData, stat)
		if err != nil {
			t.Fatalf("findWindowsDockerDesktop returned unexpected error: %v", err)
		}
		if got != localPath {
			t.Fatalf("findWindowsDockerDesktop = %q, want LocalAppData path %q", got, localPath)
		}
	})
}

func TestStartDockerDaemonPollsUntilReady(t *testing.T) {
	tests := []struct {
		name  string
		goos  string
		setup func(t *testing.T) [][]string
	}{
		{
			name: "linux",
			goos: "linux",
			setup: func(t *testing.T) [][]string {
				return [][]string{{"sudo", "service", "docker", "start"}}
			},
		},
		{
			name: "darwin",
			goos: "darwin",
			setup: func(t *testing.T) [][]string {
				return [][]string{{"open", "-a", "Docker"}}
			},
		},
		{
			name: "windows",
			goos: "windows",
			setup: func(t *testing.T) [][]string {
				path := setupWindowsDockerDesktopFixture(t)
				return [][]string{{"cmd", "/C", "start", "", path}}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			launchCommands := tt.setup(t)
			var commands [][]string
			psCalls := 0
			run := func(_ context.Context, name string, args ...string) error {
				command := append([]string{name}, args...)
				commands = append(commands, command)
				if name == "docker" && len(args) == 1 && args[0] == "ps" {
					psCalls++
					if psCalls <= 2 {
						return errors.New("daemon not ready")
					}
				}
				return nil
			}
			clock := newFakeDockerDaemonClock()

			err := startDockerDaemonWith(tt.goos, "start", clock.dependencies(run))
			if err != nil {
				t.Fatalf("startDockerDaemonWith(%q) returned unexpected error: %v", tt.goos, err)
			}
			wantCommands := append(launchCommands,
				[]string{"docker", "ps"},
				[]string{"docker", "ps"},
				[]string{"docker", "ps"},
			)
			if !reflect.DeepEqual(commands, wantCommands) {
				t.Fatalf("startDockerDaemonWith(%q) commands = %v, want %v", tt.goos, commands, wantCommands)
			}
			wantWaits := []time.Duration{dockerDaemonReadyPollInterval, dockerDaemonReadyPollInterval}
			if !reflect.DeepEqual(clock.waits, wantWaits) {
				t.Fatalf("startDockerDaemonWith(%q) waits = %v, want %v", tt.goos, clock.waits, wantWaits)
			}
		})
	}
}

func TestStartDockerDaemonTimesOutWaitingForReady(t *testing.T) {
	psErr := errors.New("daemon never became ready")
	var commands [][]string
	psCalls := 0
	run := func(_ context.Context, name string, args ...string) error {
		commands = append(commands, append([]string{name}, args...))
		if name == "docker" && len(args) == 1 && args[0] == "ps" {
			psCalls++
			return psErr
		}
		return nil
	}
	clock := newFakeDockerDaemonClock()

	err := startDockerDaemonWith("linux", "start", clock.dependencies(run))
	if err == nil {
		t.Fatal("startDockerDaemonWith(linux) returned nil error, want readiness timeout")
	}
	if !errors.Is(err, psErr) {
		t.Fatalf("startDockerDaemonWith(linux) error = %v, want wrapped docker ps error", err)
	}
	if !strings.Contains(err.Error(), "mesheryctl system start") {
		t.Fatalf("startDockerDaemonWith(linux) error = %q, want remediation for system start", err)
	}
	wantChecks := int(dockerDaemonReadyTimeout / dockerDaemonReadyPollInterval)
	if psCalls != wantChecks {
		t.Fatalf("startDockerDaemonWith(linux) ran docker ps %d times, want %d", psCalls, wantChecks)
	}
	var waited time.Duration
	for _, d := range clock.waits {
		waited += d
		if d > dockerDaemonReadyPollInterval {
			t.Fatalf("startDockerDaemonWith(linux) slept %v, want polls no longer than %v", d, dockerDaemonReadyPollInterval)
		}
	}
	if waited != dockerDaemonReadyTimeout {
		t.Fatalf("startDockerDaemonWith(linux) waited %v, want %v", waited, dockerDaemonReadyTimeout)
	}
	if len(commands) != wantChecks+1 {
		t.Fatalf("startDockerDaemonWith(linux) ran %d commands, want %d", len(commands), wantChecks+1)
	}
}

func TestStartDockerDaemonPropagatesCommandErrors(t *testing.T) {
	dockerDesktopPath := setupWindowsDockerDesktopFixture(t)
	launchErr := errors.New("docker desktop failed to launch")

	var commands [][]string
	run := func(_ context.Context, name string, args ...string) error {
		commands = append(commands, append([]string{name}, args...))
		return launchErr
	}
	clock := newFakeDockerDaemonClock()

	err := startDockerDaemonWith("windows", "start", clock.dependencies(run))
	if err == nil {
		t.Fatal("startDockerDaemonWith(windows) returned nil error, want launch failure")
	}
	if !errors.Is(err, launchErr) {
		t.Fatalf("startDockerDaemonWith(windows) error = %v, want wrapped launch error", err)
	}
	if !strings.Contains(err.Error(), "mesheryctl system start") {
		t.Fatalf("startDockerDaemonWith(windows) error = %q, want remediation for system start", err)
	}
	if !reflect.DeepEqual(commands, [][]string{{"cmd", "/C", "start", "", dockerDesktopPath}}) {
		t.Fatalf("startDockerDaemonWith(windows) commands = %v, want only the Docker Desktop launch attempt", commands)
	}
	if len(clock.waits) != 0 {
		t.Fatalf("startDockerDaemonWith(windows) waited %v even though launching Docker Desktop failed", clock.waits)
	}
}

func TestWaitForDockerDaemonStopsStalledProbeAtDeadline(t *testing.T) {
	base := time.Unix(0, 0)
	nowCalls := 0
	now := func() time.Time {
		nowCalls++
		switch nowCalls {
		case 1:
			return base
		case 2:
			return base.Add(dockerDaemonReadyTimeout - 50*time.Millisecond)
		default:
			return base.Add(dockerDaemonReadyTimeout)
		}
	}

	var slept []time.Duration
	run := func(ctx context.Context, name string, args ...string) error {
		if name != "docker" || !reflect.DeepEqual(args, []string{"ps"}) {
			t.Fatalf("waitForDockerDaemon ran unexpected command %s %v", name, args)
		}
		deadline, ok := ctx.Deadline()
		if !ok {
			t.Fatal("readiness probe context has no deadline")
		}
		if remaining := time.Until(deadline); remaining <= 0 || remaining > time.Second {
			t.Fatalf("readiness probe deadline was %v away, want it bounded by the remaining readiness time", remaining)
		}
		<-ctx.Done()
		return ctx.Err()
	}

	started := time.Now()
	err := waitForDockerDaemon(dockerDaemonDependencies{
		run: run,
		sleep: func(d time.Duration) {
			slept = append(slept, d)
		},
		now: now,
	})
	elapsed := time.Since(started)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("waitForDockerDaemon error = %v, want context deadline exceeded", err)
	}
	if elapsed > time.Second {
		t.Fatalf("waitForDockerDaemon returned after %v, want stalled probe bounded by its remaining deadline", elapsed)
	}
	if len(slept) != 0 {
		t.Fatalf("waitForDockerDaemon slept %v after the readiness deadline expired", slept)
	}
}

func TestWaitForDockerDaemonPreservesProbeDiagnosticsAtDeadline(t *testing.T) {
	base := time.Unix(0, 0)
	nowCalls := 0
	now := func() time.Time {
		nowCalls++
		switch nowCalls {
		case 1:
			return base
		case 2:
			return base.Add(dockerDaemonReadyTimeout - 50*time.Millisecond)
		default:
			return base.Add(dockerDaemonReadyTimeout)
		}
	}

	probe := func(ctx context.Context, _ string, _ ...string) error {
		<-ctx.Done()
		return errors.New("docker ps failed: permission denied while trying to connect to the Docker daemon socket")
	}

	err := waitForDockerDaemon(dockerDaemonDependencies{
		probe: probe,
		sleep: func(time.Duration) {},
		now:   now,
	})

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("waitForDockerDaemon error = %v, want context deadline exceeded", err)
	}
	if !strings.Contains(err.Error(), "permission denied while trying to connect to the Docker daemon socket") {
		t.Fatalf("waitForDockerDaemon error = %q, want probe stderr diagnostics preserved", err)
	}
}

func TestRunCommandWithStderrIncludesProbeDiagnostics(t *testing.T) {
	if os.Getenv("MESHERYCTL_DOCKER_PROBE_STDERR_HELPER") == "1" {
		fmt.Fprintln(os.Stderr, "permission denied while trying to connect to the Docker daemon socket")
		os.Exit(1)
	}
	t.Setenv("MESHERYCTL_DOCKER_PROBE_STDERR_HELPER", "1")

	err := runCommandWithStderr(context.Background(), os.Args[0], "-test.run=^TestRunCommandWithStderrIncludesProbeDiagnostics$")
	if err == nil {
		t.Fatal("runCommandWithStderr returned nil error, want probe failure")
	}
	if !strings.Contains(err.Error(), "permission denied while trying to connect to the Docker daemon socket") {
		t.Fatalf("runCommandWithStderr error = %q, want Docker stderr diagnostics", err)
	}
}

func TestRunCommandWithStderrBoundsPipeCleanupAtDeadline(t *testing.T) {
	const helperEnv = "MESHERYCTL_DOCKER_PROBE_PIPE_HELPER"
	switch os.Getenv(helperEnv) {
	case "parent":
		descendant := exec.Command(os.Args[0], "-test.run=^TestRunCommandWithStderrBoundsPipeCleanupAtDeadline$")
		env := make([]string, 0, len(os.Environ())+1)
		for _, entry := range os.Environ() {
			if !strings.HasPrefix(entry, helperEnv+"=") {
				env = append(env, entry)
			}
		}
		descendant.Env = append(env, helperEnv+"=descendant")
		descendant.Stderr = os.Stderr
		if err := descendant.Start(); err != nil {
			fmt.Fprintln(os.Stderr, "failed to start descendant:", err)
			os.Exit(2)
		}
		fmt.Fprintln(os.Stderr, "permission denied while trying to connect to the Docker daemon socket")
		time.Sleep(30 * time.Second)
		os.Exit(0)
	case "descendant":
		time.Sleep(3 * time.Second)
		os.Exit(0)
	}

	t.Setenv(helperEnv, "parent")
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	started := time.Now()
	err := runCommandWithStderr(ctx, os.Args[0], "-test.run=^TestRunCommandWithStderrBoundsPipeCleanupAtDeadline$")
	elapsed := time.Since(started)

	if err == nil {
		t.Fatal("runCommandWithStderr returned nil error, want timeout error")
	}
	if !strings.Contains(err.Error(), "permission denied while trying to connect to the Docker daemon socket") {
		t.Fatalf("runCommandWithStderr error = %q, want Docker stderr diagnostics", err)
	}
	if elapsed > 1500*time.Millisecond {
		t.Fatalf("runCommandWithStderr returned after %v, want descendant stderr cleanup bounded", elapsed)
	}
}
