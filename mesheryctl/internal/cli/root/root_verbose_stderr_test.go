// Copyright Meshery Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package root

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
)

func TestStructuredOutputRequested(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want bool
	}{
		{"no output flag", []string{"mesheryctl", "environment", "list"}, false},
		{"json format", []string{"mesheryctl", "perf", "profile", "-o", "json"}, true},
		{"yaml format", []string{"mesheryctl", "environment", "list", "--output-format", "yaml"}, true},
		{"equals form", []string{"mesheryctl", "environment", "list", "--output-format=json"}, true},
		{"short equals form", []string{"mesheryctl", "environment", "list", "-o=yaml"}, true},
		{"human format", []string{"mesheryctl", "environment", "list", "-o", "table"}, false},
		{"dangling flag", []string{"mesheryctl", "environment", "list", "-o"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := structuredOutputRequested(tt.args); got != tt.want {
				t.Fatalf("structuredOutputRequested(%v) = %v, want %v", tt.args, got, tt.want)
			}
		})
	}
}

func TestVerboseLogsGoToStderrWithStructuredOutput(t *testing.T) {
	const child = "MESHERYCTL_VERBOSE_STDERR_TEST_CHILD"
	if os.Getenv(child) == "1" {
		os.Args = []string{"mesheryctl", "environment", "list", "-o", "json", "--verbose"}
		verbose = true
		setupLogger()
		utils.Log.Debug("verbose diagnostic on stderr")
		os.Exit(0)
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestVerboseLogsGoToStderrWithStructuredOutput$")
	cmd.Env = append(os.Environ(), child+"=1")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.Output()
	if err != nil {
		t.Fatalf("verbose logging child failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr.Bytes())
	}
	if strings.Contains(string(stdout), "verbose diagnostic on stderr") {
		t.Fatalf("expected verbose diagnostics on stderr, got them on stdout: %q", stdout)
	}
	if !strings.Contains(stderr.String(), "verbose diagnostic on stderr") {
		t.Fatalf("expected verbose diagnostics on stderr, got %q", stderr.String())
	}
}
