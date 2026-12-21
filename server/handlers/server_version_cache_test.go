package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/meshery/meshkit/logger"
	system "github.com/meshery/schemas/models/v1beta1/system"
	"github.com/spf13/viper"
)

// These tests swap the package-level serverLatestRelease and the viper BUILD
// value, so they must not run in parallel with each other or with other tests
// that call ServerVersionHandler.
func useLatestReleaseLookup(t *testing.T, lookup func(org, repo string) ([]string, error)) *latestReleaseCache {
	t.Helper()
	prev := serverLatestRelease
	serverLatestRelease = &latestReleaseCache{lookup: lookup}
	t.Cleanup(func() { serverLatestRelease = prev })
	return serverLatestRelease
}

func getServerVersion(ctx context.Context) (system.SystemVersion, error) {
	var v system.SystemVersion
	log, err := logger.New("server-version-test", logger.Options{})
	if err != nil {
		return v, err
	}
	h := &Handler{log: log}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/system/version", nil).WithContext(ctx)
	h.ServerVersionHandler(rec, req)
	if rec.Code != http.StatusOK {
		return v, fmt.Errorf("status = %d, want 200", rec.Code)
	}
	err = json.Unmarshal(rec.Body.Bytes(), &v)
	return v, err
}

func TestServerVersionDoesNotWaitOnBlockedLookup(t *testing.T) {
	viper.Set("BUILD", "v1.0.80")
	t.Cleanup(func() { viper.Set("BUILD", "") })
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	useLatestReleaseLookup(t, func(_, _ string) ([]string, error) {
		<-release
		return []string{"v1.0.88"}, nil
	})

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	v, err := getServerVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("version request took %s while the release lookup was blocked", elapsed)
	}
	if v.Build == nil || *v.Build != "v1.0.80" {
		t.Fatalf("build = %v, want v1.0.80", v.Build)
	}
	if v.Latest != nil || v.Outdated != nil {
		t.Fatalf("latest/outdated set without a known release: %v %v", v.Latest, v.Outdated)
	}
}

func TestServerVersionCoalescesAndCachesLookup(t *testing.T) {
	viper.Set("BUILD", "v1.0.80")
	t.Cleanup(func() { viper.Set("BUILD", "") })
	var calls int32
	useLatestReleaseLookup(t, func(_, _ string) ([]string, error) {
		atomic.AddInt32(&calls, 1)
		time.Sleep(50 * time.Millisecond)
		return []string{"v1.0.87", "v1.0.88"}, nil
	})

	var wg sync.WaitGroup
	results := make([]system.SystemVersion, 5)
	errs := make([]error, 5)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = getServerVersion(context.Background())
		}(i)
	}
	wg.Wait()
	for i, v := range results {
		if errs[i] != nil {
			t.Fatal(errs[i])
		}
		if v.Latest == nil || *v.Latest != "v1.0.88" || v.Outdated == nil || !*v.Outdated {
			t.Fatalf("latest/outdated = %v/%v, want v1.0.88/true", v.Latest, v.Outdated)
		}
	}
	if _, err := getServerVersion(context.Background()); err != nil {
		t.Fatal(err)
	}

	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("release lookups = %d, want 1", got)
	}
}

func TestLatestReleaseCacheKeepsLastReleaseOnFailure(t *testing.T) {
	var fail atomic.Bool
	c := &latestReleaseCache{lookup: func(_, _ string) ([]string, error) {
		if fail.Load() {
			return nil, errors.New("github unreachable")
		}
		return []string{"v1.0.88"}, nil
	}}

	if latest, err := c.get(context.Background()); err != nil || latest != "v1.0.88" {
		t.Fatalf("get = %q, %v; want v1.0.88, nil", latest, err)
	}

	// expire the cached value and make the next lookup fail
	fail.Store(true)
	c.mu.Lock()
	c.nextCheck = time.Time{}
	c.mu.Unlock()

	latest, err := c.get(context.Background())
	if err == nil || latest != "v1.0.88" {
		t.Fatalf("get = %q, %v; want last known v1.0.88 and an error", latest, err)
	}
	c.mu.Lock()
	retryIn := time.Until(c.nextCheck)
	c.mu.Unlock()
	if retryIn <= 0 || retryIn > latestReleaseRetry {
		t.Fatalf("next check in %s, want within %s", retryIn, latestReleaseRetry)
	}
}

func TestLatestReleaseCacheRecoversLookupPanic(t *testing.T) {
	c := &latestReleaseCache{lookup: func(_, _ string) ([]string, error) {
		panic("unexpected releases page")
	}}
	if latest, err := c.get(context.Background()); err == nil || latest != "" {
		t.Fatalf("get = %q, %v; want empty and an error", latest, err)
	}
}

func TestLatestReleaseCacheDoesNotReturnStaleErrorWhileLookupRuns(t *testing.T) {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	c := &latestReleaseCache{lookup: func(_, _ string) ([]string, error) {
		<-release
		return []string{"v1.0.88"}, nil
	}}
	// an earlier failed lookup whose retry time has passed
	c.err = errors.New("earlier failure")

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if latest, err := c.get(ctx); err != nil || latest != "" {
		t.Fatalf("get = %q, %v; want empty and no error while the lookup runs", latest, err)
	}
}
