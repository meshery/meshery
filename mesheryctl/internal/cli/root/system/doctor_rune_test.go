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

package system

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ghodss/yaml"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/spf13/viper"
)

// TestDoctorRunEStructuredOutput drives the real RunE with an unreachable
// endpoint and asserts what script consumers rely on: stdout carries only the
// document, the verdict error is still returned, and the logger is restored.
func TestDoctorRunEStructuredOutput(t *testing.T) {
	for _, format := range []string{"json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			viper.Reset()
			t.Cleanup(viper.Reset)

			configPath := filepath.Join(t.TempDir(), "config.yaml")
			cfg := "contexts:\n" +
				"  local:\n" +
				"    endpoint: http://127.0.0.1:1\n" +
				"    platform: docker\n" +
				"current-context: local\n"
			if err := os.WriteFile(configPath, []byte(cfg), 0o600); err != nil {
				t.Fatal(err)
			}
			viper.SetConfigFile(configPath)
			if err := viper.ReadInConfig(); err != nil {
				t.Fatal(err)
			}

			oldCfg, oldPlatform, oldTemp := utils.CfgFile, utils.PlatformFlag, tempContext
			oldFormat, oldStdout := doctorOutputFormat, doctorStdout
			utils.CfgFile, utils.PlatformFlag, tempContext = configPath, "", ""
			var out bytes.Buffer
			doctorOutputFormat, doctorStdout = format, &out
			t.Cleanup(func() {
				utils.CfgFile, utils.PlatformFlag, tempContext = oldCfg, oldPlatform, oldTemp
				doctorOutputFormat, doctorStdout = oldFormat, oldStdout
			})

			testLog := utils.SetupMeshkitLoggerTesting(t, false)
			err := doctorCmd.RunE(doctorCmd, nil)
			if err == nil {
				t.Fatal("expected the verdict error when issues are found")
			}

			var got doctorResult
			if format == "json" {
				if jerr := json.Unmarshal(out.Bytes(), &got); jerr != nil {
					t.Fatalf("stdout is not a single JSON document: %v\n%s", jerr, out.String())
				}
			} else if yerr := yaml.Unmarshal(out.Bytes(), &got); yerr != nil {
				t.Fatalf("stdout is not a single YAML document: %v\n%s", yerr, out.String())
			}
			if got.Issues == 0 || got.Status != "issues_found" {
				t.Fatalf("unexpected result: %+v", got)
			}
			if strings.Contains(out.String(), "Meshery Doctor") || strings.Contains(out.String(), "--------------") {
				t.Fatalf("log output leaked into stdout: %s", out.String())
			}

			// The capture buffer must be detached: later log output goes
			// elsewhere, not into the document buffer.
			before := out.Len()
			utils.Log.Info("after doctor")
			if out.Len() != before || strings.Contains(testLog.String(), "after doctor") {
				t.Fatal("logger was not restored after doctor returned")
			}
		})
	}
}
