package kubernetes

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/internal/sql"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/controllers"
	"github.com/meshery/meshkit/models/events"
	mkkube "github.com/meshery/meshkit/utils/kubernetes"
	"github.com/meshery/schemas/models/core"
	k8sclient "k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

// buildCtx returns a context that GenerateClientSetAction can turn into a
// clientset without contacting a cluster.
func buildCtx(connID, server, token string, clusterID core.Uuid) models.K8sContext {
	return models.K8sContext{
		ID:                 "ctx-" + connID,
		Name:               "ctx-" + connID,
		ConnectionID:       connID,
		Server:             server,
		KubernetesServerID: &clusterID,
		Cluster: sql.Map{
			"name":    "cluster",
			"cluster": map[string]interface{}{"server": server},
		},
		Auth: sql.Map{
			"name": "user",
			"user": map[string]interface{}{"token": token},
		},
	}
}

// seedClaim records ctx's connection as an operator consumer through the same
// public path the connect setup pass uses.
func seedClaim(log logger.Handler, ot *models.OperatorTracker, ctx models.K8sContext) {
	models.NewMesheryControllersHelper(log, controllers.OperatorDeploymentConfig{}, nil, nil, nil, nil).
		SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeOperator).
		DeployUndeployedOperators(ot, ctx)
}

func TestRefreshK8sContext_ClaimFollowsClusterKeys(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}
	oldID := core.Uuid(uuid.Must(uuid.NewV4()))
	newID := core.Uuid(uuid.Must(uuid.NewV4()))
	const oldURL = "https://old.example.invalid:6443"
	cases := []struct {
		name      string
		next      models.K8sContext
		wantByURL []string // probe that knows only the old server URL
		wantByID  []string // probe that knows only the old server ID
	}{
		{"moves to a different cluster",
			buildCtx("refreshed", "https://new.example.invalid:6443", "t2", newID),
			[]string{}, []string{"other"}},
		{"rotates credentials on the same cluster",
			buildCtx("refreshed", oldURL, "t2", oldID),
			[]string{"refreshed"}, []string{"other", "refreshed"}},
		{"same cluster through another address",
			buildCtx("refreshed", "https://node.example.invalid:6443", "t2", oldID),
			[]string{}, []string{"other", "refreshed"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ot := models.NewOperatorTracker(false)
			prev := buildCtx("refreshed", oldURL, "t1", oldID)
			seedClaim(log, ot, prev)
			seedClaim(log, ot, buildCtx("other", "https://lb.example.invalid:6443", "t3", oldID))
			m := &MachineCtx{K8sContext: prev, OperatorTracker: ot, log: log}
			changed, err := m.RefreshK8sContext(tc.next, events.NewEvent(), log)
			if err != nil {
				t.Fatalf("RefreshK8sContext: %v", err)
			}
			if !changed {
				t.Fatal("expected the refresh to report a change")
			}
			if m.K8sContext.Server != tc.next.Server {
				t.Fatalf("machine context server = %q, want %q", m.K8sContext.Server, tc.next.Server)
			}
			byURL := models.K8sContext{ID: "probe-url", Server: oldURL}
			if got := ot.OperatorConsumers(byURL); !reflect.DeepEqual(got, tc.wantByURL) {
				t.Fatalf("consumers under the old server URL = %v, want %v", got, tc.wantByURL)
			}
			byID := models.K8sContext{ID: "probe-id", KubernetesServerID: &oldID}
			if got := ot.OperatorConsumers(byID); !reflect.DeepEqual(got, tc.wantByID) {
				t.Fatalf("consumers under the old server ID = %v, want %v", got, tc.wantByID)
			}
		})
	}
}

