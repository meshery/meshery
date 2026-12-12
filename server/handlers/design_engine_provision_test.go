package handlers

import (
	"context"
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/meshery/meshery/server/meshes"
	"github.com/meshery/meshery/server/models/pattern/stages"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/schemas/models/v1beta1/connection"
	modelv1beta1 "github.com/meshery/schemas/models/v1beta1/model"
	"google.golang.org/grpc"
	"google.golang.org/grpc/stats"
)

// provisionAdapter is an in-process adapter that counts its open client connections.
type provisionAdapter struct {
	meshes.UnimplementedMeshServiceServer
	openConns      atomic.Int32
	onProvision    func()
	onProvisionCtx func(context.Context)
}

func (a *provisionAdapter) Provision(ctx context.Context, _ *meshes.ProvisionRequest) (*meshes.ProvisionResponse, error) {
	if a.onProvisionCtx != nil {
		a.onProvisionCtx(ctx)
	}
	if a.onProvision != nil {
		a.onProvision()
	}
	return &meshes.ProvisionResponse{Message: "provisioned"}, nil
}

func (a *provisionAdapter) TagRPC(ctx context.Context, _ *stats.RPCTagInfo) context.Context {
	return ctx
}
func (a *provisionAdapter) HandleRPC(context.Context, stats.RPCStats) {}
func (a *provisionAdapter) TagConn(ctx context.Context, _ *stats.ConnTagInfo) context.Context {
	return ctx
}

func (a *provisionAdapter) HandleConn(_ context.Context, s stats.ConnStats) {
	switch s.(type) {
	case *stats.ConnBegin:
		a.openConns.Add(1)
	case *stats.ConnEnd:
		a.openConns.Add(-1)
	}
}

// waitForNoOpenConns waits briefly, since a client close reaches the server asynchronously.
func (a *provisionAdapter) waitForNoOpenConns() int32 {
	deadline := time.Now().Add(2 * time.Second)
	for a.openConns.Load() != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	return a.openConns.Load()
}

// startProvisionAdapter serves a provisionAdapter on a free local port and
// returns it with the host Provision reaches it through.
func startProvisionAdapter(t *testing.T) (*provisionAdapter, connection.Connection) {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen for the adapter: %v", err)
	}

	adapter := &provisionAdapter{}
	server := grpc.NewServer(grpc.StatsHandler(adapter))
	meshes.RegisterMeshServiceServer(server, adapter)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)

	host := connection.Connection{
		Kind: "adapter",
		Metadata: map[string]interface{}{
			"host_name": "127.0.0.1",
			"port":      listener.Addr().(*net.TCPAddr).Port,
		},
	}
	return adapter, host
}

// Each host's adapter client must close before the next host is provisioned (#20874).
func TestProvisionClosesEachAdapterClientBeforeTheNextHost(t *testing.T) {
	log, err := logger.New("provision-test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to build a logger: %v", err)
	}

	first, firstHost := startProvisionAdapter(t)
	second, secondHost := startProvisionAdapter(t)

	var firstStillOpen atomic.Int32
	second.onProvision = func() {
		firstStillOpen.Store(first.waitForNoOpenConns())
	}

	comp := mutateTestComponent("workload", "Deployment")
	comp.Model = &modelv1beta1.ModelDefinition{Name: "kubernetes"}

	sap := &serviceActionProvider{log: log, userID: "user", patternName: "design"}
	msgs, err := sap.Provision(stages.CompConfigPair{
		Component: *comp,
		Hosts:     []connection.Connection{firstHost, secondHost},
	})
	if err != nil {
		t.Fatalf("Provision: %v", err)
	}
	if len(msgs) != 2 {
		t.Fatalf("Provision returned %d message(s), want 2", len(msgs))
	}

	if open := firstStillOpen.Load(); open != 0 {
		t.Errorf("the first adapter still held %d client connection(s) while the second host was provisioned, want 0", open)
	}
	for name, adapter := range map[string]*provisionAdapter{"first": first, "second": second} {
		if open := adapter.waitForNoOpenConns(); open != 0 {
			t.Errorf("the %s adapter still holds %d client connection(s) after Provision returned, want 0", name, open)
		}
	}
}

