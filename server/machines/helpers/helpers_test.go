package helpers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshery/server/machines/grafana"
	"github.com/meshery/meshery/server/machines/kubernetes"
	"github.com/meshery/meshery/server/machines/prometheus"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/database"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/schemas/models/core"
)

// HasMachineContext gates every site that drives a state machine returned by
// InitializeMachineWithContext. It has to reject both shapes of a failed
// initialization: the nil instance returned on the first attempt, and the
// cached, non-nil-but-Context-less instance every later attempt gets back.
func TestHasMachineContext(t *testing.T) {
	tests := []struct {
		name string
		inst *machines.StateMachine
		want bool
	}{
		{
			name: "nil instance",
			inst: nil,
			want: false,
		},
		{
			// Defensive check: an uninitialized or broken instance whose Context
			// was never assigned must be rejected even if encountered.
			name: "cached instance whose Start failed",
			inst: &machines.StateMachine{Context: nil},
			want: false,
		},
		{
			// Latent today - no InitFunc returns a typed-nil - but a bare
			// `Context == nil` check would wrongly accept this, and the cast that
			// follows would yield a nil pointer with a nil error.
			name: "boxed typed-nil context",
			inst: &machines.StateMachine{Context: (*kubernetes.MachineCtx)(nil)},
			want: false,
		},
		{
			// Readiness is only about the Context having been assigned; whether it
			// is the *right* type is the caller's cast to report as a real error.
			name: "non-kubernetes context is still assigned",
			inst: &machines.StateMachine{Context: &struct{ notAMachineCtx bool }{}},
			want: true,
		},
		{
			name: "fully initialized instance",
			inst: &machines.StateMachine{Context: &kubernetes.MachineCtx{}},
			want: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := HasMachineContext(tt.inst); got != tt.want {
				t.Fatalf("HasMachineContext() = %v, want %v", got, tt.want)
			}
		})
	}
}

// getMachine must not carry a hardcoded allowlist of connection kinds. The
// registerable set is the set of registered connection definitions
// (models/.../connections/*.json) — that is what the Create Connection wizard
// builds its kind list from — so a kind that ships a definition but has no
// bespoke verify action (artifacthub, github) has to get the default machine
// rather than meshery-server-1218.
func TestGetMachineCoversEveryDefinitionKind(t *testing.T) {
	connID := uuid.Must(uuid.NewV4()).String()
	userID := core.Uuid(uuid.Must(uuid.NewV4()))
	log, err := logger.New("test", logger.Options{Format: logger.JsonLogFormat})
	if err != nil {
		t.Fatalf("logger.New() error = %v", err)
	}

	tests := []struct {
		kind string
		// Every kind registers through the default register action; kinds
		// with a reachability probe run their own action on entry to
		// CONNECTED, the rest the default machine's no-op action.
		wantConnectAction machines.Action
	}{
		{kind: "kubernetes"},
		{kind: "grafana", wantConnectAction: &grafana.ConnectAction{}},
		{kind: "prometheus", wantConnectAction: &prometheus.ConnectAction{}},
		{kind: "artifacthub", wantConnectAction: &machines.DefaultAction{}},
		{kind: "github", wantConnectAction: &machines.DefaultAction{}},
		// Any other definition-backed kind must resolve too, not error.
		{kind: "some-future-kind", wantConnectAction: &machines.DefaultAction{}},
	}

	for _, tt := range tests {
		t.Run(tt.kind, func(t *testing.T) {
			mch, err := getMachine(machines.DISCOVERED, tt.kind, connID, userID, log, nil)
			if err != nil {
				t.Fatalf("getMachine(%q) error = %v, want nil", tt.kind, err)
			}
			if mch == nil {
				t.Fatalf("getMachine(%q) returned a nil machine", tt.kind)
			}

			if tt.kind == "kubernetes" {
				// The bespoke Kubernetes machine owns its own state set.
				return
			}

			got := reflect.TypeOf(mch.States[machines.REGISTERED].Action)
			if want := reflect.TypeOf(&machines.DefaultRegisterAction{}); got != want {
				t.Fatalf("getMachine(%q) REGISTERED action = %v, want %v", tt.kind, got, want)
			}
			got = reflect.TypeOf(mch.States[machines.CONNECTED].Action)
			if want := reflect.TypeOf(tt.wantConnectAction); got != want {
				t.Fatalf("getMachine(%q) CONNECTED action = %v, want %v", tt.kind, got, want)
			}
		})
	}
}

