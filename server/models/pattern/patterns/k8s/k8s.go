package k8s

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/converter"
	"github.com/meshery/meshkit/utils"
	"github.com/meshery/schemas/models/v1beta2/component"

	meshkube "github.com/meshery/meshkit/utils/kubernetes"
	"gopkg.in/yaml.v2"
	kubeerror "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/rest"
)

func Deploy(ctx context.Context, kubeClient *meshkube.Client, comp component.ComponentDefinition, isDel bool) error {
	return DeployWithOptions(ctx, kubeClient, comp, isDel, DeployOptions{})
}

// DeployWithOptions applies (or deletes) one component and, only when
// opts.WaitForReady is set, polls it until ready or gone. Waiting is opt-in
// and off by default, so existing callers keep apply-and-return behaviour.
func DeployWithOptions(ctx context.Context, kubeClient *meshkube.Client, comp component.ComponentDefinition, isDel bool, opts DeployOptions) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}

	resource := converter.CreateK8sResourceStructure(&comp)
	manifest, err := yaml.Marshal(resource)
	if err != nil {
		return err
	}

	// Define a function to extract namesapce, labels and annotations in the componetn definiotn
	namespace := getNamespaceForComponent(&comp)

	err = kubeClient.ApplyManifest(manifest, meshkube.ApplyOptions{
		Namespace: namespace,
		Update:    true,
		Delete:    isDel,
	})

	if err != nil {
		return meshkube.ErrApplyManifest(err)
	}
	if !isDel && comp.Component.Kind == "CustomResourceDefinition" {
		if err := waitUntilServed(ctx, kubeClient.KubeClient.Discovery().RESTClient(), resource, crdServedTimeout); err != nil {
			return err
		}
	}
	if !opts.WaitForReady {
		return nil
	}
	get, kind, name, err := getterFor(kubeClient, resource, namespace)
	if err != nil {
		return ErrWaitForReady(err, comp.DisplayName)
	}
	return waitForReady(ctx, get, kind, name, isDel, opts)
}

const (
	crdServedTimeout  = 30 * time.Second
	crdServedInterval = 200 * time.Millisecond
)

// waitUntilServed waits until the cluster serves every served version of the given custom resource definition. The
// API server accepts a definition before it serves the kind, and refuses a custom resource of that kind until then.
// timeout is the limit for all versions together.
func waitUntilServed(ctx context.Context, cluster rest.Interface, crd map[string]interface{}, timeout time.Duration) error {
	if ctx == nil {
		ctx = context.Background()
	}
	group, _, _ := unstructured.NestedString(crd, "spec", "group")
	plural, _, _ := unstructured.NestedString(crd, "spec", "names", "plural")
	spec, _ := crd["spec"].(map[string]interface{})
	versions, _ := spec["versions"].([]interface{})

	deadline, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	for _, v := range versions {
		version, _ := v.(map[string]interface{})
		if served, _ := version["served"].(bool); !served {
			continue
		}
		groupVersion := fmt.Sprintf("%s/%v", group, version["name"])

		var lastErr error
		err := wait.PollUntilContextCancel(deadline, crdServedInterval, true, func(ctx context.Context) (bool, error) {
			// The discovery client takes no context, so a request that hangs would outlast the limit.
			resources := &metav1.APIResourceList{}
			err := cluster.Get().AbsPath("/apis/" + groupVersion).Do(ctx).Into(resources)
			// Keep only what the cluster or the connection said, not a refusal of the client such as its rate limiter.
			var answer kubeerror.APIStatus
			var transport *url.Error
			if err == nil || errors.As(err, &answer) || (errors.As(err, &transport) && ctx.Err() == nil) {
				lastErr = err
			}
			return err == nil && slices.ContainsFunc(resources.APIResources, func(r metav1.APIResource) bool { return r.Name == plural }), nil
		})
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			notServed := fmt.Errorf("the cluster does not serve %s in version %q after %s: the definition was applied and stays in the cluster, but its custom resources were not deployed", plural+"."+group, groupVersion, timeout)
			if lastErr != nil {
				notServed = fmt.Errorf("%w: %w", notServed, lastErr)
			}
			return ErrWaitForReady(notServed, fmt.Sprintf("CustomResourceDefinition %q", plural+"."+group))
		}
	}
	return nil
}

