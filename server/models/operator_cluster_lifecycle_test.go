package models

import (
	"context"
	"reflect"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/models/controllers"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/schemas/models/core"
)

// fakeCluster is the one piece of state every connection to a cluster shares:
// whether the Meshery Operator release is installed there. Each connection gets
// its own clusterOperator handler, exactly as each connection's helper builds
// its own meshkit handler, but they all read and write this.
type fakeCluster struct {
	mu          sync.Mutex
	status      controllers.MesheryControllerStatus
	installs    int
	uninstalls  int
	inFlight    int
	maxInFlight int
	// hold, when set, blocks every install until it is closed.
	hold chan struct{}
	// started receives one value each time a Helm action starts, so a test
	// that needs one install to hold its lock before another starts can wait
	// on it instead of racing it.
	started chan struct{}
}

func newFakeCluster() *fakeCluster {
	return &fakeCluster{status: controllers.NotDeployed, started: make(chan struct{}, 1)}
}

func (c *fakeCluster) snapshot() (status controllers.MesheryControllerStatus, installs, uninstalls, maxInFlight int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.status, c.installs, c.uninstalls, c.maxInFlight
}

// helmAction records an overlapping Helm action the way the real release
// store would reject one: two at once against one release is the race.
func (c *fakeCluster) helmAction(apply func()) {
	c.mu.Lock()
	c.inFlight++
	if c.inFlight > c.maxInFlight {
		c.maxInFlight = c.inFlight
	}
	hold := c.hold
	c.mu.Unlock()

	// Signal that a Helm action started: a test that needs one install to
	// hold its lock before another starts waits on this instead of racing it.
	select {
	case c.started <- struct{}{}:
	default:
	}

	if hold != nil {
		<-hold
	} else {
		// Long enough for a second, unserialized caller to overlap.
		time.Sleep(20 * time.Millisecond)
	}

	c.mu.Lock()
	apply()
	c.inFlight--
	c.mu.Unlock()
}

// clusterOperator is a meshkit operator handler backed by a fakeCluster. Like
// meshkit's, it never touches the network.
type clusterOperator struct{ cluster *fakeCluster }

func (o *clusterOperator) GetName() string { return "MesheryOperator" }
func (o *clusterOperator) GetStatus() controllers.MesheryControllerStatus {
	o.cluster.mu.Lock()
	defer o.cluster.mu.Unlock()
	return o.cluster.status
}
func (o *clusterOperator) Deploy(bool) error {
	o.cluster.helmAction(func() {
		o.cluster.installs++
		o.cluster.status = controllers.Deployed
	})
	return nil
}
func (o *clusterOperator) Undeploy() error {
	o.cluster.helmAction(func() {
		o.cluster.uninstalls++
		o.cluster.status = controllers.NotDeployed
	})
	return nil
}
func (o *clusterOperator) GetPublicEndpoint() (string, error)        { return "", nil }
func (o *clusterOperator) GetVersion() (string, error)               { return "v1.0.64", nil }
func (o *clusterOperator) GetEndpointForPort(string) (string, error) { return "", nil }

// connectionTo builds the K8sContext of a connection reaching the cluster
// identified by serverID. Each connection names the API server differently, so
// only the server ID can tell that they share a cluster - as with a load
// balancer address and a node address for one control plane.
func connectionTo(serverID core.Uuid, name string) K8sContext {
	id := serverID
	return K8sContext{
		ID:                 "ctx-" + name,
		Name:               name,
		ConnectionID:       uuid.Must(uuid.NewV4()).String(),
		Server:             "https://" + name + ".example.invalid:6443",
		KubernetesServerID: &id,
	}
}

// operatorModeConsumer is a connection's helper as the connect chain leaves it
// just before DeployUndeployedOperators: operator mode, handlers attached, and
// UpdateOperatorsStatusMap having read the operator as not deployed.
func operatorModeConsumer(t *testing.T, cluster *fakeCluster) *MesheryControllersHelper {
	t.Helper()
	mch := newTestControllersHelper(t)
	mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeOperator)
	mch.ctxControllerHandlers = map[MesheryController]controllers.IMesheryController{
		MesheryOperator: &clusterOperator{cluster: cluster},
	}
	mch.ctxOperatorStatus = controllers.NotDeployed
	return mch
}