// newLocalProvider returns a local provider backed by a fresh SQLite database
// holding the connections and credentials tables, so a test drives the
// persistence a running server does instead of a provider-less machine that
// skips it.
func newLocalProvider(t *testing.T) *models.DefaultLocalProvider {
	t.Helper()
	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: filepath.Join(t.TempDir(), "test.db")})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.DBClose() })
	if err := db.AutoMigrate(connections.Connection{}, models.Credential{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return &models.DefaultLocalProvider{
		ConnectionPersister: &models.ConnectionPersister{DB: &db},
		GenericPersister:    &db,
	}
}

// The default machine registers a connection the way the Create Connection
// wizard drives it: a fresh id that nothing has stored yet, a register event,
// then a connect event. Register adds the connection and its credential, so
// connect - and SendEvent's status write after each event - find it stored.
func TestDefaultMachineRegistersAndConnectsAFreshConnection(t *testing.T) {
	userID := core.Uuid(uuid.Must(uuid.NewV4()))
	sysID := core.Uuid(uuid.Must(uuid.NewV4()))
	log, err := logger.New("test", logger.Options{Format: logger.JsonLogFormat})
	if err != nil {
		t.Fatalf("logger.New() error = %v", err)
	}
	ctx := context.WithValue(context.Background(), models.UserCtxKey, &models.User{ID: userID})
	ctx = context.WithValue(ctx, models.SystemIDKey, &sysID)

	for _, kind := range []string{"github", "artifacthub", "some-future-kind"} {
		t.Run(kind, func(t *testing.T) {
			provider := newLocalProvider(t)
			id := core.Uuid(uuid.Must(uuid.NewV4()))
			mch, err := getMachine(machines.DISCOVERED, kind, id.String(), userID, log, nil)
			if err != nil {
				t.Fatalf("getMachine(%q) error = %v", kind, err)
			}
			mch.Provider = provider

			payload := connections.ConnectionPayload{
				ID:               id,
				Kind:             kind,
				Name:             "my-" + kind,
				MetaData:         map[string]interface{}{"url": "https://example.com"},
				CredentialSecret: map[string]interface{}{"name": "my-" + kind + "-cred", "token": "s3cret"},
			}

			if _, err := mch.SendEvent(ctx, machines.Register, payload); err != nil {
				t.Fatalf("SendEvent(Register) error = %v, want nil", err)
			}
			stored := assertStoredStatus(t, provider, id, connections.REGISTERED)
			if stored.Name != payload.Name || stored.Kind != kind || stored.Metadata["url"] != "https://example.com" {
				t.Fatalf("stored connection = %+v, want the registered payload", stored)
			}
			if stored.CredentialID == nil || stored.CredentialID.IsNil() {
				t.Fatalf("stored connection links no credential, want the one saved at register")
			}
			cred, _, err := provider.GetCredentialByID("", *stored.CredentialID)
			if err != nil {
				t.Fatalf("GetCredentialByID(%s): %v", *stored.CredentialID, err)
			}
			if cred.Name != "my-"+kind+"-cred" || cred.Type != kind {
				t.Fatalf("stored credential = %q/%q, want the registered secret", cred.Name, cred.Type)
			}

			if _, err := mch.SendEvent(ctx, machines.Connect, payload); err != nil {
				t.Fatalf("SendEvent(Connect) error = %v, want nil", err)
			}
			connected := assertStoredStatus(t, provider, id, connections.CONNECTED)
			if connected.CredentialID == nil || *connected.CredentialID != *stored.CredentialID {
				t.Fatalf("credential after connect = %v, want %s kept", connected.CredentialID, *stored.CredentialID)
			}
		})
	}
}

// Register links an existing credential named by the payload instead of saving
// a new one, and links none when it is given neither.
func TestDefaultMachineRegisterCredentialChoices(t *testing.T) {
	userID := core.Uuid(uuid.Must(uuid.NewV4()))
	otherUser := core.Uuid(uuid.Must(uuid.NewV4()))
	sysID := core.Uuid(uuid.Must(uuid.NewV4()))
	log, err := logger.New("test", logger.Options{Format: logger.JsonLogFormat})
	if err != nil {
		t.Fatalf("logger.New() error = %v", err)
	}
	ctx := context.WithValue(context.Background(), models.UserCtxKey, &models.User{ID: userID})
	ctx = context.WithValue(ctx, models.SystemIDKey, &sysID)
	missing := core.Uuid(uuid.Must(uuid.NewV4()))

	// owned and foreign are seeded into each subtest's provider: a credential
	// of the registering user, and one of another user.
	var owned, foreign core.Uuid
	tests := []struct {
		name     string
		payload  func(p *connections.ConnectionPayload)
		wantCred func() *core.Uuid
		wantErr  bool
	}{
		{name: "existing credential by credentialId", payload: func(p *connections.ConnectionPayload) { p.CredentialID = &owned }, wantCred: func() *core.Uuid { return &owned }},
		{name: "existing credential by credentialSecret id", payload: func(p *connections.ConnectionPayload) {
			p.CredentialSecret = map[string]interface{}{"id": owned.String()}
		}, wantCred: func() *core.Uuid { return &owned }},
		{name: "no credential", payload: func(*connections.ConnectionPayload) {}},
		{name: "credentialId that does not exist", payload: func(p *connections.ConnectionPayload) { p.CredentialID = &missing }, wantErr: true},
		{name: "credentialSecret id that does not exist", payload: func(p *connections.ConnectionPayload) {
			p.CredentialSecret = map[string]interface{}{"id": missing.String()}
		}, wantErr: true},
		{name: "credential of another user", payload: func(p *connections.ConnectionPayload) { p.CredentialID = &foreign }, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			provider := newLocalProvider(t)
			seed := func(owner core.Uuid) core.Uuid {
				cred, err := provider.SaveUserCredential("", &models.Credential{Name: "seeded", UserId: owner, Type: "github", Secret: map[string]interface{}{"token": "ghp_x"}})
				if err != nil {
					t.Fatalf("seed credential: %v", err)
				}
				return cred.ID
			}
			owned, foreign = seed(userID), seed(otherUser)
			id := core.Uuid(uuid.Must(uuid.NewV4()))
			mch, err := getMachine(machines.DISCOVERED, "github", id.String(), userID, log, nil)
			if err != nil {
				t.Fatalf("getMachine error = %v", err)
			}
			mch.Provider = provider
			payload := connections.ConnectionPayload{ID: id, Kind: "github", Name: "gh"}
			tt.payload(&payload)

			_, err = mch.SendEvent(ctx, machines.Register, payload)
			var credCount int64
			provider.GetGenericPersister().Model(&models.Credential{}).Count(&credCount)
			if credCount != 2 {
				t.Fatalf("credentials stored = %d, want only the 2 seeded", credCount)
			}
			if tt.wantErr {
				if err == nil {
					t.Fatal("SendEvent(Register) error = nil, want the credential to be rejected")
				}
				if _, _, getErr := provider.GetConnectionByID("", id); getErr == nil {
					t.Fatal("a connection was stored although its credential was rejected")
				}
				return
			}
			if err != nil {
				t.Fatalf("SendEvent(Register) error = %v, want nil", err)
			}
			stored := assertStoredStatus(t, provider, id, connections.REGISTERED)
			if tt.wantCred == nil {
				if stored.CredentialID != nil && !stored.CredentialID.IsNil() {
					t.Fatalf("credentialId = %s, want none", *stored.CredentialID)
				}
				return
			}
			if want := tt.wantCred(); stored.CredentialID == nil || *stored.CredentialID != *want {
				t.Fatalf("credentialId = %v, want %s", stored.CredentialID, *want)
			}
		})
	}
}

