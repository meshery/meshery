package models

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models/connections"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/schemas/models/core"
	schemasConnection "github.com/meshery/schemas/models/v1beta3/connection"
)

// replacingRemote is a fake remote provider that stores one connection. Its PUT
// follows the updateConnection contract: the body is a ConnectionPayload, and it
// replaces the stored connection, so a field the body leaves out is stored empty.
// Keep it that way. A fake that applies only the fields it receives cannot fail
// for issue #8716.
type replacingRemote struct {
	mu     sync.Mutex
	stored connections.Connection
	puts   []map[string]any

	// afterGet changes the stored connection once a GET has been answered, as
	// another client would between a caller's read and its PUT.
	afterGet func(stored *connections.Connection)
	// getStatus and putStatus, when set, are answered instead of a success.
	getStatus, putStatus int
}

func (r *replacingRemote) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	r.mu.Lock()
	defer r.mu.Unlock()

	switch req.Method {
	case http.MethodGet:
		if r.getStatus != 0 {
			w.WriteHeader(r.getStatus)
			return
		}
		_ = json.NewEncoder(w).Encode(r.stored)
		if r.afterGet != nil {
			r.afterGet(&r.stored)
		}
	case http.MethodPut:
		raw, _ := io.ReadAll(req.Body)
		var body map[string]any
		var payload schemasConnection.ConnectionPayload
		if json.Unmarshal(raw, &body) != nil || json.Unmarshal(raw, &payload) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		r.puts = append(r.puts, body)
		if r.putStatus != 0 {
			w.WriteHeader(r.putStatus)
			return
		}
		r.stored.Name = payload.Name
		r.stored.Kind = payload.Kind
		r.stored.ConnectionType = payload.Type
		r.stored.SubType = payload.SubType
		r.stored.Status = connections.ConnectionStatus(payload.Status)
		r.stored.Metadata = payload.Metadata
		r.stored.CredentialID = payload.CredentialID
		_ = json.NewEncoder(w).Encode(r.stored)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// provider starts the fake and returns a RemoteProvider that talks to it.
func (r *replacingRemote) provider(t *testing.T) *RemoteProvider {
	t.Helper()
	server := httptest.NewServer(r)
	t.Cleanup(server.Close)
	provider := newTestRemoteProvider(t, server.URL)
	provider.Capabilities = persistConnectionCapability()
	return provider
}

func storedKubernetesConnection(status connections.ConnectionStatus) connections.Connection {
	credentialID := core.Uuid(uuid.Must(uuid.NewV4()))
	return connections.Connection{
		ID:             core.Uuid(uuid.Must(uuid.NewV4())),
		Name:           "prod-cluster",
		Kind:           "kubernetes",
		ConnectionType: "platform",
		SubType:        "orchestrator",
		Status:         status,
		Metadata:       core.Map{"server": "https://10.0.0.1:6443"},
		CredentialID:   &credentialID,
	}
}

// remoteStatusWriters are the provider methods that change a connection's status
// by id. Each is given nothing but the new status.
var remoteStatusWriters = map[string]func(p *RemoteProvider, id core.Uuid, status connections.ConnectionStatus) (*connections.Connection, error){
	"UpdateConnectionById": func(p *RemoteProvider, id core.Uuid, status connections.ConnectionStatus) (*connections.Connection, error) {
		return p.UpdateConnectionById("test-token", &connections.ConnectionPayload{Status: status}, id.String())
	},
	"UpdateConnectionStatusByID": func(p *RemoteProvider, id core.Uuid, status connections.ConnectionStatus) (*connections.Connection, error) {
		updated, _, err := p.UpdateConnectionStatusByID("test-token", id, status)
		return updated, err
	},
	"UpdateConnectionStatusIf": func(p *RemoteProvider, id core.Uuid, status connections.ConnectionStatus) (*connections.Connection, error) {
		_, updated, err := p.UpdateConnectionStatusIf("test-token", id, backgroundManagedStatuses, status)
		return updated, err
	},
}

// backgroundManagedStatuses are the statuses a background Discovery may move a
// connection from (machines.discoveryManagedStatuses).
var backgroundManagedStatuses = []connections.ConnectionStatus{
	connections.DISCOVERED,
	connections.REGISTERED,
	connections.CONNECTED,
	connections.NOTFOUND,
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	encoded, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal %T: %v", v, err)
	}
	return string(encoded)
}