// TestConcurrentConnectsToOneClusterInstallTheOperatorOnce is the install
// race: every connection read "not deployed" before any had installed, and
// each ran helm install for the same release, which Helm rejects with "cannot
// re-use a name that is still in use". Serialized per cluster with the status
// re-read under the lock, exactly one install happens and none overlap.
func TestConcurrentConnectsToOneClusterInstallTheOperatorOnce(t *testing.T) {
	const consumers = 5
	ot := NewOperatorTracker(false)
	cluster := newFakeCluster()
	serverID := core.Uuid(uuid.Must(uuid.NewV4()))

	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < consumers; i++ {
		mch := operatorModeConsumer(t, cluster)
		k8sctx := connectionTo(serverID, "user-"+string(rune('a'+i)))
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			mch.DeployUndeployedOperators(ot, k8sctx)
		}()
	}
	close(start)
	wg.Wait()

	status, installs, _, maxInFlight := cluster.snapshot()
	if installs != 1 {
		t.Fatalf("helm install ran %d times for one cluster, want 1", installs)
	}
	if maxInFlight != 1 {
		t.Fatalf("%d Helm actions overlapped on one cluster, want them serialized", maxInFlight)
	}
	if status != controllers.Deployed {
		t.Fatalf("operator status = %v, want Deployed", status)
	}
	if got := ot.OperatorConsumers(connectionTo(serverID, "any")); len(got) != consumers {
		t.Fatalf("consumers = %v, want all %d connections recorded", got, consumers)
	}
}

// TestHelmLockIsPerClusterNotGlobal: serializing every cluster behind one lock
// would let a slow install on one cluster stall every other connection's.
func TestHelmLockIsPerClusterNotGlobal(t *testing.T) {
	ot := NewOperatorTracker(false)
	slow := newFakeCluster()
	slow.hold = make(chan struct{})
	defer close(slow.hold)
	fast := newFakeCluster()

	slowConsumer := operatorModeConsumer(t, slow)
	fastConsumer := operatorModeConsumer(t, fast)
	go slowConsumer.DeployUndeployedOperators(ot, connectionTo(core.Uuid(uuid.Must(uuid.NewV4())), "slow"))

	// Wait until the slow install holds its lock: launching the fast install
	// first would let the test pass even behind one global lock.
	select {
	case <-slow.started:
	case <-time.After(5 * time.Second):
		t.Fatal("slow install never started")
	}

	done := make(chan struct{})
	go func() {
		fastConsumer.DeployUndeployedOperators(ot, connectionTo(core.Uuid(uuid.Must(uuid.NewV4())), "fast"))
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("an install on one cluster blocked an install on another")
	}
	if _, installs, _, _ := fast.snapshot(); installs != 1 {
		t.Fatalf("the unblocked cluster's operator installed %d times, want 1", installs)
	}
}

// TestLockedStatusReReadSkipsTheInstallOnlyWhenTheOperatorIsPresent: the
// re-read under the cluster lock exists to see another connection's install.
// A status it cannot read (Unknown, which meshkit returns for a transient API
// error) is not evidence of one, so the install still runs, as it did before
// the re-read was added.
func TestLockedStatusReReadSkipsTheInstallOnlyWhenTheOperatorIsPresent(t *testing.T) {
	tests := []struct {
		reread       controllers.MesheryControllerStatus
		wantInstalls int
	}{
		{reread: controllers.NotDeployed, wantInstalls: 1},
		{reread: controllers.Unknown, wantInstalls: 1},
		{reread: controllers.Deployed, wantInstalls: 0},
		{reread: controllers.Deploying, wantInstalls: 0},
	}
	for _, tt := range tests {
		t.Run(tt.reread.String(), func(t *testing.T) {
			ot := NewOperatorTracker(false)
			cluster := newFakeCluster()
			cluster.status = tt.reread
			mch := operatorModeConsumer(t, cluster)

			mch.DeployUndeployedOperators(ot, connectionTo(core.Uuid(uuid.Must(uuid.NewV4())), "only"))

			if _, installs, _, _ := cluster.snapshot(); installs != tt.wantInstalls {
				t.Fatalf("re-read %v: helm install ran %d times, want %d", tt.reread, installs, tt.wantInstalls)
			}
		})
	}
}