// A machine with no provider cannot register: it has nowhere to add the
// connection, so Register fails instead of reporting a success it did not
// persist.
func TestDefaultMachineRegisterWithoutProviderFails(t *testing.T) {
	userID := core.Uuid(uuid.Must(uuid.NewV4()))
	sysID := core.Uuid(uuid.Must(uuid.NewV4()))
	log, err := logger.New("test", logger.Options{Format: logger.JsonLogFormat})
	if err != nil {
		t.Fatalf("logger.New() error = %v", err)
	}
	ctx := context.WithValue(context.Background(), models.UserCtxKey, &models.User{ID: userID})
	ctx = context.WithValue(ctx, models.SystemIDKey, &sysID)
	id := uuid.Must(uuid.NewV4())
	mch, err := getMachine(machines.DISCOVERED, "github", id.String(), userID, log, nil)
	if err != nil {
		t.Fatalf("getMachine error = %v", err)
	}

	_, err = mch.SendEvent(ctx, machines.Register, connections.ConnectionPayload{ID: id, Kind: "github"})
	if err == nil {
		t.Fatalf("SendEvent(Register) error = nil, want %s", machines.ErrProviderUnavailableCode)
	}
	if code := meshkiterrors.GetCode(err); code != machines.ErrProviderUnavailableCode {
		t.Fatalf("error code = %q, want %q", code, machines.ErrProviderUnavailableCode)
	}
	if mch.CurrentState != machines.DISCOVERED {
		t.Fatalf("CurrentState = %q, want %q (nothing advanced)", mch.CurrentState, machines.DISCOVERED)
	}
}

