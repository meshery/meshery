package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/spf13/viper"
)

func TestIsCoreVersionOutdated(t *testing.T) {
	tests := []struct {
		name          string
		serverVersion string
		latestVersion string
		outdated      bool
	}{
		{
			name:          "kanvas revision suffix is not outdated against the same core release",
			serverVersion: "v1.0.82-1",
			latestVersion: "v1.0.82",
			outdated:      false,
		},
		{
			name:          "later kanvas revision on the same core is not outdated",
			serverVersion: "v1.0.82-2",
			latestVersion: "v1.0.82",
			outdated:      false,
		},
		{
			name:          "exact stable match is not outdated",
			serverVersion: "v1.0.82",
			latestVersion: "v1.0.82",
			outdated:      false,
		},
		{
			name:          "newer core than the published release is not outdated",
			serverVersion: "v1.0.83-1",
			latestVersion: "v1.0.82",
			outdated:      false,
		},
		{
			name:          "older kanvas revision is outdated against a newer core release",
			serverVersion: "v1.0.82-1",
			latestVersion: "v1.0.83",
			outdated:      true,
		},
		{
			name:          "older stable release is outdated",
			serverVersion: "v1.0.81",
			latestVersion: "v1.0.82",
			outdated:      true,
		},
		{
			name:          "older kanvas revision is outdated against a later core",
			serverVersion: "v1.0.81-1",
			latestVersion: "v1.0.82",
			outdated:      true,
		},
		{
			name:          "v-prefix on only one side still compares the same core",
			serverVersion: "1.0.82-1",
			latestVersion: "v1.0.82",
			outdated:      false,
		},
		{
			name:          "build metadata on the same core is not outdated",
			serverVersion: "v1.0.82+ca86624a",
			latestVersion: "v1.0.82",
			outdated:      false,
		},
		{
			name:          "unparsable versions fall back to exact string inequality",
			serverVersion: "edge-latest",
			latestVersion: "v1.0.82",
			outdated:      true,
		},
		{
			name:          "identical unparsable versions are not outdated",
			serverVersion: "dev",
			latestVersion: "dev",
			outdated:      false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := isCoreVersionOutdated(tt.serverVersion, tt.latestVersion)
			if got != tt.outdated {
				t.Errorf("isCoreVersionOutdated(%q, %q) = %v, want %v", tt.serverVersion, tt.latestVersion, got, tt.outdated)
			}
		})
	}
}