// TestRemoteProviderStatusUpdateKeepsRestOfConnection is the regression test for
// issue #8716: a status change must not blank the connection's name, or anything
// else, on a remote provider.
func TestRemoteProviderStatusUpdateKeepsRestOfConnection(t *testing.T) {
	for name, write := range remoteStatusWriters {
		t.Run(name, func(t *testing.T) {
			remote := &replacingRemote{stored: storedKubernetesConnection(connections.DISCOVERED)}
			want := remote.stored
			want.Status = connections.CONNECTED

			updated, err := write(remote.provider(t), want.ID, connections.CONNECTED)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got, want := mustJSON(t, remote.stored), mustJSON(t, want); got != want {
				t.Errorf("stored connection\n got %s\nwant %s", got, want)
			}
			if got, want := mustJSON(t, updated), mustJSON(t, want); got != want {
				t.Errorf("returned connection\n got %s\nwant %s", got, want)
			}
		})
	}
}

// TestRemoteProviderStatusUpdateCarriesEveryContractField fails when the
// updateConnection contract gains a field that a status update would wipe. To fix
// a failure, add the field to connections.ConnectionPayload and to
// connections.MergePayloadOntoExisting.
func TestRemoteProviderStatusUpdateCarriesEveryContractField(t *testing.T) {
	remote := &replacingRemote{stored: storedKubernetesConnection(connections.DISCOVERED)}
	var stored map[string]any
	if err := json.Unmarshal([]byte(mustJSON(t, remote.stored)), &stored); err != nil {
		t.Fatalf("decode stored connection: %v", err)
	}
	if _, _, err := remote.provider(t).UpdateConnectionStatusByID("test-token", remote.stored.ID, connections.CONNECTED); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(remote.puts) != 1 {
		t.Fatalf("PUT requests = %d, want 1", len(remote.puts))
	}
	sent := remote.puts[0]

	// Fields the remote does not store on the connection have nothing to lose:
	// credentialSecret is not part of Connection, and styles is not a column.
	persisted := map[string]bool{}
	for field := range reflect.TypeFor[connections.Connection]().Fields() {
		persisted[jsonFieldName(field)] = field.Tag.Get("db") != "-"
	}

	for field := range reflect.TypeFor[schemasConnection.ConnectionPayload]().Fields() {
		name := jsonFieldName(field)
		if name == "status" || !persisted[name] {
			continue
		}
		if value := stored[name]; value == nil || reflect.ValueOf(value).IsZero() {
			t.Errorf("storedKubernetesConnection leaves %q empty, so this test cannot tell whether it is carried: set it", name)
			continue
		}
		if !reflect.DeepEqual(sent[name], stored[name]) {
			t.Errorf("a status update sends %s = %v, want the stored %v: the remote would overwrite it", name, sent[name], stored[name])
		}
	}
}

func jsonFieldName(field reflect.StructField) string {
	name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
	return name
}

// TestRemoteProviderUnchangedStatusIsNotWritten covers the steady state.
// Discovery re-runs each time the UI loads and nearly always finds the status it
// has already stored. Putting that row back would undo whatever the user saved in
// the meantime, such as a new name.
func TestRemoteProviderUnchangedStatusIsNotWritten(t *testing.T) {
	for _, name := range []string{"UpdateConnectionStatusByID", "UpdateConnectionStatusIf"} {
		t.Run(name, func(t *testing.T) {
			remote := &replacingRemote{
				stored:   storedKubernetesConnection(connections.CONNECTED),
				afterGet: func(stored *connections.Connection) { stored.Name = "renamed-by-user" },
			}
			updated, err := remoteStatusWriters[name](remote.provider(t), remote.stored.ID, connections.CONNECTED)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if updated == nil || updated.Status != connections.CONNECTED {
				t.Errorf("returned connection = %+v, want the stored one, connected", updated)
			}
			if len(remote.puts) != 0 {
				t.Errorf("PUT requests = %v, want none", remote.puts)
			}
			if remote.stored.Name != "renamed-by-user" {
				t.Errorf("stored name = %q, want the user's rename to survive", remote.stored.Name)
			}
		})
	}
}