// DryRunOptions encapsulates configuration parameters for dry-run validation,
// including a discovery RESTMapper for dynamic resource resolution, in-design declared namespaces and the kinds
// that the design's own custom resource definitions add to the cluster.
type DryRunOptions struct {
	RESTMapper         meta.RESTMapper
	DeclaredNamespaces map[string]bool
	DeclaredKinds      map[schema.GroupVersionKind]bool
	// MissingNamespaces remembers for one cluster whether deploy could create a missing namespace, so that a design
	// with many components in it asks only once. Share one map between the components of a dry run. It may be nil.
	MissingNamespaces map[string]NamespaceAnswer
}

// DryRunHelper performs server-side dry-run validation for a component definition against the client's cluster,
// using opts for discovery-based resource resolution and in-design declared namespaces and kinds.
func DryRunHelper(client *meshkube.Client, comp component.ComponentDefinition, isDelete bool, opts DryRunOptions) (st map[string]interface{}, success bool, err error) {
	if client == nil || client.KubeClient == nil {
		return nil, false, ErrDryRun(fmt.Errorf("kubernetes client is nil"), "")
	}
	resource := converter.CreateK8sResourceStructure(&comp)
	namespace := getNamespaceForComponent(&comp)
	return dryRun(client.KubeClient.RESTClient(), resource, namespace, isDelete, opts)
}

// dryRun performs a dry-run operation on the given Kubernetes resource using the provided REST client.
// It constructs the appropriate API request based on the resource type and operation (create/update or delete).
// Returns the status response from the Kubernetes server, a success flag, and any encountered error.
func dryRun(rClient rest.Interface, k8sResource map[string]interface{}, namespace string, isDelete bool, opts DryRunOptions) (st map[string]interface{}, success bool, err error) {
	if rClient == nil {
		return nil, false, ErrDryRun(fmt.Errorf("RESTClient is nil"), "")
	}

	// Deploy applies a definition, and waits until the cluster serves it, before the custom resources of its kind.
	// Until then the cluster cannot validate them, and that is not a reason to fail the dry-run: pass the workload
	// itself, as for a namespace this design creates.
	if !isDelete && isServedOnlyAfterDeploy(k8sResource, opts) {
		return k8sResource, true, nil
	}

	// A namespaced kind without a configured namespace is sent to the one its body carries (usually "default"), so
	// the namespace checks below must name that namespace, not the empty one.
	if namespace == "" {
		namespace = requestNamespace(k8sResource, opts.RESTMapper)
	}

	st, success, reqErr := executeDryRunRequest(rClient, k8sResource, namespace, isDelete, opts.RESTMapper)

	// Suppress 404 NotFound on undeploy dry-runs only when the object being deleted is what is missing
	if isDelete {
		if isDeleteTargetNotFound(reqErr, st, k8sResource, namespace, opts.RESTMapper) {
			return map[string]interface{}{"status": "Success"}, true, nil
		}
		if !success && st != nil && st["status"] == "Failure" {
			return st, false, nil
		}
		return st, success, reqErr
	}

	// For create dry-runs, account for namespaces that will exist by the time deploy creates the workload: the ones the
	// design declares, and the ones deploy itself creates because they are missing.
	createdOnDeploy := false
	if !success && isMissingNamespaceError(reqErr, st, namespace) {
		if opts.DeclaredNamespaces[namespace] {
			createdOnDeploy = true
		} else {
			answer, err := checkMissingNamespace(rClient, namespace, opts)
			if err != nil {
				return nil, false, err
			}
			if answer.invalid != nil {
				return answer.invalid, false, nil
			}
			createdOnDeploy = answer.state == namespaceCreatable
			if answer.state == namespaceExists {
				st, success, reqErr = executeDryRunRequest(rClient, k8sResource, namespace, false, opts.RESTMapper)
			}
		}
	}

	// Deploy updates an object that is already there, so a name conflict on the create means the update is what
	// has to be checked.
	if !success && isFallbackNameConflict(reqErr, st, k8sResource) {
		return dryRunUpdate(rClient, k8sResource, namespace, opts.RESTMapper)
	}

	if createdOnDeploy {
		// Substitute "default" namespace on a copy of the unstructured object and re-run create dry-run
		resourceCopy := deepCopyMap(k8sResource)
		if resourceCopy == nil {
			resourceCopy = make(map[string]interface{})
		}
		metaMap, ok := resourceCopy["metadata"].(map[string]interface{})
		if !ok || metaMap == nil {
			metaMap = make(map[string]interface{})
			resourceCopy["metadata"] = metaMap
		}
		metaMap["namespace"] = "default"

		stDef, okDef, reqErrDef := executeDryRunRequest(rClient, resourceCopy, "default", false, opts.RESTMapper)
		if okDef {
			return stDef, true, nil
		}
		// The API server checks for a name conflict only after admission and schema validation have passed, so
		// an unrelated object of the same name in default still means the workload is valid. Return the
		// workload itself, so the component's configuration in the response is its spec, not a Status.
		if isFallbackNameConflict(reqErrDef, stDef, resourceCopy) {
			return k8sResource, true, nil
		}
		// With "default" missing too, the workload cannot be validated on this cluster. Its namespace is created
		// on deploy, so this is not a reason to fail the dry-run: pass it, returning the workload itself so
		// the component keeps its original configuration instead of a synthetic Status.
		if isMissingNamespaceError(reqErrDef, stDef, "default") {
			return k8sResource, true, nil
		}
		if stDef != nil && stDef["status"] == "Failure" {
			annotateFallbackForbidden(stDef, namespace)
			return stDef, false, nil
		}
		return stDef, okDef, reqErrDef
	}

	if !success && st != nil && st["status"] == "Failure" {
		return st, false, nil
	}
	return st, success, reqErr
}

