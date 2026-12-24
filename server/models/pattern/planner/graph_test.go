package planner

import (
	"context"
	"strings"
	"testing"

	"github.com/meshery/schemas/models/v1beta2/component"
)

func TestGraph_DetectCycle(t *testing.T) {
	type fields struct {
		Nodes map[string]*Node
		Edges map[string][]string
	}
	tests := []struct {
		name   string
		fields fields
		want   bool
	}{
		{
			name: "Cycle does not exists when the graph is disconnected",
			fields: fields{
				Nodes: map[string]*Node{
					"1": {},
					"2": {},
					"3": {},
					"4": {},
				},
				Edges: map[string][]string{},
			},
			want: false,
		},
		{
			name: "Cycle does not exists when the graph is connected",
			fields: fields{
				Nodes: map[string]*Node{
					"1": {},
					"2": {},
					"3": {},
					"4": {},
				},
				Edges: map[string][]string{
					"1": {"2", "3"},
					"3": {"4"},
				},
			},
			want: false,
		},
		{
			name: "Cycle exists when the graph is connected",
			fields: fields{
				Nodes: map[string]*Node{
					"1": {},
					"2": {},
					"3": {},
					"4": {},
				},
				Edges: map[string][]string{
					"1": {"2", "3"},
					"3": {"1"},
				},
			},
			want: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := NewGraph()

			// Add nodes
			for node, val := range tt.fields.Nodes {
				g.AddNode(node, val.Data)
			}

			// Add edges
			for src, dests := range tt.fields.Edges {
				for _, dest := range dests {
					g.AddEdge(src, dest)
				}
			}

			got, err := g.DetectCycle()
			if err != nil {
				t.Fatalf("Graph.DetectCycle() returned an unexpected error: %v", err)
			}

			if got != tt.want {
				t.Errorf("Graph.DetectCycle() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestGraph_EmptyVertexName(t *testing.T) {
	g := NewGraph()
	g.AddNode("", component.ComponentDefinition{})

	cycle, err := g.DetectCycle()
	if err != nil {
		t.Fatalf("DetectCycle returned unexpected error: %v", err)
	}
	if cycle {
		t.Errorf("DetectCycle returned true for single node with empty name, want false")
	}

	var visited []string
	err = g.Traverse(func(_ context.Context, v string, _ component.ComponentDefinition) bool {
		visited = append(visited, v)
		return true
	})
	if err != nil {
		t.Fatalf("Traverse returned unexpected error: %v", err)
	}
	if len(visited) != 1 || visited[0] != "" {
		t.Errorf("expected visited [\"\"], got %v", visited)
	}
}

func TestGraph_DetectCycle_RejectsUnknownTargetNode(t *testing.T) {
	g := NewGraph()
	g.AddNode("nodeA", component.ComponentDefinition{})
	g.AddEdge("nodeA", "nonExistent")

	_, err := g.DetectCycle()
	if err == nil {
		t.Fatal("expected error when edge points to an unknown node, got nil")
	}
}

func BenchmarkGraph_DetectCycle(b *testing.B) {
	g := NewGraph()
	for i := 0; i < 50; i++ {
		g.AddNode(string(rune('A'+i)), component.ComponentDefinition{
			DisplayName: "benchmark-component",
		})
	}
	for i := 0; i < 49; i++ {
		g.AddEdge(string(rune('A'+i)), string(rune('A'+i+1)))
	}

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		hasCycle, err := g.DetectCycle()
		if err != nil || hasCycle {
			b.Fatalf("unexpected result: cycle=%v, err=%v", hasCycle, err)
		}
	}
}

func TestGraph_FindCycle(t *testing.T) {
	acyclic := NewGraph()
	for _, n := range []string{"a", "b", "c"} {
		acyclic.AddNode(n, component.ComponentDefinition{})
	}
	acyclic.AddEdge("a", "b").AddEdge("b", "c")
	if got := acyclic.FindCycle(); got != nil {
		t.Fatalf("FindCycle() on an acyclic graph = %v, want nil", got)
	}

	cyclic := NewGraph()
	for _, n := range []string{"a", "b", "c"} {
		cyclic.AddNode(n, component.ComponentDefinition{})
	}
	cyclic.AddEdge("a", "b").AddEdge("b", "c").AddEdge("c", "a")

	cycle := cyclic.FindCycle()
	if cycle == nil {
		t.Fatal("FindCycle() on a cyclic graph = nil, want a cycle")
	}
	if len(cycle) < 2 || cycle[0] != cycle[len(cycle)-1] {
		t.Fatalf("FindCycle() = %v, want a closed path (first element repeated at the end)", cycle)
	}
	seen := map[string]bool{}
	for _, n := range cycle[:len(cycle)-1] {
		seen[n] = true
	}
	for _, n := range []string{"a", "b", "c"} {
		if !seen[n] {
			t.Errorf("FindCycle() = %v, missing node %q", cycle, n)
		}
	}
	for i := 0; i < len(cycle)-1; i++ {
		if !cycleHasEdge(cyclic, cycle[i], cycle[i+1]) {
			t.Errorf("FindCycle() = %v, %q -> %q is not an edge", cycle, cycle[i], cycle[i+1])
		}
	}

	// Self-loop: a single component that depends on itself.
	selfLoop := NewGraph()
	selfLoop.AddNode("a", component.ComponentDefinition{})
	selfLoop.AddEdge("a", "a")
	if got := selfLoop.FindCycle(); len(got) != 2 || got[0] != "a" || got[1] != "a" {
		t.Fatalf("FindCycle() on a self-loop = %v, want [a a]", got)
	}

	// A cycle in a component disconnected from an acyclic component exercises the
	// outer loop over g.Nodes starting a fresh DFS from an unvisited node.
	disconnected := NewGraph()
	for _, n := range []string{"x", "y", "p", "q", "r"} {
		disconnected.AddNode(n, component.ComponentDefinition{})
	}
	disconnected.AddEdge("x", "y")
	disconnected.AddEdge("p", "q").AddEdge("q", "r").AddEdge("r", "p")

	dcycle := disconnected.FindCycle()
	if dcycle == nil {
		t.Fatal("FindCycle() on a disconnected cyclic graph = nil, want a cycle")
	}
	if dcycle[0] != dcycle[len(dcycle)-1] {
		t.Fatalf("FindCycle() = %v, want a closed path", dcycle)
	}
	members := map[string]bool{}
	for _, n := range dcycle[:len(dcycle)-1] {
		members[n] = true
	}
	for _, n := range []string{"p", "q", "r"} {
		if !members[n] {
			t.Errorf("FindCycle() = %v, missing node %q from the disconnected cycle", dcycle, n)
		}
	}
	for _, n := range []string{"x", "y"} {
		if members[n] {
			t.Errorf("FindCycle() = %v, acyclic node %q should not appear in the cycle", dcycle, n)
		}
	}
}

func cycleHasEdge(g *Graph, src, dst string) bool {
	for _, e := range g.Edges[src] {
		if e == dst {
			return true
		}
	}
	return false
}

func TestGraph_FindCycleLabels(t *testing.T) {
	t.Run("maps IDs to display names", func(t *testing.T) {
		g := NewGraph()
		ids := []string{
			"3f2a7c10-0000-0000-0000-000000000001",
			"9c1b4d20-0000-0000-0000-000000000002",
			"7e5f6a30-0000-0000-0000-000000000003",
		}
		names := []string{"nginx", "redis", "postgres"}
		for i, id := range ids {
			g.AddNode(id, component.ComponentDefinition{DisplayName: names[i]})
		}
		g.AddEdge(ids[0], ids[1]).AddEdge(ids[1], ids[2]).AddEdge(ids[2], ids[0])

		labels := g.FindCycleLabels()
		if labels == nil {
			t.Fatal("FindCycleLabels() = nil, want a cycle")
		}
		// Closed path: the first node is repeated at the end.
		if len(labels) != 4 || labels[0] != labels[len(labels)-1] {
			t.Fatalf("FindCycleLabels() = %v, want a closed 4-element path", labels)
		}
		gotNames := append([]string(nil), labels[:len(labels)-1]...)
		for i := range gotNames {
			for j := i + 1; j < len(gotNames); j++ {
				if gotNames[j] < gotNames[i] {
					gotNames[i], gotNames[j] = gotNames[j], gotNames[i]
				}
			}
		}
		wantNames := append([]string(nil), names...)
		for i := range wantNames {
			for j := i + 1; j < len(wantNames); j++ {
				if wantNames[j] < wantNames[i] {
					wantNames[i], wantNames[j] = wantNames[j], wantNames[i]
				}
			}
		}
		if strings.Join(gotNames, ",") != strings.Join(wantNames, ",") {
			t.Errorf("FindCycleLabels() = %v, want exactly %v without ID suffixes", gotNames, wantNames)
		}
		// Raw UUIDs must never leak into the message.
		joined := strings.Join(labels, " -> ")
		for _, id := range ids {
			if strings.Contains(joined, id) {
				t.Errorf("FindCycleLabels() = %q, should not expose raw node ID %q", joined, id)
			}
		}
	})

	t.Run("falls back to the ID when a display name is empty", func(t *testing.T) {
		g := NewGraph()
		noName := "aaaaaaaa-0000-0000-0000-000000000000"
		named := "bbbbbbbb-0000-0000-0000-000000000000"
		g.AddNode(noName, component.ComponentDefinition{})
		g.AddNode(named, component.ComponentDefinition{DisplayName: "cache"})
		g.AddEdge(noName, named).AddEdge(named, noName)

		joined := strings.Join(g.FindCycleLabels(), " -> ")
		if !strings.Contains(joined, noName) {
			t.Errorf("FindCycleLabels() = %q, want fallback to ID %q for the empty display name", joined, noName)
		}
		if !strings.Contains(joined, "cache") {
			t.Errorf("FindCycleLabels() = %q, missing display name %q", joined, "cache")
		}
	})

	t.Run("disambiguates duplicate display names with a short ID", func(t *testing.T) {
		g := NewGraph()
		first := "11111111-0000-0000-0000-000000000000"
		second := "22222222-0000-0000-0000-000000000000"
		g.AddNode(first, component.ComponentDefinition{DisplayName: "database"})
		g.AddNode(second, component.ComponentDefinition{DisplayName: "database"})
		g.AddEdge(first, second).AddEdge(second, first)

		joined := strings.Join(g.FindCycleLabels(), " -> ")
		if !strings.Contains(joined, "database ("+first[:8]+")") ||
			!strings.Contains(joined, "database ("+second[:8]+")") {
			t.Errorf("FindCycleLabels() = %q, want both shared names suffixed with a short ID", joined)
		}
	})

	t.Run("extends colliding short IDs until duplicate names are distinct", func(t *testing.T) {
		g := NewGraph()
		first := "12345678a-0000-0000-0000-000000000000"
		second := "12345678b-0000-0000-0000-000000000000"
		g.AddNode(first, component.ComponentDefinition{DisplayName: "database"})
		g.AddNode(second, component.ComponentDefinition{DisplayName: "database"})
		g.AddEdge(first, second).AddEdge(second, first)

		labels := g.FindCycleLabels()
		unique := map[string]bool{}
		for _, label := range labels[:len(labels)-1] {
			unique[label] = true
		}
		if len(unique) != 2 || !unique["database (12345678a)"] || !unique["database (12345678b)"] {
			t.Errorf("FindCycleLabels() = %v, want distinct labels using the ninth ID character", labels)
		}
	})
}