// TestImplicitTransitionsLeaveASharedOperatorInstalled is the production
// incident: one connection switching to embedded mode ran helm uninstall on
// the operator every other operator-mode connection to that cluster depended
// on, and disconnecting or deleting a connection did the same. Each of those
// transitions now only releases the connection's claim.
func TestImplicitTransitionsLeaveASharedOperatorInstalled(t *testing.T) {
	transitions := []struct {
		name string
		run  func(*MesheryControllersHelper, *OperatorTracker, K8sContext)
	}{
		{
			// reconcileMeshsyncDeploymentMode (shared by setMeshsyncDeploymentModeAction,
			// UpdateConnectionControllersConfig, and reconcileInheritedDeploymentMode).
			name: "switches to embedded",
			run: func(mch *MesheryControllersHelper, ot *OperatorTracker, k8sctx K8sContext) {
				mch.DetachFromCluster(context.Background(), ot, k8sctx)
				mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeEmbedded).
					DeployUndeployedOperators(ot, k8sctx)
			},
		},
		{
			// DisconnectAction.Execute.
			name: "disconnects",
			run: func(mch *MesheryControllersHelper, ot *OperatorTracker, k8sctx K8sContext) {
				mch.DetachFromCluster(context.Background(), ot, k8sctx)
			},
		},
		{
			// DeleteAction.Execute.
			name: "is deleted",
			run: func(mch *MesheryControllersHelper, ot *OperatorTracker, k8sctx K8sContext) {
				mch.DetachFromCluster(context.Background(), ot, k8sctx)
			},
		},
	}

	for _, tt := range transitions {
		t.Run(tt.name, func(t *testing.T) {
			ot := NewOperatorTracker(false)
			cluster := newFakeCluster()
			serverID := core.Uuid(uuid.Must(uuid.NewV4()))
			first, firstCtx := operatorModeConsumer(t, cluster), connectionTo(serverID, "first")
			second, secondCtx := operatorModeConsumer(t, cluster), connectionTo(serverID, "second")
			first.DeployUndeployedOperators(ot, firstCtx)
			second.DeployUndeployedOperators(ot, secondCtx)

			tt.run(first, ot, firstCtx)

			status, installs, uninstalls, _ := cluster.snapshot()
			if uninstalls != 0 {
				t.Fatalf("a connection that %s uninstalled the shared operator (%d uninstalls)", tt.name, uninstalls)
			}
			if status != controllers.Deployed || installs != 1 {
				t.Fatalf("operator status = %v after %d installs, want it still Deployed from the one install", status, installs)
			}
			if got, want := ot.OperatorConsumers(secondCtx), []string{secondCtx.ConnectionID}; !reflect.DeepEqual(got, want) {
				t.Fatalf("consumers = %v, want only the connection still using the operator %v", got, want)
			}
		})
	}
}

// TestLastConsumerLeavingLeavesTheOperatorInstalled pins the design choice.
// This server can count only its own connections; other Meshery Servers and
// out-of-band (Helm, mesheryctl) installations are invisible to it, so its last
// consumer leaving is not evidence that nobody needs the operator. Removal is
// left to an explicit request.
func TestLastConsumerLeavingLeavesTheOperatorInstalled(t *testing.T) {
	ot := NewOperatorTracker(false)
	cluster := newFakeCluster()
	serverID := core.Uuid(uuid.Must(uuid.NewV4()))
	first, firstCtx := operatorModeConsumer(t, cluster), connectionTo(serverID, "first")
	second, secondCtx := operatorModeConsumer(t, cluster), connectionTo(serverID, "second")
	first.DeployUndeployedOperators(ot, firstCtx)
	second.DeployUndeployedOperators(ot, secondCtx)

	first.DetachFromCluster(context.Background(), ot, firstCtx)
	second.DetachFromCluster(context.Background(), ot, secondCtx)

	if status, _, uninstalls, _ := cluster.snapshot(); uninstalls != 0 || status != controllers.Deployed {
		t.Fatalf("operator status = %v after %d uninstalls, want it left installed", status, uninstalls)
	}
	if got := ot.OperatorConsumers(firstCtx); len(got) != 0 {
		t.Fatalf("consumers = %v, want none once every connection has left", got)
	}
}

// subscribeSystemEvents returns the events mch publishes for the system owner,
// which is who owns a controller event raised with no user in scope.
func subscribeSystemEvents(t *testing.T, mch *MesheryControllersHelper) <-chan interface{} {
	t.Helper()
	systemID := core.Uuid(uuid.Must(uuid.NewV4()))
	mch.eventBroadcaster = NewBroadcaster("test")
	mch.systemID = &systemID
	ch, unsubscribe := mch.eventBroadcaster.Subscribe(systemID)
	t.Cleanup(unsubscribe)
	return ch
}

