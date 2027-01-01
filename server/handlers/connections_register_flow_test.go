package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/schemas/models/core"
	connectionv1beta3 "github.com/meshery/schemas/models/v1beta3/connection"
	"github.com/sirupsen/logrus"
)

// registrationFlow sends registration events through
// ProcessConnectionRegistration the way the Create Connection wizard does,
// against the local provider on a fresh SQLite database and one machine
// tracker shared by every request. No connection is stored by hand.
type registrationFlow struct {
	t        *testing.T
	h        *Handler
	db       *database.Handler
	provider *models.DefaultLocalProvider
	user     *models.User
}

func newRegistrationFlow(t *testing.T) *registrationFlow {
	t.Helper()
	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: filepath.Join(t.TempDir(), "test.db")})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.DBClose() })
	if err := db.AutoMigrate(connections.Connection{}, events.Event{}, models.Credential{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	systemID := uuid.Must(uuid.NewV4())
	return &registrationFlow{
		t: t,
		h: &Handler{
			config:   &models.HandlerConfig{EventBroadcaster: &models.Broadcast{}},
			log:      newTestLogger(t),
			SystemID: &systemID,
			ConnectionToStateMachineInstanceTracker: &machines.ConnectionToStateMachineInstanceTracker{
				ConnectToInstanceMap: make(map[core.Uuid]*machines.StateMachine),
			},
		},
		db: &db,
		provider: &models.DefaultLocalProvider{
			ConnectionPersister: &models.ConnectionPersister{DB: &db},
			EventsPersister:     &models.EventsPersister{DB: &db},
			GenericPersister:    &db,
		},
		user: &models.User{ID: uuid.Must(uuid.NewV4())},
	}
}

// send posts the event with the given status and returns the response.
func (f *registrationFlow) send(status connectionv1beta3.ConnectionRegistrationEventStatus, event connectionv1beta3.ConnectionRegistrationEvent) *httptest.ResponseRecorder {
	f.t.Helper()
	event.Status = status
	body, err := json.Marshal(event)
	if err != nil {
		f.t.Fatalf("marshal registration event: %v", err)
	}
	ctx := context.WithValue(context.Background(), models.UserCtxKey, f.user)
	ctx = context.WithValue(ctx, models.SystemIDKey, f.h.SystemID)
	req := httptest.NewRequest(http.MethodPost, "/api/integrations/connections/register", bytes.NewReader(body)).WithContext(ctx)
	rec := httptest.NewRecorder()
	f.h.ProcessConnectionRegistration(rec, req, nil, f.user, f.provider)
	return rec
}

func (f *registrationFlow) register(event connectionv1beta3.ConnectionRegistrationEvent) int {
	f.t.Helper()
	return f.send(connectionv1beta3.ConnectionRegistrationEventStatusRegister, event).Code
}

func (f *registrationFlow) connect(event connectionv1beta3.ConnectionRegistrationEvent) int {
	f.t.Helper()
	return f.send(connectionv1beta3.ConnectionRegistrationEventStatusConnect, event).Code
}

func (f *registrationFlow) stored(id core.Uuid) *connections.Connection {
	f.t.Helper()
	connection, _, err := f.provider.GetConnectionByID("", id)
	if err != nil {
		f.t.Fatalf("read connection: %v", err)
	}
	return connection
}

// hasCredential reports whether the user still has the credential.
func (f *registrationFlow) hasCredential(id core.Uuid) bool {
	f.t.Helper()
	_, status, err := f.provider.GetCredentialByID("", id)
	if err != nil && status != http.StatusNotFound {
		f.t.Fatalf("read credential: %v", err)
	}
	return err == nil
}

func (f *registrationFlow) credentials() []models.Credential {
	f.t.Helper()
	var credentials []models.Credential
	if err := f.db.Table("credentials").Find(&credentials).Error; err != nil {
		f.t.Fatalf("list credentials: %v", err)
	}
	return credentials
}

func (f *registrationFlow) waitForPersistedEvent() []events.Event {
	f.t.Helper()
	var persisted []events.Event
	for deadline := time.Now().Add(5 * time.Second); len(persisted) == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			f.t.Fatal("the failed connect persisted no event")
		}
		if err := f.db.Find(&persisted).Error; err != nil {
			f.t.Fatalf("list events: %v", err)
		}
	}
	return persisted
}

// telemetryServer answers the Grafana and Prometheus health endpoints when the
// request carries the wanted Authorization header, and counts the checks.
type telemetryServer struct {
	*httptest.Server
	mu       sync.Mutex
	checks   int
	lastAuth string
}

