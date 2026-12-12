package kubernetes

import (
	"context"
	"encoding/json"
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
	m := &MachineCtx{K8sContext: ctxA, OperatorTracker: ot, log: log}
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
