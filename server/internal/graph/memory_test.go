package graph

import (
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

const testCluster = "cluster-a"

func node(uid string) Node {
	return Node{ClusterID: testCluster, UID: uid, Name: "name-" + uid}
}

// ownedBy always returns a non-nil slice, so ownedBy() means "no owner".
func ownedBy(uids ...string) []metav1.OwnerReference {
	refs := []metav1.OwnerReference{}
	for _, uid := range uids {
		refs = append(refs, metav1.OwnerReference{UID: types.UID(uid)})
	}
	return refs
}

func uids(nodes []Node) []string {
	result := []string{}
	for _, n := range nodes {
		result = append(result, n.UID)
	}
	return result
}

// deploymentStore holds deploy -> rs -> pod-1, pod-2.
func deploymentStore() *MemoryStore {
	s := NewMemoryStore()
	s.Upsert(node("deploy"), ownedBy())
	s.Upsert(node("rs"), ownedBy("deploy"))
	s.Upsert(node("pod-1"), ownedBy("rs"))
	s.Upsert(node("pod-2"), ownedBy("rs"))
	return s
}

func TestOwners(t *testing.T) {
	tests := []struct {
		name         string
		change       func(s *MemoryStore)
		uid          string
		wantOwners   []string
		wantComplete bool
	}{
		{name: "direct owner only", uid: "pod-1", wantOwners: []string{"rs"}, wantComplete: true},
		{name: "no owner", uid: "deploy", wantOwners: []string{}, wantComplete: true},
		{name: "resource is not stored", uid: "missing", wantOwners: []string{}},
		{
			name:       "ownership is not known yet",
			change:     func(s *MemoryStore) { s.Upsert(node("old"), nil) },
			uid:        "old",
			wantOwners: []string{},
		},
		{
			name: "ownership becomes known",
			change: func(s *MemoryStore) {
				s.Upsert(node("old"), nil)
				s.Upsert(node("old"), ownedBy("deploy"))
			},
			uid:          "old",
			wantOwners:   []string{"deploy"},
			wantComplete: true,
		},
		{
			name:       "one of two owners is not stored",
			change:     func(s *MemoryStore) { s.Upsert(node("shared"), ownedBy("unseen", "deploy")) },
			uid:        "shared",
			wantOwners: []string{"deploy"},
		},
		{
			name:         "the same owner twice",
			change:       func(s *MemoryStore) { s.Upsert(node("twice"), ownedBy("rs", "deploy", "rs")) },
			uid:          "twice",
			wantOwners:   []string{"deploy", "rs"},
			wantComplete: true,
		},
		{
			name:       "only owner has no UID",
			change:     func(s *MemoryStore) { s.Upsert(node("malformed"), ownedBy("")) },
			uid:        "malformed",
			wantOwners: []string{},
		},
		{
			name:       "one of two owners has no UID",
			change:     func(s *MemoryStore) { s.Upsert(node("malformed"), ownedBy("", "deploy")) },
			uid:        "malformed",
			wantOwners: []string{"deploy"},
		},
		{
			name:       "owner is deleted",
			change:     func(s *MemoryStore) { s.Delete(testCluster, "rs") },
			uid:        "pod-1",
			wantOwners: []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := deploymentStore()
			if tt.change != nil {
				tt.change(s)
			}
			owners, complete := s.Owners(testCluster, tt.uid)
			assert.Equal(t, tt.wantOwners, uids(owners))
			assert.Equal(t, tt.wantComplete, complete)
		})
	}
}

func TestDescendants(t *testing.T) {
	tests := []struct {
		name     string
		change   func(s *MemoryStore)
		uid      string
		maxDepth int
		want     []string
	}{
		{name: "any depth, nearest first", uid: "deploy", want: []string{"rs", "pod-1", "pod-2"}},
		{name: "depth 1", uid: "deploy", maxDepth: 1, want: []string{"rs"}},
		{name: "depth 2", uid: "deploy", maxDepth: 2, want: []string{"rs", "pod-1", "pod-2"}},
		{name: "owns nothing", uid: "pod-1", want: []string{}},
		{name: "resource is not stored", uid: "missing", want: []string{}},
		{
			name:   "root is not stored but is named as an owner",
			change: func(s *MemoryStore) { s.Upsert(node("waiting"), ownedBy("unseen")) },
			uid:    "unseen",
			want:   []string{},
		},
		{
			name: "owner arrives after its child",
			change: func(s *MemoryStore) {
				s.Upsert(node("early"), ownedBy("late"))
				s.Upsert(node("late"), ownedBy())
			},
			uid:  "late",
			want: []string{"early"},
		},
		{
			name:   "child is deleted",
			change: func(s *MemoryStore) { s.Delete(testCluster, "pod-1") },
			uid:    "deploy",
			want:   []string{"rs", "pod-2"},
		},
		{
			name: "middle resource is deleted and comes back",
			change: func(s *MemoryStore) {
				s.Delete(testCluster, "rs")
				s.Upsert(node("rs"), ownedBy("deploy"))
			},
			uid:  "deploy",
			want: []string{"rs", "pod-1", "pod-2"},
		},
		{
			name:   "resource is orphaned",
			change: func(s *MemoryStore) { s.Upsert(node("rs"), ownedBy()) },
			uid:    "deploy",
			want:   []string{},
		},
		{
			name: "resource moves to another owner",
			change: func(s *MemoryStore) {
				s.Upsert(node("rs-2"), ownedBy("deploy"))
				s.Upsert(node("pod-1"), ownedBy("rs-2"))
			},
			uid:  "rs",
			want: []string{"pod-2"},
		},
		{
			name:   "reached through two owners, returned once",
			change: func(s *MemoryStore) { s.Upsert(node("pod-1"), ownedBy("rs", "deploy")) },
			uid:    "deploy",
			want:   []string{"pod-1", "rs", "pod-2"},
		},
		{
			name:   "cycle",
			change: func(s *MemoryStore) { s.Upsert(node("deploy"), ownedBy("pod-1")) },
			uid:    "deploy",
			want:   []string{"rs", "pod-1", "pod-2"},
		},
		{
			name:   "owns itself",
			change: func(s *MemoryStore) { s.Upsert(node("self"), ownedBy("self")) },
			uid:    "self",
			want:   []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := deploymentStore()
			if tt.change != nil {
				tt.change(s)
			}
			assert.Equal(t, tt.want, uids(s.Descendants(testCluster, tt.uid, tt.maxDepth)))
		})
	}
}

