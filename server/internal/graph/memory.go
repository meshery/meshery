package graph

import (
	"slices"
	"sync"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type entry struct {
	node        Node
	owners      []string // sorted UIDs, without duplicates
	ownersKnown bool
}

type cluster struct {
	entries map[string]entry
	// children maps an owner UID to the UIDs of the stored resources that name
	// it as an owner. The owner itself may not be stored yet.
	children map[string]map[string]struct{}
}

// unlink removes the edges from a resource's owners to it.
func (c *cluster) unlink(uid string) {
	for _, owner := range c.entries[uid].owners {
		delete(c.children[owner], uid)
		if len(c.children[owner]) == 0 {
			delete(c.children, owner)
		}
	}
}

// MemoryStore is a Store that keeps everything in memory. The zero value is
// ready to use.
type MemoryStore struct {
	mu       sync.RWMutex
	clusters map[string]*cluster
}

var _ Store = (*MemoryStore)(nil)

// NewMemoryStore returns an empty MemoryStore.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{}
}

// Upsert implements Store.
func (s *MemoryStore) Upsert(node Node, owners []metav1.OwnerReference) {
	if node.UID == "" || node.ClusterID == "" {
		return
	}

	ownersKnown := owners != nil
	ownerUIDs := make([]string, 0, len(owners))
	for _, owner := range owners {
		if owner.UID == "" {
			ownersKnown = false
			continue
		}
		ownerUIDs = append(ownerUIDs, string(owner.UID))
	}
	slices.Sort(ownerUIDs)
	ownerUIDs = slices.Compact(ownerUIDs)

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.clusters == nil {
		s.clusters = map[string]*cluster{}
	}
	c := s.clusters[node.ClusterID]
	if c == nil {
		c = &cluster{entries: map[string]entry{}, children: map[string]map[string]struct{}{}}
		s.clusters[node.ClusterID] = c
	}

	c.unlink(node.UID)
	c.entries[node.UID] = entry{node: node, owners: ownerUIDs, ownersKnown: ownersKnown}
	for _, owner := range ownerUIDs {
		if c.children[owner] == nil {
			c.children[owner] = map[string]struct{}{}
		}
		c.children[owner][node.UID] = struct{}{}
	}
}

// Delete implements Store.
func (s *MemoryStore) Delete(clusterID, uid string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	c := s.clusters[clusterID]
	if c == nil {
		return
	}
	c.unlink(uid)
	delete(c.entries, uid)
	if len(c.entries) == 0 {
		delete(s.clusters, clusterID)
	}
}

// DeleteCluster implements Store.
func (s *MemoryStore) DeleteCluster(clusterID string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	delete(s.clusters, clusterID)
}

// Owners implements Store.
func (s *MemoryStore) Owners(clusterID, uid string) ([]Node, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	c := s.clusters[clusterID]
	if c == nil {
		return nil, false
	}

	// A resource that is not stored reads as the zero entry: ownership unknown.
	resource := c.entries[uid]
	complete := resource.ownersKnown
	var owners []Node
	for _, ownerUID := range resource.owners {
		owner, stored := c.entries[ownerUID]
		if !stored {
			complete = false
			continue
		}
		owners = append(owners, owner.node)
	}
	return owners, complete
}

// Descendants implements Store. Resources at the same depth are sorted by UID.
func (s *MemoryStore) Descendants(clusterID, uid string, maxDepth int) []Node {
	s.mu.RLock()
	defer s.mu.RUnlock()

	c := s.clusters[clusterID]
	if c == nil {
		return nil
	}
	if _, stored := c.entries[uid]; !stored {
		return nil
	}

	var descendants []Node
	seen := map[string]struct{}{uid: {}} // stops on a cycle in bad data
	level := []string{uid}
	for depth := 1; len(level) > 0 && (maxDepth <= 0 || depth <= maxDepth); depth++ {
		var next []string
		for _, owner := range level {
			for child := range c.children[owner] {
				if _, visited := seen[child]; visited {
					continue
				}
				seen[child] = struct{}{}
				next = append(next, child)
			}
		}
		slices.Sort(next)
		for _, child := range next {
			descendants = append(descendants, c.entries[child].node)
		}
		level = next
	}
	return descendants
}
