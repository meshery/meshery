package resolver

import (
	"context"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/handlers"
	"github.com/meshery/meshery/server/internal/graphql/model"
	"github.com/meshery/meshery/server/internal/sql"
	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshery/server/machines/kubernetes"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/broker"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/utils/broadcast"
	mesherykube "github.com/meshery/meshkit/utils/kubernetes"
	"github.com/meshery/schemas/models/core"
)

// stubTestProvider implements models.Provider for testing context resolution.
type stubTestProvider struct {
	models.Provider
}

// TestGetProvider verifies defensive context extraction of models.Provider.
func TestGetProvider(t *testing.T) {
	t.Run("nil context returns ErrInvalidRequest", func(t *testing.T) {
		//nolint:staticcheck // intentional nil context to test the getProvider guard
		prov, err := getProvider(nil)
		if err == nil {
			t.Fatalf("expected error for nil context, got nil")
		}
		if prov != nil {
			t.Fatalf("expected nil provider, got %v", prov)
		}
		if code := meshkiterrors.GetCode(err); code != ErrResolverInvalidRequestCode {
			t.Fatalf("expected code %s, got %s", ErrResolverInvalidRequestCode, code)
		}
	})

	t.Run("context without provider key returns ErrInvalidRequest", func(t *testing.T) {
		prov, err := getProvider(context.Background())
		if err == nil {
			t.Fatalf("expected error for missing provider key, got nil")
		}
		if prov != nil {
			t.Fatalf("expected nil provider, got %v", prov)
		}
		if code := meshkiterrors.GetCode(err); code != ErrResolverInvalidRequestCode {
			t.Fatalf("expected code %s, got %s", ErrResolverInvalidRequestCode, code)
		}
	})

	t.Run("context with unexpected type returns ErrInvalidRequest", func(t *testing.T) {
		ctx := context.WithValue(context.Background(), models.ProviderCtxKey, "invalid-type")
		prov, err := getProvider(ctx)
		if err == nil {
			t.Fatalf("expected error for non-provider type, got nil")
		}
		if prov != nil {
			t.Fatalf("expected nil provider, got %v", prov)
		}
	})

	t.Run("context with valid provider returns provider successfully", func(t *testing.T) {
		expected := &stubTestProvider{}
		ctx := context.WithValue(context.Background(), models.ProviderCtxKey, expected)
		prov, err := getProvider(ctx)
		if err != nil {
			t.Fatalf("expected nil error, got %v", err)
		}
		if prov != expected {
			t.Fatalf("expected provider %v, got %v", expected, prov)
		}
	})
}

// TestMutationResolvers_NilGuards verifies that mutation resolvers guard against nil inputs
// and missing provider contexts without panicking.
func TestMutationResolvers_NilGuards(t *testing.T) {
	r := &Resolver{}
	mut := r.Mutation()
	ctx := context.Background()

	t.Run("ChangeOperatorStatus nil input returns ErrInvalidRequest", func(t *testing.T) {
		status, err := mut.ChangeOperatorStatus(ctx, nil)
		if err == nil {
			t.Fatalf("expected error for nil input, got nil")
		}
		if status != model.StatusUnknown {
			t.Fatalf("expected StatusUnknown, got %v", status)
		}
	})

	t.Run("ChangeOperatorStatus missing provider returns ErrInvalidRequest", func(t *testing.T) {
		status, err := mut.ChangeOperatorStatus(ctx, &model.OperatorStatusInput{
			TargetStatus: model.StatusEnabled,
			ContextID:    "ctx-1",
		})
		if err == nil {
			t.Fatalf("expected error for missing provider, got nil")
		}
		if status != model.StatusUnknown {
			t.Fatalf("expected StatusUnknown, got %v", status)
		}
	})

	t.Run("ChangeAdapterStatus nil input returns ErrInvalidRequest", func(t *testing.T) {
		status, err := mut.ChangeAdapterStatus(ctx, nil)
		if err == nil {
			t.Fatalf("expected error for nil input, got nil")
		}
		if status != model.StatusUnknown {
			t.Fatalf("expected StatusUnknown, got %v", status)
		}
	})

	t.Run("ChangeAdapterStatus missing provider returns ErrInvalidRequest", func(t *testing.T) {
		status, err := mut.ChangeAdapterStatus(ctx, &model.AdapterStatusInput{
			TargetStatus: model.StatusEnabled,
			Adapter:      "meshery-istio",
			TargetPort:   "10000",
		})
		if err == nil {
			t.Fatalf("expected error for missing provider, got nil")
		}
		if status != model.StatusUnknown {
			t.Fatalf("expected StatusUnknown, got %v", status)
		}
	})
}

