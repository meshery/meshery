package planner

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/meshery/schemas/models/v1beta2/component"
)

// Graph represents the graph data structure
type Graph struct {
	Nodes map[string]*Node
	Edges map[string][]string

	sync.RWMutex
}

// Node is a graph node
type Node struct {
	Data component.ComponentDefinition
}

// NewGraph creates a new instance of the graph and returns a pointer to it
func NewGraph() *Graph {
	return &Graph{
		Nodes: make(map[string]*Node),
		Edges: make(map[string][]string),
	}
}

// VisitFn is the function definition for the visitor function
type VisitFn func(ctx context.Context, name string, node component.ComponentDefinition) bool

// WithheldFn is the function definition invoked for a node that is never
// visited because a node it depends on did not succeed. failedDependency names
// that node.
type WithheldFn func(name string, node component.ComponentDefinition, failedDependency string)

// AddNode adds a node to the graph
func (g *Graph) AddNode(name string, data component.ComponentDefinition) *Graph {
	g.Lock()
	defer g.Unlock()

	g.Nodes[name] = &Node{
		Data: data,
	}

	return g
}

// AddEdge adds edge from source to destination nodes
//
// These edges are unidirectional, hence for bidirectional
// edges this method needs to be called twice
func (g *Graph) AddEdge(src, dest string) *Graph {
	g.Lock()
	defer g.Unlock()

	if g.Edges[src] == nil {
		g.Edges[src] = make([]string, 0)
	}

	// Add iff it doesn't already exists
	exists := false
	for _, edge := range g.Edges[src] {
		if dest == edge {
			exists = true
			break
		}
	}

	if !exists {
		g.Edges[src] = append(g.Edges[src], dest)
	}

	return g
}

// reaches returns true if the edges lead from src to dest
func (g *Graph) reaches(src, dest string) bool {
	g.RLock()
	defer g.RUnlock()

	seen := map[string]bool{src: true}
	for pending := []string{src}; len(pending) > 0; pending = pending[1:] {
		for _, next := range g.Edges[pending[0]] {
			if next == dest {
				return true
			}
			if !seen[next] {
				seen[next] = true
				pending = append(pending, next)
			}
		}
	}

	return false
}

// DetectCycle will return true if there is a cycle
// in the graph
func (g *Graph) DetectCycle() (bool, error) {
	sorted, err := g.topologicalSort(nil)
	if err != nil {
		return false, err
	}

	return !sorted, nil
}

// Traverse traverses the graph in topological sorted order
// and executes the visit function on each visited node
func (g *Graph) Traverse(fn VisitFn) error {
	_, err := g.topologicalSort(fn)
	return err
}

func (g *Graph) topologicalSort(fn VisitFn) (bool, error) {
	g.RLock()
	defer g.RUnlock()

	indegree := map[string]int{}
	for node := range g.Nodes {
		indegree[node] = 0
	}

	for node := range g.Nodes {
		for _, edgeNode := range g.Edges[node] {
			if _, known := g.Nodes[edgeNode]; !known {
				return false, ErrUnknownPlanNode(edgeNode, fmt.Sprintf("the dependency %s -> %s", node, edgeNode))
			}

			indegree[edgeNode]++
		}
	}

	// Hold all the vertices with 0 degree
	var queue Queue
	for v, degree := range indegree {
		if degree == 0 {
			queue.Enqueue(v)
		}
	}

	var vertexCount int64
	for {
		v, ok := queue.Dequeue()
		if !ok {
			break
		}

		node, known := g.Nodes[v]
		if !known {
			return false, ErrUnknownPlanNode(v, "the execution plan")
		}

		if fn != nil {
			if ok := fn(context.Background(), v, node.Data); !ok {
				return false, nil
			}
		}

		atomic.AddInt64(&vertexCount, 1)

		for _, node := range g.Edges[v] {
			indegree[node]--

			if indegree[node] == 0 {
				queue.Enqueue(node)
			}
		}
	}

	return vertexCount == int64(g.Order()), nil
}

// Order returns the count for number of edges
func (g *Graph) Order() int {
	return len(g.Nodes)
}