func TestRecreatedResourceIsADifferentNode(t *testing.T) {
	s := deploymentStore()
	recreated := node("rs-new")
	recreated.Name = node("rs").Name
	s.Upsert(recreated, ownedBy("deploy"))
	s.Delete(testCluster, "rs")

	assert.Equal(t, []Node{recreated}, s.Descendants(testCluster, "deploy", 0))
}

func TestClustersStaySeparate(t *testing.T) {
	const otherCluster = "cluster-b"
	s := deploymentStore()
	other := Node{ClusterID: otherCluster, UID: "deploy", Name: "other"}
	s.Upsert(other, ownedBy())
	s.Upsert(Node{ClusterID: otherCluster, UID: "pod-1"}, ownedBy("deploy"))
	s.Upsert(Node{ClusterID: otherCluster, UID: "pod-3"}, ownedBy("rs"))

	assert.Equal(t, []string{"pod-1"}, uids(s.Descendants(otherCluster, "deploy", 0)))
	assert.Equal(t, []string{"rs", "pod-1", "pod-2"}, uids(s.Descendants(testCluster, "deploy", 0)))

	owners, complete := s.Owners(otherCluster, "pod-3")
	assert.Empty(t, owners, "rs exists only in the first cluster")
	assert.False(t, complete)

	s.DeleteCluster(testCluster)
	assert.Empty(t, s.Descendants(testCluster, "deploy", 0))
	owners, complete = s.Owners(otherCluster, "pod-1")
	assert.Equal(t, []Node{other}, owners)
	assert.True(t, complete)
}

// Meshery rebuilds the store from the database when it starts, and rows come
// back in any order.
func TestRebuildInAnotherOrderGivesTheSameGraph(t *testing.T) {
	want := deploymentStore()

	got := NewMemoryStore()
	got.Upsert(node("pod-2"), ownedBy("rs"))
	got.Upsert(node("rs"), ownedBy("deploy"))
	got.Upsert(node("pod-1"), ownedBy("rs"))
	got.Upsert(node("deploy"), ownedBy())

	assert.Equal(t, want.clusters, got.clusters)
}

func TestDeletingEverythingLeavesNothingBehind(t *testing.T) {
	s := deploymentStore()
	s.Upsert(node("waiting"), ownedBy("unseen"))
	for _, uid := range []string{"rs", "pod-1", "waiting", "pod-2", "missing"} {
		s.Delete(testCluster, uid)
	}
	s.Delete("missing", "pod-1")
	assert.Empty(t, s.clusters[testCluster].children, "deleted resources must not leave edges")

	s.Delete(testCluster, "deploy")
	assert.Empty(t, s.clusters)
}

func TestNodeWithoutUIDIsIgnored(t *testing.T) {
	s := NewMemoryStore()
	s.Upsert(node(""), ownedBy())

	assert.Empty(t, s.clusters)
}

func TestNodeWithoutClusterIDIsIgnored(t *testing.T) {
	s := NewMemoryStore()
	s.Upsert(Node{UID: "pod"}, ownedBy())

	assert.Empty(t, s.clusters)
}

func TestOwnerWithoutUIDLeavesNoEdge(t *testing.T) {
	s := NewMemoryStore()
	s.Upsert(node("malformed"), ownedBy(""))

	assert.Empty(t, s.clusters[testCluster].children)
}

func TestZeroValueIsReadyToUse(t *testing.T) {
	var s MemoryStore
	s.Delete(testCluster, "rs")
	s.DeleteCluster(testCluster)
	assert.Empty(t, s.Descendants(testCluster, "deploy", 0))

	s.Upsert(node("deploy"), ownedBy())
	s.Upsert(node("rs"), ownedBy("deploy"))
	assert.Equal(t, []string{"rs"}, uids(s.Descendants(testCluster, "deploy", 0)))
}

func TestConcurrentUse(t *testing.T) {
	s := deploymentStore()
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			uid := fmt.Sprintf("extra-%d", i)
			for range 100 {
				s.Upsert(node(uid), ownedBy("rs"))
				s.Owners(testCluster, uid)
				s.Descendants(testCluster, "deploy", 0)
				s.Delete(testCluster, uid)
			}
		})
	}
	wg.Wait()

	assert.Equal(t, []string{"rs", "pod-1", "pod-2"}, uids(s.Descendants(testCluster, "deploy", 0)))
}