func TestRefreshK8sContext_FailedRefreshKeepsClaim(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}
	oldID := core.Uuid(uuid.Must(uuid.NewV4()))
	const oldURL = "https://old.example.invalid:6443"
	ot := models.NewOperatorTracker(false)
	prev := buildCtx("refreshed", oldURL, "t1", oldID)
	seedClaim(log, ot, prev)
	// No cluster or auth material, so the clientset cannot be built.
	bad := models.K8sContext{ID: prev.ID, ConnectionID: "refreshed", Server: "https://new.example.invalid:6443"}
	m := &MachineCtx{K8sContext: prev, OperatorTracker: ot, log: log}
	if _, err := m.RefreshK8sContext(bad, events.NewEvent(), log); err == nil {
		t.Fatal("expected an error for a context that cannot build a clientset")
	}
	byURL := models.K8sContext{ID: "probe-url", Server: oldURL}
	if got := ot.OperatorConsumers(byURL); !reflect.DeepEqual(got, []string{"refreshed"}) {
		t.Fatalf("a failed refresh dropped the claim: consumers = %v", got)
	}
}

func TestRefreshK8sContext_FailedRefreshLeavesGuardUntouched(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}
	idA := core.Uuid(uuid.Must(uuid.NewV4()))
	idB := core.Uuid(uuid.Must(uuid.NewV4()))
	const urlA, urlB = "https://a.example.invalid:6443", "https://b.example.invalid:6443"

	ot := models.NewOperatorTracker(false)
	ctxA := buildCtx("refreshed", urlA, "t1", idA)
	ctxB := buildCtx("refreshed", urlB, "t2", idB)
	seedClaim(log, ot, ctxA)
	m := &MachineCtx{K8sContext: ctxA, OperatorTracker: ot, log: log}
	if _, err := m.RefreshK8sContext(ctxB, events.NewEvent(), log); err != nil {
		t.Fatal(err)
	}
	bad := models.K8sContext{ID: ctxB.ID, ConnectionID: "refreshed", Server: "https://bad.example.invalid:6443"}
	if _, err := m.RefreshK8sContext(bad, events.NewEvent(), log); err == nil {
		t.Fatal("expected the refresh to fail")
	}

	seedClaim(log, ot, ctxA) // late claim for the cluster it left
	if got := ot.OperatorConsumers(models.K8sContext{ID: "probe-a", Server: urlA}); len(got) != 0 {
		t.Fatalf("late claim for the previous cluster was accepted: %v", got)
	}
	seedClaim(log, ot, ctxB)
	if got := ot.OperatorConsumers(models.K8sContext{ID: "probe-b", Server: urlB}); !reflect.DeepEqual(got, []string{"refreshed"}) {
		t.Fatalf("claim on the current cluster = %v, want [refreshed]", got)
	}
}

func TestRefreshK8sContext_ServerIDSyncStaysClaimable(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}
	id := core.Uuid(uuid.Must(uuid.NewV4()))
	const url = "https://a.example.invalid:6443"

	noID := func(token string) models.K8sContext {
		c := buildCtx("refreshed", url, token, id)
		c.KubernetesServerID = nil
		return c
	}
	ot := models.NewOperatorTracker(false)
	seedClaim(log, ot, noID("t1"))
	m := &MachineCtx{K8sContext: noID("t1"), OperatorTracker: ot, log: log}
	if _, err := m.RefreshK8sContext(noID("t2"), events.NewEvent(), log); err != nil {
		t.Fatal(err)
	}
	filled := buildCtx("refreshed", url, "t2", id)
	if changed, err := m.RefreshK8sContext(filled, events.NewEvent(), log); err != nil || !changed {
		t.Fatalf("server ID sync: changed=%v err=%v", changed, err)
	}
	seedClaim(log, ot, filled)
	if got := ot.OperatorConsumers(models.K8sContext{ID: "probe-id", KubernetesServerID: &id}); !reflect.DeepEqual(got, []string{"refreshed"}) {
		t.Fatalf("claim under the discovered server ID = %v, want [refreshed]", got)
	}
}

