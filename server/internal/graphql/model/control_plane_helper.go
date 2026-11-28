package model

import (
	"context"
	"strings"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/encoding"

	meshsyncmodel "github.com/meshery/meshsync/pkg/model"

	corev1 "k8s.io/api/core/v1"
)

// GetControlPlaneState fetches the control plane state across the specified clusters and mesh types.
func GetControlPlaneState(ctx context.Context, selectors []MeshType, provider models.GenericPersisterGetter, cid []string) ([]*ControlPlane, error) {
	if len(cid) > 0 {
		seen := make(map[string]struct{}, len(cid))
		uniq := make([]string, 0, len(cid))
		for _, c := range cid {
			if _, ok := seen[c]; !ok {
				seen[c] = struct{}{}
				uniq = append(uniq, c)
			}
		}
		cid = uniq

		batchMap, err := BatchGetControlPlaneState(ctx, selectors, provider, cid)
		if err != nil {
			return nil, err
		}
		controlplanelist := make([]*ControlPlane, 0)
		for _, selector := range selectors {
			selectorName := strings.ToLower(selector.String())
			var members []*ControlPlaneMember
			for _, c := range cid {
				for _, cp := range batchMap[c] {
					if cp.Name == selectorName {
						members = append(members, cp.Members...)
					}
				}
			}
			controlplanelist = append(controlplanelist, &ControlPlane{
				Name:    selectorName,
				Members: members,
			})
		}
		return controlplanelist, nil
	}

	object := []meshsyncmodel.KubernetesResource{}
	controlplanelist := make([]*ControlPlane, 0)
	cidMap := make(map[string]bool)

	for _, c := range cid {
		cidMap[c] = true
	}

	if provider == nil || provider.GetGenericPersister() == nil {
		return controlplanelist, nil
	}

	for _, selector := range selectors {
		result := provider.GetGenericPersister().Model(&meshsyncmodel.KubernetesResource{}).
			Preload("KubernetesResourceMeta", "namespace IN ?", controlPlaneNamespace[MeshType(selector)]).
			Preload("KubernetesResourceMeta.Labels", "kind = ?", meshsyncmodel.KindLabel).
			Preload("KubernetesResourceMeta.Annotations", "kind = ?", meshsyncmodel.KindAnnotation).
			Preload("Spec").
			Preload("Status").
			Find(&object, "kind = ?", "Pod")
		if result.Error != nil {
			return nil, ErrQuery(result.Error)
		}
		members := make([]*ControlPlaneMember, 0)
		for _, obj := range object {
			if !cidMap[obj.ClusterID] {
				continue
			}
			if meshsyncmodel.IsObject(obj) { //As a fallback extract objectmeta manually, if possible
				objspec := corev1.PodSpec{}
				err := encoding.Unmarshal([]byte(obj.Spec.Attribute), &objspec)
				if err != nil {
					return nil, err
				}
				var imageOrgs = make(map[string]bool)
				for _, c := range objspec.Containers {
					if org, _ := parseContainerImage(c.Image); org != "" {
						imageOrgs[org] = true
					}
				}
				version := "unknown"
				//If image orgs are not passed on in from controlPlaneImageOrgs variable, then skip this filtering (for backward compatibility)
				if len(controlPlaneImageOrgs[MeshType(selector)]) != 0 && !haveCommonElements(controlPlaneImageOrgs[MeshType(selector)], imageOrgs) {
					continue
				}

				if len(objspec.Containers) > 0 {
					if _, tag := parseContainerImage(objspec.Containers[0].Image); tag != "" {
						version = tag
					}
				}

				members = append(members, &ControlPlaneMember{
					Name:      obj.KubernetesResourceMeta.Name,
					Component: strings.Split(obj.KubernetesResourceMeta.GenerateName, "-")[0],
					Version:   version,
					Namespace: obj.KubernetesResourceMeta.Namespace,
				})
			}
		}
		controlplanelist = append(controlplanelist, &ControlPlane{
			Name:    strings.ToLower(selector.String()),
			Members: members,
		})
	}

	return controlplanelist, nil
}

