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
	"strings"
	"testing"

	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/display"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
)

// TestDoctorStructuredOutputIsPureJSON checks that log lines emitted by the
// checks are captured into the result's messages and never reach the document
// written to stdout, which must parse as JSON on its own.
func TestDoctorStructuredOutputIsPureJSON(t *testing.T) {
	utils.SetupMeshkitLoggerTesting(t, false)

	var logged bytes.Buffer
	utils.Log.UpdateLogOutput(&logged)
	utils.Log.Info("\nMeshery Operators \n--------------")
	utils.Log.Info("!! Meshery Operator is not running")

	ctx := &config.Context{
		Endpoint: "http://localhost:9081",
		Platform: "kubernetes",
		Token:    "s3cr3t-token",
	}
	result := buildDoctorResult("local", ctx, doctorTokenConfigured, 1, nil, logged.String())

	formatter, err := (&display.OutputFormatterFactory[doctorResult]{}).New("json", result)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := formatter.WithOutput(&out).Display(); err != nil {
		t.Fatal(err)
	}

	var got doctorResult
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("stdout is not pure JSON: %v\n%s", err, out.String())
	}
	if got.Issues != 1 || got.Status != "issues_found" {
		t.Fatalf("unexpected result: %+v", got)
	}
	if len(got.Messages) != 1 || got.Messages[0] != "Meshery Operator is not running" {
		t.Fatalf("unexpected messages: %v", got.Messages)
	}
	if strings.Contains(out.String(), "Meshery Operators") || strings.Contains(out.String(), "s3cr3t-token") {
		t.Fatalf("log noise or token leaked into output: %s", out.String())
	}
}
