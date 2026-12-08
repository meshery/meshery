package patterns

import (
	"context"
	"errors"
	"testing"

	"github.com/meshery/meshery/server/models/pattern/patterns/k8s"
	"github.com/meshery/meshkit/utils/kubernetes"
	"github.com/meshery/schemas/models/v1beta1/connection"
	"github.com/meshery/schemas/models/v1beta2/component"
)

func TestProcess_PreCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	comp := component.ComponentDefinition{
		DisplayName: "test-comp",
	}

	msgs, err := Process(
		ctx,
		[]string{},
		[]component.ComponentDefinition{comp},
		false,
		"test-pattern",
		nil,
		"test-user",
		nil,
		connection.Connection{Kind: "kubernetes"},
		false,
		false,
	)

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Process with pre-cancelled context returned error %v, want %v", err, context.Canceled)
	}

	if msgs != nil {
		t.Fatalf("Process with pre-cancelled context returned msgs %v, want nil", msgs)
	}
}

func TestDeploy_CancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	comp := component.ComponentDefinition{
		DisplayName: "test-comp",
	}

	err := k8s.Deploy(ctx, nil, comp, false)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Deploy with cancelled context returned error %v, want %v", err, context.Canceled)
	}
}

func TestBuildKubeClientsAndProcessWithClients(t *testing.T) {
	validConfig := `apiVersion: v1
kind: Config
clusters:
- cluster:
    server: https://127.0.0.1:6443
  name: test
contexts:
- context:
    cluster: test
    user: test
  name: test
current-context: test
users:
- name: test
  user:
    token: tok
`
	clients, err := BuildKubeClients([]string{validConfig, "{invalid"})
	if err == nil {
		t.Fatal("expected parse error for malformed kubeconfig alongside valid client")
	}
	if len(clients) != 1 || clients[0] == nil {
		t.Fatalf("expected 1 valid client to be built, got %d", len(clients))
	}

	msgs, err := ProcessWithClients(
		context.Background(),
		[]*kubernetes.Client{nil},
		[]component.ComponentDefinition{{DisplayName: "comp"}},
		false,
		"test-pattern",
		nil,
		"user",
		nil,
		connection.Connection{Kind: "kubernetes"},
		false,
		false,
	)
	if err != nil {
		t.Fatalf("ProcessWithClients with nil client failed: %v", err)
	}
	if len(msgs) != 0 {
		t.Fatalf("expected 0 messages for nil clients, got %d", len(msgs))
	}
}