// TestExplicitUndeployOfASharedOperatorNamesTheAffectedConnections: the one
// remaining way to uninstall is an explicit request, and since it removes the
// operator for everyone on the cluster it says who else it removed it from.
func TestExplicitUndeployOfASharedOperatorNamesTheAffectedConnections(t *testing.T) {
	ot := NewOperatorTracker(false)
	cluster := newFakeCluster()
	serverID := core.Uuid(uuid.Must(uuid.NewV4()))
	first, firstCtx := operatorModeConsumer(t, cluster), connectionTo(serverID, "first")
	second, secondCtx := operatorModeConsumer(t, cluster), connectionTo(serverID, "second")
	first.DeployUndeployedOperators(ot, firstCtx)
	second.DeployUndeployedOperators(ot, secondCtx)
	published := subscribeSystemEvents(t, first)

	if err := first.SetOperatorDeployment(ot, firstCtx, false); err != nil {
		t.Fatalf("explicit undeploy failed: %v", err)
	}

	if _, _, uninstalls, _ := cluster.snapshot(); uninstalls != 1 {
		t.Fatalf("explicit undeploy ran %d uninstalls, want 1", uninstalls)
	}
	if got, want := ot.OperatorConsumers(firstCtx), []string{secondCtx.ConnectionID}; !reflect.DeepEqual(got, want) {
		t.Fatalf("consumers after explicit undeploy = %v, want only the other connection (the requester's claim must be released) %v", got, want)
	}
	select {
	case msg := <-published:
		event, ok := msg.(*events.Event)
		if !ok {
			t.Fatalf("published %T, want *events.Event", msg)
		}
		if event.Severity != events.Warning {
			t.Fatalf("severity = %v, want a warning", event.Severity)
		}
		affected, _ := event.Metadata["affectedConnectionIDs"].([]string)
		if want := []string{secondCtx.ConnectionID}; !reflect.DeepEqual(affected, want) {
			t.Fatalf("affectedConnectionIDs = %v, want the other connection using the operator %v", affected, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("removing an operator other connections use published no event naming them")
	}
}

// TestExplicitUndeployOfAnUnsharedOperatorIsQuiet: with no other connection on
// this server using the operator there is no one to name, and a warning on
// every intended removal would be noise.
func TestExplicitUndeployOfAnUnsharedOperatorIsQuiet(t *testing.T) {
	ot := NewOperatorTracker(false)
	cluster := newFakeCluster()
	only, onlyCtx := operatorModeConsumer(t, cluster), connectionTo(core.Uuid(uuid.Must(uuid.NewV4())), "only")
	only.DeployUndeployedOperators(ot, onlyCtx)
	published := subscribeSystemEvents(t, only)

	if err := only.SetOperatorDeployment(ot, onlyCtx, false); err != nil {
		t.Fatalf("explicit undeploy failed: %v", err)
	}
	if _, _, uninstalls, _ := cluster.snapshot(); uninstalls != 1 {
		t.Fatalf("explicit undeploy ran %d uninstalls, want 1", uninstalls)
	}
	if got := ot.OperatorConsumers(onlyCtx); len(got) != 0 {
		t.Fatalf("consumers after explicit undeploy = %v, want none (the requester's claim must be released)", got)
	}
	select {
	case msg := <-published:
		t.Fatalf("published %v for a removal that affected no other connection", msg)
	default:
	}
}

// TestSetOperatorDeploymentClaimsTheConnection: an explicit install goes
// through SetOperatorDeployment, not DeployUndeployedOperators, and must still
// record the connection as a consumer so a later explicit uninstall by another
// connection can name it.
func TestSetOperatorDeploymentClaimsTheConnection(t *testing.T) {
	ot := NewOperatorTracker(false)
	cluster := newFakeCluster()
	ctx := connectionTo(core.Uuid(uuid.Must(uuid.NewV4())), "explicit")
	mch := operatorModeConsumer(t, cluster)

	if err := mch.SetOperatorDeployment(ot, ctx, true); err != nil {
		t.Fatalf("explicit deploy failed: %v", err)
	}
	if got, want := ot.OperatorConsumers(ctx), []string{ctx.ConnectionID}; !reflect.DeepEqual(got, want) {
		t.Fatalf("consumers after explicit deploy = %v, want %v", got, want)
	}
}

func TestOperatorClusterKeys(t *testing.T) {
	shares := func(a, b K8sContext) bool {
		for _, ka := range operatorClusterKeys(a) {
			for _, kb := range operatorClusterKeys(b) {
				if ka == kb {
					return true
				}
			}
		}
		return false
	}

	serverID := core.Uuid(uuid.Must(uuid.NewV4()))
	if !shares(connectionTo(serverID, "lb"), connectionTo(serverID, "node")) {
		t.Fatal("two API server addresses for one cluster must share its operator lifecycle")
	}

	unresolved := K8sContext{ID: "ctx-a", Server: "https://shared.example.invalid:6443"}
	resolved := K8sContext{ID: "ctx-b", Server: "https://shared.example.invalid:6443", KubernetesServerID: &serverID}
	if !shares(unresolved, resolved) {
		t.Fatal("a context without a server ID must share a key with one that has it when they name the same API server")
	}
	nilID := core.Uuid(uuid.Nil)
	unresolved.KubernetesServerID = &nilID
	if got := operatorClusterKeys(unresolved); !reflect.DeepEqual(got, []string{"server:https://shared.example.invalid:6443"}) {
		t.Fatalf("keys of a context with a nil server ID = %v, want only its API server", got)
	}

	if shares(K8sContext{ID: "ctx-a"}, K8sContext{ID: "ctx-b"}) {
		t.Fatal("contexts with nothing in common must not share a key")
	}
	if shares(connectionTo(serverID, "a"), connectionTo(core.Uuid(uuid.Must(uuid.NewV4())), "b")) {
		t.Fatal("different clusters must not share a key")
	}
}

// TestConnectionsSharingOneAliasShareTheOperatorLifecycle: a context row
// imported while its cluster was unreachable never gains a server ID, so the
// only thing it has in common with the cluster's other connections may be the
// API server URL - and two connections through different addresses have only
// the server ID in common. Either alias must serialize Helm and pool consumers.
func TestConnectionsSharingOneAliasShareTheOperatorLifecycle(t *testing.T) {
	serverID := core.Uuid(uuid.Must(uuid.NewV4()))
	const sharedURL = "https://shared.example.invalid:6443"
	idOf := func(id core.Uuid) *core.Uuid { return &id }

	pairs := []struct {
		name      string
		one, peer K8sContext
	}{
		{
			name: "same API server URL, only one has a server ID",
			one:  K8sContext{ID: "ctx-unresolved", ConnectionID: uuid.Must(uuid.NewV4()).String(), Server: sharedURL},
			peer: K8sContext{ID: "ctx-resolved", ConnectionID: uuid.Must(uuid.NewV4()).String(), Server: sharedURL, KubernetesServerID: idOf(serverID)},
		},
		{
			name: "same server ID, different API server URLs",
			one:  connectionTo(serverID, "lb"),
			peer: connectionTo(serverID, "node"),
		},
	}

	for _, tt := range pairs {
		t.Run(tt.name, func(t *testing.T) {
			ot := NewOperatorTracker(false)
			cluster := newFakeCluster()
			one, peer := operatorModeConsumer(t, cluster), operatorModeConsumer(t, cluster)

			start := make(chan struct{})
			var wg sync.WaitGroup
			for _, run := range []func(){
				func() { one.DeployUndeployedOperators(ot, tt.one) },
				func() { peer.DeployUndeployedOperators(ot, tt.peer) },
			} {
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-start
					run()
				}()
			}
			close(start)
			wg.Wait()

			if _, installs, _, maxInFlight := cluster.snapshot(); installs != 1 || maxInFlight != 1 {
				t.Fatalf("installs = %d with %d Helm actions overlapping, want one serialized install", installs, maxInFlight)
			}
			want := []string{tt.one.ConnectionID, tt.peer.ConnectionID}
			sort.Strings(want)
			for _, k8sctx := range []K8sContext{tt.one, tt.peer} {
				if got := ot.OperatorConsumers(k8sctx); !reflect.DeepEqual(got, want) {
					t.Fatalf("consumers seen from %s = %v, want both connections %v", k8sctx.ID, got, want)
				}
			}
			if got, wantOthers := ot.otherOperatorConsumers(tt.one), []string{tt.peer.ConnectionID}; !reflect.DeepEqual(got, wantOthers) {
				t.Fatalf("other consumers seen from %s = %v, want %v", tt.one.ID, got, wantOthers)
			}

			one.DetachFromCluster(context.Background(), ot, tt.one)
			if got, wantLeft := ot.OperatorConsumers(tt.peer), []string{tt.peer.ConnectionID}; !reflect.DeepEqual(got, wantLeft) {
				t.Fatalf("consumers after one connection left = %v, want %v", got, wantLeft)
			}
		})
	}
}

// TestOverlappingAliasLocksDoNotDeadlock: contexts lock different, overlapping
// sets of cluster keys. Taking them in one global order is what keeps two
// such contexts from each holding the lock the other waits on.
func TestOverlappingAliasLocksDoNotDeadlock(t *testing.T) {
	ot := NewOperatorTracker(false)
	serverID := core.Uuid(uuid.Must(uuid.NewV4()))
	idOf := func(id core.Uuid) *core.Uuid { return &id }
	contexts := []K8sContext{
		{ID: "id-and-a", Server: "https://a.example.invalid", KubernetesServerID: idOf(serverID)},
		{ID: "id-and-b", Server: "https://b.example.invalid", KubernetesServerID: idOf(serverID)},
		{ID: "a-only", Server: "https://a.example.invalid"},
		{ID: "b-only", Server: "https://b.example.invalid"},
		{ID: "id-only", KubernetesServerID: idOf(serverID)},
	}

	var inFlight, maxInFlight int
	var mu sync.Mutex
	done := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				k8sctx := contexts[(i+j)%len(contexts)]
				unlock := ot.lockOperatorCluster(k8sctx)
				if k8sctx.KubernetesServerID != nil {
					mu.Lock()
					inFlight++
					if inFlight > maxInFlight {
						maxInFlight = inFlight
					}
					mu.Unlock()
					mu.Lock()
					inFlight--
					mu.Unlock()
				}
				unlock()
			}
		}(i)
	}
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("locking overlapping cluster key sets deadlocked")
	}
	if maxInFlight > 1 {
		t.Fatalf("%d holders of the server ID's lock overlapped, want them serialized", maxInFlight)
	}
}

