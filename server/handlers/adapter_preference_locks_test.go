package handlers

import (
	"testing"
	"time"
)

func TestAdapterPreferenceLockSetSerializesSameUser(t *testing.T) {
	var locks adapterPreferenceLockSet

	unlockFirst := locks.lock("user-1")
	secondAcquired := make(chan func(), 1)

	go func() {
		secondAcquired <- locks.lock("user-1")
	}()

	select {
	case unlockSecond := <-secondAcquired:
		unlockSecond()
		unlockFirst()
		t.Fatal("second lock for the same user acquired before the first was released")
	case <-time.After(25 * time.Millisecond):
	}

	unlockFirst()

	select {
	case unlockSecond := <-secondAcquired:
		unlockSecond()
	case <-time.After(time.Second):
		t.Fatal("second lock did not acquire after the first was released")
	}
}

func TestAdapterPreferenceLockSetDoesNotBlockDifferentUsers(t *testing.T) {
	var locks adapterPreferenceLockSet

	unlockFirst := locks.lock("user-1")
	defer unlockFirst()

	secondAcquired := make(chan func(), 1)
	go func() {
		secondAcquired <- locks.lock("user-2")
	}()

	select {
	case unlockSecond := <-secondAcquired:
		unlockSecond()
	case <-time.After(time.Second):
		t.Fatal("lock for a different user was blocked")
	}
}
