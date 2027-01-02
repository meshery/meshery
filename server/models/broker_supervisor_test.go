package models

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models/connections"
	meshkitBroker "github.com/meshery/meshkit/broker"
	"github.com/meshery/meshkit/broker/nats"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/controllers"
	"github.com/meshery/meshkit/models/events"
	mesherykube "github.com/meshery/meshkit/utils/kubernetes"
	libmeshsync "github.com/meshery/meshsync/pkg/lib/meshsync"
	"github.com/meshery/schemas/models/core"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// liveBroker is the cluster's current Meshery Broker as its controller reports
// it: the endpoint the Broker resource publishes and the token in
// meshery-nats-auth. A test "recreates the broker" by changing both. While up,
// it answers at that endpoint and nowhere else.
type liveBroker struct {
	stubController
	mu       sync.Mutex
	endpoint string
	token    string
	up       bool
	// acceptedToken is the token the broker actually accepts. It usually
	// tracks token, but a test separates them to model a broker that rejects
	// the token Meshery resolved (for example, the secret was rotated again
	// after Meshery read it).
	acceptedToken string
	// onResolve runs inside GetPublicEndpoint, after the endpoint is read.
	// A test uses it to change the world while the supervisor is
	// re-resolving, between its stale check and its rebuild.
	onResolve func()
	onToken   func()
}

// accepts reports whether the broker accepts a token for a new connection.
func (b *liveBroker) accepts(token string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return token == b.acceptedToken
}

// setAcceptedToken changes which token the broker accepts, without changing
// what its controller reports.
func (b *liveBroker) setAcceptedToken(token string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.acceptedToken = token
}

func (b *liveBroker) answers(endpoint string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.up && endpoint == b.endpoint
}

func (b *liveBroker) setUp(v bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.up = v
}

func (b *liveBroker) GetPublicEndpoint() (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.endpoint == "" {
		return "", errors.New("broker has no published endpoint")
	}
	if b.onResolve != nil {
		b.onResolve()
	}
	return b.endpoint, nil
}

func (b *liveBroker) GetToken() (string, error) {
	b.mu.Lock()
	token, onToken := b.token, b.onToken
	b.mu.Unlock()
	if onToken != nil {
		onToken()
	}
	return token, nil
}

func (b *liveBroker) recreate(endpoint, token string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.endpoint, b.token = endpoint, token
	b.acceptedToken = token
}

// natsConn is one NATS connection Meshery opened, standing in for the real
// client: it never connects anywhere, and reports whatever the test says.
type natsConn struct {
	*testMeshsyncBroker
	opts       nats.Options
	mu         sync.Mutex
	connected  bool
	publishErr error
	// subscribeErr fails every subscription, like a connection that NATS closed.
	subscribeErr error
}

func (c *natsConn) SubscribeWithChannel(subject, queue string, subscription chan *meshkitBroker.Message) error {
	if c.subscribeErr != nil {
		return c.subscribeErr
	}
	return c.testMeshsyncBroker.SubscribeWithChannel(subject, queue, subscription)
}

func (c *natsConn) IsConnected() bool {
	c.mu.Lock()
	connected := c.connected && !c.isClosed()
	c.mu.Unlock()
	return connected
}

func (c *natsConn) setConnected(v bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.connected = v
}

func (c *natsConn) Publish(string, *meshkitBroker.Message) error { return c.publishErr }

// brokerDialer records every connection Meshery opens to the broker.
type brokerDialer struct {
	mu         sync.Mutex
	conns      []*natsConn
	publishErr error
	// subscribeErr fails the subscriptions of every new connection.
	subscribeErr error
	// acceptToken reports whether the broker accepts a token for a new
	// connection. A nil func accepts every token. A connection dialed with an
	// accepted token reports connected, standing in for the NATS client
	// connecting; one dialed with a rejected token never connects.
	acceptToken func(string) bool
}

func (d *brokerDialer) dial(opts nats.Options) (meshkitBroker.Handler, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	c := &natsConn{testMeshsyncBroker: &testMeshsyncBroker{}, opts: opts, publishErr: d.publishErr, subscribeErr: d.subscribeErr}
	if d.acceptToken == nil || d.acceptToken(opts.Token) {
		c.connected = true
	}
	d.conns = append(d.conns, c)
	return c, nil
}

func (d *brokerDialer) opened() []*natsConn {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.conns)
}

const (
	oldBrokerEndpoint = "10.0.0.10:4222"
	newBrokerEndpoint = "10.0.0.20:4222"
)

// supervisedConnection attaches an operator-mode MeshSync data handler whose
// broker connection is recorded by the returned dialer. The supervisor's own
// ticker is parked; tests drive recheckBroker directly with a fake clock.
func supervisedConnection(t *testing.T) (*MesheryControllersHelper, *liveBroker, *brokerDialer) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	mch := newTestControllersHelper(t)
	mch.dbHandler = &database.Handler{DB: db}
	mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeOperator)
	mch.hostCluster = newHostCluster("", "", nil)
	mch.brokerRecheckInterval = time.Hour
	mch.brokerStaleAfter = time.Minute

	broker := &liveBroker{endpoint: oldBrokerEndpoint, token: "old-token", acceptedToken: "old-token"}
	mch.ctxControllerHandlers = map[MesheryController]controllers.IMesheryController{MesheryBroker: broker}
	mch.brokerReachable = broker.answers
	dialer := &brokerDialer{acceptToken: broker.accepts}
	mch.newBrokerConnection = dialer.dial
	// A rebuild waits only briefly for its replacement to connect, so a test
	// that rejects the replacement does not sit out the production wait.
	mch.brokerConnectWait = 50 * time.Millisecond
	t.Cleanup(func() { mch.RemoveMeshSyncDataHandler(context.Background(), "ctx-1") })
	return mch, broker, dialer
}

func attach(t *testing.T, mch *MesheryControllersHelper) *brokerTarget {
	t.Helper()
	mch.AddMeshsyncDataHandlers(context.Background(), K8sContext{ID: "ctx-1", Name: "remote"}, core.Uuid(uuid.Nil), core.Uuid(uuid.Nil), nil)
	mch.meshsyncMutex.Lock()
	defer mch.meshsyncMutex.Unlock()
	if mch.ctxMeshsyncDataHandler == nil || mch.brokerTarget == nil {
		t.Fatal("no supervised MeshSync data handler was attached")
	}
	return mch.brokerTarget
}

func stopped(target *brokerTarget) bool {
	select {
	case <-target.stop:
		return true
	default:
		return false
	}
}

func TestBrokerStartupRetriesWhenTokenAppears(t *testing.T) {
	mch, broker, dialer := supervisedConnection(t)
	mch.brokerRecheckInterval = 10 * time.Millisecond
	broker.recreate(oldBrokerEndpoint, "")

	lifecycle, stopLifecycle := context.WithCancel(context.Background())
	defer stopLifecycle()
	ctx := WithLifecycleContext(context.Background(), lifecycle)
	request, finishRequest := context.WithCancel(context.WithValue(ctx, TokenCtxKey, "first-provider-token"))
	k8sContext := K8sContext{ID: "ctx-1", Name: "remote"}
	mch.AddMeshsyncDataHandlers(request, k8sContext, uuid.Nil, uuid.Nil, nil)
	finishRequest()
	latest, finishLatest := context.WithCancel(context.WithValue(ctx, TokenCtxKey, "latest-provider-token"))
	mch.AddMeshsyncDataHandlers(latest, k8sContext, uuid.Nil, uuid.Nil, nil)
	finishLatest()
	if opened := dialer.opened(); len(opened) != 0 {
		t.Fatalf("opened %d connections before the broker token was ready", len(opened))
	}

	broker.recreate(oldBrokerEndpoint, "ready-token")
	deadline := time.After(2 * time.Second)
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-deadline:
			t.Fatal("MeshSync did not attach after the broker token became available")
		case <-ticker.C:
			mch.meshsyncMutex.Lock()
			handler := mch.ctxMeshsyncDataHandler
			connected := handler != nil && handler.IsConnected()
			mch.meshsyncMutex.Unlock()
			if connected {
				if handler.Token != "latest-provider-token" {
					t.Fatal("MeshSync did not use the latest inputs from the same session")
				}
				opened := dialer.opened()
				if len(opened) != 1 || opened[0].opts.Token != "ready-token" {
					t.Fatalf("expected one connection with the new broker token, opened %d connections", len(opened))
				}
				return
			}
		}
	}
}