// panickingOperator is a handler whose Helm uninstall panics, as a fault deep
// in a chart action can.
type panickingOperator struct{ clusterOperator }

func (o *panickingOperator) Undeploy() error { panic("helm uninstall faulted") }

// TestPanickingHelmActionReleasesTheClusterLock: the cluster Helm lock is
// scoped to the Helm call alone, so a call that panics must still release it.
// Otherwise every later connection to that cluster blocks forever on connect,
// holding its own controllerLock and lifecycleMu.
func TestPanickingHelmActionReleasesTheClusterLock(t *testing.T) {
	ot := NewOperatorTracker(false)
	cluster := newFakeCluster()
	serverID := core.Uuid(uuid.Must(uuid.NewV4()))
	faulty, faultyCtx := operatorModeConsumer(t, cluster), connectionTo(serverID, "faulty")
	faulty.ctxControllerHandlers[MesheryOperator] = &panickingOperator{clusterOperator{cluster: cluster}}

	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("the faulting uninstall did not panic")
			}
		}()
		_ = faulty.SetOperatorDeployment(ot, faultyCtx, false)
	}()

	next, nextCtx := operatorModeConsumer(t, cluster), connectionTo(serverID, "next")
	done := make(chan struct{})
	go func() {
		next.DeployUndeployedOperators(ot, nextCtx)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a panicking Helm action left the cluster lock held; the next connection never got to install")
	}
	if _, installs, _, _ := cluster.snapshot(); installs != 1 {
		t.Fatalf("next connection ran %d installs, want 1", installs)
	}
}

