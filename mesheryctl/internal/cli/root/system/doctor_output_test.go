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
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
)

func TestBuildDoctorResult(t *testing.T) {
	const token = "s3cr3t-token"
	ctx := &config.Context{
		Endpoint: "http://localhost:9081",
		Platform: "docker",
		Provider: "Meshery",
		Token:    token,
	}

	tests := []struct {
		name         string
		failures     int
		checkErrors  []error
		logged       string
		wantStatus   string
		wantIssues   int
		wantMessages []string
	}{
		{
			name:         "healthy",
			logged:       "✓ Docker is running\n",
			wantStatus:   "ok",
			wantIssues:   0,
			wantMessages: []string{},
		},
		{
			name:         "logged failure",
			failures:     1,
			logged:       "✓ Docker is running\n!! Meshery Server is not up-to-date\n",
			wantStatus:   "issues_found",
			wantIssues:   1,
			wantMessages: []string{"Meshery Server is not up-to-date"},
		},
		{
			name:         "returned error only",
			checkErrors:  []error{errors.New("docker unreachable")},
			wantStatus:   "issues_found",
			wantIssues:   1,
			wantMessages: []string{"docker unreachable"},
		},
		{
			name:         "duplicate between log and error is listed once",
			checkErrors:  []error{errors.New("!! docker unreachable")},
			logged:       "!! docker unreachable\n",
			wantStatus:   "issues_found",
			wantIssues:   1,
			wantMessages: []string{"docker unreachable"},
		},
		{
			name:         "identical logged failures are both kept",
			failures:     2,
			logged:       "!! Meshery Operator is not running\n!! Meshery Operator is not running\n",
			wantStatus:   "issues_found",
			wantIssues:   2,
			wantMessages: []string{"Meshery Operator is not running", "Meshery Operator is not running"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := buildDoctorResult("local", ctx, doctorTokenConfigured, tt.failures, tt.checkErrors, tt.logged)
			if got.Status != tt.wantStatus || got.Issues != tt.wantIssues {
				t.Fatalf("status/issues = %s/%d, want %s/%d", got.Status, got.Issues, tt.wantStatus, tt.wantIssues)
			}
			if got.Messages == nil {
				t.Fatal("messages must be an empty slice, not nil")
			}
			if strings.Join(got.Messages, "|") != strings.Join(tt.wantMessages, "|") {
				t.Fatalf("messages = %v, want %v", got.Messages, tt.wantMessages)
			}
			if !got.TokenConfigured {
				t.Fatal("expected tokenConfigured to be true")
			}
		})
	}

	t.Run("messages are not rewritten when they mention the token name", func(t *testing.T) {
		named := &config.Context{Endpoint: ctx.Endpoint, Platform: ctx.Platform, Token: "docker"}
		got := buildDoctorResult("local", named, doctorTokenConfigured, 1, []error{errors.New("docker unreachable")}, "")
		raw, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), "docker unreachable") {
			t.Fatalf("diagnostic text was altered: %s", raw)
		}
		if strings.Contains(string(raw), "[REDACTED]") {
			t.Fatalf("unexpected redaction marker: %s", raw)
		}
	})
}

func TestDoctorRejectsInvalidOutputFormat(t *testing.T) {
	old := doctorOutputFormat
	doctorOutputFormat = "xml"
	t.Cleanup(func() { doctorOutputFormat = old })

	err := doctorCmd.RunE(doctorCmd, nil)
	if err == nil {
		t.Fatal("expected an error for an unsupported output format")
	}
	if got := meshkiterrors.GetCode(err); got != utils.ErrInvalidArgumentCode {
		t.Fatalf("expected error code %s, got %s from %v", utils.ErrInvalidArgumentCode, got, err)
	}
	if !strings.Contains(err.Error(), "invalid output format") {
		t.Fatalf("unexpected error: %v", err)
	}
}