// TestQueryResolvers_MissingProviderGuards verifies that all 14 query resolvers
// defensively reject contexts lacking ProviderCtxKey without crashing.
func TestQueryResolvers_MissingProviderGuards(t *testing.T) {
	r := &Resolver{}
	q := r.Query()
	ctx := context.Background()

	t.Run("ResyncCluster", func(t *testing.T) {
		status, err := q.ResyncCluster(ctx, nil, "ctx-1")
		if err == nil {
			t.Fatalf("expected error for missing provider, got nil")
		}
		if status != model.StatusUnknown {
			t.Fatalf("expected StatusUnknown, got %v", status)
		}
	})

	t.Run("GetAvailableAddons", func(t *testing.T) {
		res, err := q.GetAvailableAddons(ctx, nil)
		if err == nil || res != nil {
			t.Fatalf("expected error and nil result, got res=%v, err=%v", res, err)
		}
	})

	t.Run("GetControlPlanes", func(t *testing.T) {
		res, err := q.GetControlPlanes(ctx, nil)
		if err == nil || res != nil {
			t.Fatalf("expected error and nil result, got res=%v, err=%v", res, err)
		}
	})

	t.Run("GetDataPlanes", func(t *testing.T) {
		res, err := q.GetDataPlanes(ctx, nil)
		if err == nil || res != nil {
			t.Fatalf("expected error and nil result, got res=%v, err=%v", res, err)
		}
	})

	t.Run("GetAvailableNamespaces", func(t *testing.T) {
		res, err := q.GetAvailableNamespaces(ctx, []string{"cluster-1"})
		if err == nil || res != nil {
			t.Fatalf("expected error and nil result, got res=%v, err=%v", res, err)
		}
	})

	t.Run("GetPerfResult", func(t *testing.T) {
		res, err := q.GetPerfResult(ctx, "res-1")
		if err == nil || res != nil {
			t.Fatalf("expected error and nil result, got res=%v, err=%v", res, err)
		}
	})

	t.Run("FetchResults", func(t *testing.T) {
		res, err := q.FetchResults(ctx, model.PageFilter{}, "profile-1")
		if err == nil || res != nil {
			t.Fatalf("expected error and nil result, got res=%v, err=%v", res, err)
		}
	})

	t.Run("GetPerformanceProfiles", func(t *testing.T) {
		res, err := q.GetPerformanceProfiles(ctx, model.PageFilter{})
		if err == nil || res != nil {
			t.Fatalf("expected error and nil result, got res=%v, err=%v", res, err)
		}
	})

	t.Run("FetchAllResults", func(t *testing.T) {
		res, err := q.FetchAllResults(ctx, model.PageFilter{})
		if err == nil || res != nil {
			t.Fatalf("expected error and nil result, got res=%v, err=%v", res, err)
		}
	})

	t.Run("FetchPatterns", func(t *testing.T) {
		res, err := q.FetchPatterns(ctx, model.PageFilter{})
		if err == nil || res != nil {
			t.Fatalf("expected error and nil result, got res=%v, err=%v", res, err)
		}
	})

	t.Run("FetchPatternCatalogContent", func(t *testing.T) {
		res, err := q.FetchPatternCatalogContent(ctx, nil)
		if err == nil || res != nil {
			t.Fatalf("expected error and nil result, got res=%v, err=%v", res, err)
		}
	})

	t.Run("FetchFilterCatalogContent", func(t *testing.T) {
		res, err := q.FetchFilterCatalogContent(ctx, nil)
		if err == nil || res != nil {
			t.Fatalf("expected error and nil result, got res=%v, err=%v", res, err)
		}
	})

	t.Run("GetMeshModelSummary", func(t *testing.T) {
		res, err := q.GetMeshModelSummary(ctx, model.MeshModelSummarySelector{})
		if err == nil || res != nil {
			t.Fatalf("expected error and nil result, got res=%v, err=%v", res, err)
		}
	})

	t.Run("FetchTelemetryComponents", func(t *testing.T) {
		res, err := q.FetchTelemetryComponents(ctx, []string{"ctx-1"})
		if err == nil || res != nil {
			t.Fatalf("expected error and nil result, got res=%v, err=%v", res, err)
		}
	})
}