// The Create Connection wizard retries a failed connect with the same id:
// register again with the corrected details, then connect. Re-registering
// links the new credential to the stored connection, so the retry connects.
func TestFailedConnectCanReRegisterAndConnect(t *testing.T) {
	userID := core.Uuid(uuid.Must(uuid.NewV4()))
	sysID := core.Uuid(uuid.Must(uuid.NewV4()))
	log, err := logger.New("test", logger.Options{Format: logger.JsonLogFormat})
	if err != nil {
		t.Fatalf("logger.New() error = %v", err)
	}
	ctx := context.WithValue(context.Background(), models.UserCtxKey, &models.User{ID: userID})
	ctx = context.WithValue(ctx, models.SystemIDKey, &sysID)
	srv := fakeTelemetryServer(t, "grafana", "Bearer good-key")
	provider := newLocalProvider(t)
	id := core.Uuid(uuid.Must(uuid.NewV4()))
	mch, err := getMachine(machines.DISCOVERED, "grafana", id.String(), userID, log, nil)
	if err != nil {
		t.Fatalf("getMachine error = %v", err)
	}
	mch.Provider = provider
	payload := func(key string) connections.ConnectionPayload {
		return connections.ConnectionPayload{
			ID:               id,
			Kind:             "grafana",
			Name:             "my-grafana",
			MetaData:         map[string]interface{}{"url": srv.URL},
			CredentialSecret: map[string]interface{}{"name": "my-grafana-cred", "grafanaAPIKey": key},
		}
	}

	if _, err := mch.SendEvent(ctx, machines.Register, payload("bad-key")); err != nil {
		t.Fatalf("first SendEvent(Register) error = %v", err)
	}
	first := assertStoredStatus(t, provider, id, connections.REGISTERED)
	if _, err := mch.SendEvent(ctx, machines.Connect, payload("bad-key")); err == nil {
		t.Fatalf("SendEvent(Connect) with a rejected key error = nil, want the failed verification")
	}

	if _, err := mch.SendEvent(ctx, machines.Register, payload("good-key")); err != nil {
		t.Fatalf("SendEvent(Register) retry error = %v, want nil", err)
	}
	retried := assertStoredStatus(t, provider, id, connections.REGISTERED)
	if retried.CredentialID == nil || *retried.CredentialID == *first.CredentialID {
		t.Fatalf("credentialId after re-register = %v, want a new one replacing %s", retried.CredentialID, *first.CredentialID)
	}
	if _, err := mch.SendEvent(ctx, machines.Connect, payload("good-key")); err != nil {
		t.Fatalf("SendEvent(Connect) retry error = %v, want nil", err)
	}
	assertStoredStatus(t, provider, id, connections.CONNECTED)

	var count int64
	provider.GetGenericPersister().Model(&connections.Connection{}).Count(&count)
	if count != 1 {
		t.Fatalf("stored connections = %d, want 1: a retry re-registers, it does not add another", count)
	}
}

