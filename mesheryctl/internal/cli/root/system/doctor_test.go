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
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/spf13/viper"
)

// TestDoctorVerdict exercises the consolidated verdict decision without any
// live Docker or Kubernetes calls: the summary line and the returned error are
// derived purely from the logged failure count and the collected check errors.
func TestDoctorVerdict(t *testing.T) {
	tests := []struct {
		name        string
		failure     int
		checkErrors []error
		wantErr     bool
		wantSummary string // substring; "" asserts the healthy line
		wantErrText string // substring of the returned verdict error
	}{
		{
			name:        "all checks passed",
			failure:     0,
			checkErrors: nil,
			wantErr:     false,
			wantSummary: "",
		},
		{
			name:        "logged-only failures still exit non-zero",
			failure:     2,
			checkErrors: nil,
			wantErr:     true,
			wantSummary: "--------------",
			wantErrText: "doctor found 2 issue(s)",
		},
		{
			name:        "absent operator is counted once",
			failure:     0,
			checkErrors: []error{errors.New("Meshery Operator is not running")},
			wantErr:     true,
			wantSummary: "--------------",
			wantErrText: "doctor found 1 issue(s)",
		},
		{
			name:        "a check that logs one issue and returns a distinct error counts both",
			failure:     1,
			checkErrors: []error{errors.New("no versions found")},
			wantErr:     true,
			wantSummary: "--------------",
			wantErrText: "doctor found 2 issue(s)",
		},
		{
			name:        "returned error with nothing logged",
			failure:     0,
			checkErrors: []error{errors.New("docker unreachable")},
			wantErr:     true,
			wantSummary: "docker unreachable",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			summary, err := doctorVerdict(tt.failure, tt.checkErrors)

			if tt.wantErr && err == nil {
				t.Fatalf("expected a non-nil error, got nil (summary=%q)", summary)
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("expected a nil error, got %v", err)
			}

			if tt.wantErrText != "" && !strings.Contains(err.Error(), tt.wantErrText) {
				t.Fatalf("expected error to contain %q, got %v", tt.wantErrText, err)
			}

			if tt.wantSummary == "" {
				if !strings.Contains(summary, "All checks passed") {
					t.Fatalf("expected the healthy summary, got %q", summary)
				}
				return
			}
			if !strings.Contains(summary, tt.wantSummary) {
				t.Fatalf("expected summary to contain %q, got %q", tt.wantSummary, summary)
			}
		})
	}
}

func TestUnsupportedPlatformErrorRejects(t *testing.T) {
	tests := []struct {
		name          string
		savedPlatform string
		platformFlag  string
	}{
		{
			name:          "saved platform",
			savedPlatform: "openshift",
		},
		{
			name:          "platform flag",
			savedPlatform: "docker",
			platformFlag:  "openshift",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			viper.Reset()
			t.Cleanup(viper.Reset)

			configPath := filepath.Join(t.TempDir(), "config.yaml")
			config := "contexts:\n" +
				"  local:\n" +
				"    endpoint: http://localhost:9081\n" +
				"    platform: " + tt.savedPlatform + "\n" +
				"current-context: local\n"
			if err := os.WriteFile(configPath, []byte(config), 0o600); err != nil {
				t.Fatal(err)
			}

			viper.SetConfigFile(configPath)
			if err := viper.ReadInConfig(); err != nil {
				t.Fatal(err)
			}

			oldCfgFile := utils.CfgFile
			oldPlatformFlag := utils.PlatformFlag
			oldTempContext := tempContext
			utils.CfgFile = configPath
			utils.PlatformFlag = tt.platformFlag
			tempContext = ""
			t.Cleanup(func() {
				utils.CfgFile = oldCfgFile
				utils.PlatformFlag = oldPlatformFlag
				tempContext = oldTempContext
			})

			utils.SetupMeshkitLoggerTesting(t, false)
			err := doctorCmd.RunE(doctorCmd, nil)
			if err == nil {
				t.Fatal("expected doctor to reject an unsupported platform")
			}
			if got := meshkiterrors.GetCode(err); got != ErrUnsupportedPlatformCode {
				t.Fatalf("expected error code %s, got %s from %v", ErrUnsupportedPlatformCode, got, err)
			}
		})
	}
}

func TestDoctorCancelledContextReturnsContextError(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)

	configPath := filepath.Join(t.TempDir(), "config.yaml")
	config := "contexts:\n" +
		"  local:\n" +
		"    endpoint: http://localhost:9081\n" +
		"    platform: kubernetes\n" +
		"current-context: local\n"
	if err := os.WriteFile(configPath, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}

	viper.SetConfigFile(configPath)
	if err := viper.ReadInConfig(); err != nil {
		t.Fatal(err)
	}

	oldCfgFile := utils.CfgFile
	oldPlatformFlag := utils.PlatformFlag
	oldTempContext := tempContext
	oldFormat := doctorOutputFormat
	oldCmdCtx := doctorCmd.Context()
	utils.CfgFile = configPath
	utils.PlatformFlag = ""
	tempContext = ""
	doctorOutputFormat = "text"
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	doctorCmd.SetContext(ctx)
	t.Cleanup(func() {
		utils.CfgFile = oldCfgFile
		utils.PlatformFlag = oldPlatformFlag
		tempContext = oldTempContext
		doctorOutputFormat = oldFormat
		doctorCmd.SetContext(oldCmdCtx)
	})

	utils.SetupMeshkitLoggerTesting(t, false)
	err := doctorCmd.RunE(doctorCmd, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected doctor to return context.Canceled, got %v", err)
	}
}
