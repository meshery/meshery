package handlers

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/meshes"
	"github.com/meshery/meshery/server/models/pattern/stages"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/meshmodel/registry"
	"github.com/meshery/schemas/models/core"
	"github.com/meshery/schemas/models/v1beta1/category"
	"github.com/meshery/schemas/models/v1beta1/connection"
	"github.com/meshery/schemas/models/v1beta2/component"
	modelv1beta2 "github.com/meshery/schemas/models/v1beta2/model"
	v1beta3comp "github.com/meshery/schemas/models/v1beta3/component"
	pattern "github.com/meshery/schemas/models/v1beta3/design"
	"google.golang.org/grpc"
	"google.golang.org/grpc/stats"
)

// provisionAdapter is an in-process adapter that counts its open client connections.
type provisionAdapter struct {
	meshes.UnimplementedMeshServiceServer
	openConns    atomic.Int32
	onProvision  func(context.Context)
	provisionErr error
}

func (a *provisionAdapter) Provision(ctx context.Context, _ *meshes.ProvisionRequest) (*meshes.ProvisionResponse, error) {
	if a.onProvision != nil {
		a.onProvision(ctx)
	}
	if a.provisionErr != nil {
		return nil, a.provisionErr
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
	second.onProvision = func(ctx context.Context) {
		firstStillOpen.Store(first.waitForNoOpenConns())
	}

	comp := mutateTestComponent("workload", "Deployment")
	comp.Model = &modelv1beta2.ModelDefinition{Name: "kubernetes"}

	sap := &serviceActionProvider{
		ctx:         context.Background(),
		log:         log,
		userID:      "user",
		patternName: "design",
	}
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
func TestProvisionPropagatesRequestContextCancellation(t *testing.T) {
	log, err := logger.New("provision-cancel-test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to build a logger: %v", err)
	}

	adapter, host := startProvisionAdapter(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	adapterStarted := make(chan struct{})
	adapterReceivedCancellation := make(chan struct{})

	adapter.onProvision = func(rpcCtx context.Context) {
		close(adapterStarted)
		<-rpcCtx.Done()
		close(adapterReceivedCancellation)
	}

	comp := mutateTestComponent("workload", "Deployment")
	comp.Model = &modelv1beta2.ModelDefinition{Name: "kubernetes"}

	sap := &serviceActionProvider{
		log:         log,
		userID:      "user",
		patternName: "design",
		ctx:         ctx,
	}

	done := make(chan error, 1)
	go func() {
		_, err := sap.Provision(stages.CompConfigPair{
			Component: *comp,
			Hosts:     []connection.Connection{host},
		})
		done <- err
	}()

	select {
	case <-adapterStarted:
		cancel()
	case <-time.After(3 * time.Second):
		t.Fatal("adapter RPC did not start")
	}

	select {
	case <-adapterReceivedCancellation:
		// The adapter received cancellation.
	case <-time.After(3 * time.Second):
		t.Fatal("adapter RPC did not receive context cancellation")
	}

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("Provision returned nil error after context cancellation")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Provision did not return after cancellation")
	}
}

func TestProvisionDoesNotStartNextAdapterAfterCancellation(t *testing.T) {
	log, err := logger.New("provision-next-host-cancel-test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to build a logger: %v", err)
	}

	first, firstHost := startProvisionAdapter(t)
	second, secondHost := startProvisionAdapter(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	firstStarted := make(chan struct{})
	var secondCalls atomic.Int32

	first.onProvision = func(rpcCtx context.Context) {
		close(firstStarted)
		<-rpcCtx.Done()
	}
	second.onProvision = func(context.Context) {
		secondCalls.Add(1)
	}

	comp := mutateTestComponent("workload", "Deployment")
	comp.Model = &modelv1beta2.ModelDefinition{Name: "kubernetes"}

	sap := &serviceActionProvider{
		log:         log,
		userID:      "user",
		patternName: "design",
		ctx:         ctx,
	}

	done := make(chan error, 1)
	go func() {
		_, err := sap.Provision(stages.CompConfigPair{
			Component: *comp,
			Hosts:     []connection.Connection{firstHost, secondHost},
		})
		done <- err
	}()

	select {
	case <-firstStarted:
		cancel()
	case <-time.After(3 * time.Second):
		t.Fatal("first adapter RPC did not start")
	}

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("Provision returned nil error after cancellation")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Provision did not return after cancellation")
	}

	if calls := secondCalls.Load(); calls != 0 {
		t.Errorf("second adapter received %d Provision call(s) after cancellation, want 0", calls)
	}

	for name, adapter := range map[string]*provisionAdapter{
		"first":  first,
		"second": second,
	} {
		if open := adapter.waitForNoOpenConns(); open != 0 {
			t.Errorf("the %s adapter still holds %d client connection(s) after Provision returned, want 0", name, open)
		}
	}
}

