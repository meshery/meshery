package meshes

import (
	"context"
	"io"
	"net"
	"slices"
	"testing"
	"time"

	"google.golang.org/grpc"
)

// fakeAdapter is an in-process implementation of the MeshService gRPC server
// (the contract every Meshery adapter implements). It lets the adapter client
// be exercised end to end over a real connection without a live adapter. Each
// method returns a fixed, recognizable response so a test can assert that the
// request and response cross the wire intact.
type fakeAdapter struct {
	UnimplementedMeshServiceServer
}

func (fakeAdapter) MeshName(context.Context, *MeshNameRequest) (*MeshNameResponse, error) {
	return &MeshNameResponse{Name: "fake-adapter"}, nil
}

func (fakeAdapter) MeshVersions(context.Context, *MeshVersionsRequest) (*MeshVersionsResponse, error) {
	return &MeshVersionsResponse{Version: []string{"v1.0.0", "v1.1.0"}}, nil
}

func (fakeAdapter) ApplyOperation(_ context.Context, req *ApplyRuleRequest) (*ApplyRuleResponse, error) {
	// Echo the operation id so the test can confirm request fields arrive.
	return &ApplyRuleResponse{OperationId: req.GetOperationId()}, nil
}

func (fakeAdapter) SupportedOperations(context.Context, *SupportedOperationsRequest) (*SupportedOperationsResponse, error) {
	return &SupportedOperationsResponse{
		Ops: []*SupportedOperation{{Key: "install", Value: "Install", Category: OpCategory_INSTALL}},
	}, nil
}

func (fakeAdapter) Provision(_ context.Context, req *ProvisionRequest) (*ProvisionResponse, error) {
	// Echo the username so the test can confirm request fields arrive.
	return &ProvisionResponse{Message: "provisioned:" + req.GetUsername()}, nil
}

func (fakeAdapter) ComponentInfo(context.Context, *ComponentInfoRequest) (*ComponentInfoResponse, error) {
	return &ComponentInfoResponse{
		Type:    "adapter",
		Name:    "fake",
		Version: "v0.1.0",
		GitSha:  "deadbeef",
	}, nil
}

func (fakeAdapter) StreamEvents(_ *EventsRequest, stream grpc.ServerStreamingServer[EventsResponse]) error {
	events := []*EventsResponse{
		{EventType: EventType_INFO, Summary: "started"},
		{EventType: EventType_ERROR, Summary: "failed", ErrorCode: "ERR123"},
	}
	for _, e := range events {
		if err := stream.Send(e); err != nil {
			return err
		}
	}
	return nil
}

// startFakeAdapter starts fakeAdapter on a loopback listener and returns its
// address. The server is stopped when the test finishes.
func startFakeAdapter(t *testing.T) string {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := grpc.NewServer()
	RegisterMeshServiceServer(srv, fakeAdapter{})
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	return lis.Addr().String()
}

// newTestClient dials the fake adapter through the real CreateClient path.
func newTestClient(t *testing.T, addr string) *MeshClient {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	c, err := CreateClient(ctx, addr)
	if err != nil {
		t.Fatalf("CreateClient(%q): %v", addr, err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// callCtx returns a short-lived context for a single RPC.
func callCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func TestConformance_MeshName(t *testing.T) {
	c := newTestClient(t, startFakeAdapter(t))
	resp, err := c.MClient.MeshName(callCtx(t), &MeshNameRequest{})
	if err != nil {
		t.Fatalf("MeshName: %v", err)
	}
	if got := resp.GetName(); got != "fake-adapter" {
		t.Errorf("name = %q, want %q", got, "fake-adapter")
	}
}

func TestConformance_MeshVersions(t *testing.T) {
	c := newTestClient(t, startFakeAdapter(t))
	resp, err := c.MClient.MeshVersions(callCtx(t), &MeshVersionsRequest{})
	if err != nil {
		t.Fatalf("MeshVersions: %v", err)
	}
	if want := []string{"v1.0.0", "v1.1.0"}; !slices.Equal(resp.GetVersion(), want) {
		t.Errorf("versions = %v, want %v", resp.GetVersion(), want)
	}
}

func TestConformance_ApplyOperation(t *testing.T) {
	c := newTestClient(t, startFakeAdapter(t))
	resp, err := c.MClient.ApplyOperation(callCtx(t), &ApplyRuleRequest{OperationId: "op-42"})
	if err != nil {
		t.Fatalf("ApplyOperation: %v", err)
	}
	if got := resp.GetOperationId(); got != "op-42" {
		t.Errorf("operation id = %q, want %q", got, "op-42")
	}
}

func TestConformance_SupportedOperations(t *testing.T) {
	c := newTestClient(t, startFakeAdapter(t))
	resp, err := c.MClient.SupportedOperations(callCtx(t), &SupportedOperationsRequest{})
	if err != nil {
		t.Fatalf("SupportedOperations: %v", err)
	}
	ops := resp.GetOps()
	if len(ops) != 1 || ops[0].GetKey() != "install" || ops[0].GetValue() != "Install" || ops[0].GetCategory() != OpCategory_INSTALL {
		t.Errorf("unexpected ops: %+v", ops)
	}
}

func TestConformance_Provision(t *testing.T) {
	c := newTestClient(t, startFakeAdapter(t))
	resp, err := c.MClient.Provision(callCtx(t), &ProvisionRequest{Username: "alice"})
	if err != nil {
		t.Fatalf("Provision: %v", err)
	}
	if got := resp.GetMessage(); got != "provisioned:alice" {
		t.Errorf("message = %q, want %q", got, "provisioned:alice")
	}
}

func TestConformance_ComponentInfo(t *testing.T) {
	c := newTestClient(t, startFakeAdapter(t))
	resp, err := c.MClient.ComponentInfo(callCtx(t), &ComponentInfoRequest{})
	if err != nil {
		t.Fatalf("ComponentInfo: %v", err)
	}
	if resp.GetType() != "adapter" || resp.GetName() != "fake" ||
		resp.GetVersion() != "v0.1.0" || resp.GetGitSha() != "deadbeef" {
		t.Errorf("unexpected component info: %+v", resp)
	}
}

func TestConformance_StreamEvents(t *testing.T) {
	c := newTestClient(t, startFakeAdapter(t))
	stream, err := c.MClient.StreamEvents(callCtx(t), &EventsRequest{})
	if err != nil {
		t.Fatalf("StreamEvents: %v", err)
	}
	var got []*EventsResponse
	for {
		ev, err := stream.Recv()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("Recv: %v", err)
		}
		got = append(got, ev)
	}
	if len(got) != 2 {
		t.Fatalf("received %d events, want 2", len(got))
	}
	if got[0].GetEventType() != EventType_INFO || got[0].GetSummary() != "started" {
		t.Errorf("event[0] = %+v; want INFO/started", got[0])
	}
	if got[1].GetEventType() != EventType_ERROR || got[1].GetSummary() != "failed" || got[1].GetErrorCode() != "ERR123" {
		t.Errorf("event[1] = %+v; want ERROR/failed/ERR123", got[1])
	}
}