// fakeTelemetryServer answers a kind's health probe: 200 when the request
// carries wantAuth, 401 otherwise.
func fakeTelemetryServer(t *testing.T, kind, wantAuth string) *httptest.Server {
	t.Helper()
	healthPath, okBody := "/api/health", `{"database":"ok","version":"10.4.2"}`
	if kind == "prometheus" {
		healthPath, okBody = "/api/v1/status/buildinfo", `{"status":"success","data":{"version":"2.50.0"}}`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != healthPath {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Header.Get("Authorization") != wantAuth {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"message":"unauthorized"}`))
			return
		}
		_, _ = w.Write([]byte(okBody))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// Grafana and Prometheus register like every kind - the connection and its
// credential are stored - and verify their endpoint at connect. A connect
// whose verification fails leaves the connection registered: it is stored,
// not connected, and the machine can still connect it.
func TestTelemetryMachinesVerifyAtConnect(t *testing.T) {
	userID := core.Uuid(uuid.Must(uuid.NewV4()))
	sysID := core.Uuid(uuid.Must(uuid.NewV4()))
	log, err := logger.New("test", logger.Options{Format: logger.JsonLogFormat})
	if err != nil {
		t.Fatalf("logger.New() error = %v", err)
	}
	ctx := context.WithValue(context.Background(), models.UserCtxKey, &models.User{ID: userID})
	ctx = context.WithValue(ctx, models.SystemIDKey, &sysID)

	for _, kind := range []string{"grafana", "prometheus"} {
		t.Run(kind, func(t *testing.T) {
			srv := fakeTelemetryServer(t, kind, "Bearer good-key")
			secretKey := "grafanaAPIKey"
			if kind == "prometheus" {
				secretKey = "secret"
			}
			newPayload := func(id core.Uuid, key string) connections.ConnectionPayload {
				return connections.ConnectionPayload{
					ID:               id,
					Kind:             kind,
					Name:             "my-" + kind,
					MetaData:         map[string]interface{}{"url": srv.URL},
					CredentialSecret: map[string]interface{}{"name": "my-" + kind + "-cred", secretKey: key},
				}
			}

			t.Run("reachable", func(t *testing.T) {
				provider := newLocalProvider(t)
				id := core.Uuid(uuid.Must(uuid.NewV4()))
				mch, err := getMachine(machines.DISCOVERED, kind, id.String(), userID, log, nil)
				if err != nil {
					t.Fatalf("getMachine error = %v", err)
				}
				mch.Provider = provider
				payload := newPayload(id, "good-key")

				if _, err := mch.SendEvent(ctx, machines.Register, payload); err != nil {
					t.Fatalf("SendEvent(Register) error = %v, want nil", err)
				}
				registered := assertStoredStatus(t, provider, id, connections.REGISTERED)
				if registered.CredentialID == nil || registered.CredentialID.IsNil() {
					t.Fatalf("registered connection links no credential")
				}
				if _, err := mch.SendEvent(ctx, machines.Connect, payload); err != nil {
					t.Fatalf("SendEvent(Connect) error = %v, want nil", err)
				}
				assertStoredStatus(t, provider, id, connections.CONNECTED)
			})

			t.Run("verification fails", func(t *testing.T) {
				provider := newLocalProvider(t)
				id := core.Uuid(uuid.Must(uuid.NewV4()))
				mch, err := getMachine(machines.DISCOVERED, kind, id.String(), userID, log, nil)
				if err != nil {
					t.Fatalf("getMachine error = %v", err)
				}
				mch.Provider = provider
				payload := newPayload(id, "bad-key")

				if _, err := mch.SendEvent(ctx, machines.Register, payload); err != nil {
					t.Fatalf("SendEvent(Register) error = %v, want nil", err)
				}
				if _, err := mch.SendEvent(ctx, machines.Connect, payload); err == nil {
					t.Fatalf("SendEvent(Connect) error = nil, want the failed verification")
				}
				assertStoredStatus(t, provider, id, connections.REGISTERED)
				if mch.CurrentState != machines.REGISTERED {
					t.Fatalf("CurrentState = %q, want %q", mch.CurrentState, machines.REGISTERED)
				}
			})
		})
	}
}

// A register without a connection id fails before anything is stored. The
// provider would store a nil id under a new random one while SendEvent reads
// it back by the nil id, so the status write would fail after the connection
// and its credential were saved, and every retry would add another pair.
func TestDefaultMachineRegisterWithoutIDStoresNothing(t *testing.T) {
	userID := core.Uuid(uuid.Must(uuid.NewV4()))
	sysID := core.Uuid(uuid.Must(uuid.NewV4()))
	log, err := logger.New("test", logger.Options{Format: logger.JsonLogFormat})
	if err != nil {
		t.Fatalf("logger.New() error = %v", err)
	}
	ctx := context.WithValue(context.Background(), models.UserCtxKey, &models.User{ID: userID})
	ctx = context.WithValue(ctx, models.SystemIDKey, &sysID)
	provider := newLocalProvider(t)
	mch, err := getMachine(machines.DISCOVERED, "github", uuid.Nil.String(), userID, log, nil)
	if err != nil {
		t.Fatalf("getMachine error = %v", err)
	}
	mch.Provider = provider

	_, err = mch.SendEvent(ctx, machines.Register, connections.ConnectionPayload{
		Kind:             "github",
		Name:             "no-id",
		CredentialSecret: map[string]interface{}{"name": "token", "token": "ghp_x"},
	})
	if code := meshkiterrors.GetCode(err); code != machines.ErrMissingConnectionIDCode {
		t.Fatalf("SendEvent(Register) error = %v (code %q), want code %q", err, code, machines.ErrMissingConnectionIDCode)
	}
	if mch.CurrentState != machines.DISCOVERED {
		t.Fatalf("CurrentState = %q, want %q (nothing advanced)", mch.CurrentState, machines.DISCOVERED)
	}
	var stored, creds int64
	db := provider.GetGenericPersister()
	if err := db.Model(&connections.Connection{}).Count(&stored).Error; err != nil {
		t.Fatalf("count connections: %v", err)
	}
	if err := db.Model(&models.Credential{}).Count(&creds).Error; err != nil {
		t.Fatalf("count credentials: %v", err)
	}
	if stored != 0 || creds != 0 {
		t.Fatalf("stored %d connections and %d credentials, want none", stored, creds)
	}
}

func assertStoredStatus(t *testing.T, provider *models.DefaultLocalProvider, id core.Uuid, want connections.ConnectionStatus) *connections.Connection {
	t.Helper()
	got, _, err := provider.GetConnectionByID("", id)
	if err != nil {
		t.Fatalf("GetConnectionByID(%s): %v", id, err)
	}
	if got.Status != want {
		t.Fatalf("stored status = %q, want %q", got.Status, want)
	}
	return got
}

// InitializeMachineWithContext must not add a state machine to smInstanceTracker
// when its initialization/Start fails. Caching an uninitialized instance strands
// a broken machine with a nil Context in the tracker, causing subsequent calls
// to return that cached instance with a nil error.
func TestInitializeMachineWithContext_DoesNotCacheOnStartError(t *testing.T) {
	connID := core.Uuid(uuid.Must(uuid.NewV4()))
	userID := core.Uuid(uuid.Must(uuid.NewV4()))
	log, err := logger.New("test", logger.Options{Format: logger.JsonLogFormat})
	if err != nil {
		t.Fatalf("logger.New() error = %v", err)
	}

	tracker := &machines.ConnectionToStateMachineInstanceTracker{
		ConnectToInstanceMap: make(map[core.Uuid]*machines.StateMachine),
	}
	ctx := context.Background()

	expectedErr := errors.New("simulated init failure")
	failingInit := func(ctx context.Context, machineCtx interface{}, log logger.Handler) (interface{}, *events.Event, error) {
		return nil, nil, expectedErr
	}

	// First attempt: initFunc fails
	inst, err := InitializeMachineWithContext(
		nil,
		ctx,
		connID,
		userID,
		tracker,
		log,
		nil,
		machines.InitialState,
		"kubernetes",
		failingInit,
	)
	if err == nil {
		t.Fatal("expected InitializeMachineWithContext to fail, got nil")
	}
	if inst != nil {
		t.Fatalf("expected nil instance on error, got %v", inst)
	}

	// Crucial check: the tracker must NOT contain the failed instance
	if cached, ok := tracker.Get(connID); ok {
		t.Fatalf("tracker cached failed machine instance: %v", cached)
	}

	// Second attempt: initFunc succeeds (simulating recovery)
	successfulInit := func(ctx context.Context, machineCtx interface{}, log logger.Handler) (interface{}, *events.Event, error) {
		return &kubernetes.MachineCtx{}, nil, nil
	}

	inst, err = InitializeMachineWithContext(
		nil,
		ctx,
		connID,
		userID,
		tracker,
		log,
		nil,
		machines.InitialState,
		"kubernetes",
		successfulInit,
	)
	if err != nil {
		t.Fatalf("expected InitializeMachineWithContext to succeed on retry, got %v", err)
	}
	if inst == nil {
		t.Fatal("expected non-nil instance on success")
	}

	// Now the tracker SHOULD contain it
	cached, ok := tracker.Get(connID)
	if !ok || cached != inst {
		t.Fatalf("expected tracker to cache successfully initialized machine, got ok=%v, cached=%v", ok, cached)
	}
	if !HasMachineContext(inst) {
		t.Fatal("expected cached instance to have a valid context")
	}
}

// InitializeMachineWithContext must serialize initialization per connection ID
// so that concurrent callers do not spawn redundant machines or race on Start.
func TestInitializeMachineWithContext_SerializesConcurrentCalls(t *testing.T) {
	connID := core.Uuid(uuid.Must(uuid.NewV4()))
	userID := core.Uuid(uuid.Must(uuid.NewV4()))
	log, err := logger.New("test", logger.Options{Format: logger.JsonLogFormat})
	if err != nil {
		t.Fatalf("logger.New() error = %v", err)
	}

	tracker := &machines.ConnectionToStateMachineInstanceTracker{
		ConnectToInstanceMap: make(map[core.Uuid]*machines.StateMachine),
	}
	ctx := context.Background()

	var initCount atomic.Int32
	initFunc := func(ctx context.Context, machineCtx interface{}, log logger.Handler) (interface{}, *events.Event, error) {
		initCount.Add(1)
		time.Sleep(10 * time.Millisecond)
		return &kubernetes.MachineCtx{}, nil, nil
	}

	const goroutines = 10
	var wg sync.WaitGroup
	instances := make([]*machines.StateMachine, goroutines)

	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			inst, err := InitializeMachineWithContext(
				nil,
				ctx,
				connID,
				userID,
				tracker,
				log,
				nil,
				machines.InitialState,
				"kubernetes",
				initFunc,
			)
			if err != nil {
				t.Errorf("goroutine %d failed: %v", idx, err)
			}
			instances[idx] = inst
		}(i)
	}

	wg.Wait()

	if count := initCount.Load(); count != 1 {
		t.Fatalf("expected initFunc to run exactly once, ran %d times", count)
	}

	for i := 1; i < goroutines; i++ {
		if instances[i] != instances[0] {
			t.Fatalf("expected all goroutines to receive the same instance, goroutine %d received %p != %p", i, instances[i], instances[0])
		}
	}

	// Verify that the per-key mutex was cleanly evicted from initLockMap after completion
	initLockMapMu.Lock()
	remainingLocks := len(initLockMap)
	initLockMapMu.Unlock()
	if remainingLocks != 0 {
		t.Fatalf("expected initLockMap to be empty after completion, found %d entries", remainingLocks)
	}
}