func TestBrokerStartupRetryReplacesLifecycle(t *testing.T) {
	mch, broker, dialer := supervisedConnection(t)
	mch.brokerRecheckInterval = 10 * time.Millisecond
	broker.recreate(oldBrokerEndpoint, "")

	k8sContext := K8sContext{ID: "ctx-1", Name: "remote"}
	first, stopFirst := context.WithCancel(context.Background())
	defer stopFirst()
	firstRequest := WithLifecycleContext(context.WithValue(context.Background(), TokenCtxKey, "first-provider-token"), first)
	mch.AddMeshsyncDataHandlers(firstRequest, k8sContext, uuid.Nil, uuid.Nil, nil)

	second, stopSecond := context.WithCancel(context.Background())
	defer stopSecond()
	secondRequest := WithLifecycleContext(context.WithValue(context.Background(), TokenCtxKey, "second-provider-token"), second)
	mch.AddMeshsyncDataHandlers(secondRequest, k8sContext, uuid.Nil, uuid.Nil, nil)

	stopFirst()
	broker.recreate(oldBrokerEndpoint, "ready-token")
	deadline := time.After(2 * time.Second)
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-deadline:
			t.Fatal("MeshSync did not attach after the startup lifecycle was replaced")
		case <-ticker.C:
			mch.meshsyncMutex.Lock()
			handler := mch.ctxMeshsyncDataHandler
			connected := handler != nil && handler.IsConnected()
			mch.meshsyncMutex.Unlock()
			if !connected {
				continue
			}
			if handler.Token != "second-provider-token" {
				t.Fatal("MeshSync did not use the replacement lifecycle's inputs")
			}
			opened := dialer.opened()
			if len(opened) != 1 || opened[0].opts.Token != "ready-token" {
				t.Fatalf("expected one connection with the ready broker token, opened %d connections", len(opened))
			}
			return
		}
	}
}

func TestBrokerStartupRetryStopsWhenConnectionChanges(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cancel func(*MesheryControllersHelper, context.CancelFunc)
	}{
		{"remove", func(mch *MesheryControllersHelper, _ context.CancelFunc) {
			mch.RemoveMeshSyncDataHandler(context.Background(), "ctx-1")
		}},
		{"embedded", func(mch *MesheryControllersHelper, _ context.CancelFunc) {
			mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeEmbedded)
		}},
		{"new session", func(mch *MesheryControllersHelper, _ context.CancelFunc) {
			mch.SetMeshsyncSessionEpoch(1)
		}},
		{"lifecycle canceled", func(_ *MesheryControllersHelper, stop context.CancelFunc) { stop() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mch, broker, dialer := supervisedConnection(t)
			mch.brokerRecheckInterval = 10 * time.Millisecond
			broker.recreate(oldBrokerEndpoint, "")
			lifecycle, stop := context.WithCancel(context.Background())
			defer stop()
			ctx := WithLifecycleContext(context.Background(), lifecycle)
			mch.AddMeshsyncDataHandlers(ctx, K8sContext{ID: "ctx-1", Name: "remote"}, uuid.Nil, uuid.Nil, nil)
			mch.meshsyncMutex.Lock()
			pending := mch.brokerStartupRetry
			mch.meshsyncMutex.Unlock()
			if pending == nil {
				t.Fatal("expected a pending startup retry")
			}

			tc.cancel(mch, stop)
			broker.recreate(oldBrokerEndpoint, "ready-token")
			select {
			case <-pending.ctx.Done():
			case <-time.After(2 * time.Second):
				t.Fatal("startup retry did not stop after the connection changed")
			}
			// A retry that survived the change would reattach within this window:
			// the recheck interval is 10ms, so it gets about 20 chances.
			time.Sleep(200 * time.Millisecond)
			if mch.retryBrokerStartup(pending) {
				t.Fatal("a stale startup retry was accepted")
			}
			mch.meshsyncMutex.Lock()
			hasHandler := mch.ctxMeshsyncDataHandler != nil
			mch.meshsyncMutex.Unlock()
			if hasHandler {
				t.Fatal("the canceled startup retry attached a data handler")
			}
			if opened := dialer.opened(); len(opened) != 0 {
				t.Fatalf("opened %d connections after the initial attach was canceled", len(opened))
			}
		})
	}
}

func TestBrokerStartupRetryDoesNotBlockModeChange(t *testing.T) {
	for _, read := range []string{"token", "endpoint"} {
		t.Run(read, func(t *testing.T) {
			testBrokerStartupBlockedRead(t, read)
		})
	}
}

func testBrokerStartupBlockedRead(t *testing.T, read string) {
	t.Helper()
	mch, broker, dialer := supervisedConnection(t)
	mch.brokerRecheckInterval = 10 * time.Millisecond
	broker.recreate(oldBrokerEndpoint, "")
	ctx := context.Background()
	mch.AddMeshsyncDataHandlers(ctx, K8sContext{ID: "ctx-1", Name: "remote"}, uuid.Nil, uuid.Nil, nil)
	mch.meshsyncMutex.Lock()
	pending := mch.brokerStartupRetry
	mch.meshsyncMutex.Unlock()
	if pending == nil {
		t.Fatal("expected a pending startup retry")
	}

	reading, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	releaseRead := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseRead()
	var started sync.Once
	broker.mu.Lock()
	broker.token, broker.acceptedToken = "ready-token", "ready-token"
	blockRead := func() {
		started.Do(func() { close(reading) })
		<-release
	}
	if read == "token" {
		broker.onToken = blockRead
	} else {
		broker.onResolve = blockRead
	}
	broker.mu.Unlock()
	select {
	case <-reading:
	case <-time.After(2 * time.Second):
		t.Fatalf("the retry did not reach the broker %s read", read)
	}

	changed := make(chan struct{})
	go func() {
		mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeEmbedded)
		mch.RemoveMeshSyncDataHandler(ctx, "ctx-1")
		close(changed)
	}()
	select {
	case <-changed:
	case <-time.After(2 * time.Second):
		t.Fatal("the blocked broker read prevented the mode change and removal")
	}
	releaseRead()
	if mch.retryBrokerStartup(pending) {
		t.Fatal("the stale token read could still attach")
	}
	mch.meshsyncMutex.Lock()
	hasHandler := mch.ctxMeshsyncDataHandler != nil
	mch.meshsyncMutex.Unlock()
	if hasHandler || len(dialer.opened()) != 0 {
		t.Fatal("the stale token read established a connection after the mode change")
	}
}

func pendingBrokerStartup(t *testing.T, mch *MesheryControllersHelper, ctx context.Context) *brokerStartupRetry {
	t.Helper()
	mch.AddMeshsyncDataHandlers(ctx, K8sContext{ID: "ctx-1", Name: "remote"}, uuid.Nil, uuid.Nil, nil)
	mch.meshsyncMutex.Lock()
	defer mch.meshsyncMutex.Unlock()
	if mch.brokerStartupRetry == nil {
		t.Fatal("expected a pending startup retry")
	}
	return mch.brokerStartupRetry
}

func TestBrokerStartupRetryWaitsForEndpoint(t *testing.T) {
	t.Setenv("MESHERY_MANAGED_BROKER_PORTFORWARD", "false")
	mch, broker, dialer := supervisedConnection(t)
	broker.recreate(oldBrokerEndpoint, "")
	pending := pendingBrokerStartup(t, mch, context.Background())

	broker.recreate("", "ready-token")
	if !mch.retryBrokerStartup(pending) || len(dialer.opened()) != 0 {
		t.Fatal("startup retry should keep waiting for an endpoint without opening a connection")
	}
	broker.recreate(newBrokerEndpoint, "ready-token")
	tokenReads := 0
	broker.onToken = func() { tokenReads++ }
	if mch.retryBrokerStartup(pending) {
		t.Fatal("startup retry should end once the endpoint is usable")
	}
	opened := dialer.opened()
	if len(opened) != 1 || tokenReads != 1 || opened[0].opts.Token != "ready-token" ||
		!slices.Contains(opened[0].opts.URLS, newBrokerEndpoint) {
		t.Fatalf("expected one token read and one connection to the restored endpoint, got %d reads and %d connections", tokenReads, len(opened))
	}
}