func TestRefreshK8sContext_ReturningServerIDSyncLiftsDepartedBlock(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}
	idA := core.Uuid(uuid.Must(uuid.NewV4()))
	idB := core.Uuid(uuid.Must(uuid.NewV4()))
	const urlA, urlB = "https://a.example.invalid:6443", "https://b.example.invalid:6443"

	ctxA := buildCtx("refreshed", urlA, "t1", idA)
	ctxB := buildCtx("refreshed", urlB, "t2", idB)
	ctxANoID := buildCtx("refreshed", urlA, "t1", idA)
	ctxANoID.KubernetesServerID = nil

	ot := models.NewOperatorTracker(false)
	seedClaim(log, ot, ctxA)
	m := &MachineCtx{K8sContext: ctxA, OperatorTracker: ot, log: log}
	if _, err := m.RefreshK8sContext(ctxB, events.NewEvent(), log); err != nil {
		t.Fatal(err)
	}
	if _, err := m.RefreshK8sContext(ctxANoID, events.NewEvent(), log); err != nil {
		t.Fatal(err)
	}
	if changed, err := m.RefreshK8sContext(ctxA, events.NewEvent(), log); err != nil || !changed {
		t.Fatalf("server ID sync: changed=%v err=%v", changed, err)
	}
	seedClaim(log, ot, m.K8sContextSnapshot())
	if got := ot.OperatorConsumers(models.K8sContext{ID: "probe-id", KubernetesServerID: &idA}); !reflect.DeepEqual(got, []string{"refreshed"}) {
		t.Fatalf("claim after returning server ID sync = %v, want [refreshed]", got)
	}
}

