package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshery/server/machines/kubernetes"
	"github.com/meshery/meshery/server/models"
	mesherykube "github.com/meshery/meshkit/utils/kubernetes"
	"github.com/meshery/schemas/models/core"
	system "github.com/meshery/schemas/models/v1beta1/system"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	dynamicfake "k8s.io/client-go/dynamic/fake"
)

// trackerWith builds an instance tracker holding a single connection->machine
// mapping, for exercising machineCtxForConnection without standing up real FSMs.
func trackerWith(id core.Uuid, inst *machines.StateMachine) *machines.ConnectionToStateMachineInstanceTracker {
	return &machines.ConnectionToStateMachineInstanceTracker{
		ConnectToInstanceMap: map[core.Uuid]*machines.StateMachine{id: inst},
	}
}

// machineCtxForConnection must treat an unassigned Context on a tracked machine
// - a non-kubernetes connection, or a kubernetes one whose cluster was
// unreachable when the machine was created - as an expected "not ready" state
// (nil,false) and, crucially, must NOT type-assert that nil Context, which
// previously logged meshkit-11180 on every controller-status poll. Missing,
// nil, typed-nil, wrongly-typed and half-built contexts are all not-ready;
// only a fully-initialized kubernetes machine (a *kubernetes.MachineCtx
// carrying a controllers helper) resolves as ready.
func TestMachineCtxForConnection(t *testing.T) {
	connID := uuid.Must(uuid.NewV4())
	mctx := &kubernetes.MachineCtx{MesheryCtrlsHelper: &models.MesheryControllersHelper{}}

	tests := []struct {
		name     string
		tracker  *machines.ConnectionToStateMachineInstanceTracker
		lookupID uuid.UUID
		wantOK   bool
		wantCtx  *kubernetes.MachineCtx
	}{
		{
			name:     "nil Context is not-ready",
			tracker:  trackerWith(connID, &machines.StateMachine{ID: connID, Context: nil}),
			lookupID: connID,
			wantOK:   false,
		},
		{
			name:     "untracked connection is not-ready",
			tracker:  trackerWith(uuid.Must(uuid.NewV4()), &machines.StateMachine{Context: nil}),
			lookupID: uuid.Must(uuid.NewV4()),
			wantOK:   false,
		},
		{
			name:     "nil tracked instance is not-ready",
			tracker:  trackerWith(connID, nil),
			lookupID: connID,
			wantOK:   false,
		},
		{
			// A boxed typed-nil *MachineCtx is non-nil as an interface, so a bare
			// `Context == nil` check would let it through and the cast would hand
			// back a nil pointer with a nil error - dereferenced one line later.
			name:     "typed-nil Context is not-ready",
			tracker:  trackerWith(connID, &machines.StateMachine{ID: connID, Context: (*kubernetes.MachineCtx)(nil)}),
			lookupID: connID,
			wantOK:   false,
		},
		{
			// A non-kubernetes Context is a genuine type error, distinct from
			// "not ready": it takes the cast's err != nil branch and is logged.
			name:     "wrong Context type is not-ready",
			tracker:  trackerWith(connID, &machines.StateMachine{ID: connID, Context: &struct{ notAMachineCtx bool }{}}),
			lookupID: connID,
			wantOK:   false,
		},
		{
			// A kubernetes machine that initialized but has no controllers helper
			// cannot answer a status query either.
			name:     "missing controllers helper is not-ready",
			tracker:  trackerWith(connID, &machines.StateMachine{ID: connID, Context: &kubernetes.MachineCtx{}}),
			lookupID: connID,
			wantOK:   false,
		},
		{
			name:     "valid Context is ready",
			tracker:  trackerWith(connID, &machines.StateMachine{ID: connID, Context: mctx}),
			lookupID: connID,
			wantOK:   true,
			wantCtx:  mctx,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := &Handler{
				config:                                  &models.HandlerConfig{},
				log:                                     newTestLogger(t),
				ConnectionToStateMachineInstanceTracker: tt.tracker,
			}

			ctx, ok := h.machineCtxForConnection(tt.lookupID.String())
			if ok != tt.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tt.wantOK)
			}
			if tt.wantCtx == nil && ctx != nil {
				t.Fatalf("expected nil machine context, got %#v", ctx)
			}
			if tt.wantCtx != nil && ctx != tt.wantCtx {
				t.Fatalf("expected the tracked machine context to be returned, got %#v", ctx)
			}
		})
	}
}