// The first attempt can run after the token exists but before the broker has an
// endpoint. Nothing else looks for the endpoint later, so the retry has to.
func TestBrokerStartupRetryStartsWithoutAnEndpoint(t *testing.T) {
	t.Setenv("MESHERY_MANAGED_BROKER_PORTFORWARD", "false")
	mch, broker, dialer := supervisedConnection(t)
	broker.recreate("", "ready-token")
	published := subscribeSystemEvents(t, mch)
	pending := pendingBrokerStartup(t, mch, context.Background())
	for i := 0; i < 2; i++ {
		if !mch.retryBrokerStartup(pending) {
			t.Fatal("startup retry should keep waiting for an endpoint")
		}
	}
	if got := drainEventDescriptions(t, published); !slices.Equal(got, []string{"Meshery Broker unreachable"}) {
		t.Fatalf("events = %q, want one warning", got)
	}

	broker.recreate(oldBrokerEndpoint, "ready-token")
	if mch.retryBrokerStartup(pending) {
		t.Fatal("startup retry should end once the endpoint is usable")
	}
	if len(dialer.opened()) != 1 || mch.brokerTarget == nil {
		t.Fatal("expected one supervised connection to the new endpoint")
	}
}

// A handler that fails to start is closed and tried again. It is reported once,
// not on every attempt.
func TestBrokerStartupRetryContinuesAfterFailedStart(t *testing.T) {
	t.Run("data request fails", func(t *testing.T) {
		testBrokerStartupRetryAfterFailedStart(t, func(d *brokerDialer, err error) { d.publishErr = err })
	})
	t.Run("subscription fails", func(t *testing.T) {
		testBrokerStartupRetryAfterFailedStart(t, func(d *brokerDialer, err error) { d.subscribeErr = err })
	})
}

func testBrokerStartupRetryAfterFailedStart(t *testing.T, failStartsWith func(*brokerDialer, error)) {
	t.Helper()
	mch, _, dialer := supervisedConnection(t)
	failStartsWith(dialer, errors.New("connection closed"))
	published := subscribeSystemEvents(t, mch)
	pending := pendingBrokerStartup(t, mch, context.Background())
	for i := 0; i < 2; i++ {
		if !mch.retryBrokerStartup(pending) {
			t.Fatal("startup retry should continue after a failed start")
		}
	}
	if got := drainEventDescriptions(t, published); !slices.Equal(got, []string{"Unable to connect MeshSync"}) {
		t.Fatalf("events = %q, want the failure once", got)
	}
	for _, conn := range dialer.opened() {
		if !conn.isClosed() {
			t.Fatal("the connection of a failed start was left open")
		}
	}

	dialer.mu.Lock()
	failStartsWith(dialer, nil)
	dialer.mu.Unlock()
	if mch.retryBrokerStartup(pending) {
		t.Fatal("startup retry should end once the handler has started")
	}
	opened := dialer.opened()
	if len(opened) != 4 || opened[3].isClosed() || mch.brokerTarget == nil || mch.brokerStartupRetry != nil {
		t.Fatal("expected the fourth connection to be attached and supervised")
	}
}

// drainEventDescriptions drains the events published so far.
func drainEventDescriptions(t *testing.T, published <-chan any) []string {
	t.Helper()
	var got []string
	for {
		select {
		case msg := <-published:
			event, ok := msg.(*events.Event)
			if !ok {
				t.Fatalf("published %T, want an event", msg)
			}
			got = append(got, event.Description)
		case <-time.After(100 * time.Millisecond):
			return got
		}
	}
}

func TestBrokerStartupRetryEmitsConnectedEventWhenBrokerConnectsLater(t *testing.T) {
	mch, broker, dialer := supervisedConnection(t)
	broker.recreate(oldBrokerEndpoint, "")
	pending := pendingBrokerStartup(t, mch, context.Background())
	broker.recreate(oldBrokerEndpoint, "ready-token")
	broker.setAcceptedToken("will-connect-later")
	if mch.retryBrokerStartup(pending) {
		t.Fatal("a started handler should be owned by the broker supervisor")
	}
	target := mch.brokerTarget
	opened := dialer.opened()
	if target == nil || len(opened) != 1 || opened[0].IsConnected() {
		t.Fatal("expected one attached handler still waiting for NATS")
	}
	published := subscribeSystemEvents(t, mch)
	opened[0].setConnected(true)
	now := time.Now()
	var disconnectedSince time.Time
	mch.recheckBroker(target, now, &disconnectedSince)
	mch.recheckBroker(target, now.Add(time.Second), &disconnectedSince)
	select {
	case msg := <-published:
		event, ok := msg.(*events.Event)
		if !ok || event.Description != "MeshSync connected in operator mode" {
			t.Fatalf("unexpected broker event: %v", msg)
		}
	case <-time.After(time.Second):
		t.Fatal("the handler connected without publishing a MeshSync connected event")
	}
	select {
	case msg := <-published:
		t.Fatalf("duplicate broker event: %v", msg)
	default:
	}
}

func TestBrokerStartupRetrySkipsSubscriptionsAfterLifecycleEndsDuringDial(t *testing.T) {
	mch, broker, dialer := supervisedConnection(t)
	broker.recreate(oldBrokerEndpoint, "")
	lifecycle, cancel := context.WithCancel(context.Background())
	defer cancel()
	pending := pendingBrokerStartup(t, mch, WithLifecycleContext(context.Background(), lifecycle))
	broker.recreate(oldBrokerEndpoint, "ready-token")
	mch.newBrokerConnection = func(opts nats.Options) (meshkitBroker.Handler, error) {
		conn, err := dialer.dial(opts)
		cancel()
		return conn, err
	}
	if mch.retryBrokerStartup(pending) {
		t.Fatal("a canceled startup must stop retrying")
	}
	opened := dialer.opened()
	if len(opened) != 1 || !opened[0].isClosed() || mch.ctxMeshsyncDataHandler != nil {
		t.Fatal("the canceled startup left its broker connection open")
	}
	if opened[0].subscriptionCount(MeshsyncStoreUpdatesSubject) != 0 ||
		opened[0].subscriptionCount(meshsyncEventsSubject) != 0 {
		t.Fatal("a canceled startup subscribed before its connection was closed")
	}
}

// TestRecreatedBrokerIsReconnectedWithItsNewEndpointAndToken is defect C: the
// broker was recreated with a new endpoint and token, and the handler kept
// retrying the old ones (the token rejection is terminal for the NATS client)
// until the server was restarted.
func TestRecreatedBrokerIsReconnectedWithItsNewEndpointAndToken(t *testing.T) {
	mch, broker, dialer := supervisedConnection(t)
	target := attach(t, mch)
	first := dialer.opened()[0]
	if first.opts.Token != "old-token" || !slices.Contains(first.opts.URLS, oldBrokerEndpoint) {
		t.Fatalf("first connection built from %v / %q, want the broker as resolved", first.opts.URLS, first.opts.Token)
	}

	broker.recreate(newBrokerEndpoint, "new-token")
	// The recreated broker drops the old connection.
	first.setConnected(false)
	var since time.Time
	t0 := time.Unix(1000, 0)
	if mch.recheckBroker(target, t0, &since) {
		t.Fatal("the supervisor finished on the first sign of an outage")
	}
	if mch.recheckBroker(target, t0.Add(mch.brokerStaleAfter-time.Second), &since) {
		t.Fatal("the supervisor rebuilt before the outage was sustained")
	}
	if n := len(dialer.opened()); n != 1 {
		t.Fatalf("%d connections opened before the outage was sustained, want 1", n)
	}

	if !mch.recheckBroker(target, t0.Add(mch.brokerStaleAfter), &since) {
		t.Fatal("a sustained outage against a recreated broker did not rebuild the connection")
	}
	conns := dialer.opened()
	if len(conns) != 2 {
		t.Fatalf("%d connections opened, want the original and one rebuilt", len(conns))
	}
	rebuilt := conns[1]
	if rebuilt.opts.Token != "new-token" || !slices.Contains(rebuilt.opts.URLS, newBrokerEndpoint) {
		t.Fatalf("rebuilt connection uses %v / %q, want the recreated broker's endpoint and token", rebuilt.opts.URLS, rebuilt.opts.Token)
	}
	if !first.isClosed() {
		t.Fatal("the stale connection was left reconnecting in the background")
	}
	if !stopped(target) {
		t.Fatal("the stale connection's supervisor was not stopped")
	}
	mch.meshsyncMutex.Lock()
	defer mch.meshsyncMutex.Unlock()
	if mch.ctxMeshsyncDataHandler == nil || mch.ctxMeshsyncDataHandler.GetBrokerHandler() != meshkitBroker.Handler(rebuilt) {
		t.Fatal("the attached data handler is not the rebuilt one")
	}
	if mch.brokerTarget == nil || mch.brokerTarget == target || mch.brokerTarget.token != "new-token" {
		t.Fatal("the rebuilt connection is not supervised against the new broker")
	}
}