func newTelemetryServer(t *testing.T, wantAuth string) *telemetryServer {
	t.Helper()
	s := &telemetryServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.checks++
		s.lastAuth = r.Header.Get("Authorization")
		s.mu.Unlock()
		if r.Header.Get("Authorization") != wantAuth {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/health":
			_, _ = w.Write([]byte(`{"database":"ok","version":"10.4.2"}`))
		case "/api/v1/status/buildinfo":
			_, _ = w.Write([]byte(`{"status":"success","data":{"version":"2.50.0"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *telemetryServer) checkCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.checks
}

// unreachableURL returns the URL of a server that is no longer listening.
func unreachableURL(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	return url
}

func telemetryEvent(id core.Uuid, kind, url, secret string) connectionv1beta3.ConnectionRegistrationEvent {
	return connectionv1beta3.ConnectionRegistrationEvent{
		ID:               &id,
		Kind:             kind,
		Name:             "my-" + kind,
		Type:             "telemetry",
		SubType:          "monitoring",
		Metadata:         core.Map{"url": url},
		CredentialSecret: core.Map{"name": kind + "-key", "secret": secret},
	}
}

// A kind without a connect check is stored with its credential on register
// and moves to connected on connect, still with one credential.
func TestRegisterThenConnectKindWithoutCheck(t *testing.T) {
	f := newRegistrationFlow(t)
	id := core.Uuid(uuid.Must(uuid.NewV4()))
	event := connectionv1beta3.ConnectionRegistrationEvent{
		ID:               &id,
		Kind:             "github",
		Name:             "my-github",
		Metadata:         core.Map{"owner": "meshery"},
		CredentialSecret: core.Map{"name": "github-token", "token": "ghp_x"},
	}

	if code := f.register(event); code != http.StatusOK {
		t.Fatalf("register status = %d, want %d", code, http.StatusOK)
	}
	stored := f.stored(id)
	credentials := f.credentials()
	if stored.Status != connections.REGISTERED {
		t.Fatalf("status after register = %q, want %q", stored.Status, connections.REGISTERED)
	}
	if len(credentials) != 1 || stored.CredentialID == nil || *stored.CredentialID != credentials[0].ID {
		t.Fatalf("credential_id = %v with credentials %+v, want the one stored credential", stored.CredentialID, credentials)
	}
	if stored.Metadata["owner"] != "meshery" {
		t.Fatalf("metadata = %v, want the registered details", stored.Metadata)
	}

	if code := f.connect(event); code != http.StatusOK {
		t.Fatalf("connect status = %d, want %d", code, http.StatusOK)
	}
	if got := f.stored(id).Status; got != connections.CONNECTED {
		t.Fatalf("status after connect = %q, want %q", got, connections.CONNECTED)
	}
	if got := len(f.credentials()); got != 1 {
		t.Fatalf("stored %d credentials after connect, want 1", got)
	}
}

// Register makes no request to Grafana or Prometheus. Connect checks the
// stored URL with the stored credential: the connect request here carries
// another URL and secret, and the check passes only if they are ignored.
func TestConnectChecksTheStoredConnection(t *testing.T) {
	for _, kind := range []string{"grafana", "prometheus"} {
		t.Run(kind, func(t *testing.T) {
			f := newRegistrationFlow(t)
			srv := newTelemetryServer(t, "Bearer stored-token")
			id := core.Uuid(uuid.Must(uuid.NewV4()))

			if code := f.register(telemetryEvent(id, kind, srv.URL, "stored-token")); code != http.StatusOK {
				t.Fatalf("register status = %d, want %d", code, http.StatusOK)
			}
			if got := f.stored(id).Status; got != connections.REGISTERED {
				t.Fatalf("status after register = %q, want %q", got, connections.REGISTERED)
			}
			if got := srv.checkCount(); got != 0 {
				t.Fatalf("register made %d requests to %s, want 0", got, kind)
			}

			if code := f.connect(telemetryEvent(id, kind, unreachableURL(t), "other-token")); code != http.StatusOK {
				t.Fatalf("connect status = %d, want %d (last Authorization %q)", code, http.StatusOK, srv.lastAuth)
			}
			if got := srv.checkCount(); got != 1 {
				t.Fatalf("connect made %d requests to %s, want 1", got, kind)
			}
			stored := f.stored(id)
			if stored.Status != connections.CONNECTED {
				t.Fatalf("status after connect = %q, want %q", stored.Status, connections.CONNECTED)
			}
			if stored.Metadata["url"] != srv.URL {
				t.Fatalf("url = %v, want the registered %s", stored.Metadata["url"], srv.URL)
			}
			if got := len(f.credentials()); got != 1 {
				t.Fatalf("stored %d credentials, want 1", got)
			}
		})
	}
}

// A failed check leaves the connection registered. The wizard keeps the
// connection ID, so the user corrects the details and registers again, which
// saves them over the stored connection, and connect then succeeds. The
// credential linked before is the user's and is kept.
func TestConnectFailureLeavesRegisteredUntilRegisteredAgain(t *testing.T) {
	f := newRegistrationFlow(t)
	srv := newTelemetryServer(t, "Bearer second-token")
	id := core.Uuid(uuid.Must(uuid.NewV4()))

	if code := f.register(telemetryEvent(id, "grafana", unreachableURL(t), "first-token")); code != http.StatusOK {
		t.Fatalf("register status = %d, want %d", code, http.StatusOK)
	}
	if code := f.connect(telemetryEvent(id, "grafana", unreachableURL(t), "first-token")); code == http.StatusOK {
		t.Fatal("connect to an unreachable Grafana succeeded, want an error")
	}
	f.waitForPersistedEvent()
	if got := f.stored(id).Status; got != connections.REGISTERED {
		t.Fatalf("status after a failed connect = %q, want %q", got, connections.REGISTERED)
	}

	replaced := *f.stored(id).CredentialID

	corrected := telemetryEvent(id, "grafana", srv.URL, "second-token")
	if code := f.register(corrected); code != http.StatusOK {
		t.Fatalf("register again status = %d, want %d", code, http.StatusOK)
	}
	stored := f.stored(id)
	if stored.Status != connections.REGISTERED || stored.Metadata["url"] != srv.URL {
		t.Fatalf("after registering again: status %q, url %v; want %q, %s", stored.Status, stored.Metadata["url"], connections.REGISTERED, srv.URL)
	}
	if *stored.CredentialID == replaced {
		t.Fatal("registering again with a new secret kept the old credential linked")
	}
	if !f.hasCredential(replaced) {
		t.Fatal("registering again deleted the credential linked before")
	}

	if code := f.connect(corrected); code != http.StatusOK {
		t.Fatalf("connect status = %d, want %d (last Authorization %q)", code, http.StatusOK, srv.lastAuth)
	}
	if got := f.stored(id).Status; got != connections.CONNECTED {
		t.Fatalf("status after connect = %q, want %q", got, connections.CONNECTED)
	}
}

// skipCredentialVerification on the connect request moves the connection to
// connected without a check. The stored URL is unreachable, so a check would
// fail connect: a passing connect means no check ran.
func TestConnectWithSkipCredentialVerification(t *testing.T) {
	for _, kind := range []string{"grafana", "prometheus"} {
		t.Run(kind, func(t *testing.T) {
			f := newRegistrationFlow(t)
			id := core.Uuid(uuid.Must(uuid.NewV4()))
			event := telemetryEvent(id, kind, unreachableURL(t), "token")

			if code := f.register(event); code != http.StatusOK {
				t.Fatalf("register status = %d, want %d", code, http.StatusOK)
			}
			event.SkipCredentialVerification = true
			if code := f.connect(event); code != http.StatusOK {
				t.Fatalf("connect status = %d, want %d", code, http.StatusOK)
			}
			if got := f.stored(id).Status; got != connections.CONNECTED {
				t.Fatalf("status after connect = %q, want %q", got, connections.CONNECTED)
			}
		})
	}
}

// The wizard links an existing credential by sending its id in
// credentialSecret. Register links that credential and creates none.
func TestRegisterLinksAnExistingCredential(t *testing.T) {
	f := newRegistrationFlow(t)
	existing, err := f.provider.SaveUserCredential("", &models.Credential{
		Name:   "grafana-key",
		UserId: f.user.ID,
		Type:   "grafana",
		Secret: core.Map{"secret": "token"},
	})
	if err != nil {
		t.Fatalf("save credential: %v", err)
	}
	id := core.Uuid(uuid.Must(uuid.NewV4()))
	event := telemetryEvent(id, "grafana", "http://grafana:3000", "token")
	event.CredentialSecret = core.Map{"id": existing.ID.String(), "name": "grafana-key", "secret": "token"}

	if code := f.register(event); code != http.StatusOK {
		t.Fatalf("register status = %d, want %d", code, http.StatusOK)
	}
	stored := f.stored(id)
	if stored.CredentialID == nil || *stored.CredentialID != existing.ID {
		t.Fatalf("credential_id = %v, want %s", stored.CredentialID, existing.ID)
	}
	if got := len(f.credentials()); got != 1 {
		t.Fatalf("stored %d credentials, want 1", got)
	}
}

// A connection whose linked credential was deleted must not be checked without
// it: the server here accepts anonymous checks, so a check without the
// credential would pass and report a connection the stored row does not
// describe.
func TestConnectFailsWhenTheLinkedCredentialIsGone(t *testing.T) {
	f := newRegistrationFlow(t)
	srv := newTelemetryServer(t, "")
	id := core.Uuid(uuid.Must(uuid.NewV4()))
	event := telemetryEvent(id, "grafana", srv.URL, "token")

	if code := f.register(event); code != http.StatusOK {
		t.Fatalf("register status = %d, want %d", code, http.StatusOK)
	}
	credentialID := f.stored(id).CredentialID
	if credentialID == nil {
		t.Fatal("register linked no credential")
	}
	ctx := context.WithValue(context.Background(), models.UserCtxKey, f.user)
	req := httptest.NewRequest(http.MethodDelete, "/api/integrations/credentials", nil).WithContext(ctx)
	if _, err := f.provider.DeleteUserCredential(req, *credentialID); err != nil {
		t.Fatalf("delete credential: %v", err)
	}

	if code := f.connect(event); code == http.StatusOK {
		t.Fatal("connect without the linked credential succeeded, want an error")
	}
	if got := srv.checkCount(); got != 0 {
		t.Fatalf("connect made %d requests, want 0", got)
	}
	if got := f.stored(id).Status; got != connections.REGISTERED {
		t.Fatalf("status = %q, want %q", got, connections.REGISTERED)
	}
	f.waitForPersistedEvent()
}

// A stored URL can carry credentials as its user name, in its query, or in a
// form that does not parse. A failed connect must not repeat them in the
// response, the logs or the persisted event.
func TestConnectFailureDoesNotExposeCredentialsInTheURL(t *testing.T) {
	origin := unreachableURL(t)
	host := strings.TrimPrefix(origin, "http://")
	for name, tc := range map[string]struct{ url, wantNamed string }{
		"unreachable": {"http://user-token@" + host + "/?token=query-token", origin},
		"unparseable": {"http://user-token@" + host + "x/?token=query-token", "a URL that could not be read"},
	} {
		for _, kind := range []string{"grafana", "prometheus"} {
			t.Run(kind+" "+name, func(t *testing.T) {
				f := newRegistrationFlow(t)
				logFile, err := os.Create(filepath.Join(t.TempDir(), "server.log"))
				if err != nil {
					t.Fatalf("create log file: %v", err)
				}
				t.Cleanup(func() { _ = logFile.Close() })
				f.h.log, err = logger.New("test", logger.Options{LogLevel: int(logrus.DebugLevel), Output: logFile})
				if err != nil {
					t.Fatalf("create logger: %v", err)
				}
				id := core.Uuid(uuid.Must(uuid.NewV4()))
				event := telemetryEvent(id, kind, tc.url, "secret")

				if code := f.register(event); code != http.StatusOK {
					t.Fatalf("register status = %d, want %d", code, http.StatusOK)
				}
				rec := f.send(connectionv1beta3.ConnectionRegistrationEventStatusConnect, event)
				if rec.Code == http.StatusOK {
					t.Fatal("connect succeeded, want an error")
				}

				persisted := f.waitForPersistedEvent()
				eventJSON, err := json.Marshal(persisted)
				if err != nil {
					t.Fatalf("marshal events: %v", err)
				}
				logs, err := os.ReadFile(logFile.Name())
				if err != nil {
					t.Fatalf("read logs: %v", err)
				}

				for where, text := range map[string]string{
					"response": rec.Body.String(),
					"event":    string(eventJSON),
					"logs":     string(logs),
				} {
					if !strings.Contains(text, tc.wantNamed) {
						t.Errorf("%s = %s, want it to name %q", where, text, tc.wantNamed)
					}
					for _, token := range []string{"user-token", "query-token"} {
						if strings.Contains(text, token) {
							t.Errorf("%s carries %s: %s", where, token, text)
						}
					}
				}
			})
		}
	}
}
