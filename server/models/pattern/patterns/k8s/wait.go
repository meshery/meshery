package k8s

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/meshery/meshkit/logger"
	meshkube "github.com/meshery/meshkit/utils/kubernetes"
	kubeerror "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/restmapper"
)

// DefaultWaitTimeout bounds a wait-for-ready deploy when the caller does not
// set a timeout. Waiting is opt-in and off by default; this only applies
// once a caller asks for it.
const DefaultWaitTimeout = 5 * time.Minute

const defaultWaitPollInterval = 2 * time.Second

// DeployOptions carries the opt-in wait-for-ready behaviour and a logger. The zero value
// preserves the previous behaviour exactly: apply and return.
type DeployOptions struct {
	// WaitForReady polls the applied object until it is ready (deploy) or
	// gone (undeploy) instead of succeeding when the API server accepts it.
	WaitForReady bool
	// WaitTimeout bounds the poll. Zero means DefaultWaitTimeout.
	WaitTimeout time.Duration
	// WaitPollInterval is how often the object is re-read. Zero means a
	// default interval; tests set it small.
	WaitPollInterval time.Duration
	// Log receives the stack of a panic contained while applying a component.
	// Nil means it is not logged.
	Log logger.Handler
}

func (o DeployOptions) timeout() time.Duration {
	if o.WaitTimeout > 0 {
		return o.WaitTimeout
	}
	return DefaultWaitTimeout
}

func (o DeployOptions) pollInterval() time.Duration {
	if o.WaitPollInterval > 0 {
		return o.WaitPollInterval
	}
	return defaultWaitPollInterval
}

// objectGetter re-reads one object. It is a seam so the poll loop can be
// tested without a cluster.
type objectGetter func(ctx context.Context) (*unstructured.Unstructured, error)

// waitForReady polls get until the object is ready, terminally failed, gone
// (undeploy), or the timeout/context ends. A failed wait is returned as an
// error so the component is reported unsuccessful and the components that
// depend on it are withheld by the provision stage.
func waitForReady(ctx context.Context, get objectGetter, kind, name string, isDelete bool, opts DeployOptions) error {
	if ctx == nil {
		ctx = context.Background()
	}
	action := "become ready"
	if isDelete {
		action = "be deleted"
	}
	// The deadline bounds the whole wait, including a single get and the
	// sleep between polls, not just the gap between iterations.
	waitCtx, cancel := context.WithTimeout(ctx, opts.timeout())
	defer cancel()
	// A read error other than NotFound may be transient (a throttled or
	// briefly unreachable API server), so it does not fail the wait on the
	// spot: polling continues until the deadline, and only then is the
	// last such error reported. A successful read clears it, so a timeout
	// after recovery does not blame a stale error.
	var lastReadErr error
	timeoutErr := func() error {
		if lastReadErr != nil {
			return ErrWaitForReady(
				fmt.Errorf("timed out after %s waiting for %s %q to %s: last read error: %w", opts.timeout(), kind, name, action, lastReadErr),
				fmt.Sprintf("%s %q", kind, name),
			)
		}
		return ErrWaitForReady(
			fmt.Errorf("timed out after %s waiting for %s %q to %s", opts.timeout(), kind, name, action),
			fmt.Sprintf("%s %q", kind, name),
		)
	}
	// expired reports why the wait can no longer succeed: the caller's
	// cancellation, kept distinct from the wait's own timeout.
	expired := func() error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if waitCtx.Err() != nil {
			return timeoutErr()
		}
		return nil
	}

	for {
		obj, err := get(waitCtx)
		switch {
		case kubeerror.IsNotFound(err):
			lastReadErr = nil
			if isDelete {
				// A get that only returns after the deadline does not
				// count as completing inside it.
				if err := expired(); err != nil {
					return err
				}
				return nil
			}
			// Not visible yet right after apply; keep polling.
		case err != nil:
			// Keep polling until the deadline (see lastReadErr above).
			// The deadline/cancellation error a get returns because the
			// wait itself expired is not a read error worth reporting
			// over the timeout, so only record errors seen while the
			// wait could still succeed, plus a genuine read error that
			// a get ignoring its context returns after the deadline.
			if expired() == nil || (ctx.Err() == nil && waitCtx.Err() != nil && !isContextErr(err)) {
				lastReadErr = err
			}
			if err := expired(); err != nil {
				return err
			}
		case isDelete:
			lastReadErr = nil
			// Still present; keep polling until NotFound.
		default:
			lastReadErr = nil
			ready, failure := readiness(obj)
			if failure != "" {
				return ErrWaitForReady(fmt.Errorf("%s", failure), fmt.Sprintf("%s %q", kind, name))
			}
			if ready {
				if err := expired(); err != nil {
					return err
				}
				return nil
			}
		}

		timer := time.NewTimer(opts.pollInterval())
		select {
		case <-waitCtx.Done():
			timer.Stop()
			return expired()
		case <-timer.C:
		}
	}
}

