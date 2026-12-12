package handlers

import "sync"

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
