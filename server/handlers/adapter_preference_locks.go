package handlers

import (
	"net/http"
	"sync"
)

func shouldLockUserPreferences(req *http.Request) bool {
	if req == nil || req.URL == nil {
		return false
	}
	switch req.URL.Path {
	case "/api/system/sync", "/api/system/adapter/manage":
		return true
	case "/api/user/prefs":
		switch req.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
			return true
		default:
			return false
		}
	default:
		return false
	}
}

type adapterPreferenceLockEntry struct {
	mu   sync.Mutex
	refs int
}

// adapterPreferenceLockSet serializes adapter preference operations per user.
// Its zero value is ready for use.
type adapterPreferenceLockSet struct {
	mu      sync.Mutex
	entries map[string]*adapterPreferenceLockEntry
}

func (l *adapterPreferenceLockSet) lock(userID string) func() {
	l.mu.Lock()
	if l.entries == nil {
		l.entries = make(map[string]*adapterPreferenceLockEntry)
	}
	entry := l.entries[userID]
	if entry == nil {
		entry = &adapterPreferenceLockEntry{}
		l.entries[userID] = entry
	}
	entry.refs++
	l.mu.Unlock()

	entry.mu.Lock()

	return func() {
		entry.mu.Unlock()

		l.mu.Lock()
		entry.refs--
		if entry.refs == 0 {
			delete(l.entries, userID)
		}
		l.mu.Unlock()
	}
}