// TestCollectControllersStatus_EveryControllerRowSurvivesMissingHandlers: the
// SSE snapshot is the complete controller list and the client replaces its
// state with it wholesale, so a controller missing from the snapshot is a card
// that disappears from the UI rather than one that reports a problem.
//
// No handler is attached whenever Meshery could not build one - an unreadable
// kubeconfig or a failed Kubernetes client take out all three, and an
// unresolvable Meshery Operator chart version takes out the operator - which is
// exactly when those cards have something to say. Every controller must get a
// row carrying an existing status value; the reason belongs to the connection
// diagnostics, not to this payload.
func TestCollectControllersStatus_EveryControllerRowSurvivesMissingHandlers(t *testing.T) {
	connID := uuid.Must(uuid.NewV4())
	// A controllers helper with no attached handlers at all: the widest case,
	// covering kubeconfig failure, client-creation failure, and withheld
	// operator lifecycle alike.
	mctx := &kubernetes.MachineCtx{MesheryCtrlsHelper: &models.MesheryControllersHelper{}}

	h := &Handler{
		config:                                  &models.HandlerConfig{},
		log:                                     newTestLogger(t),
		ConnectionToStateMachineInstanceTracker: trackerWith(connID, &machines.StateMachine{ID: connID, Context: mctx}),
	}

	items := h.collectControllersStatus([]string{connID.String()})

	if len(items) != len(models.MesheryControllers) {
		t.Fatalf("snapshot has %d rows, want one per controller (%d): %+v",
			len(items), len(models.MesheryControllers), items)
	}
	seen := map[system.ControllerStatusController]bool{}
	for _, item := range items {
		if item.ConnectionId != connID {
			t.Fatalf("connectionId = %s, want %s", item.ConnectionId, connID)
		}
		if item.Status != controllersStatusUnknown {
			t.Fatalf("%s status = %q, want %q - Meshery did not probe the cluster, so it does not know",
				item.Controller, item.Status, controllersStatusUnknown)
		}
		if item.Version != "" {
			t.Fatalf("%s version = %q, want it empty for a synthesized row", item.Controller, item.Version)
		}
		if seen[item.Controller] {
			t.Fatalf("%s reported twice: duplicate rows break the snapshot's sort key", item.Controller)
		}
		seen[item.Controller] = true
	}
	for _, want := range []system.ControllerStatusController{
		system.ControllerStatusControllerBROKER,
		system.ControllerStatusControllerMESHSYNC,
		system.ControllerStatusControllerOPERATOR,
	} {
		if !seen[want] {
			t.Fatalf("no %s row in the snapshot %+v: that card vanishes from the UI", want, items)
		}
	}
	if !sort.SliceIsSorted(items, func(i, j int) bool {
		if items[i].ConnectionId != items[j].ConnectionId {
			return items[i].ConnectionId.String() < items[j].ConnectionId.String()
		}
		return items[i].Controller < items[j].Controller
	}) {
		t.Fatalf("snapshot is not sorted by (connectionId, controller); SSE change detection compares it byte-for-byte: %+v", items)
	}
}

// A connection with no ready FSM instance still reports nothing: there is no
// context to read, and inventing rows for it would report on connections
// Meshery is not tracking.
func TestCollectControllersStatus_UnresolvedConnectionReportsNothing(t *testing.T) {
	h := newControllersStatusTestHandler(t)

	if items := h.collectControllersStatus([]string{uuid.Must(uuid.NewV4()).String()}); len(items) != 0 {
		t.Fatalf("snapshot = %+v, want it empty for a connection with no ready instance", items)
	}
}

