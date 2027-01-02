package handlers

import (
	"context"
	"encoding/json"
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
	openConns   atomic.Int32
	onProvision func()
}

func (a *provisionAdapter) Provision(context.Context, *meshes.ProvisionRequest) (*meshes.ProvisionResponse, error) {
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
	comp.Model = &modelv1beta2.ModelDefinition{Name: "kubernetes"}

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
	adapter.onProvision = func() { provisioned.Add(1) }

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

// A host persisted in the registry and read back has had its metadata through
// JSON, so the port is a float64. Provision must dial it just like the int
// built in memory.
func TestProvisionReadsAdapterPortFromRegistryMetadata(t *testing.T) {
	log, err := logger.New("provision-test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to build a logger: %v", err)
	}

	adapter, host := startProvisionAdapter(t)
	var provisioned atomic.Int32
	adapter.onProvision = func() { provisioned.Add(1) }

	raw, err := json.Marshal(host.Metadata)
	if err != nil {
		t.Fatalf("marshal host metadata: %v", err)
	}
	var decoded map[string]interface{}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal host metadata: %v", err)
	}
	if _, ok := decoded["port"].(float64); !ok {
		t.Fatalf("port after JSON round-trip = %T, want float64", decoded["port"])
	}
	host.Metadata = decoded

	comp := mutateTestComponent("workload", "Deployment")
	comp.Model = &modelv1beta2.ModelDefinition{Name: "kubernetes"}
	sap := &serviceActionProvider{log: log, userID: "user", patternName: "design"}
	if _, err := sap.Provision(stages.CompConfigPair{
		Component: *comp,
		Hosts:     []connection.Connection{host},
	}); err != nil {
		t.Fatalf("Provision: %v", err)
	}
	if got := provisioned.Load(); got != 1 {
		t.Errorf("the adapter was provisioned on %d time(s), want 1", got)
	}
}

func TestAdapterHostPort(t *testing.T) {
	tests := []struct {
		name  string
		value interface{}
		want  int
		err   bool
	}{
		{name: "int", value: 5432, want: 5432},
		{name: "int32", value: int32(5432), want: 5432},
		{name: "int64", value: int64(5432), want: 5432},
		{name: "int negative", value: -1, err: true},
		{name: "int too large", value: 65536, err: true},
		{name: "int32 negative", value: int32(-1), err: true},
		{name: "int32 too large", value: int32(65536), err: true},
		{name: "int64 negative", value: int64(-1), err: true},
		{name: "int64 too large", value: int64(65536), err: true},
		{name: "float64 from JSON", value: float64(5432), want: 5432},
		{name: "float64 max port", value: float64(65535), want: 65535},
		{name: "zero port", value: float64(0), want: 0},
		{name: "int zero port", value: 0, want: 0},
		{name: "fractional", value: 5432.5, err: true},
		{name: "negative", value: float64(-1), err: true},
		{name: "too large", value: float64(65536), err: true},
		{name: "json.Number", value: json.Number("5432"), want: 5432},
		{name: "json.Number fractional", value: json.Number("5432.5"), err: true},
		{name: "json.Number negative", value: json.Number("-1"), err: true},
		{name: "json.Number too large", value: json.Number("65536"), err: true},
		{name: "string", value: "5432", err: true},
		{name: "nil", value: nil, err: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := adapterHostPort(tc.value)
			if tc.err {
				if err == nil {
					t.Fatalf("adapterHostPort(%v) = %d, want an error", tc.value, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("adapterHostPort(%v): %v", tc.value, err)
			}
			if got != tc.want {
				t.Errorf("adapterHostPort(%v) = %d, want %d", tc.value, got, tc.want)
			}
		})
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