func TestDiscoverAction_ReturningServerIDLiftsDepartedBlock(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}
	idA := core.Uuid(uuid.Must(uuid.NewV4()))
	idB := core.Uuid(uuid.Must(uuid.NewV4()))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/namespaces/kube-system":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"metadata": map[string]string{"uid": idA.String()},
			})
		case "/version":
			_ = json.NewEncoder(w).Encode(map[string]string{
				"major":      "1",
				"minor":      "30",
				"gitVersion": "v1.30.0",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	clientset, err := k8sclient.NewForConfig(&rest.Config{Host: server.URL})
	if err != nil {
		t.Fatal(err)
	}

	ctxA := buildCtx("refreshed", server.URL, "t1", idA)
	ctxB := buildCtx("refreshed", "https://b.example.invalid:6443", "t2", idB)
	ctxANoID := buildCtx("refreshed", server.URL, "t1", idA)
	ctxANoID.KubernetesServerID = nil

	ot := models.NewOperatorTracker(false)
	seedClaim(log, ot, ctxA)
	m := &MachineCtx{K8sContext: ctxA, OperatorTracker: ot, log: log, lastKnownServerID: &idA}
	if _, err := m.RefreshK8sContext(ctxB, events.NewEvent(), log); err != nil {
		t.Fatal(err)
	}
	if _, err := m.RefreshK8sContext(ctxANoID, events.NewEvent(), log); err != nil {
		t.Fatal(err)
	}
	m.clientset = &mkkube.Client{KubeClient: clientset}

	ctx := context.WithValue(context.Background(), models.ProviderCtxKey, &mockProviderForDiscoverTest{})
	ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")
	if _, _, err := (&DiscoverAction{}).Execute(ctx, m, nil); err != nil {
		t.Fatalf("DiscoverAction.Execute: %v", err)
	}
	seedClaim(log, ot, m.K8sContextSnapshot())
	if got := ot.OperatorConsumers(models.K8sContext{ID: "probe-id", KubernetesServerID: &idA}); !reflect.DeepEqual(got, []string{"refreshed"}) {
		t.Fatalf("claim after DiscoverAction = %v, want [refreshed]", got)
	}
}

func TestDiscoverAction_RejectedSaveChangesNothing(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}
	id := core.Uuid(uuid.Must(uuid.NewV4()))
	newID := core.Uuid(uuid.Must(uuid.NewV4()))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/namespaces/kube-system":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"metadata": map[string]string{"uid": newID.String()},
			})
		case "/version":
			_ = json.NewEncoder(w).Encode(map[string]string{
				"major":      "1",
				"minor":      "30",
				"gitVersion": "v1.30.1",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	clientset, err := k8sclient.NewForConfig(&rest.Config{Host: server.URL})
	if err != nil {
		t.Fatal(err)
	}

	ctx := buildCtx("refreshed", server.URL, "t1", id)
	ot := models.NewOperatorTracker(false)
	seedClaim(log, ot, ctx)
	m := &MachineCtx{K8sContext: ctx, OperatorTracker: ot, log: log, lastKnownServerID: &id}
	m.clientset = &mkkube.Client{KubeClient: clientset}

	// Use a provider that rejects the save
	providerCtx := context.WithValue(context.Background(), models.ProviderCtxKey, &rejectingSaveProvider{})
	providerCtx = context.WithValue(providerCtx, models.TokenCtxKey, "test-token")

	_, _, err = (&DiscoverAction{}).Execute(providerCtx, m, nil)
	if err == nil {
		t.Fatal("expected DiscoverAction to return an error when save is rejected")
	}

	// Verify the in-memory context is unchanged
	if m.K8sContext.KubernetesServerID == nil || *m.K8sContext.KubernetesServerID != id {
		t.Fatalf("in-memory server ID changed after rejected save: got %v, want %v", m.K8sContext.KubernetesServerID, id)
	}
	if m.K8sContext.Version != "" {
		t.Fatalf("in-memory version changed after rejected save: got %q, want empty", m.K8sContext.Version)
	}
	if m.lastKnownServerID == nil || *m.lastKnownServerID != id {
		t.Fatalf("lastKnownServerID changed after rejected save: got %v, want %v", m.lastKnownServerID, id)
	}

	// Verify the claim is unchanged
	if got := ot.OperatorConsumers(models.K8sContext{ID: "probe-id", KubernetesServerID: &id}); !reflect.DeepEqual(got, []string{"refreshed"}) {
		t.Fatalf("claim changed after rejected save: %v, want [refreshed]", got)
	}
	if got := ot.OperatorConsumers(models.K8sContext{ID: "probe-new", KubernetesServerID: &newID}); len(got) != 0 {
		t.Fatalf("claim created for new ID after rejected save: %v, want empty", got)
	}
}

func TestDiscoverAction_RefreshDuringSaveAppliesNothing(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}
	idA := core.Uuid(uuid.Must(uuid.NewV4()))
	idB := core.Uuid(uuid.Must(uuid.NewV4()))
	serverA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/namespaces/kube-system":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"metadata": map[string]string{"uid": idA.String()},
			})
		case "/version":
			_ = json.NewEncoder(w).Encode(map[string]string{
				"major":      "1",
				"minor":      "30",
				"gitVersion": "v1.30.0",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer serverA.Close()

	clientsetA, err := k8sclient.NewForConfig(&rest.Config{Host: serverA.URL})
	if err != nil {
		t.Fatal(err)
	}

	ctxA := buildCtx("refreshed", serverA.URL, "t1", idA)
	ctxB := buildCtx("refreshed", "https://b.example.invalid:6443", "t2", idB)

	ot := models.NewOperatorTracker(false)
	seedClaim(log, ot, ctxA)
	m := &MachineCtx{K8sContext: ctxA, OperatorTracker: ot, log: log, lastKnownServerID: &idA}
	m.clientset = &mkkube.Client{KubeClient: clientsetA}

	// Provider that triggers a refresh during the save
	refreshingProvider := &refreshDuringSaveProvider{
		machine: m,
		newCtx:  ctxB,
		log:     log,
		ot:      ot,
	}
	ctx := context.WithValue(context.Background(), models.ProviderCtxKey, refreshingProvider)
	ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")

	_, _, err = (&DiscoverAction{}).Execute(ctx, m, nil)
	if err != nil {
		t.Fatalf("DiscoverAction.Execute: %v", err)
	}

	// The refresh should have won: the machine context should be ctxB
	if m.K8sContext.Server != ctxB.Server {
		t.Fatalf("machine context server = %q, want %q (refresh should have won)", m.K8sContext.Server, ctxB.Server)
	}
	// The discovery result should have been discarded: server ID should be idB, not idA
	if m.K8sContext.KubernetesServerID == nil || *m.K8sContext.KubernetesServerID != idB {
		t.Fatalf("machine context server ID = %v, want %v (stale discovery should have been discarded)", m.K8sContext.KubernetesServerID, idB)
	}
	// Claim should be under the refreshed context's keys
	if got := ot.OperatorConsumers(models.K8sContext{ID: "probe-b", KubernetesServerID: &idB}); !reflect.DeepEqual(got, []string{"refreshed"}) {
		t.Fatalf("claim after refresh during save = %v, want [refreshed]", got)
	}
	if got := ot.OperatorConsumers(models.K8sContext{ID: "probe-a", KubernetesServerID: &idA}); len(got) != 0 {
		t.Fatalf("stale discovery result applied claim: %v, want empty", got)
	}
}

func TestRefreshK8sContext_ClusterMoveStopsMeshSyncHandler(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}
	idA := core.Uuid(uuid.Must(uuid.NewV4()))
	idB := core.Uuid(uuid.Must(uuid.NewV4()))
	const urlA, urlB = "https://a.example.invalid:6443", "https://b.example.invalid:6443"

	ctxA := buildCtx("refreshed", urlA, "t1", idA)
	ctxB := buildCtx("refreshed", urlB, "t2", idB)

	ot := models.NewOperatorTracker(false)
	seedClaim(log, ot, ctxA)

	var stopCount int
	m := &MachineCtx{
		K8sContext:        ctxA,
		OperatorTracker:   ot,
		log:               log,
		lastKnownServerID: &idA,
		stopMeshSyncFn: func(_ context.Context, connID string) {
			stopCount++
			if connID != ctxA.ID {
				t.Errorf("stopMeshSyncFn called with connection ID %q, want %q", connID, ctxA.ID)
			}
		},
	}

	// Refresh to a different cluster (different Server)
	if _, err := m.RefreshK8sContext(ctxB, events.NewEvent(), log); err != nil {
		t.Fatal(err)
	}

	if stopCount != 1 {
		t.Fatalf("RefreshK8sContext called stopMeshSyncFn %d times for a cluster move, want 1", stopCount)
	}
}

