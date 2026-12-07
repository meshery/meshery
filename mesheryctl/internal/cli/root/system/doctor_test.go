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
	"errors"
	"strings"
	"testing"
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
			wantSummary: "2 issue(s) found",
		},
		{
			name:        "absent operator is counted once",
			failure:     0,
			checkErrors: []error{errors.New("Meshery Operator is not running")},
			wantErr:     true,
			wantSummary: "1 issue(s) found",
		},
		{
			name:        "a check that logs one issue and returns a distinct error counts both",
			failure:     1,
			checkErrors: []error{errors.New("no versions found")},
			wantErr:     true,
			wantSummary: "2 issue(s) found",
		},
		{
			name:        "returned error with nothing logged",
			failure:     0,
			checkErrors: []error{errors.New("docker unreachable")},
			wantErr:     true,
			wantSummary: "1 issue(s) found",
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

// TestUnsupportedPlatformErrorRejects guards the doctor pre-condition that a
// configured platform other than Docker or Kubernetes is rejected rather than
// reported as a successful health summary.
func TestUnsupportedPlatformErrorRejects(t *testing.T) {
	if err := unsupportedPlatformError("openshift"); err == nil {
		t.Fatal("expected unsupportedPlatformError to reject an unsupported platform, got nil")
	}
}
