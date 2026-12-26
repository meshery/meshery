package models

import (
	"testing"

	"github.com/meshery/meshery/server/models/connections"
)

// TestRemoteProviderUpdateConnectionStatusIfDisconnectBetweenReadAndPut
// pins the residual window on the remote path (issue #23248). The remote
// provider has no conditional-update API, so UpdateConnectionStatusIf
// reads the stored status and then PUTs the new one, and a disconnect
// landing between the read and the PUT is overwritten by the PUT: after
// it, the stored status is the Discovery's state, not DISCONNECTED, and
// the reporting-path gate re-reads the status the PUT already wrote, so
// it passes too. The fake remote below lands the disconnect once the GET
// has already returned NOTFOUND and before the PUT is applied. This test
// documents that window as it stands: update it, do not delete it, when a
// conditional-update API lands on the remote side.
func TestRemoteProviderUpdateConnectionStatusIfDisconnectBetweenReadAndPut(t *testing.T) {
	remote := &replacingRemote{
		stored: storedKubernetesConnection(connections.NOTFOUND),
		// Exactly the window the local store closes with one
		// UPDATE ... WHERE status IN (...) statement.
		afterGet: func(stored *connections.Connection) { stored.Status = connections.DISCONNECTED },
	}

	applied, updated, err := remote.provider(t).UpdateConnectionStatusIf("test-token", remote.stored.ID, backgroundManagedStatuses, connections.CONNECTED)
	if err != nil {
		t.Fatalf("UpdateConnectionStatusIf returned an error: %v", err)
	}
	if !applied {
		t.Fatalf("applied = false, want true (the read saw NOTFOUND, so the write went ahead)")
	}
	if updated == nil || updated.Status != connections.CONNECTED {
		t.Fatalf("updated status = %v, want CONNECTED", updated)
	}

	// The intervening disconnect did not survive: the PUT overwrote
	// DISCONNECTED with CONNECTED. This is the residual window on the
	// remote path — it needs a conditional-update API on the remote
	// side to close, tracked as a follow-up to issue #23248.
	if remote.stored.Status != connections.CONNECTED {
		t.Fatalf("stored status after PUT = %q, want %q (the test models the disconnect being overwritten)", remote.stored.Status, connections.CONNECTED)
	}
}
