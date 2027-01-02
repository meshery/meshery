// Package graph keeps the ownership relationships between the Kubernetes
// resources that MeshSync discovers, so that they can be traversed without
// scanning every stored resource.
package graph

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Node identifies one discovered Kubernetes resource. ClusterID and UID are its
// identity: a resource that is deleted and recreated with the same name gets a
// new UID, so it is a different node.
type Node struct {
	ClusterID  string
	UID        string
	APIVersion string
	Kind       string
	Namespace  string
	Name       string
}

// Store holds resources and the OWNS edges between them. The database remains
// the source of truth; a Store can be rebuilt from it at any time.
//
// Implementations must be safe for concurrent use, and must never return a
// resource from a cluster other than the one asked for.
type Store interface {
	// Upsert adds a resource, or replaces what is stored for its UID. A nil
	// owners means that ownership is not known yet. An empty, non-nil owners
	// means that the resource has no owner. An owner that is not stored yet is
	// linked when it is added. An owner without a UID can't be linked, so
	// ownership counts as not fully known. A node without a UID or a cluster ID
	// is ignored.
	Upsert(node Node, owners []metav1.OwnerReference)

	// Delete removes one resource. Resources that it owned stay.
	Delete(clusterID, uid string)

	// DeleteCluster removes every resource of a cluster.
	DeleteCluster(clusterID string)

	// Owners returns the direct owners of a resource. complete is false when
	// the list may be missing owners: the resource is not stored, its ownership
	// is not known yet, or one of its owners has no UID or is not stored. Only an empty list
	// with complete set to true means that the resource has no owner.
	Owners(clusterID, uid string) (owners []Node, complete bool)

	// Descendants returns everything that a resource owns, directly or through
	// other resources, nearest first. A maxDepth of 1 returns only what it owns
	// directly, and 0 or less means no limit.
	Descendants(clusterID, uid string, maxDepth int) []Node
}