// TestResyncCluster_EdgeCases verifies edge-case parameter validation in resyncCluster.
func TestResyncCluster_EdgeCases(t *testing.T) {
	r := &Resolver{}
	prov := &stubTestProvider{}
	ctx := context.Background()
	// The ClearDb cases below run as an org admin on a remote provider, so
	// they pass the flush authorization gate and keep testing what they
	// always tested: cluster-context validation. Denied callers are covered
	// in meshsync_test.go.
	flushProv := &resyncAuthProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}}
	flushCtx := resyncCtxWithUser(resyncTestUser(t, `{"organizations":{"organizationsWithRoles":[{"roleNames":["organization admin"]}]}}`))

	t.Run("nil actions returns ErrInvalidRequest", func(t *testing.T) {
		status, err := r.resyncCluster(ctx, prov, nil, "ctx-1")
		if err == nil {
			t.Fatalf("expected error for nil actions, got nil")
		}
		if status != model.StatusUnknown {
			t.Fatalf("expected StatusUnknown, got %v", status)
		}
	})

	t.Run("ClearDb missing clusters in context returns ErrEmptyCurrentK8sContext", func(t *testing.T) {
		actions := &model.ReSyncActions{
			ClearDb: "true",
		}
		status, err := r.resyncCluster(flushCtx, flushProv, actions, "unmatched-id")
		if err == nil {
			t.Fatalf("expected error when context has no clusters, got nil")
		}
		if status != "" {
			t.Fatalf("expected empty status, got %v", status)
		}
		if code := meshkiterrors.GetCode(err); code != ErrEmptyCurrentK8sContextCode {
			t.Fatalf("expected code %s, got %s", ErrEmptyCurrentK8sContextCode, code)
		}
	})

	t.Run("nil provider returns ErrInvalidRequest", func(t *testing.T) {
		status, err := r.resyncCluster(ctx, nil, &model.ReSyncActions{}, "")
		if err == nil {
			t.Fatalf("expected error for nil provider, got nil")
		}
		if status != model.StatusUnknown {
			t.Fatalf("expected StatusUnknown, got %v", status)
		}
		if code := meshkiterrors.GetCode(err); code != ErrResolverInvalidRequestCode {
			t.Fatalf("expected code %s, got %s", ErrResolverInvalidRequestCode, code)
		}
	})

	t.Run("ClearDb with unmatched context ID returns ErrEmptyCurrentK8sContext", func(t *testing.T) {
		actions := &model.ReSyncActions{
			ClearDb: "true",
		}
		clusterCtx := context.WithValue(flushCtx, models.AllKubeClusterKey, []*models.K8sContext{
			{ID: "connected-ctx-1"},
		})
		status, err := r.resyncCluster(clusterCtx, flushProv, actions, "different-ctx-id")
		if err == nil {
			t.Fatalf("expected error for unmatched context ID, got nil")
		}
		if status != "" {
			t.Fatalf("expected empty status, got %v", status)
		}
		if code := meshkiterrors.GetCode(err); code != ErrEmptyCurrentK8sContextCode {
			t.Fatalf("expected code %s, got %s", ErrEmptyCurrentK8sContextCode, code)
		}
	})
}

// TestChangeAdapterStatus_NilGuards verifies nil guards on adapter change.
func TestChangeAdapterStatus_NilGuards(t *testing.T) {
	r := &Resolver{}
	prov := &stubTestProvider{}
	ctx := context.Background()

	t.Run("empty name and port returns ErrAdapterInsufficientInformation", func(t *testing.T) {
		status, err := r.changeAdapterStatus(ctx, prov, model.StatusEnabled, "", "")
		if err == nil {
			t.Fatalf("expected error for empty name/port, got nil")
		}
		if status != model.StatusUnknown {
			t.Fatalf("expected StatusUnknown, got %v", status)
		}
		if code := meshkiterrors.GetCode(err); code != ErrAdapterInsufficientInformationCode {
			t.Fatalf("expected code %s, got %s", ErrAdapterInsufficientInformationCode, code)
		}
	})

	t.Run("missing AdapterTracker in Config returns ErrAdapterInsufficientInformation", func(t *testing.T) {
		status, err := r.changeAdapterStatus(ctx, prov, model.StatusEnabled, "meshery-istio", "10000")
		if err == nil {
			t.Fatalf("expected error for uninitialized AdapterTracker, got nil")
		}
		if status != model.StatusUnknown {
			t.Fatalf("expected StatusUnknown, got %v", status)
		}
	})
}