// isContextErr reports whether err is a context ending rather than a read
// failure of its own.
func isContextErr(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// readiness reports whether obj is ready, and a terminal failure reason when
// waiting longer cannot help. Kinds without a readiness signal are ready
// once they exist.
func readiness(obj *unstructured.Unstructured) (ready bool, failure string) {
	switch obj.GetKind() {
	case "Deployment":
		// Failure conditions from a previous generation describe the spec
		// the user just replaced, not this rollout: only act on them once
		// status reflects the current generation.
		if observedCurrent(obj) {
			if cond := findCondition(obj, "Progressing"); cond != nil &&
				cond["status"] == "False" && cond["reason"] == "ProgressDeadlineExceeded" {
				return false, fmt.Sprintf("deployment %q exceeded its progress deadline", obj.GetName())
			}
			if cond := findCondition(obj, "ReplicaFailure"); cond != nil && cond["status"] == "True" {
				return false, fmt.Sprintf("deployment %q has a replica failure: %v", obj.GetName(), cond["message"])
			}
		}
		desired := specReplicas(obj)
		updated := statusInt(obj, "updatedReplicas")
		// status.replicas counts old and new pods together, so ready and
		// available counts can be supplied by old pods mid-rollout. The
		// rollout is only complete once no old replicas remain
		// (replicas <= updatedReplicas) on top of the desired counts.
		return observedCurrent(obj) &&
			updated >= desired &&
			statusInt(obj, "replicas") <= updated &&
			statusInt(obj, "readyReplicas") >= desired &&
			statusInt(obj, "availableReplicas") >= desired, ""
	case "StatefulSet":
		desired := specReplicas(obj)
		if !observedCurrent(obj) || statusInt(obj, "readyReplicas") < desired {
			return false, ""
		}
		if usesOnDelete(obj) {
			return true, ""
		}
		return statusInt(obj, "updatedReplicas") >= statefulSetRequiredUpdated(obj, desired), ""
	case "DaemonSet":
		// desiredNumberScheduled can legitimately be zero when the node
		// selector matches no current node; an observed DaemonSet with
		// nothing to schedule is complete, not stuck.
		desired := statusInt(obj, "desiredNumberScheduled")
		if !observedCurrent(obj) || statusInt(obj, "numberReady") < desired {
			return false, ""
		}
		if usesOnDelete(obj) {
			return true, ""
		}
		return statusInt(obj, "updatedNumberScheduled") >= desired, ""
	case "Job":
		if cond := findCondition(obj, "Failed"); cond != nil && cond["status"] == "True" {
			return false, fmt.Sprintf("job %q failed: %v", obj.GetName(), cond["message"])
		}
		cond := findCondition(obj, "Complete")
		return cond != nil && cond["status"] == "True", ""
	case "Pod":
		phase, _, _ := unstructured.NestedString(obj.Object, "status", "phase")
		if phase == "Failed" {
			return false, fmt.Sprintf("pod %q failed", obj.GetName())
		}
		if phase == "Succeeded" {
			return true, ""
		}
		cond := findCondition(obj, "Ready")
		return phase == "Running" && cond != nil && cond["status"] == "True", ""
	case "Namespace":
		phase, _, _ := unstructured.NestedString(obj.Object, "status", "phase")
		return phase == "" || phase == "Active", ""
	default:
		return true, ""
	}
}

func specReplicas(obj *unstructured.Unstructured) int64 {
	replicas, found, err := unstructured.NestedInt64(obj.Object, "spec", "replicas")
	if err != nil || !found {
		return 1
	}
	return replicas
}

// usesOnDelete reports whether a StatefulSet or DaemonSet uses the OnDelete
// update strategy, in which case Kubernetes does not replace pods until they
// are deleted manually so updated counts stay behind until then. It matches
// OnDelete explicitly so an unset, unknown, or misspelled strategy still
// requires updated counts rather than being treated as complete.
func usesOnDelete(obj *unstructured.Unstructured) bool {
	strategyType, _, err := unstructured.NestedString(obj.Object, "spec", "updateStrategy", "type")
	return err == nil && strategyType == "OnDelete"
}

// statefulSetRequiredUpdated is how many replicas a rolling update must
// have updated for the rollout to be complete. A partition holds back the
// replicas below it, so a completed partitioned rollout legitimately has
// fewer updated replicas than desired.
func statefulSetRequiredUpdated(obj *unstructured.Unstructured, desired int64) int64 {
	partition, found, err := unstructured.NestedInt64(obj.Object, "spec", "updateStrategy", "rollingUpdate", "partition")
	if err != nil || !found || partition <= 0 {
		return desired
	}
	if partition >= desired {
		return 0
	}
	return desired - partition
}

func statusInt(obj *unstructured.Unstructured, field string) int64 {
	value, _, _ := unstructured.NestedInt64(obj.Object, "status", field)
	return value
}

// observedCurrent reports whether status reflects the latest spec, so a
// rollout that has not been observed yet is not mistaken for ready.
func observedCurrent(obj *unstructured.Unstructured) bool {
	generation := obj.GetGeneration()
	if generation == 0 {
		return true
	}
	return statusInt(obj, "observedGeneration") >= generation
}

func findCondition(obj *unstructured.Unstructured, condType string) map[string]interface{} {
	conditions, found, err := unstructured.NestedSlice(obj.Object, "status", "conditions")
	if err != nil || !found {
		return nil
	}
	for _, entry := range conditions {
		cond, ok := entry.(map[string]interface{})
		if ok && cond["type"] == condType {
			return cond
		}
	}
	return nil
}

// getterFor builds the production objectGetter for an applied resource using
// the dynamic client, resolving the resource and scope through discovery
// when available and falling back to the well-known workload kinds.
func getterFor(client *meshkube.Client, resource map[string]interface{}, namespace string) (objectGetter, string, string, error) {
	if client == nil || client.DynamicKubeClient == nil {
		return nil, "", "", fmt.Errorf("kubernetes dynamic client is nil")
	}
	kind, _ := resource["kind"].(string)
	apiVersion, _ := resource["apiVersion"].(string)
	metadata, _ := resource["metadata"].(map[string]interface{})
	name, _ := metadata["name"].(string)
	if kind == "" || name == "" {
		return nil, "", "", fmt.Errorf("kind and metadata.name are required to wait for readiness")
	}
	if namespace == "" {
		namespace, _ = metadata["namespace"].(string)
	}

	gvr, namespaced, err := resolveGVR(client, apiVersion, kind)
	if err != nil {
		return nil, "", "", err
	}
	if namespaced && namespace == "" {
		namespace = "default"
	}

	get := func(ctx context.Context) (*unstructured.Unstructured, error) {
		if namespaced {
			return client.DynamicKubeClient.Resource(gvr).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
		}
		return client.DynamicKubeClient.Resource(gvr).Get(ctx, name, metav1.GetOptions{})
	}
	return get, kind, name, nil
}

func resolveGVR(client *meshkube.Client, apiVersion, kind string) (schema.GroupVersionResource, bool, error) {
	gv, err := schema.ParseGroupVersion(apiVersion)
	if err != nil {
		return schema.GroupVersionResource{}, false, err
	}
	if client.KubeClient != nil {
		if groupResources, err := restmapper.GetAPIGroupResources(client.KubeClient.Discovery()); err == nil && len(groupResources) > 0 {
			mapper := restmapper.NewDiscoveryRESTMapper(groupResources)
			if mapping, err := mapper.RESTMapping(schema.GroupKind{Group: gv.Group, Kind: kind}, gv.Version); err == nil {
				return mapping.Resource, mapping.Scope.Name() == meta.RESTScopeNameNamespace, nil
			}
		}
	}
	// Discovery unavailable: only the kinds with a readiness signal (plus
	// Namespace) are guessed; anything else needs discovery to resolve.
	resource, namespaced, ok := knownResource(kind)
	if !ok {
		return schema.GroupVersionResource{}, false, fmt.Errorf("cannot resolve resource for kind %q without discovery", kind)
	}
	return gv.WithResource(resource), namespaced, nil
}

func knownResource(kind string) (resource string, namespaced, ok bool) {
	switch strings.ToLower(kind) {
	case "deployment":
		return "deployments", true, true
	case "statefulset":
		return "statefulsets", true, true
	case "daemonset":
		return "daemonsets", true, true
	case "job":
		return "jobs", true, true
	case "pod":
		return "pods", true, true
	case "namespace":
		return "namespaces", false, true
	default:
		return "", false, false
	}
}
