package graph

import "testing"

func TestGraphStoreAndTraversal(t *testing.T) {
	store := NewStore()
	store.UpsertNode(Node{ID: "svc-1", Kind: "Service", Name: "web", Namespace: "default"})
	store.UpsertNode(Node{ID: "pod-1", Kind: "Pod", Name: "web-0", Namespace: "default"})
	store.UpsertNode(Node{ID: "pvc-1", Kind: "PersistentVolumeClaim", Name: "data-0", Namespace: "default"})

	store.AddEdge(Edge{ID: "e1", Kind: "selects", FromID: "svc-1", ToID: "pod-1"})
	store.AddEdge(Edge{ID: "e2", Kind: "mounts", FromID: "pod-1", ToID: "pvc-1"})

	neighbors := store.Neighbors("svc-1")
	if len(neighbors) != 1 || neighbors[0].ID != "pod-1" {
		t.Fatalf("expected [pod-1], got %+v", neighbors)
	}

	bfs := store.TraverseBFS("svc-1", 2)
	if len(bfs) != 2 {
		t.Fatalf("expected 2 reachable nodes, got %d", len(bfs))
	}
}