func TestProvisionContinuesAfterAdapterRPCError(t *testing.T) {
	log, err := logger.New("provision-rpc-error-test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to build a logger: %v", err)
	}

	first, firstHost := startProvisionAdapter(t)
	second, secondHost := startProvisionAdapter(t)

	first.provisionErr = errors.New("first adapter failed")

	var secondCalls atomic.Int32
	second.onProvision = func(context.Context) {
		secondCalls.Add(1)
	}

	comp := mutateTestComponent("workload", "Deployment")
	comp.Model = &modelv1beta2.ModelDefinition{Name: "kubernetes"}

	sap := &serviceActionProvider{
		ctx:         context.Background(),
		log:         log,
		userID:      "user",
		patternName: "design",
	}

	msgs, err := sap.Provision(stages.CompConfigPair{
		Component: *comp,
		Hosts:     []connection.Connection{firstHost, secondHost},
	})
	if err != nil {
		t.Fatalf("Provision returned unexpected error: %v", err)
	}

	if calls := secondCalls.Load(); calls != 1 {
		t.Errorf("second adapter received %d Provision call(s), want 1", calls)
	}

	if len(msgs) != 2 {
		t.Fatalf("Provision returned %d messages, want 2", len(msgs))
	}

	if msgs[0].Summary[0].Success {
		t.Error("first adapter summary marked successful after RPC failure")
	}

	if !msgs[1].Summary[0].Success {
		t.Error("second adapter summary marked failed, want success")
	}
}

// With wait-for-ready on, an adapter host must be rejected before any host
// is provisioned on, even when a local host is listed first (which would
// otherwise apply the component and return before the adapter is seen).
func TestProvisionWaitForReadyRejectsAdapterHostBeforeAnyHost(t *testing.T) {
	log, err := logger.New("provision-test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to build a logger: %v", err)
	}

	adapter, adapterHost := startProvisionAdapter(t)
	var provisioned atomic.Int32
	adapter.onProvision = func(context.Context) { provisioned.Add(1) }

	comp := mutateTestComponent("workload", "Deployment")
	sap := &serviceActionProvider{log: log, userID: "user", patternName: "design", waitForReady: true}
	_, err = sap.Provision(stages.CompConfigPair{
		Component: *comp,
		Hosts:     []connection.Connection{{Kind: "kubernetes"}, adapterHost},
	})
	if err == nil || !strings.Contains(err.Error(), "wait-for-ready is not supported for adapter-provisioned component workload") {
		t.Fatalf("Provision error = %v, want the adapter component rejected", err)
	}
	if got := provisioned.Load(); got != 0 {
		t.Errorf("the adapter was provisioned on %d time(s), want none", got)
	}
}

// seedWaitTestComponent registers a component of the given kind and model
// under the given registrant connection, returning the definition the
// Validator stage would map a design component to.
func seedWaitTestComponent(t *testing.T, rm *registry.RegistryManager, kind, modelName string, conn connection.Connection) component.ComponentDefinition {
	t.Helper()

	enabled := v1beta3comp.Enabled
	bgColor := "#326CE5"
	shape := core.Shape("rectangle")
	comp := v1beta3comp.ComponentDefinition{
		DisplayName:   kind,
		SchemaVersion: "core.meshery.io/v1beta1",
		Status:        &enabled,
		Component: v1beta3comp.Component{
			Kind:    kind,
			Version: "v1",
			Schema:  `{"properties":{}}`,
		},
		Model: &modelv1beta2.ModelDefinition{
			Name:          modelName,
			DisplayName:   modelName,
			SchemaVersion: "models.meshery.io/v1beta1",
			Version:       "v1.0.0",
			Model:         modelv1beta2.Model{Version: "v1.0.0"},
			Category:      category.CategoryDefinition{Name: "Orchestration"},
			Status:        modelv1beta2.Enabled,
		},
		Styles: &core.ComponentStyles{
			BackgroundColor: &bgColor,
			PrimaryColor:    "#326CE5",
			Shape:           &shape,
		},
	}
	id, err := comp.GenerateID()
	if err != nil {
		t.Fatalf("generate component ID: %v", err)
	}
	comp.ID = id
	if _, _, err := rm.RegisterEntity(registry.RegistrantHostToV1beta3(conn), &comp); err != nil {
		t.Fatalf("register %s component: %v", kind, err)
	}
	return component.ComponentDefinition{
		ID:          comp.ID,
		DisplayName: kind,
		Component:   component.Component{Kind: kind, Version: "v1"},
		Model:       comp.Model,
	}
}