// TestMovedBrokerWithTheSameTokenIsReconnected: a broker that answers at a
// different endpoint while the connection is down has moved, even though its
// token did not change.
func TestMovedBrokerWithTheSameTokenIsReconnected(t *testing.T) {
	mch, broker, dialer := supervisedConnection(t)
	target := attach(t, mch)
	first := dialer.opened()[0]
	broker.recreate(newBrokerEndpoint, "old-token")
	broker.setUp(true)
	// The recreated broker drops the old connection.
	first.setConnected(false)

	var since time.Time
	t0 := time.Unix(1000, 0)
	mch.recheckBroker(target, t0, &since)
	if !mch.recheckBroker(target, t0.Add(mch.brokerStaleAfter), &since) {
		t.Fatal("a sustained outage against a moved broker did not rebuild the connection")
	}
	conns := dialer.opened()
	if len(conns) != 2 || !slices.Contains(conns[1].opts.URLS, newBrokerEndpoint) {
		t.Fatalf("connections opened: %d, want one rebuilt against the moved broker's endpoint", len(conns))
	}
}

// TestBrokerSupervisorLeavesWhatItShouldNotTouch covers every case in which
// the supervisor must not rebuild: the NATS client recovers a merely-down
// broker on its own, and tearing down a live connection loses data.
func TestBrokerSupervisorLeavesWhatItShouldNotTouch(t *testing.T) {
	tests := []struct {
		name string
		// arrange runs after attach and before the clock passes staleAfter.
		arrange func(*MesheryControllersHelper, *liveBroker, *natsConn)
	}{
		{
			name:    "broker down, same endpoint and token",
			arrange: func(*MesheryControllersHelper, *liveBroker, *natsConn) {},
		},
		{
			// A NodePort, LoadBalancer or host.docker.internal connection: once
			// nothing answers, the resolved endpoint falls back to the internal
			// one although the broker has not moved.
			name: "broker down, resolves to a different candidate, same token",
			arrange: func(_ *MesheryControllersHelper, b *liveBroker, _ *natsConn) {
				b.recreate(newBrokerEndpoint, "old-token")
			},
		},
		{
			name: "connection live, broker token rotated",
			arrange: func(_ *MesheryControllersHelper, b *liveBroker, c *natsConn) {
				c.setConnected(true)
				b.recreate(newBrokerEndpoint, "new-token")
			},
		},
		{
			name: "new broker's token not provisioned yet",
			arrange: func(_ *MesheryControllersHelper, b *liveBroker, _ *natsConn) {
				b.recreate(newBrokerEndpoint, "")
			},
		},
		{
			name: "no endpoint resolvable, same token",
			arrange: func(_ *MesheryControllersHelper, b *liveBroker, _ *natsConn) {
				b.recreate("", "old-token")
			},
		},
		{
			// The new token is provisioned before the new Broker publishes an
			// endpoint: rebuilding now would find nothing to connect through.
			name: "new token, no endpoint published yet",
			arrange: func(_ *MesheryControllersHelper, b *liveBroker, _ *natsConn) {
				b.recreate("", "new-token")
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mch, broker, dialer := supervisedConnection(t)
			target := attach(t, mch)
			tt.arrange(mch, broker, dialer.opened()[0])

			var since time.Time
			t0 := time.Unix(1000, 0)
			for _, at := range []time.Time{t0, t0.Add(mch.brokerStaleAfter), t0.Add(10 * mch.brokerStaleAfter)} {
				if mch.recheckBroker(target, at, &since) {
					t.Fatal("the supervisor finished although its connection was neither replaced nor removed")
				}
			}
			if n := len(dialer.opened()); n != 1 {
				t.Fatalf("%d connections opened, want the original left alone", n)
			}
		})
	}
}

// TestFailedRebuildKeepsTheConnectionSupervised: a rebuild that attaches no
// handler must not leave the connection without one, nor without a supervisor
// to try again. It must also not announce the rebuild or reset the connected
// event flag: those belong to a rebuild that actually replaced the handler,
// or a failing rebuild repeats the "Broker changed" event on every retry tick.
func TestFailedRebuildKeepsTheConnectionSupervised(t *testing.T) {
	mch, broker, dialer := supervisedConnection(t)
	target := attach(t, mch)
	first := dialer.opened()[0]
	// The connected event was already emitted for this handler session.
	mch.meshsyncConnectedEventEmitted.Store(true)
	broker.recreate(newBrokerEndpoint, "new-token")
	// The recreated broker drops the old connection.
	first.setConnected(false)
	dialer.mu.Lock()
	dialer.publishErr = errors.New("publish failed")
	dialer.mu.Unlock()

	var since time.Time
	t0 := time.Unix(1000, 0)
	mch.recheckBroker(target, t0, &since)
	if mch.recheckBroker(target, t0.Add(mch.brokerStaleAfter), &since) {
		t.Fatal("the supervisor finished although its rebuild attached nothing")
	}
	if !mch.meshsyncConnectedEventEmitted.Load() {
		t.Fatal("a failed rebuild reset the connected event flag, so the stale handler's connected event would be emitted again")
	}
	conns := dialer.opened()
	if len(conns) != 2 || !conns[1].isClosed() {
		t.Fatalf("%d connections opened, want one failed rebuild, closed", len(conns))
	}
	if first.isClosed() || stopped(target) {
		t.Fatal("a failed rebuild tore down the connection it was replacing")
	}
	mch.meshsyncMutex.Lock()
	kept := mch.brokerTarget == target && mch.ctxMeshsyncDataHandler != nil &&
		mch.ctxMeshsyncDataHandler.GetBrokerHandler() == meshkitBroker.Handler(first)
	mch.meshsyncMutex.Unlock()
	if !kept {
		t.Fatal("a failed rebuild left the connection without its handler or supervisor")
	}

	dialer.mu.Lock()
	dialer.publishErr = nil
	dialer.mu.Unlock()
	// Clear the flag so the retry's emission is observable: after the retry
	// the flag must be true because the rebuild emitted the connected event
	// for the new handler, not because it was left over from the old session.
	mch.meshsyncConnectedEventEmitted.Store(false)
	if !mch.recheckBroker(target, t0.Add(2*mch.brokerStaleAfter), &since) {
		t.Fatal("the supervisor did not retry the rebuild")
	}
	if !mch.meshsyncConnectedEventEmitted.Load() {
		t.Fatal("a successful rebuild did not emit the connected event for the new handler")
	}
	conns = dialer.opened()
	if len(conns) != 3 || conns[2].opts.Token != "new-token" {
		t.Fatalf("%d connections opened, want a retried rebuild with the new token", len(conns))
	}
	if !first.isClosed() || !stopped(target) {
		t.Fatal("the replaced connection or its supervisor outlived a successful rebuild")
	}
}

