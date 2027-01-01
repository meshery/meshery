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
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/spf13/cobra"
)

func TestStructuredOutputRequested(t *testing.T) {
	// Run each case in a fresh process because the logger is a singleton.
	const child = "MESHERYCTL_VERBOSE_STDERR_TEST_CHILD"
	const marker = "verbose output routing probe"
	if os.Getenv(child) == "1" {
		configPath := os.Getenv(child + "_CONFIG")
		if os.Getenv(child+"_FIRST_RUN") == "1" {
			utils.DefaultConfigPath = configPath
			utils.MesheryFolder = filepath.Dir(configPath)
		}
		os.Args = append([]string{"mesheryctl", "--verbose", "--config", configPath}, flag.Args()...)
		// Run after setupLogger and initConfig, before any command can issue a request.
		cobra.OnInitialize(func() {
			utils.Log.Debug(marker)
			os.Exit(0)
		})
		t.Fatalf("command did not reach initialization: %v", RootCmd.Execute())
	}

	tests := []struct {
		name       string
		args       []string
		wantStderr bool
	}{
		{"model import JSON on first run", []string{"model", "import", "--file", "model.tar.gz", "--output-format", "json"}, true},
		{"model import padded JSON", []string{"model", "import", "--file", "model.tar.gz", "--output-format", " JSON "}, true},
		{"version JSON", []string{"version", "-ojson"}, true},
		{"version YAML", []string{"version", "--output-format=yaml"}, true},
		{"version table", []string{"version", "-o", "table"}, false},
		{"no output flag", []string{"environment", "list"}, false},
		{"json format", []string{"perf", "profile", "-o", "json"}, true},
		{"yaml format", []string{"environment", "list", "--output-format", "yaml"}, true},
		{"equals form", []string{"environment", "list", "--output-format=json"}, true},
		{"short equals form", []string{"environment", "list", "-o=yaml"}, true},
		{"human format", []string{"environment", "list", "-o", "table"}, false},
		{"output path is not a format", []string{"relationship", "generate", "-o", "json"}, false},
		{"file shorthand takes a value", []string{"perf", "apply", "-o", "json", "-foo.yaml"}, true},
		{"token value resembles a flag", []string{"perf", "profile", "-o", "json", "--token", "-otable"}, true},
		{"attached shorthand json", []string{"environment", "list", "-ojson"}, true},
		{"attached shorthand yaml", []string{"environment", "list", "-oyaml"}, true},
		{"attached shorthand human format", []string{"environment", "list", "-otable"}, false},
		{"shorthand cluster with verbose", []string{"environment", "list", "-vo", "json"}, true},
		{"cluster with non-verbose bool shorthand", []string{"perf", "profile", "-yo", "json"}, true},
		{"attached shorthand cluster", []string{"environment", "list", "-vojson"}, true},
		{"uppercase format", []string{"environment", "list", "-o", "JSON"}, true},
		{"uppercase equals form", []string{"environment", "list", "--output-format=YAML"}, true},
		{"mixed case attached shorthand", []string{"environment", "list", "-oYaMl"}, true},
		{"padded json format", []string{"environment", "list", "-o", " JSON "}, true},
		{"padded yaml format", []string{"environment", "list", "--output-format", " yaml "}, true},
		{"padded table format", []string{"environment", "list", "-o", " table "}, false},
		{"last occurrence wins", []string{"environment", "list", "-o", "json", "-o", "table"}, false},
		{"value-taking shorthand does not hide the format flag", []string{"perf", "profile", "-o", "json", "-ttoken.json"}, true},
		{"empty equals value does not consume the next flag", []string{"perf", "profile", "-o=", "--output-format=yaml"}, true},
		{"empty equals value alone", []string{"perf", "profile", "-o="}, false},
		{"flags after the terminator are positional", []string{"environment", "list", "--", "-o", "json"}, false},
		{"no short flag letter", []string{"environment", "list", "-v"}, false},
	}
	config := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(config, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			args := append([]string{"-test.run=^TestStructuredOutputRequested$", "--"}, tt.args...)
			cmd := exec.Command(os.Args[0], args...)
			firstRun := tt.args[0] == "model"
			configPath := config
			if firstRun {
				configPath = filepath.Join(t.TempDir(), "config.yaml")
				cmd.Env = append(os.Environ(), child+"_FIRST_RUN=1")
			} else {
				cmd.Env = os.Environ()
			}
			cmd.Env = append(cmd.Env, child+"=1", child+"_CONFIG="+configPath)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			stdout, err := cmd.Output()
			if err != nil {
				t.Fatalf("command failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr.Bytes())
			}
			if firstRun && (len(stdout) != 0 || !strings.Contains(stderr.String(), "Default config file created")) {
				t.Fatalf("expected config creation diagnostics only on stderr, got stdout=%q stderr=%q", stdout, stderr.String())
			}
			onStdout := bytes.Contains(stdout, []byte(marker))
			onStderr := strings.Contains(stderr.String(), marker)
			if onStdout == onStderr || onStderr != tt.wantStderr {
				t.Fatalf("expected diagnostic on stderr=%v, got stdout=%q stderr=%q", tt.wantStderr, stdout, stderr.String())
			}
		})
	}
}
