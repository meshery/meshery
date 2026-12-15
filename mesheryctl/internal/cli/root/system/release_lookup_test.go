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
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func setReleaseLookup(t *testing.T, baseURL string, timeout time.Duration) {
	t.Helper()
	oldURL, oldTimeout := releasesBaseURL, releaseLookupTimeout
	releasesBaseURL, releaseLookupTimeout = baseURL, timeout
	t.Cleanup(func() { releasesBaseURL, releaseLookupTimeout = oldURL, oldTimeout })
}

// A server that accepts the connection but never answers must fail the release
// lookup on its deadline instead of hanging the diagnostic.
func TestBoundedReleaseLookupRespectsDeadline(t *testing.T) {
	var reached atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		reached.Store(true)
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second): // finite fallback so a regression cannot hang the suite
		}
	}))
	defer srv.Close()
	setReleaseLookup(t, srv.URL, 150*time.Millisecond)

	start := time.Now()
	_, err := boundedReleaseLookup("meshery", "meshery")
	elapsed := time.Since(start)

	if !reached.Load() {
		t.Fatal("request never reached the stalled server")
	}
	if err == nil {
		t.Fatal("expected a deadline error from a stalled server, got nil")
	}
	if elapsed < 100*time.Millisecond || elapsed > 3*time.Second {
		t.Fatalf("lookup did not expire on the supplied deadline (took %s)", elapsed)
	}
}

func TestBoundedReleaseLookupParsesTags(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `<a href="/meshery/meshery/releases/tag/v0.9.0">a</a><a href="/meshery/meshery/releases/tag/v0.10.0">b</a>`)
	}))
	defer srv.Close()
	setReleaseLookup(t, srv.URL, 5*time.Second)

	got, err := boundedReleaseLookup("meshery", "meshery")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 2 || got[len(got)-1] != "v0.10.0" {
		t.Fatalf("expected sorted tags ending in v0.10.0, got %v", got)
	}
}