// TestRejectedTokenKeepsTheOldHandler: the broker was recreated and Meshery
// resolved a new token, but the broker rejects it - the secret was rotated
// again after Meshery read it. The replacement attaches but never connects,
// so the rebuild must discard it and keep the old handler and its supervisor:
// stopping the old handler would leave the connection down until a restart,
// because later ticks see the same endpoint and token and never rebuild again.
func TestRejectedTokenKeepsTheOldHandler(t *testing.T) {
	mch, broker, dialer := supervisedConnection(t)
	target := attach(t, mch)
	first := dialer.opened()[0]
	// The connected event was already emitted for this handler session.
	mch.meshsyncConnectedEventEmitted.Store(true)
	broker.recreate(newBrokerEndpoint, "new-token")
	// The broker rejects the resolved token.
	broker.setAcceptedToken("old-token")
	// The recreated broker drops the old connection.
	first.setConnected(false)

	var since time.Time
	t0 := time.Unix(1000, 0)
	mch.recheckBroker(target, t0, &since)
	if mch.recheckBroker(target, t0.Add(mch.brokerStaleAfter), &since) {
		t.Fatal("the supervisor finished although its rebuild never connected")
	}
	conns := dialer.opened()
	if len(conns) != 2 {
		t.Fatalf("%d connections opened, want the original and one rejected rebuild", len(conns))
	}
	if !conns[1].isClosed() {
		t.Fatal("the replacement the broker rejected was left reconnecting in the background")
	}
	if first.isClosed() || stopped(target) {
		t.Fatal("a rejected rebuild tore down the connection it was replacing")
	}
	if !mch.meshsyncConnectedEventEmitted.Load() {
		t.Fatal("a rejected rebuild reset the connected event flag, so the kept handler's connected event would be emitted again")
	}
	mch.meshsyncMutex.Lock()
	kept := mch.brokerTarget == target && mch.ctxMeshsyncDataHandler != nil &&
		mch.ctxMeshsyncDataHandler.GetBrokerHandler() == meshkitBroker.Handler(first)
	mch.meshsyncMutex.Unlock()
	if !kept {
		t.Fatal("a rejected rebuild left the connection without its handler or supervisor")
	}

	// The next tick retries the rebuild instead of leaving the connection down.
	if mch.recheckBroker(target, t0.Add(2*mch.brokerStaleAfter), &since) {
		t.Fatal("the supervisor finished although its rebuild never connected")
	}
	conns = dialer.opened()
	if len(conns) != 3 || !conns[2].isClosed() {
		t.Fatalf("%d connections opened, want a retried rebuild, rejected and closed", len(conns))
	}
	if first.isClosed() || stopped(target) {
		t.Fatal("a retried rejected rebuild tore down the connection it was replacing")
	}
	mch.meshsyncMutex.Lock()
	kept = mch.brokerTarget == target && mch.ctxMeshsyncDataHandler != nil &&
		mch.ctxMeshsyncDataHandler.GetBrokerHandler() == meshkitBroker.Handler(first)
	mch.meshsyncMutex.Unlock()
	if !kept {
		t.Fatal("a retried rejected rebuild left the connection without its handler or supervisor")
	}
}

// TestRebuildPausesTheOldHandlerUntilRollback: during the replacement wait the
// old handler is detached but not stopped, and its NATS client reconnects
// forever - if it kept its MeshSync subscriptions it would receive the same
// messages as the replacement and persist them twice. The rebuild must pause
// the old handler's subscriptions for the wait and resume them only when the
// rebuild rolls back.
func TestRebuildPausesTheOldHandlerUntilRollback(t *testing.T) {
	mch, broker, dialer := supervisedConnection(t)
	// The wait runs long enough for the test to observe the paused state.
	mch.brokerConnectWait = 2 * time.Second
	target := attach(t, mch)
	first := dialer.opened()[0]
	// The broker rejects the resolved token, so the replacement never
	// connects and the rebuild rolls back to the old handler.
	broker.recreate(newBrokerEndpoint, "new-token")
	broker.setAcceptedToken("old-token")
	// The recreated broker drops the old connection.
	first.setConnected(false)

	var since time.Time
	t0 := time.Unix(1000, 0)
	mch.recheckBroker(target, t0, &since)
	done := make(chan bool, 1)
	go func() { done <- mch.recheckBroker(target, t0.Add(mch.brokerStaleAfter), &since) }()

	// The rebuild is waiting for its replacement to connect: the old handler
	// must have no MeshSync subscription in that window.
	paused := false
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if !first.subscribed(meshsyncEventsSubject) && !first.subscribed(MeshsyncStoreUpdatesSubject) {
			paused = true
			break
		}
		time.Sleep(time.Millisecond)
	}
	if !paused {
		t.Fatal("the old handler kept its MeshSync subscriptions during the replacement wait")
	}
	if finished := <-done; finished {
		t.Fatal("the supervisor finished although its rebuild never connected")
	}
	// The rebuild rolled back: the old handler is attached again, and its
	// subscriptions are back so it receives MeshSync data.
	if !first.subscribed(meshsyncEventsSubject) || !first.subscribed(MeshsyncStoreUpdatesSubject) {
		t.Fatal("the rollback did not resume the old handler's MeshSync subscriptions")
	}
	if first.isClosed() || stopped(target) {
		t.Fatal("a rejected rebuild tore down the connection it was replacing")
	}
	mch.meshsyncMutex.Lock()
	kept := mch.brokerTarget == target && mch.ctxMeshsyncDataHandler != nil &&
		mch.ctxMeshsyncDataHandler.GetBrokerHandler() == meshkitBroker.Handler(first)
	mch.meshsyncMutex.Unlock()
	if !kept {
		t.Fatal("a rejected rebuild left the connection without its handler or supervisor")
	}
}

// TestRemovalDuringRebuildStopsBothHandlers: if the data handler is removed
// while a rebuild waits for its replacement to connect, removal must cancel
// the wait and stop both handlers - the old handler is only stopped when the
// wait expires otherwise, and a connection that recovers in that window would
// persist updates after removal returned.
func TestRemovalDuringRebuildStopsBothHandlers(t *testing.T) {
	mch, broker, dialer := supervisedConnection(t)
	// The wait would run long without a cancellation, so a removal that
	// waits it out is observable.
	mch.brokerConnectWait = 5 * time.Second
	target := attach(t, mch)
	first := dialer.opened()[0]
	broker.recreate(newBrokerEndpoint, "new-token")
	// The replacement never connects, so the rebuild stays in its wait.
	broker.setAcceptedToken("old-token")
	// The recreated broker drops the old connection.
	first.setConnected(false)

	var since time.Time
	t0 := time.Unix(1000, 0)
	mch.recheckBroker(target, t0, &since)
	done := make(chan bool, 1)
	go func() { done <- mch.recheckBroker(target, t0.Add(mch.brokerStaleAfter), &since) }()

	// Wait until the rebuild attached its replacement and is waiting.
	deadline := time.Now().Add(2 * time.Second)
	for len(dialer.opened()) < 2 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if n := len(dialer.opened()); n != 2 {
		t.Fatalf("%d connections opened, want the original and one rebuilding", n)
	}

	started := time.Now()
	mch.RemoveMeshSyncDataHandler(context.Background(), "ctx-1")
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("removal took %s, want it to cancel the replacement wait instead of waiting it out", elapsed)
	}
	replacement := dialer.opened()[1]
	if !first.isClosed() {
		t.Fatal("removal returned with the old handler still running")
	}
	if !replacement.isClosed() {
		t.Fatal("removal returned with the replacement handler still running")
	}
	mch.meshsyncMutex.Lock()
	attached := mch.ctxMeshsyncDataHandler
	mch.meshsyncMutex.Unlock()
	if attached != nil {
		t.Fatal("removal left a data handler attached")
	}

	select {
	case finished := <-done:
		if !finished {
			t.Fatal("the interrupted rebuild did not finish")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the interrupted rebuild did not return after removal")
	}
}