// isServedOnlyAfterDeploy reports whether the cluster does not serve the kind of k8sResource in its version yet, but
// a custom resource definition of the design adds it. Without a RESTMapper it is not known what the cluster serves.
func isServedOnlyAfterDeploy(k8sResource map[string]interface{}, opts DryRunOptions) bool {
	apiVersion, _ := k8sResource["apiVersion"].(string)
	kind, _ := k8sResource["kind"].(string)
	gvk := schema.FromAPIVersionAndKind(apiVersion, kind)
	if opts.RESTMapper == nil || !opts.DeclaredKinds[gvk] {
		return false
	}
	_, err := opts.RESTMapper.RESTMapping(gvk.GroupKind(), gvk.Version)
	return meta.IsNoMatchError(err)
}

// namespaceState is what a dry-run create of a missing namespace says about it.
type namespaceState int

const (
	namespaceRefused   namespaceState = iota // deploy could not create it
	namespaceCreatable                       // deploy creates it
	namespaceExists                          // somebody created it in the meantime
)

// NamespaceAnswer is a cluster's answer to the check of a missing namespace.
type NamespaceAnswer struct {
	state namespaceState
	// invalid is set when the cluster refused the namespace because its name is not valid. It is the Status to report
	// for a component in that namespace, since "not found" would not say what to fix.
	invalid map[string]interface{}
}

// checkMissingNamespace reports whether deploy would create the missing namespace. Deploy (meshkit's ApplyManifest)
// creates the namespace of every namespaced resource it applies, unless the credentials do not allow it. A dry-run
// create of the namespace gives the cluster's own answer for these credentials, and rejects an invalid name too.
// An error means the cluster gave no clear answer, for example because of a timeout; it is not remembered.
func checkMissingNamespace(rClient rest.Interface, namespace string, opts DryRunOptions) (NamespaceAnswer, error) {
	if answer, known := opts.MissingNamespaces[namespace]; known {
		return answer, nil
	}

	st, created, err := executeDryRunRequest(rClient, map[string]interface{}{
		"apiVersion": "v1",
		"kind":       "Namespace",
		"metadata":   map[string]interface{}{"name": namespace},
	}, "", false, opts.RESTMapper)
	if !created || err != nil {
		if reason, _ := st["reason"].(string); reason == string(metav1.StatusReasonAlreadyExists) {
			return NamespaceAnswer{state: namespaceExists}, nil
		}
		if !isRefusal(st) {
			// The Status has the cluster's own message, which the client's error leaves out for a 5xx.
			if message, _ := st["message"].(string); message != "" {
				err = errors.New(message)
			}
			if err == nil {
				err = errors.New("the cluster did not create it and gave no reason")
			}
			return NamespaceAnswer{}, ErrDryRun(fmt.Errorf("namespace %q does not exist, and checking whether deploy can create it failed: %w", namespace, err), "")
		}
	}
	answer := NamespaceAnswer{state: namespaceRefused}
	if created {
		answer.state = namespaceCreatable
	} else if reason, _ := st["reason"].(string); reason == string(metav1.StatusReasonInvalid) {
		answer.invalid = invalidNamespaceStatus(st)
	}
	if opts.MissingNamespaces != nil {
		opts.MissingNamespaces[namespace] = answer
	}
	return answer, nil
}

