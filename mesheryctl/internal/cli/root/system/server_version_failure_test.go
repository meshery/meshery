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

import "testing"

// A malformed server-version response must still fail flagless `mesheryctl
// system check` (it does not inspect the failure counter), while `system doctor`
// folds it into its consolidated verdict and keeps running the CLI version check.
func TestShouldSurfaceServerVersionError(t *testing.T) {
	cases := []struct {
		name        string
		printLogs   bool
		aggregate   bool
		wantSurface bool
	}{
		{"flagless system check surfaces the error", true, false, true},
		{"system doctor aggregates and continues", true, true, false},
		{"non-logging caller surfaces the error", false, false, true},
		{"non-logging caller surfaces even if aggregate is set", false, true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldSurfaceServerVersionError(tc.printLogs, tc.aggregate); got != tc.wantSurface {
				t.Fatalf("shouldSurfaceServerVersionError(%v, %v) = %v, want %v", tc.printLogs, tc.aggregate, got, tc.wantSurface)
			}
		})
	}
}