// TestChangeOperatorStatus_NilGuards verifies nil and missing context guards in changeOperatorStatus.
func TestChangeOperatorStatus_NilGuards(t *testing.T) {
	r := &Resolver{}
	prov := &stubTestProvider{}
	ctx := context.Background()

	t.Run("missing KubeClustersKey with empty ctxID returns ErrMesheryClientNil", func(t *testing.T) {
		b := broadcast.NewBroadcaster(10)
		ch := make(chan broadcast.BroadcastMessage, 10)
		b.Register(ch)
		t.Cleanup(func() {
			b.Unregister(ch)
			_ = b.Close()
		})

		rWithBroadcast := &Resolver{Broadcast: b}
		status, err := rWithBroadcast.changeOperatorStatus(ctx, prov, model.StatusEnabled, "")
		if err == nil {
			t.Fatalf("expected error for missing cluster context, got nil")
		}
		if status != model.StatusUnknown {
			t.Fatalf("expected StatusUnknown, got %v", status)
		}
		if err != model.ErrMesheryClientNil {
			t.Fatalf("expected ErrMesheryClientNil, got %v", err)
		}

		select {
		case msg := <-ch:
			if msg.Type != "error" {
				t.Fatalf("expected error broadcast, got %q", msg.Type)
			}
			data, ok := msg.Data.(operatorStatusK8sContext)
			if !ok {
				t.Fatalf("unexpected broadcast payload %T", msg.Data)
			}
			if data.ctxID != "" {
				t.Fatalf("expected empty broadcast ctxID, got %q", data.ctxID)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for error broadcast")
		}
	})

	t.Run("missing AllKubeClusterKey with non-empty ctxID returns ErrNilClient", func(t *testing.T) {
		status, err := r.changeOperatorStatus(ctx, prov, model.StatusEnabled, "ctx-123")
		if err == nil {
			t.Fatalf("expected error for missing AllKubeClusterKey, got nil")
		}
		if status != model.StatusUnknown {
			t.Fatalf("expected StatusUnknown, got %v", status)
		}
		if code := meshkiterrors.GetCode(err); code != ErrResolverNilClientCode {
			t.Fatalf("expected code %s, got %s", ErrResolverNilClientCode, code)
		}
	})
}

func TestChangeOperatorStatus_UnmatchedContextID(t *testing.T) {
	b := broadcast.NewBroadcaster(10)
	ch := make(chan broadcast.BroadcastMessage, 10)
	b.Register(ch)
	t.Cleanup(func() {
		b.Unregister(ch)
		_ = b.Close()
	})

	r := &Resolver{Broadcast: b}
	prov := &stubTestProvider{}
	ctx := context.WithValue(context.Background(), models.AllKubeClusterKey, []*models.K8sContext{
		{ID: "real-ctx-id", Name: "real"},
	})

	status, err := r.changeOperatorStatus(ctx, prov, model.StatusEnabled, "missing-ctx-id")
	if err == nil {
		t.Fatal("expected error for unmatched ctxID, got nil")
	}
	if status != model.StatusUnknown {
		t.Fatalf("expected StatusUnknown, got %v", status)
	}
	if code := meshkiterrors.GetCode(err); code != ErrResolverNilClientCode {
		t.Fatalf("expected code %s, got %s", ErrResolverNilClientCode, code)
	}

	select {
	case msg := <-ch:
		if msg.Type != "error" {
			t.Fatalf("expected error broadcast, got %q", msg.Type)
		}
		data, ok := msg.Data.(operatorStatusK8sContext)
		if !ok {
			t.Fatalf("unexpected broadcast payload %T", msg.Data)
		}
		if data.ctxID != "missing-ctx-id" {
			t.Fatalf("expected broadcast ctxID %q, got %q", "missing-ctx-id", data.ctxID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for error broadcast")
	}
}

func TestChangeOperatorStatus_EmptyCtxIDUsesResolvedContextID(t *testing.T) {
	connID := core.Uuid(uuid.Must(uuid.NewV4()))
	k8sCtx := models.K8sContext{
		ID:           "resolved-ctx-id",
		Name:         "test-ctx",
		ConnectionID: connID.String(),
		Server:       "https://127.0.0.1:6443",
		Cluster: sql.Map{
			"name":    "cluster",
			"cluster": map[string]interface{}{"server": "https://127.0.0.1:6443"},
		},
		Auth: sql.Map{
			"name": "user",
			"user": map[string]interface{}{"token": "test-token"},
		},
	}

	smTracker := &machines.ConnectionToStateMachineInstanceTracker{
		ConnectToInstanceMap: map[core.Uuid]*machines.StateMachine{
			connID: {
				ID: connID,
				Context: &kubernetes.MachineCtx{
					K8sContext:         k8sCtx,
					MesheryCtrlsHelper: &models.MesheryControllersHelper{},
				},
			},
		},
	}
	h := &handlers.Handler{
		ConnectionToStateMachineInstanceTracker: smTracker,
	}

	tests := []struct {
		name           string
		targetStatus   model.Status
		wantDeploy     bool
		wantUndeployed bool
		wantSubscribed bool
	}{
		{
			name:           "disable marks resolved connection undeployed",
			targetStatus:   model.StatusDisabled,
			wantDeploy:     false,
			wantUndeployed: true,
			wantSubscribed: false,
		},
		{
			name:           "enable clears undeployed and subscribes with resolved context ID",
			targetStatus:   model.StatusEnabled,
			wantDeploy:     true,
			wantUndeployed: false,
			wantSubscribed: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			b := broadcast.NewBroadcaster(10)
			ch := make(chan broadcast.BroadcastMessage, 10)
			b.Register(ch)
			t.Cleanup(func() {
				b.Unregister(ch)
				_ = b.Close()
			})

			var deployedCtxID string
			var deployArg bool
			var subscribedCtxID string
			subscribedCh := make(chan struct{}, 1)

			opTracker := models.NewOperatorTracker(false)
			if tc.targetStatus == model.StatusEnabled {
				opTracker.Undeployed(k8sCtx.ConnectionID, true)
			}

			r := &Resolver{
				Broadcast: b,
				Config: &models.HandlerConfig{
					OperatorTracker: opTracker,
				},
				setOperatorDeploymentFn: func(_ *models.MesheryControllersHelper, _ *models.OperatorTracker, ctx models.K8sContext, deploy bool) error {
					deployedCtxID = ctx.ID
					deployArg = deploy
					return nil
				},
				subscribeToBrokerFn: func(_ models.Provider, _ *mesherykube.Client, _ broker.Handler, _ *model.K8sConnectionTracker, ctxID string) (string, error) {
					subscribedCtxID = ctxID
					subscribedCh <- struct{}{}
					return "127.0.0.1:4222", nil
				},
			}

			ctx := context.WithValue(context.Background(), models.HandlerKey, h)
			ctx = context.WithValue(ctx, models.KubeClustersKey, []models.K8sContext{k8sCtx})
			prov := &stubTestProvider{}

			status, err := r.changeOperatorStatus(ctx, prov, tc.targetStatus, "")
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if status != model.StatusProcessing {
				t.Fatalf("expected StatusProcessing, got %v", status)
			}

			wantProcessing := []interface{}{true, false}
			for _, want := range wantProcessing {
				select {
				case msg := <-ch:
					if msg.Type != "health" {
						t.Fatalf("expected health broadcast, got %q", msg.Type)
					}
					data, ok := msg.Data.(operatorStatusK8sContext)
					if !ok {
						t.Fatalf("unexpected broadcast payload %T", msg.Data)
					}
					if data.ctxID != k8sCtx.ID {
						t.Fatalf("expected broadcast ctxID %q, got %q", k8sCtx.ID, data.ctxID)
					}
					if data.processing != want {
						t.Fatalf("expected processing=%v, got %v", want, data.processing)
					}
				case <-time.After(5 * time.Second):
					t.Fatalf("timed out waiting for processing=%v broadcast", want)
				}
			}

			if tc.wantSubscribed {
				select {
				case <-subscribedCh:
				case <-time.After(5 * time.Second):
					t.Fatal("timed out waiting for subscribeToBrokerFn")
				}
				if subscribedCtxID != k8sCtx.ID {
					t.Fatalf("subscribeToBrokerFn called with ctxID=%q, want %q", subscribedCtxID, k8sCtx.ID)
				}
			}

			if deployedCtxID != k8sCtx.ID || deployArg != tc.wantDeploy {
				t.Fatalf("setOperatorDeploymentFn called with ctxID=%q deploy=%v, want ctxID=%q deploy=%v", deployedCtxID, deployArg, k8sCtx.ID, tc.wantDeploy)
			}
			if opTracker.IsUndeployed(k8sCtx.ConnectionID) != tc.wantUndeployed {
				t.Fatalf("OperatorTracker.IsUndeployed(connection ID %q) = %v, want %v", k8sCtx.ConnectionID, opTracker.IsUndeployed(k8sCtx.ConnectionID), tc.wantUndeployed)
			}
			if opTracker.IsUndeployed("") {
				t.Fatal("expected OperatorTracker.IsUndeployed(\"\") to remain false")
			}
		})
	}
}