// invalidNamespaceStatus turns the Status of a refused Namespace into one for a component in that namespace: what is
// metadata.name on the Namespace is metadata.namespace on the component. st itself is not changed.
func invalidNamespaceStatus(st map[string]interface{}) map[string]interface{} {
	st = deepCopyMap(st)
	details, _ := st["details"].(map[string]interface{})
	causes, _ := details["causes"].([]interface{})
	for _, c := range causes {
		if cause, ok := c.(map[string]interface{}); ok && cause["field"] == "metadata.name" {
			cause["field"] = "metadata.namespace"
		}
	}
	return st
}

// isRefusal reports whether the Status is the cluster's final no (a 4xx such as Forbidden or Invalid), and not a
// failure that can pass, such as a timeout, too many requests or a server error.
func isRefusal(st map[string]interface{}) bool {
	code, _ := st["code"].(float64)
	return code >= http.StatusBadRequest && code < http.StatusInternalServerError &&
		code != http.StatusRequestTimeout && code != http.StatusTooManyRequests
}

// dryRunUpdate dry-runs replacing the live object with k8sResource, which is what deploy does when the object
// already exists. k8sResource itself is not changed.
func dryRunUpdate(rClient rest.Interface, k8sResource map[string]interface{}, namespace string, mapper meta.RESTMapper) (st map[string]interface{}, success bool, err error) {
	basePath, resourcePath, err := resolveResourcePath(k8sResource, namespace, mapper)
	if err != nil {
		return nil, false, err
	}
	update := deepCopyMap(k8sResource)
	updateMeta, ok := update["metadata"].(map[string]interface{})
	if !ok {
		return nil, false, ErrDryRun(fmt.Errorf("metadata not found"), "metadata is required to update a resource")
	}
	name, _ := updateMeta["name"].(string)
	path := fmt.Sprintf("%s/%s/%s", basePath, resourcePath, name)

	raw, reqErr := rClient.Get().AbsPath(path).SetHeader("Accept", "application/json").Do(context.Background()).Raw()
	live, success, err := formatDryRunResponse(raw, reqErr)
	if err != nil || !success {
		return live, false, err
	}
	if liveMeta, ok := live["metadata"].(map[string]interface{}); ok {
		updateMeta["resourceVersion"] = liveMeta["resourceVersion"]
	}
	if update["apiVersion"] == "batch/v1" && update["kind"] == "Job" {
		if err := keepJobSelector(update, live); err != nil {
			return nil, false, ErrDryRun(err, name)
		}
	}

	data, err := json.Marshal(update)
	if err != nil {
		return nil, false, models.ErrMarshal(err, "k8s resource")
	}
	raw, reqErr = rClient.Put().
		AbsPath(path).
		Body(data).
		SetHeader("Content-Type", "application/json").
		SetHeader("Accept", "application/json").
		Param("dryRun", "All").
		Param("fieldValidation", "Strict").
		Param("fieldManager", "meshery").
		Do(context.Background()).
		Raw()
	st, success, err = formatDryRunResponse(raw, reqErr)
	if err != nil || !success {
		return st, false, err
	}
	// The live object's status is not part of what the design configures.
	delete(st, "status")
	return st, true, nil
}

// keepJobSelector copies the selector and pod labels the API server generated for the live Job onto the update.
// Without them an unchanged Job is rejected as a change to immutable fields. A Job that sets its own selector is
// left as it is.
func keepJobSelector(job, live map[string]interface{}) error {
	if _, found, err := unstructured.NestedMap(job, "spec", "selector"); err != nil || found {
		return err
	}
	selector, found, err := unstructured.NestedMap(live, "spec", "selector")
	if err != nil || !found {
		return err
	}
	liveLabels, _, err := unstructured.NestedStringMap(live, "spec", "template", "metadata", "labels")
	if err != nil {
		return err
	}
	labels, _, err := unstructured.NestedStringMap(job, "spec", "template", "metadata", "labels")
	if err != nil {
		return err
	}
	if labels == nil {
		labels = map[string]string{}
	}
	for _, key := range []string{"controller-uid", "job-name", "batch.kubernetes.io/controller-uid", "batch.kubernetes.io/job-name"} {
		if value, ok := liveLabels[key]; ok {
			labels[key] = value
		}
	}
	if err := unstructured.SetNestedStringMap(job, labels, "spec", "template", "metadata", "labels"); err != nil {
		return err
	}
	return unstructured.SetNestedMap(job, selector, "spec", "selector")
}