// TestRemoteProviderUpdateConnectionStatusIfReportsApplied pins what the caller is
// told. A connection already in the new status counts as applied, as it does on
// the local provider, whose UPDATE matches that row too.
func TestRemoteProviderUpdateConnectionStatusIfReportsApplied(t *testing.T) {
	tests := []struct {
		name        string
		stored      connections.ConnectionStatus
		wantApplied bool
		wantPuts    int
	}{
		{name: "status changes", stored: connections.NOTFOUND, wantApplied: true, wantPuts: 1},
		{name: "status already set", stored: connections.CONNECTED, wantApplied: true, wantPuts: 0},
		{name: "status outside the expected set", stored: connections.DISCONNECTED, wantApplied: false, wantPuts: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			remote := &replacingRemote{stored: storedKubernetesConnection(tt.stored)}
			applied, _, err := remote.provider(t).UpdateConnectionStatusIf("test-token", remote.stored.ID, backgroundManagedStatuses, connections.CONNECTED)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if applied != tt.wantApplied {
				t.Errorf("applied = %v, want %v", applied, tt.wantApplied)
			}
			if len(remote.puts) != tt.wantPuts {
				t.Errorf("PUT requests = %d, want %d", len(remote.puts), tt.wantPuts)
			}
		})
	}
}

// TestRemoteProviderStatusUpdateNeedsStoredConnection checks that nothing is sent
// when the stored connection is unknown: without it the PUT would be partial.
func TestRemoteProviderStatusUpdateNeedsStoredConnection(t *testing.T) {
	for name, write := range remoteStatusWriters {
		t.Run(name+" when the read fails", func(t *testing.T) {
			remote := &replacingRemote{
				stored:    storedKubernetesConnection(connections.DISCOVERED),
				getStatus: http.StatusInternalServerError,
			}
			if _, err := write(remote.provider(t), remote.stored.ID, connections.CONNECTED); err == nil {
				t.Error("expected an error")
			}
			if len(remote.puts) != 0 {
				t.Errorf("PUT requests = %v, want none", remote.puts)
			}
		})
	}

	t.Run("putConnection without a stored connection", func(t *testing.T) {
		remote := &replacingRemote{stored: storedKubernetesConnection(connections.DISCOVERED)}
		change := &connections.ConnectionPayload{ID: remote.stored.ID, Status: connections.CONNECTED}
		if _, _, err := remote.provider(t).putConnection("test-token", change, nil); err == nil {
			t.Error("expected an error")
		}
		if len(remote.puts) != 0 {
			t.Errorf("PUT requests = %v, want none", remote.puts)
		}
	})
}

// TestRemoteProviderStatusUpdateReportsRefusal checks that a refused PUT keeps the
// provider's status and the status-update error code the state machine helpers
// look for.
func TestRemoteProviderStatusUpdateReportsRefusal(t *testing.T) {
	remote := &replacingRemote{
		stored:    storedKubernetesConnection(connections.DISCOVERED),
		putStatus: http.StatusConflict,
	}
	provider := remote.provider(t)

	_, statusCode, err := provider.UpdateConnectionStatusByID("test-token", remote.stored.ID, connections.CONNECTED)
	if statusCode != http.StatusConflict {
		t.Errorf("status code = %d, want %d", statusCode, http.StatusConflict)
	}
	if code := meshkiterrors.GetCode(err); code != ErrUpdateConnectionStatusCode {
		t.Errorf("UpdateConnectionStatusByID error code = %q, want %q", code, ErrUpdateConnectionStatusCode)
	}

	applied, _, err := provider.UpdateConnectionStatusIf("test-token", remote.stored.ID, backgroundManagedStatuses, connections.CONNECTED)
	if applied {
		t.Error("applied = true for a refused write")
	}
	if code := meshkiterrors.GetCode(err); code != ErrUpdateConnectionStatusCode {
		t.Errorf("UpdateConnectionStatusIf error code = %q, want %q", code, ErrUpdateConnectionStatusCode)
	}
}