func TestRefreshK8sContext_ServerIDChangeStopsMeshSyncHandler(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}
	idA := core.Uuid(uuid.Must(uuid.NewV4()))
	idB := core.Uuid(uuid.Must(uuid.NewV4()))
	const url = "https://a.example.invalid:6443"

	ctxWithA := buildCtx("refreshed", url, "t1", idA)
	ctxWithB := buildCtx("refreshed", url, "t2", idB)

	ot := models.NewOperatorTracker(false)
	seedClaim(log, ot, ctxWithA)

	var stopCount int
	m := &MachineCtx{
		K8sContext:        ctxWithA,
		OperatorTracker:   ot,
		log:               log,
		lastKnownServerID: &idA,
		stopMeshSyncFn: func(_ context.Context, connID string) {
			stopCount++
			if connID != ctxWithA.ID {
				t.Errorf("stopMeshSyncFn called with connection ID %q, want %q", connID, ctxWithA.ID)
			}
		},
	}

	// Server ID sync that learns a different ID on the same URL
	if _, err := m.RefreshK8sContext(ctxWithB, events.NewEvent(), log); err != nil {
		t.Fatal(err)
	}

	if stopCount != 1 {
		t.Fatalf("RefreshK8sContext called stopMeshSyncFn %d times for a server ID change, want 1", stopCount)
	}
}

func TestRefreshK8sContext_CredentialRotationDoesNotStopMeshSyncHandler(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}
	id := core.Uuid(uuid.Must(uuid.NewV4()))
	const url = "https://a.example.invalid:6443"

	ctx1 := buildCtx("refreshed", url, "t1", id)
	ctx2 := buildCtx("refreshed", url, "t2", id) // same server, same ID, different token

	ot := models.NewOperatorTracker(false)
	seedClaim(log, ot, ctx1)

	var stopCount int
	m := &MachineCtx{
		K8sContext:        ctx1,
		OperatorTracker:   ot,
		log:               log,
		lastKnownServerID: &id,
		stopMeshSyncFn: func(_ context.Context, connID string) {
			stopCount++
			t.Errorf("stopMeshSyncFn called for credential rotation on the same cluster (connection ID %q)", connID)
		},
	}

	// Refresh with rotated credentials on the same cluster
	if _, err := m.RefreshK8sContext(ctx2, events.NewEvent(), log); err != nil {
		t.Fatal(err)
	}

	if stopCount != 0 {
		t.Fatalf("RefreshK8sContext called stopMeshSyncFn %d times for a credential rotation, want 0", stopCount)
	}
}