// executeDryRunRequest constructs and executes the REST HTTP request (POST for create or DELETE for delete) to the Kubernetes API,
// returning the server's status response map, success boolean, and any encountered request error.
func executeDryRunRequest(rClient rest.Interface, k8sResource map[string]interface{}, namespace string, isDelete bool, mapper meta.RESTMapper) (st map[string]interface{}, success bool, reqErr error) {
	basePath, resourcePath, err := resolveResourcePath(k8sResource, namespace, mapper)
	if err != nil {
		return nil, false, err
	}

	var req *rest.Request
	if isDelete {
		// For delete operations, we need the resource name
		metadata, ok := k8sResource["metadata"].(map[string]interface{})
		if !ok {
			return nil, false, ErrDryRun(fmt.Errorf("metadata not found"), "metadata is required for delete operations")
		}

		name, ok := metadata["name"].(string)
		if !ok || name == "" {
			return nil, false, ErrDryRun(fmt.Errorf("resource name not found"), "resource name is required for delete operations")
		}

		// Complete path with resource name for DELETE
		path := fmt.Sprintf("%s/%s/%s", basePath, resourcePath, name)
		req = rClient.Delete().AbsPath(path).SetHeader("Accept", "application/json").Param("dryRun", "All")
	} else {
		// For create/update operations
		path := fmt.Sprintf("%s/%s", basePath, resourcePath)

		data, err := json.Marshal(k8sResource)
		if err != nil {
			return nil, false, models.ErrMarshal(err, "k8s resource")
		}

		req = rClient.Post().
			AbsPath(path).
			Body(data).
			SetHeader("Content-Type", "application/json").
			SetHeader("Accept", "application/json").
			Param("dryRun", "All").
			Param("fieldValidation", "Strict").
			Param("fieldManager", "meshery")
	}

	// Execute the request and process response
	res := req.Do(context.Background())
	resp, reqErr := res.Raw()
	st, success, formatErr := formatDryRunResponse(resp, reqErr)
	if formatErr != nil {
		return st, success, formatErr
	}
	return st, success, reqErr
}

// resolveResourcePath determines the API basePath and resourcePath for the given resource,
// using the provided RESTMapper if available, and falling back to naive pluralization otherwise.
func resolveResourcePath(k8sResource map[string]interface{}, namespace string, mapper meta.RESTMapper) (basePath string, resourcePath string, err error) {
	kind, _ := k8sResource["kind"].(string)
	apiVersion, _ := k8sResource["apiVersion"].(string)

	if kind == "" || apiVersion == "" {
		return "", "", ErrDryRun(fmt.Errorf("invalid resource or namespace not provided"), "\"kind\" and \"apiVersion\" cannot be empty")
	}

	var mapping *meta.RESTMapping
	if mapper != nil {
		gv, parseErr := schema.ParseGroupVersion(apiVersion)
		if parseErr == nil {
			gk := schema.GroupKind{Group: gv.Group, Kind: kind}
			m, mappingErr := mapper.RESTMapping(gk, gv.Version)
			if mappingErr != nil {
				// The kind is served, but not at the requested version: say so instead of sending the object to
				// another version's endpoint, which the API server rejects with a confusing version mismatch.
				if served, servedErr := mapper.RESTMapping(gk); servedErr == nil && served != nil {
					preferred := served.Resource.GroupVersion().String()
					return "", "", ErrDryRun(
						fmt.Errorf("apiVersion %s is not served by this cluster (preferred: %s)", apiVersion, preferred),
						fmt.Sprintf("update the component's apiVersion to %s", preferred),
					)
				}
			}
			if mappingErr == nil && m != nil {
				mapping = m
			}
		}
	}

	if mapping != nil {
		resourcePath = mapping.Resource.Resource
		if mapping.Resource.Group == "" {
			basePath = fmt.Sprintf("/api/%s", mapping.Resource.Version)
		} else {
			basePath = fmt.Sprintf("/apis/%s/%s", mapping.Resource.Group, mapping.Resource.Version)
		}
		if mapping.Scope.Name() == meta.RESTScopeNameNamespace {
			ns := namespace
			if ns == "" {
				if metadata, ok := k8sResource["metadata"].(map[string]interface{}); ok {
					if metaNs, ok := metadata["namespace"].(string); ok && metaNs != "" {
						ns = metaNs
					}
				}
			}
			if ns == "" {
				ns = "default"
			}
			basePath = fmt.Sprintf("%s/namespaces/%s", basePath, ns)
		}
	} else {
		// Fall back to existing behavior if discovery fails or mapper is nil
		aV := apiVersion
		apiString := "api"
		if len(strings.Split(aV, "/")) > 1 {
			// for non-core resources, the endpoint should use 'apis' instead of 'api'
			apiString += "s"
		}
		resourcePath = kindToResource(kind)
		basePath = fmt.Sprintf("/%s/%s", apiString, aV)
		// Scope is unknown without a mapper, and the body's metadata.namespace is always set (meshkit defaults
		// it to "default" for every kind), so only an explicit namespace may add the segment here.
		if namespace != "" {
			basePath = fmt.Sprintf("%s/namespaces/%s", basePath, namespace)
		}
	}

	return basePath, resourcePath, nil
}