func TestProvisionPropagatesSapContextWhenCompConfigContextNil(t *testing.T) {
	log, err := logger.New("provision-ctx-test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to build a logger: %v", err)
	}

	comp := mutateTestComponent("workload", "Deployment")
	comp.Model = &modelv1beta1.ModelDefinition{Name: "kubernetes"}

	t.Run("local path propagates canceled sap.ctx to patterns.Process", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		sap := &serviceActionProvider{ctx: ctx, log: log, userID: "user", patternName: "design"}
		_, err := sap.Provision(stages.CompConfigPair{
			Component: *comp,
			Hosts:     []connection.Connection{{Kind: "kubernetes"}},
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled from patterns.Process, got: %v", err)
		}
	})

	t.Run("adapter path propagates sap.ctx deadline and cancellation when ccp.Context is nil", func(t *testing.T) {
		adapter, host := startProvisionAdapter(t)
		var sawDeadline atomic.Bool
		adapter.onProvisionCtx = func(ctx context.Context) {
			_, ok := ctx.Deadline()
			sawDeadline.Store(ok)
		}

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		sap := &serviceActionProvider{ctx: ctx, log: log, userID: "user", patternName: "design"}
		msgs, err := sap.Provision(stages.CompConfigPair{
			Component: *comp,
			Hosts:     []connection.Connection{host},
		})
		if err != nil {
			t.Fatalf("Provision returned unexpected error: %v", err)
		}
		if len(msgs) != 1 || len(msgs[0].Summary) != 1 || !msgs[0].Summary[0].Success {
			t.Fatalf("expected successful provision message, got %+v", msgs)
		}
		if !sawDeadline.Load() {
			t.Fatalf("expected gRPC adapter to observe deadline propagated from sap.ctx")
		}

		// Canceled sap.ctx should abort the downstream adapter RPC rather than using context.TODO().
		cancel()
		var calledAfterCancel atomic.Bool
		adapter.onProvisionCtx = func(context.Context) {
			calledAfterCancel.Store(true)
		}
		msgs, err = sap.Provision(stages.CompConfigPair{
			Component: *comp,
			Hosts:     []connection.Connection{host},
		})
		if err != nil {
			t.Fatalf("Provision wrapper returned unexpected error on canceled RPC: %v", err)
		}
		if len(msgs) != 1 || len(msgs[0].Summary) != 1 || msgs[0].Summary[0].Success {
			t.Fatalf("expected failed adapter summary when sap.ctx is canceled, got %+v", msgs)
		}
		if calledAfterCancel.Load() {
			t.Fatalf("expected canceled sap.ctx to abort adapter call before server handler ran")
		}
	})

	t.Run("direct provisionOnAdapter nil ctx uses sap.ctx", func(t *testing.T) {
		adapter, host := startProvisionAdapter(t)
		var sawDeadline atomic.Bool
		adapter.onProvisionCtx = func(ctx context.Context) {
			_, ok := ctx.Deadline()
			sawDeadline.Store(ok)
		}

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		sap := &serviceActionProvider{ctx: ctx, log: log, userID: "user", patternName: "design"}
		hostName := host.Metadata["host_name"].(string)
		hostPort := host.Metadata["port"].(int)
		//nolint:staticcheck // Intentionally passing nil to verify fallback to sap.ctx.
		msg, err := sap.provisionOnAdapter(nil, hostName, hostPort, *comp)
		if err != nil {
			t.Fatalf("provisionOnAdapter returned unexpected error: %v", err)
		}
		if len(msg.Summary) != 1 || !msg.Summary[0].Success {
			t.Fatalf("expected successful provision summary, got %+v", msg)
		}
		if !sawDeadline.Load() {
			t.Fatalf("expected provisionOnAdapter(nil, ...) to propagate deadline from sap.ctx")
		}
	})

	t.Run("explicit ccp.Context overrides sap.ctx", func(t *testing.T) {
		adapter, host := startProvisionAdapter(t)
		var sawDeadline atomic.Bool
		adapter.onProvisionCtx = func(ctx context.Context) {
			_, ok := ctx.Deadline()
			sawDeadline.Store(ok)
		}

		cancelledCtx, cancel := context.WithCancel(context.Background())
		cancel()
		activeCtx, activeCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer activeCancel()

		sap := &serviceActionProvider{ctx: cancelledCtx, log: log, userID: "user", patternName: "design"}
		msgs, err := sap.Provision(stages.CompConfigPair{
			Context:   activeCtx,
			Component: *comp,
			Hosts:     []connection.Connection{host},
		})
		if err != nil {
			t.Fatalf("Provision returned unexpected error: %v", err)
		}
		if len(msgs) != 1 || len(msgs[0].Summary) != 1 || !msgs[0].Summary[0].Success {
			t.Fatalf("expected explicit ccp.Context to succeed even when sap.ctx is canceled, got %+v", msgs)
		}
		if !sawDeadline.Load() {
			t.Fatalf("expected gRPC adapter to receive explicit ccp.Context deadline")
		}
	})

	t.Run("both explicit ctx and sap.ctx nil fall back to Background", func(t *testing.T) {
		sap := &serviceActionProvider{}
		//nolint:staticcheck // Intentionally passing nil to verify context.Background() fallback.
		if got := sap.operationContext(nil); got == nil {
			t.Fatalf("expected non-nil fallback context when both explicit ctx and sap.ctx are nil")
		}
	})
}
