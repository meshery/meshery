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

func setupWindowsDockerDesktopFixture(t *testing.T) string {
	t.Helper()
	programFiles := t.TempDir()
	t.Setenv("ProgramFiles", programFiles)

	dockerDesktopPath := filepath.Join(programFiles, "Docker", "Docker", "Docker Desktop.exe")
	if err := os.MkdirAll(filepath.Dir(dockerDesktopPath), 0o755); err != nil {
		t.Fatalf("failed to create Docker Desktop fixture directory: %v", err)
	}
	if err := os.WriteFile(dockerDesktopPath, []byte{}, 0o600); err != nil {
		t.Fatalf("failed to create Docker Desktop fixture executable: %v", err)
	}
	return dockerDesktopPath
}

func TestStartDockerDaemonDispatchesByOS(t *testing.T) {
	tests := []struct {
		name         string
		goos         string
		setup        func(t *testing.T) [][]string
		wantCommands [][]string
		wantWait     []time.Duration
		wantErr      string
	}{
		{
			name: "linux starts the docker service with sudo",
			goos: "linux",
			wantCommands: [][]string{
				{"sudo", "service", "docker", "start"},
			},
		},
		{
			name: "darwin opens Docker Desktop and verifies the daemon",
			goos: "darwin",
			wantCommands: [][]string{
				{"open", "-a", "Docker"},
				{"docker", "ps"},
			},
			wantWait: []time.Duration{dockerDaemonStartWait},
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
			wantWait: []time.Duration{dockerDaemonStartWait},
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
			var waits []time.Duration
			sleep := func(d time.Duration) {
				waits = append(waits, d)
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
			if !reflect.DeepEqual(waits, tt.wantWait) {
				t.Fatalf("startDockerDaemonWith(%q) waits = %v, want %v", tt.goos, waits, tt.wantWait)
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

func TestStartDockerDaemonWindowsMissingExecutable(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T)
	}{
		{
			name: "ProgramFiles is unset",
			setup: func(t *testing.T) {
				t.Setenv("ProgramFiles", "")
			},
		},
		{
			name: "Docker Desktop executable does not exist in ProgramFiles",
			setup: func(t *testing.T) {
				t.Setenv("ProgramFiles", t.TempDir())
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