// requestNamespace returns the namespace resolveResourcePath sends k8sResource to when none is configured, or ""
// for a cluster-scoped kind or an unresolvable one. It reads the resolved path rather than the body, because the
// body's metadata.namespace is set to "default" for cluster-scoped kinds too.
func requestNamespace(k8sResource map[string]interface{}, mapper meta.RESTMapper) string {
	basePath, _, err := resolveResourcePath(k8sResource, "", mapper)
	if err != nil {
		return ""
	}
	_, namespace, _ := strings.Cut(basePath, "/namespaces/")
	return namespace
}

// kindToResource converts a Kubernetes Kind to its naive lowercased plural resource name.
func kindToResource(kind string) string {
	return strings.ToLower(kind) + "s"
}

// notFoundDetails returns details.kind and details.name of a NotFound Status. The decoded response body is
// read first: client-go can return a generic StatusError with empty details while the body carries the
// Status the API server sent. The structured error is the fallback. Messages are never matched.
func notFoundDetails(err error, st map[string]interface{}) (kind, name string, ok bool) {
	if reason, _ := st["reason"].(string); reason == string(metav1.StatusReasonNotFound) {
		if details, isMap := st["details"].(map[string]interface{}); isMap {
			kind, _ = details["kind"].(string)
			name, _ = details["name"].(string)
			return kind, name, true
		}
	}
	var statusErr *kubeerror.StatusError
	if errors.As(err, &statusErr) && kubeerror.IsNotFound(statusErr) && statusErr.ErrStatus.Details != nil {
		return statusErr.ErrStatus.Details.Kind, statusErr.ErrStatus.Details.Name, true
	}
	return "", "", false
}

// isDeleteTargetNotFound reports whether a delete dry-run failed only because the object being deleted, or
// the namespace holding it, does not exist. The NotFound Status must name that resource and object, so a 404
// for a missing CRD or an unresolvable resource path is not mistaken for "not deployed".
func isDeleteTargetNotFound(err error, st map[string]interface{}, k8sResource map[string]interface{}, namespace string, mapper meta.RESTMapper) bool {
	kind, detailName, ok := notFoundDetails(err, st)
	if !ok || detailName == "" {
		return false
	}
	if isMissingNamespaceError(err, st, namespace) {
		return true
	}
	_, resource, resolveErr := resolveResourcePath(k8sResource, namespace, mapper)
	if resolveErr != nil {
		return false
	}
	metadata, _ := k8sResource["metadata"].(map[string]interface{})
	name, _ := metadata["name"].(string)
	return strings.EqualFold(kind, resource) && detailName == name
}

// isFallbackNameConflict reports whether a create dry-run failed only because an object with the same name
// already exists. Like the NotFound checks, it trusts the structured Status, never the message.
func isFallbackNameConflict(err error, st map[string]interface{}, k8sResource map[string]interface{}) bool {
	metadata, _ := k8sResource["metadata"].(map[string]interface{})
	name, _ := metadata["name"].(string)
	if name == "" {
		return false
	}
	if reason, _ := st["reason"].(string); reason == string(metav1.StatusReasonAlreadyExists) {
		details, _ := st["details"].(map[string]interface{})
		detailName, _ := details["name"].(string)
		return detailName == name
	}
	var statusErr *kubeerror.StatusError
	if errors.As(err, &statusErr) && kubeerror.IsAlreadyExists(statusErr) && statusErr.ErrStatus.Details != nil {
		return statusErr.ErrStatus.Details.Name == name
	}
	return false
}