func TestRefreshK8sContext_LearningFirstIDDoesNotStopMeshSync(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}
	id := core.Uuid(uuid.Must(uuid.NewV4()))
	const url = "https://a.example.invalid:6443"

	noID := func(token string) models.K8sContext {
		c := buildCtx("refreshed", url, token, id)
		c.KubernetesServerID = nil
		return c
	}

	ot := models.NewOperatorTracker(false)
	seedClaim(log, ot, noID("t1"))

	var stopCount int
	m := &MachineCtx{
		K8sContext:      noID("t1"),
		OperatorTracker: ot,
		log:             log,
		stopMeshSyncFn: func(_ context.Context, connID string) {
			stopCount++
			t.Errorf("stopMeshSyncFn called when learning the first ID (connection ID %q)", connID)
		},
	}

	// Server ID sync fills in the first ID
	filled := buildCtx("refreshed", url, "t1", id)
	if changed, err := m.RefreshK8sContext(filled, events.NewEvent(), log); err != nil || !changed {
		t.Fatalf("server ID sync: changed=%v err=%v", changed, err)
	}

	if stopCount != 0 {
		t.Fatalf("RefreshK8sContext called stopMeshSyncFn %d times when learning the first ID, want 0", stopCount)
	}
	if m.lastKnownServerID == nil || *m.lastKnownServerID != id {
		t.Fatalf("lastKnownServerID = %v, want %v", m.lastKnownServerID, id)
	}
}

func TestRefreshK8sContext_PrePopulatedMachineSeedsLastKnownServerID(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}
	idA := core.Uuid(uuid.Must(uuid.NewV4()))
	idB := core.Uuid(uuid.Must(uuid.NewV4()))

	t.Run("same-URL refresh with new server ID stops MeshSync", func(t *testing.T) {
		const url = "https://a.example.invalid:6443"
		ctxA := buildCtx("refreshed", url, "t1", idA)
		ctxB := buildCtx("refreshed", url, "t2", idB)

		ot := models.NewOperatorTracker(false)
		seedClaim(log, ot, ctxA)

		var stopCount int
		m := &MachineCtx{
			K8sContext:      ctxA,
			OperatorTracker: ot,
			log:             log,
			stopMeshSyncFn: func(_ context.Context, connID string) {
				stopCount++
				if connID != ctxA.ID {
					t.Errorf("stopMeshSyncFn called with connection ID %q, want %q", connID, ctxA.ID)
				}
			},
		}

		if _, err := m.RefreshK8sContext(ctxB, events.NewEvent(), log); err != nil {
			t.Fatal(err)
		}
		if stopCount != 1 {
			t.Fatalf("stopCount = %d, want 1", stopCount)
		}
		if m.lastKnownServerID == nil || *m.lastKnownServerID != idB {
			t.Fatalf("lastKnownServerID = %v, want %v", m.lastKnownServerID, idB)
		}
	})

	t.Run("same-URL refresh with nil ID then discovery of new ID stops MeshSync", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/api/v1/namespaces/kube-system":
				_ = json.NewEncoder(w).Encode(map[string]interface{}{
					"metadata": map[string]string{"uid": idB.String()},
				})
			case "/version":
				_ = json.NewEncoder(w).Encode(map[string]string{
					"major":      "1",
					"minor":      "30",
					"gitVersion": "v1.30.0",
				})
			default:
				http.NotFound(w, r)
			}
		}))
		defer server.Close()

		ctxA := buildCtx("refreshed", server.URL, "t1", idA)
		ctxNil := buildCtx("refreshed", server.URL, "t2", idA)
		ctxNil.KubernetesServerID = nil

		ot := models.NewOperatorTracker(false)
		seedClaim(log, ot, ctxA)

		var stopCount int
		m := &MachineCtx{
			K8sContext:      ctxA,
			OperatorTracker: ot,
			log:             log,
			stopMeshSyncFn: func(_ context.Context, connID string) {
				stopCount++
				if connID != ctxA.ID {
					t.Errorf("stopMeshSyncFn called with connection ID %q, want %q", connID, ctxA.ID)
				}
			},
		}

		if _, err := m.RefreshK8sContext(ctxNil, events.NewEvent(), log); err != nil {
			t.Fatal(err)
		}
		if stopCount != 0 {
			t.Fatalf("stopCount after nil-ID refresh = %d, want 0", stopCount)
		}

		ctx := context.WithValue(context.Background(), models.ProviderCtxKey, &mockProviderForDiscoverTest{})
		ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")
		if _, _, err := (&DiscoverAction{}).Execute(ctx, m, nil); err != nil {
			t.Fatalf("DiscoverAction.Execute: %v", err)
		}
		if stopCount != 1 {
			t.Fatalf("stopCount after DiscoverAction = %d, want 1", stopCount)
		}
		if m.lastKnownServerID == nil || *m.lastKnownServerID != idB {
			t.Fatalf("lastKnownServerID = %v, want %v", m.lastKnownServerID, idB)
		}
	})
}