// Visit visits each node in the graph but does not keep
// track of the pre-visited nodes
func (g *Graph) Visit(fn VisitFn) error {
	for node := range g.Nodes {
		for _, edgeNode := range g.Edges[node] {
			target, known := g.Nodes[edgeNode]
			if !known {
				return ErrUnknownPlanNode(edgeNode, fmt.Sprintf("the dependency %s -> %s", node, edgeNode))
			}

			fn(context.Background(), edgeNode, target.Data)
		}
	}

	return nil
}

// FindCycle returns the components that form a dependency cycle, as an ordered
// path with the first component repeated at the end (for example A -> B -> C ->
// A), or nil when the graph is acyclic. DetectCycle stays the fast yes/no
// check; FindCycle is used to explain a detected cycle to the user. Unknown
// dependency targets are skipped here because topologicalSort already reports
// them separately.
func (g *Graph) FindCycle() []string {
	g.RLock()
	defer g.RUnlock()

	const (
		white = 0
		gray  = 1
		black = 2
	)
	color := make(map[string]int, len(g.Nodes))
	parent := make(map[string]string, len(g.Nodes))

	var cycle []string
	var visit func(u string) bool
	visit = func(u string) bool {
		color[u] = gray
		for _, v := range g.Edges[u] {
			if _, known := g.Nodes[v]; !known {
				continue
			}
			switch color[v] {
			case white:
				parent[v] = u
				if visit(v) {
					return true
				}
			case gray:
				// Back edge u -> v closes the cycle v -> ... -> u -> v.
				path := []string{u}
				for x := u; x != v; x = parent[x] {
					path = append(path, parent[x])
				}
				for i, j := 0, len(path)-1; i < j; i, j = i+1, j-1 {
					path[i], path[j] = path[j], path[i]
				}
				cycle = append(path, v)
				return true
			}
		}
		color[u] = black
		return false
	}

	for node := range g.Nodes {
		if color[node] == white && visit(node) {
			return cycle
		}
	}
	return nil
}

// FindCycleLabels returns the detected dependency cycle rendered with each
// component's display name instead of its internal node ID, so the error names
// what the user sees in the design rather than an opaque UUID. It falls back to
// the node ID when a component has no display name, and when two components in
// the cycle share a display name it appends a short node ID so they remain
// distinguishable. It returns nil when there is no cycle.
func (g *Graph) FindCycleLabels() []string {
	cycle := g.FindCycle()
	if cycle == nil {
		return nil
	}

	g.RLock()
	defer g.RUnlock()

	// The cycle is a closed path with the first node repeated at the end;
	// count each distinct node once so a unique starting name is not treated
	// as a duplicate and wrongly given a short-ID suffix.
	counts := make(map[string]int, len(cycle))
	idsByName := make(map[string][]string, len(cycle))
	for _, id := range cycle[:len(cycle)-1] {
		if name := g.displayName(id); name != "" {
			counts[name]++
			idsByName[name] = append(idsByName[name], id)
		}
	}

	labels := make([]string, len(cycle))
	for i, id := range cycle {
		name := g.displayName(id)
		switch {
		case name == "":
			labels[i] = id
		case counts[name] > 1:
			labels[i] = fmt.Sprintf("%s (%s)", name, distinctShortID(id, idsByName[name]))
		default:
			labels[i] = name
		}
	}
	return labels
}

// displayName returns the display name recorded for node id, or an empty string
// when the node is unknown or carries no display name. Callers must hold at
// least a read lock on the graph.
func (g *Graph) displayName(id string) string {
	if n, ok := g.Nodes[id]; ok {
		return string(n.Data.DisplayName)
	}
	return ""
}

// shortID returns a short, stable prefix of a node ID, used to tell apart two
// components in a cycle that share a display name.
func distinctShortID(id string, ids []string) string {
	length := 8
	for length < len(id) {
		unique := true
		for _, other := range ids {
			if other != id && len(other) >= length && other[:length] == id[:length] {
				unique = false
				break
			}
		}
		if unique {
			return id[:length]
		}
		length++
	}
	return id
}