func TestReleaseOperatorClaimOnRefresh_ScopedByClusterKey(t *testing.T) {
	idA := core.Uuid(uuid.Must(uuid.NewV4()))
	idB := core.Uuid(uuid.Must(uuid.NewV4()))
	oldURL, newURL := "https://old.example.com:6443", "https://new.example.com:6443"

	tests := []struct {
		name          string
		newCtx        K8sContext
		wantOnPrevURL []string
		wantOnPrevID  []string
	}{
		{"moves to a different cluster", K8sContext{Server: newURL, KubernetesServerID: &idB}, []string{}, []string{}},
		{"credential rotation, same cluster", K8sContext{Server: oldURL, KubernetesServerID: &idA}, []string{"refreshed"}, []string{"refreshed"}},
		{"same cluster, other address", K8sContext{Server: newURL, KubernetesServerID: &idA}, []string{}, []string{"refreshed"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ot := NewOperatorTracker(false)
			oldCtx := K8sContext{ID: "ctx-1", ConnectionID: "refreshed", Server: oldURL, KubernetesServerID: &idA}
			ot.claimOperator(oldCtx)
			ot.ReleaseOperatorClaimOnRefresh(oldCtx, tt.newCtx)

			urlOnly := K8sContext{ID: "probe-url", Server: oldURL}
			idOnly := K8sContext{ID: "probe-id", KubernetesServerID: &idA}
			if got := ot.OperatorConsumers(urlOnly); !reflect.DeepEqual(got, tt.wantOnPrevURL) {
				t.Fatalf("consumers under the old server URL = %v, want %v", got, tt.wantOnPrevURL)
			}
			if got := ot.OperatorConsumers(idOnly); !reflect.DeepEqual(got, tt.wantOnPrevID) {
				t.Fatalf("consumers under the old server ID = %v, want %v", got, tt.wantOnPrevID)
			}
		})
	}
}