func newControllersStatusTestHandler(t *testing.T) *Handler {
	t.Helper()
	// A nil ConnectionToStateMachineInstanceTracker is fine: unresolved
	// connections degrade to an empty snapshot, which is exactly the path we
	// exercise without standing up real FSM instances and cluster clients.
	return &Handler{
		config: &models.HandlerConfig{},
		log:    newTestLogger(t),
	}
}

func TestSubscribeMesheryControllersStatusHandler_EmitsInitialSnapshot(t *testing.T) {
	h := newControllersStatusTestHandler(t)
	user := &models.User{ID: uuid.Must(uuid.NewV4())}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := httptest.NewRequest(http.MethodGet,
		"/api/system/controllers/status/subscribe?connectionIds="+uuid.Must(uuid.NewV4()).String(), nil).
		WithContext(ctx)

	writeCh := make(chan struct{}, 8)
	rec := newSSERecorder(writeCh)

	done := make(chan struct{})
	go func() {
		h.SubscribeMesheryControllersStatusHandler(rec, req, nil, user, nil)
		close(done)
	}()

	// The initial snapshot is written synchronously before the poll loop, so it
	// should land promptly. Unknown connections yield an empty array.
	deadline := time.After(testTimeout)
	for !strings.Contains(rec.body.String(), "data: [") {
		select {
		case <-deadline:
			t.Fatalf("timed out waiting for initial snapshot; got: %q", rec.body.String())
		case <-writeCh:
		case <-time.After(20 * time.Millisecond):
		}
	}

	body := rec.body.String()
	if !strings.Contains(body, "data: []") {
		t.Fatalf("expected empty snapshot for unresolved connection, got: %q", body)
	}
	if !strings.Contains(body, "\n\n") {
		t.Fatalf("snapshot not framed as SSE data message: %q", body)
	}
	if got := rec.header.Get("Content-Type"); got != "text/event-stream" {
		t.Fatalf("Content-Type = %q, want text/event-stream", got)
	}

	cancel()
	select {
	case <-done:
	case <-time.After(testTimeout):
		t.Fatal("handler did not return after context cancellation")
	}
}

func TestSubscribeMesheryControllersStatusHandler_StopsOnContextCancellation(t *testing.T) {
	h := newControllersStatusTestHandler(t)
	user := &models.User{ID: uuid.Must(uuid.NewV4())}

	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodGet, "/api/system/controllers/status/subscribe", nil).WithContext(ctx)
	rec := newSSERecorder(nil)

	done := make(chan struct{})
	go func() {
		h.SubscribeMesheryControllersStatusHandler(rec, req, nil, user, nil)
		close(done)
	}()

	cancel()
	select {
	case <-done:
	case <-time.After(testTimeout):
		t.Fatal("handler did not return after context cancellation")
	}
}