// BatchGetControlPlaneState fetches control plane data for multiple clusters in a single batched query
// grouping results by clusterID.
func BatchGetControlPlaneState(ctx context.Context, selectors []MeshType, provider models.GenericPersisterGetter, clusterIDs []string) (map[string][]*ControlPlane, error) {
	if len(clusterIDs) > 0 {
		seen := make(map[string]struct{}, len(clusterIDs))
		uniq := make([]string, 0, len(clusterIDs))
		for _, c := range clusterIDs {
			if _, ok := seen[c]; !ok {
				seen[c] = struct{}{}
				uniq = append(uniq, c)
			}
		}
		clusterIDs = uniq
	}

	resultMap := make(map[string][]*ControlPlane)
	for _, cid := range clusterIDs {
		resultMap[cid] = make([]*ControlPlane, 0)
	}

	if provider == nil || provider.GetGenericPersister() == nil {
		return resultMap, nil
	}

	for _, selector := range selectors {
		object := []meshsyncmodel.KubernetesResource{}
		query := provider.GetGenericPersister().Model(&meshsyncmodel.KubernetesResource{}).
			Preload("KubernetesResourceMeta", "namespace IN ?", controlPlaneNamespace[MeshType(selector)]).
			Preload("KubernetesResourceMeta.Labels", "kind = ?", meshsyncmodel.KindLabel).
			Preload("KubernetesResourceMeta.Annotations", "kind = ?", meshsyncmodel.KindAnnotation).
			Preload("Spec").
			Preload("Status")

		if len(clusterIDs) > 0 {
			query = query.Where("cluster_id IN (?)", clusterIDs)
		}

		result := query.Find(&object, "kind = ?", "Pod")
		if result.Error != nil {
			return nil, ErrQuery(result.Error)
		}

		membersByCluster := make(map[string][]*ControlPlaneMember)
		for _, cid := range clusterIDs {
			membersByCluster[cid] = make([]*ControlPlaneMember, 0)
		}

		for _, obj := range object {
			if meshsyncmodel.IsObject(obj) {
				objspec := corev1.PodSpec{}
				err := encoding.Unmarshal([]byte(obj.Spec.Attribute), &objspec)
				if err != nil {
					return nil, err
				}
				var imageOrgs = make(map[string]bool)
				for _, c := range objspec.Containers {
					if org, _ := parseContainerImage(c.Image); org != "" {
						imageOrgs[org] = true
					}
				}
				version := "unknown"
				if len(controlPlaneImageOrgs[MeshType(selector)]) != 0 && !haveCommonElements(controlPlaneImageOrgs[MeshType(selector)], imageOrgs) {
					continue
				}

				if len(objspec.Containers) > 0 {
					if _, tag := parseContainerImage(objspec.Containers[0].Image); tag != "" {
						version = tag
					}
				}

				membersByCluster[obj.ClusterID] = append(membersByCluster[obj.ClusterID], &ControlPlaneMember{
					Name:      obj.KubernetesResourceMeta.Name,
					Component: strings.Split(obj.KubernetesResourceMeta.GenerateName, "-")[0],
					Version:   version,
					Namespace: obj.KubernetesResourceMeta.Namespace,
				})
			}
		}

		for _, cid := range clusterIDs {
			resultMap[cid] = append(resultMap[cid], &ControlPlane{
				Name:    strings.ToLower(selector.String()),
				Members: membersByCluster[cid],
			})
		}
	}

	return resultMap, nil
}

// parseContainerImage returns the image organization and the tag of a
// container image reference such as "quay.io/cilium/cilium:v1.15.0@sha256:...".
//
// The organization is the first repository path component after the registry
// host, and is empty for single-component images such as "nginx". The first
// path component is treated as a registry host only when it contains a "." or
// a ":" or is "localhost", the same rule the Docker reference grammar
// (github.com/distribution/reference) uses, so short Docker Hub references
// such as "cilium/cilium:v1.15.0" keep their organization.
//
// The tag is the text after the last ":" that follows the last "/", taken
// after any "@digest" suffix is removed. This keeps a registry port, as in
// "registry.local:5000/istio/pilot", from being read as the tag. The tag is
// empty when the reference has none, for example when it is pinned only by
// digest.
func parseContainerImage(image string) (org, tag string) {
	name := image
	if i := strings.Index(name, "@"); i >= 0 {
		name = name[:i]
	}
	if i := strings.LastIndex(name, ":"); i > strings.LastIndex(name, "/") {
		tag = name[i+1:]
		name = name[:i]
	}

	parts := strings.Split(name, "/")
	if len(parts) > 1 && (strings.ContainsAny(parts[0], ".:") || parts[0] == "localhost") {
		parts = parts[1:]
	}
	if len(parts) > 1 {
		org = parts[0]
	}
	return org, tag
}

// haveCommonElements returns true if any element of slice a exists in map b.
func haveCommonElements(a []string, b map[string]bool) bool {
	for _, ae := range a {
		if b[ae] {
			return true
		}
	}
	return false
}