func TestDiscoverAction_LearningFirstIDDoesNotStopMeshSync(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}
	id := core.Uuid(uuid.Must(uuid.NewV4()))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/namespaces/kube-system":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"metadata": map[string]string{"uid": id.String()},
			})
		case "/version":
			_ = json.NewEncoder(w).Encode(map[string]string{
				"major":      "1",
				"minor":      "30",
				"gitVersion": "v1.30.0",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	clientset, err := k8sclient.NewForConfig(&rest.Config{Host: server.URL})
	if err != nil {
		t.Fatal(err)
	}

	ctxNoID := buildCtx("refreshed", server.URL, "t1", id)
	ctxNoID.KubernetesServerID = nil

	ot := models.NewOperatorTracker(false)
	seedClaim(log, ot, ctxNoID)

	var stopCount int
	m := &MachineCtx{
		K8sContext:      ctxNoID,
		OperatorTracker: ot,
		log:             log,
		stopMeshSyncFn: func(_ context.Context, connID string) {
			stopCount++
			t.Errorf("stopMeshSyncFn called when discovery learns the first ID (connection ID %q)", connID)
		},
	}
	m.clientset = &mkkube.Client{KubeClient: clientset}

	ctx := context.WithValue(context.Background(), models.ProviderCtxKey, &mockProviderForDiscoverTest{})
	ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")
	if _, _, err := (&DiscoverAction{}).Execute(ctx, m, nil); err != nil {
		t.Fatalf("DiscoverAction.Execute: %v", err)
	}

	if stopCount != 0 {
		t.Fatalf("DiscoverAction called stopMeshSyncFn %d times when learning the first ID, want 0", stopCount)
	}
	if m.lastKnownServerID == nil || *m.lastKnownServerID != id {
		t.Fatalf("lastKnownServerID = %v, want %v", m.lastKnownServerID, id)
	}
}

// rejectingSaveProvider rejects every SaveK8sContext call.
type rejectingSaveProvider struct {
	models.Provider
}

func (r *rejectingSaveProvider) SaveK8sContext(_ string, _ models.K8sContext, _ map[string]any) (connections.Connection, error) {
	return connections.Connection{}, errors.New("save rejected for test")
}

// refreshDuringSaveProvider simulates a refresh racing the save by calling
// RefreshK8sContext on the given machine during SaveK8sContext.
type refreshDuringSaveProvider struct {
	models.Provider
	machine *MachineCtx
	newCtx  models.K8sContext
	log     logger.Handler
	ot      *models.OperatorTracker
}

func (r *refreshDuringSaveProvider) SaveK8sContext(_ string, k8sContext models.K8sContext, _ map[string]any) (connections.Connection, error) {
	// Trigger the refresh during the save
	if _, err := r.machine.RefreshK8sContext(r.newCtx, events.NewEvent(), r.log); err != nil {
		return connections.Connection{}, err
	}
	// Seed the claim for the refreshed context
	seedClaim(r.log, r.ot, r.newCtx)
	// Save succeeds, but the stale check after it should discard the result
	return connections.Connection{ID: core.Uuid(uuid.Must(uuid.NewV4()))}, nil
}
