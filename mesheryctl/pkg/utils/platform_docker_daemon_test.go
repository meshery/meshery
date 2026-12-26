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
	"errors"
	"os"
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
			run := func(name string, args ...string) error {
				commands = append(commands, append([]string{name}, args...))
				return nil
			}
			sleep := func(time.Duration) {
				t.Fatal("startDockerDaemonWith waited even though docker ps succeeded immediately")
			}

			err := startDockerDaemonWith(tt.goos, "start", run, sleep)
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
			if !reflect.DeepEqual(commands, wantCommands) {
				t.Fatalf("startDockerDaemonWith(%q) commands = %v, want %v", tt.goos, commands, wantCommands)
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
			run := func(name string, args ...string) error {
				commands = append(commands, append([]string{name}, args...))
				return nil
			}

			err := startDockerDaemonWith("windows", "start", run, func(time.Duration) {
				t.Fatal("startDockerDaemonWith waited even though docker ps succeeded immediately")
			})
			if err != nil {
				t.Fatalf("startDockerDaemonWith(windows) returned unexpected error: %v", err)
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
			run := func(name string, args ...string) error {
				commands = append(commands, append([]string{name}, args...))
				return nil
			}
			slept := false
			sleep := func(time.Duration) {
				slept = true
			}

			err := startDockerDaemonWith("windows", "start", run, sleep)
			if err == nil {
				t.Fatal("startDockerDaemonWith(windows) returned nil error, want missing executable error")
			}
			if !strings.Contains(err.Error(), "Docker Desktop") || !strings.Contains(err.Error(), "mesheryctl system start") {
				t.Fatalf("startDockerDaemonWith(windows) error = %q, want Windows manual-start remediation", err)
			}
			if len(commands) != 0 {
				t.Fatalf("startDockerDaemonWith(windows) ran commands %v, want none when executable is missing", commands)
			}
			if slept {
				t.Fatal("startDockerDaemonWith(windows) waited even though Docker Desktop executable was missing")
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
			run := func(name string, args ...string) error {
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
			var waits []time.Duration
			sleep := func(d time.Duration) {
				waits = append(waits, d)
			}

			err := startDockerDaemonWith(tt.goos, "start", run, sleep)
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
			if !reflect.DeepEqual(waits, wantWaits) {
				t.Fatalf("startDockerDaemonWith(%q) waits = %v, want %v", tt.goos, waits, wantWaits)
			}
		})
	}
}

func TestStartDockerDaemonTimesOutWaitingForReady(t *testing.T) {
	psErr := errors.New("daemon never became ready")
	var commands [][]string
	psCalls := 0
	run := func(name string, args ...string) error {
		commands = append(commands, append([]string{name}, args...))
		if name == "docker" && len(args) == 1 && args[0] == "ps" {
			psCalls++
			return psErr
		}
		return nil
	}
	var waits []time.Duration
	var waited time.Duration
	sleep := func(d time.Duration) {
		waits = append(waits, d)
		waited += d
	}

	err := startDockerDaemonWith("linux", "start", run, sleep)
	if err == nil {
		t.Fatal("startDockerDaemonWith(linux) returned nil error, want readiness timeout")
	}
	if !errors.Is(err, psErr) {
		t.Fatalf("startDockerDaemonWith(linux) error = %v, want wrapped docker ps error", err)
	}
	if !strings.Contains(err.Error(), "mesheryctl system start") {
		t.Fatalf("startDockerDaemonWith(linux) error = %q, want remediation for system start", err)
	}
	wantChecks := int(dockerDaemonReadyTimeout/dockerDaemonReadyPollInterval) + 1
	if psCalls != wantChecks {
		t.Fatalf("startDockerDaemonWith(linux) ran docker ps %d times, want %d", psCalls, wantChecks)
	}
	if waited != dockerDaemonReadyTimeout {
		t.Fatalf("startDockerDaemonWith(linux) waited %v, want %v", waited, dockerDaemonReadyTimeout)
	}
	for _, d := range waits {
		if d > dockerDaemonReadyPollInterval {
			t.Fatalf("startDockerDaemonWith(linux) slept %v, want polls no longer than %v", d, dockerDaemonReadyPollInterval)
		}
	}
	if len(commands) != wantChecks+1 {
		t.Fatalf("startDockerDaemonWith(linux) ran %d commands, want %d", len(commands), wantChecks+1)
	}
}

func TestStartDockerDaemonPropagatesCommandErrors(t *testing.T) {
	dockerDesktopPath := setupWindowsDockerDesktopFixture(t)
	launchErr := errors.New("docker desktop failed to launch")

	var commands [][]string
	run := func(name string, args ...string) error {
		commands = append(commands, append([]string{name}, args...))
		return launchErr
	}
	slept := false
	sleep := func(time.Duration) {
		slept = true
	}

	err := startDockerDaemonWith("windows", "start", run, sleep)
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
	if slept {
		t.Fatal("startDockerDaemonWith(windows) waited even though launching Docker Desktop failed")
	}
}
