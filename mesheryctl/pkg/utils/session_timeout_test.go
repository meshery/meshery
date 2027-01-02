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

package utils

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// A server that accepts the connection but never answers /api/system/sync must
// fail session discovery on the supplied deadline instead of hanging. The test
// goes through GetSessionDataWithContext so it also catches a dropped deadline
// at the real call site.
func TestGetSessionDataWithContextRespectsDeadline(t *testing.T) {
	tokenPath := filepath.Join(t.TempDir(), "auth.json")
	tok, err := json.Marshal(map[string]string{tokenName: "test-token"})
	if err != nil {
		t.Fatalf("building token: %v", err)
	}
	if err := os.WriteFile(tokenPath, tok, 0o600); err != nil {
		t.Fatalf("writing token file: %v", err)
	}
	origTokenFlag := TokenFlag
	TokenFlag = tokenPath
	t.Cleanup(func() { TokenFlag = origTokenFlag })

	var reached atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		reached.Store(true)
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second): // finite fallback so a regression cannot hang the suite
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err = GetSessionDataWithContext(ctx, newTestMctCfg(srv.URL))
	elapsed := time.Since(start)

	if !reached.Load() {
		t.Fatalf("request never reached the stalled server (err=%v)", err)
	}
	if err == nil {
		t.Fatal("expected a deadline error from a stalled server, got nil")
	}
	if ctx.Err() != context.DeadlineExceeded {
		t.Fatalf("expected the supplied deadline to have expired, got %v", ctx.Err())
	}
	if elapsed > 3*time.Second {
		t.Fatalf("session discovery did not respect the deadline (took %s)", elapsed)
	}
}
