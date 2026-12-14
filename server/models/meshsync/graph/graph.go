package graph

import (
	"maps"
	"sync"
)

// Node represents a discovered Kubernetes or Meshery resource in the topology graph.
type Node struct {
	ID         string
	Kind       string
	Name       string
	Namespace  string
	Labels     map[string]string
	Attributes map[string]string
}

// Edge represents a semantic relationship between two nodes (e.g. Service -> Pod).
type Edge struct {
	ID     string
	Kind   string
	FromID string
	ToID   string
}

// Store is a thread-safe in-memory graph datastore for MeshSync topology traversal.
type Store struct {
	mu    sync.RWMutex
	nodes map[string]Node
	edges map[string]Edge
	out   map[string][]string
	in    map[string][]string
}

// NewStore creates an initialized graph Store.
func NewStore() *Store {
	return &Store{
		nodes: make(map[string]Node),
		edges: make(map[string]Edge),
		out:   make(map[string][]string),
		in:    make(map[string][]string),
	}
}

// UpsertNode inserts or updates a node in the graph.
func (s *Store) UpsertNode(n Node) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n.Labels = maps.Clone(n.Labels)
	n.Attributes = maps.Clone(n.Attributes)
	s.nodes[n.ID] = n
}

// AddEdge adds a directed relationship edge between two nodes.
func (s *Store) AddEdge(e Edge) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.edges[e.ID]; exists {
		return
	}
	s.edges[e.ID] = e
	s.out[e.FromID] = append(s.out[e.FromID], e.ID)
	s.in[e.ToID] = append(s.in[e.ToID], e.ID)
}

// Neighbors returns all nodes directly reachable from nodeID via outgoing edges.
func (s *Store) Neighbors(nodeID string) []Node {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var res []Node
	for _, eid := range s.out[nodeID] {
		e := s.edges[eid]
		if n, ok := s.nodes[e.ToID]; ok {
			n.Labels = maps.Clone(n.Labels)
			n.Attributes = maps.Clone(n.Attributes)
			res = append(res, n)
		}
	}
	return res
}

// TraverseBFS returns all nodes reachable from startID up to maxDepth hops.
// A non-positive maxDepth means unlimited depth.
func (s *Store) TraverseBFS(startID string, maxDepth int) []Node {
	s.mu.RLock()
	defer s.mu.RUnlock()

	visited := map[string]bool{startID: true}
	type item struct {
		id    string
		depth int
	}
	queue := []item{{id: startID, depth: 0}}
	var result []Node

	for len(queue) > 0 {
		curr := queue[0]
		queue = queue[1:]
		if maxDepth > 0 && curr.depth >= maxDepth {
			continue
		}
		for _, eid := range s.out[curr.id] {
			e := s.edges[eid]
			if visited[e.ToID] {
				continue
			}
			visited[e.ToID] = true
			if n, ok := s.nodes[e.ToID]; ok {
				n.Labels = maps.Clone(n.Labels)
				n.Attributes = maps.Clone(n.Attributes)
				result = append(result, n)
				queue = append(queue, item{id: e.ToID, depth: curr.depth + 1})
			}
		}
	}
	return result
}