// TestRecreatedBrokerWithNewTokenAndNoEndpointRebuildsOverPortForward: the
// broker was recreated with a new token but publishes no endpoint, and the
// connection is carried by a managed port-forward. The token change must still
// rebuild the connection, through the forward - without one, the same change
// is (correctly) left alone; see "new token, no endpoint published yet" in
// TestBrokerSupervisorLeavesWhatItShouldNotTouch.
func TestRecreatedBrokerWithNewTokenAndNoEndpointRebuildsOverPortForward(t *testing.T) {
	mch, broker, dialer := supervisedConnection(t)
	// Stand in a managed port-forward. Only LocalAddr is ever read on this
	// path - GetBrokerPortForwardAddr, and ensureBrokerPortForward returns it
	// without starting anything while one is recorded - so a zero-value
	// forwarder carries the test without a Kubernetes client. Nil it before
	// teardown so RemoveMeshSyncDataHandler never calls Stop on it.
	mch.brokerPortForward = &mesherykube.PortForwarder{}
	t.Cleanup(func() { mch.brokerPortForward = nil })

	target := attach(t, mch)
	first := dialer.opened()[0]
	if !slices.Contains(first.opts.URLS, "127.0.0.1:0") {
		t.Fatalf("first connection built from %v, want it carried by the port-forward", first.opts.URLS)
	}
	broker.recreate("", "new-token")
	// The recreated broker drops the old connection.
	first.setConnected(false)

	var since time.Time
	t0 := time.Unix(1000, 0)
	mch.recheckBroker(target, t0, &since)
	if !mch.recheckBroker(target, t0.Add(mch.brokerStaleAfter), &since) {
		t.Fatal("a sustained outage against a recreated broker did not rebuild the connection although a port-forward carries it")
	}
	conns := dialer.opened()
	if len(conns) != 2 {
		t.Fatalf("%d connections opened, want the original and one rebuilt", len(conns))
	}
	rebuilt := conns[1]
	if rebuilt.opts.Token != "new-token" || !slices.Contains(rebuilt.opts.URLS, "127.0.0.1:0") {
		t.Fatalf("rebuilt connection uses %v / %q, want the new token through the port-forward", rebuilt.opts.URLS, rebuilt.opts.Token)
	}
	if !first.isClosed() {
		t.Fatal("the stale connection was left reconnecting in the background")
	}
	if !stopped(target) {
		t.Fatal("the stale connection's supervisor was not stopped")
	}
	mch.meshsyncMutex.Lock()
	defer mch.meshsyncMutex.Unlock()
	if mch.ctxMeshsyncDataHandler == nil || mch.ctxMeshsyncDataHandler.GetBrokerHandler() != meshkitBroker.Handler(rebuilt) {
		t.Fatal("the attached data handler is not the rebuilt one")
	}
	if mch.brokerTarget == nil || mch.brokerTarget == target || mch.brokerTarget.token != "new-token" {
		t.Fatal("the rebuilt connection is not supervised against the new broker")
	}
}

// TestOutageClockResetsOnReconnect: a connection that flaps is not a sustained
// outage, so time spent connected must not count toward staleAfter.
func TestOutageClockResetsOnReconnect(t *testing.T) {
	mch, broker, dialer := supervisedConnection(t)
	target := attach(t, mch)
	conn := dialer.opened()[0]
	broker.recreate(newBrokerEndpoint, "new-token")

	var since time.Time
	t0 := time.Unix(1000, 0)
	mch.recheckBroker(target, t0, &since)
	conn.setConnected(true)
	mch.recheckBroker(target, t0.Add(mch.brokerStaleAfter/2), &since)
	conn.setConnected(false)
	mch.recheckBroker(target, t0.Add(mch.brokerStaleAfter), &since)
	if mch.recheckBroker(target, t0.Add(mch.brokerStaleAfter+mch.brokerStaleAfter/2), &since) {
		t.Fatal("an outage interrupted by a reconnect was treated as sustained")
	}
	if n := len(dialer.opened()); n != 1 {
		t.Fatalf("%d connections opened, want no rebuild yet", n)
	}
}

// TestRecoveredConnectionIsNotStoppedByASustainedOutage: the NATS client's own
// reconnect loop can restore the connection while the supervisor is
// re-resolving the endpoint and token of a recreated broker. The rebuild must
// not stop a handler that is live again.
func TestRecoveredConnectionIsNotStoppedByASustainedOutage(t *testing.T) {
	mch, broker, dialer := supervisedConnection(t)
	target := attach(t, mch)
	first := dialer.opened()[0]
	broker.recreate(newBrokerEndpoint, "new-token")
	// The connection recovers while the supervisor re-resolves the endpoint
	// and token, after the stale check and before the rebuild.
	broker.onResolve = func() { first.setConnected(true) }

	var since time.Time
	t0 := time.Unix(1000, 0)
	if mch.recheckBroker(target, t0, &since) {
		t.Fatal("the supervisor finished on the first sign of an outage")
	}
	if mch.recheckBroker(target, t0.Add(mch.brokerStaleAfter), &since) {
		t.Fatal("the supervisor finished although the connection had recovered")
	}
	if !since.IsZero() {
		t.Fatal("the outage clock was not reset when the connection recovered")
	}
	if n := len(dialer.opened()); n != 1 {
		t.Fatalf("%d connections opened, want the recovered one left alone", n)
	}
	if first.isClosed() || stopped(target) {
		t.Fatal("a recovered connection or its supervisor was stopped")
	}
	mch.meshsyncMutex.Lock()
	defer mch.meshsyncMutex.Unlock()
	if mch.ctxMeshsyncDataHandler == nil || mch.brokerTarget != target {
		t.Fatal("a recovered connection lost its handler or supervisor")
	}
}

// TestRemovedHandlerEndsItsSupervisor: disconnect and delete remove the data
// handler; its supervisor must neither outlive it nor rebuild it.
func TestRemovedHandlerEndsItsSupervisor(t *testing.T) {
	mch, broker, dialer := supervisedConnection(t)
	target := attach(t, mch)
	broker.recreate(newBrokerEndpoint, "new-token")

	mch.RemoveMeshSyncDataHandler(context.Background(), "ctx-1")

	if !stopped(target) {
		t.Fatal("removing the data handler left its supervisor running")
	}
	var since time.Time
	if !mch.recheckBroker(target, time.Unix(1000, 0), &since) {
		t.Fatal("a supervisor whose handler was removed did not finish")
	}
	if n := len(dialer.opened()); n != 1 {
		t.Fatalf("%d connections opened, want no rebuild of a removed handler", n)
	}
}