// annotateFallbackForbidden prefixes the message of a Forbidden Status returned by the retry in "default" with
// the missing namespace and the retry, since the rejection happened in "default", a namespace the user never
// asked for. Reason and code are left untouched, so callers still see a Forbidden.
func annotateFallbackForbidden(st map[string]interface{}, missingNamespace string) {
	if reason, _ := st["reason"].(string); reason != string(metav1.StatusReasonForbidden) {
		return
	}
	message, _ := st["message"].(string)
	st["message"] = fmt.Sprintf(
		"namespace %q does not exist on the cluster and is created on deploy, so the dry-run was retried and rejected in namespace \"default\": %s",
		missingNamespace, message,
	)
}

// isMissingNamespaceError reports whether the failure is a NotFound response for the target namespace itself.
// Only the structured Status is trusted: reason NotFound, details.kind naming namespaces, and details.name
// equal to targetNamespace. Messages are never matched, so unrelated failures keep their original error.
func isMissingNamespaceError(err error, st map[string]interface{}, targetNamespace string) bool {
	if targetNamespace == "" {
		return false
	}
	kind, name, ok := notFoundDetails(err, st)
	return ok && isNamespaceKind(kind) && name == targetNamespace
}

// isNamespaceKind reports whether a Status details.kind names the Namespace resource.
func isNamespaceKind(kind string) bool {
	kind = strings.ToLower(kind)
	return kind == "namespaces" || kind == "namespace"
}

// deepCopyMap creates a deep copy of an unstructured map, falling back to shallow copy on serialization error.
func deepCopyMap(m map[string]interface{}) map[string]interface{} {
	if m == nil {
		return nil
	}
	data, err := json.Marshal(m)
	if err != nil {
		copied := make(map[string]interface{}, len(m))
		for k, v := range m {
			copied[k] = v
		}
		if metaMap, ok := m["metadata"].(map[string]interface{}); ok {
			metaCopy := make(map[string]interface{}, len(metaMap))
			for mk, mv := range metaMap {
				metaCopy[mk] = mv
			}
			copied["metadata"] = metaCopy
		}
		return copied
	}
	var copied map[string]interface{}
	_ = json.Unmarshal(data, &copied)
	return copied
}

// formatDryRunResponse parses the raw response bytes from Kubernetes into a status map and evaluates success or failure.
func formatDryRunResponse(resp []byte, err error) (status map[string]interface{}, success bool, meshkiterr error) {
	if len(resp) == 0 {
		if err != nil {
			return nil, false, ErrDryRun(err, "")
		}
		return nil, false, ErrDryRun(fmt.Errorf("nil response to dry run request to Kubernetes"), "")
	}

	e := json.Unmarshal(resp, &status)
	if e != nil {
		meshkiterr = models.ErrMarshal(e, fmt.Sprintf("Cannot serialize Status object from the server: %s", e.Error()))
		return
	}

	if status == nil || status["kind"] == nil {
		meshkiterr = ErrDryRun(fmt.Errorf("nil response to dry run request to Kubernetes"), "")
		return
	}
	if status["status"] == "Failure" { // The dryRun returns errors in the form of Status
		success = false
		return
	}
	success = true
	return
}

// getNamespaceForComponent extracts the effective namespace for a component definition, inspecting metadata and configuration.
func getNamespaceForComponent(comp *component.ComponentDefinition) string {
	namespace := ""
	isNamespaced, ok := comp.Metadata.AdditionalProperties["isNamespaced"].(bool)
	if ok && isNamespaced {
		namespace = "default"
	}

	_metadata, ok := comp.Configuration["metadata"]
	if ok {
		metadata, err := utils.Cast[map[string]interface{}](_metadata)
		if err == nil {
			_namespace, ok := metadata["namespace"]
			if ok {
				ns, _ := utils.Cast[string](_namespace)
				if ns != "" {
					namespace = ns
				}
			}

		}
	}
	return namespace
}