func TestClaimOperator_LateClaimAfterRefresh(t *testing.T) {
	idA := core.Uuid(uuid.Must(uuid.NewV4()))
	idB := core.Uuid(uuid.Must(uuid.NewV4()))
	oldURL, newURL := "https://old.example.com:6443", "https://new.example.com:6443"
	oldCtx := K8sContext{ID: "ctx-1", ConnectionID: "refreshed", Server: oldURL, KubernetesServerID: &idA}

	t.Run("claim outside the refreshed set is ignored", func(t *testing.T) {
		newCtx := K8sContext{ID: "ctx-1", ConnectionID: "refreshed", Server: newURL, KubernetesServerID: &idB}
		ot := NewOperatorTracker(false)
		ot.claimOperator(oldCtx)
		ot.ReleaseOperatorClaimOnRefresh(oldCtx, newCtx)
		ot.claimOperator(oldCtx) // late claim from a stale snapshot
		if got := ot.OperatorConsumers(oldCtx); len(got) != 0 {
			t.Fatalf("late claim re-added the previous cluster: %v", got)
		}
	})

	t.Run("claim for a key the refreshed context still reaches is allowed", func(t *testing.T) {
		newCtx := K8sContext{ID: "ctx-1", ConnectionID: "refreshed", Server: newURL, KubernetesServerID: &idA}
		ot := NewOperatorTracker(false)
		ot.claimOperator(oldCtx)
		ot.ReleaseOperatorClaimOnRefresh(oldCtx, newCtx)
		ot.claimOperator(oldCtx)
		if got := ot.OperatorConsumers(K8sContext{ID: "probe-url", Server: oldURL}); len(got) != 0 {
			t.Fatalf("stale URL key was re-claimed: %v", got)
		}
		if got := ot.OperatorConsumers(K8sContext{ID: "probe-id", KubernetesServerID: &idA}); !reflect.DeepEqual(got, []string{"refreshed"}) {
			t.Fatalf("shared server ID key lost its claim: %v", got)
		}
	})

	t.Run("cross-server refresh without ID blocks stale snapshot", func(t *testing.T) {
		newCtx := K8sContext{ID: "ctx-1", ConnectionID: "refreshed", Server: newURL}
		ot := NewOperatorTracker(false)
		ot.claimOperator(oldCtx)
		ot.ReleaseOperatorClaimOnRefresh(oldCtx, newCtx)
		ot.claimOperator(oldCtx)
		if got := ot.OperatorConsumers(K8sContext{ID: "probe-url", Server: oldURL}); len(got) != 0 {
			t.Fatalf("stale URL key was re-claimed: %v", got)
		}
		if got := ot.OperatorConsumers(K8sContext{ID: "probe-id", KubernetesServerID: &idA}); len(got) != 0 {
			t.Fatalf("stale server ID key was re-claimed: %v", got)
		}
	})

	t.Run("uninstall style release keeps the guard, detach clears it", func(t *testing.T) {
		newCtx := K8sContext{ID: "ctx-1", ConnectionID: "refreshed", Server: newURL, KubernetesServerID: &idB}
		ot := NewOperatorTracker(false)
		ot.claimOperator(oldCtx)
		ot.ReleaseOperatorClaimOnRefresh(oldCtx, newCtx)
		ot.releaseOperatorClaim(newCtx)
		ot.claimOperator(oldCtx)
		if got := ot.OperatorConsumers(oldCtx); len(got) != 0 {
			t.Fatalf("a scoped release cleared the guard: %v", got)
		}
		ot.forgetDeparted(newCtx)
		ot.claimOperator(oldCtx)
		if got := ot.OperatorConsumers(oldCtx); !reflect.DeepEqual(got, []string{"refreshed"}) {
			t.Fatalf("claim after detach = %v, want [refreshed]", got)
		}
	})
}

func TestClaimOperator_ServerIDLearnedAfterRefreshIsClaimable(t *testing.T) {
	id := core.Uuid(uuid.Must(uuid.NewV4()))
	const url = "https://a.example.com:6443"
	noID := K8sContext{ID: "ctx-1", ConnectionID: "refreshed", Server: url}
	withID := K8sContext{ID: "ctx-1", ConnectionID: "refreshed", Server: url, KubernetesServerID: &id}

	ot := NewOperatorTracker(false)
	ot.claimOperator(noID)
	ot.ReleaseOperatorClaimOnRefresh(noID, noID) // credential rotation before the ID is known
	ot.claimOperator(withID)                     // discovery later learns the ID
	if got := ot.OperatorConsumers(K8sContext{ID: "probe-id", KubernetesServerID: &id}); !reflect.DeepEqual(got, []string{"refreshed"}) {
		t.Fatalf("claim under the learned server ID = %v, want [refreshed]", got)
	}
}

func TestClaimOperator_RefreshBackToOriginalCluster(t *testing.T) {
	idA := core.Uuid(uuid.Must(uuid.NewV4()))
	idB := core.Uuid(uuid.Must(uuid.NewV4()))
	urlA, urlB := "https://a.example.com:6443", "https://b.example.com:6443"
	ctxA := K8sContext{ID: "ctx-1", ConnectionID: "refreshed", Server: urlA, KubernetesServerID: &idA}
	ctxB := K8sContext{ID: "ctx-1", ConnectionID: "refreshed", Server: urlB, KubernetesServerID: &idB}

	ot := NewOperatorTracker(false)
	ot.claimOperator(ctxA)
	ot.ReleaseOperatorClaimOnRefresh(ctxA, ctxB) // A to B
	ot.ReleaseOperatorClaimOnRefresh(ctxB, ctxA) // B back to A
	ot.claimOperator(ctxA)
	if got := ot.OperatorConsumers(K8sContext{ID: "probe-a", Server: urlA}); !reflect.DeepEqual(got, []string{"refreshed"}) {
		t.Fatalf("claim after refresh back to original cluster = %v, want [refreshed]", got)
	}
}

