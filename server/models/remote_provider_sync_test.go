package models

import (
	"sync"
	"testing"
	"time"
)

func newSyncCapableRemoteProvider() *RemoteProvider {
	return &RemoteProvider{
		ProviderProperties: ProviderProperties{
			Capabilities: Capabilities{
				{
					Feature:  SyncPrefs,
					Endpoint: "/user/preferences",
				},
			},
		},
	}
}

func TestRemoteProvider_StopSyncPreferencesIdempotentAndConcurrent(t *testing.T) {
	rp := newSyncCapableRemoteProvider()
	rp.SyncPreferences()

	done := make(chan struct{})
	go func() {
		defer close(done)
		var wg sync.WaitGroup
		for i := 0; i < 16; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				rp.StopSyncPreferences()
			}()
		}
		wg.Wait()
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("StopSyncPreferences deadlocked when called concurrently and multiple times")
	}

	// Subsequent call after stop must also return immediately without blocking.
	rp.StopSyncPreferences()
}

func TestRemoteProvider_SyncPreferencesConcurrentWithStop(t *testing.T) {
	for iter := 0; iter < 50; iter++ {
		rp := newSyncCapableRemoteProvider()
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			rp.SyncPreferences()
		}()
		go func() {
			defer wg.Done()
			rp.StopSyncPreferences()
		}()
		wg.Wait()
		rp.StopSyncPreferences()
	}
}

func TestRemoteProvider_StopSyncPreferencesWithoutStart(t *testing.T) {
	rp := newSyncCapableRemoteProvider()
	rp.StopSyncPreferences()
	rp.StopSyncPreferences()

	// Starting after stop must be a safe no-op and must not leak a goroutine.
	rp.SyncPreferences()

	rp.syncMu.Lock()
	started := rp.syncStopChan != nil
	rp.syncMu.Unlock()
	if started {
		t.Fatal("expected SyncPreferences after StopSyncPreferences not to initialize sync channels")
	}
}