// A wait-for-ready design with an adapter-provisioned component is rejected
// as a whole, naming that component, before provisioning starts, so the
// local components listed ahead of it are not applied first. A design of
// only local components passes the check.
func TestRejectAdapterComponentsForWait(t *testing.T) {
	rm, _ := newTestRegistryDB(t)
	localDef := seedWaitTestComponent(t, rm, "Namespace", "kubernetes", connection.Connection{
		Name: "test-registrant", Kind: "kubernetes", Type: "platform", SubType: "orchestration",
		Status: connection.ConnectionStatusConnected,
	})
	adapterDef := seedWaitTestComponent(t, rm, "Widget", "adapter-model", connection.Connection{
		Name: "test-adapter", Kind: "adapter", Type: "platform", SubType: "orchestration",
		Status:   connection.ConnectionStatusConnected,
		Metadata: map[string]interface{}{"host_name": "127.0.0.1", "port": 10000},
	})

	local := mutateTestComponent("ns", "Namespace")
	widget := mutateTestComponent("widget", "Widget")
	data := &stages.Data{
		Pattern: &pattern.PatternFile{
			ID:         uuid.Must(uuid.NewV4()),
			Name:       "wait-test",
			Components: []*component.ComponentDefinition{local, widget},
		},
		DeclartionToDefinitionMapping: map[core.Uuid]component.ComponentDefinition{
			local.ID:  localDef,
			widget.ID: adapterDef,
		},
	}

	sap := &serviceActionProvider{registry: rm, waitForReady: true}
	err := sap.rejectAdapterComponentsForWait(data)
	if err == nil || !strings.Contains(err.Error(), "wait-for-ready is not supported for adapter-provisioned components: widget") {
		t.Fatalf("rejectAdapterComponentsForWait error = %v, want it to name the adapter component", err)
	}

	data.Pattern.Components = []*component.ComponentDefinition{local}
	if err := sap.rejectAdapterComponentsForWait(data); err != nil {
		t.Fatalf("rejectAdapterComponentsForWait with only local components: %v", err)
	}
}

func TestProvisionPerContextDependenciesRejectsAdapterHostBeforeAnyHost(t *testing.T) {
	log, err := logger.New("provision-test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to build a logger: %v", err)
	}

	adapter, adapterHost := startProvisionAdapter(t)
	var provisioned atomic.Int32
	adapter.onProvision = func() { provisioned.Add(1) }

	comp := mutateTestComponent("workload", "Deployment")
	sap := &serviceActionProvider{log: log, userID: "user", patternName: "design", perContextDependencies: true}
	_, err = sap.Provision(stages.CompConfigPair{
		ContextID: "cluster-a",
		Component: *comp,
		Hosts:     []connection.Connection{{Kind: "kubernetes"}, adapterHost},
	})
	if err == nil || !strings.Contains(err.Error(), "per-context dependency evaluation is not supported for adapter-provisioned component workload") {
		t.Fatalf("Provision error = %v, want the adapter component rejected", err)
	}
	if got := provisioned.Load(); got != 0 {
		t.Errorf("the adapter was provisioned on %d time(s), want none", got)
	}
}

func TestRejectAdapterComponentsForPerContextDependencies(t *testing.T) {
	rm, _ := newTestRegistryDB(t)
	localDef := seedWaitTestComponent(t, rm, "Namespace", "kubernetes", connection.Connection{
		Name: "test-registrant", Kind: "kubernetes", Type: "platform", SubType: "orchestration",
		Status: connection.ConnectionStatusConnected,
	})
	adapterDef := seedWaitTestComponent(t, rm, "Widget", "adapter-model", connection.Connection{
		Name: "test-adapter", Kind: "adapter", Type: "platform", SubType: "orchestration",
		Status:   connection.ConnectionStatusConnected,
		Metadata: map[string]interface{}{"host_name": "127.0.0.1", "port": 10000},
	})

	local := mutateTestComponent("ns", "Namespace")
	widget := mutateTestComponent("widget", "Widget")
	data := &stages.Data{
		Pattern: &pattern.PatternFile{
			ID:         uuid.Must(uuid.NewV4()),
			Name:       "per-context-test",
			Components: []*component.ComponentDefinition{local, widget},
		},
		DeclartionToDefinitionMapping: map[core.Uuid]component.ComponentDefinition{
			local.ID:  localDef,
			widget.ID: adapterDef,
		},
	}

	sap := &serviceActionProvider{registry: rm, perContextDependencies: true}
	err := sap.rejectAdapterComponentsForPerContextDependencies(data)
	if err == nil || !strings.Contains(err.Error(), "per-context dependency evaluation is not supported for adapter-provisioned components: widget") {
		t.Fatalf("rejectAdapterComponentsForPerContextDependencies error = %v, want it to name the adapter component", err)
	}

	data.Pattern.Components = []*component.ComponentDefinition{local}
	if err := sap.rejectAdapterComponentsForPerContextDependencies(data); err != nil {
		t.Fatalf("rejectAdapterComponentsForPerContextDependencies with only local components: %v", err)
	}
}