func TestClaimOperator_RefreshToContextWithoutIDCanReclaim(t *testing.T) {
	id := core.Uuid(uuid.Must(uuid.NewV4()))
	const url = "https://a.example.com:6443"
	withID := K8sContext{ID: "ctx-1", ConnectionID: "refreshed", Server: url, KubernetesServerID: &id}
	noID := K8sContext{ID: "ctx-1", ConnectionID: "refreshed", Server: url}

	ot := NewOperatorTracker(false)
	ot.claimOperator(withID)

	ot.ReleaseOperatorClaimOnRefresh(withID, noID) // credentials reloaded from a row without the ID

	// Assert claim remains immediately after ID-less refresh
	if got := ot.OperatorConsumers(K8sContext{ID: "probe-id", KubernetesServerID: &id}); !reflect.DeepEqual(got, []string{"refreshed"}) {
		t.Fatalf("server-ID claim lost immediately after same-URL refresh without ID = %v, want [refreshed]", got)
	}

	// Remove the retained consumer entry without clearing the departed block to
	// verify that ReleaseOperatorClaimOnRefresh handles this correctly.
	ot.mx.Lock()
	if c, ok := ot.clustersByKey["kubernetes-server-id:"+id.String()]; ok {
		delete(c.consumers, "refreshed")
	}
	ot.mx.Unlock()

	ot.ReleaseOperatorClaimOnRefresh(noID, withID) // discovery lifts the departed block when it learns the ID again
	ot.claimOperator(withID)                       // discovery learns the ID again

	// Assert claim restored after rediscovery
	if got := ot.OperatorConsumers(K8sContext{ID: "probe-id", KubernetesServerID: &id}); !reflect.DeepEqual(got, []string{"refreshed"}) {
		t.Fatalf("server-ID claim lost after rediscovery = %v, want [refreshed]", got)
	}

	ot.claimOperator(withID) // ensure the entry is recreated if needed
	if got := ot.OperatorConsumers(K8sContext{ID: "probe-id", KubernetesServerID: &id}); !reflect.DeepEqual(got, []string{"refreshed"}) {
		t.Fatalf("claim under the re-learned server ID = %v, want [refreshed]", got)
	}
}

func TestClaimOperator_TwoStepRefreshBlocksOldID(t *testing.T) {
	idA := core.Uuid(uuid.Must(uuid.NewV4()))
	idB := core.Uuid(uuid.Must(uuid.NewV4()))
	const urlA, urlB = "https://a.example.com:6443", "https://b.example.com:6443"

	ctxA := K8sContext{ID: "ctx-1", ConnectionID: "refreshed", Server: urlA, KubernetesServerID: &idA}
	ctxNoID := K8sContext{ID: "ctx-1", ConnectionID: "refreshed", Server: urlA}
	ctxB := K8sContext{ID: "ctx-1", ConnectionID: "refreshed", Server: urlB, KubernetesServerID: &idB}

	ot := NewOperatorTracker(false)
	ot.claimOperator(ctxA)

	// Step 1: Refresh to same URL without ID (e.g., credentials reloaded from row without ID)
	ot.ReleaseOperatorClaimOnRefresh(ctxA, ctxNoID)

	// Step 2: Refresh to different URL with different ID
	ot.ReleaseOperatorClaimOnRefresh(ctxNoID, ctxB)

	// Late install with old ID should be blocked
	ot.claimOperator(ctxA)
	if got := ot.OperatorConsumers(K8sContext{ID: "probe-id", KubernetesServerID: &idA}); len(got) != 0 {
		t.Fatalf("stale server-ID claim was restored after two-step refresh: %v", got)
	}
}

func TestUninstallOperator_ReleasesRetainedServerIDClaimAfterRefreshWithoutID(t *testing.T) {
	idA := core.Uuid(uuid.Must(uuid.NewV4()))
	const urlA, urlPeer = "https://a.example.com:6443", "https://peer.example.com:6443"

	ctxA := K8sContext{ID: "ctx-1", ConnectionID: "refreshed", Server: urlA, KubernetesServerID: &idA}
	ctxNoID := K8sContext{ID: "ctx-1", ConnectionID: "refreshed", Server: urlA}
	peerCtx := K8sContext{ID: "ctx-peer", ConnectionID: "peer", Server: urlPeer, KubernetesServerID: &idA}

	ot := NewOperatorTracker(false)
	cluster := newFakeCluster()
	mch := operatorModeConsumer(t, cluster)
	peer := operatorModeConsumer(t, cluster)

	mch.DeployUndeployedOperators(ot, ctxA)
	peer.DeployUndeployedOperators(ot, peerCtx)

	ot.ReleaseOperatorClaimOnRefresh(ctxA, ctxNoID)

	if err := mch.SetOperatorDeployment(ot, ctxNoID, false); err != nil {
		t.Fatalf("explicit undeploy failed: %v", err)
	}

	if got, want := ot.OperatorConsumers(K8sContext{ID: "probe-id", KubernetesServerID: &idA}), []string{"peer"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("consumers under server ID after uninstall = %v, want %v", got, want)
	}
	if got := ot.otherOperatorConsumers(peerCtx); len(got) != 0 {
		t.Fatalf("otherOperatorConsumers for peer = %v, want empty", got)
	}

	// Uninstall must keep the departed server-ID guard intact against late pre-refresh claims.
	ot.claimOperator(ctxA)
	if got, want := ot.OperatorConsumers(K8sContext{ID: "probe-id", KubernetesServerID: &idA}), []string{"peer"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("late claim restored server-ID consumer after uninstall = %v, want %v", got, want)
	}
}