// TestSupervisorRebuildsOnItsOwnTicker drives the real goroutine end to end.
func TestSupervisorRebuildsOnItsOwnTicker(t *testing.T) {
	mch, broker, dialer := supervisedConnection(t)
	mch.brokerRecheckInterval = 5 * time.Millisecond
	mch.brokerStaleAfter = 20 * time.Millisecond
	attach(t, mch)
	first := dialer.opened()[0]
	broker.recreate(newBrokerEndpoint, "new-token")
	// The recreated broker drops the old connection.
	first.setConnected(false)

	deadline := time.Now().Add(5 * time.Second)
	for len(dialer.opened()) < 2 {
		if time.Now().After(deadline) {
			t.Fatal("the supervisor never rebuilt the connection to the recreated broker")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if got := dialer.opened()[1].opts.Token; got != "new-token" {
		t.Fatalf("rebuilt connection token = %q, want the new one", got)
	}
}

// TestFailedDataHandlerStartClosesItsBrokerConnection: a handler that fails to
// start is discarded, and its connection - which reconnects forever - used to
// be discarded with it still running, one more per connect cycle.
func TestFailedDataHandlerStartClosesItsBrokerConnection(t *testing.T) {
	mch, _, dialer := supervisedConnection(t)
	dialer.publishErr = errors.New("publish failed")

	mch.AddMeshsyncDataHandlers(context.Background(), K8sContext{ID: "ctx-1"}, core.Uuid(uuid.Nil), core.Uuid(uuid.Nil), nil)

	conns := dialer.opened()
	if len(conns) != 1 {
		t.Fatalf("%d connections opened, want 1", len(conns))
	}
	if !conns[0].isClosed() {
		t.Fatal("the broker connection of a handler that failed to start was left open")
	}
	mch.meshsyncMutex.Lock()
	defer mch.meshsyncMutex.Unlock()
	if mch.ctxMeshsyncDataHandler != nil || mch.brokerTarget != nil {
		t.Fatal("a handler that failed to start was attached or supervised")
	}
}

func TestReplacementConnectionDecisionUsesLiveState(t *testing.T) {
	tests := []struct {
		name            string
		waitResult      bool
		replacementLive bool
		wantRebuilt     bool
		wantReplacement bool
	}{
		{
			name:            "connects after wait reports failure",
			waitResult:      false,
			replacementLive: true,
			wantRebuilt:     true,
			wantReplacement: true,
		},
		{
			name:            "disconnects after wait reports success",
			waitResult:      true,
			replacementLive: false,
			wantRebuilt:     false,
			wantReplacement: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mch, broker, dialer := supervisedConnection(t)
			target := attach(t, mch)
			first := dialer.opened()[0]

			broker.recreate(newBrokerEndpoint, "new-token")
			first.setConnected(false)

			var since time.Time
			t0 := time.Unix(1000, 0)
			if mch.recheckBroker(target, t0, &since) {
				t.Fatal("the supervisor finished on the first sign of an outage")
			}

			waitStarted := make(chan struct{})
			allowWaitToReturn := make(chan struct{})
			var releaseOnce sync.Once
			releaseWait := func() {
				releaseOnce.Do(func() { close(allowWaitToReturn) })
			}
			defer releaseWait()

			waitForConnection := func(
				_ *MeshsyncDataHandler,
				_ time.Duration,
				_ <-chan struct{},
			) bool {
				close(waitStarted)
				<-allowWaitToReturn
				return tt.waitResult
			}

			result := make(chan bool, 1)
			go func() {
				result <- mch.recheckBrokerWithWait(
					target,
					t0.Add(mch.brokerStaleAfter),
					&since,
					waitForConnection,
				)
			}()

			select {
			case <-waitStarted:
			case <-time.After(2 * time.Second):
				t.Fatal("replacement did not reach the connection wait")
			}

			mch.meshsyncMutex.Lock()
			conns := dialer.opened()
			if len(conns) != 2 {
				mch.meshsyncMutex.Unlock()
				t.Fatalf("opened %d connections, want original and replacement", len(conns))
			}
			replacement := conns[1]
			replacement.setConnected(tt.replacementLive)
			releaseWait()
			mch.meshsyncMutex.Unlock()

			select {
			case rebuilt := <-result:
				if rebuilt != tt.wantRebuilt {
					t.Fatalf("rebuilt = %v, want %v", rebuilt, tt.wantRebuilt)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("supervisor did not finish after the wait")
			}

			mch.meshsyncMutex.Lock()
			defer mch.meshsyncMutex.Unlock()
			active := mch.ctxMeshsyncDataHandler
			if tt.wantReplacement {
				if active == nil ||
					active.GetBrokerHandler() != meshkitBroker.Handler(replacement) {
					t.Fatal("the live replacement is not active")
				}
				if !first.isClosed() {
					t.Fatal("stale connection was not stopped after successful replacement")
				}
				if !stopped(target) {
					t.Fatal("stale connection supervisor was not stopped")
				}
			} else {
				if active == nil ||
					active.GetBrokerHandler() != meshkitBroker.Handler(first) {
					t.Fatal("the previous connection was not restored")
				}
				if first.isClosed() {
					t.Fatal("previous connection was stopped after replacement rollback")
				}
			}
		})
	}
}

func TestModeSwitchToEmbeddedStopsBrokerSupervisorAndPreventsHijack(t *testing.T) {
	mch, broker, dialer := supervisedConnection(t)
	if err := mch.dbHandler.AutoMigrate(&SystemSetting{}); err != nil {
		t.Fatalf("failed to migrate system_settings: %v", err)
	}

	oldUserID := core.Uuid(uuid.Must(uuid.NewV4()))
	mch.AddMeshsyncDataHandlers(
		context.Background(),
		K8sContext{
			ID:           "ctx-1",
			Name:         "remote",
			ConnectionID: uuid.Must(uuid.NewV4()).String(),
			Server:       "https://cluster.example.invalid:6443",
			Cluster: map[string]interface{}{
				"name":    "remote",
				"cluster": map[string]interface{}{"server": "https://cluster.example.invalid:6443"},
			},
			Auth: map[string]interface{}{
				"name": "user",
				"user": map[string]interface{}{"token": "kube-token"},
			},
		},
		oldUserID,
		core.Uuid(uuid.Nil),
		nil,
	)

	mch.meshsyncMutex.Lock()
	target := mch.brokerTarget
	mch.meshsyncMutex.Unlock()
	if target == nil {
		t.Fatal("expected supervised broker target to be attached")
	}
	first := dialer.opened()[0]

	var embeddedRuns atomic.Int32
	mch.SetLibMeshsyncRunner(func(ctx context.Context, _ logger.Handler, _ ...libmeshsync.OptionsSetter) error {
		embeddedRuns.Add(1)
		<-ctx.Done()
		return nil
	})

	broker.recreate(newBrokerEndpoint, "new-token")
	first.setConnected(false)

	var since time.Time
	t0 := time.Unix(1000, 0)
	if mch.recheckBroker(target, t0, &since) {
		t.Fatal("supervisor finished on the initial down tick")
	}

	mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeEmbedded)
	if !stopped(target) {
		t.Fatal("SetMeshsyncDeploymentMode did not halt the previous operator broker supervisor")
	}
	if !mch.recheckBroker(target, t0.Add(mch.brokerStaleAfter), &since) {
		t.Fatal("expected stale supervisor tick to finish after mode switch")
	}
	if got := embeddedRuns.Load(); got != 0 {
		t.Fatalf("old operator supervisor launched embedded libmeshsync %d times", got)
	}
	if got := len(dialer.opened()); got != 1 {
		t.Fatalf("expected no rebuild dial after mode switch, got %d connections", got)
	}
}

func TestFailedRebuildRollbackRestoresHandlerMetadata(t *testing.T) {
	mch, broker, dialer := supervisedConnection(t)
	mch.SetMeshsyncSessionEpoch(1)
	target := attach(t, mch)
	first := dialer.opened()[0]

	mch.meshsyncMutex.Lock()
	staleHandler := mch.ctxMeshsyncDataHandler
	beforeEpoch := mch.ctxMeshsyncDataHandlerEpoch
	beforeMode := mch.ctxMeshsyncDataHandlerMode
	mch.meshsyncMutex.Unlock()
	mch.ownershipMu.Lock()
	beforeCtxID := mch.ctxMeshsyncDataHandlerContextID
	mch.ownershipMu.Unlock()

	broker.recreate(newBrokerEndpoint, "new-token")
	broker.setAcceptedToken("old-token")
	first.setConnected(false)

	mch.SetMeshsyncSessionEpoch(2)

	var since time.Time
	t0 := time.Unix(1000, 0)
	mch.recheckBroker(target, t0, &since)
	if mch.recheckBroker(target, t0.Add(mch.brokerStaleAfter), &since) {
		t.Fatal("supervisor finished despite failed rebuild")
	}

	mch.meshsyncMutex.Lock()
	afterHandler := mch.ctxMeshsyncDataHandler
	afterEpoch := mch.ctxMeshsyncDataHandlerEpoch
	afterMode := mch.ctxMeshsyncDataHandlerMode
	afterTarget := mch.brokerTarget
	mch.meshsyncMutex.Unlock()
	mch.ownershipMu.Lock()
	afterCtxID := mch.ctxMeshsyncDataHandlerContextID
	mch.ownershipMu.Unlock()

	if afterHandler != staleHandler || afterTarget != target {
		t.Fatalf("expected rollback to restore stale handler and target, got sameHandler=%v sameTarget=%v",
			afterHandler == staleHandler, afterTarget == target)
	}
	if afterEpoch != beforeEpoch {
		t.Fatalf("ctxMeshsyncDataHandlerEpoch = %d after rollback, want %d", afterEpoch, beforeEpoch)
	}
	if afterMode != beforeMode {
		t.Fatalf("ctxMeshsyncDataHandlerMode = %q after rollback, want %q", afterMode, beforeMode)
	}
	if afterCtxID != beforeCtxID {
		t.Fatalf("ctxMeshsyncDataHandlerContextID = %q after rollback, want %q", afterCtxID, beforeCtxID)
	}
}

func TestModeSwitchDuringRebuildWaitStopsStaleWithoutRollbackOrEvent(t *testing.T) {
	mch, broker, dialer := supervisedConnection(t)
	target := attach(t, mch)
	first := dialer.opened()[0]

	mch.meshsyncMutex.Lock()
	staleHandler := mch.ctxMeshsyncDataHandler
	mch.meshsyncMutex.Unlock()

	broker.recreate(newBrokerEndpoint, "new-token")
	broker.setAcceptedToken("old-token")
	first.setConnected(false)

	var since time.Time
	t0 := time.Unix(1000, 0)
	mch.recheckBroker(target, t0, &since)

	waitStarted := make(chan struct{})
	releaseWait := make(chan struct{})
	done := make(chan bool, 1)
	go func() {
		done <- mch.recheckBrokerWithWait(
			target,
			t0.Add(mch.brokerStaleAfter),
			&since,
			func(_ *MeshsyncDataHandler, _ time.Duration, _ <-chan struct{}) bool {
				close(waitStarted)
				<-releaseWait
				return false
			},
		)
	}()

	select {
	case <-waitStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for rebuild wait")
	}

	mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeEmbedded)
	close(releaseWait)

	select {
	case finished := <-done:
		if !finished {
			t.Fatal("expected supervisor to finish after mode switch during wait")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for supervisor to exit")
	}

	if !first.isClosed() {
		t.Fatal("expected stale operator connection to be stopped after mode switch during wait")
	}
	mch.meshsyncMutex.Lock()
	active := mch.ctxMeshsyncDataHandler
	mch.meshsyncMutex.Unlock()
	if active == staleHandler {
		t.Fatal("mode switch during wait rolled back to the stale operator handler")
	}
}

func TestFailedRebuildRollbackPreservesMidReattachRebind(t *testing.T) {
	mch, broker, dialer := supervisedConnection(t)
	target := attach(t, mch)
	first := dialer.opened()[0]
	t.Cleanup(func() { mch.RemoveMeshSyncDataHandler(context.Background(), "ctx-2") })

	broker.recreate(newBrokerEndpoint, "new-token")
	broker.setAcceptedToken("old-token")
	first.setConnected(false)

	var since time.Time
	t0 := time.Unix(1000, 0)
	if mch.recheckBroker(target, t0, &since) {
		t.Fatal("supervisor finished on the initial down tick")
	}

	mch.newBrokerConnection = func(opts nats.Options) (meshkitBroker.Handler, error) {
		mch.RebindContextID("ctx-1", "ctx-2")
		return dialer.dial(opts)
	}

	if mch.recheckBroker(target, t0.Add(mch.brokerStaleAfter), &since) {
		t.Fatal("supervisor finished despite failed rebuild")
	}

	mch.ownershipMu.Lock()
	gotCtxID := mch.ctxMeshsyncDataHandlerContextID
	mch.ownershipMu.Unlock()
	if gotCtxID != "ctx-2" {
		t.Fatalf("ctxMeshsyncDataHandlerContextID = %q after rollback, want %q", gotCtxID, "ctx-2")
	}
	if got := mch.brokerTargetContext(target).ID; got != "ctx-2" {
		t.Fatalf("brokerTargetContext(target).ID = %q after rollback, want %q", got, "ctx-2")
	}

	mch.RemoveMeshSyncDataHandler(context.Background(), "ctx-1")
	if mch.GetMeshSyncDataHandlersForEachContext() == nil || first.isClosed() {
		t.Fatal("old context ID removed rebound handler after failed rebuild rollback")
	}

	mch.RemoveMeshSyncDataHandler(context.Background(), "ctx-2")
	if mch.GetMeshSyncDataHandlersForEachContext() != nil || !first.isClosed() {
		t.Fatal("rebound context ID failed to remove handler after failed rebuild rollback")
	}
}

func TestCancelledModeSwitchDuringAddCtxRestartsOperatorSupervision(t *testing.T) {
	mch, broker, dialer := supervisedConnection(t)
	k8sctx := K8sContext{
		ID:           "ctx-1",
		Name:         "remote",
		ConnectionID: uuid.Must(uuid.NewV4()).String(),
		Server:       "https://cluster.example.invalid:6443",
		Cluster: map[string]interface{}{
			"name":    "remote",
			"cluster": map[string]interface{}{"server": "https://cluster.example.invalid:6443"},
		},
		Auth: map[string]interface{}{
			"name": "user",
			"user": map[string]interface{}{"token": "kube-token"},
		},
	}

	mch.AddMeshsyncDataHandlers(context.Background(), k8sctx, core.Uuid(uuid.Nil), core.Uuid(uuid.Nil), nil)
	mch.meshsyncMutex.Lock()
	oldHandler := mch.ctxMeshsyncDataHandler
	oldTarget := mch.brokerTarget
	mch.meshsyncMutex.Unlock()
	if oldHandler == nil || oldTarget == nil {
		t.Fatal("expected initial operator handler and supervisor to be attached")
	}
	first := dialer.opened()[0]

	// Cancel the Embedded AttachCluster lifecycle during AddCtxControllerHandlers,
	// after SetMeshsyncDeploymentMode(Embedded) halted oldTarget and before
	// AddMeshsyncDataHandlers can retire oldHandler.
	embedLifecycleCtx, cancelEmbed := context.WithCancel(context.Background())
	mch.chartVersions = func(_, _ string) ([]string, error) {
		cancelEmbed()
		return nil, errors.New("canceled during chart resolution")
	}
	mch.AttachCluster(
		WithLifecycleContext(context.Background(), embedLifecycleCtx),
		NewOperatorTracker(false),
		k8sctx,
		nil,
		connections.MeshsyncDeploymentModeEmbedded,
		core.Uuid(uuid.Nil),
		core.Uuid(uuid.Nil),
		nil,
	)

	if !stopped(oldTarget) {
		t.Fatal("expected canceled embedded mode switch to have stopped old broker supervisor")
	}
	mch.meshsyncMutex.Lock()
	stillAttached := mch.ctxMeshsyncDataHandler == oldHandler
	noTarget := mch.brokerTarget == nil
	mch.meshsyncMutex.Unlock()
	if !stillAttached || !noTarget {
		t.Fatalf("expected canceled embedded attach to leave old handler without supervisor, got stillAttached=%v noTarget=%v",
			stillAttached, noTarget)
	}

	// Re-attach the broker stub (AddCtxControllerHandlers replaced it above) and
	// run a subsequent Operator attach.
	mch.ctrlMu.Lock()
	mch.ctxControllerHandlers = map[MesheryController]controllers.IMesheryController{MesheryBroker: broker}
	mch.ctxControllerIdentity = newControllerHandlerIdentity(k8sctx)
	mch.ctrlMu.Unlock()

	mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeOperator)
	mch.AddMeshsyncDataHandlers(context.Background(), k8sctx, core.Uuid(uuid.Nil), core.Uuid(uuid.Nil), nil)

	mch.meshsyncMutex.Lock()
	newHandler := mch.ctxMeshsyncDataHandler
	newTarget := mch.brokerTarget
	invalidated := mch.operatorSupervisorInvalidated
	mch.meshsyncMutex.Unlock()

	if newHandler == nil || newHandler == oldHandler {
		t.Fatal("expected operator attach to recreate the unsupervised handler")
	}
	if !first.isClosed() {
		t.Fatal("expected previous unsupervised handler connection to be closed")
	}
	if newTarget == nil || newTarget == oldTarget || stopped(newTarget) {
		t.Fatalf("expected fresh active broker supervisor after operator attach, got %+v", newTarget)
	}
	if invalidated {
		t.Fatal("expected operatorSupervisorInvalidated to be cleared after re-attaching")
	}
}