func TestServerVersionHandlerDoesNotWaitForStalledReleaseLookup(t *testing.T) {
	block := make(chan struct{})
	started := make(chan struct{}, 1)
	var calls int32
	resetLatestReleaseForTest(t, func(string, string) ([]string, error) {
		atomic.AddInt32(&calls, 1)
		started <- struct{}{}
		<-block
		return []string{"v1.0.82", "v1.0.99"}, nil
	})

	viper.Set("BUILD", "v1.0.80")
	t.Cleanup(func() { viper.Set("BUILD", "") })

	h := &Handler{log: newTestLogger(t)}

	began := time.Now()
	rec := httptest.NewRecorder()
	h.ServerVersionHandler(rec, httptest.NewRequest(http.MethodGet, "/api/system/version", nil))
	elapsed := time.Since(began)

	if elapsed > latestReleaseWait+time.Second {
		t.Fatalf("handler waited %v for a stalled release lookup", elapsed)
	}
	<-started
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if body := decodeVersionResponse(t, rec); body["latest"] != nil {
		t.Fatalf("latest should be absent while the lookup is stalled, got %v", body["latest"])
	}

	close(block)

	deadline := time.Now().Add(3 * time.Second)
	for {
		rec = httptest.NewRecorder()
		h.ServerVersionHandler(rec, httptest.NewRequest(http.MethodGet, "/api/system/version", nil))
		if body := decodeVersionResponse(t, rec); body["latest"] == "v1.0.99" {
			if got := atomic.LoadInt32(&calls); got != 1 {
				t.Fatalf("release lookup ran %d times, want 1", got)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("cached latest release was never served")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestCachedLatestReleaseServesStaleValueWhileRefreshing(t *testing.T) {
	block := make(chan struct{})
	started := make(chan struct{}, 1)
	var calls int32
	resetLatestReleaseForTest(t, func(string, string) ([]string, error) {
		atomic.AddInt32(&calls, 1)
		if atomic.LoadInt32(&calls) == 1 {
			return []string{"v1.0.82"}, nil
		}
		started <- struct{}{}
		<-block
		return []string{"v1.0.99"}, nil
	})

	latest, err := cachedLatestRelease(t.Context())
	if err != nil || latest != "v1.0.82" {
		t.Fatalf("first lookup = %q, %v; want v1.0.82, nil", latest, err)
	}

	// Expire the cached entry, then make the refresh block.
	latestReleaseMu.Lock()
	latestReleaseCache.at = time.Now().Add(-latestReleaseTTL - time.Minute)
	latestReleaseMu.Unlock()

	latest, err = cachedLatestRelease(t.Context())
	if err != nil || latest != "v1.0.82" {
		t.Fatalf("stale lookup = %q, %v; want the cached v1.0.82, nil", latest, err)
	}
	<-started
	if got := atomic.LoadInt32(&calls); got != 2 {
		t.Fatalf("refresh ran %d lookups, want 2", got)
	}
	close(block)

	deadline := time.Now().Add(3 * time.Second)
	for {
		if latest, err = cachedLatestRelease(t.Context()); err == nil && latest == "v1.0.99" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("refreshed latest release was never served")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestCachedLatestReleaseKeepsLastKnownValueWhenRefreshFails(t *testing.T) {
	var calls int32
	resetLatestReleaseForTest(t, func(string, string) ([]string, error) {
		n := atomic.AddInt32(&calls, 1)
		if n == 1 {
			return []string{"v1.0.82"}, nil
		}
		return nil, errors.New("release lookup failed")
	})

	latest, err := cachedLatestRelease(t.Context())
	if err != nil || latest != "v1.0.82" {
		t.Fatalf("first lookup = %q, %v; want v1.0.82, nil", latest, err)
	}

	latestReleaseMu.Lock()
	latestReleaseCache.at = time.Now().Add(-latestReleaseTTL - time.Minute)
	latestReleaseMu.Unlock()

	latest, err = cachedLatestRelease(t.Context())
	if err != nil || latest != "v1.0.82" {
		t.Fatalf("stale lookup during failed refresh = %q, %v; want the cached v1.0.82, nil", latest, err)
	}

	deadline := time.Now().Add(3 * time.Second)
	for {
		if atomic.LoadInt32(&calls) >= 2 {
			latestReleaseMu.Lock()
			refreshing := latestReleaseCache.refreshing
			cached := latestReleaseCache.latest
			latestReleaseMu.Unlock()
			if !refreshing {
				if cached != "v1.0.82" {
					t.Fatalf("cached latest after failed refresh = %q, want v1.0.82", cached)
				}
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("failed refresh never finished")
		}
		time.Sleep(20 * time.Millisecond)
	}

	latest, err = cachedLatestRelease(t.Context())
	if err != nil || latest != "v1.0.82" {
		t.Fatalf("lookup after failed refresh = %q, %v; want the preserved v1.0.82, nil", latest, err)
	}
}

func TestCachedLatestReleaseWaitsBeforeRetryingFailedLookup(t *testing.T) {
	var calls int32
	resetLatestReleaseForTest(t, func(string, string) ([]string, error) {
		atomic.AddInt32(&calls, 1)
		return nil, errors.New("release lookup failed")
	})

	for i := 0; i < 3; i++ {
		if latest, err := cachedLatestRelease(t.Context()); err == nil || latest != "" {
			t.Fatalf("lookup %d = %q, %v; want empty and an error", i, latest, err)
		}
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("release lookup ran %d times within the retry delay, want 1", got)
	}

	// Once the retry delay has passed, the next request looks again.
	latestReleaseMu.Lock()
	latestReleaseCache.at = time.Now().Add(-latestReleaseTTL)
	latestReleaseMu.Unlock()
	if _, err := cachedLatestRelease(t.Context()); err == nil {
		t.Fatal("want an error from the retried lookup")
	}
	if got := atomic.LoadInt32(&calls); got != 2 {
		t.Fatalf("release lookup ran %d times after the retry delay, want 2", got)
	}
}

func TestCachedLatestReleaseRecoversLookupPanic(t *testing.T) {
	resetLatestReleaseForTest(t, func(string, string) ([]string, error) {
		panic("unexpected releases page")
	})

	if latest, err := cachedLatestRelease(t.Context()); err == nil || latest != "" {
		t.Fatalf("lookup = %q, %v; want empty and an error", latest, err)
	}
}

func decodeVersionResponse(t *testing.T, rec *httptest.ResponseRecorder) map[string]interface{} {
	t.Helper()
	var body map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response %q: %v", rec.Body.String(), err)
	}
	return body
}

func resetLatestReleaseForTest(t *testing.T, lookup func(string, string) ([]string, error)) {
	t.Helper()
	latestReleaseMu.Lock()
	old := latestReleaseLookup
	latestReleaseCache = latestReleaseState{}
	latestReleaseLookup = lookup
	latestReleaseMu.Unlock()

	t.Cleanup(func() {
		latestReleaseMu.Lock()
		latestReleaseCache = latestReleaseState{}
		latestReleaseLookup = old
		latestReleaseMu.Unlock()
	})
}