func TestOperatorStatusHandler_UnknownForUnresolvedConnection(t *testing.T) {
	h := newControllersStatusTestHandler(t)

	req := httptest.NewRequest(http.MethodGet,
		"/api/system/controllers/operator/status?connectionId="+uuid.Must(uuid.NewV4()).String(), nil)
	rec := httptest.NewRecorder()

	h.OperatorStatusHandler(rec, req, nil, nil, nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"controller":"OPERATOR"`) || !strings.Contains(body, `"status":"`+string(controllersStatusUnknown)+`"`) {
		t.Fatalf("expected unknown operator status payload, got: %q", body)
	}
	if !strings.Contains(body, `"connectionId":`) {
		t.Fatalf("expected canonical connectionId key, got: %q", body)
	}
}

// A malformed, missing, or zero connectionId must be rejected with 400 rather than
// falling back to uuid.Nil and echoing a zero UUID. Covers all four controller status
// and diagnostics handlers, which share the same query validation.
func TestControllerStatusHandlers_RejectInvalidConnectionID(t *testing.T) {
	h := newControllersStatusTestHandler(t)

	handlers := map[string]func(http.ResponseWriter, *http.Request, *models.Preference, *models.User, models.Provider){
		"operator":    h.OperatorStatusHandler,
		"meshsync":    h.MeshsyncStatusHandler,
		"broker":      h.BrokerStatusHandler,
		"diagnostics": h.ControllerDiagnosticsHandler,
	}

	invalidCases := []struct {
		name string
		url  string
	}{
		{name: "malformed UUID", url: "?connectionId=not-a-uuid"},
		{name: "nil zero UUID", url: "?connectionId=" + uuid.Nil.String()},
		{name: "empty parameter", url: "?connectionId="},
		{name: "missing parameter", url: ""},
	}

	for handlerName, handler := range handlers {
		for _, tc := range invalidCases {
			t.Run(handlerName+"/"+tc.name, func(t *testing.T) {
				req := httptest.NewRequest(http.MethodGet,
					"/api/system/controllers/"+handlerName+"/status"+tc.url, nil)
				rec := httptest.NewRecorder()

				handler(rec, req, nil, nil, nil)

				if rec.Code != http.StatusBadRequest {
					t.Fatalf("status = %d, want 400 for invalid connectionId (%s)", rec.Code, tc.name)
				}
				if !strings.Contains(rec.Body.String(), models.ErrInvalidUUIDValueCode) {
					t.Fatalf("expected ErrInvalidUUID code %q in error response, got: %s", models.ErrInvalidUUIDValueCode, rec.Body.String())
				}
			})
		}
	}
}

// TestControllerStatusHandlers_ValidConnectionIDAcceptsRequest verifies that a
// valid, non-nil UUID parameter passes validation across all four handlers.
func TestControllerStatusHandlers_ValidConnectionIDAcceptsRequest(t *testing.T) {
	h := newControllersStatusTestHandler(t)
	validID := uuid.Must(uuid.NewV4()).String()

	handlers := map[string]func(http.ResponseWriter, *http.Request, *models.Preference, *models.User, models.Provider){
		"operator":    h.OperatorStatusHandler,
		"meshsync":    h.MeshsyncStatusHandler,
		"broker":      h.BrokerStatusHandler,
		"diagnostics": h.ControllerDiagnosticsHandler,
	}

	for handlerName, handler := range handlers {
		t.Run(handlerName, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet,
				"/api/system/controllers/"+handlerName+"/status?connectionId="+validID, nil)
			rec := httptest.NewRecorder()

			handler(rec, req, nil, nil, nil)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 for valid connectionId; body: %s", rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), validID) {
				t.Fatalf("expected response to reference valid connectionId %s, got: %s", validID, rec.Body.String())
			}
		})
	}
}

func TestBrokerConnectionSummary(t *testing.T) {
	h := newControllersStatusTestHandler(t)
	scheme := runtime.NewScheme()

	makeMachineCtx := func(brokerObj *unstructured.Unstructured) *kubernetes.MachineCtx {
		var objects []runtime.Object
		if brokerObj != nil {
			objects = append(objects, brokerObj)
		}
		dynClient := dynamicfake.NewSimpleDynamicClient(scheme, objects...)
		mctx := &kubernetes.MachineCtx{}
		mctx.SetClientset(&mesherykube.Client{
			DynamicKubeClient: dynClient,
		})
		return mctx
	}

	makeBrokerCR := func(connections map[string]interface{}) *unstructured.Unstructured {
		status := map[string]interface{}{
			"endpoint": map[string]interface{}{
				"internal": "meshery-broker.meshery.svc:4222",
			},
		}
		if connections != nil {
			status["connections"] = connections
		}
		return &unstructured.Unstructured{
			Object: map[string]interface{}{
				"apiVersion": "meshery.io/v1alpha1",
				"kind":       "Broker",
				"metadata": map[string]interface{}{
					"name":      "meshery-broker",
					"namespace": "meshery",
				},
				"status": status,
			},
		}
	}

	t.Run("populated connections with partial false", func(t *testing.T) {
		ctx := makeMachineCtx(makeBrokerCR(map[string]interface{}{
			"totalClients":      int64(5),
			"reachableReplicas": int64(3),
			"desiredReplicas":   int64(3),
			"partial":           false,
		}))
		got := h.brokerConnectionSummary(context.Background(), ctx)
		if got == nil {
			t.Fatal("expected non-nil BrokerConnectionSummary")
		}
		if got.TotalClients != 5 || got.ReachableReplicas != 3 || got.DesiredReplicas != 3 {
			t.Fatalf("unexpected counts: %+v", got)
		}
		if got.Partial == nil || *got.Partial {
			t.Fatalf("expected Partial=false, got %v", got.Partial)
		}
	})

	t.Run("partial connections when some replicas unreachable", func(t *testing.T) {
		ctx := makeMachineCtx(makeBrokerCR(map[string]interface{}{
			"totalClients":      int64(4),
			"reachableReplicas": int64(2),
			"desiredReplicas":   int64(3),
			"partial":           true,
		}))
		got := h.brokerConnectionSummary(context.Background(), ctx)
		if got == nil {
			t.Fatal("expected non-nil BrokerConnectionSummary")
		}
		if got.TotalClients != 4 || got.ReachableReplicas != 2 || got.DesiredReplicas != 3 {
			t.Fatalf("unexpected counts: %+v", got)
		}
		if got.Partial == nil || !*got.Partial {
			t.Fatalf("expected Partial=true, got %v", got.Partial)
		}
	})

	t.Run("total failure when zero replicas reachable", func(t *testing.T) {
		ctx := makeMachineCtx(makeBrokerCR(map[string]interface{}{
			"totalClients":      int64(0),
			"reachableReplicas": int64(0),
			"desiredReplicas":   int64(3),
			"partial":           true,
		}))
		got := h.brokerConnectionSummary(context.Background(), ctx)
		if got == nil {
			t.Fatal("expected non-nil BrokerConnectionSummary")
		}
		if got.TotalClients != 0 || got.ReachableReplicas != 0 || got.DesiredReplicas != 3 {
			t.Fatalf("unexpected counts: %+v", got)
		}
		if got.Partial == nil || !*got.Partial {
			t.Fatalf("expected Partial=true, got %v", got.Partial)
		}
	})

	t.Run("derives partial when partial field is omitted from status.connections", func(t *testing.T) {
		ctx := makeMachineCtx(makeBrokerCR(map[string]interface{}{
			"totalClients":      int64(0),
			"reachableReplicas": int64(0),
			"desiredReplicas":   int64(3),
		}))
		got := h.brokerConnectionSummary(context.Background(), ctx)
		if got == nil {
			t.Fatal("expected non-nil BrokerConnectionSummary")
		}
		if got.Partial == nil || !*got.Partial {
			t.Fatalf("expected derived Partial=true when reachableReplicas < desiredReplicas, got %v", got.Partial)
		}
	})

	t.Run("nil connections when older operator omits status.connections", func(t *testing.T) {
		ctx := makeMachineCtx(makeBrokerCR(nil))
		if got := h.brokerConnectionSummary(context.Background(), ctx); got != nil {
			t.Fatalf("expected nil summary for older operator, got %+v", got)
		}
	})

	t.Run("nil connections when machineCtx or client is nil", func(t *testing.T) {
		if got := h.brokerConnectionSummary(context.Background(), nil); got != nil {
			t.Fatalf("expected nil summary for nil MachineCtx, got %+v", got)
		}
		if got := h.brokerConnectionSummary(context.Background(), &kubernetes.MachineCtx{}); got != nil {
			t.Fatalf("expected nil summary for nil K8sClient, got %+v", got)
		}
	})
}
