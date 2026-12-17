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
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
)

// nullVersionChecker returns a HealthChecker whose Meshery Server answers
// /api/system/version with a JSON null (a malformed version response).
func nullVersionChecker(t *testing.T, aggregate bool) *HealthChecker {
	t.Helper()
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, "null")
	}))
	t.Cleanup(srv.Close)
	return &HealthChecker{
		Options: &HealthCheckOptions{PrintLogs: true, AggregateFailures: aggregate},
		context: &config.Context{Endpoint: srv.URL, Platform: "docker"},
		mctlCfg: &config.MesheryCtlConfig{
			CurrentContext: "test",
			Contexts:       map[string]config.Context{"test": {Endpoint: srv.URL, Platform: "docker"}},
		},
	}
}

// Flagless `system check` (PrintLogs, no aggregation) must still return the
// server-version error. This pins the call-site wiring, not just the predicate.
func TestRunMesheryVersionHealthChecksSurfacesServerErrorForSystemCheck(t *testing.T) {
	failure = 0
	t.Cleanup(func() { failure = 0 })
	hc := nullVersionChecker(t, false)

	err := hc.runMesheryVersionHealthChecks()
	if err == nil {
		t.Fatal("expected the server-version error to be returned for flagless system check, got nil")
	}
	if !strings.Contains(err.Error(), "no version information") {
		t.Fatalf("unexpected error: %v", err)
	}
}

// `system doctor` (AggregateFailures) folds the same error into the verdict and
// still runs the independent CLI version check.
func TestRunMesheryVersionHealthChecksAggregatesForDoctor(t *testing.T) {
	failure = 0
	t.Cleanup(func() { failure = 0 })

	var cliLookups atomic.Int32
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		cliLookups.Add(1)
		_, _ = fmt.Fprint(w, `<a href="/meshery/meshery/releases/tag/v9.9.9">x</a>`)
	}))
	defer gh.Close()
	setReleaseLookup(t, gh.URL, 5*time.Second)

	hc := nullVersionChecker(t, true)
	if err := hc.runMesheryVersionHealthChecks(); err != nil {
		t.Fatalf("doctor must aggregate, not return, the server-version error: %v", err)
	}
	if failure < 1 {
		t.Fatalf("expected the server-version failure to be counted, got %d", failure)
	}
	if cliLookups.Load() == 0 {
		t.Fatal("CLI version check did not run after the server check failed")
	}
}

// The verdict is rendered once, through the returned error, and is not
// mislabelled as a healthchecker initialization failure.
func TestDoctorVerdictFailureIsSingleMessage(t *testing.T) {
	summary, err := doctorVerdict(1, []error{errors.New("missing authentication token")})
	if err == nil {
		t.Fatal("expected a verdict error")
	}
	if strings.Contains(summary, "issue(s) found") {
		t.Fatalf("summary must not repeat the issue count:\n%s", summary)
	}
	if !strings.Contains(err.Error(), "doctor found 2 issue(s)") {
		t.Fatalf("verdict error missing the count: %v", err)
	}
	if strings.Contains(err.Error(), "initialize healthchecker") {
		t.Fatalf("verdict must not be reported as an initialization failure: %v", err)
	}
	if got := strings.Count(summary+"\n"+err.Error(), "2 issue(s)"); got != 1 {
		t.Fatalf("issue count rendered %d times, want exactly once", got)
	}
}
